package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
)

const (
	anaToken  = "fg_ana_test_token"
	bobToken  = "fg_bob_test_token"
	evilToken = "fg_other_org_token"
)

func setup(t *testing.T) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	cfgYAML := `
data_dir: data
orgs:
  - slug: acme
    teams:
      - slug: mobile
        owners: [bob]
    members:
      - id: ana
        role: member
        teams: [mobile]
        token_sha256: ` + identity.HashToken(anaToken) + `
      - id: bob
        role: org_owner
        teams: [mobile]
        token_sha256: ` + identity.HashToken(bobToken) + `
  - slug: other
    members:
      - id: eve
        role: org_owner
        token_sha256: ` + identity.HashToken(evilToken) + `
`
	path := filepath.Join(dir, "fireguild.yaml")
	if err := os.WriteFile(path, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Seed an org skill directly in the repository and commit it.
	hub, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	acme := hub.Orgs["acme"]
	if _, err := acme.Proposals.Propose(identity.Principal{Org: "acme", UserID: "bob", Role: identity.RoleOrgOwner},
		"org", "write-card", map[string][]byte{
			"SKILL.md":            []byte("---\nname: write-card\ndescription: Write a backlog card with acceptance criteria\nrequired: true\n---\nSteps.\n"),
			"references/guide.md": []byte("# Guide\n"),
		}, "seed"); err != nil {
		t.Fatal(err)
	}
	pending, _ := acme.Proposals.List("pending")
	if _, err := acme.Proposals.Approve(pending[0].ID, proposalsAdmin(), ""); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.Handler())
	t.Cleanup(srv.Close)
	return srv
}

func proposalsAdmin() proposals.Approver { return proposals.Approver{ID: "test-admin", Admin: true} }

type bearer struct {
	token string
	base  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func connect(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   url + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{token, http.DefaultTransport}},
		MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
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

func TestUnauthorized(t *testing.T) {
	srv := setup(t)
	resp, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 without token, got %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 with a wrong token, got %d", resp.StatusCode)
	}
}

func TestSkillsOverMCP(t *testing.T) {
	srv := setup(t)
	ana := connect(t, srv.URL, anaToken)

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
	call(t, ana, "skills_propose", map[string]any{
		"name": "my-notes", "layer": "user:ana", "reason": "test",
		"files": []map[string]any{{"path": "SKILL.md", "content": "---\nname: my-notes\ndescription: Personal notes\n---\nBody\n"}},
	}, &prop)
	if prop["status"] != "published" {
		t.Fatalf("want published, got %v", prop)
	}
	call(t, ana, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 2 {
		t.Fatalf("ana should now see 2 skills, got %d", len(list.Skills))
	}

	// Overriding the required org skill is high risk and stays pending.
	call(t, ana, "skills_propose", map[string]any{
		"name": "write-card", "layer": "user:ana",
		"files": []map[string]any{{"path": "SKILL.md", "content": "---\nname: write-card\ndescription: My way\n---\nMine\n"}},
	}, &prop)
	if prop["status"] != "pending" || prop["risk"] != "high" {
		t.Fatalf("want pending high, got %v", prop)
	}

	// Proposing in someone else's layer fails as a tool error.
	res2 := call(t, ana, "skills_propose", map[string]any{
		"name": "x-skill", "layer": "user:bob",
		"files": []map[string]any{{"path": "SKILL.md", "content": "---\nname: x-skill\ndescription: x\n---\n"}},
	}, nil)
	if !res2.IsError {
		t.Fatal("proposing in another user's layer must fail")
	}

	// Bob does not see ana's personal skill; as org owner he sees her pending proposal.
	bob := connect(t, srv.URL, bobToken)
	call(t, bob, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 1 {
		t.Fatalf("bob should see only the org skill, got %d", len(list.Skills))
	}
	var props proposalsOut
	call(t, bob, "skills_proposals", map[string]any{}, &props)
	if len(props.Proposals) != 1 {
		t.Fatalf("bob should see 1 pending proposal to review, got %d", len(props.Proposals))
	}
	res3 := call(t, bob, "skills_read", map[string]any{"uri": "skill://acme/user/ana/my-notes/SKILL.md"}, nil)
	if !res3.IsError {
		t.Fatal("bob must not read ana's personal skill")
	}

	// Another organization sees nothing from acme.
	eve := connect(t, srv.URL, evilToken)
	call(t, eve, "skills_list", map[string]any{}, &list)
	if len(list.Skills) != 0 {
		t.Fatalf("other org must not see acme skills, got %d", len(list.Skills))
	}
	res4 := call(t, eve, "skills_read", map[string]any{"uri": uri}, nil)
	if !res4.IsError {
		t.Fatal("other org must not read acme skills")
	}
}
