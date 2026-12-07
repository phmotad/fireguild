package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The test binary is also the local server: with BRIDGE_TEST_CHILD set it
// serves a few tools over stdio.
func TestMain(m *testing.M) {
	if os.Getenv("BRIDGE_TEST_CHILD") == "1" {
		child()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type textIn struct {
	Text string `json:"text"`
}

type textOut struct {
	Text string `json:"text"`
}

func child() {
	s := mcp.NewServer(&mcp.Implementation{Name: "files", Version: "1"}, &mcp.ServerOptions{Instructions: "Local files."})
	mcp.AddTool(s, &mcp.Tool{Name: "echo", Description: "Echo."}, func(_ context.Context, _ *mcp.CallToolRequest, in textIn) (*mcp.CallToolResult, textOut, error) {
		return nil, textOut{Text: in.Text + " (pid " + itoa(os.Getpid()) + ")"}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "env", Description: "Read a variable."}, func(_ context.Context, _ *mcp.CallToolRequest, in textIn) (*mcp.CallToolResult, textOut, error) {
		return nil, textOut{Text: "[" + os.Getenv(in.Text) + "]"}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "crash", Description: "Exit."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, textOut, error) {
		os.Exit(3)
		return nil, textOut{}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "grow", Description: "Add a tool."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, textOut, error) {
		mcp.AddTool(s, &mcp.Tool{Name: "late", Description: "Added later."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, textOut, error) {
			return nil, textOut{Text: "late"}, nil
		})
		return nil, textOut{Text: "grown"}, nil
	})
	s.Run(context.Background(), &mcp.StdioTransport{})
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connect(t *testing.T, url, token string) (*mcp.ClientSession, error) {
	t.Helper()
	cl := mcp.NewClient(&mcp.Implementation{Name: "hub", Version: "0"}, nil)
	// As the hub connects to a connector.
	return cl.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: bearer{token}},
		DisableStandaloneSSE: true, MaxRetries: -1}, nil)
}

func text(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].(*mcp.TextContent).Text
}

func names(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tl := range res.Tools {
		out = append(out, tl.Name)
	}
	return strings.Join(out, ",")
}

func TestBridge(t *testing.T) {
	ctx := context.Background()
	env := ChildEnv(append(os.Environ(), "FIREGUILD_SECRET_KEY=master", "FIREGUILD_BRIDGE_TOKEN=tok", "MY_SETTING=kept", "BRIDGE_TEST_CHILD=1"), "FIREGUILD_BRIDGE_TOKEN")
	if _, err := New(ctx, Options{Command: []string{"./does-not-exist"}}); err == nil {
		t.Fatal("a missing command started")
	}
	b, err := New(ctx, Options{Command: []string{os.Args[0], "-test.run=^$"}, Env: env, Token: "a-long-bridge-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	srv := httptest.NewServer(b.Handler())
	defer srv.Close()

	if _, err := connect(t, srv.URL+"/mcp", "wrong"); err == nil {
		t.Fatal("connected with a wrong token")
	}
	if _, err := connect(t, srv.URL+"/mcp", ""); err == nil {
		t.Fatal("connected without a token")
	}
	cs, err := connect(t, srv.URL+"/mcp", "a-long-bridge-token")
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if init := cs.InitializeResult(); init.ServerInfo.Name != "files (fireguild bridge)" || init.Instructions != "Local files." {
		t.Fatalf("initialize: %+v", init)
	}
	if got := names(t, cs); got != "crash,echo,env,grow" {
		t.Fatalf("tools: %s", got)
	}
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	first := text(t, call("echo", map[string]any{"text": "hi"}))
	if !strings.HasPrefix(first, `{"text":"hi (pid`) {
		t.Fatalf("echo: %s", first)
	}
	for v, want := range map[string]string{"FIREGUILD_SECRET_KEY": "[]", "FIREGUILD_BRIDGE_TOKEN": "[]", "MY_SETTING": "[kept]"} {
		if got := text(t, call("env", map[string]any{"text": v})); !strings.Contains(got, want) {
			t.Fatalf("%s: %s", v, got)
		}
	}

	// The server adds a tool: the bridge offers it.
	call("grow", nil)
	deadline := time.Now().Add(5 * time.Second)
	for names(t, cs) != "crash,echo,env,grow,late" {
		if time.Now().After(deadline) {
			t.Fatalf("the new tool never came: %s", names(t, cs))
		}
		time.Sleep(50 * time.Millisecond)
	}

	// The server exits: the call says so, and the next one starts it again.
	if res := call("crash", nil); !res.IsError || !strings.Contains(text(t, res), "stopped during the call") {
		t.Fatalf("crash: %+v", res)
	}
	again := text(t, call("echo", map[string]any{"text": "hi"}))
	if !strings.HasPrefix(again, `{"text":"hi (pid`) || again == first {
		t.Fatalf("restarted: %s / %s", first, again)
	}
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", err, resp)
	}
}
