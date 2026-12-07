package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/phmotad/fireguild/internal/bridge"
	"github.com/phmotad/fireguild/internal/server"
)

// cmdBridge serves a local (stdio) MCP server over HTTP, for the hub to
// register as a connector.
func cmdBridge(out io.Writer, args []string) error {
	i := slices.Index(args, "--")
	if i < 0 || i == len(args)-1 {
		return errors.New("bridge: give the local server's command after --, like: fireguild bridge -- npx -y @modelcontextprotocol/server-filesystem /data")
	}
	command := args[i+1:]
	fs := flag.NewFlagSet("bridge", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen := fs.String("listen", "127.0.0.1:8790", "address to listen on")
	tokenEnv := fs.String("token-env", "FIREGUILD_BRIDGE_TOKEN", "environment variable holding the token the hub sends")
	noToken := fs.Bool("insecure-no-token", false, "accept requests without a token (loopback addresses only)")
	dir := fs.String("dir", "", "the local server's working folder")
	if err := fs.Parse(args[:i]); err != nil {
		return fmt.Errorf("bridge: %w", err)
	}
	token := strings.TrimSpace(os.Getenv(*tokenEnv))
	switch {
	case *noToken && !loopback(*listen):
		return fmt.Errorf("bridge: -insecure-no-token only on a loopback address, not %s", *listen)
	case *noToken:
		token = ""
	case token == "":
		return fmt.Errorf("bridge: set $%s to a long random token (the hub sends it as the connector's organization credential), or use -insecure-no-token on a loopback address", *tokenEnv)
	case len(token) < 16:
		return fmt.Errorf("bridge: $%s is too short: use at least 16 random characters", *tokenEnv)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	bridge.Version = server.Version
	b, err := bridge.New(ctx, bridge.Options{Command: command, Env: bridge.ChildEnv(os.Environ(), *tokenEnv), Dir: *dir, Token: token, Log: log})
	if err != nil {
		return fmt.Errorf("bridge: %w", err)
	}
	defer b.Close()
	srv := &http.Server{Addr: *listen, Handler: b.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	fmt.Fprintf(out, "Bridging %s at http://%s/mcp. Register it in the hub as an MCP connector with that address and, as the organization credential, the token.\n", command[0], *listen)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
