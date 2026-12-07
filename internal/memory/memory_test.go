package memory

import (
	"context"
	"errors"
	"hash/fnv"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

// bagEmbedder hashes words into a small vector: texts that share words are
// close, which is all the tests need.
type bagEmbedder struct {
	fail  atomic.Bool
	calls atomic.Int32
}

var wordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

func (b *bagEmbedder) Model() string { return "bag-64" }

func (b *bagEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	b.calls.Add(1)
	if b.fail.Load() {
		return nil, errors.New("api down")
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, 64)
		for _, w := range wordRE.FindAllString(strings.ToLower(t), -1) {
			h := fnv.New32a()
			h.Write([]byte(w))
			v[h.Sum32()%64]++
		}
		var n float64
		for _, x := range v {
			n += float64(x * x)
		}
		for j := range v {
			v[j] /= float32(math.Sqrt(n) + 1e-9)
		}
		out[i] = v
	}
	return out, nil
}

type env struct {
	svc *Service
	emb *bagEmbedder
	st  *store.Store
	ctx context.Context
}

// setup: org acme (owner bob), members ana and carl, guest gus; team mobile
// (ana, maintainer carl); internal project app, private project vault
// granted to bob only, gus granted reader on app.
func setup(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(pgtest.URL(t))
	must(t, err)
	t.Cleanup(func() { st.Close() })
	for _, id := range []string{"ana", "bob", "carl", "gus"} {
		_, err := st.CreateUser(store.User{ID: id})
		must(t, err)
	}
	_, err = st.CreateOrg(store.Org{Slug: "acme"}, "bob")
	must(t, err)
	must(t, st.SetMember("acme", "ana", identity.RoleMember))
	must(t, st.SetMember("acme", "carl", identity.RoleMember))
	must(t, st.SetMember("acme", "gus", identity.RoleGuest))
	must(t, st.CreateTeam("acme", "mobile", ""))
	must(t, st.SetTeamMember("acme", "mobile", "ana", identity.TeamMember))
	must(t, st.SetTeamMember("acme", "mobile", "carl", identity.TeamMaintainer))
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "app"})
	must(t, err)
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "vault", Visibility: identity.VisibilityPrivate})
	must(t, err)
	must(t, st.Grant("acme", "app", "user:gus", identity.ProjectReader))
	emb := &bagEmbedder{}
	svc, err := New(st.DB(), Config{}, emb, nil)
	must(t, err)
	return &env{svc: svc, emb: emb, st: st, ctx: context.Background()}
}

func (e *env) who(t *testing.T, user string) identity.Principal {
	t.Helper()
	p, err := e.st.Principal("acme", user)
	must(t, err)
	return p
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ids(hits []Hit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.ID
	}
	return out
}

func TestRecordGateAndSearch(t *testing.T) {
	e := setup(t)
	ana := e.who(t, "ana")
	evidence := Provenance{CommitSHA: "4f1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c", Files: []string{"./internal/billing/retry.go"}}

	dec, err := e.svc.Record(e.ctx, ana, Input{Kind: "decision", Project: "app", Title: "Retry payments with exponential backoff",
		Body: "Card PAY-481: the gateway rate limits bursts, so billing retries use exponential backoff capped at 5 minutes.", Provenance: evidence})
	must(t, err)
	if dec.Outcome != Created || dec.Item.Status != StatusActive || dec.Item.Layer != LayerSemantic {
		t.Fatalf("decision with evidence: %+v", dec)
	}

	// No evidence: a draft, out of default search.
	draft, err := e.svc.Record(e.ctx, ana, Input{Kind: "fact", Project: "app", Title: "Staging resets nightly", Body: "The staging database resets every night at 3am."})
	must(t, err)
	if draft.Item.Status != StatusDraft || len(draft.Notes) == 0 {
		t.Fatalf("fact without evidence: %+v", draft)
	}

	// Exact duplicate (case and spacing do not count): provenance is folded in.
	dup, err := e.svc.Record(e.ctx, e.who(t, "carl"), Input{Kind: "decision", Project: "app", Title: "retry payments with  exponential backoff",
		Body:       "Card PAY-481: the gateway rate limits bursts, so billing retries use exponential backoff capped at 5 minutes.",
		Provenance: Provenance{PRURL: "https://github.com/acme/app/pull/9"}})
	must(t, err)
	if dup.Outcome != Duplicate || dup.Item.ID != dec.Item.ID || len(dup.Item.Provenance.Sources) != 1 || dup.Item.Provenance.Sources[0].Actor != "carl" {
		t.Fatalf("duplicate: %+v", dup)
	}

	// Near duplicate: a draft linked to the original.
	near, err := e.svc.Record(e.ctx, ana, Input{Kind: "decision", Project: "app", Title: "Retry payments with exponential backoff",
		Body: "Card PAY-481: the gateway rate limits bursts, so billing retries use an exponential backoff capped at 5 minutes.", Provenance: evidence})
	must(t, err)
	if near.Outcome != NearDuplicate || near.Similar != dec.Item.ID || near.Item.Status != StatusDraft {
		t.Fatalf("near duplicate: %+v", near)
	}
	d, err := e.svc.Get(e.ctx, ana, near.Item.ID)
	must(t, err)
	if !slices.ContainsFunc(d.Edges, func(x Edge) bool { return x.Rel == "near_duplicate_of" && x.DstID == dec.Item.ID }) {
		t.Fatalf("edges: %+v", d.Edges)
	}

	// The exact card id is found by text; the draft is not returned.
	hits, err := e.svc.Search(e.ctx, ana, Query{Text: "PAY-481"})
	must(t, err)
	if len(hits) != 1 || hits[0].ID != dec.Item.ID || hits[0].Ranks["text"] != 1 || !strings.Contains(hits[0].Snippet, "**") {
		t.Fatalf("search by card id: %+v", hits)
	}
	// A question with other words still finds it by meaning.
	hits, err = e.svc.Search(e.ctx, ana, Query{Text: "how do billing retries back off?"})
	must(t, err)
	if len(hits) == 0 || hits[0].ID != dec.Item.ID || hits[0].Ranks["vector"] == 0 {
		t.Fatalf("search by meaning: %+v", hits)
	}
	if d, _ := e.svc.Get(e.ctx, ana, dec.Item.ID); d.Item.RetrievedCount < 2 {
		t.Fatalf("retrievals are counted: %d", d.Item.RetrievedCount)
	}
	// Drafts are found only when asked for.
	hits, err = e.svc.Search(e.ctx, ana, Query{Text: "staging database", Statuses: []string{StatusDraft}})
	must(t, err)
	if !slices.Contains(ids(hits), draft.Item.ID) {
		t.Fatalf("drafts on request: %+v", hits)
	}
}

func TestWriteGateMasksAndRejects(t *testing.T) {
	e := setup(t)
	ana := e.who(t, "ana")
	res, err := e.svc.Record(e.ctx, ana, Input{Kind: "gotcha", Title: "Deploy token", Provenance: Provenance{Evidence: "seen in CI"},
		Body: "CI failed because the deploy used ghp_abcdefghijklmnopqrstuvwxyz0123456789AB, which expired. Rotate it in the vault, not in the pipeline file."})
	must(t, err)
	if strings.Contains(res.Item.Body, "ghp_") || !strings.Contains(res.Item.Body, "[redacted:github-token]") || len(res.Redacted) != 1 {
		t.Fatalf("masked: %+v", res)
	}
	_, err = e.svc.Record(e.ctx, ana, Input{Kind: "fact", Title: "keys", Body: "AKIAABCDEFGHIJKLMNOP sk-proj-abcdefghijklmnopqrstuvwxyz012345"})
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("mostly secrets: %v", err)
	}
	_, err = e.svc.Record(e.ctx, ana, Input{Kind: "fact", Title: "big", Body: strings.Repeat("word ", MaxBody/4)})
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "split") {
		t.Fatalf("too big: %v", err)
	}
	for _, in := range []Input{
		{Kind: "opinion", Title: "x", Body: "y"},
		{Kind: "note", Title: "x", Body: "y"},
		{Kind: "fact", Title: "", Body: "y"},
		{Kind: "fact", Title: "x", Body: "y", Visibility: VisibilityTeam},
		{Kind: "fact", Title: "x", Body: "y", Confidence: 2},
	} {
		if _, err := e.svc.Record(e.ctx, ana, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: got %v", in, err)
		}
	}
	// Rules from someone who does not maintain the scope wait for review.
	rule, err := e.svc.Record(e.ctx, ana, Input{Kind: "rule", Project: "app", Title: "Run migrations in CI", Body: "Never run migrations by hand.", Provenance: Provenance{Evidence: "incident 12"}})
	must(t, err)
	if rule.Item.Status != StatusDraft {
		t.Fatalf("rule by a contributor: %s", rule.Item.Status)
	}
	rule, err = e.svc.Record(e.ctx, e.who(t, "bob"), Input{Kind: "rule", Project: "app", Title: "Review migrations", Body: "Two reviews for migrations.", Provenance: Provenance{Evidence: "incident 12"}})
	must(t, err)
	if rule.Item.Status != StatusActive {
		t.Fatalf("rule by an admin: %s", rule.Item.Status)
	}
}

func TestVisibility(t *testing.T) {
	e := setup(t)
	ana, bob, carl, gus := e.who(t, "ana"), e.who(t, "bob"), e.who(t, "carl"), e.who(t, "gus")
	ev := Provenance{Evidence: "observed"}
	rec := func(p identity.Principal, in Input) Item {
		t.Helper()
		in.Kind, in.Provenance = "fact", ev
		r, err := e.svc.Record(e.ctx, p, in)
		must(t, err)
		return r.Item
	}
	private := rec(ana, Input{Title: "zebra private", Body: "zebra notes only for ana", Visibility: VisibilityPrivate})
	team := rec(ana, Input{Title: "zebra team", Body: "zebra notes for the mobile team", Team: "mobile"})
	org := rec(ana, Input{Title: "zebra org", Body: "zebra notes for everyone"})
	app := rec(ana, Input{Title: "zebra app", Body: "zebra notes for the app project", Project: "app"})
	vault := rec(bob, Input{Title: "zebra vault", Body: "zebra notes in the private project", Project: "vault"})

	sees := map[string][]string{
		"ana":  {private.ID, team.ID, org.ID, app.ID},
		"bob":  {org.ID, app.ID, vault.ID},
		"carl": {team.ID, org.ID, app.ID},
		"gus":  {app.ID},
	}
	for user, want := range sees {
		hits, err := e.svc.Search(e.ctx, e.who(t, user), Query{Text: "zebra notes", Limit: 50})
		must(t, err)
		got := ids(hits)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s sees %v, want %v", user, got, want)
		}
	}
	if _, err := e.svc.Get(e.ctx, bob, private.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("private item for bob: %v", err)
	}
	if _, err := e.svc.Get(e.ctx, gus, org.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("org item for a guest: %v", err)
	}
	// Writes.
	if _, err := e.svc.Record(e.ctx, gus, Input{Kind: "fact", Project: "app", Title: "x", Body: "y"}); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("reader writing: %v", err)
	}
	if _, err := e.svc.Record(e.ctx, gus, Input{Kind: "fact", Title: "x", Body: "y"}); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("guest writing org-wide: %v", err)
	}
	if _, err := e.svc.Record(e.ctx, bob, Input{Kind: "fact", Team: "mobile", Title: "x", Body: "y"}); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("outsider writing for a team: %v", err)
	}
	if _, err := e.svc.Search(e.ctx, ana, Query{Text: "zebra", Project: "vault"}); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("searching a project without access: %v", err)
	}
	// A duplicate of someone's private item is not folded into it.
	r, err := e.svc.Record(e.ctx, bob, Input{Kind: "fact", Title: "zebra private", Body: "zebra notes only for ana", Visibility: VisibilityPrivate, Provenance: ev})
	must(t, err)
	if r.Outcome == Duplicate || r.Item.ID == private.ID {
		t.Fatal("dedup leaked a private item")
	}
	// Edits: author or maintainer of the scope.
	if _, err := e.svc.Update(e.ctx, carl, app.ID, "zebra app", "changed", "x"); !errors.Is(err, identity.ErrForbidden) {
		t.Errorf("another contributor editing: %v", err)
	}
	if _, err := e.svc.Update(e.ctx, carl, team.ID, "zebra team", "the team maintainer edits", "fix"); err != nil {
		t.Errorf("team maintainer editing: %v", err)
	}
	// A pinned token sees its project and the org, not other projects.
	pinned := bob
	pinned.PinnedProject = "app"
	hits, err := e.svc.Search(e.ctx, pinned, Query{Text: "zebra notes", Limit: 50})
	must(t, err)
	if got := ids(hits); slices.Contains(got, vault.ID) || !slices.Contains(got, app.ID) {
		t.Errorf("pinned token sees %v", got)
	}
}

func TestLifecycleVersionsAndGraph(t *testing.T) {
	e := setup(t)
	ana, bob := e.who(t, "ana"), e.who(t, "bob")
	file := Provenance{Files: []string{"internal/billing/retry.go"}}
	a, err := e.svc.Record(e.ctx, ana, Input{Kind: "gotcha", Project: "app", Title: "Retry loop double charges", Body: "Without an idempotency key the retry loop charges twice.", Provenance: file})
	must(t, err)
	b, err := e.svc.Record(e.ctx, ana, Input{Kind: "module_note", Project: "app", Title: "Billing package layout", Body: "Gateways live in their own subpackage.", Provenance: file})
	must(t, err)

	// The module note shares a file with the gotcha: the graph brings it in.
	hits, err := e.svc.Search(e.ctx, ana, Query{Text: "idempotency key double charges"})
	must(t, err)
	got := map[string]Hit{}
	for _, h := range hits {
		got[h.ID] = h
	}
	// Both are seeds and each other's neighbor (same file): ties in the
	// graph list are broken by id, so only presence is checked.
	if got[a.Item.ID].Ranks["text"] != 1 || got[b.Item.ID].Ranks["graph"] == 0 || got[b.Item.ID].Ranks["text"] != 0 {
		t.Fatalf("graph neighbor: %+v", hits)
	}

	// Update keeps versions.
	up, err := e.svc.Update(e.ctx, ana, a.Item.ID, "Retry loop double charges", "Without an idempotency key the retry loop charges twice. Fixed by sending the order id as key.", "fixed")
	must(t, err)
	if up.Item.Version != 2 {
		t.Fatalf("version %d", up.Item.Version)
	}
	d, err := e.svc.Get(e.ctx, ana, a.Item.ID)
	must(t, err)
	if len(d.Versions) != 2 || d.Versions[0].Reason != "fixed" || d.Versions[1].Reason != "created" {
		t.Fatalf("versions %+v", d.Versions)
	}

	// Status: the author archives own items; reviews are for maintainers.
	if _, err := e.svc.SetStatus(e.ctx, ana, a.Item.ID, StatusNeedsReview, "?"); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("contributor review: %v", err)
	}
	it, err := e.svc.SetStatus(e.ctx, bob, a.Item.ID, StatusNeedsReview, "customer says it still happens")
	must(t, err)
	if it.Status != StatusNeedsReview {
		t.Fatal(it.Status)
	}
	hits, _ = e.svc.Search(e.ctx, ana, Query{Text: "idempotency"})
	if len(hits) == 0 || hits[0].Warning == "" {
		t.Fatalf("needs_review is flagged: %+v", hits)
	}

	// Superseding archives the old item.
	c, err := e.svc.Record(e.ctx, ana, Input{Kind: "gotcha", Project: "app", Title: "Retries need the order id", Body: "Send the order id as the idempotency key on every retry.", Provenance: file})
	must(t, err)
	must(t, e.svc.Link(e.ctx, ana, c.Item.ID, "supersedes", NodeMemory, a.Item.ID))
	d, _ = e.svc.Get(e.ctx, ana, a.Item.ID)
	if d.Item.Status != StatusArchived || d.Item.SupersededBy != c.Item.ID {
		t.Fatalf("superseded: %+v", d.Item)
	}
	if err := e.svc.Link(e.ctx, ana, c.Item.ID, "likes", "file", "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown relation: %v", err)
	}
}

func TestWorkingNotes(t *testing.T) {
	e := setup(t)
	ana := e.who(t, "ana")
	clock := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)
	e.svc.now = func() time.Time { return clock }
	_, err := e.svc.AppendWorking(e.ctx, ana, "app", "Started on the retry bug.")
	must(t, err)
	clock = clock.Add(time.Hour)
	r, err := e.svc.AppendWorking(e.ctx, ana, "app", "Found it: no idempotency key. password=hunter2hunter2")
	must(t, err)
	if strings.Contains(r.Item.Body, "hunter2") {
		t.Fatal("secrets are masked in working notes")
	}
	note, err := e.svc.Working(e.ctx, ana, "app", "")
	must(t, err)
	if note.ID != r.Item.ID || !strings.Contains(note.Body, "**14:30** Started") || !strings.Contains(note.Body, "**15:30** Found it") || note.Visibility != VisibilityPrivate {
		t.Fatalf("note: %+v", note)
	}
	// Another day, another note.
	clock = clock.Add(24 * time.Hour)
	r2, err := e.svc.AppendWorking(e.ctx, ana, "app", "Shipping the fix.")
	must(t, err)
	if r2.Item.ID == note.ID {
		t.Fatal("one note per day")
	}
	// Private to ana, and searchable by her.
	if _, err := e.svc.Working(e.ctx, e.who(t, "bob"), "app", "2026-12-07"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else's note: %v", err)
	}
	if _, err := e.svc.AppendWorking(e.ctx, ana, "vault", "x"); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("note in a project without access: %v", err)
	}
	hits, err := e.svc.Search(e.ctx, ana, Query{Text: "idempotency", Layer: LayerWorking})
	must(t, err)
	if len(hits) != 1 || hits[0].ID != note.ID {
		t.Fatalf("working notes are searchable: %+v", hits)
	}
	// Appending embeds only the new chunk.
	n, err := e.svc.Backfill(e.ctx, 100)
	must(t, err)
	if n != 2 {
		t.Fatalf("backfill embedded %d chunks", n)
	}
	_, err = e.svc.AppendWorking(e.ctx, ana, "app", "Fix merged.")
	must(t, err)
	if n, _ := e.svc.Backfill(e.ctx, 100); n != 1 {
		t.Fatalf("after an append, backfill embedded %d chunks", n)
	}
}

func TestEmbeddingsDownAndBackfill(t *testing.T) {
	e := setup(t)
	ana := e.who(t, "ana")
	e.emb.fail.Store(true)
	r, err := e.svc.Record(e.ctx, ana, Input{Kind: "fact", Title: "Queue limits", Body: "The job queue holds at most ten thousand jobs.", Provenance: Provenance{Evidence: "load test"}})
	must(t, err)
	if r.Item.Status != StatusActive || len(r.Notes) == 0 {
		t.Fatalf("stored without vectors: %+v", r)
	}
	// Search still works by text.
	hits, err := e.svc.Search(e.ctx, ana, Query{Text: "job queue"})
	must(t, err)
	if len(hits) != 1 {
		t.Fatalf("text search while the API is down: %+v", hits)
	}
	if _, err := e.svc.Backfill(e.ctx, 100); err == nil {
		t.Fatal("backfill reports the API error")
	}
	e.emb.fail.Store(false)
	n, err := e.svc.Backfill(e.ctx, 100)
	must(t, err)
	if n != 1 {
		t.Fatalf("backfilled %d", n)
	}
	hits, err = e.svc.Search(e.ctx, ana, Query{Text: "how many jobs fit"})
	must(t, err)
	if len(hits) != 1 || hits[0].Ranks["vector"] != 1 {
		t.Fatalf("vector search after backfill: %+v", hits)
	}
}

func TestWithoutEmbeddings(t *testing.T) {
	e := setup(t)
	svc, err := New(e.st.DB(), Config{}, nil, nil)
	must(t, err)
	ana := e.who(t, "ana")
	_, err = svc.Record(e.ctx, ana, Input{Kind: "fact", Title: "Ação de cobrança", Body: "A régua de cobrança envia lembretes no 3º dia.", Provenance: Provenance{Evidence: "manual"}})
	must(t, err)
	// unaccent: searching without accents finds accented text.
	hits, err := svc.Search(e.ctx, ana, Query{Text: "acao regua cobranca"})
	must(t, err)
	if len(hits) != 1 || hits[0].Ranks["vector"] != 0 {
		t.Fatalf("text only: %+v", hits)
	}
}

func TestChunk(t *testing.T) {
	long := strings.Repeat("Sentence number one is here. ", 200)
	cs := chunk("T", "short para\n\n"+long+"\n\nlast")
	if len(cs) < 4 {
		t.Fatalf("%d chunks", len(cs))
	}
	total := 0
	for _, c := range cs {
		if len(c.text) > chunkSize || c.title != "T" {
			t.Fatalf("chunk of %d bytes", len(c.text))
		}
		total += len(c.text)
	}
	if total < len(long)-200 {
		t.Fatal("text was lost")
	}
	if cs := chunk("T", strings.Repeat("é", 2000)); !strings.HasPrefix(cs[1].text, "é") {
		t.Fatal("chunks never split a UTF-8 sequence")
	}
}

func TestContextBudgetAndFeedback(t *testing.T) {
	e := setup(t)
	// The generated facts are near duplicates of each other: without
	// embeddings the gate only folds exact duplicates.
	var err error
	e.svc, err = New(e.st.DB(), Config{}, nil, nil)
	must(t, err)
	ana, bob := e.who(t, "ana"), e.who(t, "bob")
	ana.Project = "app"
	ev := Provenance{Evidence: "observed"}
	_, err = e.svc.Record(e.ctx, bob, Input{Kind: "rule", Title: "Small PRs", Body: "Keep PRs under 400 lines.", Provenance: ev})
	must(t, err)
	var last string
	for i := range 30 {
		r, err := e.svc.Record(e.ctx, ana, Input{Kind: "fact", Project: "app", Title: "Fact " + strings.Repeat("x", i),
			Body: strings.Repeat("A long fact about the app. ", 20), Provenance: ev})
		must(t, err)
		last = r.Item.ID
	}
	_, err = e.svc.Record(e.ctx, ana, Input{Kind: "fact", Project: "vault", Title: "x", Body: "y", Provenance: ev})
	if !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
	pack, err := e.svc.Context(e.ctx, ana, "", 500)
	must(t, err)
	size := 0
	for _, r := range append(append(pack.Rules, pack.Working...), pack.Knowledge...) {
		size += len(r.Title) + len(r.Text)
	}
	if pack.Project != "app" || len(pack.Rules) != 1 || !pack.Truncated || size > 500*charsPerToken || len(pack.Knowledge) == 0 {
		t.Fatalf("pack of %d chars: %+v", size, pack)
	}
	// Useful items rise to the top.
	_, err = e.svc.Feedback(e.ctx, bob, last, SignalUseful, "", "q")
	must(t, err)
	pack, _ = e.svc.Context(e.ctx, ana, "app", 500)
	if pack.Knowledge[0].ID != last {
		t.Fatalf("most useful first: %+v", pack.Knowledge[0])
	}
	if _, err := e.svc.Context(e.ctx, ana, "vault", 0); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("project without access: %v", err)
	}
	if !strings.Contains(pack.Markdown(), "## Rules") || !strings.Contains(pack.Markdown(), last) {
		t.Fatal("markdown")
	}
	// Flags need a reason, move active items to review, and need read access.
	if _, err := e.svc.Feedback(e.ctx, bob, last, SignalOutdated, "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	it, err := e.svc.Feedback(e.ctx, bob, last, SignalOutdated, "changed in v2", "")
	must(t, err)
	if it.Status != StatusNeedsReview || it.UsefulCount != 1 {
		t.Fatalf("flag: %+v", it)
	}
	if _, err := e.svc.Feedback(e.ctx, e.who(t, "gus"), last, SignalUseful, "", ""); err != nil {
		t.Fatalf("gus reads app: %v", err)
	}
}
