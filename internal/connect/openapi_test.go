package connect

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const issuesSpec = `openapi: 3.0.3
info: {title: Issues, version: "1"}
servers:
  - url: /v1
paths:
  /issues/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}, description: The issue key.}
    get:
      operationId: getIssue
      summary: Read an issue.
      parameters:
        - {name: expand, in: query, schema: {type: array, items: {type: string}}}
        - {name: X-Trace, in: header, schema: {type: string}}
        - {name: Authorization, in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}
      responses:
        200: {description: ok}
    delete:
      responses:
        204: {description: gone}
  /issues:
    post:
      operationId: createIssue
      summary: Create an issue.
      requestBody:
        required: true
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Issue'}
      responses:
        201: {description: created}
  /upload:
    post:
      operationId: uploadFile
      requestBody:
        required: true
        content:
          multipart/form-data:
            schema: {type: object}
      responses:
        200: {description: ok}
components:
  schemas:
    Issue:
      type: object
      required: [title]
      properties:
        title: {type: string, example: Login fails}
        parent: {$ref: '#/components/schemas/Issue'}
`

// issuesAPI is a fake HTTP API with its OpenAPI document.
type issuesAPI struct {
	mu   sync.Mutex
	spec string
	reqs []*http.Request
	body []string
	srv  *httptest.Server
}

func newIssuesAPI(t *testing.T, elsewhere string) *issuesAPI {
	a := &issuesAPI{spec: issuesSpec}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi.yaml" {
			a.mu.Lock()
			io.WriteString(w, a.spec)
			a.mu.Unlock()
			return
		}
		b, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.reqs = append(a.reqs, r)
		a.body = append(a.body, string(b))
		a.mu.Unlock()
		auth := r.Header.Get("Authorization") + r.Header.Get("X-Api-Key")
		if auth != "Bearer api-token" && auth != "ana-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/v1/issues/redir":
			http.Redirect(w, r, elsewhere, http.StatusFound)
		case r.URL.Path == "/v1/issues/missing":
			http.Error(w, `{"error":"no such issue"}`, http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/issues":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(201)
			io.WriteString(w, `{"id":"ISS-9"}`)
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"ISS-1","path":"`+r.URL.EscapedPath()+`"}`)
		}
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *issuesAPI) last() (*http.Request, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reqs[len(a.reqs)-1], a.body[len(a.body)-1]
}

func TestOpenAPI(t *testing.T) {
	ctx := context.Background()
	svc, st := setup(t)
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = append(leaked, r.Header.Get("Authorization"))
	}))
	defer other.Close()
	api := newIssuesAPI(t, other.URL+"/steal")
	specURL := api.srv.URL + "/openapi.yaml"

	if _, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, URL: specURL, Auth: AuthUser}, "bob", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("OAuth on an OpenAPI connector: %v", err)
	}
	if _, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, Spec: `swagger: "2.0"`}, "bob", true); err == nil || !strings.Contains(err.Error(), "Swagger 2.0") {
		t.Fatalf("Swagger 2.0: %v", err)
	}
	if _, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, Spec: "openapi: 3.1.0\npaths: {}\n"}, "bob", true); err == nil || !strings.Contains(err.Error(), "names no server") {
		t.Fatalf("no server: %v", err)
	}
	c, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, URL: specURL, Auth: AuthOrg, Secret: "api-token"}, "bob", true)
	must(t, err)
	if c.BaseURL != api.srv.URL+"/v1" || c.Destination() != c.BaseURL || c.HasSpec {
		t.Fatalf("saved: %+v", c)
	}
	res, err := svc.Sync(ctx, "acme", "issues", "")
	must(t, err)
	if res.Tools != 3 || strings.Join(res.Skipped, ",") != "uploadFile" {
		t.Fatalf("sync: %+v", res)
	}
	tools, err := svc.Tools(ctx, "acme", "issues")
	must(t, err)
	byName := map[string]Tool{}
	for _, tl := range tools {
		byName[tl.Name] = tl
	}
	get, create, del := byName["getIssue"], byName["createIssue"], byName["delete_issues_id"]
	if get.Op == nil || get.Op.Method != "GET" || !get.ReadOnly() || create.ReadOnly() || del.Op == nil || del.Op.Method != "DELETE" {
		t.Fatalf("tools: %+v", tools)
	}
	schema := string(get.InputSchema)
	if !strings.Contains(schema, `"X-Trace"`) || strings.Contains(schema, "Authorization") || strings.Contains(schema, "session") || !strings.Contains(schema, `"required":["id"]`) {
		t.Fatalf("getIssue schema: %s", schema)
	}
	if s := string(create.InputSchema); !strings.Contains(s, `"title"`) || strings.Contains(s, "$ref") || strings.Contains(s, "example") || !strings.Contains(s, `"required":["body"]`) {
		t.Fatalf("createIssue schema: %s", s)
	}
	if !strings.Contains(get.Description, "GET /issues/{id}") {
		t.Fatalf("description: %q", get.Description)
	}

	_, err = svc.SetTools(ctx, "acme", "issues", nil, true)
	must(t, err)
	_, err = svc.SetPolicies(ctx, "acme", "issues", map[string]string{"createIssue": PolicyAllow})
	must(t, err)
	must(t, svc.Grant(ctx, "acme", "issues", GrantUser, "ana", "bob"))
	ana, err := st.Principal("acme", "ana")
	must(t, err)
	call := func(tool, args string) string {
		t.Helper()
		out, err := svc.Call(ctx, ana, "issues__"+tool, json.RawMessage(args), CallInfo{})
		if err != nil {
			return "err: " + err.Error()
		}
		b, _ := json.Marshal(out)
		if out.IsError {
			return "tool error: " + string(b)
		}
		return string(b)
	}

	out := call("getIssue", `{"id":"ISS 1/2","expand":["a","b"],"X-Trace":"t-1"}`)
	r, _ := api.last()
	if r.URL.EscapedPath() != "/v1/issues/ISS%201%2F2" || r.URL.RawQuery != "expand=a&expand=b" || r.Header.Get("X-Trace") != "t-1" || r.Header.Get("Authorization") != "Bearer api-token" {
		t.Fatalf("request: %s %s %v", r.URL.EscapedPath(), r.URL.RawQuery, r.Header)
	}
	if !strings.Contains(out, `"structuredContent":{"id":"ISS-1"`) {
		t.Fatalf("result: %s", out)
	}
	out = call("createIssue", `{"body":{"title":"Login fails"}}`)
	r, body := api.last()
	if r.Method != "POST" || body != `{"title":"Login fails"}` || r.Header.Get("Content-Type") != "application/json" || !strings.Contains(out, "ISS-9") {
		t.Fatalf("create: %s %q %s", r.Method, body, out)
	}
	for args, want := range map[string]string{
		`{"id":"x","Authorization":"Bearer mine"}`: `unknown argument \"Authorization\"`,
		`{"id":".."}`:      `cannot be \"..\"`,
		`{}`:               `\"id\" is required`,
		`{"id":"missing"}`: "HTTP 404 Not Found",
	} {
		if out := call("getIssue", args); !strings.HasPrefix(out, "tool error") || !strings.Contains(out, want) {
			t.Fatalf("%s: %s", args, out)
		}
	}
	if out := call("getIssue", `{"id":"redir"}`); !strings.Contains(out, "does not follow it") || len(leaked) != 0 {
		t.Fatalf("redirect: %s, leaked %v", out, leaked)
	}

	// The document changes the operation's path and its server: the tool is
	// held, and calls still go to the base address.
	api.mu.Lock()
	api.spec = strings.Replace(strings.Replace(issuesSpec, "/issues/{id}:", "/tickets/{id}:", 1), "url: /v1", "url: "+other.URL, 1)
	api.mu.Unlock()
	res, err = svc.Sync(ctx, "acme", "issues", "")
	must(t, err)
	if strings.Join(res.Changed, ",") != "getIssue" || strings.Join(res.Gone, ",") != "delete_issues_id" {
		t.Fatalf("changed: %+v", res)
	}
	if c, _ := svc.Get(ctx, "acme", "issues"); c.BaseURL != api.srv.URL+"/v1" {
		t.Fatalf("the document moved the base address: %s", c.BaseURL)
	}
	if out := call("getIssue", `{"id":"x"}`); !strings.Contains(out, ErrDenied.Error()) {
		t.Fatalf("a changed operation is held: %s", out)
	}

	// Only an owner moves the organization's credential, and gives it again.
	if _, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, URL: specURL, BaseURL: other.URL, Auth: AuthOrg}, "gus", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an admin moved the credential: %v", err)
	}
	if _, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, URL: specURL, BaseURL: other.URL, Auth: AuthOrg}, "bob", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the credential followed a new base address: %v", err)
	}

	calls, err := svc.Calls(ctx, "acme", "issues", 20)
	must(t, err)
	var got []string
	for _, c := range calls {
		got = append(got, c.Status)
	}
	if strings.Join(got, " ") != "denied failed tool_error tool_error tool_error tool_error ok ok" {
		t.Fatalf("calls: %v", got)
	}
}

func TestOpenAPIPersonalKey(t *testing.T) {
	ctx := context.Background()
	svc, st := setup(t)
	api := newIssuesAPI(t, "http://127.0.0.1:1/")
	spec := strings.Replace(issuesSpec, "url: /v1", "url: https://ignored.example/v1", 1)
	c, err := svc.Save(ctx, "acme", Input{Slug: "issues", Kind: KindOpenAPI, Spec: spec, BaseURL: api.srv.URL + "/v1/", Auth: AuthUserKey, Header: "X-Api-Key"}, "gus", false)
	must(t, err)
	if !c.HasSpec || c.URL != "" || c.BaseURL != api.srv.URL+"/v1" || c.SyncNeedsAccount() {
		t.Fatalf("saved: %+v", c)
	}
	// An admin edits the title: the uploaded document and the base stay.
	c, err = svc.Save(ctx, "acme", Input{Slug: "issues", Title: "Issues", Kind: KindOpenAPI, Auth: AuthUserKey, Header: "X-Api-Key"}, "gus", false)
	must(t, err)
	if !c.HasSpec || c.BaseURL != api.srv.URL+"/v1" {
		t.Fatalf("edited: %+v", c)
	}
	if _, err := svc.Sync(ctx, "acme", "issues", ""); err != nil {
		t.Fatalf("reading the document needs no account: %v", err)
	}
	_, err = svc.SetTools(ctx, "acme", "issues", []string{"getIssue"}, false)
	must(t, err)
	must(t, svc.Grant(ctx, "acme", "issues", GrantTeam, "mobile", "gus"))
	ana, err := st.Principal("acme", "ana")
	must(t, err)
	if _, err := svc.Call(ctx, ana, "issues__getIssue", json.RawMessage(`{"id":"1"}`), CallInfo{}); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("without a key: %v", err)
	}
	must(t, svc.SaveKey(ctx, "acme", "issues", "ana", "ana-key"))
	out, err := svc.Call(ctx, ana, "issues__getIssue", json.RawMessage(`{"id":"1"}`), CallInfo{})
	must(t, err)
	if r, _ := api.last(); out.IsError || r.Header.Get("X-Api-Key") != "ana-key" || r.Header.Get("Authorization") != "" {
		t.Fatalf("with the key: %+v %v", out, r.Header)
	}
	must(t, svc.SaveKey(ctx, "acme", "issues", "ana", "revoked-key"))
	if _, err := svc.Call(ctx, ana, "issues__getIssue", json.RawMessage(`{"id":"1"}`), CallInfo{}); !errors.Is(err, ErrNoAccount) || !strings.Contains(err.Error(), "no longer accepts") {
		t.Fatalf("a refused key: %v", err)
	}
}
