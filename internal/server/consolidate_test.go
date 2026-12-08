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

	"github.com/phmotad/fireguild/internal/consolidate"
	"github.com/phmotad/fireguild/internal/llm"
)

func TestDailyConsolidation(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"llama3.1:8b","choices":[{"message":{"content":"{\"items\":[{\"kind\":\"gotcha\",\"title\":\"Staging resets every night\",\"body\":\"Data written to staging is gone the next morning; seed it again before tests.\",\"sources\":[1],\"confidence\":0.8}]}"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer provider.Close()
	f := setup(t)
	ctx := context.Background()
	_, err := f.hub.LLM.SaveProvider(ctx, "acme", llm.ProviderInput{Name: "house", Preset: "custom", BaseURL: provider.URL + "/v1", Local: true}, "bob")
	must(t, err)
	must(t, f.hub.LLM.SetRoute(ctx, "acme", "extract", []llm.Target{{Provider: "house", Model: "llama3.1:8b"}}))

	// Ana's working note of yesterday.
	p, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	note, err := f.hub.Memory.AppendWorking(ctx, p, "app", "Staging lost my data again overnight; had to seed it before running the tests.")
	must(t, err)
	yesterday := f.hub.Consolidation.Yesterday()
	_, err = f.hub.Store.DB().ExecContext(admin, `UPDATE memory_items SET day = $1 WHERE id = $2`, yesterday, note.Item.ID)
	must(t, err)

	ana, bob := f.signIn(t, "ana"), f.signIn(t, "bob")
	if _, page := ana.get("/panel/o/acme/memory-review"); strings.Contains(page, "Daily consolidation") {
		t.Fatal("only admins run the consolidation")
	}
	if code, _ := ana.post("/panel/o/acme/memory-review", url.Values{"action": {"consolidate"}}); code != http.StatusForbidden {
		t.Fatalf("members do not run it: %d", code)
	}
	if _, page := bob.post("/panel/o/acme/memory-review", url.Values{"action": {"consolidate"}, "day": {yesterday}}); !strings.Contains(page, "Consolidation of "+yesterday+" started") {
		t.Fatalf("run now: %s", page)
	}
	var run consolidate.Run
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		runs, err := f.hub.Consolidation.Runs(ctx, "acme", 1)
		must(t, err)
		if len(runs) == 1 && runs[0].Status != consolidate.StatusRunning {
			run = runs[0]
			break
		}
	}
	if run.Status != consolidate.StatusDone || run.Proposals != 1 || run.StartedBy != "bob" {
		t.Fatalf("run: %+v", run)
	}
	if _, page := bob.post("/panel/o/acme/memory-review", url.Values{"action": {"consolidate"}, "day": {yesterday}}); !strings.Contains(page, "already consolidated") {
		t.Fatalf("second run: %s", page)
	}

	// The proposal is Ana's until she shares it.
	_, page := ana.get("/panel/o/acme/memory-review")
	id := regexp.MustCompile(`/memory/(mem_[a-z0-9]+)">Staging resets every night`).FindStringSubmatch(page)
	if id == nil || !strings.Contains(page, "Suggested from your notes") {
		t.Fatalf("Ana's suggestions: %s", page)
	}
	if _, page = bob.get("/panel/o/acme/memory-review"); strings.Contains(page, "Staging resets") || !strings.Contains(page, "Daily consolidation") {
		t.Fatalf("Bob sees Ana's private suggestion: %s", page)
	}
	if _, page = ana.post("/panel/o/acme/memory/"+id[1], url.Values{"action": {"share"}}); !strings.Contains(page, "Shared") {
		t.Fatalf("share: %s", page)
	}
	if _, page = bob.get("/panel/o/acme/memory-review"); !strings.Contains(page, "Staging resets every night") {
		t.Fatalf("after sharing, the curator reviews it: %s", page)
	}
}
