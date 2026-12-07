package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
)

func TestGitWebhooks(t *testing.T) {
	t.Setenv("FIREGUILD_SECRET_KEY", "webhook-test-master-key-0123")
	f := setup(t)
	ctx := context.Background()

	ana := f.signIn(t, "ana")
	if code, _ := ana.get("/panel/o/acme/git"); code != http.StatusForbidden {
		t.Fatalf("members do not manage webhooks: %d", code)
	}
	bob := f.signIn(t, "bob")
	_, page := bob.post("/panel/o/acme/git", url.Values{"action": {"enable"}, "provider": {"github"}})
	m := regexp.MustCompile(`fgwh_[0-9a-f]{48}`).FindString(page)
	if m == "" || !strings.Contains(page, "/webhooks/acme/github") {
		t.Fatalf("secret shown once: %s", page)
	}
	if _, page = bob.get("/panel/o/acme/git"); strings.Contains(page, m) || !strings.Contains(page, "…"+m[len(m)-4:]) {
		t.Fatal("the secret is shown only when it is created")
	}

	send := func(org, secret, body string) int {
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/webhooks/"+org+"/github", strings.NewReader(body))
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		return res.StatusCode
	}
	body := `{"action":"closed","pull_request":{"number":3,"title":"Cache the catalog","body":"Cuts the p95 in half.","merged":true,
		"html_url":"https://github.com/acme/app/pull/3","head":{"ref":"cache"},"base":{"ref":"main"},"user":{"login":"ana"}},
		"repository":{"html_url":"https://github.com/acme/app"}}`
	if code := send("acme", "wrong", body); code != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", code)
	}
	if code := send("other", m, body); code != http.StatusNotFound {
		t.Fatalf("org without the webhook: %d", code)
	}
	if code := send("acme", m, body); code != http.StatusAccepted {
		t.Fatalf("merged: %d", code)
	}
	if code := send("acme", m, body); code != http.StatusOK {
		t.Fatalf("redelivery: %d", code)
	}
	if n, err := f.hub.Git.ProcessPending(ctx); err != nil || n != 1 {
		t.Fatalf("process: %d %v", n, err)
	}

	// Ana's agent finds the merge in the project's memory.
	p, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	p.Scopes = identity.DefaultScopes
	hits, err := f.hub.Memory.Search(ctx, p, memory.Query{Text: "catalog cache", Project: "app"})
	if err != nil || len(hits) == 0 || hits[0].Kind != "pr_summary" || hits[0].Title != "app#3: Cache the catalog" {
		t.Fatalf("search: %+v %v", hits, err)
	}
	if _, page = bob.get("/panel/o/acme/git"); !strings.Contains(page, "app#3") || !strings.Contains(page, ">done<") {
		t.Fatalf("deliveries: %s", page)
	}

	events, err := f.hub.Audit.Read(func(e audit.Event) bool { return e.Org == "acme" && strings.HasPrefix(e.Action, "git.") }, 10)
	must(t, err)
	if len(events) != 1 {
		t.Fatalf("audit: %+v", events)
	}
}
