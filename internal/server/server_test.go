package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

type fixture struct {
	srv    *httptest.Server
	hub    *Hub
	tokens map[string]string
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// setup builds org acme (owner bob, member ana, guest gus, team mobile with
// bob as maintainer, internal project app, private project secret) and org
// other (owner eve), and publishes a required org skill in acme.
func setup(t *testing.T) *fixture {
	t.Helper()
	cfg := config.Default(t.TempDir())
	cfg.DatabaseURL = pgtest.URL(t)
	hub, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	must(t, err)
	t.Cleanup(func() { hub.Close() })
	st := hub.Store
	for _, id := range []string{"ana", "bob", "gus", "eve"} {
		_, err := st.CreateUser(store.User{ID: id})
		must(t, err)
	}
	_, err = st.CreateOrg(store.Org{Slug: "acme", AutoPublishLow: true}, "bob")
	must(t, err)
	_, err = st.CreateOrg(store.Org{Slug: "other", AutoPublishLow: true}, "eve")
	must(t, err)
	must(t, st.SetMember("acme", "ana", identity.RoleMember))
	must(t, st.SetMember("acme", "gus", identity.RoleGuest))
	must(t, st.CreateTeam("acme", "mobile", ""))
	must(t, st.SetTeamMember("acme", "mobile", "ana", identity.TeamMember))
	must(t, st.SetTeamMember("acme", "mobile", "bob", identity.TeamMaintainer))
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "app", Repos: []string{"https://github.com/acme/app"}})
	must(t, err)
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "secret", Visibility: identity.VisibilityPrivate})
	must(t, err)

	tokens := map[string]string{}
	issue := func(key string, req store.TokenRequest) {
		plain, _, err := st.CreateToken(req)
		must(t, err)
		tokens[key] = plain
	}
	issue("ana", store.TokenRequest{Org: "acme", UserID: "ana"})
	issue("ana-app", store.TokenRequest{Org: "acme", UserID: "ana", Project: "app"})
	issue("bob", store.TokenRequest{Org: "acme", UserID: "bob", Scopes: []string{identity.ScopeSkillsRead, identity.ScopeSkillsPropose, identity.ScopeSkillsReview}})
	issue("gus", store.TokenRequest{Org: "acme", UserID: "gus"})
	issue("eve", store.TokenRequest{Org: "other", UserID: "eve"})

	acme, err := hub.Org("acme")
	must(t, err)
	bob, err := st.Principal("acme", "bob")
	must(t, err)
	bob.Scopes = identity.DefaultScopes
	prop, err := acme.Proposals.Propose(bob, "org", "write-card", map[string][]byte{
		"SKILL.md":            []byte("---\nname: write-card\ndescription: Write a backlog card with acceptance criteria\nrequired: true\n---\nSteps.\n"),
		"references/guide.md": []byte("# Guide\n"),
	}, "seed")
	must(t, err)
	_, err = acme.Proposals.Approve(prop.ID, proposals.System{ID: "test"}, "")
	must(t, err)

	srv := httptest.NewServer(hub.Handler())
	t.Cleanup(srv.Close)
	return &fixture{srv: srv, hub: hub, tokens: tokens}
}

type headers struct {
	token string
	extra map[string]string
	base  http.RoundTripper
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+h.token)
	for k, v := range h.extra {
		r.Header.Set(k, v)
	}
	return h.base.RoundTrip(r)
}

func (f *fixture) connect(t *testing.T, who string, extra map[string]string) (*mcp.ClientSession, error) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   f.srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: headers{f.tokens[who], extra, http.DefaultTransport}},
		MaxRetries: -1,
	}, nil)
	if err == nil {
		t.Cleanup(func() { cs.Close() })
	}
	return cs, err
}

func (f *fixture) mustConnect(t *testing.T, who string, extra map[string]string) *mcp.ClientSession {
	t.Helper()
	cs, err := f.connect(t, who, extra)
	must(t, err)
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return res
}

func toolNames(t *testing.T, cs *mcp.ClientSession) map[string]bool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	must(t, err)
	out := map[string]bool{}
	for _, tool := range res.Tools {
		out[tool.Name] = true
	}
	return out
}

func skillFile(name, desc string) []map[string]any {
	return []map[string]any{{"path": "SKILL.md", "content": "---\nname: " + name + "\ndescription: " + desc + "\n---\nBody\n"}}
}

func TestUnauthorized(t *testing.T) {
	f := setup(t)
	resp, err := http.Post(f.srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 without token, got %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("POST", f.srv.URL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err = http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 with a wrong token, got %d", resp.StatusCode)
	}
}

func TestSkillsOverMCP(t *testing.T) {
	f := setup(t)
	ana := f.mustConnect(t, "ana", nil)

	var list listOut
	call(t, ana, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 1 || list.Skills[0].Name != "write-card" || !list.Skills[0].Required {
		t.Fatalf("unexpected list %+v", list)
	}
	uri := list.Skills[0].URI
	if uri != "skill://acme/org/write-card/SKILL.md" {
		t.Fatalf("unexpected uri %s", uri)
	}

	var read readOut
	call(t, ana, "skills_read", map[string]any{"uri": uri}, &read)
	if !strings.Contains(read.Text, "Steps.") || len(read.Manifest) != 2 || read.Digest != list.Skills[0].Digest {
		t.Fatalf("unexpected read %+v", read)
	}

	var search searchOut
	call(t, ana, "skills_search", map[string]any{"query": "backlog acceptance"}, &search)
	if len(search.Results) != 1 {
		t.Fatalf("unexpected search %+v", search)
	}

	res, err := ana.ListResources(context.Background(), nil)
	if err != nil || len(res.Resources) != 2 {
		t.Fatalf("want 2 resources, got %v %v", res, err)
	}
	rr, err := ana.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "skill://acme/org/write-card/references/guide.md"})
	if err != nil || rr.Contents[0].Text != "# Guide\n" {
		t.Fatalf("read resource: %v %+v", err, rr)
	}

	// Personal low-risk skill: published at once and visible to ana only.
	var prop map[string]any
	call(t, ana, "skills_propose", map[string]any{"name": "my-notes", "layer": "user:ana", "reason": "test", "files": skillFile("my-notes", "Personal notes")}, &prop)
	if prop["status"] != "published" {
		t.Fatalf("want published, got %v", prop)
	}
	call(t, ana, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 2 {
		t.Fatalf("ana should now see 2 skills, got %d", len(list.Skills))
	}

	// Overriding the required org skill is high risk and stays pending.
	call(t, ana, "skills_propose", map[string]any{"name": "write-card", "layer": "user:ana", "files": skillFile("write-card", "My way")}, &prop)
	if prop["status"] != "pending" || prop["risk"] != "high" {
		t.Fatalf("want pending high, got %v", prop)
	}
	if res := call(t, ana, "skills_propose", map[string]any{"name": "x-skill", "layer": "user:bob", "files": skillFile("x-skill", "x")}, nil); !res.IsError {
		t.Fatal("proposing in another user's layer must fail")
	}

	// Bob does not see ana's personal skill; as org owner he reviews her proposal.
	bob := f.mustConnect(t, "bob", nil)
	call(t, bob, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 1 {
		t.Fatalf("bob should see only the org skill, got %d", len(list.Skills))
	}
	var props proposalsOut
	call(t, bob, "skills_proposals", map[string]any{}, &props)
	if len(props.Proposals) != 1 {
		t.Fatalf("bob should see 1 pending proposal to review, got %d", len(props.Proposals))
	}
	if res := call(t, bob, "skills_read", map[string]any{"uri": "skill://acme/user/ana/my-notes/SKILL.md"}, nil); !res.IsError {
		t.Fatal("bob must not read ana's personal skill")
	}
	call(t, bob, "skills_review", map[string]any{"id": props.Proposals[0].ID, "decision": "reject", "note": "keep the org card"}, &prop)
	if prop["status"] != "rejected" {
		t.Fatalf("want rejected, got %v", prop)
	}

	// Another organization sees nothing from acme.
	eve := f.mustConnect(t, "eve", nil)
	call(t, eve, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 0 {
		t.Fatalf("other org must not see acme skills, got %d", len(list.Skills))
	}
	if res := call(t, eve, "skills_read", map[string]any{"uri": uri}, nil); !res.IsError {
		t.Fatal("other org must not read acme skills")
	}
}

func TestProjectsAndScopes(t *testing.T) {
	f := setup(t)

	// The review tool only exists for tokens with skills:review.
	if toolNames(t, f.mustConnect(t, "ana", nil))["skills_review"] {
		t.Fatal("ana's token has no skills:review scope")
	}
	if !toolNames(t, f.mustConnect(t, "bob", nil))["skills_review"] {
		t.Fatal("bob's token has skills:review")
	}

	// Projects: ana sees app (internal) but not secret (private).
	ana := f.mustConnect(t, "ana", nil)
	var projects projectsOut
	call(t, ana, "projects_list", map[string]any{}, &projects)
	if len(projects.Projects) != 1 || projects.Projects[0].Slug != "app" || projects.Projects[0].Role != identity.ProjectContributor {
		t.Fatalf("unexpected projects %+v", projects)
	}
	if _, err := f.connect(t, "ana", map[string]string{HeaderProject: "secret"}); err == nil {
		t.Fatal("a session must not open in a project without access")
	}

	// A project skill, proposed in the project session and approved by bob.
	inApp := f.mustConnect(t, "ana", map[string]string{HeaderRepo: "git@github.com:acme/app.git"})
	var me identity.Principal
	call(t, inApp, "whoami", map[string]any{}, &me)
	if me.Project != "app" {
		t.Fatalf("project should come from the repo header, got %q", me.Project)
	}
	var prop map[string]any
	call(t, inApp, "skills_propose", map[string]any{"name": "release-app", "layer": "project:app", "files": skillFile("release-app", "Release the app")}, &prop)
	if prop["status"] != "pending" {
		t.Fatalf("project proposals wait for review, got %v", prop)
	}
	bob := f.mustConnect(t, "bob", nil)
	call(t, bob, "skills_review", map[string]any{"id": prop["id"], "decision": "approve"}, &prop)
	if prop["status"] != "published" {
		t.Fatalf("want published, got %v", prop)
	}

	var list listOut
	call(t, f.mustConnect(t, "ana", map[string]string{HeaderProject: "app"}), "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 2 {
		t.Fatalf("inside app ana sees the org and project skills, got %+v", list.Skills)
	}
	call(t, f.mustConnect(t, "ana", nil), "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 1 {
		t.Fatalf("outside the project its skills are hidden, got %d", len(list.Skills))
	}

	// A token pinned to app always lands in app and cannot switch.
	call(t, f.mustConnect(t, "ana-app", nil), "whoami", map[string]any{}, &me)
	if me.Project != "app" || me.PinnedProject != "app" {
		t.Fatalf("pinned token: %+v", me)
	}
	if _, err := f.connect(t, "ana-app", map[string]string{HeaderProject: "secret"}); err == nil {
		t.Fatal("a pinned token cannot open another project")
	}

	// Guests only see what was granted to them.
	gus := f.mustConnect(t, "gus", nil)
	call(t, gus, "projects_list", map[string]any{}, &projects)
	if len(projects.Projects) != 0 {
		t.Fatalf("guest without grants sees no project, got %+v", projects)
	}
	if res := call(t, gus, "skills_propose", map[string]any{"name": "x-skill", "layer": "org", "files": skillFile("x-skill", "x")}, nil); !res.IsError {
		t.Fatal("guests cannot propose org skills")
	}
	must(t, f.hub.Store.Grant("acme", "secret", "user:gus", identity.ProjectReader))
	call(t, f.mustConnect(t, "gus", nil), "projects_list", map[string]any{}, &projects)
	if len(projects.Projects) != 1 || projects.Projects[0].Slug != "secret" {
		t.Fatalf("guest with a grant sees that project, got %+v", projects)
	}

	// Disabling a user cuts access on the next request.
	must(t, f.hub.Store.SetUserDisabled("ana", true))
	if _, err := f.connect(t, "ana", nil); err == nil {
		t.Fatal("disabled users must be refused")
	}
}
