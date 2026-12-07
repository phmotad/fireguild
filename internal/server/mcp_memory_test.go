package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
)

func TestMemoryOverMCP(t *testing.T) {
	f := setup(t)
	plain, _, err := f.hub.Store.CreateToken(store.TokenRequest{Org: "acme", UserID: "bob",
		Scopes: append(slices.Clone(identity.DefaultScopes), identity.ScopeSkillsReview)})
	must(t, err)
	f.tokens["bob-mem"] = plain

	// Tokens without memory scopes get no memory tools.
	names := toolNames(t, f.mustConnect(t, "bob", nil))
	if names["memory_search"] || names["memory_record"] || names["session_context"] {
		t.Fatal("bob's skills-only token has no memory tools")
	}
	ana := f.mustConnect(t, "ana", map[string]string{HeaderProject: "app"})
	for _, n := range []string{"session_context", "memory_search", "memory_read", "memory_record", "memory_update",
		"memory_feedback", "memory_curate", "working_note_append", "working_note_read"} {
		if !toolNames(t, ana)[n] {
			t.Errorf("ana misses %s", n)
		}
	}

	// A first session: no memory yet, but the required org skill is there.
	var pack contextOut
	call(t, ana, "session_context", map[string]any{}, &pack)
	if pack.Project != "app" || len(pack.RequiredSkills) != 1 || pack.RequiredSkills[0].Name != "write-card" ||
		!strings.Contains(pack.Markdown, "write-card") || !strings.Contains(pack.Markdown, "No working notes yet") {
		t.Fatalf("empty pack: %+v", pack)
	}

	var res memory.Result
	call(t, ana, "working_note_append", map[string]any{"text": "Investigating double charges in checkout."}, &res)
	if res.Item.Project != "app" || res.Item.Visibility != memory.VisibilityPrivate {
		t.Fatalf("working note: %+v", res.Item)
	}
	res = memory.Result{}
	call(t, ana, "memory_record", map[string]any{"kind": "decision", "title": "Send the order id as idempotency key",
		"body":  "Checkout retries reuse the order id as the gateway idempotency key, so a retry never charges twice.",
		"files": []string{"checkout/pay.go"}, "pr_url": "https://github.com/acme/app/pull/12"}, &res)
	if res.Outcome != memory.Created || res.Item.Status != memory.StatusActive || res.Item.Project != "app" ||
		res.Item.Provenance.Client != "test 0" || res.Item.Provenance.Actor != "ana" {
		t.Fatalf("record: %+v", res)
	}
	decision := res.Item.ID
	res = memory.Result{}
	call(t, ana, "memory_record", map[string]any{"kind": "fact", "title": "Gateway sandbox is slow", "body": "Sandbox calls take 3s."}, &res)
	if res.Item.Status != memory.StatusDraft || len(res.Notes) == 0 {
		t.Fatalf("no evidence: %+v", res)
	}
	draft := res.Item.ID
	if r := call(t, ana, "memory_record", map[string]any{"kind": "opinion", "title": "x", "body": "y"}, nil); !r.IsError {
		t.Fatal("unknown kinds are refused")
	}

	// Next session: the pack has the note and the decision.
	call(t, ana, "session_context", map[string]any{}, &pack)
	if len(pack.Working) != 1 || len(pack.Knowledge) != 1 || pack.Knowledge[0].ID != decision {
		t.Fatalf("pack: %+v", pack)
	}

	// Another member finds the decision by text, not the draft.
	bob := f.mustConnect(t, "bob-mem", nil)
	var found memSearchOut
	call(t, bob, "memory_search", map[string]any{"query": "idempotency key retries"}, &found)
	if len(found.Results) != 1 || found.Results[0].ID != decision {
		t.Fatalf("search: %+v", found)
	}
	found = memSearchOut{}
	call(t, bob, "memory_search", map[string]any{"query": "sandbox", "drafts": true}, &found)
	if len(found.Results) != 1 || found.Results[0].ID != draft {
		t.Fatalf("drafts on request: %+v", found)
	}
	// Bob approves the draft; ana cannot curate.
	if r := call(t, ana, "memory_curate", map[string]any{"id": draft, "status": "active", "reason": "ok"}, nil); !r.IsError {
		t.Fatal("a contributor cannot approve")
	}
	var it memory.Item
	call(t, bob, "memory_curate", map[string]any{"id": draft, "status": "active", "reason": "confirmed with the gateway"}, &it)
	if it.Status != memory.StatusActive {
		t.Fatalf("curate: %+v", it)
	}

	// Feedback: wrong sends to review, with the comment in the history.
	if r := call(t, bob, "memory_feedback", map[string]any{"id": decision, "signal": "wrong"}, nil); !r.IsError {
		t.Fatal("wrong needs a comment")
	}
	call(t, bob, "memory_feedback", map[string]any{"id": decision, "signal": "wrong", "comment": "we switched to the payment intent id"}, &it)
	if it.Status != memory.StatusNeedsReview {
		t.Fatalf("flagged: %+v", it)
	}
	var d memory.Detail
	call(t, ana, "memory_read", map[string]any{"id": decision}, &d)
	if len(d.Versions) != 2 || !strings.Contains(d.Versions[0].Reason, "payment intent") {
		t.Fatalf("history: %+v", d.Versions)
	}
	// Ana supersedes it with the corrected decision.
	res = memory.Result{}
	call(t, ana, "memory_record", map[string]any{"kind": "decision", "title": "Use the payment intent id as idempotency key",
		"body": "Retries reuse the payment intent id.", "pr_url": "https://github.com/acme/app/pull/15", "supersedes": decision}, &res)
	call(t, ana, "memory_read", map[string]any{"id": decision}, &d)
	if d.Item.Status != memory.StatusArchived || d.Item.SupersededBy != res.Item.ID {
		t.Fatalf("superseded: %+v", d.Item)
	}
	call(t, ana, "memory_feedback", map[string]any{"id": res.Item.ID, "signal": "useful", "query": "idempotency"}, &it)
	if it.UsefulCount != 1 {
		t.Fatalf("useful: %+v", it)
	}

	// Working notes stay private.
	var notes notesOut
	call(t, ana, "working_note_read", map[string]any{}, &notes)
	if len(notes.Notes) != 1 || !strings.Contains(notes.Notes[0].Body, "double charges") {
		t.Fatalf("notes: %+v", notes)
	}
	call(t, bob, "working_note_read", map[string]any{"project": "all"}, &notes)
	if len(notes.Notes) != 0 {
		t.Fatalf("bob sees ana's notes: %+v", notes)
	}

	// Guests without grants and other organizations see nothing.
	gus := f.mustConnect(t, "gus", nil)
	call(t, gus, "memory_search", map[string]any{"query": "idempotency"}, &found)
	if len(found.Results) != 0 {
		t.Fatalf("guest: %+v", found)
	}
	if r := call(t, gus, "memory_record", map[string]any{"kind": "fact", "title": "x", "body": "y", "evidence": "z"}, nil); !r.IsError {
		t.Fatal("guests cannot write org memory")
	}
	call(t, f.mustConnect(t, "eve", nil), "memory_search", map[string]any{"query": "idempotency"}, &found)
	if len(found.Results) != 0 {
		t.Fatalf("other org: %+v", found)
	}
	if r := call(t, f.mustConnect(t, "eve", nil), "memory_read", map[string]any{"id": decision}, nil); !r.IsError {
		t.Fatal("other org reads by id")
	}

	// Writes are audited.
	events, err := f.hub.Audit.Read(func(e audit.Event) bool { return e.Org == "acme" && strings.HasPrefix(e.Action, "memory.") }, 50)
	must(t, err)
	actions := map[string]int{}
	for _, e := range events {
		actions[e.Action]++
	}
	if actions["memory.record"] != 3 || actions["memory.status"] != 1 || actions["memory.flag"] != 1 {
		t.Fatalf("audit: %v", actions)
	}
}
