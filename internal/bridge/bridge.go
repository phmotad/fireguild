// Package bridge serves a local MCP server, one that speaks over stdin and
// stdout, as a streamable HTTP endpoint the hub can register as a connector
// (docs/spec/04). It runs beside the hub, usually in its own container: the
// hub never starts processes or holds the Docker socket, and whoever runs
// the bridge decides how the server is isolated.
//
// The bridge offers the server's tools only; prompts and resources are not
// passed on. One server process serves every session, and it is started
// again on the next call when it exits.
package bridge

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version is what the bridge calls itself.
var Version = "dev"

// Options configure a bridge.
type Options struct {
	// Command is the local server and its arguments.
	Command []string
	// Env is the server's environment; build it with ChildEnv.
	Env []string
	// Dir is the server's working folder; empty is the bridge's.
	Dir string
	// Token, when set, is the bearer token every request must carry.
	Token string
	Log   *slog.Logger
	// MaxBody bounds a request body; zero means 8 MB.
	MaxBody int64
}

// Bridge is a running bridge.
type Bridge struct {
	o   Options
	srv *mcp.Server

	mu      sync.Mutex
	child   *mcp.ClientSession
	starts  []time.Time
	listed  []string // tool names offered
	closed  bool
	refresh chan struct{}
}

// minRestart spaces the server's starts, and maxStarts in a minute stops a
// server that keeps exiting from spinning.
const (
	minRestart = time.Second
	maxStarts  = 5
)

// New starts the local server and reads its tools, so a broken command
// fails at once.
func New(ctx context.Context, o Options) (*Bridge, error) {
	if len(o.Command) == 0 || o.Command[0] == "" {
		return nil, errors.New("give the command of the local MCP server after --")
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.MaxBody <= 0 {
		o.MaxBody = 8 << 20
	}
	b := &Bridge{o: o, refresh: make(chan struct{}, 1)}
	cs, err := b.session(ctx)
	if err != nil {
		return nil, err
	}
	name, instructions := "local", ""
	if init := cs.InitializeResult(); init != nil {
		if init.ServerInfo != nil && init.ServerInfo.Name != "" {
			name = init.ServerInfo.Name
		}
		instructions = init.Instructions
	}
	b.srv = mcp.NewServer(&mcp.Implementation{Name: name + " (fireguild bridge)", Version: Version}, &mcp.ServerOptions{Instructions: instructions})
	if err := b.sync(ctx, cs); err != nil {
		b.Close()
		return nil, err
	}
	go b.watch()
	return b, nil
}

// session returns the running server, starting it if needed.
func (b *Bridge) session(ctx context.Context) (*mcp.ClientSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("the bridge is closed")
	}
	if b.child != nil {
		return b.child, nil
	}
	now := time.Now()
	recent := slices.DeleteFunc(b.starts, func(t time.Time) bool { return now.Sub(t) > time.Minute })
	if len(recent) >= maxStarts {
		return nil, fmt.Errorf("the local server exited %d times in a minute; check its log", len(recent))
	}
	if n := len(recent); n > 0 && now.Sub(recent[n-1]) < minRestart {
		time.Sleep(minRestart - now.Sub(recent[n-1]))
	}
	b.starts = append(recent, time.Now())
	cmd := exec.Command(b.o.Command[0], b.o.Command[1:]...)
	cmd.Env, cmd.Dir = b.o.Env, b.o.Dir
	cmd.Stderr = logWriter{b.o.Log}
	client := mcp.NewClient(&mcp.Implementation{Name: "fireguild-bridge", Version: Version}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
			go func() { // never block the client's reader, which may be starting under b.mu
				b.mu.Lock()
				b.poke()
				b.mu.Unlock()
			}()
		},
	})
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cs, err := client.Connect(cctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return nil, fmt.Errorf("starting the local server: %w", err)
	}
	b.child = cs
	b.o.Log.Info("local server started", "command", b.o.Command[0], "pid", cmd.Process.Pid)
	go func() {
		err := cs.Wait()
		b.mu.Lock()
		if b.child == cs {
			b.child = nil
		}
		closed := b.closed
		b.mu.Unlock()
		if !closed {
			b.o.Log.Warn("local server exited; it starts again on the next call", "err", err)
		}
	}()
	if b.srv != nil {
		b.poke() // a new process may list other tools
	}
	return cs, nil
}

// poke asks watch to read the tools again; b.mu is held.
func (b *Bridge) poke() {
	if b.closed {
		return
	}
	select {
	case b.refresh <- struct{}{}:
	default:
	}
}

// watch reads the tools again when the server says they changed, or after
// it restarts.
func (b *Bridge) watch() {
	for range b.refresh {
		b.mu.Lock()
		cs, closed := b.child, b.closed
		b.mu.Unlock()
		if closed {
			return
		}
		if cs == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := b.sync(ctx, cs); err != nil {
			b.o.Log.Warn("reading the local server's tools", "err", err)
		}
		cancel()
	}
}

// sync offers the server's tools as they are now.
func (b *Bridge) sync(ctx context.Context, cs *mcp.ClientSession) error {
	var tools []*mcp.Tool
	params := &mcp.ListToolsParams{}
	for page := 0; ; page++ {
		if page == 50 {
			return errors.New("the local server lists more than 50 pages of tools")
		}
		res, err := cs.ListTools(ctx, params)
		if err != nil {
			return fmt.Errorf("listing the local server's tools: %w", err)
		}
		tools = append(tools, res.Tools...)
		if res.NextCursor == "" {
			break
		}
		params.Cursor = res.NextCursor
	}
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		if t == nil || t.Name == "" || slices.Contains(names, t.Name) {
			continue
		}
		t.InputSchema = objectSchema(t.InputSchema)
		b.srv.AddTool(t, b.forward)
		names = append(names, t.Name)
	}
	b.mu.Lock()
	var gone []string
	for _, n := range b.listed {
		if !slices.Contains(names, n) {
			gone = append(gone, n)
		}
	}
	b.listed = names
	b.mu.Unlock()
	if len(gone) > 0 {
		b.srv.RemoveTools(gone...)
	}
	return nil
}

// objectSchema keeps a tool's input schema if it describes an object, as
// MCP requires; otherwise it takes any object.
func objectSchema(s any) any {
	raw, err := json.Marshal(s)
	var m map[string]any
	if err != nil || json.Unmarshal(raw, &m) != nil || m["type"] != "object" {
		return map[string]any{"type": "object"}
	}
	return m
}

// forward calls the tool on the local server. A call the server never
// answered is not sent again: it may have run.
func (b *Bridge) forward(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	cs, err := b.session(ctx)
	if err != nil {
		return errorResult(err.Error()), nil
	}
	var args any
	if req.Params != nil && len(req.Params.Arguments) > 0 {
		args = req.Params.Arguments
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: args})
	if err != nil {
		if errors.Is(err, mcp.ErrConnectionClosed) {
			b.mu.Lock()
			if b.child == cs {
				b.child = nil // do not wait for the exit to be noticed
			}
			b.mu.Unlock()
			return errorResult("the local server stopped during the call (it may or may not have run); it starts again on the next call"), nil
		}
		return errorResult(err.Error()), nil
	}
	return res, nil
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

// Handler serves /mcp (with the token) and /healthz.
func (b *Bridge) Handler() http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return b.srv }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		up := b.child != nil
		b.mu.Unlock()
		if !up {
			http.Error(w, "the local server is not running; it starts on the next call", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if b.o.Token != "" {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(b.o.Token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="fireguild-bridge"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, b.o.MaxBody)
		mcpHandler.ServeHTTP(w, r)
	})
	return mux
}

// Close stops the local server.
func (b *Bridge) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	cs := b.child
	b.child = nil
	close(b.refresh)
	b.mu.Unlock()
	if cs != nil {
		cs.Close()
	}
}

// ChildEnv is the environment the local server gets: the bridge's, without
// FireGuild's own settings (the master key, the database) and without the
// named variables (the bridge's token).
func ChildEnv(environ []string, drop ...string) []string {
	out := []string{}
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(k), "FIREGUILD_") || slices.Contains(drop, k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// logWriter passes the server's stderr to the bridge's log, line by line.
type logWriter struct{ log *slog.Logger }

func (w logWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			w.log.Info("local server", "stderr", line)
		}
	}
	return len(p), nil
}
