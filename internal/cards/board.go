package cards

import (
	"context"
	"database/sql"
	"errors"
	"github.com/phmotad/fireguild/internal/tenant"
	"sync"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// positionBefore is the position that puts a card above before (a ref)
// in a column, or at its bottom when before is "".
func (s *Service) positionBefore(ctx context.Context, org, project, column string, self int, before string) (float64, error) {
	ctx = tenant.Org(ctx, org)
	if before == "" {
		var top float64
		err := s.db.QueryRowContext(ctx, `SELECT COALESCE(max(position), 0) FROM cards WHERE org = $1 AND project = $2 AND column_id = $3 AND number <> $4`,
			org, project, column, self).Scan(&top)
		return top + 1, err
	}
	m := refRE.FindStringSubmatch(before)
	if m == nil {
		return 0, invalid("before: a card is named like APP-12")
	}
	var pos float64
	err := s.db.QueryRowContext(ctx, `SELECT k.position FROM cards k JOIN card_projects cp ON cp.org = k.org AND cp.project = k.project
		WHERE k.org = $1 AND k.project = $2 AND k.column_id = $3 AND (cp.key || '-' || k.number) = upper($4)`, org, project, column, before).Scan(&pos)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, invalid("card %s is not in that column", before)
	}
	if err != nil {
		return 0, err
	}
	var prev sql.NullFloat64
	if err := s.db.QueryRowContext(ctx, `SELECT max(position) FROM cards WHERE org = $1 AND project = $2 AND column_id = $3 AND position < $4 AND number <> $5`,
		org, project, column, pos, self).Scan(&prev); err != nil {
		return 0, err
	}
	if !prev.Valid {
		return pos - 1, nil
	}
	return (prev.Float64 + pos) / 2, nil
}

// broker tells open boards that a project's cards changed. It lives in
// the process: with several hub processes, a board hears of the changes
// made through its own (and refreshes every minute anyway).
type broker struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]bool
}

func boardKey(org, project string) string { return org + "\x00" + project }

// Subscribe returns a channel that receives when a project's board
// changes, and the function that ends the subscription. A slow reader
// misses nothing: one pending signal stands for any number of changes.
func (s *Service) Subscribe(org, project string) (<-chan struct{}, func()) {
	b := &s.live
	ch := make(chan struct{}, 1)
	k := boardKey(org, project)
	b.mu.Lock()
	if b.subs[k] == nil {
		b.subs[k] = map[chan struct{}]bool{}
	}
	b.subs[k][ch] = true
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs[k], ch)
		if len(b.subs[k]) == 0 {
			delete(b.subs, k)
		}
		b.mu.Unlock()
	}
}

func (s *Service) changed(org, project string) {
	b := &s.live
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[boardKey(org, project)] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// SessionTouched tells the boards of the cards a session is linked to
// that it started or ended, so they show it as working or not.
func (s *Service) SessionTouched(ctx context.Context, org, user, session string) error {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT project FROM card_links WHERE org = $1 AND kind = 'session' AND key = $2 AND actor = $3`, org, session, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	var projects []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return err
		}
		projects = append(projects, p)
	}
	for _, p := range projects {
		s.changed(org, p)
	}
	return rows.Err()
}

// ActiveFor is how recent a session's last event must be for the board to
// show it as working, unless it ended.
const ActiveFor = 30 * time.Minute

// Board is what a card on the board shows besides itself.
type Board struct {
	// Branch is the branch last linked.
	Branch string `json:"branch,omitempty"`
	// PR is the pull request last linked.
	PR *Link `json:"pr,omitempty"`
	// Working are the people whose agent sessions on the card are active.
	Working []string `json:"working,omitempty"`
}

// Board returns, by card number, the branch, pull request and active
// sessions of a project's cards.
func (s *Service) Board(ctx context.Context, p identity.Principal, project string) (map[int]*Board, error) {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return nil, ErrNotFound
	}
	out := map[int]*Board{}
	get := func(n int) *Board {
		if out[n] == nil {
			out[n] = &Board{}
		}
		return out[n]
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ON (number, kind) number, kind, key, title, url, state FROM card_links
		WHERE org = $1 AND project = $2 AND kind IN ('branch', 'pr') ORDER BY number, kind, updated_at DESC`, p.Org, project)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n int
		var l Link
		if err := rows.Scan(&n, &l.Kind, &l.Key, &l.Title, &l.URL, &l.State); err != nil {
			rows.Close()
			return nil, err
		}
		if l.Kind == LinkBranch {
			get(n).Branch = l.Key
		} else {
			get(n).PR = &l
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT DISTINCT l.number, l.actor FROM card_links l
		JOIN LATERAL (SELECT type, ts FROM memory_events e WHERE e.org = l.org AND e.session_id = l.key AND e.user_id = l.actor
			AND e.type <> 'fireguild.summarized' ORDER BY e.id DESC LIMIT 1) last ON true
		WHERE l.org = $1 AND l.project = $2 AND l.kind = 'session' AND last.type <> 'SessionEnd' AND last.ts > $3
		ORDER BY l.number, l.actor`, p.Org, project, s.now().Add(-ActiveFor).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		var who string
		if err := rows.Scan(&n, &who); err != nil {
			return nil, err
		}
		get(n).Working = append(get(n).Working, who)
	}
	return out, rows.Err()
}
