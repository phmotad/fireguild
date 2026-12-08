package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"slices"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// The reference set (docs/spec/06-curadoria.md): real questions with the
// items that should come back. Each case searches as the person who asked,
// so visibility is part of what is measured. Cases come from people (the
// CLI, an import) and from useful feedback given with the query that found
// the item.

// Sources of a case.
const (
	CaseManual   = "manual"
	CaseFeedback = "feedback"
	CaseImport   = "import"
)

// EvalCutoff is the k of hit@k.
const EvalCutoff = 5

// evalDepth is how deep MRR looks.
const evalDepth = 10

// Case is one question of the reference set.
type Case struct {
	ID        int64     `json:"id"`
	Org       string    `json:"org"`
	UserID    string    `json:"user"`
	Project   string    `json:"project,omitempty"`
	Query     string    `json:"query"`
	Expected  []string  `json:"expected"`
	Source    string    `json:"source"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// AddCase adds a question to the org's reference set, or merges the
// expected items into the case with the same person, project and query.
// The expected items must exist in the org.
func (s *Service) AddCase(ctx context.Context, c Case) (Case, error) {
	ctx = tenant.Org(ctx, c.Org)
	c.Query = strings.Join(strings.Fields(c.Query), " ")
	c.UserID, c.Project = strings.TrimSpace(c.UserID), strings.TrimSpace(c.Project)
	if c.Query == "" || c.UserID == "" || c.Org == "" {
		return c, invalid("a case needs an org, a person and a query")
	}
	if len(c.Query) > 500 {
		return c, invalid("the query is longer than 500 characters")
	}
	var exp []string
	for _, id := range c.Expected {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(exp, id) {
			exp = append(exp, id)
		}
	}
	if len(exp) == 0 {
		return c, invalid("a case needs at least one expected item")
	}
	var found int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM memory_items WHERE org = $1 AND id = ANY($2)`, c.Org, exp).Scan(&found); err != nil {
		return c, err
	}
	if found != len(exp) {
		return c, invalid("some expected items do not exist in %s", c.Org)
	}
	if c.Source == "" {
		c.Source = CaseManual
	}
	c.Expected = exp
	now := s.now()
	var expJSON []byte
	err := s.db.QueryRowContext(ctx, `INSERT INTO memory_eval_cases(org, user_id, project, query, expected, source, created_by, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (org, user_id, project, query) DO UPDATE SET expected =
			(SELECT array_agg(DISTINCT x ORDER BY x) FROM unnest(memory_eval_cases.expected || EXCLUDED.expected) x)
		RETURNING id, to_json(expected)::text, source, created_by, created_at`,
		c.Org, c.UserID, c.Project, c.Query, exp, c.Source, c.CreatedBy, now.Unix()).
		Scan(&c.ID, &expJSON, &c.Source, &c.CreatedBy, new(int64))
	if err != nil {
		return c, err
	}
	c.CreatedAt = now.UTC().Truncate(time.Second)
	return c, json.Unmarshal(expJSON, &c.Expected)
}

// Cases lists an org's reference set, oldest first.
func (s *Service) Cases(ctx context.Context, org string) ([]Case, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT id, org, user_id, project, query, to_json(expected)::text, source, created_by, created_at
		FROM memory_eval_cases WHERE org = $1 ORDER BY id`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Case
	for rows.Next() {
		var c Case
		var exp []byte
		var at int64
		if err := rows.Scan(&c.ID, &c.Org, &c.UserID, &c.Project, &c.Query, &exp, &c.Source, &c.CreatedBy, &at); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(exp, &c.Expected); err != nil {
			return nil, err
		}
		c.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// RemoveCase deletes a case of the org.
func (s *Service) RemoveCase(ctx context.Context, org string, id int64) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `DELETE FROM memory_eval_cases WHERE org = $1 AND id = $2`, org, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("case %d: %w", id, ErrNotFound)
	}
	return nil
}

// caseFromFeedback turns useful feedback given with a query into a case:
// the question was real and the person said this item answered it.
func (s *Service) caseFromFeedback(ctx context.Context, p identity.Principal, it Item, query string) {
	ctx = tenant.Org(ctx, p.Org)
	if strings.TrimSpace(query) == "" {
		return
	}
	_, err := s.AddCase(ctx, Case{Org: it.Org, UserID: p.UserID, Query: query, Expected: []string{it.ID},
		Source: CaseFeedback, CreatedBy: p.UserID})
	if err != nil {
		s.log.Warn("could not add the feedback to the reference set", "item", it.ID, "err", err)
	}
}

// EvalOptions tune a run.
type EvalOptions struct {
	// Weights try other fusion weights; nil uses the configured ones.
	Weights *Weights
	// By is who ran it, for the history.
	By string
	// Save keeps the run in the history.
	Save bool
}

// EvalSetup is what a run measured: the weights and the embedding model.
type EvalSetup struct {
	Weights Weights `json:"weights"`
	Model   string  `json:"model,omitempty"`
}

// Miss is a case whose expected items were not in the top EvalCutoff.
type Miss struct {
	CaseID   int64    `json:"case"`
	Query    string   `json:"query"`
	User     string   `json:"user"`
	Expected []string `json:"expected"`
	// Rank is where the first expected item came (0: not in the top 10).
	Rank int      `json:"rank"`
	Got  []string `json:"got"`
}

// Report is the result of a run.
type Report struct {
	ID    int64     `json:"id,omitempty"`
	Org   string    `json:"org"`
	At    time.Time `json:"at"`
	By    string    `json:"by"`
	Cases int       `json:"cases"`
	// Skipped cases could not run: the person left the org, or every
	// expected item is archived or gone.
	Skipped int `json:"skipped"`
	// HitAt5 is the share of cases with an expected item in the top 5.
	HitAt5 float64 `json:"hit_at_5"`
	// MRR is the mean of 1/rank of the first expected item (0 beyond 10).
	MRR float64 `json:"mrr"`
	// FlaggedTop is the share of cases whose first result needs review.
	FlaggedTop float64   `json:"flagged_top"`
	Setup      EvalSetup `json:"setup"`
	Misses     []Miss    `json:"misses"`
}

// Evaluate runs the org's reference set. principal returns the eyes of a
// case's person; an error skips the case. Expected items that were
// superseded count through their successor.
func (s *Service) Evaluate(ctx context.Context, org string, principal func(user string) (identity.Principal, error), o EvalOptions) (Report, error) {
	ctx = tenant.Org(ctx, org)
	r := Report{Org: org, At: s.now().UTC().Truncate(time.Second), By: o.By, Misses: []Miss{}}
	r.Setup.Weights = s.weights
	if o.Weights != nil {
		r.Setup.Weights = *o.Weights
		if r.Setup.Weights.K <= 0 {
			r.Setup.Weights.K = DefaultWeights.K
		}
	}
	if emb := s.embedderFor(org); emb != nil {
		r.Setup.Model = emb.Model()
	}
	cases, err := s.Cases(ctx, org)
	if err != nil {
		return r, err
	}
	var hits, flagged int
	var rr float64
	for _, c := range cases {
		p, err := principal(c.UserID)
		if err != nil {
			r.Skipped++
			continue
		}
		want, err := s.current(ctx, c.Expected)
		if err != nil {
			return r, err
		}
		if len(want) == 0 {
			r.Skipped++
			continue
		}
		res, err := s.Search(ctx, p, Query{Text: c.Query, Project: c.Project, Limit: evalDepth, Weights: &r.Setup.Weights, NoCount: true})
		if err != nil {
			if errors.Is(err, identity.ErrForbidden) {
				r.Skipped++
				continue
			}
			return r, fmt.Errorf("case %d: %w", c.ID, err)
		}
		r.Cases++
		rank := 0
		for i, h := range res {
			if want[h.ID] {
				rank = i + 1
				break
			}
		}
		if rank > 0 {
			rr += 1 / float64(rank)
		}
		if rank > 0 && rank <= EvalCutoff {
			hits++
		} else {
			got := ids5(res)
			r.Misses = append(r.Misses, Miss{CaseID: c.ID, Query: c.Query, User: c.UserID, Expected: c.Expected, Rank: rank, Got: got})
		}
		if len(res) > 0 && res[0].Status == StatusNeedsReview {
			flagged++
		}
	}
	if r.Cases > 0 {
		n := float64(r.Cases)
		r.HitAt5, r.MRR, r.FlaggedTop = float64(hits)/n, rr/n, float64(flagged)/n
	}
	if !o.Save {
		return r, nil
	}
	setup, _ := json.Marshal(r.Setup)
	misses, _ := json.Marshal(r.Misses)
	err = s.db.QueryRowContext(ctx, `INSERT INTO memory_eval_runs(org, run_at, run_by, cases, skipped, hit_at_5, mrr, flagged_top, setup, misses)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		org, r.At.Unix(), r.By, r.Cases, r.Skipped, r.HitAt5, r.MRR, r.FlaggedTop, string(setup), string(misses)).Scan(&r.ID)
	return r, err
}

func ids5(hits []Hit) []string {
	out := []string{}
	for i, h := range hits {
		if i == EvalCutoff {
			break
		}
		out = append(out, h.ID)
	}
	return out
}

// current maps expected ids to the items that stand for them now: an
// archived item that was superseded counts through its successor, and
// archived or missing items without one drop out.
func (s *Service) current(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, id := range ids {
		for range 5 {
			var status, next string
			err := s.db.QueryRowContext(ctx, `SELECT status, superseded_by FROM memory_items WHERE id = $1`, id).Scan(&status, &next)
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			if err != nil {
				return nil, err
			}
			if status != StatusArchived {
				out[id] = true
				break
			}
			if next == "" {
				break
			}
			id = next
		}
	}
	return out, nil
}

// Runs lists an org's latest evaluation runs, newest first.
func (s *Service) Runs(ctx context.Context, org string, limit int) ([]Report, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, run_at, run_by, cases, skipped, hit_at_5, mrr, flagged_top, setup::text, misses::text
		FROM memory_eval_runs WHERE org = $1 ORDER BY id DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Report
	for rows.Next() {
		r := Report{Org: org}
		var at int64
		var setup, misses string
		if err := rows.Scan(&r.ID, &at, &r.By, &r.Cases, &r.Skipped, &r.HitAt5, &r.MRR, &r.FlaggedTop, &setup, &misses); err != nil {
			return nil, err
		}
		r.At = time.Unix(at, 0).UTC()
		if err := json.Unmarshal([]byte(setup), &r.Setup); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(misses), &r.Misses); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Worse reports whether r is worse than a previous run on hit@5 or MRR,
// beyond a tolerance for rounding.
func (r Report) Worse(prev Report) bool {
	const eps = 1e-9
	return r.HitAt5 < prev.HitAt5-eps || r.MRR < prev.MRR-eps
}
