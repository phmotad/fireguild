// Package consolidate runs the daily consolidation of team memory
// (docs/spec/05-memoria.md): after the day ends, a model reads what each
// project's people and agents wrote that day (working notes, session and
// pull request summaries) and proposes the knowledge worth keeping:
// decisions, gotchas, rules and facts. Proposals are drafts, out of search
// until a person approves them.
//
// Privacy decides the batches. A person's private material (their working
// notes and sessions) is read alone, and what comes out of it is a private
// draft of that person: they share it with the project, or discard it.
// Material the project already sees (pull request summaries) gives drafts
// for the project's curators.
package consolidate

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
	StatusSkipped = "skipped" // no model for the extract task
	StatusFailed  = "failed"
)

// Actor writes the proposals made from shared material.
const Actor = "consolidation"

// Limits of one run.
const (
	maxBatches     = 40    // per organization and day
	maxProposals   = 5     // per batch
	maxSourceChars = 3000  // per source item
	maxBatchChars  = 24000 // per batch
	maxKnown       = 40    // titles of known items shown to the model
)

// Kinds the model may propose.
var proposalKinds = []string{"decision", "gotcha", "rule", "fact"}

// Completer runs a model task; *llm.Service is one.
type Completer interface {
	Complete(ctx context.Context, org, task string, r llm.Request) (llm.Response, error)
}

// Options wire the service.
type Options struct {
	Memory *memory.Service
	LLM    Completer
	// Principal returns a person's current access in an organization.
	Principal func(org, user string) (identity.Principal, error)
	// Hour is the local hour after which yesterday is consolidated; -1 off.
	Hour int
	Log  *slog.Logger
}

// Service runs consolidations.
type Service struct {
	db        *sql.DB
	mem       *memory.Service
	llm       Completer
	principal func(org, user string) (identity.Principal, error)
	hour      int
	log       *slog.Logger
	now       func() time.Time
}

// New returns the service.
func New(db *sql.DB, o Options) *Service {
	s := &Service{db: db, mem: o.Memory, llm: o.LLM, principal: o.Principal, hour: o.Hour, log: o.Log, now: time.Now}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s
}

// Hour is the local hour of the daily run; -1 when it is off.
func (s *Service) Hour() int { return s.hour }

// Run is one organization's consolidation of one day.
type Run struct {
	Org        string    `json:"org"`
	Day        string    `json:"day"`
	Status     string    `json:"status"`
	Sources    int       `json:"sources"`
	Batches    int       `json:"batches"`
	Proposals  int       `json:"proposals"`
	Cost       float64   `json:"cost"`
	Note       string    `json:"note,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedBy  string    `json:"started_by,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// Errors.
var (
	ErrAlreadyRan = errors.New("this day was already consolidated; force runs it again")
	ErrInvalid    = errors.New("invalid consolidation")
)

// Yesterday is the day the daily run consolidates, in the memory's zone.
func (s *Service) Yesterday() string {
	return s.now().In(s.mem.Location()).AddDate(0, 0, -1).Format("2006-01-02")
}

// Loop runs yesterday's consolidation of every organization once the local
// hour is reached, until ctx ends.
func (s *Service) Loop(ctx context.Context) {
	if s.hour < 0 {
		return
	}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if s.now().In(s.mem.Location()).Hour() >= s.hour {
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
	day := s.Yesterday()
	rows, err := s.db.QueryContext(ctx, `SELECT slug FROM orgs WHERE slug NOT IN (SELECT org FROM consolidation_runs WHERE day = $1) ORDER BY slug`, day)
	if err != nil {
		s.log.Warn("consolidation: listing organizations failed", "err", err)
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
		run, err := s.RunDay(ctx, org, day, "", false)
		switch {
		case errors.Is(err, ErrAlreadyRan):
		case err != nil:
			s.log.Warn("consolidation failed", "org", org, "day", day, "err", err)
		case run.Proposals > 0:
			s.log.Info("consolidation proposed knowledge", "org", org, "day", day, "proposals", run.Proposals, "cost", run.Cost)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// Runs lists an organization's latest runs, newest day first.
func (s *Service) Runs(ctx context.Context, org string, limit int) ([]Run, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 || limit > 100 {
		limit = 14
	}
	rows, err := s.db.QueryContext(ctx, `SELECT org, day, status, sources, batches, proposals, cost, note, error, started_by, started_at, finished_at
		FROM consolidation_runs WHERE org = $1 ORDER BY day DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var start, end int64
		if err := rows.Scan(&r.Org, &r.Day, &r.Status, &r.Sources, &r.Batches, &r.Proposals, &r.Cost, &r.Note, &r.Error, &r.StartedBy, &start, &end); err != nil {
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

// RunDay consolidates one organization's day. A day runs once; force runs
// it again (exact duplicates of earlier proposals fold into them). by is
// who asked, "" for the daily run.
func (s *Service) RunDay(ctx context.Context, org, day, by string, force bool) (Run, error) {
	ctx = tenant.Org(ctx, org)
	run, err := s.Claim(ctx, org, day, by, force)
	if err != nil {
		return run, err
	}
	return s.Finish(ctx, run)
}

// Claim marks the day as running, or says why it cannot run; Finish then
// does the work. The panel claims while the person waits and finishes in
// the background.
func (s *Service) Claim(ctx context.Context, org, day, by string, force bool) (Run, error) {
	ctx = tenant.Org(ctx, org)
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return Run{}, fmt.Errorf("%w: day must be YYYY-MM-DD", ErrInvalid)
	}
	if day >= s.now().In(s.mem.Location()).Format("2006-01-02") {
		return Run{}, fmt.Errorf("%w: %s has not ended yet", ErrInvalid, day)
	}
	run := Run{Org: org, Day: day, Status: StatusRunning, StartedBy: by, StartedAt: s.now().UTC().Truncate(time.Second)}
	q := `INSERT INTO consolidation_runs(org, day, status, started_by, started_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT (org, day) DO `
	if force {
		q += `UPDATE SET status=EXCLUDED.status, started_by=EXCLUDED.started_by, started_at=EXCLUDED.started_at, finished_at=0,
			sources=0, batches=0, proposals=0, cost=0, note='', error='' WHERE consolidation_runs.status <> 'running'`
	} else {
		q += `NOTHING`
	}
	res, err := s.db.ExecContext(ctx, q, org, day, StatusRunning, by, run.StartedAt.Unix())
	if err != nil {
		return run, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return run, ErrAlreadyRan
	}
	return run, nil
}

// Finish consolidates a claimed day and stores the outcome.
func (s *Service) Finish(ctx context.Context, run Run) (Run, error) {
	ctx = tenant.Org(ctx, run.Org)
	org, day := run.Org, run.Day
	err := s.consolidate(ctx, &run)
	if err != nil {
		run.Status, run.Error = StatusFailed, err.Error()
	}
	run.FinishedAt = s.now().UTC().Truncate(time.Second)
	// The run's row is written even when the request that asked for it ended.
	if _, uerr := s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE consolidation_runs SET status=$1, sources=$2, batches=$3, proposals=$4,
		cost=$5, note=$6, error=$7, finished_at=$8 WHERE org=$9 AND day=$10`, run.Status, run.Sources, run.Batches, run.Proposals,
		run.Cost, trim(run.Note, 500), trim(run.Error, 500), run.FinishedAt.Unix(), org, day); uerr != nil && err == nil {
		err = uerr
	}
	return run, err
}

// batch is material read together, and where its proposals go.
type batch struct {
	project, visibility, team, owner string
	items                            []memory.Item
}

func (b batch) key() string { return b.project + "|" + b.visibility + "|" + b.team + "|" + b.owner }

// batches splits the day's material so that no batch mixes what different
// people may see: one per person for private items, one per team, one for
// what the project sees.
func batches(items []memory.Item) []batch {
	var out []batch
	index := map[string]int{}
	for _, it := range items {
		b := batch{project: it.Project, visibility: it.Visibility}
		switch it.Visibility {
		case memory.VisibilityPrivate:
			b.owner = it.Owner
		case memory.VisibilityTeam:
			b.team = it.Team
		}
		i, ok := index[b.key()]
		if !ok {
			i = len(out)
			index[b.key()] = i
			out = append(out, b)
		}
		out[i].items = append(out[i].items, it)
	}
	return out
}

func (s *Service) consolidate(ctx context.Context, run *Run) error {
	ctx = tenant.Org(ctx, run.Org)
	items, err := s.mem.DayMaterial(ctx, run.Org, run.Day)
	if err != nil {
		return err
	}
	run.Sources = len(items)
	if len(items) == 0 {
		run.Status, run.Note = StatusDone, "nothing was written that day"
		return nil
	}
	all := batches(items)
	if len(all) > maxBatches {
		run.Note = fmt.Sprintf("only the first %d of %d batches were read", maxBatches, len(all))
		all = all[:maxBatches]
	}
	var failures []string
	for _, b := range all {
		n, cost, err := s.extract(ctx, run, b)
		run.Cost += cost
		switch {
		case errors.Is(err, llm.ErrNotConfigured):
			run.Status, run.Note = StatusSkipped, "no model for the extract task (panel: Models)"
			return nil
		case errors.Is(err, llm.ErrBudget):
			run.Status = StatusDone
			run.Note = join(run.Note, "stopped: the monthly model budget is used up")
			return nil
		case err != nil:
			failures = append(failures, err.Error())
			continue
		}
		run.Batches++
		run.Proposals += n
	}
	if run.Batches == 0 && len(failures) > 0 {
		return errors.New(failures[0])
	}
	run.Status = StatusDone
	if len(failures) > 0 {
		run.Note = join(run.Note, fmt.Sprintf("%d batches failed: %s", len(failures), failures[0]))
	}
	return nil
}

// writer is who records a batch's proposals: the person, for their private
// material, or the consolidation with the project's contributor role.
func (s *Service) writer(org string, b batch) (identity.Principal, bool, error) {
	if b.visibility == memory.VisibilityPrivate {
		p, err := s.principal(org, b.owner)
		if err != nil {
			return p, false, nil // gone from the organization
		}
		p.Scopes = []string{identity.ScopeMemoryRead, identity.ScopeMemoryWrite}
		p.PinnedProject, p.TokenID = "", ""
		if b.project != "" && identity.ProjectRank(p.ProjectRole(b.project)) < identity.ProjectRank(identity.ProjectContributor) {
			return p, false, nil
		}
		return p, true, nil
	}
	p := identity.Principal{Org: org, UserID: Actor, Name: "Daily consolidation", Kind: identity.KindService, OrgRole: identity.RoleMember,
		Projects: map[string]string{}, Teams: map[string]string{}, Scopes: []string{identity.ScopeMemoryRead, identity.ScopeMemoryWrite}}
	if b.project != "" {
		p.Projects[b.project] = identity.ProjectContributor
	}
	if b.team != "" {
		p.Teams[b.team] = identity.TeamMember
	}
	return p, true, nil
}

type proposal struct {
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Body       string   `json:"body"`
	Evidence   string   `json:"evidence"`
	Sources    []int    `json:"sources"`
	Files      []string `json:"files"`
	Confidence float64  `json:"confidence"`
}

func (s *Service) extract(ctx context.Context, run *Run, b batch) (int, float64, error) {
	ctx = tenant.Org(ctx, run.Org)
	p, ok, err := s.writer(run.Org, b)
	if err != nil || !ok {
		return 0, 0, err
	}
	known, _ := s.mem.List(ctx, p, memory.Filter{Kinds: proposalKinds, Project: b.project,
		Statuses: []string{memory.StatusActive, memory.StatusDraft, memory.StatusNeedsReview}, Limit: maxKnown})
	res, err := s.llm.Complete(ctx, run.Org, "extract", llm.Request{System: extractSystem, JSON: true, MaxTokens: 1500,
		Messages: []llm.Message{{Role: "user", Content: extractPrompt(run.Day, b, known)}}})
	if err != nil {
		return 0, res.Cost, err
	}
	var out struct {
		Items []proposal `json:"items"`
	}
	if err := llm.DecodeJSON(res.Text, &out); err != nil {
		return 0, res.Cost, err
	}
	n := 0
	for i, pr := range out.Items {
		if i == maxProposals {
			break
		}
		pr.Kind, pr.Title, pr.Body = strings.TrimSpace(pr.Kind), strings.TrimSpace(pr.Title), strings.TrimSpace(pr.Body)
		if !slices.Contains(proposalKinds, pr.Kind) || pr.Title == "" || pr.Body == "" {
			continue
		}
		var from []string
		for _, k := range pr.Sources {
			if k >= 1 && k <= len(b.items) && !slices.Contains(from, b.items[k-1].ID) {
				from = append(from, b.items[k-1].ID)
			}
		}
		if len(from) == 0 {
			for _, it := range b.items {
				from = append(from, it.ID)
			}
		}
		conf := pr.Confidence
		if conf <= 0 || conf > 1 {
			conf = 0.5
		}
		evidence := fmt.Sprintf("Proposed by the daily consolidation of %s from %d item(s)", run.Day, len(from))
		if e := strings.TrimSpace(pr.Evidence); e != "" {
			evidence += ": " + trim(e, 500)
		}
		r, err := s.mem.Record(ctx, p, memory.Input{Kind: pr.Kind, Project: b.project, Team: b.team, Visibility: b.visibility,
			Title: trim(pr.Title, memory.MaxTitle), Body: pr.Body, Confidence: conf, Draft: true, DerivedFrom: from,
			Provenance: memory.Provenance{Client: Actor, Evidence: evidence, Files: limit(pr.Files, 20)}})
		if err != nil {
			s.log.Warn("consolidation proposal not recorded", "org", run.Org, "day", run.Day, "err", err)
			continue
		}
		if r.Outcome != memory.Duplicate {
			n++
		}
	}
	return n, res.Cost, nil
}

func limit(v []string, n int) []string {
	if len(v) > n {
		return v[:n]
	}
	return v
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
