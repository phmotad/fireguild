package cards

import (
	"context"
	"github.com/phmotad/fireguild/internal/tenant"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Work is a card someone worked on in a period: what they did to it,
// themselves or through their agents, and its pull requests that moved
// then.
type Work struct {
	Card
	Did []Activity `json:"did"`
	PRs []Link     `json:"prs"`
}

// maxWork bounds the cards of a period.
const maxWork = 100

// Worked returns the cards user acted on in [since, until), among those p
// can read, most recent first. Acting is any line of a card's history
// with user as the actor: created, moved, edited, an agent session.
func (s *Service) Worked(ctx context.Context, p identity.Principal, user string, since, until time.Time) ([]Work, error) {
	ctx = tenant.Org(ctx, p.Org)
	rows, err := s.db.QueryContext(ctx, `SELECT project, number, max(at) FROM card_activity
		WHERE org = $1 AND actor = $2 AND at >= $3 AND at < $4 GROUP BY project, number ORDER BY max(at) DESC LIMIT $5`,
		p.Org, user, since.Unix(), until.Unix(), maxWork*2)
	if err != nil {
		return nil, err
	}
	type key struct {
		project string
		number  int
	}
	var keys []key
	for rows.Next() {
		var k key
		var at int64
		if err := rows.Scan(&k.project, &k.number, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if canRead(p, k.project) {
			keys = append(keys, k)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(keys) > maxWork {
		keys = keys[:maxWork]
	}
	out := []Work{}
	for _, k := range keys {
		c, err := s.get(ctx, p.Org, k.project, "", k.number)
		if err != nil {
			continue // deleted with its project meanwhile
		}
		w := Work{Card: c, Did: []Activity{}, PRs: []Link{}}
		acts, err := s.db.QueryContext(ctx, `SELECT actor, client, action, detail, at FROM card_activity
			WHERE org = $1 AND project = $2 AND number = $3 AND actor = $4 AND at >= $5 AND at < $6 ORDER BY id LIMIT 20`,
			p.Org, k.project, k.number, user, since.Unix(), until.Unix())
		if err != nil {
			return nil, err
		}
		for acts.Next() {
			var a Activity
			var at int64
			if err := acts.Scan(&a.Actor, &a.Client, &a.Action, &a.Detail, &at); err != nil {
				acts.Close()
				return nil, err
			}
			a.At = time.Unix(at, 0).UTC()
			w.Did = append(w.Did, a)
		}
		acts.Close()
		links, err := s.links(ctx, p.Org, k.project, k.number)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			if l.Kind == LinkPR && !l.UpdatedAt.Before(since) && l.UpdatedAt.Before(until) {
				w.PRs = append(w.PRs, l)
			}
		}
		out = append(out, w)
	}
	return out, nil
}

// Summary says in a few words what someone did to a card.
func (w Work) Summary() string {
	var parts []string
	for _, a := range w.Did {
		s := a.Action
		if a.Detail != "" && a.Action != "session" {
			s += " " + a.Detail
		}
		if a.Client != "" && a.Client != "panel" && a.Client != "cli" {
			s += " (via " + a.Client + ")"
		}
		parts = appendNew(parts, s)
	}
	return strings.Join(parts, "; ")
}
