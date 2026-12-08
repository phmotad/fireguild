package gitevents

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/secret"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
	"github.com/phmotad/fireguild/internal/tenant"
)

// model answers the summarize task, or fails with err.
type model struct {
	err    error
	prompt string
	calls  int
}

func (m *model) Complete(_ context.Context, org, task string, r llm.Request) (llm.Response, error) {
	m.calls++
	if m.err != nil {
		return llm.Response{}, m.err
	}
	m.prompt = r.Messages[0].Content
	return llm.Response{Text: "Adds retries to the payments client, because the gateway drops connections.\n\nChanges:\n- `pay/client.go`: retry with backoff", Model: "test-model"}, nil
}

type env struct {
	ctx   context.Context
	st    *store.Store
	mem   *memory.Service
	svc   *Service
	model *model
	api   *httptest.Server
	// auth is the last Authorization or PRIVATE-TOKEN header the API got.
	auth string
	// prs are the pull requests OnPR heard of.
	prs []MergedPR
}

func setup(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(pgtest.URL(t))
	must(t, err)
	t.Cleanup(func() { st.Close() })
	_, err = st.CreateUser(store.User{ID: "bob"})
	must(t, err)
	_, err = st.CreateOrg(store.Org{Slug: "acme"}, "bob")
	must(t, err)
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "site", Repos: []string{"https://github.com/acme/site"}})
	must(t, err)
	mem, err := memory.New(st.DB(), memory.Config{}, nil, nil)
	must(t, err)
	box, err := secret.New("gitevents-test-master-key-01")
	must(t, err)
	e := &env{ctx: context.Background(), st: st, mem: mem, model: &model{}}
	e.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.auth = r.Header.Get("Authorization") + r.Header.Get("PRIVATE-TOKEN")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/42/files"):
			io.WriteString(w, `[{"filename":"pay/client.go","status":"modified","additions":30,"deletions":4,"patch":"@@ -1 +1 @@\n+retry(backoff)"},
				{"filename":"pay/client_test.go","status":"added","additions":50,"deletions":0},
				{"filename":"pay/gateway.go","previous_filename":"pay/old_gateway.go","status":"renamed"}]`)
		case strings.HasSuffix(r.URL.Path, "/merge_requests/7/diffs"):
			io.WriteString(w, `[{"old_path":"db/migrate.sql","new_path":"db/migrate.sql","new_file":true,"diff":"+CREATE TABLE x;\n+CREATE INDEX y;"}]`)
		case strings.HasSuffix(r.URL.Path, "/pullRequests/9/iterations"):
			io.WriteString(w, `{"value":[{"id":1},{"id":2}]}`)
		case strings.HasSuffix(r.URL.Path, "/pullRequests/9/iterations/2/changes"):
			io.WriteString(w, `{"changeEntries":[{"changeType":"edit","item":{"path":"/src/Api.cs"}},{"changeType":"add","item":{"path":"/src","isFolder":true}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(e.api.Close)
	e.svc = New(st.DB(), Options{Box: box, Memory: mem, LLM: e.model, Redact: redact.Default,
		OnPR: func(_ context.Context, org string, pr MergedPR) error {
			if org == "acme" {
				e.prs = append(e.prs, pr)
			}
			return nil
		},
		Project: func(org, repo string) (string, error) {
			p, err := st.ProjectByRepo(org, repo)
			if errors.Is(err, store.ErrNotFound) {
				return "", nil
			}
			return p, err
		}})
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func github(action string, merged bool, repo, apiBase string) string {
	return fmt.Sprintf(`{"action":%q,"pull_request":{"number":42,"title":"Retry payments","body":"The gateway drops connections. token=ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"merged":%v,"html_url":"https://github.com/%[3]s/pull/42","url":"%[4]s/repos/%[3]s/pulls/42","merge_commit_sha":"9f2c1e4b7a6d5c3b2a1f0e9d8c7b6a5f4e3d2c1b",
		"merged_at":"2026-12-07T10:00:00Z","user":{"login":"ana"},"merged_by":{"login":"bob"},"head":{"ref":"eng-123-retry"},"base":{"ref":"main"},
		"additions":80,"deletions":4,"changed_files":2},"repository":{"html_url":"https://github.com/%[3]s"}}`, action, merged, repo, apiBase)
}

func sign(secret, body string) http.Header {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return http.Header{"X-Github-Event": {"pull_request"}, "X-Hub-Signature-256": {"sha256=" + hex.EncodeToString(mac.Sum(nil))}}
}

func (e *env) item(t *testing.T, id string) memory.Detail {
	t.Helper()
	p, err := e.st.Principal("acme", "bob")
	must(t, err)
	d, err := e.mem.Get(e.ctx, p, id)
	must(t, err)
	return d
}

func TestGitHubMerge(t *testing.T) {
	e := setup(t)
	if _, err := e.svc.Receive(e.ctx, "acme", GitHub, nil, []byte("{}")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no webhook yet: %v", err)
	}
	sec, err := e.svc.Enable(e.ctx, "acme", GitHub, "bob")
	must(t, err)
	must(t, e.svc.SetToken(e.ctx, "acme", GitHub, "ghp_readonlytokenreadonlytoken0000000", "bob"))

	body := github("closed", true, "acme/site", e.api.URL)
	if _, err := e.svc.Receive(e.ctx, "acme", GitHub, sign("wrong", body), []byte(body)); !errors.Is(err, ErrSignature) {
		t.Fatalf("wrong secret: %v", err)
	}
	if _, err := e.svc.Receive(e.ctx, "other", GitHub, sign(sec, body), []byte(body)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another org: %v", err)
	}
	ping := http.Header{"X-Github-Event": {"ping"}, "X-Hub-Signature-256": sign(sec, `{}`)["X-Hub-Signature-256"]}
	if rec, err := e.svc.Receive(e.ctx, "acme", GitHub, ping, []byte(`{}`)); err != nil || rec.Status != "skipped" {
		t.Fatalf("ping: %+v %v", rec, err)
	}
	opened := github("opened", false, "acme/site", e.api.URL)
	if rec, err := e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, opened), []byte(opened)); err != nil || rec.Status != "skipped" {
		t.Fatalf("opened: %+v %v", rec, err)
	}
	rec, err := e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, body), []byte(body))
	if err != nil || rec.Status != "queued" {
		t.Fatalf("merged: %+v %v", rec, err)
	}
	if again, err := e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, body), []byte(body)); err != nil || again.Status != "duplicate" {
		t.Fatalf("redelivery: %+v %v", again, err)
	}
	// Cards hear of every state, the body masked; a ping is no pull request.
	if len(e.prs) != 3 || e.prs[0].State != StateOpen || e.prs[1].State != StateMerged || e.prs[0].Source != "eng-123-retry" ||
		strings.Contains(e.prs[1].Body, "ghp_abcdefghij") || e.prs[1].MergedBy != "bob" {
		t.Fatalf("OnPR: %+v", e.prs)
	}
	labeled := github("labeled", false, "acme/site", e.api.URL)
	if rec, err := e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, labeled), []byte(labeled)); err != nil || rec.Status != "skipped" || len(e.prs) != 3 {
		t.Fatalf("labeled: %+v %v", rec, err)
	}
	closed := github("closed", false, "acme/site", e.api.URL)
	if rec, err := e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, closed), []byte(closed)); err != nil || rec.Status != "skipped" || e.prs[3].State != StateClosed {
		t.Fatalf("closed without merging: %+v %v", rec, err)
	}

	n, err := e.svc.ProcessPending(e.ctx)
	if err != nil || n != 1 {
		t.Fatalf("process: %d %v", n, err)
	}
	ds, err := e.svc.Deliveries(e.ctx, "acme", 10)
	must(t, err)
	d := ds[0]
	if d.Status != StatusDone || d.Project != "site" || d.ItemID == "" || !strings.Contains(d.Note, "summarized by test-model") {
		t.Fatalf("delivery: %+v", d)
	}
	if e.auth != "Bearer ghp_readonlytokenreadonlytoken0000000" {
		t.Fatalf("files read with the hook's token, got %q", e.auth)
	}
	if strings.Contains(e.model.prompt, "ghp_abcdefghij") || !strings.Contains(e.model.prompt, "retry(backoff)") {
		t.Fatalf("prompt (masked, with the diff): %s", e.model.prompt)
	}
	it := e.item(t, d.ItemID)
	pv := it.Item.Provenance
	if it.Item.Kind != "pr_summary" || it.Item.Layer != "episodic" || it.Item.Project != "site" || it.Item.Status != "active" ||
		it.Item.Title != "site#42: Retry payments" || !strings.Contains(it.Item.Body, "Adds retries") ||
		!strings.Contains(it.Item.Body, "`eng-123-retry` → `main`") || !strings.Contains(it.Item.Body, "2 files, +80 −4") ||
		pv.CardID != "ENG-123" || pv.PRURL != "https://github.com/acme/site/pull/42" || len(pv.Files) != 3 || pv.CommitSHA == "" {
		t.Fatalf("item: %+v", it.Item)
	}
	if len(it.Edges) == 0 {
		t.Fatalf("no links to files, PR or card: %+v", it.Edges)
	}
	// The curation learns which files moved: a rename under its old name,
	// nothing for added files.
	var changes []string
	rows, err := e.st.DB().QueryContext(admin, `SELECT path || ':' || change || ':' || lines FROM repo_file_changes WHERE org = 'acme' AND project = 'site' ORDER BY path`)
	must(t, err)
	for rows.Next() {
		var c string
		must(t, rows.Scan(&c))
		changes = append(changes, c)
	}
	rows.Close()
	if strings.Join(changes, " ") != "pay/client.go:modified:34 pay/old_gateway.go:renamed:0" {
		t.Fatalf("file changes: %v", changes)
	}
}

func TestUnlinkedRepoAndRetry(t *testing.T) {
	e := setup(t)
	e.model.err = llm.ErrNotConfigured
	sec, err := e.svc.Enable(e.ctx, "acme", GitHub, "bob")
	must(t, err)
	body := github("closed", true, "acme/mobile", "") // no API: no files
	_, err = e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, body), []byte(body))
	must(t, err)
	_, err = e.svc.ProcessPending(e.ctx)
	must(t, err)
	ds, _ := e.svc.Deliveries(e.ctx, "acme", 10)
	if ds[0].Status != StatusIgnored || !strings.Contains(ds[0].Note, "github.com/acme/mobile is not linked") {
		t.Fatalf("unlinked: %+v", ds[0])
	}
	if err := e.svc.Retry(e.ctx, "acme", 999); !errors.Is(err, ErrInvalid) {
		t.Fatalf("retry unknown: %v", err)
	}
	must(t, e.st.AddRepo("acme", "site", "git@github.com:acme/mobile.git"))
	must(t, e.svc.Retry(e.ctx, "acme", ds[0].ID))
	_, err = e.svc.ProcessPending(e.ctx)
	must(t, err)
	ds, _ = e.svc.Deliveries(e.ctx, "acme", 10)
	if ds[0].Status != StatusDone || !strings.Contains(ds[0].Note, "without a model") {
		t.Fatalf("after linking: %+v", ds[0])
	}
	it := e.item(t, ds[0].ItemID).Item
	if !strings.Contains(it.Body, "The gateway drops connections.") || strings.Contains(it.Body, "ghp_abcdefghij") {
		t.Fatalf("plain summary from the masked description: %s", it.Body)
	}
}

func TestGitLabAndAzure(t *testing.T) {
	e := setup(t)
	e.model.err = errors.New("provider down")
	_, err := e.st.CreateProject(store.Project{Org: "acme", Slug: "db", Repos: []string{"https://gitlab.example.com/acme/db"}})
	must(t, err)
	_, err = e.st.CreateProject(store.Project{Org: "acme", Slug: "api", Repos: []string{"https://acme@dev.azure.com/acme/shop/_git/api"}})
	must(t, err)

	// GitLab: the secret is a header; the merged MR's diffs need the token.
	glSecret, err := e.svc.Enable(e.ctx, "acme", GitLab, "bob")
	must(t, err)
	must(t, e.svc.SetToken(e.ctx, "acme", GitLab, "glpat-readonly-token-000000", "bob"))
	gl := strings.ReplaceAll(`{"object_kind":"merge_request","user":{"username":"bob"},"project":{"id":5,"web_url":"{{api}}/acme/db"},
		"object_attributes":{"iid":7,"title":"Add orders table (AB#77)","description":"New table.","state":"merged","action":"merge",
		"url":"{{api}}/acme/db/-/merge_requests/7","source_branch":"orders","target_branch":"main","merge_commit_sha":"abc"}}`, "{{api}}", e.api.URL)
	// The repository is the web address on the API host; link it too.
	must(t, e.st.AddRepo("acme", "db", e.api.URL+"/acme/db"))
	h := http.Header{"X-Gitlab-Event": {"Merge Request Hook"}, "X-Gitlab-Token": {"nope"}}
	if _, err := e.svc.Receive(e.ctx, "acme", GitLab, h, []byte(gl)); !errors.Is(err, ErrSignature) {
		t.Fatalf("gitlab wrong token: %v", err)
	}
	h.Set("X-Gitlab-Token", glSecret)
	if rec, err := e.svc.Receive(e.ctx, "acme", GitLab, h, []byte(gl)); err != nil || rec.Status != "queued" {
		t.Fatalf("gitlab: %+v %v", rec, err)
	}

	// Azure DevOps: basic authentication; the files come from the last iteration.
	azSecret, err := e.svc.Enable(e.ctx, "acme", Azure, "bob")
	must(t, err)
	must(t, e.svc.SetToken(e.ctx, "acme", Azure, "azure-pat-readonly-0000", "bob"))
	az := strings.ReplaceAll(`{"eventType":"git.pullrequest.updated","resource":{"pullRequestId":9,"status":"completed","title":"Expose orders API",
		"description":"","sourceRefName":"refs/heads/feature/orders","targetRefName":"refs/heads/main","createdBy":{"displayName":"Ana"},
		"lastMergeCommit":{"commitId":"def"},"repository":{"url":"{{api}}/acme/shop/_apis/git/repositories/r1",
		"webUrl":"https://dev.azure.com/acme/shop/_git/api","remoteUrl":"https://acme@dev.azure.com/acme/shop/_git/api"}}}`, "{{api}}", e.api.URL)
	ah := http.Header{"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("any:"+azSecret))}}
	if rec, err := e.svc.Receive(e.ctx, "acme", Azure, ah, []byte(az)); err != nil || rec.Status != "queued" {
		t.Fatalf("azure: %+v %v", rec, err)
	}

	if n, err := e.svc.ProcessPending(e.ctx); err != nil || n != 2 {
		t.Fatalf("process: %d %v", n, err)
	}
	ds, _ := e.svc.Deliveries(e.ctx, "acme", 10)
	got := map[string]memory.Item{}
	for _, d := range ds {
		if d.Status != StatusDone || !strings.Contains(d.Note, "provider down") {
			t.Fatalf("delivery: %+v", d)
		}
		got[d.Provider] = e.item(t, d.ItemID).Item
	}
	if g := got[GitLab]; g.Project != "db" || g.Provenance.CardID != "AB#77" || len(g.Provenance.Files) != 1 || !strings.Contains(g.Body, "`db/migrate.sql` (added)") {
		t.Fatalf("gitlab item: %+v", g)
	}
	if a := got[Azure]; a.Project != "api" || a.Title != "api#9: Expose orders API" || len(a.Provenance.Files) != 1 || a.Provenance.Files[0] != "src/Api.cs" ||
		a.Provenance.PRURL != "https://dev.azure.com/acme/shop/_git/api/pullrequest/9" {
		t.Fatalf("azure item: %+v", a)
	}
}

func TestNeedsMasterKey(t *testing.T) {
	e := setup(t)
	none, _ := secret.New("")
	e.svc.box = none
	if _, err := e.svc.Enable(e.ctx, "acme", GitHub, "bob"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := e.svc.Enable(e.ctx, "acme", "bitbucket", "bob"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown provider: %v", err)
	}
}

func TestCardID(t *testing.T) {
	for _, c := range []struct {
		m    MergedPR
		want string
	}{
		{MergedPR{Source: "feature/eng-42-retry"}, "ENG-42"},
		{MergedPR{Source: "fix", Title: "Fix login (AB#311)"}, "AB#311"},
		{MergedPR{Source: "fix", Title: "Fix login", Body: "Closes PAY-9"}, "PAY-9"},
		{MergedPR{Source: "fix", Title: "Fix login"}, ""},
	} {
		if got := cardID(c.m); got != c.want {
			t.Errorf("%+v: %q, want %q", c.m, got, c.want)
		}
	}
}

func TestFailureBacksOff(t *testing.T) {
	e := setup(t)
	sec, err := e.svc.Enable(e.ctx, "acme", GitHub, "bob")
	must(t, err)
	body := github("closed", true, "acme/site", "")
	_, err = e.svc.Receive(e.ctx, "acme", GitHub, sign(sec, body), []byte(body))
	must(t, err)
	e.svc.project = func(org, repo string) (string, error) { return "", errors.New("database is down") }
	for i := 1; i <= maxAttempts; i++ {
		if _, err := e.st.DB().ExecContext(admin, `UPDATE git_deliveries SET next_at=0`); err != nil {
			t.Fatal(err)
		}
		if n, err := e.svc.ProcessPending(e.ctx); err != nil || n != 1 {
			t.Fatalf("attempt %d: %d %v", i, n, err)
		}
		ds, _ := e.svc.Deliveries(e.ctx, "acme", 1)
		want := StatusPending
		if i == maxAttempts {
			want = StatusFailed
		}
		if ds[0].Status != want || ds[0].Attempts != i || ds[0].Error != "database is down" {
			t.Fatalf("attempt %d: %+v", i, ds[0])
		}
		if n, _ := e.svc.ProcessPending(e.ctx); n != 0 {
			t.Fatalf("attempt %d: retried before its time", i)
		}
	}
	e.svc.project = func(string, string) (string, error) { return "site", nil }
	ds, _ := e.svc.Deliveries(e.ctx, "acme", 1)
	must(t, e.svc.Retry(e.ctx, "acme", ds[0].ID))
	_, err = e.svc.ProcessPending(e.ctx)
	must(t, err)
	if ds, _ = e.svc.Deliveries(e.ctx, "acme", 1); ds[0].Status != StatusDone || ds[0].Error != "" {
		t.Fatalf("after retry: %+v", ds[0])
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
