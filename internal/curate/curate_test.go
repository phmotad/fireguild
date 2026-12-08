package curate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
	"github.com/phmotad/fireguild/internal/tenant"
)

// model merges the queue items and finds the limits contradictory.
type model struct {
	err   error
	calls int
}

func (m *model) Complete(_ context.Context, org, task string, r llm.Request) (llm.Response, error) {
	if task != "contradictions" || !r.JSON {
		return llm.Response{}, errors.New("unexpected request")
	}
	if m.err != nil {
		return llm.Response{}, m.err
	}
	m.calls++
	p := r.Messages[0].Content
	switch {
	case strings.Contains(p, "queue"):
		return llm.Response{Cost: 0.01, Text: `{"merges":[{"items":[1,2,9],"title":"Payments go through a queue","body":"The gateway times out under load, so payment calls are queued and retried.","reason":"both say payments are queued"}],"contradictions":[]}`}, nil
	case strings.Contains(p, "limit"):
		return llm.Response{Cost: 0.02, Text: "```json\n" + `{"merges":[],"contradictions":[{"items":[1,2],"reason":"10 or 50 requests per second"}]}` + "\n```"}, nil
	}
	return llm.Response{Text: `{"merges":[],"contradictions":[]}`}, nil
}

type env struct {
	t     *testing.T
	ctx   context.Context
	st    *store.Store
	db    *sql.DB
	mem   *memory.Service
	svc   *Service
	model *model
}

func setup(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(pgtest.URL(t))
	must(t, err)
	t.Cleanup(func() { st.Close() })
	for _, u := range []string{"ana", "bob"} {
		_, err := st.CreateUser(store.User{ID: u})
		must(t, err)
	}
	_, err = st.CreateOrg(store.Org{Slug: "acme"}, "bob")
	must(t, err)
	must(t, st.SetMember("acme", "ana", identity.RoleMember))
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "app"})
	must(t, err)
	mem, err := memory.New(st.DB(), memory.Config{}, nil, nil)
	must(t, err)
	e := &env{t: t, ctx: context.Background(), st: st, db: st.DB(), mem: mem, model: &model{}}
	e.svc = New(st.DB(), Options{Memory: mem, LLM: e.model, Weekday: time.Monday, Hour: 3})
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) who(user string) identity.Principal {
	e.t.Helper()
	p, err := e.st.Principal("acme", user)
	must(e.t, err)
	return p
}

// record writes active knowledge as Bob, who maintains everything.
func (e *env) record(kind, title, body string, conf float64, files ...string) memory.Item {
	e.t.Helper()
	res, err := e.mem.Record(e.ctx, e.who("bob"), memory.Input{Kind: kind, Project: "app", Title: title, Body: body, Confidence: conf,
		Provenance: memory.Provenance{Files: files, Evidence: "seen in production"}})
	must(e.t, err)
	if res.Item.Status != memory.StatusActive {
		e.t.Fatalf("%s is %s", title, res.Item.Status)
	}
	return res.Item
}

// age moves an item's times back.
func (e *env) age(id string, d time.Duration) {
	e.t.Helper()
	at := time.Now().Add(-d).Unix()
	_, err := e.db.ExecContext(admin, `UPDATE memory_items SET created_at = $1, updated_at = $1 WHERE id = $2`, at, id)
	must(e.t, err)
}

func (e *env) item(id string) memory.Item {
	e.t.Helper()
	d, err := e.mem.Get(e.ctx, e.who("bob"), id)
	must(e.t, err)
	return d.Item
}

func (e *env) proposals(kind string) []Proposal {
	e.t.Helper()
	all, err := e.svc.Proposals(e.ctx, "acme", nil, 0)
	must(e.t, err)
	var out []Proposal
	for _, p := range all {
		if p.Kind == kind {
			out = append(out, p)
		}
	}
	return out
}

func TestWeeklyCuration(t *testing.T) {
	e := setup(t)
	bob, ana := e.who("bob"), e.who("ana")

	// Knowledge about a file a pull request removed, and one changed a little.
	stale := e.record("gotcha", "The retry worker reads RETRY_MAX", "Set RETRY_MAX or the worker retries forever.", 0.8, "worker/retry.go")
	fine := e.record("fact", "The router lives in one file", "All routes are declared in router.go.", 0.8, "router.go")
	e.age(stale.ID, time.Hour)
	e.age(fine.ID, time.Hour)
	must(t, e.mem.RecordFileChanges(e.ctx, "acme", "app", "https://example.com/pr/9", []memory.FileChange{
		{Path: "worker/retry.go", Change: "removed", Lines: 80}, {Path: "router.go", Change: "modified", Lines: 12}, {Path: "new.go", Change: "added", Lines: 400}}))

	// Unused, unsure knowledge: a fact is archived, a decision waits.
	oldFact := e.record("fact", "The staging box has 4 GB", "Staging runs on a 4 GB machine.", 0.3)
	oldDecision := e.record("decision", "We tried Redis for sessions", "Sessions moved to Redis, for now.", 0.3)
	e.age(oldFact.ID, 100*24*time.Hour)
	e.age(oldDecision.ID, 100*24*time.Hour)

	// A gotcha seen in three pull requests becomes a rule proposal.
	var prs []string
	for _, n := range []string{"1", "2", "3"} {
		r, err := e.mem.Record(e.ctx, bob, memory.Input{Kind: "pr_summary", Project: "app", Title: "app#" + n + ": Fix the timezone of reports",
			Body: "Reports used the server time zone again (" + n + ").", Provenance: memory.Provenance{PRURL: "https://example.com/pr/" + n}})
		must(t, err)
		prs = append(prs, r.Item.ID)
	}
	tz, err := e.mem.Record(e.ctx, bob, memory.Input{Kind: "gotcha", Project: "app", Title: "Reports must use the customer's time zone",
		Body: "Dates in reports are formatted in the customer's zone, never the server's.", DerivedFrom: prs,
		Provenance: memory.Provenance{Evidence: "three fixes"}})
	must(t, err)

	// Two pairs about the same files: one says the same, one disagrees.
	q1 := e.record("decision", "Payments use a queue", "Payment calls go through a queue because the gateway times out.", 0.7, "pay/queue.go")
	q2 := e.record("decision", "We queue payment calls", "The gateway is slow under load; we put payment calls in a queue and retry.", 0.6, "pay/queue.go")
	l1 := e.record("fact", "The API rate limit is 10/s", "The partner API allows 10 requests per second.", 0.7, "partner/client.go")
	l2 := e.record("fact", "Partner API limit is 50/s", "We can send 50 requests per second to the partner API.", 0.7, "partner/client.go")

	run, err := e.svc.RunWeek(e.ctx, "acme", "bob", false)
	must(t, err)
	if run.Status != StatusDone || run.Applied != 3 || run.Proposals != 3 || run.Cost < 0.029 || e.model.calls != 2 {
		t.Fatalf("run: %+v (%d calls)", run, e.model.calls)
	}

	// Stale code: flagged with the pull request.
	if it := e.item(stale.ID); it.Status != memory.StatusNeedsReview {
		t.Fatalf("stale item: %s", it.Status)
	}
	if it := e.item(fine.ID); it.Status != memory.StatusActive {
		t.Fatalf("a small change flags nothing: %s", it.Status)
	}
	if ps := e.proposals(KindStaleCode); len(ps) != 1 || !strings.Contains(ps[0].Reason, "worker/retry.go was removed") || !strings.Contains(ps[0].Reason, "pr/9") {
		t.Fatalf("stale proposals: %+v", ps)
	}

	// Aging: the fact is archived and can be restored; the decision waits.
	if it := e.item(oldFact.ID); it.Status != memory.StatusArchived {
		t.Fatalf("old fact: %s", it.Status)
	}
	aged := e.proposals(KindAged)
	if len(aged) != 2 {
		t.Fatalf("aged: %+v", aged)
	}
	for _, p := range aged {
		switch p.Items[0] {
		case oldFact.ID:
			if p.Status != Applied || p.Risk != RiskLow || !p.CanUndo(time.Now()) {
				t.Fatalf("auto archive: %+v", p)
			}
			if _, err := e.svc.Undo(e.ctx, ana, p.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("Ana does not curate: %v", err)
			}
			if _, err := e.svc.Undo(e.ctx, bob, p.ID); err != nil {
				t.Fatal(err)
			}
			if it := e.item(oldFact.ID); it.Status != memory.StatusActive {
				t.Fatalf("restored: %s", it.Status)
			}
		case oldDecision.ID:
			if p.Status != Open || p.Risk != RiskHigh {
				t.Fatalf("decision archive: %+v", p)
			}
			if p, err = e.svc.Dismiss(e.ctx, bob, p.ID); err != nil || p.Status != Dismissed {
				t.Fatalf("dismiss: %+v %v", p, err)
			}
			if it := e.item(oldDecision.ID); it.Status != memory.StatusActive {
				t.Fatalf("kept: %s", it.Status)
			}
		}
	}

	// Promotion: a draft rule derived from the gotcha.
	promo := e.proposals(KindPromote)
	if len(promo) != 1 || promo[0].Items[0] != tz.Item.ID || promo[0].Risk != RiskHigh || !strings.Contains(promo[0].Reason, "3 sessions") {
		t.Fatalf("promotion: %+v", promo)
	}
	rule := e.item(promo[0].Draft)
	if rule.Kind != "rule" || rule.Status != memory.StatusDraft || rule.CreatedBy != Actor {
		t.Fatalf("rule draft: %+v", rule)
	}
	if _, err := e.svc.Approve(e.ctx, ana, promo[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("only curators approve: %v", err)
	}
	if p, err := e.svc.Approve(e.ctx, bob, promo[0].ID); err != nil || p.Status != Applied || p.DecidedBy != "bob" {
		t.Fatalf("approve rule: %+v %v", p, err)
	}
	if rule = e.item(rule.ID); rule.Status != memory.StatusActive {
		t.Fatalf("rule: %s", rule.Status)
	}
	if _, err := e.svc.Approve(e.ctx, bob, promo[0].ID); !errors.Is(err, ErrDecided) {
		t.Fatalf("twice: %v", err)
	}

	// Contradiction: both flagged and linked, nobody wins.
	for _, id := range []string{l1.ID, l2.ID} {
		if it := e.item(id); it.Status != memory.StatusNeedsReview {
			t.Fatalf("contradiction %s: %s", id, it.Status)
		}
	}
	d, err := e.mem.Get(e.ctx, bob, l1.ID)
	must(t, err)
	linked := false
	for _, ed := range d.Edges {
		linked = linked || ed.Rel == "contradicts"
	}
	if c := e.proposals(KindContradiction); !linked || len(c) != 1 || c[0].Status != Applied {
		t.Fatalf("contradiction: %v %+v", linked, c)
	}

	// Merge: approving the page archives what it replaces.
	m := e.proposals(KindMerge)
	if len(m) != 1 || len(m[0].Items) != 2 || m[0].Risk != RiskMedium {
		t.Fatalf("merge: %+v", m)
	}
	if page := e.item(m[0].Draft); page.Status != memory.StatusDraft || page.Kind != "decision" || page.Confidence < 0.69 {
		t.Fatalf("merged page: %+v", page)
	}
	views, err := e.svc.Views(e.ctx, bob, Filter{Statuses: []string{Open}, Kind: KindMerge})
	if err != nil || len(views) != 1 || !views[0].Batch || views[0].Late || views[0].Draft == nil || len(views[0].Items) != 2 {
		t.Fatalf("merge view: %+v %v", views, err)
	}
	var adds, dels int
	for _, l := range views[0].Diff {
		switch l.Op {
		case '+':
			adds++
		case '-':
			dels++
		}
	}
	if adds == 0 || dels == 0 || !strings.Contains(views[0].Effect, "2 items it replaces") {
		t.Fatalf("merge diff: %+v", views[0])
	}
	if v, _ := e.svc.Views(e.ctx, ana, Filter{Statuses: []string{Open}}); len(v) != 0 {
		t.Fatalf("Ana curates nothing: %+v", v)
	}
	if res := e.svc.ApproveMany(e.ctx, bob, []int64{m[0].ID}); len(res) != 1 || res[0].Err != nil {
		t.Fatalf("batch approve: %+v", res)
	}
	for _, id := range []string{q1.ID, q2.ID} {
		if it := e.item(id); it.Status != memory.StatusArchived || it.SupersededBy != m[0].Draft {
			t.Fatalf("merged item %s: %+v", id, it)
		}
	}

	// Once a week; forced, nothing new is proposed and nothing is paid for again.
	if _, err := e.svc.RunWeek(e.ctx, "acme", "", false); !errors.Is(err, ErrAlreadyRan) {
		t.Fatalf("second run: %v", err)
	}
	again, err := e.svc.RunWeek(e.ctx, "acme", "bob", true)
	if err != nil || again.Proposals != 0 || again.Applied != 0 || e.model.calls != 2 {
		t.Fatalf("forced run: %+v %v (%d calls)", again, err, e.model.calls)
	}
	runs, err := e.svc.Runs(e.ctx, "acme", 0)
	if err != nil || len(runs) != 1 || runs[0].StartedBy != "bob" {
		t.Fatalf("runs: %+v %v", runs, err)
	}
}

func TestWithoutModel(t *testing.T) {
	e := setup(t)
	e.record("fact", "The API rate limit is 10/s", "The partner API allows 10 requests per second.", 0.7, "partner/client.go")
	e.record("fact", "Partner API limit is 50/s", "We can send 50 requests per second to the partner API.", 0.7, "partner/client.go")
	e.model.err = llm.ErrNotConfigured
	run, err := e.svc.RunWeek(e.ctx, "acme", "", false)
	if err != nil || run.Status != StatusDone || !strings.Contains(run.Note, "no model") {
		t.Fatalf("no model: %+v %v", run, err)
	}
	// A failing provider is retried next week: nothing was judged.
	e.model.err = errors.New("provider down")
	if run, err = e.svc.RunWeek(e.ctx, "acme", "", true); err != nil || !strings.Contains(run.Note, "provider down") {
		t.Fatalf("provider down: %+v %v", run, err)
	}
	e.model.err = nil
	if run, err = e.svc.RunWeek(e.ctx, "acme", "", true); err != nil || run.Applied != 1 {
		t.Fatalf("model back: %+v %v", run, err)
	}
}

func TestSchedule(t *testing.T) {
	e := setup(t)
	at := func(s string) func() time.Time {
		return func() time.Time { tm, _ := time.Parse(time.RFC3339, s); return tm }
	}
	e.svc.weekday, e.svc.hour = time.Wednesday, 3
	for when, want := range map[string]bool{
		"2026-12-07T10:00:00Z": false, // Monday
		"2026-12-09T02:00:00Z": false, // Wednesday, before the hour
		"2026-12-09T03:00:00Z": true,
		"2026-12-13T23:00:00Z": true, // Sunday ends the ISO week
	} {
		e.svc.now = at(when)
		if e.svc.due() != want {
			t.Errorf("%s: due %v", when, !want)
		}
	}
	if Week(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)) != "2026-W50" {
		t.Fatal(Week(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)))
	}
	e.svc.now = at("2026-12-09T04:00:00Z")
	e.svc.runAll(e.ctx)
	e.svc.runAll(e.ctx)
	runs, err := e.svc.Runs(e.ctx, "acme", 0)
	if err != nil || len(runs) != 1 || runs[0].Week != "2026-W50" {
		t.Fatalf("runs: %+v %v", runs, err)
	}
}

func TestDiff(t *testing.T) {
	got := Diff(strings.Join([]string{"a", "b", "c"}, "\n"), strings.Join([]string{"a", "c", "d"}, "\n"))
	var b strings.Builder
	for _, l := range got {
		b.WriteByte(l.Op)
		b.WriteString(l.Text)
		b.WriteByte('|')
	}
	if b.String() != " a|-b| c|+d|" {
		t.Fatal(b.String())
	}
}

func TestBatchRefusesHighRisk(t *testing.T) {
	e := setup(t)
	old := e.record("decision", "We tried Redis for sessions", "Sessions moved to Redis, for now.", 0.3)
	e.age(old.ID, 100*24*time.Hour)
	_, err := e.svc.RunWeek(e.ctx, "acme", "", false)
	must(t, err)
	ps := e.proposals(KindAged)
	if len(ps) != 1 || ps[0].Risk != RiskHigh {
		t.Fatalf("proposals: %+v", ps)
	}
	res := e.svc.ApproveMany(e.ctx, e.who("bob"), []int64{ps[0].ID, 999})
	if !errors.Is(res[0].Err, ErrHighRisk) || !errors.Is(res[1].Err, ErrNotFound) {
		t.Fatalf("batch: %+v", res)
	}
	e.svc.now = func() time.Time { return time.Now().Add(15 * 24 * time.Hour) }
	if open, late, err := e.svc.Stats(e.ctx, "acme"); err != nil || open != 1 || late != 1 {
		t.Fatalf("stats: %d %d %v", open, late, err)
	}
	if res := e.svc.DismissMany(e.ctx, e.who("bob"), []int64{ps[0].ID}); res[0].Err != nil {
		t.Fatalf("dismiss: %+v", res)
	}
}

func TestMetrics(t *testing.T) {
	e := setup(t)
	e.record("fact", "The router lives in one file", "All routes are declared in router.go.", 0.8, "router.go")
	_, err := e.mem.Record(e.ctx, e.who("bob"), memory.Input{Kind: "fact", Project: "app", Title: "The router lives in one file", Body: "All routes are declared in router.go.",
		Provenance: memory.Provenance{Evidence: "again"}})
	must(t, err)
	_, err = e.mem.Record(e.ctx, e.who("bob"), memory.Input{Kind: "gotcha", Project: "app", Title: "No evidence", Body: "Just a hunch."})
	must(t, err)
	m, err := e.mem.CurationMetrics(e.ctx, "acme")
	must(t, err)
	if m.Written != 2 || m.Folded != 1 || m.Active != 1 || m.Backed != 1 || m.DuplicateRate() < 0.33 || m.BackedRate() != 1 || len(m.ByKind) != 1 {
		t.Fatalf("metrics: %+v", m)
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
