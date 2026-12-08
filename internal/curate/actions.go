package curate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
)

const proposalColumns = `id, org, week, kind, risk, status, project, array_to_json(items)::text, draft, reason, created_at, decided_by, decided_at`

func scanProposal(sc interface{ Scan(...any) error }) (Proposal, error) {
	var p Proposal
	var items string
	var created, decided int64
	if err := sc.Scan(&p.ID, &p.Org, &p.Week, &p.Kind, &p.Risk, &p.Status, &p.Project, &items, &p.Draft, &p.Reason, &created, &p.DecidedBy, &decided); err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(items), &p.Items); err != nil {
		return p, err
	}
	p.CreatedAt = time.Unix(created, 0).UTC()
	if decided > 0 {
		p.DecidedAt = time.Unix(decided, 0).UTC()
	}
	return p, nil
}

// Proposals lists an organization's proposals in the statuses (all when
// none), newest first. It does not check who may see them: Visible does.
func (s *Service) Proposals(ctx context.Context, org string, statuses []string, limit int) ([]Proposal, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + proposalColumns + ` FROM curation_proposals WHERE org = $1`
	args := []any{org}
	if len(statuses) > 0 {
		q += ` AND status = ANY($2)`
		args = append(args, statuses)
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Proposal
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Proposal returns one proposal.
func (s *Service) Proposal(ctx context.Context, org string, id int64) (Proposal, error) {
	ctx = tenant.Org(ctx, org)
	p, err := scanProposal(s.db.QueryRowContext(ctx, `SELECT `+proposalColumns+` FROM curation_proposals WHERE org = $1 AND id = $2`, org, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// Curates reports whether the principal curates every item of the
// proposal: only then does it see and decide it.
func (s *Service) Curates(ctx context.Context, p identity.Principal, pr Proposal) bool {
	ctx = tenant.Org(ctx, p.Org)
	for _, id := range pr.Items {
		d, err := s.mem.Get(ctx, p, id)
		if err != nil || !memory.CanCurate(p, d.Item) {
			return false
		}
	}
	return len(pr.Items) > 0
}

func (s *Service) decidable(ctx context.Context, p identity.Principal, id int64, status string) (Proposal, error) {
	ctx = tenant.Org(ctx, p.Org)
	pr, err := s.Proposal(ctx, p.Org, id)
	if err != nil {
		return pr, err
	}
	if !s.Curates(ctx, p, pr) {
		return pr, ErrNotFound
	}
	if pr.Status != status {
		return pr, ErrDecided
	}
	return pr, nil
}

func (s *Service) decide(ctx context.Context, pr Proposal, from, to, by string) (Proposal, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE curation_proposals SET status = $1, decided_by = $2, decided_at = $3 WHERE id = $4 AND status = $5`,
		to, by, s.now().Unix(), pr.ID, from)
	if err != nil {
		return pr, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pr, ErrDecided
	}
	return s.Proposal(ctx, pr.Org, pr.ID)
}

// Approve applies an open proposal as the principal, who must curate its
// items: a merge activates the merged page, which supersedes (archives) the
// items; a promotion activates the rule; an archive proposal archives.
func (s *Service) Approve(ctx context.Context, p identity.Principal, id int64) (Proposal, error) {
	ctx = tenant.Org(ctx, p.Org)
	pr, err := s.decidable(ctx, p, id, Open)
	if err != nil {
		return pr, err
	}
	switch pr.Kind {
	case KindMerge:
		if _, err := s.mem.SetStatus(ctx, p, pr.Draft, memory.StatusActive, "approved merge (weekly curation)"); err != nil {
			return pr, err
		}
		for _, it := range pr.Items {
			if err := s.mem.Link(ctx, p, pr.Draft, "supersedes", memory.NodeMemory, it); err != nil {
				return pr, err
			}
		}
	case KindPromote:
		if _, err := s.mem.SetStatus(ctx, p, pr.Draft, memory.StatusActive, "approved rule (weekly curation)"); err != nil {
			return pr, err
		}
	case KindAged:
		for _, it := range pr.Items {
			if _, err := s.mem.SetStatus(ctx, p, it, memory.StatusArchived, "approved archive (weekly curation): "+pr.Reason); err != nil {
				return pr, err
			}
		}
	default:
		return pr, ErrDecided
	}
	return s.decide(ctx, pr, Open, Applied, p.UserID)
}

// Dismiss rejects an open proposal; its draft, if any, is archived.
func (s *Service) Dismiss(ctx context.Context, p identity.Principal, id int64) (Proposal, error) {
	ctx = tenant.Org(ctx, p.Org)
	pr, err := s.decidable(ctx, p, id, Open)
	if err != nil {
		return pr, err
	}
	if pr.Draft != "" {
		if _, err := s.mem.SetStatus(ctx, p, pr.Draft, memory.StatusArchived, "dismissed (weekly curation)"); err != nil && !errors.Is(err, memory.ErrNotFound) {
			return pr, err
		}
	}
	return s.decide(ctx, pr, Open, Dismissed, p.UserID)
}

// Undo restores an item the curation archived on its own, within
// UndoWindow.
func (s *Service) Undo(ctx context.Context, p identity.Principal, id int64) (Proposal, error) {
	ctx = tenant.Org(ctx, p.Org)
	pr, err := s.decidable(ctx, p, id, Applied)
	if err != nil {
		return pr, err
	}
	if !pr.CanUndo(s.now()) {
		return pr, fmt.Errorf("%w: only automatic archives of the last %d days can be undone", ErrDecided, int(UndoWindow.Hours()/24))
	}
	for _, it := range pr.Items {
		if _, err := s.mem.SetStatus(ctx, p, it, memory.StatusActive, "restored: the weekly curation's archive was undone"); err != nil {
			return pr, err
		}
	}
	return s.decide(ctx, pr, Applied, Undone, p.UserID)
}
