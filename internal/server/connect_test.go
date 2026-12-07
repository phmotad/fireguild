package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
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
	_, page = bob.post("/panel/o/acme/connectors/tracker", url.Values{"action": {"tools"}, "policy:create_ticket": {"allow"}, "policy:delete_project": {"off"}})
	if !strings.Contains(page, "1 tool on") {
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
	if !res.IsError || !strings.Contains(textOf(res), "not available to you") {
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

// TestPersonalAccount: a connector where each person signs in. Ana's agent
// is told where to connect; she connects in the panel through the forge's
// sign-in, and her agent's calls reach the forge as her.
func TestPersonalAccount(t *testing.T) {
	t.Setenv(secret.EnvKey, "a test master key, long enough")
	var mu sync.Mutex
	codes, tokens := map[string]string{}, map[string]string{}
	mux := http.NewServeMux()
	forge := httptest.NewServer(mux)
	defer forge.Close()
	base := forge.URL
	inner := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		who, _ := r.Context().Value(whoCtx{}).(string)
		s := mcp.NewServer(&mcp.Implementation{Name: "forge", Version: "1"}, nil)
		mcp.AddTool(s, &mcp.Tool{Name: "me", Description: "Who am I."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, ticketOut, error) {
			return nil, ticketOut{ID: who}, nil
		})
		return s
	}, nil)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		who := tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		mu.Unlock()
		if who == "" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+base+`/.well-known/oauth-protected-resource/mcp"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), whoCtx{}, who)))
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": base + "/mcp", "authorization_servers": []string{base}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"registration_endpoint": base + "/register", "code_challenge_methods_supported": []string{"S256"}})
	})
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		io.WriteString(w, `{"client_id":"fg","client_secret":"fg-secret"}`)
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		codes["c-"+q.Get("login")] = q.Get("login")
		mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=c-"+q.Get("login")+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		mu.Lock()
		who := codes[r.PostForm.Get("code")]
		delete(codes, r.PostForm.Get("code"))
		tokens["at-"+who] = who
		mu.Unlock()
		if who == "" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		io.WriteString(w, `{"access_token":"at-`+who+`","token_type":"Bearer","expires_in":3600}`)
	})

	f := setup(t)
	bob, ana := f.signIn(t, "bob"), f.signIn(t, "ana")
	_, page := bob.post("/panel/o/acme/connectors", url.Values{"action": {"add"}, "slug": {"forge"}, "url": {base + "/mcp"}, "auth": {"user"}})
	if !strings.Contains(page, "Each person connects their own account") {
		t.Fatalf("add: %s", page)
	}
	connect := func(u *panelUser, login, back string) string {
		t.Helper()
		nf := &http.Client{Jar: u.c.Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/panel/o/acme/connectors/forge/account",
			strings.NewReader(url.Values{"csrf": {u.csrf}, "action": {"connect"}, "back": {back}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := nf.Do(req)
		must(t, err)
		resp.Body.Close()
		to := resp.Header.Get("Location")
		if !strings.HasPrefix(to, base+"/authorize?") {
			t.Fatalf("connect goes to %q", to)
		}
		resp, err = nf.Get(to + "&login=" + login)
		must(t, err)
		resp.Body.Close()
		cb, _ := url.Parse(resp.Header.Get("Location"))
		if cb.Path != "/panel/connectors/callback" {
			t.Fatalf("callback %q", cb)
		}
		_, page := u.get(cb.Path + "?" + cb.RawQuery)
		return page
	}
	if page := connect(bob, "bob", "connector"); !strings.Contains(page, "Your forge account is connected") {
		t.Fatalf("Bob connects: %s", page)
	}
	_, page = bob.post("/panel/o/acme/connectors/forge", url.Values{"action": {"sync"}})
	if !strings.Contains(page, "1 tool") {
		t.Fatalf("sync as Bob: %s", page)
	}
	bob.post("/panel/o/acme/connectors/forge", url.Values{"action": {"tools"}, "policy:me": {"allow"}})
	bob.post("/panel/o/acme/connectors/forge", url.Values{"action": {"grant"}, "grant": {"team:mobile"}})

	// Ana's agent sees the tool, and is told where to connect.
	cs := f.mustConnect(t, "ana", nil)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "forge__me", Arguments: map[string]any{}})
	must(t, err)
	if !res.IsError || !strings.Contains(textOf(res), "connect your forge account first: "+f.hub.Config.PublicURL+"/panel/o/acme/connectors") {
		t.Fatalf("before connecting: %+v %s", res, textOf(res))
	}
	if _, page = ana.get("/panel/o/acme/connectors"); !strings.Contains(page, "Connect my account") {
		t.Fatalf("Ana's page: %s", page)
	}
	if page := connect(ana, "ana", ""); !strings.Contains(page, "Your forge account is connected") || !strings.Contains(page, "connected") {
		t.Fatalf("Ana connects: %s", page)
	}
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "forge__me", Arguments: map[string]any{}})
	must(t, err)
	if res.IsError || !strings.Contains(jsonOf(t, res.StructuredContent), `"ana"`) {
		t.Fatalf("Ana's call: %+v %s", res, textOf(res))
	}
	_, page = bob.get("/panel/o/acme/connectors/forge")
	if !strings.Contains(page, "<td>ana</td>") || !strings.Contains(page, "as ana") || !strings.Contains(page, "no account") || strings.Contains(page, "at-ana") {
		t.Fatalf("Bob's view: %s", page)
	}
	// Someone else's callback does nothing.
	if _, page = ana.get("/panel/connectors/callback?state=forged&code=c-bob"); !strings.Contains(page, "not yours or took too long") {
		t.Fatalf("forged callback: %s", page)
	}
	if code, body := ana.get("/oauth/connector-client"); code != 200 || !strings.Contains(body, "/panel/connectors/callback") {
		t.Fatalf("client metadata: %d %s", code, body)
	}
}

type whoCtx struct{}

// TestOpenAPIConnector: an owner adds an HTTP API by pasting its OpenAPI
// document in the panel; Ana's agent calls one of its operations.
func TestOpenAPIConnector(t *testing.T) {
	t.Setenv(secret.EnvKey, "a test master key, long enough")
	var got []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":"green"}`)
	}))
	defer api.Close()
	spec := "openapi: 3.0.0\ninfo: {title: Status, version: '1'}\nservers: [{url: '" + api.URL + "/api'}]\npaths:\n  /status/{service}:\n    get:\n      operationId: getStatus\n      summary: A service's status.\n      parameters: [{name: service, in: path, required: true, schema: {type: string}}]\n      responses: {200: {description: ok}}\n"

	f := setup(t)
	bob := f.signIn(t, "bob")
	_, page := bob.post("/panel/o/acme/connectors", url.Values{"action": {"add"}, "slug": {"status"}, "kind": {"openapi"}, "spec": {spec}, "auth": {"org"}, "secret": {"status-token"}})
	if !strings.Contains(page, "1 tool found") || !strings.Contains(page, "an uploaded OpenAPI document") || !strings.Contains(page, api.URL+"/api") {
		t.Fatalf("add: %s", page)
	}
	bob.post("/panel/o/acme/connectors/status", url.Values{"action": {"tools"}, "policy:getStatus": {"allow"}})
	bob.post("/panel/o/acme/connectors/status", url.Values{"action": {"grant"}, "grant": {"team:mobile"}})

	cs := f.mustConnect(t, "ana", nil)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "status__getStatus", Arguments: map[string]any{"service": "billing"}})
	must(t, err)
	if res.IsError || !strings.Contains(jsonOf(t, res.StructuredContent), "green") {
		t.Fatalf("call: %+v %s", res, textOf(res))
	}
	if len(got) != 1 || got[0] != "GET /api/status/billing Bearer status-token" {
		t.Fatalf("the API saw %v", got)
	}
	if _, page = bob.get("/panel/o/acme/connectors"); !strings.Contains(page, "OpenAPI") {
		t.Fatalf("list: %s", page)
	}
}

// TestApprovalsAndProfiles: a tool that asks waits for Ana's OK, in the
// panel or in her client; a profile lists some tools and search finds the
// rest.
func TestApprovalsAndProfiles(t *testing.T) {
	t.Setenv(secret.EnvKey, "a test master key, long enough")
	var mu sync.Mutex
	var deploys []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost {
			mu.Lock()
			deploys = append(deploys, string(b))
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer api.Close()
	spec := "openapi: 3.0.0\ninfo: {title: Ops, version: '1'}\nservers: [{url: '" + api.URL + "'}]\npaths:\n" +
		"  /status/{service}:\n    get:\n      operationId: getStatus\n      summary: A service's status.\n      parameters: [{name: service, in: path, required: true, schema: {type: string}}]\n      responses: {200: {description: ok}}\n" +
		"  /deploys:\n    post:\n      operationId: createDeploy\n      summary: Deploy a service to production.\n      requestBody: {required: true, content: {application/json: {schema: {type: object}}}}\n      responses: {201: {description: ok}}\n"
	f := setup(t)
	bob, ana := f.signIn(t, "bob"), f.signIn(t, "ana")
	bob.post("/panel/o/acme/connectors", url.Values{"action": {"add"}, "slug": {"ops"}, "kind": {"openapi"}, "spec": {spec}})
	bob.post("/panel/o/acme/connectors/ops", url.Values{"action": {"tools"}, "policy:getStatus": {"allow"}, "policy:createDeploy": {"approve"}})
	bob.post("/panel/o/acme/connectors/ops", url.Values{"action": {"grant"}, "grant": {"team:mobile"}})

	// Without a way to ask in the client, the call waits for the panel.
	cs := f.mustConnect(t, "ana", nil)
	deploy := map[string]any{"body": map[string]any{"service": "billing"}}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "ops__createDeploy", Arguments: deploy})
	must(t, err)
	if !res.IsError || !strings.Contains(textOf(res), "needs your approval") || !strings.Contains(textOf(res), "/panel/o/acme/connectors#approvals") {
		t.Fatalf("before approving: %s", textOf(res))
	}
	_, page := ana.get("/panel/o/acme/connectors")
	m := regexp.MustCompile(`name="id" value="([^"]+)"`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, "Waiting for your approval") || !strings.Contains(page, "billing") {
		t.Fatalf("Ana's page: %s", page)
	}
	if _, page = bob.get("/panel/o/acme/connectors"); strings.Contains(page, "Waiting for your approval") {
		t.Fatal("Bob sees Ana's waiting call")
	}
	if _, page = ana.post("/panel/o/acme/connectors", url.Values{"action": {"approve"}, "id": {m[1]}}); !strings.Contains(page, "Approved once") {
		t.Fatalf("approve: %s", page)
	}
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "ops__createDeploy", Arguments: deploy})
	must(t, err)
	if res.IsError || len(deploys) != 1 {
		t.Fatalf("after approving: %s %v", textOf(res), deploys)
	}

	// A client that can ask: Ana answers there.
	answer := "accept"
	var asked string
	client := mcp.NewClient(&mcp.Implementation{Name: "asking", Version: "0"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = req.Params.Message
			return &mcp.ElicitResult{Action: answer}, nil
		}})
	cs2, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: f.srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: headers{f.tokens["ana"], map[string]string{HeaderProfile: "ops-read"}, http.DefaultTransport}}, MaxRetries: -1}, nil)
	must(t, err)
	defer cs2.Close()
	res, err = cs2.CallTool(context.Background(), &mcp.CallToolParams{Name: "tools_call", Arguments: map[string]any{"name": "ops__createDeploy", "arguments": map[string]any{"body": map[string]any{"service": "search"}}}})
	must(t, err)
	if res.IsError || !strings.Contains(asked, "ops__createDeploy") || !strings.Contains(asked, "search") || len(deploys) != 2 {
		t.Fatalf("asked in the client: %q %s %v", asked, textOf(res), deploys)
	}
	answer = "decline"
	res, err = cs2.CallTool(context.Background(), &mcp.CallToolParams{Name: "tools_call", Arguments: map[string]any{"name": "ops__createDeploy", "arguments": deploy}})
	must(t, err)
	if !res.IsError || !strings.Contains(textOf(res), "declined") || len(deploys) != 2 {
		t.Fatalf("declined: %s", textOf(res))
	}

	// A profile lists some tools up front; search adds the rest.
	if _, page = bob.post("/panel/o/acme/connectors", url.Values{"action": {"profile"}, "name": {"ops-read"}, "tools": {"ops__getStatus"}}); !strings.Contains(page, "Profile ops-read saved") {
		t.Fatalf("profile: %s", page)
	}
	cs3 := f.mustConnect(t, "ana", map[string]string{HeaderProfile: "ops-read"})
	names := toolNames(t, cs3)
	if !names["ops__getStatus"] || names["ops__createDeploy"] || !names["tools_search"] || !names["tools_call"] {
		t.Fatalf("profile's tools: %v", names)
	}
	var found struct {
		Tools []struct {
			Name         string `json:"name"`
			AsksApproval bool   `json:"asks_approval"`
		} `json:"tools"`
	}
	call(t, cs3, "tools_search", map[string]any{"query": "deploy to production"}, &found)
	if len(found.Tools) == 0 || found.Tools[0].Name != "ops__createDeploy" || !found.Tools[0].AsksApproval {
		t.Fatalf("search: %+v", found)
	}
	if names = toolNames(t, cs3); !names["ops__createDeploy"] {
		t.Fatalf("after search: %v", names)
	}
	// Without a profile, the few tools are all listed and there is no search.
	if names = toolNames(t, cs); !names["ops__createDeploy"] || names["tools_search"] {
		t.Fatalf("no profile: %v", names)
	}
	if _, page = bob.get("/panel/o/acme/connectors/ops"); !strings.Contains(page, "approved in the panel") || !strings.Contains(page, "approved in the client") || !strings.Contains(page, "declined") {
		t.Fatalf("Bob's record: %s", page)
	}
}
