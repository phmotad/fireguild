package consolidate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

// model proposes one item per batch: a decision from a working note, a
// gotcha from anything else. It keeps every prompt it was sent.
type model struct {
	err     error
	prompts []string
}

func (m *model) Complete(_ context.Context, org, task string, r llm.Request) (llm.Response, error) {
	if task != "extract" || !r.JSON {
		return llm.Response{}, errors.New("unexpected request")
	}
	if m.err != nil {
		return llm.Response{}, m.err
	}
	p := r.Messages[0].Content
	m.prompts = append(m.prompts, p)
	if strings.Contains(p, "(working note)") {
		return llm.Response{Cost: 0.01, Text: "```json\n" + `{"items":[{"kind":"decision","title":"Payments go through a queue","body":"The gateway times out under load, so payment calls are queued.","evidence":"Ana's note","sources":[1],"files":["pay/queue.go"],"confidence":0.8},
			{"kind":"todo","title":"Not a kind","body":"x"}]}` + "\n```"}, nil
	}
	return llm.Response{Cost: 0.02, Text: `{"items":[{"kind":"gotcha","title":"Catalog cache needs a warm-up","body":"After deploys the first requests are slow until the cache fills.","sources":[1],"confidence":0.7}]}`}, nil
}

type env struct {
	ctx   context.Context
	st    *store.Store
	mem   *memory.Service
	svc   *Service
	model *model
	day   string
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
	e := &env{ctx: context.Background(), st: st, mem: mem, model: &model{}}
	e.svc = New(st.DB(), Options{Memory: mem, LLM: e.model, Principal: st.Principal, Hour: 3})
	// The material is written today; the service lives tomorrow.
	e.day = time.Now().UTC().Format("2006-01-02")
	e.svc.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) who(t *testing.T, user string) identity.Principal {
	t.Helper()
	p, err := e.st.Principal("acme", user)
	must(t, err)
	return p
}

func (e *env) write(t *testing.T) {
	t.Helper()
	ana, bob := e.who(t, "ana"), e.who(t, "bob")
	_, err := e.mem.AppendWorking(e.ctx, ana, "app", "Talked to the gateway team: it times out under load. Decided to queue payment calls.")
	must(t, err)
	_, err = e.mem.Record(e.ctx, bob, memory.Input{Kind: "pr_summary", Project: "app", Title: "app#3: Cache the catalog",
		Body: "Caches the catalog. First requests after a deploy are slow.", Provenance: memory.Provenance{PRURL: "https://example.com/pr/3"}})
	must(t, err)
}

func TestRunDay(t *testing.T) {
	e := setup(t)
	if _, err := e.svc.RunDay(e.ctx, "acme", e.svc.now().UTC().Format("2006-01-02"), "bob", false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("today has not ended: %v", err)
	}
	e.write(t)
	run, err := e.svc.RunDay(e.ctx, "acme", e.day, "bob", false)
	must(t, err)
	if run.Status != StatusDone || run.Sources != 2 || run.Batches != 2 || run.Proposals != 2 || run.Cost < 0.029 {
		t.Fatalf("run: %+v", run)
	}
	// No batch mixes Ana's private note with what the project sees.
	for _, p := range e.model.prompts {
		if strings.Contains(p, "gateway") && strings.Contains(p, "Cache the catalog") {
			t.Fatalf("a batch mixed private and shared material:\n%s", p)
		}
	}

	ana, bob := e.who(t, "ana"), e.who(t, "bob")
	mine, err := e.mem.List(e.ctx, ana, memory.Filter{Kinds: []string{"decision"}, Statuses: []string{memory.StatusDraft}})
	must(t, err)
	if len(mine) != 1 || mine[0].Visibility != memory.VisibilityPrivate || mine[0].Owner != "ana" || mine[0].Project != "app" ||
		mine[0].Provenance.Client != Actor || !strings.Contains(mine[0].Provenance.Evidence, "daily consolidation of "+e.day) {
		t.Fatalf("Ana's proposal: %+v", mine)
	}
	d, err := e.mem.Get(e.ctx, ana, mine[0].ID)
	must(t, err)
	derived := false
	for _, ed := range d.Edges {
		derived = derived || ed.Rel == "derived_from"
	}
	if !derived {
		t.Fatalf("no derived_from edge: %+v", d.Edges)
	}
	if _, err := e.mem.Get(e.ctx, bob, mine[0].ID); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("Bob sees Ana's private proposal: %v", err)
	}
	shared, err := e.mem.List(e.ctx, bob, memory.Filter{Kinds: []string{"gotcha"}, Statuses: []string{memory.StatusDraft}})
	must(t, err)
	if len(shared) != 1 || shared[0].Visibility != memory.VisibilityOrg || shared[0].CreatedBy != Actor || !memory.CanCurate(bob, shared[0]) {
		t.Fatalf("shared proposal: %+v", shared)
	}

	// Once a day; force runs again and folds the same proposals.
	if _, err := e.svc.RunDay(e.ctx, "acme", e.day, "", false); !errors.Is(err, ErrAlreadyRan) {
		t.Fatalf("second run: %v", err)
	}
	again, err := e.svc.RunDay(e.ctx, "acme", e.day, "bob", true)
	if err != nil || again.Proposals != 0 || again.Batches != 2 {
		t.Fatalf("forced run: %+v %v", again, err)
	}
	if !strings.Contains(e.model.prompts[len(e.model.prompts)-1], "Already known") {
		t.Fatal("the model is told what is already known")
	}

	// Ana shares her proposal; then Bob, who curates the project, approves it.
	if _, err := e.mem.Share(e.ctx, bob, mine[0].ID, memory.VisibilityOrg, ""); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("only Ana shares: %v", err)
	}
	it, err := e.mem.Share(e.ctx, ana, mine[0].ID, memory.VisibilityOrg, "")
	if err != nil || it.Visibility != memory.VisibilityOrg || it.Status != memory.StatusDraft {
		t.Fatalf("share: %+v %v", it, err)
	}
	if _, err := e.mem.SetStatus(e.ctx, ana, it.ID, memory.StatusActive, ""); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("Ana does not curate the project, so she does not approve: %v", err)
	}
	if it, err = e.mem.SetStatus(e.ctx, bob, it.ID, memory.StatusActive, "checked"); err != nil || it.Status != memory.StatusActive {
		t.Fatalf("approve: %+v %v", it, err)
	}
	// A curator approves their own draft too, as with skills.
	own, err := e.mem.Record(e.ctx, bob, memory.Input{Kind: "decision", Project: "app", Draft: true,
		Title: "Retry payment calls twice", Body: "The gateway recovers within seconds; two retries cover it."})
	if err != nil || own.Item.Status != memory.StatusDraft {
		t.Fatalf("own draft: %+v %v", own, err)
	}
	if it, err = e.mem.SetStatus(e.ctx, bob, own.Item.ID, memory.StatusActive, "mine, checked"); err != nil || it.Status != memory.StatusActive {
		t.Fatalf("Bob approves his own draft: %+v %v", it, err)
	}

	runs, err := e.svc.Runs(e.ctx, "acme", 0)
	if err != nil || len(runs) != 1 || runs[0].StartedBy != "bob" || runs[0].FinishedAt.IsZero() {
		t.Fatalf("runs: %+v %v", runs, err)
	}
}

func TestWithoutModel(t *testing.T) {
	e := setup(t)
	empty, err := e.svc.RunDay(e.ctx, "acme", "2026-01-01", "", false)
	if err != nil || empty.Status != StatusDone || empty.Note != "nothing was written that day" {
		t.Fatalf("empty day: %+v %v", empty, err)
	}
	e.write(t)
	e.model.err = llm.ErrNotConfigured
	run, err := e.svc.RunDay(e.ctx, "acme", e.day, "", false)
	if err != nil || run.Status != StatusSkipped || run.Proposals != 0 {
		t.Fatalf("no model: %+v %v", run, err)
	}
	e.model.err = llm.ErrBudget
	if run, err = e.svc.RunDay(e.ctx, "acme", e.day, "", true); err != nil || run.Status != StatusDone || !strings.Contains(run.Note, "budget") {
		t.Fatalf("budget: %+v %v", run, err)
	}
	e.model.err = errors.New("provider down")
	if run, err = e.svc.RunDay(e.ctx, "acme", e.day, "", true); err == nil || run.Status != StatusFailed {
		t.Fatalf("all batches failed: %+v %v", run, err)
	}
	runs, _ := e.svc.Runs(e.ctx, "acme", 0)
	if runs[0].Status != StatusFailed || runs[0].Error != "provider down" {
		t.Fatalf("stored run: %+v", runs[0])
	}
}

func TestDailyLoopRunsEachOrgOnce(t *testing.T) {
	e := setup(t)
	e.write(t)
	e.svc.runAll(e.ctx)
	e.svc.runAll(e.ctx)
	runs, err := e.svc.Runs(e.ctx, "acme", 0)
	if err != nil || len(runs) != 1 || runs[0].Day != e.day || runs[0].Proposals != 2 || len(e.model.prompts) != 2 {
		t.Fatalf("runs: %+v %v (%d calls)", runs, err, len(e.model.prompts))
	}
}
