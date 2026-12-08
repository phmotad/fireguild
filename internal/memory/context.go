package memory

import (
	"context"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Feedback signals.
const (
	SignalUseful   = "useful"
	SignalWrong    = "wrong"
	SignalOutdated = "outdated"
)

// Feedback records what an agent or a person thinks of an item. useful
// counts towards useful_count; wrong and outdated move an active item to
// needs_review, with the comment as the reason, for a curator to decide
// (docs/spec/06-curadoria.md). Anyone who can see the item may flag it.
func (s *Service) Feedback(ctx context.Context, p identity.Principal, id, signal, comment, query string) (Item, error) {
	ctx = tenant.Org(ctx, p.Org)
	if signal != SignalUseful && signal != SignalWrong && signal != SignalOutdated {
		return Item{}, invalid("signal must be useful, wrong or outdated")
	}
	comment = strings.TrimSpace(comment)
	if signal != SignalUseful && comment == "" {
		return Item{}, invalid("say what is wrong or outdated, so a curator can fix it")
	}
	var res Result
	if comment != "" {
		if _, comment, _ = s.clean("feedback", comment, 4<<10, &res); comment == "" {
			return Item{}, invalid("the comment is too long or empty")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()
	it, err := getItem(ctx, tx, id, true)
	if err != nil {
		return Item{}, err
	}
	if !canRead(p, it) {
		return Item{}, ErrNotFound
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_feedback(org, item_id, user_id, signal, comment, query, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, it.Org, id, p.UserID, signal, comment, strings.TrimSpace(query), now.Unix()); err != nil {
		return Item{}, err
	}
	switch {
	case signal == SignalUseful:
		if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET useful_count = useful_count + 1 WHERE id = $1`, id); err != nil {
			return Item{}, err
		}
	case it.Status == StatusActive:
		it.Status, it.Version, it.UpdatedAt, it.CreatedBy = StatusNeedsReview, it.Version+1, now.UTC().Truncate(time.Second), p.UserID
		if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET status = $1, version = $2, updated_at = $3 WHERE id = $4`,
			it.Status, it.Version, it.UpdatedAt.Unix(), id); err != nil {
			return Item{}, err
		}
		if err := addVersion(ctx, tx, it, "flagged "+signal+": "+comment); err != nil {
			return Item{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	if signal == SignalUseful {
		s.caseFromFeedback(ctx, p, it, query)
	}
	return getItem(ctx, s.db, id, false)
}

// Ref is an item in a context pack.
type Ref struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
	Text    string `json:"text"`
	Warning string `json:"warning,omitempty"`
}

// Pack is what an agent gets at the start of a session.
type Pack struct {
	Project string `json:"project,omitempty"`
	// Rules are the active rules of the project, the person's teams and the org.
	Rules []Ref `json:"rules"`
	// Working holds the person's working notes of the last 48 hours.
	Working []Ref `json:"working"`
	// Knowledge are the project's most useful and most recent decisions,
	// gotchas, facts and module notes.
	Knowledge []Ref `json:"knowledge"`
	// Truncated is set when the budget left items out.
	Truncated bool `json:"truncated,omitempty"`
}

// DefaultBudget is the default size of a context pack, in tokens.
const DefaultBudget = 2000

// charsPerToken is a rough conversion; packs need not be exact.
const charsPerToken = 4

// Context builds the session pack of docs/spec/05-memoria.md: rules, the
// person's recent working notes and the project's most used knowledge,
// within a token budget. Each entry keeps its id, for the agent to cite
// and to give feedback on.
func (s *Service) Context(ctx context.Context, p identity.Principal, project string, budget int) (Pack, error) {
	ctx = tenant.Org(ctx, p.Org)
	if project == "" {
		project = p.Project
	}
	if project != "" && p.ProjectRole(project) == "" {
		return Pack{}, forbidden("you have no access to project %s", project)
	}
	if budget <= 0 {
		budget = DefaultBudget
	}
	left := budget * charsPerToken
	pack := Pack{Project: project, Rules: []Ref{}, Working: []Ref{}, Knowledge: []Ref{}}
	take := func(dst *[]Ref, r Ref, max int) bool {
		if len(r.Text) > max {
			r.Text = r.Text[:cutAt(r.Text, max)] + " …"
		}
		cost := len(r.Title) + len(r.Text) + 40
		if cost > left {
			pack.Truncated = true
			return false
		}
		left -= cost
		*dst = append(*dst, r)
		return true
	}
	ref := func(it Item) Ref {
		r := Ref{ID: it.ID, Kind: it.Kind, Title: it.Title, Project: it.Project, Text: it.Body}
		if it.Status == StatusNeedsReview {
			r.Warning = "needs review"
		}
		return r
	}
	inProject := func(arg func(any) string) string {
		if project == "" {
			return "i.project = ''"
		}
		return "(i.project = '' OR i.project = " + arg(project) + ")"
	}

	// 1. Rules, project ones first.
	rules, err := s.items(ctx, p, []string{StatusActive, StatusNeedsReview}, `(i.project <> '') DESC, i.useful_count DESC, i.updated_at DESC`, 30,
		func(arg func(any) string) string { return `i.kind = 'rule' AND ` + inProject(arg) })
	if err != nil {
		return pack, err
	}
	for _, it := range rules {
		if !take(&pack.Rules, ref(it), 600) {
			break
		}
	}

	// 2. The person's working notes of the last 48 hours, newest first,
	// keeping the end of each note (the latest entries).
	since := s.now().Add(-48 * time.Hour).Unix()
	notes, err := s.items(ctx, p, []string{StatusActive}, `i.day DESC, i.project`, 4, func(arg func(any) string) string {
		return `i.layer = 'working' AND i.owner = ` + arg(p.UserID) + ` AND i.updated_at >= ` + arg(since) + ` AND ` + inProject(arg)
	})
	if err != nil {
		return pack, err
	}
	for _, it := range notes {
		r := ref(it)
		if max := 1500; len(r.Text) > max {
			start := len(r.Text) - max
			for start < len(r.Text) && (r.Text[start]&0xC0) == 0x80 {
				start++
			}
			r.Text = "… " + r.Text[start:]
		}
		if !take(&pack.Working, r, 1600) {
			break
		}
	}

	// 3. The most useful, then most recent, knowledge of the project.
	know, err := s.items(ctx, p, []string{StatusActive, StatusNeedsReview}, `(i.project <> '') DESC, i.useful_count DESC, i.updated_at DESC`, 40,
		func(arg func(any) string) string {
			return `i.layer = 'semantic' AND i.kind <> 'rule' AND ` + inProject(arg)
		})
	if err != nil {
		return pack, err
	}
	for _, it := range know {
		if !take(&pack.Knowledge, ref(it), 400) {
			break
		}
	}
	// Knowledge handed to an agent is in use: the weekly curation does not
	// age it out (retrieved_count stays for search).
	var used []string
	for _, r := range append(pack.Rules, pack.Knowledge...) {
		used = append(used, r.ID)
	}
	if len(used) > 0 {
		if _, err := s.db.ExecContext(ctx, `UPDATE memory_items SET last_retrieved_at = $2 WHERE id = ANY($1)`, used, s.now().Unix()); err != nil {
			s.log.Warn("could not mark context items as used", "err", err)
		}
	}
	return pack, nil
}

// items lists visible items matching a condition; cond binds its values
// through arg, which returns the placeholder. order is a constant.
func (s *Service) items(ctx context.Context, p identity.Principal, statuses []string, order string, limit int, cond func(arg func(any) string) string) ([]Item, error) {
	ctx = tenant.Org(ctx, p.Org)
	f := readFilter(p, nil, statuses)
	where := cond(func(v any) string {
		f.args = append(f.args, v)
		return fmt.Sprintf("$%d", len(f.args))
	})
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixed("i", itemColumns)+` FROM memory_items i
		WHERE `+f.sql+` AND `+where+` ORDER BY `+order+fmt.Sprintf(` LIMIT %d`, limit), f.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func prefixed(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// Markdown renders a pack for agents that read text.
func (pk Pack) Markdown() string {
	var b strings.Builder
	section := func(title, empty string, refs []Ref) {
		fmt.Fprintf(&b, "## %s\n\n", title)
		if len(refs) == 0 {
			b.WriteString(empty + "\n\n")
			return
		}
		for _, r := range refs {
			warn := ""
			if r.Warning != "" {
				warn = " ⚠ " + r.Warning
			}
			fmt.Fprintf(&b, "### %s (%s, %s)%s\n\n%s\n\n", r.Title, r.Kind, r.ID, warn, r.Text)
		}
	}
	section("Rules", "No rules recorded.", pk.Rules)
	section("Your working notes (last 48 hours)", "No working notes yet. Use working_note_append as you go.", pk.Working)
	section("Team knowledge", "Nothing recorded for this project yet.", pk.Knowledge)
	if pk.Truncated {
		b.WriteString("_Some items did not fit the budget: use memory_search for more._\n")
	}
	return b.String()
}

// WorkingNotes lists the principal's working notes, newest first, from the
// last days (default 7) in a project ("" for all).
func (s *Service) WorkingNotes(ctx context.Context, p identity.Principal, project string, days int) ([]Item, error) {
	ctx = tenant.Org(ctx, p.Org)
	if days <= 0 {
		days = 7
	}
	if project != "" && p.ProjectRole(project) == "" {
		return nil, forbidden("you have no access to project %s", project)
	}
	from := s.now().In(s.loc).AddDate(0, 0, -days+1).Format("2006-01-02")
	return s.items(ctx, p, nil, "i.day DESC, i.project", 100, func(arg func(any) string) string {
		c := `i.layer = 'working' AND i.owner = ` + arg(p.UserID) + ` AND i.day >= ` + arg(from)
		if project != "" {
			c += ` AND i.project = ` + arg(project)
		}
		return c
	})
}

// Filter narrows List.
type Filter struct {
	Kinds    []string
	Project  string
	Statuses []string // empty: active and needs_review
	Limit    int      // default 50, at most 200
	// Author keeps the items this person wrote.
	Author string
	// Since and Until keep the items created in [Since, Until); zero is
	// open.
	Since, Until time.Time
}

// List returns the visible items matching f, most recently updated first:
// the panel's view when there is no query to search with.
func (s *Service) List(ctx context.Context, p identity.Principal, f Filter) ([]Item, error) {
	ctx = tenant.Org(ctx, p.Org)
	if len(f.Statuses) == 0 {
		f.Statuses = []string{StatusActive, StatusNeedsReview}
	}
	for _, st := range f.Statuses {
		if !ValidStatus(st) {
			return nil, invalid("unknown status %q", st)
		}
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	f.Limit = min(f.Limit, 200)
	return s.items(ctx, p, f.Statuses, "i.updated_at DESC, i.id", f.Limit, func(arg func(any) string) string {
		c := "TRUE"
		if len(f.Kinds) > 0 {
			c += " AND i.kind = ANY(" + arg(f.Kinds) + ")"
		}
		if f.Project != "" {
			c += " AND i.project = " + arg(f.Project)
		}
		if f.Author != "" {
			c += " AND i.created_by = " + arg(f.Author)
		}
		if !f.Since.IsZero() {
			c += " AND i.created_at >= " + arg(f.Since.Unix())
		}
		if !f.Until.IsZero() {
			c += " AND i.created_at < " + arg(f.Until.Unix())
		}
		return c
	})
}

// CanCurate reports whether p may approve, review and archive the item:
// a maintainer of its scope.
func CanCurate(p identity.Principal, it Item) bool {
	return canRead(p, it) && maintains(p, itemScope(it))
}
