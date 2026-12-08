package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/memory"
)

func TestPanelMemory(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mem := f.hub.Memory
	anaP, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	bobP, err := f.hub.Store.Principal("acme", "bob")
	must(t, err)
	dec, err := mem.Record(ctx, anaP, memory.Input{Kind: "decision", Project: "app", Title: "Send the order id as idempotency key",
		Body: "Checkout retries reuse the order id as the gateway idempotency key.", Provenance: memory.Provenance{PRURL: "https://github.com/acme/app/pull/12", Actor: "ana"}})
	must(t, err)
	draft, err := mem.Record(ctx, anaP, memory.Input{Kind: "fact", Project: "app", Title: "Gateway sandbox is slow", Body: "Sandbox calls take 3s.", Provenance: memory.Provenance{Actor: "ana"}})
	must(t, err)
	if draft.Item.Status != memory.StatusDraft {
		t.Fatalf("no evidence makes a draft: %s", draft.Item.Status)
	}
	note, err := mem.AppendWorking(ctx, bobP, "app", "Bob's private thoughts on the release.")
	must(t, err)

	ana := f.signIn(t, "ana")
	code, page := ana.get("/panel/o/acme/memory")
	if code != http.StatusOK || !strings.Contains(page, "Send the order id") || strings.Contains(page, "Gateway sandbox") ||
		strings.Contains(page, "private thoughts") || !strings.Contains(page, ">Browse<") || strings.Contains(page, "memory-eval") {
		t.Fatalf("browse (%d): %s", code, page)
	}
	if _, page = ana.get("/panel/o/acme/memory?q=idempotency+retries"); !strings.Contains(page, "Send the order id") || !strings.Contains(page, "text #1") {
		t.Fatalf("search: %s", page)
	}
	if _, page = ana.get("/panel/o/acme/memory?status=draft"); !strings.Contains(page, "Gateway sandbox") {
		t.Fatalf("drafts tab: %s", page)
	}
	if code, _ = ana.get("/panel/o/acme/memory/" + note.Item.ID); code != http.StatusNotFound {
		t.Fatalf("bob's private note: %d", code)
	}
	if code, _ = ana.get("/panel/o/acme/memory-eval"); code != http.StatusForbidden {
		t.Fatalf("evaluation is for admins: %d", code)
	}

	// Feedback from the item page.
	item := "/panel/o/acme/memory/" + dec.Item.ID
	if code, page = ana.get(item); code != http.StatusOK || !strings.Contains(page, "pull/12") || strings.Contains(page, `name="action" value="status"`) && strings.Contains(page, "Curate") {
		t.Fatalf("item (%d): %s", code, page)
	}
	if _, page = ana.post(item, url.Values{"action": {"feedback"}, "signal": {"useful"}}); !strings.Contains(page, "marked as useful") {
		t.Fatalf("useful: %s", page)
	}
	if _, page = ana.post(item, url.Values{"action": {"feedback"}, "signal": {"wrong"}}); !strings.Contains(page, "say what is wrong") {
		t.Fatalf("wrong needs a comment: %s", page)
	}
	if _, page = ana.post(item, url.Values{"action": {"feedback"}, "signal": {"outdated"}, "comment": {"we use the payment intent id now"}}); !strings.Contains(page, "Flagged for review") ||
		!strings.Contains(page, "needs_review") || !strings.Contains(page, "payment intent id now") {
		t.Fatalf("flag: %s", page)
	}
	if _, page = ana.get("/panel/o/acme/memory-review"); !strings.Contains(page, "Nothing waits for you") {
		t.Fatalf("ana curates nothing: %s", page)
	}

	// Bob maintains the project: both wait for him, and he decides.
	bob := f.signIn(t, "bob")
	if _, page = bob.get("/panel/o/acme/memory-review"); !strings.Contains(page, "Gateway sandbox") || !strings.Contains(page, "Send the order id") ||
		!strings.Contains(page, `Review</span><span class="count">2</span>`) {
		t.Fatalf("bob's queue: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/memory/"+draft.Item.ID, url.Values{"action": {"status"}, "status": {"active"}, "reason": {"confirmed with the gateway"}}); !strings.Contains(page, "Status changed to active") {
		t.Fatalf("approve: %s", page)
	}
	if code, _ = ana.get("/panel/o/acme/memory/" + draft.Item.ID); code != http.StatusOK {
		t.Fatal("ana still sees her item")
	}
	if _, page = ana.post("/panel/o/acme/memory/"+dec.Item.ID, url.Values{"action": {"status"}, "status": {"active"}, "reason": {"x"}}); !strings.Contains(page, "needs a maintainer") {
		t.Fatalf("ana cannot curate: %s", page)
	}

	// The reference set: ana's useful feedback had no query, so bob adds a
	// case and runs it.
	_, err = mem.AddCase(ctx, memory.Case{Org: "acme", UserID: "ana", Query: "idempotency key", Expected: []string{dec.Item.ID}, CreatedBy: "bob"})
	must(t, err)
	if _, page = bob.get("/panel/o/acme/memory-eval"); !strings.Contains(page, "idempotency key") || !strings.Contains(page, "Run now") {
		t.Fatalf("eval page: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/memory-eval", url.Values{"action": {"run"}}); !strings.Contains(page, "Run 1 finished") ||
		!strings.Contains(page, "100%") {
		t.Fatalf("run: %s", page)
	}
	runs, err := mem.Runs(ctx, "acme", 5)
	must(t, err)
	if len(runs) != 1 || runs[0].HitAt5 != 1 || runs[0].FlaggedTop != 1 || runs[0].By != "bob" {
		t.Fatalf("runs: %+v", runs)
	}

	// Another organization sees none of it.
	eve := f.signIn(t, "eve")
	if code, _ = eve.get("/panel/o/acme/memory"); code != http.StatusNotFound {
		t.Fatalf("eve: %d", code)
	}
	if code, _ = eve.get("/panel/o/other/memory/" + dec.Item.ID); code != http.StatusNotFound {
		t.Fatalf("eve by id: %d", code)
	}

	events, err := f.hub.Audit.Read(func(e audit.Event) bool { return e.Org == "acme" && strings.HasPrefix(e.Action, "memory.") }, 50)
	must(t, err)
	actions := map[string]int{}
	for _, e := range events {
		if e.Detail["via"] == "panel" {
			actions[e.Action]++
		}
	}
	if actions["memory.flag"] != 1 || actions["memory.status"] != 1 || actions["memory.eval.run"] != 1 {
		t.Fatalf("audit: %v", actions)
	}
}
