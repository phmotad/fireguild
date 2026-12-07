package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/secret"
)

type ticketIn struct {
	Title string `json:"title"`
}

type ticketOut struct {
	ID string `json:"id"`
}

// TestConnectors: Bob (owner) registers a tracker with the organization's
// token in the panel, enables one tool and grants it to project app; Ana's
// agent calls it in a session of app, not outside it; the call is recorded.
func TestConnectors(t *testing.T) {
	t.Setenv(secret.EnvKey, "a test master key, long enough")
	var mu sync.Mutex
	var seen []string
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "tracker", Version: "1"}, nil)
		mcp.AddTool(s, &mcp.Tool{Name: "create_ticket", Description: "Create a ticket."}, func(_ context.Context, _ *mcp.CallToolRequest, in ticketIn) (*mcp.CallToolResult, ticketOut, error) {
			if in.Title == "" {
				return nil, ticketOut{}, errors.New("a title is required")
			}
			return nil, ticketOut{ID: "T-7"}, nil
		})
		mcp.AddTool(s, &mcp.Tool{Name: "delete_project", Description: "Delete a project."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ticketOut, error) {
			return nil, ticketOut{}, nil
		})
		return s
	}, nil)
	tracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("X-Api-Key"))
		mu.Unlock()
		if r.Header.Get("X-Api-Key") != "tracker-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer tracker.Close()

	f := setup(t)
	bob, ana := f.signIn(t, "bob"), f.signIn(t, "ana")
	if code, _ := ana.post("/panel/o/acme/connectors", url.Values{"action": {"add"}, "slug": {"tracker"}, "url": {tracker.URL}}); code != http.StatusForbidden {
		t.Fatalf("a member added a connector: %d", code)
	}
	_, page := bob.post("/panel/o/acme/connectors", url.Values{"action": {"add"}, "slug": {"tracker"}, "title": {"Tracker"}, "url": {tracker.URL},
		"auth": {"org"}, "header": {"X-Api-Key"}, "secret": {"tracker-secret"}})
	if !strings.Contains(page, "2 tools found") || strings.Contains(page, "tracker-secret") || !strings.Contains(page, "tracker__delete_project") {
		t.Fatalf("add: %s", page)
	}
	_, page = bob.post("/panel/o/acme/connectors/tracker", url.Values{"action": {"tools"}, "tool": {"create_ticket"}})
	if !strings.Contains(page, "1 tool enabled") {
		t.Fatalf("tools: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/connectors/tracker", url.Values{"action": {"grant"}, "grant": {"project:app"}}); !strings.Contains(page, "Granted to project app") {
		t.Fatalf("grant: %s", page)
	}

	names := func(cs *mcp.ClientSession) string {
		res, err := cs.ListTools(context.Background(), nil)
		must(t, err)
		var out []string
		for _, tl := range res.Tools {
			if strings.Contains(tl.Name, "__") {
				out = append(out, tl.Name)
			}
		}
		return strings.Join(out, ",")
	}
	if got := names(f.mustConnect(t, "ana", nil)); got != "" {
		t.Fatalf("outside project app: %s", got)
	}
	if got := names(f.mustConnect(t, "gus", nil)); got != "" {
		t.Fatalf("a guest: %s", got)
	}
	cs := f.mustConnect(t, "ana-app", nil)
	if got := names(cs); got != "tracker__create_ticket" {
		t.Fatalf("in project app: %s", got)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "tracker__create_ticket", Arguments: map[string]any{"title": "Login fails"}})
	must(t, err)
	if res.IsError || !strings.Contains(textOf(res)+jsonOf(t, res.StructuredContent), "T-7") {
		t.Fatalf("call: %+v", res)
	}

	// Revoked mid-session: the next call is refused.
	if _, page = bob.post("/panel/o/acme/connectors/tracker", url.Values{"action": {"revoke"}, "grant": {"project:app"}}); !strings.Contains(page, "removed") {
		t.Fatalf("revoke: %s", page)
	}
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "tracker__create_ticket", Arguments: map[string]any{"title": "Again"}})
	must(t, err)
	if !res.IsError || !strings.Contains(textOf(res), "no longer available") {
		t.Fatalf("after revoke: %+v", res)
	}
	mu.Lock()
	for _, k := range seen {
		if k != "tracker-secret" {
			t.Fatalf("a call without the organization's key: %q", k)
		}
	}
	mu.Unlock()

	_, page = bob.get("/panel/o/acme/connectors/tracker")
	if !strings.Contains(page, "as the organization") || !strings.Contains(page, ">ok<") || !strings.Contains(page, ">denied<") || strings.Contains(page, "tracker-secret") {
		t.Fatalf("calls: %s", page)
	}
	// Ana sees what is granted to her, and no settings.
	must(t, f.hub.Connect.Grant(context.Background(), "acme", "tracker", "team", "mobile", "bob"))
	if _, page = ana.get("/panel/o/acme/connectors"); !strings.Contains(page, "team mobile") || !strings.Contains(page, "tracker__create_ticket") || strings.Contains(page, "All connectors") {
		t.Fatalf("Ana's page: %s", page)
	}
	if code, _ := ana.get("/panel/o/acme/connectors/tracker"); code != http.StatusForbidden {
		t.Fatalf("Ana opened the settings: %d", code)
	}
	// A token without connectors:use sees nothing.
	if got := names(f.mustConnect(t, "bob", nil)); got != "" {
		t.Fatalf("bob's token lacks connectors:use: %s", got)
	}
}

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func jsonOf(t *testing.T, v any) string {
	b, err := json.Marshal(v)
	must(t, err)
	return string(b)
}
