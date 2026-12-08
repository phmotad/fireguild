package cards

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Kinds of link.
const (
	LinkBranch  = "branch"
	LinkPR      = "pr"
	LinkSession = "session"
)

// States of a pull request (and of its branch).
const (
	StateOpen   = "open"
	StateMerged = "merged"
	StateClosed = "closed"
)

// Link is something a card is tied to: a branch named after it, a pull
// request that names it, an agent session that worked on it.
type Link struct {
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	State string `json:"state,omitempty"`
	Repo  string `json:"repo,omitempty"`
	// Actor is who opened the pull request or ran the session.
	Actor     string    `json:"actor,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

var (
	refScan = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]{1,9}-[0-9]{1,9}`)
	closing = regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?|refs?)\b\s*:?\s*([A-Za-z][A-Za-z0-9]{1,9}-[0-9]{1,9})`)
)

func alnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// FindRefs returns the card ids written in text (APP-12, app-12 in
// feat/app-12-retry), upper case, each once, in order. An id with a digit
// glued before it (1APP-12), or of more than 9 digits, is not one.
func FindRefs(text string) []string {
	var out []string
	for _, ix := range refScan.FindAllStringIndex(text, -1) {
		if ix[0] > 0 && alnum(text[ix[0]-1]) {
			continue
		}
		if ix[1] < len(text) && text[ix[1]] >= '0' && text[ix[1]] <= '9' {
			continue
		}
		out = appendNew(out, strings.ToUpper(text[ix[0]:ix[1]]))
	}
	return out
}

// closingRefs are the ids a pull request description points at on
// purpose ("Closes APP-12", "fixes app-3"); other ids there may be only
// mentions.
func closingRefs(body string) []string {
	var out []string
	for _, m := range closing.FindAllStringSubmatch(body, -1) {
		out = appendNew(out, strings.ToUpper(m[1]))
	}
	return out
}

func appendNew(list []string, v ...string) []string {
	for _, s := range v {
		found := false
		for _, have := range list {
			if have == s {
				found = true
				break
			}
		}
		if !found {
			list = append(list, s)
		}
	}
	return list
}

// IsDefaultBranch reports whether a branch is a trunk, where work does not
// belong to one card.
func IsDefaultBranch(b string) bool {
	switch strings.ToLower(b) {
	case "", "head", "main", "master", "develop", "development", "dev", "trunk", "staging", "production", "release":
		return true
	}
	return false
}

// maxRefs bounds the cards one branch or pull request links to.
const maxRefs = 10

type target struct {
	project, key string
	number       int
}

func (t target) ref() string { return t.key + "-" + strconv.Itoa(t.number) }

// existing keeps the refs that name cards of the organization.
func (s *Service) existing(ctx context.Context, org string, refs []string) ([]target, error) {
	ctx = tenant.Org(ctx, org)
	if len(refs) > maxRefs {
		refs = refs[:maxRefs]
	}
	if len(refs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT cp.project, cp.key, k.number FROM cards k
		JOIN card_projects cp ON cp.org = k.org AND cp.project = k.project
		WHERE k.org = $1 AND (cp.key || '-' || k.number) = ANY(string_to_array($2, ','))`, org, strings.Join(refs, ","))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]target{}
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.project, &t.key, &t.number); err != nil {
			return nil, err
		}
		found[t.ref()] = t
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []target
	for _, r := range refs {
		if t, ok := found[r]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// PullRequest is what a git webhook says about a pull request.
type PullRequest struct {
	Provider string // github, gitlab, azure: the activity's client
	Key      string // unique in the organization: provider|repo|number
	Repo     string
	Number   int
	Title    string // masked already
	Body     string // masked already
	URL      string
	Branch   string // the source branch
	State    string // open, merged or closed
	// Actor is who did it on the provider (merged by, else the author).
	Actor string
}

// LinkPR ties a pull request to the cards its branch and title name, and
// those its description closes ("Closes APP-12"). When it merges, each
// card still open moves to its project's merge column. It returns the
// cards linked.
func (s *Service) LinkPR(ctx context.Context, org string, pr PullRequest) ([]string, error) {
	ctx = tenant.Org(ctx, org)
	if pr.Key == "" || pr.Number <= 0 {
		return nil, invalid("a pull request needs a key and a number")
	}
	switch pr.State {
	case StateOpen, StateMerged, StateClosed:
	default:
		return nil, invalid("pull request state %q", pr.State)
	}
	refs := appendNew(FindRefs(pr.Branch), FindRefs(pr.Title)...)
	refs = appendNew(refs, closingRefs(pr.Body)...)
	targets, err := s.existing(ctx, org, refs)
	if err != nil || len(targets) == 0 {
		return nil, err
	}
	actor := pr.Actor
	if actor == "" {
		actor = pr.Provider
	}
	name := fmt.Sprintf("PR #%d", pr.Number)
	var linked []string
	for _, t := range targets {
		if err := s.linkPR(ctx, org, t, pr, actor, name); err != nil {
			return linked, err
		}
		linked = append(linked, t.ref())
	}
	return linked, nil
}

func (s *Service) linkPR(ctx context.Context, org string, t target, pr PullRequest, actor, name string) error {
	ctx = tenant.Org(ctx, org)
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRowContext(ctx, `SELECT state FROM card_links WHERE org = $1 AND project = $2 AND number = $3 AND kind = $4 AND key = $5 FOR UPDATE`,
		org, t.project, t.number, LinkPR, pr.Key).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO card_links(org, project, number, kind, key, title, url, state, repo, actor, created_at, updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)
		ON CONFLICT (org, project, number, kind, key) DO UPDATE SET title = $6, url = $7, state = $8, updated_at = $11`,
		org, t.project, t.number, LinkPR, pr.Key, clip(pr.Title, 300), clip(pr.URL, 500), pr.State, pr.Repo, actor, now); err != nil {
		return err
	}
	if pr.Branch != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO card_links(org, project, number, kind, key, state, repo, actor, created_at, updated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)
			ON CONFLICT (org, project, number, kind, key) DO UPDATE SET state = $6, updated_at = $9`,
			org, t.project, t.number, LinkBranch, clip(pr.Branch, 200), pr.State, pr.Repo, actor, now); err != nil {
			return err
		}
	}
	if old != pr.State {
		action, detail := "", name
		switch {
		case old == "":
			action, detail = "linked", name+" ("+pr.State+") "+clip(pr.Title, 120)
		case pr.State == StateMerged:
			action = "merged"
		case pr.State == StateClosed:
			action, detail = "closed", name+" without merging"
		default:
			action = "reopened"
		}
		if err := logActivity(ctx, tx, org, actor, pr.Provider, t.project, t.number, action, detail, now); err != nil {
			return err
		}
		if pr.State == StateMerged {
			if err := s.moveMerged(ctx, tx, org, t, actor, pr.Provider, now); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.changed(org, t.project)
	return nil
}

// moveMerged moves a card whose pull request merged to its project's
// merge column, unless it is archived or done already.
func (s *Service) moveMerged(ctx context.Context, tx *sql.Tx, org string, t target, actor, client string, now int64) error {
	ctx = tenant.Org(ctx, org)
	var from, fromName, setting string
	var done, archived bool
	err := tx.QueryRowContext(ctx, `SELECT k.column_id, c.name, c.done, k.archived, cp.merge_column FROM cards k
		JOIN card_columns c ON c.org = k.org AND c.project = k.project AND c.id = k.column_id
		JOIN card_projects cp ON cp.org = k.org AND cp.project = k.project
		WHERE k.org = $1 AND k.project = $2 AND k.number = $3`, org, t.project, t.number).Scan(&from, &fromName, &done, &archived, &setting)
	if err != nil || done || archived || setting == "" {
		return err
	}
	var to, toName string
	q := `SELECT id, name FROM card_columns WHERE org = $1 AND project = $2 AND done ORDER BY position LIMIT 1`
	args := []any{org, t.project}
	if setting != "*" {
		q = `SELECT id, name FROM card_columns WHERE org = $1 AND project = $2 AND id = $3`
		args = append(args, setting)
	}
	err = tx.QueryRowContext(ctx, q, args...).Scan(&to, &toName)
	if errors.Is(err, sql.ErrNoRows) || to == from {
		return nil // no such column any more: leave the card
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE cards SET column_id = $4,
		position = (SELECT COALESCE(max(position), 0) + 1 FROM cards WHERE org = $1 AND project = $2 AND column_id = $4),
		updated_by = $5, updated_at = $6 WHERE org = $1 AND project = $2 AND number = $3`, org, t.project, t.number, to, actor, now); err != nil {
		return err
	}
	return logActivity(ctx, tx, org, actor, client, t.project, t.number, "moved", fromName+" → "+toName, now)
}

// LinkSession ties an agent session to the cards its branch names, among
// those p can read, and returns them. The first time a session links to a
// card, the card's history says so.
func (s *Service) LinkSession(ctx context.Context, p identity.Principal, client, session, repo, branch string) ([]Card, error) {
	ctx = tenant.Org(ctx, p.Org)
	if session == "" || IsDefaultBranch(branch) {
		return nil, nil
	}
	targets, err := s.existing(ctx, p.Org, FindRefs(branch))
	if err != nil {
		return nil, err
	}
	out := []Card{}
	for _, t := range targets {
		if !canRead(p, t.project) {
			continue
		}
		if err := s.linkSession(ctx, p, client, session, repo, branch, t); err != nil {
			return out, err
		}
		c, err := s.get(ctx, p.Org, t.project, t.key, t.number)
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Service) linkSession(ctx context.Context, p identity.Principal, client, session, repo, branch string, t target) error {
	ctx = tenant.Org(ctx, p.Org)
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var inserted bool
	if err := tx.QueryRowContext(ctx, `INSERT INTO card_links(org, project, number, kind, key, title, state, repo, actor, created_at, updated_at)
		VALUES($1,$2,$3,$4,$5,$6,'',$7,$8,$9,$9)
		ON CONFLICT (org, project, number, kind, key) DO UPDATE SET updated_at = $9 RETURNING (xmax = 0)`,
		p.Org, t.project, t.number, LinkSession, clip(session, 200), clip(client, 100)+" on "+clip(branch, 200), repo, p.UserID, now).Scan(&inserted); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO card_links(org, project, number, kind, key, state, repo, actor, created_at, updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9) ON CONFLICT DO NOTHING`,
		p.Org, t.project, t.number, LinkBranch, clip(branch, 200), StateOpen, repo, p.UserID, now); err != nil {
		return err
	}
	if inserted {
		if err := logActivity(ctx, tx, p.Org, p.UserID, client, t.project, t.number, "session", "on "+clip(branch, 200), now); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.changed(p.Org, t.project)
	return nil
}

// links returns a card's links: pull requests, then branches, then
// sessions, newest first.
func (s *Service) links(ctx context.Context, org, project string, number int) ([]Link, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT kind, key, title, url, state, repo, actor, created_at, updated_at FROM card_links
		WHERE org = $1 AND project = $2 AND number = $3
		ORDER BY CASE kind WHEN 'pr' THEN 0 WHEN 'branch' THEN 1 ELSE 2 END, updated_at DESC LIMIT 100`, org, project, number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		var created, updated int64
		if err := rows.Scan(&l.Kind, &l.Key, &l.Title, &l.URL, &l.State, &l.Repo, &l.Actor, &created, &updated); err != nil {
			return nil, err
		}
		l.CreatedAt, l.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
		out = append(out, l)
	}
	return out, rows.Err()
}

// MergeColumn is the column a merged pull request moves a project's cards
// to: a column id, "*" for the first done column, "" to leave them.
func (s *Service) MergeColumn(ctx context.Context, p identity.Principal, project string) (string, error) {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return "", ErrNotFound
	}
	if _, err := s.ensure(ctx, p.Org, project); err != nil {
		return "", err
	}
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT merge_column FROM card_projects WHERE org = $1 AND project = $2`, p.Org, project).Scan(&v)
	return v, err
}

// SetMergeColumn sets it.
func (s *Service) SetMergeColumn(ctx context.Context, p identity.Principal, project, column string) error {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return ErrNotFound
	}
	if !canManage(p, project) {
		return forbidden("only the project's maintainers and organization admins change where merged cards go")
	}
	if _, err := s.ensure(ctx, p.Org, project); err != nil {
		return err
	}
	if column != "" && column != "*" {
		c, err := s.column(ctx, p.Org, project, column)
		if err != nil {
			return err
		}
		column = c.ID
	}
	_, err := s.db.ExecContext(ctx, `UPDATE card_projects SET merge_column = $1 WHERE org = $2 AND project = $3`, column, p.Org, project)
	return err
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
