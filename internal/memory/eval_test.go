package memory

import (
	"context"
	"errors"
	"os"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/tenant"
)

// TestReferenceSet measures search on testdata/reference.yaml. Text-only
// search (no embeddings) is the floor every instance gets; the test fails
// when a change drops it below what it measured when the set was written.
func TestReferenceSet(t *testing.T) {
	e := setup(t)
	raw, err := os.ReadFile("testdata/reference.yaml")
	must(t, err)
	var set struct {
		Items []struct{ Key, Kind, Title, Body string }
		Cases []struct {
			Query  string
			Expect []string
		}
	}
	must(t, yaml.Unmarshal(raw, &set))
	if len(set.Cases) < 30 {
		t.Fatalf("the reference set has %d cases", len(set.Cases))
	}

	textOnly, err := New(e.st.DB(), Config{}, nil, nil)
	must(t, err)
	bob := e.who(t, "bob")
	ids := map[string]string{}
	for _, it := range set.Items {
		res, err := textOnly.Record(e.ctx, bob, Input{Kind: it.Kind, Project: "app", Title: it.Title, Body: it.Body,
			Provenance: Provenance{SourceURL: "https://wiki.example.com/" + it.Key}})
		must(t, err)
		if res.Item.Status != StatusActive {
			t.Fatalf("%s: %s", it.Key, res.Item.Status)
		}
		ids[it.Key] = res.Item.ID
	}
	for _, c := range set.Cases {
		var exp []string
		for _, k := range c.Expect {
			exp = append(exp, ids[k])
		}
		_, err := textOnly.AddCase(e.ctx, Case{Org: "acme", UserID: "ana", Query: c.Query, Expected: exp, CreatedBy: "test", Source: CaseImport})
		must(t, err)
	}
	eyes := func(u string) (identity.Principal, error) { return e.st.Principal("acme", u) }

	r, err := textOnly.Evaluate(e.ctx, "acme", eyes, EvalOptions{By: "test", Save: true})
	must(t, err)
	t.Logf("text only: %d cases, hit@5 %.2f, MRR %.2f", r.Cases, r.HitAt5, r.MRR)
	for _, m := range r.Misses {
		t.Logf("  miss: %q (rank %d)", m.Query, m.Rank)
	}
	if r.Cases != len(set.Cases) || r.Skipped != 0 {
		t.Fatalf("ran %d of %d, skipped %d", r.Cases, len(set.Cases), r.Skipped)
	}
	const floorHit, floorMRR = 0.93, 0.85 // measured: 0.97 and 0.91
	if r.HitAt5 < floorHit || r.MRR < floorMRR {
		t.Fatalf("text-only search fell below the reference: hit@5 %.2f (floor %.2f), MRR %.2f (floor %.2f)", r.HitAt5, floorHit, r.MRR, floorMRR)
	}

	// Weights are tried without changing the configuration, and evaluation
	// does not count as use.
	none := Weights{Text: 0, Vector: 1, Graph: 0.5}
	worse, err := textOnly.Evaluate(e.ctx, "acme", eyes, EvalOptions{Weights: &none})
	must(t, err)
	if worse.HitAt5 != 0 || !worse.Worse(r) || r.Worse(worse) {
		t.Fatalf("without the text list nothing is found: %+v", worse)
	}
	var retrieved int
	must(t, e.st.DB().QueryRowContext(admin, `SELECT coalesce(sum(retrieved_count), 0) FROM memory_items`).Scan(&retrieved))
	if retrieved != 0 {
		t.Fatalf("evaluation counted %d retrievals", retrieved)
	}
	runs, err := textOnly.Runs(e.ctx, "acme", 5)
	must(t, err)
	if len(runs) != 1 || runs[0].ID != r.ID || runs[0].HitAt5 != r.HitAt5 || len(runs[0].Misses) != len(r.Misses) {
		t.Fatalf("history: %+v", runs)
	}

	// With embeddings (a bag of words here) the vector list joins in.
	withVec, err := e.svc.Evaluate(e.ctx, "acme", eyes, EvalOptions{})
	must(t, err)
	t.Logf("with the test embedder (%s): hit@5 %.2f, MRR %.2f", withVec.Setup.Model, withVec.HitAt5, withVec.MRR)
}

func TestReferenceCases(t *testing.T) {
	e := setup(t)
	ana, bob := e.who(t, "ana"), e.who(t, "bob")
	rec := func(p identity.Principal, title, body string) Item {
		t.Helper()
		res, err := e.svc.Record(e.ctx, p, Input{Kind: "decision", Project: "app", Title: title, Body: body, Provenance: Provenance{Evidence: "agreed in the weekly"}})
		must(t, err)
		return res.Item
	}
	old := rec(bob, "Retry payments three times", "Payment calls are retried three times with backoff.")

	// Useful feedback with the query becomes a case; a second item found by
	// the same question joins it.
	_, err := e.svc.Feedback(e.ctx, ana, old.ID, SignalUseful, "", "  how many payment   retries ")
	must(t, err)
	cases, err := e.svc.Cases(e.ctx, "acme")
	must(t, err)
	if len(cases) != 1 || cases[0].Query != "how many payment retries" || cases[0].Source != CaseFeedback || cases[0].UserID != "ana" {
		t.Fatalf("feedback case: %+v", cases)
	}
	other := rec(bob, "Payment retry backoff", "Backoff between payment retries starts at 200ms.")
	c, err := e.svc.AddCase(e.ctx, Case{Org: "acme", UserID: "ana", Query: "how many payment retries", Expected: []string{other.ID}, CreatedBy: "bob"})
	must(t, err)
	if c.ID != cases[0].ID || len(c.Expected) != 2 {
		t.Fatalf("merged: %+v", c)
	}
	if _, err := e.svc.AddCase(e.ctx, Case{Org: "acme", UserID: "ana", Query: "x", Expected: []string{"mem_nope"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown item: %v", err)
	}
	_, err = e.svc.Feedback(e.ctx, ana, old.ID, SignalUseful, "", "")
	must(t, err)
	if cases, _ = e.svc.Cases(e.ctx, "acme"); len(cases) != 1 {
		t.Fatal("feedback without a query adds no case")
	}

	// An expected item superseded by a new one counts through it.
	must(t, e.svc.RemoveCase(e.ctx, "acme", c.ID))
	_, err = e.svc.AddCase(e.ctx, Case{Org: "acme", UserID: "ana", Query: "payment retries", Expected: []string{old.ID}})
	must(t, err)
	res, err := e.svc.Record(e.ctx, bob, Input{Kind: "decision", Project: "app", Title: "Retry payments five times",
		Body: "Payment calls are retried five times now.", Provenance: Provenance{Evidence: "incident 42"}})
	must(t, err)
	must(t, e.svc.Link(e.ctx, bob, res.Item.ID, "supersedes", NodeMemory, old.ID))
	// A case of someone who left is skipped.
	_, err = e.svc.AddCase(e.ctx, Case{Org: "acme", UserID: "carl", Query: "payment retries", Expected: []string{other.ID}})
	must(t, err)
	must(t, e.st.RemoveMember("acme", "carl"))
	eyes := func(u string) (identity.Principal, error) { return e.st.Principal("acme", u) }
	r, err := e.svc.Evaluate(e.ctx, "acme", eyes, EvalOptions{})
	must(t, err)
	if r.Cases != 1 || r.Skipped != 1 || r.HitAt5 != 1 {
		t.Fatalf("superseded and skipped: %+v", r)
	}
	if err := e.svc.RemoveCase(e.ctx, "other", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other org: %v", err)
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
