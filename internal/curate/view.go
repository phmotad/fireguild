package curate

import (
	"context"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
)

// StaleAfter is how long an open proposal waits before the curation page
// marks it as late (docs/spec/06-curadoria.md, level 4).
const StaleAfter = 14 * 24 * time.Hour

// View is a proposal as a curator reviews it: the items, the proposed
// draft, the change as a diff and what approving does.
type View struct {
	Proposal
	Items  []memory.Item
	Draft  *memory.Item
	Diff   []DiffLine // items → draft, for merges and rules
	Effect string
	Late   bool // open for more than StaleAfter
	Batch  bool // open, and low or medium risk: may be approved in a batch
	Undo   bool
}

// Filter narrows the proposals listed; empty fields match all.
type Filter struct {
	Statuses []string
	Kind     string
	Risk     string
	Project  string
	Limit    int
}

// Views lists the proposals the principal curates, newest first.
func (s *Service) Views(ctx context.Context, p identity.Principal, f Filter) ([]View, error) {
	ctx = tenant.Org(ctx, p.Org)
	props, err := s.Proposals(ctx, p.Org, f.Statuses, 500)
	if err != nil {
		return nil, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	var out []View
	for _, pr := range props {
		if f.Kind != "" && pr.Kind != f.Kind || f.Risk != "" && pr.Risk != f.Risk || f.Project != "" && pr.Project != f.Project {
			continue
		}
		v, ok := s.view(ctx, p, pr)
		if !ok {
			continue
		}
		out = append(out, v)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// view builds the view, or reports that the principal does not curate
// every item of the proposal.
func (s *Service) view(ctx context.Context, p identity.Principal, pr Proposal) (View, bool) {
	ctx = tenant.Org(ctx, p.Org)
	v := View{Proposal: pr, Undo: pr.CanUndo(s.now())}
	for _, id := range pr.Items {
		d, err := s.mem.Get(ctx, p, id)
		if err != nil || !memory.CanCurate(p, d.Item) {
			return v, false
		}
		v.Items = append(v.Items, d.Item)
	}
	if len(v.Items) == 0 {
		return v, false
	}
	if pr.Draft != "" {
		if d, err := s.mem.Get(ctx, p, pr.Draft); err == nil {
			v.Draft = &d.Item
		}
	}
	open := pr.Status == Open
	v.Late = open && s.now().Sub(pr.CreatedAt) > StaleAfter
	v.Batch = open && pr.Risk != RiskHigh
	if v.Draft != nil && (pr.Kind == KindMerge || pr.Kind == KindPromote) {
		var before []string
		for _, it := range v.Items {
			before = append(before, page(it))
		}
		v.Diff = Diff(strings.Join(before, "\n\n"), page(*v.Draft))
	}
	n := len(v.Items)
	switch pr.Kind {
	case KindMerge:
		v.Effect = fmt.Sprintf("Approving activates the merged page; the %d items it replaces are archived as superseded.", n)
	case KindPromote:
		v.Effect = "Approving activates the rule; the " + v.Items[0].Kind + " it comes from stays."
	case KindAged:
		v.Effect = "Approving archives the item. It can be restored from its page."
		if pr.Status == Applied && pr.DecidedBy == Actor {
			v.Effect = fmt.Sprintf("Archived automatically; undo restores it for %d days.", int(UndoWindow.Hours()/24))
		}
	case KindStaleCode:
		v.Effect = "Moved to needs_review: check it against the code, then approve or fix it from its page."
	case KindContradiction:
		v.Effect = "Both moved to needs_review and linked as contradicting: fix or archive the wrong one from its page."
	}
	return v, true
}

// page is an item as text for the diff.
func page(it memory.Item) string {
	return "[" + it.Kind + "] " + it.Title + "\n\n" + it.Body
}

// Result is the outcome of one proposal in a batch.
type Result struct {
	ID  int64
	Err error
}

// ErrHighRisk refuses a high-risk proposal in a batch.
var ErrHighRisk = errors.New("high-risk proposals are approved one at a time")

// ApproveMany approves several proposals; high-risk ones are refused, each
// needs its own approval.
func (s *Service) ApproveMany(ctx context.Context, p identity.Principal, ids []int64) []Result {
	ctx = tenant.Org(ctx, p.Org)
	out := make([]Result, 0, len(ids))
	for _, id := range ids {
		pr, err := s.Proposal(ctx, p.Org, id)
		if err == nil && pr.Risk == RiskHigh {
			err = ErrHighRisk
		}
		if err == nil {
			_, err = s.Approve(ctx, p, id)
		}
		out = append(out, Result{ID: id, Err: err})
	}
	return out
}

// DismissMany dismisses several proposals.
func (s *Service) DismissMany(ctx context.Context, p identity.Principal, ids []int64) []Result {
	ctx = tenant.Org(ctx, p.Org)
	out := make([]Result, 0, len(ids))
	for _, id := range ids {
		_, err := s.Dismiss(ctx, p, id)
		out = append(out, Result{ID: id, Err: err})
	}
	return out
}

// Stats counts an organization's open and late proposals.
func (s *Service) Stats(ctx context.Context, org string) (open, late int, err error) {
	ctx = tenant.Org(ctx, org)
	err = s.db.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE created_at < $2) FROM curation_proposals WHERE org = $1 AND status = $3`,
		org, s.now().Add(-StaleAfter).Unix(), Open).Scan(&open, &late)
	return open, late, err
}
