package server

import (
	"context"
	"encoding/json"
	"flag"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/contract"
	"github.com/phmotad/fireguild/internal/gitevents"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/metrics"
	"github.com/phmotad/fireguild/internal/store"
)

// update rewrites the frozen contracts: go test ./... -run Contract -update.
// Do it only for compatible changes (new tools or optional fields), or
// for a breaking one in a major release (docs/versioning.md).
var update = flag.Bool("update", false, "rewrite the frozen contracts in testdata")

type toolContract struct {
	Input  map[string]any `json:"input"`
	Output map[string]any `json:"output,omitempty"`
}

func schemaMap(t *testing.T, v any) map[string]any {
	t.Helper()
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	must(t, err)
	var m map[string]any
	must(t, json.Unmarshal(b, &m))
	return m
}

// The MCP tools are API: their names and argument and result schemas.
func TestContractTools(t *testing.T) {
	f := setup(t)
	plain, _, err := f.hub.Store.CreateToken(store.TokenRequest{Org: "acme", UserID: "bob", Scopes: identity.AllScopes})
	must(t, err)
	f.tokens["bob-all"] = plain
	// A profile makes the hub offer tools_search and tools_call too.
	now := map[string]toolContract{}
	list := func(only func(string) bool) {
		cs := f.mustConnect(t, "bob-all", map[string]string{HeaderProfile: "contract"})
		res, err := cs.ListTools(context.Background(), nil)
		must(t, err)
		for _, tool := range res.Tools {
			if strings.Contains(tool.Name, "__") || !only(tool.Name) {
				continue // a connector's, not the hub's
			}
			now[tool.Name] = toolContract{Input: schemaMap(t, tool.InputSchema), Output: schemaMap(t, tool.OutputSchema)}
		}
	}
	list(func(string) bool { return true })
	// Code mode adds code_run (and hides tools_call, listed above).
	f.hub.Code = sandbox()
	f.srv = httptest.NewServer(f.hub.Handler())
	t.Cleanup(f.srv.Close)
	list(func(name string) bool { return name == "code_run" })
	contract.Frozen(t, *update, "tools.json", now, func(prev map[string]toolContract) []string {
		var out []string
		names := make([]string, 0, len(prev))
		for n := range prev {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			cur, ok := now[n]
			if !ok {
				out = append(out, "tool "+n+" was removed")
				continue
			}
			out = append(out, contract.Breaks(n+" (arguments)", prev[n].Input, cur.Input, true)...)
			out = append(out, contract.Breaks(n+" (result)", prev[n].Output, cur.Output, false)...)
		}
		return out
	})
}

// The hook events agents send (POST /hooks/{client}) and the git
// providers that post webhooks are API.
func TestContractEvents(t *testing.T) {
	events := []string{memory.EventSessionStart, memory.EventPrompt, memory.EventToolUse, memory.EventCompact, memory.EventSessionEnd}
	contract.Frozen(t, *update, "hook_events.json", events, func(prev []string) []string {
		var out []string
		for _, e := range prev {
			if !memory.KnownEvent(e) {
				out = append(out, "hook event "+e+" is no longer accepted")
			}
		}
		return out
	})
	contract.Frozen(t, *update, "webhook_providers.json", gitevents.Providers, contract.Removed("webhook provider", gitevents.Providers))
}

// publicRoutes are the HTTP endpoints agents, clients, git hosts and
// monitors call. The panel's pages are not API (docs/versioning.md).
var publicRoutes = []string{
	"GET /mcp", "POST /mcp", "DELETE /mcp",
	"POST /hooks/claude-code",
	"POST /webhooks/acme/github",
	"GET /healthz", "GET /readyz", "GET /metrics",
	"GET /.well-known/oauth-protected-resource",
	"GET /.well-known/oauth-protected-resource/mcp",
	"GET /.well-known/oauth-authorization-server",
	"GET /oauth/authorize", "POST /oauth/authorize",
	"GET /oauth/login", "POST /oauth/login", "POST /oauth/logout",
	"POST /oauth/token", "POST /oauth/register", "POST /oauth/revoke",
	"GET /oauth/connector-client",
	"GET /invite/abc", "POST /invite/abc",
}

func TestContractRoutes(t *testing.T) {
	f := setup(t)
	f.hub.Config.Metrics.Enabled = true // /metrics is part of the contract when on
	mux := f.hub.Routes()
	contract.Frozen(t, *update, "routes.json", publicRoutes, func(prev []string) []string {
		var out []string
		for _, route := range prev {
			method, path, _ := strings.Cut(route, " ")
			r := httptest.NewRequest(method, path, nil)
			if _, pattern := mux.Handler(r); pattern == "" {
				out = append(out, "route "+route+" is gone")
			}
		}
		return out
	})
}

// Metric names and their labels are API: dashboards and alerts use them.
func TestContractMetrics(t *testing.T) {
	now := metrics.Default.Describe()
	contract.Frozen(t, *update, "metrics.json", now, func(prev map[string][]string) []string {
		var out []string
		for name, labels := range prev {
			cur, ok := now[name]
			if !ok {
				out = append(out, "metric "+name+" was removed")
				continue
			}
			if strings.Join(cur, ",") != strings.Join(labels, ",") {
				out = append(out, "metric "+name+" changed its labels from "+strings.Join(labels, ",")+" to "+strings.Join(cur, ","))
			}
		}
		sort.Strings(out)
		return out
	})
}
