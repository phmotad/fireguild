package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/curate"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/tenant"
)

func TestWeeklyCuration(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"best","choices":[{"message":{"content":"{\"merges\":[],\"contradictions\":[{\"items\":[1,2],\"reason\":\"10 or 50 requests per second\"}]}"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer provider.Close()
	f := setup(t)
	ctx := context.Background()
	_, err := f.hub.LLM.SaveProvider(ctx, "acme", llm.ProviderInput{Name: "house", Preset: "custom", BaseURL: provider.URL + "/v1", Local: true}, "bob")
	must(t, err)
	must(t, f.hub.LLM.SetRoute(ctx, "acme", "contradictions", []llm.Target{{Provider: "house", Model: "best"}}))

	p, err := f.hub.Store.Principal("acme", "bob")
	must(t, err)
	record := func(kind, title, body string, conf float64, files ...string) string {
		res, err := f.hub.Memory.Record(ctx, p, memory.Input{Kind: kind, Project: "app", Title: title, Body: body, Confidence: conf,
			Provenance: memory.Provenance{Files: files, Evidence: "seen in production"}})
		must(t, err)
		return res.Item.ID
	}
	record("fact", "The API rate limit is 10/s", "The partner API allows 10 requests per second.", 0.7, "partner/client.go")
	record("fact", "Partner API limit is 50/s", "We can send 50 requests per second to the partner API.", 0.7, "partner/client.go")
	oldFact := record("fact", "The staging box has 4 GB", "Staging runs on a 4 GB machine.", 0.3)
	oldDecision := record("decision", "We tried Redis for sessions", "Sessions moved to Redis, for now.", 0.3)
	long := time.Now().Add(-100 * 24 * time.Hour).Unix()
	_, err = f.hub.Store.DB().ExecContext(admin, `UPDATE memory_items SET created_at = $1, updated_at = $1 WHERE id = ANY($2)`, long, []string{oldFact, oldDecision})
	must(t, err)

	ana, bob := f.signIn(t, "ana"), f.signIn(t, "bob")
	if code, _ := ana.post("/panel/o/acme/curation", url.Values{"act": {"curate"}}); code != http.StatusForbidden {
		t.Fatalf("members do not run it: %d", code)
	}
	if _, page := bob.post("/panel/o/acme/curation", url.Values{"act": {"curate"}}); !strings.Contains(page, "Curation of "+f.hub.Curation.ThisWeek()+" started") {
		t.Fatalf("curate now: %s", page)
	}
	var run curate.Run
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		runs, err := f.hub.Curation.Runs(ctx, "acme", 1)
		must(t, err)
		if len(runs) == 1 && runs[0].Status != curate.StatusRunning {
			run = runs[0]
			break
		}
	}
	if run.Status != curate.StatusDone || run.Applied != 2 || run.Proposals != 1 || run.StartedBy != "bob" {
		t.Fatalf("run: %+v", run)
	}

	// Ana curates nothing: she sees no proposal, no metrics and no run button.
	if _, page := ana.get("/panel/o/acme/curation"); strings.Contains(page, "We tried Redis") || strings.Contains(page, "Curate now") ||
		strings.Contains(page, "Duplicates stopped") || !strings.Contains(page, "No proposal waits for you") {
		t.Fatalf("Ana sees the curation: %s", page)
	}

	// Bob: the decision's archive is high risk, so not in a batch.
	_, page := bob.get("/panel/o/acme/curation")
	m := regexp.MustCompile(`value="approve:(\d+)"`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, `<span class="badge high">High</span>`) || strings.Contains(page, `name="id" value="`+m[1]+`"`) ||
		!strings.Contains(page, "Duplicates stopped") || !strings.Contains(page, "Model cost by week") || !strings.Contains(page, `Curation</span><span class="count">1</span>`) {
		t.Fatalf("Bob's open proposals: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/curation", url.Values{"act": {"approve-selected"}, "id": {m[1]}}); !strings.Contains(page, "one at a time") {
		t.Fatalf("batch with a high-risk proposal: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/curation", url.Values{"act": {"approve:" + m[1]}}); !strings.Contains(page, "Approved.") {
		t.Fatalf("approve: %s", page)
	}

	// Applied: the contradiction and the archive, which Bob undoes.
	_, page = bob.get("/panel/o/acme/curation?status=applied")
	u := regexp.MustCompile(`value="undo:(\d+)"`).FindStringSubmatch(page)
	if u == nil || !strings.Contains(page, "10 or 50 requests per second") || !strings.Contains(page, "Archived automatically") {
		t.Fatalf("applied: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/curation?status=applied", url.Values{"act": {"undo:" + u[1]}}); !strings.Contains(page, "Restored.") {
		t.Fatalf("undo: %s", page)
	}
	for id, want := range map[string]string{oldFact: memory.StatusActive, oldDecision: memory.StatusArchived} {
		d, err := f.hub.Memory.Get(ctx, p, id)
		if err != nil || d.Item.Status != want {
			t.Fatalf("%s: %+v %v", id, d.Item.Status, err)
		}
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
