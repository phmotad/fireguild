// Package curate runs the weekly curation of team memory
// (docs/spec/06-curation.md, level 3). Once a week it looks at each
// organization's active, shared knowledge and:
//
//   - flags items whose files were removed, renamed or changed a lot by
//     merged pull requests since the item was written (needs_review);
//   - archives items nobody used in 90 days and with low confidence (low
//     risk, undone in one click for 30 days), or proposes it for decisions
//     and rules;
//   - proposes a rule from knowledge seen in 3 or more sessions, pull
//     requests or days of notes;
//   - asks a model (task contradictions) about groups of similar items, or
//     items about the same files: it proposes merged pages and flags
//     contradictions, without choosing a winner.
//
// The curation only proposes: merges and rules are drafts that a curator
// approves. Flags and the low-risk archive are applied at once and logged
// as proposals too, so the review queue shows what changed and why.
// Private items are never read.
package curate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
)

// Run statuses.
const (
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

// Proposal kinds.
const (
	KindMerge         = "merge"
	KindContradiction = "contradiction"
	KindStaleCode     = "stale_code"
	KindAged          = "aged"
	KindPromote       = "promote"
)

// Risks (docs/spec/06-curation.md, level 4).
const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// Proposal statuses.
const (
	Open      = "open"
	Applied   = "applied"
	Dismissed = "dismissed"
	Undone    = "undone"
)

// Actor is who writes the curation's drafts and flags.
const Actor = "curation"

// Thresholds and limits.
const (
	similarity  = 0.85 // embedding similarity that makes two items a pair
	maxPairs    = 400  // candidate pairs of each kind
	maxClusters = 30   // groups sent to the model per run
	maxCluster  = 6    // items per group
	agedAfter   = 90 * 24 * time.Hour
	agedBelow   = 0.5
	codeLines   = 200 // lines changed in a file that make an item suspect
	promoteMin  = 3   // distinct sessions, pull requests or notes
	maxPerStep  = 50
	// UndoWindow is how long an automatic archive can be undone.
	UndoWindow = 30 * 24 * time.Hour
)

// Completer runs a model task; *llm.Service is one.
type Completer interface {
	Complete(ctx context.Context, org, task string, r llm.Request) (llm.Response, error)
}

// Options wire the service.
type Options struct {
	Memory *memory.Service
	LLM    Completer
	// Weekday and Hour (local, in the memory's time zone) start the weekly
	// run; Off turns it off.
	Weekday time.Weekday
	Hour    int
	Off     bool
	Log     *slog.Logger
}

// Service runs curations and acts on their proposals.
type Service struct {
	db      *sql.DB
	mem     *memory.Service
	llm     Completer
	weekday time.Weekday
	hour    int
	off     bool
	log     *slog.Logger
	now     func() time.Time
}

// New returns the service.
func New(db *sql.DB, o Options) *Service {
	s := &Service{db: db, mem: o.Memory, llm: o.LLM, weekday: o.Weekday, hour: o.Hour, off: o.Off, log: o.Log, now: time.Now}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s
}

// Schedule describes the weekly run ("" when it is off).
func (s *Service) Schedule() string {
	if s.off {
		return ""
	}
	return fmt.Sprintf("%ss after %d:00", s.weekday, s.hour)
}

// When says the weekday and hour of the weekly run; on is false when it is
// turned off.
func (s *Service) When() (day time.Weekday, hour int, on bool) {
	return s.weekday, s.hour, !s.off
}

// Week is the ISO week a time falls in, such as 2026-W49.
func Week(t time.Time) string {
	y, w := t.ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

// ThisWeek is the current week in the memory's time zone.
func (s *Service) ThisWeek() string { return Week(s.now().In(s.mem.Location())) }

// due reports whether this week's run time has come.
func (s *Service) due() bool {
	now := s.now().In(s.mem.Location())
	off := func(d time.Weekday) int { return (int(d) + 6) % 7 } // Monday first
	return off(now.Weekday()) > off(s.weekday) || off(now.Weekday()) == off(s.weekday) && now.Hour() >= s.hour
}

// Run is one organization's curation of one week.
type Run struct {
	Org        string    `json:"org"`
	Week       string    `json:"week"`
	Status     string    `json:"status"`
	Checked    int       `json:"checked"`
	Proposals  int       `json:"proposals"`
	Applied    int       `json:"applied"`
	Cost       float64   `json:"cost"`
	Note       string    `json:"note,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedBy  string    `json:"started_by,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// Proposal is one thing the curation found: a draft to approve (open) or
// a change it made (applied).
type Proposal struct {
	ID        int64     `json:"id"`
	Org       string    `json:"org"`
	Week      string    `json:"week"`
	Kind      string    `json:"kind"`
	Risk      string    `json:"risk"`
	Status    string    `json:"status"`
	Project   string    `json:"project,omitempty"`
	Items     []string  `json:"items"`
	Draft     string    `json:"draft,omitempty"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
	DecidedBy string    `json:"decided_by,omitempty"`
	DecidedAt time.Time `json:"decided_at,omitzero"`
}

// CanUndo reports whether the proposal is an automatic archive still
// inside the undo window.
func (p Proposal) CanUndo(now time.Time) bool {
	return p.Kind == KindAged && p.Status == Applied && p.DecidedBy == Actor && now.Sub(p.CreatedAt) < UndoWindow
}

// Errors.
var (
	ErrAlreadyRan = errors.New("this week was already curated; force runs it again")
	ErrNotFound   = errors.New("curation proposal not found")
	ErrDecided    = errors.New("this proposal was already decided")
)

// Loop runs the weekly curation of every organization once the weekday and
// hour come, until ctx ends.
func (s *Service) Loop(ctx context.Context) {
	if s.off {
		return
	}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if s.due() {
			s.runAll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) runAll(ctx context.Context) {
	ctx = tenant.All(ctx, tenant.Worker)
	week := s.ThisWeek()
	rows, err := s.db.QueryContext(ctx, `SELECT slug FROM orgs WHERE slug NOT IN (SELECT org FROM curation_runs WHERE week = $1) ORDER BY slug`, week)
	if err != nil {
		s.log.Warn("curation: listing organizations failed", "err", err)
		return
	}
	var orgs []string
	for rows.Next() {
		var o string
		if rows.Scan(&o) == nil {
			orgs = append(orgs, o)
		}
	}
	rows.Close()
	for _, org := range orgs {
		run, err := s.RunWeek(ctx, org, "", false)
		switch {
		case errors.Is(err, ErrAlreadyRan):
		case err != nil:
			s.log.Warn("curation failed", "org", org, "week", week, "err", err)
		case run.Proposals+run.Applied > 0:
			s.log.Info("curation done", "org", org, "week", week, "proposals", run.Proposals, "applied", run.Applied, "cost", run.Cost)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// Runs lists an organization's latest runs, newest first.
func (s *Service) Runs(ctx context.Context, org string, limit int) ([]Run, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 || limit > 100 {
		limit = 8
	}
	rows, err := s.db.QueryContext(ctx, `SELECT org, week, status, checked, proposals, applied, cost, note, error, started_by, started_at, finished_at
		FROM curation_runs WHERE org = $1 ORDER BY week DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var start, end int64
		if err := rows.Scan(&r.Org, &r.Week, &r.Status, &r.Checked, &r.Proposals, &r.Applied, &r.Cost, &r.Note, &r.Error, &r.StartedBy, &start, &end); err != nil {
			return nil, err
		}
		r.StartedAt = time.Unix(start, 0).UTC()
		if end > 0 {
			r.FinishedAt = time.Unix(end, 0).UTC()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RunWeek curates an organization now, as this week's run. A week runs
// once; force runs it again. by is who asked, "" for the weekly run.
func (s *Service) RunWeek(ctx context.Context, org, by string, force bool) (Run, error) {
	ctx = tenant.Org(ctx, org)
	run, err := s.Claim(ctx, org, by, force)
	if err != nil {
		return run, err
	}
	return s.Finish(ctx, run)
}

// Claim marks this week as running, or says why it cannot run; Finish then
// does the work.
func (s *Service) Claim(ctx context.Context, org, by string, force bool) (Run, error) {
	ctx = tenant.Org(ctx, org)
	run := Run{Org: org, Week: s.ThisWeek(), Status: StatusRunning, StartedBy: by, StartedAt: s.now().UTC().Truncate(time.Second)}
	q := `INSERT INTO curation_runs(org, week, status, started_by, started_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT (org, week) DO `
	if force {
		q += `UPDATE SET status=EXCLUDED.status, started_by=EXCLUDED.started_by, started_at=EXCLUDED.started_at, finished_at=0,
			checked=0, proposals=0, applied=0, cost=0, note='', error='' WHERE curation_runs.status <> 'running'`
	} else {
		q += `NOTHING`
	}
	res, err := s.db.ExecContext(ctx, q, org, run.Week, StatusRunning, by, run.StartedAt.Unix())
	if err != nil {
		return run, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return run, ErrAlreadyRan
	}
	return run, nil
}

// Finish curates a claimed week and stores the outcome.
func (s *Service) Finish(ctx context.Context, run Run) (Run, error) {
	ctx = tenant.Org(ctx, run.Org)
	err := s.curate(ctx, &run)
	run.Status = StatusDone
	if err != nil {
		run.Status, run.Error = StatusFailed, err.Error()
	}
	run.FinishedAt = s.now().UTC().Truncate(time.Second)
	if _, uerr := s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE curation_runs SET status=$1, checked=$2, proposals=$3, applied=$4,
		cost=$5, note=$6, error=$7, finished_at=$8 WHERE org=$9 AND week=$10`, run.Status, run.Checked, run.Proposals, run.Applied,
		run.Cost, trim(run.Note, 500), trim(run.Error, 500), run.FinishedAt.Unix(), run.Org, run.Week); uerr != nil && err == nil {
		err = uerr
	}
	return run, err
}

func (s *Service) curate(ctx context.Context, run *Run) error {
	ctx = tenant.Org(ctx, run.Org)
	for _, step := range []func(context.Context, *Run) error{s.staleCode, s.aged, s.promote, s.review} {
		if err := step(ctx, run); err != nil {
			return err
		}
	}
	return nil
}

// actor is the curation acting on an item: it maintains the item's scope,
// and nothing else.
func actor(it memory.Item) identity.Principal {
	p := identity.Principal{Org: it.Org, UserID: Actor, Name: "Weekly curation", Kind: identity.KindService, OrgRole: identity.RoleMember,
		Projects: map[string]string{}, Teams: map[string]string{}, Scopes: []string{identity.ScopeMemoryRead, identity.ScopeMemoryWrite}}
	if it.Project != "" {
		p.Projects[it.Project] = identity.ProjectMaintainer
	} else {
		p.OrgRole = identity.RoleAdmin
	}
	if it.Team != "" {
		p.Teams[it.Team] = identity.TeamMaintainer
	}
	return p
}

// propose stores a proposal.
func (s *Service) propose(ctx context.Context, run *Run, p Proposal) error {
	ctx = tenant.Org(ctx, run.Org)
	p.Org, p.Week = run.Org, run.Week
	decidedBy, decidedAt := "", int64(0)
	if p.Status == Applied {
		decidedBy, decidedAt = Actor, s.now().Unix()
		run.Applied++
	} else {
		run.Proposals++
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO curation_proposals(org, week, kind, risk, status, project, items, draft, reason, created_at, decided_by, decided_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, p.Org, p.Week, p.Kind, p.Risk, p.Status, p.Project, p.Items, p.Draft,
		trim(p.Reason, 1000), s.now().Unix(), decidedBy, decidedAt)
	return err
}

// pending reports whether an item already has a proposal of a kind in one
// of the statuses.
func (s *Service) pending(ctx context.Context, org, kind, item string, statuses ...string) bool {
	ctx = tenant.Org(ctx, org)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_proposals WHERE org = $1 AND kind = $2 AND $3 = ANY(items) AND status = ANY($4)`,
		org, kind, item, statuses).Scan(&n)
	return err != nil || n > 0
}

// dismissedSince reports whether a curator dismissed a proposal of a kind
// about the item after a time.
func (s *Service) dismissedSince(ctx context.Context, org, kind, item string, since time.Time) bool {
	ctx = tenant.Org(ctx, org)
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_proposals WHERE org = $1 AND kind = $2 AND $3 = ANY(items) AND status = $4 AND decided_at > $5`,
		org, kind, item, Dismissed, since.Unix()).Scan(&n)
	return err != nil || n > 0
}

// staleCode flags knowledge about files that moved.
func (s *Service) staleCode(ctx context.Context, run *Run) error {
	ctx = tenant.Org(ctx, run.Org)
	changes, err := s.mem.ChangedCode(ctx, run.Org, codeLines, maxPerStep)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, c := range changes {
		if done[c.Item.ID] {
			continue
		}
		done[c.Item.ID] = true
		run.Checked++
		reason := fmt.Sprintf("%s changed by %d lines in merged pull requests since this was written", c.Path, c.Lines)
		if c.Gone {
			reason = c.Path + " was removed or renamed since this was written"
		}
		if c.PRURL != "" {
			reason += " (latest: " + c.PRURL + ")"
		}
		if _, err := s.mem.SetStatus(ctx, actor(c.Item), c.Item.ID, memory.StatusNeedsReview, "weekly curation: "+reason); err != nil {
			s.log.Warn("curation: flag failed", "item", c.Item.ID, "err", err)
			continue
		}
		if err := s.propose(ctx, run, Proposal{Kind: KindStaleCode, Risk: RiskMedium, Status: Applied, Project: c.Item.Project,
			Items: []string{c.Item.ID}, Reason: reason}); err != nil {
			return err
		}
	}
	return nil
}

// aged archives knowledge nobody uses; decisions and rules wait for their
// scope's owner.
func (s *Service) aged(ctx context.Context, run *Run) error {
	ctx = tenant.Org(ctx, run.Org)
	items, err := s.mem.Aged(ctx, run.Org, s.now().Add(-agedAfter), agedBelow, maxPerStep)
	if err != nil {
		return err
	}
	for _, it := range items {
		run.Checked++
		reason := fmt.Sprintf("not retrieved, used or changed in %d days, and confidence %.2f", int(agedAfter.Hours()/24), it.Confidence)
		if it.Kind == "decision" || it.Kind == "rule" {
			// A curator who said no is asked again only after another idle period.
			if s.pending(ctx, run.Org, KindAged, it.ID, Open) || s.dismissedSince(ctx, run.Org, KindAged, it.ID, s.now().Add(-agedAfter)) {
				continue
			}
			if err := s.propose(ctx, run, Proposal{Kind: KindAged, Risk: RiskHigh, Status: Open, Project: it.Project,
				Items: []string{it.ID}, Reason: "archive this " + it.Kind + ": " + reason}); err != nil {
				return err
			}
			continue
		}
		if _, err := s.mem.SetStatus(ctx, actor(it), it.ID, memory.StatusArchived, "weekly curation: "+reason); err != nil {
			s.log.Warn("curation: archive failed", "item", it.ID, "err", err)
			continue
		}
		if err := s.propose(ctx, run, Proposal{Kind: KindAged, Risk: RiskLow, Status: Applied, Project: it.Project,
			Items: []string{it.ID}, Reason: "archived: " + reason}); err != nil {
			return err
		}
	}
	return nil
}

// promote proposes rules from knowledge the team keeps running into.
func (s *Service) promote(ctx context.Context, run *Run) error {
	ctx = tenant.Org(ctx, run.Org)
	cands, err := s.mem.Promotable(ctx, run.Org, promoteMin, maxPerStep)
	if err != nil {
		return err
	}
	for _, c := range cands {
		it := c.Item
		if s.pending(ctx, run.Org, KindPromote, it.ID, Open, Applied, Dismissed) {
			continue
		}
		run.Checked++
		reason := fmt.Sprintf("this %s came up in %d sessions, pull requests or days of notes", it.Kind, c.Sources)
		r, err := s.mem.Record(ctx, actor(it), memory.Input{Kind: "rule", Project: it.Project, Team: it.Team, Visibility: it.Visibility,
			Title: it.Title, Body: it.Body, Confidence: it.Confidence, Draft: true, DerivedFrom: []string{it.ID},
			Provenance: memory.Provenance{Client: Actor, Evidence: "Proposed by the weekly curation: " + reason, Files: it.Provenance.Files}})
		if err != nil {
			s.log.Warn("curation: rule draft not recorded", "item", it.ID, "err", err)
			continue
		}
		if r.Outcome == memory.Duplicate {
			continue
		}
		if err := s.propose(ctx, run, Proposal{Kind: KindPromote, Risk: RiskHigh, Status: Open, Project: it.Project,
			Items: []string{it.ID}, Draft: r.Item.ID, Reason: "make it a rule: " + reason}); err != nil {
			return err
		}
	}
	return nil
}

type pairKey struct{ a, b string }

func key(a, b string) pairKey {
	if a > b {
		a, b = b, a
	}
	return pairKey{a, b}
}

// groups joins pairs into connected groups, in order of appearance.
func groups(pairs [][2]string) [][]string {
	parent := map[string]string{}
	var order []string
	var find func(string) string
	find = func(x string) string {
		if _, ok := parent[x]; !ok {
			parent[x] = x
			order = append(order, x)
		}
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	for _, p := range pairs {
		a, b := find(p[0]), find(p[1])
		if a != b {
			parent[b] = a
		}
	}
	index := map[string]int{}
	var out [][]string
	for _, x := range order {
		r := find(x)
		i, ok := index[r]
		if !ok {
			i = len(out)
			index[r] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], x)
	}
	return out
}

type judged struct{ hashA, hashB string }

// review asks the model about groups of related items.
func (s *Service) review(ctx context.Context, run *Run) error {
	ctx = tenant.Org(ctx, run.Org)
	similar, err := s.mem.SimilarPairs(ctx, run.Org, similarity, maxPairs)
	if err != nil {
		return err
	}
	files, err := s.mem.FilePairs(ctx, run.Org, maxPairs)
	if err != nil {
		return err
	}
	pairs := append(similar, files...)
	if len(pairs) == 0 {
		return nil
	}
	var ids []string
	for _, p := range pairs {
		ids = append(ids, p[0], p[1])
	}
	items, hashes, err := s.mem.Curatable(ctx, run.Org, ids)
	if err != nil {
		return err
	}
	byID := map[string]memory.Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	seen, err := s.judgedPairs(ctx, run.Org, ids)
	if err != nil {
		return err
	}
	// A group is worth a model call when one of its pairs is new or one of
	// its items changed since it was judged.
	fresh := func(group []string) bool {
		for i, a := range group {
			for _, b := range group[i+1:] {
				k := key(a, b)
				j, ok := seen[k]
				if !ok || j.hashA != hashes[k.a] || j.hashB != hashes[k.b] {
					return true
				}
			}
		}
		return false
	}
	sent := 0
	for _, g := range groups(pairs) {
		var group []memory.Item
		var gids []string
		for _, id := range g {
			if it, ok := byID[id]; ok && len(group) < maxCluster {
				group, gids = append(group, it), append(gids, id)
			}
		}
		if len(group) < 2 || !fresh(gids) {
			continue
		}
		if sent == maxClusters {
			run.Note = join(run.Note, fmt.Sprintf("only %d groups of related items were reviewed; the rest wait for the next run", maxClusters))
			break
		}
		sent++
		run.Checked += len(group)
		verdicts, cost, err := s.judge(ctx, run, group)
		run.Cost += cost
		switch {
		case errors.Is(err, llm.ErrNotConfigured):
			run.Note = join(run.Note, "no model for the contradictions task (panel: Models): merges and contradictions were not checked")
			return nil
		case errors.Is(err, llm.ErrBudget):
			run.Note = join(run.Note, "stopped: the monthly model budget is used up")
			return nil
		case err != nil:
			run.Note = join(run.Note, "a group was not reviewed: "+err.Error())
			continue
		}
		if err := s.remember(ctx, run.Org, gids, hashes, verdicts); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) judgedPairs(ctx context.Context, org string, ids []string) (map[pairKey]judged, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT a, b, hash_a, hash_b FROM curation_pairs WHERE org = $1 AND a = ANY($2) AND b = ANY($2)`, org, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[pairKey]judged{}
	for rows.Next() {
		var k pairKey
		var j judged
		if err := rows.Scan(&k.a, &k.b, &j.hashA, &j.hashB); err != nil {
			return nil, err
		}
		out[k] = j
	}
	return out, rows.Err()
}

// remember stores the verdict on every pair of a group, with the text it
// was given, so an unchanged group is not paid for again.
func (s *Service) remember(ctx context.Context, org string, ids []string, hashes map[string]string, verdicts map[pairKey]string) error {
	ctx = tenant.Org(ctx, org)
	for i, a := range ids {
		for _, b := range ids[i+1:] {
			k := key(a, b)
			v := verdicts[k]
			if v == "" {
				v = "none"
			}
			if _, err := s.db.ExecContext(ctx, `INSERT INTO curation_pairs(org, a, b, hash_a, hash_b, verdict, judged_at) VALUES($1,$2,$3,$4,$5,$6,$7)
				ON CONFLICT (org, a, b) DO UPDATE SET hash_a=EXCLUDED.hash_a, hash_b=EXCLUDED.hash_b, verdict=EXCLUDED.verdict, judged_at=EXCLUDED.judged_at`,
				org, k.a, k.b, hashes[k.a], hashes[k.b], v, s.now().Unix()); err != nil {
				return err
			}
		}
	}
	return nil
}

type verdict struct {
	Merges []struct {
		Items  []int  `json:"items"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Reason string `json:"reason"`
	} `json:"merges"`
	Contradictions []struct {
		Items  []int  `json:"items"`
		Reason string `json:"reason"`
	} `json:"contradictions"`
}

// judge sends one group to the model and acts on the answer.
func (s *Service) judge(ctx context.Context, run *Run, group []memory.Item) (map[pairKey]string, float64, error) {
	ctx = tenant.Org(ctx, run.Org)
	res, err := s.llm.Complete(ctx, run.Org, "contradictions", llm.Request{System: reviewSystem, JSON: true, MaxTokens: 2000,
		Messages: []llm.Message{{Role: "user", Content: reviewPrompt(group)}}})
	if err != nil {
		return nil, res.Cost, err
	}
	var out verdict
	if err := llm.DecodeJSON(res.Text, &out); err != nil {
		return nil, res.Cost, err
	}
	pick := func(nums []int) []memory.Item {
		var its []memory.Item
		for _, n := range nums {
			if n >= 1 && n <= len(group) && !slices.ContainsFunc(its, func(it memory.Item) bool { return it.ID == group[n-1].ID }) {
				its = append(its, group[n-1])
			}
		}
		return its
	}
	verdicts := map[pairKey]string{}
	for _, m := range out.Merges {
		its := pick(m.Items)
		title, body := strings.TrimSpace(m.Title), strings.TrimSpace(m.Body)
		if len(its) < 2 || title == "" || body == "" || slices.ContainsFunc(its, func(it memory.Item) bool { return it.Kind != its[0].Kind }) {
			continue
		}
		if err := s.merge(ctx, run, its, title, body, strings.TrimSpace(m.Reason)); err != nil {
			return verdicts, res.Cost, err
		}
		for i, a := range its {
			for _, b := range its[i+1:] {
				verdicts[key(a.ID, b.ID)] = KindMerge
			}
		}
	}
	for _, c := range out.Contradictions {
		its := pick(c.Items)
		if len(its) != 2 {
			continue
		}
		if err := s.contradiction(ctx, run, its[0], its[1], strings.TrimSpace(c.Reason)); err != nil {
			return verdicts, res.Cost, err
		}
		verdicts[key(its[0].ID, its[1].ID)] = KindContradiction
	}
	return verdicts, res.Cost, nil
}

// merge records the merged page as a draft that would supersede the items.
func (s *Service) merge(ctx context.Context, run *Run, its []memory.Item, title, body, reason string) error {
	ctx = tenant.Org(ctx, run.Org)
	ids := make([]string, len(its))
	var files []string
	conf := 0.0
	for i, it := range its {
		ids[i] = it.ID
		conf = max(conf, it.Confidence)
		for _, f := range it.Provenance.Files {
			if !slices.Contains(files, f) && len(files) < 20 {
				files = append(files, f)
			}
		}
	}
	if reason == "" {
		reason = "they say the same thing"
	}
	first := its[0]
	r, err := s.mem.Record(ctx, actor(first), memory.Input{Kind: first.Kind, Project: first.Project, Team: first.Team, Visibility: first.Visibility,
		Title: trim(title, memory.MaxTitle), Body: body, Confidence: conf, Draft: true, DerivedFrom: ids,
		Provenance: memory.Provenance{Client: Actor, Evidence: fmt.Sprintf("Proposed by the weekly curation to replace %d items: %s", len(its), trim(reason, 500)), Files: files}})
	if err != nil {
		s.log.Warn("curation: merged draft not recorded", "items", ids, "err", err)
		return nil
	}
	if r.Outcome == memory.Duplicate {
		return nil
	}
	return s.propose(ctx, run, Proposal{Kind: KindMerge, Risk: RiskMedium, Status: Open, Project: first.Project, Items: ids,
		Draft: r.Item.ID, Reason: "merge " + fmt.Sprint(len(its)) + " items: " + reason})
}

// contradiction flags both items and links them; people pick the winner.
func (s *Service) contradiction(ctx context.Context, run *Run, a, b memory.Item, reason string) error {
	ctx = tenant.Org(ctx, run.Org)
	if reason == "" {
		reason = "they make opposite claims"
	}
	if err := s.mem.Link(ctx, actor(a), a.ID, "contradicts", memory.NodeMemory, b.ID); err != nil {
		s.log.Warn("curation: contradiction not linked", "a", a.ID, "b", b.ID, "err", err)
		return nil
	}
	for _, x := range []struct{ it, other memory.Item }{{a, b}, {b, a}} {
		if _, err := s.mem.SetStatus(ctx, actor(x.it), x.it.ID, memory.StatusNeedsReview,
			fmt.Sprintf("weekly curation: contradicts %s (%q): %s", x.other.ID, trim(x.other.Title, 80), trim(reason, 300))); err != nil {
			s.log.Warn("curation: flag failed", "item", x.it.ID, "err", err)
		}
	}
	return s.propose(ctx, run, Proposal{Kind: KindContradiction, Risk: RiskMedium, Status: Applied, Project: a.Project,
		Items: []string{a.ID, b.ID}, Reason: reason})
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func trim(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
