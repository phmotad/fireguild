// Package cards keeps each project's own cards (docs/spec/07, D8): columns,
// cards with readable ids (APP-12), an assignee and labels, and what
// happened to each. People use the panel and the CLI; agents use the MCP
// tools. A project's role decides: readers see, contributors create and
// move, maintainers (and organization admins) shape the columns.
package cards

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/redact"
)

var (
	// ErrNotFound: no such card or project, or the principal cannot see it.
	ErrNotFound = errors.New("no such card, or you cannot see it")
	// ErrInvalid: the input is wrong.
	ErrInvalid = errors.New("invalid")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func forbidden(format string, args ...any) error {
	return fmt.Errorf("%w: %s", identity.ErrForbidden, fmt.Sprintf(format, args...))
}

// Limits.
const (
	MaxTitle   = 200
	MaxBody    = 20_000
	MaxLabels  = 10
	MaxColumns = 12
	maxList    = 200
)

// Column is one column of a project's board.
type Column struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	// Done marks the columns where work is finished.
	Done  bool `json:"done,omitempty"`
	Cards int  `json:"cards"`
}

// ColumnInput is a column as an admin sets it.
type ColumnInput struct {
	Name string
	Done bool
}

// DefaultColumns are a new project's columns.
var DefaultColumns = []ColumnInput{{Name: "Backlog"}, {Name: "To do"}, {Name: "In progress"}, {Name: "Review"}, {Name: "Done", Done: true}}

// Card is one card.
type Card struct {
	Ref        string    `json:"ref" jsonschema:"the card's id, like APP-12"`
	Project    string    `json:"project"`
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	Body       string    `json:"body,omitempty"`
	Column     string    `json:"column"`
	ColumnID   string    `json:"column_id"`
	Done       bool      `json:"done,omitempty"`
	Assignee   string    `json:"assignee,omitempty"`
	Labels     []string  `json:"labels,omitempty"`
	ExternalID string    `json:"external_id,omitempty"`
	Archived   bool      `json:"archived,omitempty"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedBy  string    `json:"updated_by"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Activity is one thing that happened to a card.
type Activity struct {
	Actor  string    `json:"actor"`
	Client string    `json:"client,omitempty"`
	Action string    `json:"action"`
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at"`
}

// Detail is a card with what it is linked to and its history, newest
// first.
type Detail struct {
	Card
	Links    []Link     `json:"links"`
	Activity []Activity `json:"activity"`
}

// Service reads and writes cards.
type Service struct {
	db     *sql.DB
	redact redact.Options
	now    func() time.Time
	live   broker
}

// New returns the service. Titles and bodies are masked with opts before
// they are stored, as memory is.
func New(db *sql.DB, opts redact.Options) *Service {
	return &Service{db: db, redact: opts, now: time.Now, live: broker{subs: map[string]map[chan struct{}]bool{}}}
}

func canRead(p identity.Principal, project string) bool {
	return p.ProjectRole(project) != "" || p.IsOrgAdmin()
}

func canWrite(p identity.Principal, project string) bool {
	return identity.ProjectRank(p.ProjectRole(project)) >= identity.ProjectRank(identity.ProjectContributor) || p.IsOrgAdmin()
}

func canManage(p identity.Principal, project string) bool {
	return p.ProjectRole(project) == identity.ProjectMaintainer || p.IsOrgAdmin()
}

// CanWrite reports whether p may create and move cards in project.
func CanWrite(p identity.Principal, project string) bool { return canWrite(p, project) }

// CanManage reports whether p may change project's columns and key.
func CanManage(p identity.Principal, project string) bool { return canManage(p, project) }

var keyRE = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// deriveKey turns a project slug into a card key: its letters and digits,
// upper case, at most 6.
func deriveKey(slug string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(slug) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	k := b.String()
	if k == "" || k[0] < 'A' || k[0] > 'Z' {
		k = "P" + k
	}
	if len(k) > 6 {
		k = k[:6]
	}
	if len(k) < 2 {
		k += "X"
	}
	return k
}

// ensure sets a project up for cards on first use: a key and the default
// columns. It returns the key.
func (s *Service) ensure(ctx context.Context, org, project string) (string, error) {
	ctx = tenant.Org(ctx, org)
	var key string
	err := s.db.QueryRowContext(ctx, `SELECT key FROM card_projects WHERE org = $1 AND project = $2`, org, project).Scan(&key)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE org = $1 AND slug = $2)`, org, project).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", ErrNotFound
	}
	base := deriveKey(project)
	for i := 1; i < 100; i++ {
		key = base
		if i > 1 {
			key = base[:min(len(base), 8)] + strconv.Itoa(i)
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return "", err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO card_projects(org, project, key) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, org, project, key)
		if err != nil {
			tx.Rollback()
			return "", err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			tx.Rollback()
			// Another request set the project up, or the key is taken.
			var got string
			if err := s.db.QueryRowContext(ctx, `SELECT key FROM card_projects WHERE org = $1 AND project = $2`, org, project).Scan(&got); err == nil {
				return got, nil
			}
			continue
		}
		if err := insertColumns(ctx, tx, org, project, DefaultColumns, nil); err != nil {
			tx.Rollback()
			return "", err
		}
		return key, tx.Commit()
	}
	return "", errors.New("no free card key for project " + project)
}

func insertColumns(ctx context.Context, tx *sql.Tx, org, project string, cols []ColumnInput, ids []string) error {
	used := map[string]bool{}
	for _, id := range ids {
		used[id] = true
	}
	for i, c := range cols {
		id := ""
		if i < len(ids) {
			id = ids[i]
		}
		if id == "" {
			id = columnID(c.Name, used)
		}
		used[id] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO card_columns(org, project, id, name, position, done) VALUES($1,$2,$3,$4,$5,$6)`,
			org, project, id, c.Name, i, c.Done); err != nil {
			return err
		}
	}
	return nil
}

func columnID(name string, used map[string]bool) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" {
		id = "column"
	}
	if len(id) > 30 {
		id = strings.Trim(id[:30], "-")
	}
	base := id
	for i := 2; used[id]; i++ {
		id = base + "-" + strconv.Itoa(i)
	}
	return id
}

// Key returns the project's card key, setting the project up if needed.
func (s *Service) Key(ctx context.Context, p identity.Principal, project string) (string, error) {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return "", ErrNotFound
	}
	return s.ensure(ctx, p.Org, project)
}

// SetKey changes a project's card key, while it has no cards: ids already
// written in branches and PRs would stop pointing at them.
func (s *Service) SetKey(ctx context.Context, p identity.Principal, project, key string) error {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return ErrNotFound
	}
	if !canManage(p, project) {
		return forbidden("only the project's maintainers and organization admins change its card key")
	}
	key = strings.ToUpper(strings.TrimSpace(key))
	if !keyRE.MatchString(key) {
		return invalid("a card key is 2 to 10 letters and digits, starting with a letter (APP)")
	}
	if _, err := s.ensure(ctx, p.Org, project); err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM cards WHERE org = $1 AND project = $2`, p.Org, project).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return invalid("the project has cards: their ids would change")
	}
	var taken bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM card_projects WHERE org = $1 AND key = $2 AND project <> $3)`, p.Org, key, project).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return invalid("another project uses the key %s", key)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE card_projects SET key = $1 WHERE org = $2 AND project = $3`, key, p.Org, project)
	return err
}

// Columns lists a project's columns in order, with how many open cards
// each holds.
func (s *Service) Columns(ctx context.Context, p identity.Principal, project string) ([]Column, error) {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return nil, ErrNotFound
	}
	if _, err := s.ensure(ctx, p.Org, project); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.name, c.position, c.done,
		(SELECT count(*) FROM cards k WHERE k.org = c.org AND k.project = c.project AND k.column_id = c.id AND NOT k.archived)
		FROM card_columns c WHERE c.org = $1 AND c.project = $2 ORDER BY c.position`, p.Org, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Column{}
	for rows.Next() {
		var c Column
		if err := rows.Scan(&c.ID, &c.Name, &c.Position, &c.Done, &c.Cards); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetColumns replaces a project's columns, in order. A column keeps its id
// (and its cards) when its name stays the same, ignoring case; a column
// that goes away must be empty.
func (s *Service) SetColumns(ctx context.Context, p identity.Principal, project string, cols []ColumnInput) error {
	ctx = tenant.Org(ctx, p.Org)
	if !canRead(p, project) {
		return ErrNotFound
	}
	if !canManage(p, project) {
		return forbidden("only the project's maintainers and organization admins change its columns")
	}
	if len(cols) == 0 || len(cols) > MaxColumns {
		return invalid("a board has 1 to %d columns", MaxColumns)
	}
	seen := map[string]bool{}
	for i, c := range cols {
		c.Name = strings.Join(strings.Fields(c.Name), " ")
		if c.Name == "" || len(c.Name) > 40 {
			return invalid("a column name has 1 to 40 characters")
		}
		if seen[strings.ToLower(c.Name)] {
			return invalid("two columns are called %s", c.Name)
		}
		seen[strings.ToLower(c.Name)] = true
		cols[i] = c
	}
	current, err := s.Columns(ctx, p, project)
	if err != nil {
		return err
	}
	ids := make([]string, len(cols))
	kept := map[string]bool{}
	for i, c := range cols {
		for _, old := range current {
			if strings.EqualFold(old.Name, c.Name) {
				ids[i] = old.ID
				kept[old.ID] = true
			}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, old := range current {
		if kept[old.ID] {
			continue
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM cards WHERE org = $1 AND project = $2 AND column_id = $3`, p.Org, project, old.ID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return invalid("column %s has %d cards (archived included): move them first", old.Name, n)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM card_columns WHERE org = $1 AND project = $2`, p.Org, project); err != nil {
		return err
	}
	if err := insertColumns(ctx, tx, p.Org, project, cols, ids); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.changed(p.Org, project)
	return nil
}

// Input is a new card.
type Input struct {
	Project    string
	Title      string
	Body       string
	Column     string // id or name; empty is the first column
	Assignee   string // a member, or "me"
	Labels     []string
	ExternalID string
}

// Create adds a card at the bottom of its column.
func (s *Service) Create(ctx context.Context, p identity.Principal, client string, in Input) (Card, error) {
	ctx = tenant.Org(ctx, p.Org)
	if in.Project == "" {
		return Card{}, invalid("which project? (none given, and the session has none)")
	}
	if !canRead(p, in.Project) {
		return Card{}, ErrNotFound
	}
	if !canWrite(p, in.Project) {
		return Card{}, forbidden("you can read project %s but not add cards to it", in.Project)
	}
	title, body, err := s.text(in.Title, in.Body)
	if err != nil {
		return Card{}, err
	}
	labels, err := cleanLabels(in.Labels)
	if err != nil {
		return Card{}, err
	}
	assignee, err := s.member(ctx, p, in.Assignee)
	if err != nil {
		return Card{}, err
	}
	if len(in.ExternalID) > 200 {
		return Card{}, invalid("the external id is too long")
	}
	key, err := s.ensure(ctx, p.Org, in.Project)
	if err != nil {
		return Card{}, err
	}
	col, err := s.column(ctx, p.Org, in.Project, in.Column)
	if err != nil {
		return Card{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Card{}, err
	}
	defer tx.Rollback()
	var number int
	if err := tx.QueryRowContext(ctx, `UPDATE card_projects SET next_number = next_number + 1 WHERE org = $1 AND project = $2 RETURNING next_number - 1`,
		p.Org, in.Project).Scan(&number); err != nil {
		return Card{}, err
	}
	now := s.now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO cards(org, project, number, title, body, column_id, position, assignee, labels, external_id, created_by, created_at, updated_by, updated_at)
		VALUES($1,$2,$3,$4,$5,$6,(SELECT COALESCE(max(position), 0) + 1 FROM cards WHERE org = $1 AND project = $2 AND column_id = $6),$7,$8,$9,$10,$11,$10,$11)`,
		p.Org, in.Project, number, title, body, col.ID, assignee, strings.Join(labels, " "), in.ExternalID, p.UserID, now); err != nil {
		return Card{}, err
	}
	if err := activity(ctx, tx, p, client, in.Project, number, "created", "in "+col.Name, now); err != nil {
		return Card{}, err
	}
	if err := tx.Commit(); err != nil {
		return Card{}, err
	}
	s.changed(p.Org, in.Project)
	return s.get(ctx, p.Org, in.Project, key, number)
}

// Patch changes a card; nil fields stay.
type Patch struct {
	Title      *string
	Body       *string
	Column     *string
	Assignee   *string // "" unassigns, "me" is the caller
	Labels     *[]string
	ExternalID *string
	Archived   *bool
	// Before places the card above this card of its (new) column; "" puts
	// it at the bottom. Without it a moved card goes to the bottom and one
	// that stays keeps its place.
	Before *string
}

// Update changes a card and records each change.
func (s *Service) Update(ctx context.Context, p identity.Principal, client, ref, defaultProject string, ch Patch) (Card, error) {
	ctx = tenant.Org(ctx, p.Org)
	c, err := s.resolve(ctx, p, ref, defaultProject)
	if err != nil {
		return Card{}, err
	}
	if !canWrite(p, c.Project) {
		return Card{}, forbidden("you can read project %s but not change its cards", c.Project)
	}
	type change struct{ action, detail string }
	var changes []change
	sets := []string{}
	args := []any{p.Org, c.Project, c.Number}
	set := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if ch.Title != nil || ch.Body != nil {
		title, body := c.Title, c.Body
		if ch.Title != nil {
			title = *ch.Title
		}
		if ch.Body != nil {
			body = *ch.Body
		}
		title, body, err = s.text(title, body)
		if err != nil {
			return Card{}, err
		}
		if title != c.Title || body != c.Body {
			set("title", title)
			set("body", body)
			what := "body"
			if title != c.Title {
				what = "title"
				if body != c.Body {
					what = "title and body"
				}
			}
			changes = append(changes, change{"edited", what})
		}
	}
	target := c.ColumnID
	if ch.Column != nil {
		col, err := s.column(ctx, p.Org, c.Project, *ch.Column)
		if err != nil {
			return Card{}, err
		}
		if col.ID != c.ColumnID {
			set("column_id", col.ID)
			if ch.Before == nil {
				args = append(args, col.ID)
				sets = append(sets, fmt.Sprintf("position = (SELECT COALESCE(max(position), 0) + 1 FROM cards WHERE org = $1 AND project = $2 AND column_id = $%d)", len(args)))
			}
			changes = append(changes, change{"moved", c.Column + " → " + col.Name})
		}
		target = col.ID
	}
	reordered := false
	if ch.Before != nil {
		pos, err := s.positionBefore(ctx, p.Org, c.Project, target, c.Number, *ch.Before)
		if err != nil {
			return Card{}, err
		}
		set("position", pos)
		reordered = true
	}
	if ch.Assignee != nil {
		who, err := s.member(ctx, p, *ch.Assignee)
		if err != nil {
			return Card{}, err
		}
		if who != c.Assignee {
			set("assignee", who)
			if who == "" {
				changes = append(changes, change{"unassigned", c.Assignee})
			} else {
				changes = append(changes, change{"assigned", who})
			}
		}
	}
	if ch.Labels != nil {
		labels, err := cleanLabels(*ch.Labels)
		if err != nil {
			return Card{}, err
		}
		if !slices.Equal(labels, c.Labels) {
			set("labels", strings.Join(labels, " "))
			changes = append(changes, change{"labeled", strings.Join(labels, ", ")})
		}
	}
	if ch.ExternalID != nil && *ch.ExternalID != c.ExternalID {
		if len(*ch.ExternalID) > 200 {
			return Card{}, invalid("the external id is too long")
		}
		set("external_id", *ch.ExternalID)
		changes = append(changes, change{"linked", *ch.ExternalID})
	}
	if ch.Archived != nil && *ch.Archived != c.Archived {
		set("archived", *ch.Archived)
		if *ch.Archived {
			changes = append(changes, change{"archived", ""})
		} else {
			changes = append(changes, change{"restored", ""})
		}
	}
	if len(changes) == 0 && !reordered {
		return c, nil
	}
	now := s.now().Unix()
	set("updated_by", p.UserID)
	set("updated_at", now)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Card{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE cards SET `+strings.Join(sets, ", ")+` WHERE org = $1 AND project = $2 AND number = $3`, args...); err != nil {
		return Card{}, err
	}
	for _, x := range changes {
		if err := activity(ctx, tx, p, client, c.Project, c.Number, x.action, x.detail, now); err != nil {
			return Card{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Card{}, err
	}
	s.changed(p.Org, c.Project)
	key, _, _ := strings.Cut(c.Ref, "-")
	return s.get(ctx, p.Org, c.Project, key, c.Number)
}

// Get returns a card and its history. ref is APP-12, or #12 or 12 in
// defaultProject.
func (s *Service) Get(ctx context.Context, p identity.Principal, ref, defaultProject string) (Detail, error) {
	ctx = tenant.Org(ctx, p.Org)
	c, err := s.resolve(ctx, p, ref, defaultProject)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Card: c, Activity: []Activity{}}
	if d.Links, err = s.links(ctx, p.Org, c.Project, c.Number); err != nil {
		return Detail{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT actor, client, action, detail, at FROM card_activity
		WHERE org = $1 AND project = $2 AND number = $3 ORDER BY id DESC LIMIT 50`, p.Org, c.Project, c.Number)
	if err != nil {
		return Detail{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Activity
		var at int64
		if err := rows.Scan(&a.Actor, &a.Client, &a.Action, &a.Detail, &at); err != nil {
			return Detail{}, err
		}
		a.At = time.Unix(at, 0).UTC()
		d.Activity = append(d.Activity, a)
	}
	return d, rows.Err()
}

// Filter chooses cards to list.
type Filter struct {
	// Project limits to one project; empty lists every project the
	// principal can read.
	Project  string
	Column   string // id or name
	Assignee string // a member, "me", or "none"
	Label    string
	Text     string // in the title or body
	// Open leaves out the cards in done columns.
	Open     bool
	Archived bool // the archived cards instead
	Limit    int
}

// List returns cards by project and column order.
func (s *Service) List(ctx context.Context, p identity.Principal, f Filter) ([]Card, error) {
	ctx = tenant.Org(ctx, p.Org)
	where := []string{"k.org = $1", "k.archived = $2"}
	args := []any{p.Org, f.Archived}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.Project != "" {
		if !canRead(p, f.Project) {
			return nil, ErrNotFound
		}
		if _, err := s.ensure(ctx, p.Org, f.Project); err != nil {
			return nil, err
		}
		add("k.project = ?", f.Project)
		if f.Column != "" {
			col, err := s.column(ctx, p.Org, f.Project, f.Column)
			if err != nil {
				return nil, err
			}
			add("k.column_id = ?", col.ID)
		}
	} else {
		var readable []string
		for pr := range p.Projects {
			readable = append(readable, pr)
		}
		if !p.IsOrgAdmin() {
			if len(readable) == 0 {
				return []Card{}, nil
			}
			add("k.project = ANY(string_to_array(?, ','))", strings.Join(readable, ","))
		}
		if f.Column != "" {
			add("lower(c.name) = lower(?)", f.Column)
		}
	}
	switch f.Assignee {
	case "":
	case "none":
		where = append(where, "k.assignee = ''")
	case "me":
		add("k.assignee = ?", p.UserID)
	default:
		add("k.assignee = ?", f.Assignee)
	}
	if f.Label != "" {
		add("(' ' || k.labels || ' ') LIKE ?", "% "+strings.ToLower(strings.TrimSpace(f.Label))+" %")
	}
	if t := strings.TrimSpace(f.Text); t != "" {
		t = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(t)
		add("(k.title ILIKE ? OR k.body ILIKE ?)", "%"+t+"%")
	}
	if f.Open {
		where = append(where, "NOT c.done")
	}
	limit := f.Limit
	if limit <= 0 || limit > maxList {
		limit = 50
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, cardSelect+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY k.project, c.position, k.position LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	return scanCards(rows)
}

const cardSelect = `SELECT k.project, cp.key, k.number, k.title, k.body, k.column_id, c.name, c.done, k.assignee, k.labels, k.external_id, k.archived,
	k.created_by, k.created_at, k.updated_by, k.updated_at
	FROM cards k
	JOIN card_columns c ON c.org = k.org AND c.project = k.project AND c.id = k.column_id
	JOIN card_projects cp ON cp.org = k.org AND cp.project = k.project`

func scanCards(rows *sql.Rows) ([]Card, error) {
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		var c Card
		var key, labels string
		var created, updated int64
		if err := rows.Scan(&c.Project, &key, &c.Number, &c.Title, &c.Body, &c.ColumnID, &c.Column, &c.Done, &c.Assignee, &labels, &c.ExternalID, &c.Archived,
			&c.CreatedBy, &created, &c.UpdatedBy, &updated); err != nil {
			return nil, err
		}
		c.Ref = key + "-" + strconv.Itoa(c.Number)
		c.Labels = strings.Fields(labels)
		c.CreatedAt, c.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) get(ctx context.Context, org, project, _ string, number int) (Card, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, cardSelect+` WHERE k.org = $1 AND k.project = $2 AND k.number = $3`, org, project, number)
	if err != nil {
		return Card{}, err
	}
	list, err := scanCards(rows)
	if err != nil {
		return Card{}, err
	}
	if len(list) == 0 {
		return Card{}, ErrNotFound
	}
	return list[0], nil
}

var refRE = regexp.MustCompile(`^(?:([A-Za-z][A-Za-z0-9]{1,9})-|#)?(\d{1,9})$`)

// resolve finds the card ref names that the principal can read.
func (s *Service) resolve(ctx context.Context, p identity.Principal, ref, defaultProject string) (Card, error) {
	ctx = tenant.Org(ctx, p.Org)
	m := refRE.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return Card{}, invalid("a card is named like APP-12 (or #12 in the session's project)")
	}
	number, _ := strconv.Atoi(m[2])
	project := defaultProject
	if m[1] != "" {
		err := s.db.QueryRowContext(ctx, `SELECT project FROM card_projects WHERE org = $1 AND key = $2`, p.Org, strings.ToUpper(m[1])).Scan(&project)
		if errors.Is(err, sql.ErrNoRows) {
			return Card{}, ErrNotFound
		}
		if err != nil {
			return Card{}, err
		}
	}
	if project == "" {
		return Card{}, invalid("which project? name the card like APP-12")
	}
	if !canRead(p, project) {
		return Card{}, ErrNotFound
	}
	return s.get(ctx, p.Org, project, "", number)
}

// column finds a project's column by id or name; empty is the first one.
func (s *Service) column(ctx context.Context, org, project, name string) (Column, error) {
	ctx = tenant.Org(ctx, org)
	var c Column
	q := `SELECT id, name, position, done FROM card_columns WHERE org = $1 AND project = $2 ORDER BY position LIMIT 1`
	args := []any{org, project}
	if name = strings.TrimSpace(name); name != "" {
		q = `SELECT id, name, position, done FROM card_columns WHERE org = $1 AND project = $2 AND (id = $3 OR lower(name) = lower($3))`
		args = append(args, name)
	}
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&c.ID, &c.Name, &c.Position, &c.Done)
	if errors.Is(err, sql.ErrNoRows) {
		names, _ := s.columnNames(ctx, org, project)
		return c, invalid("no column %q in project %s (columns: %s)", name, project, strings.Join(names, ", "))
	}
	return c, err
}

func (s *Service) columnNames(ctx context.Context, org, project string) ([]string, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM card_columns WHERE org = $1 AND project = $2 ORDER BY position`, org, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		out = append(out, n)
	}
	return out, rows.Err()
}

// member checks an assignee: a member of the organization. "me" is the
// caller; "" is nobody.
func (s *Service) member(ctx context.Context, p identity.Principal, who string) (string, error) {
	ctx = tenant.Org(ctx, p.Org)
	who = strings.TrimSpace(who)
	switch who {
	case "":
		return "", nil
	case "me":
		return p.UserID, nil
	}
	var ok bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM members WHERE org = $1 AND user_id = $2)`, p.Org, who).Scan(&ok); err != nil {
		return "", err
	}
	if !ok {
		return "", invalid("%s is not a member of the organization", who)
	}
	return who, nil
}

func (s *Service) text(title, body string) (string, string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || len(title) > MaxTitle {
		return "", "", invalid("a card title has 1 to %d characters", MaxTitle)
	}
	if len(body) > MaxBody {
		return "", "", invalid("a card body has at most %d characters", MaxBody)
	}
	return redact.Text(title, s.redact).Text, redact.Text(strings.TrimSpace(body), s.redact).Text, nil
}

var labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,29}$`)

func cleanLabels(in []string) ([]string, error) {
	out := []string{}
	for _, l := range in {
		l = strings.ToLower(strings.TrimSpace(l))
		if l == "" || slices.Contains(out, l) {
			continue
		}
		if !labelRE.MatchString(l) {
			return nil, invalid("label %q: letters, digits and . _ : -, up to 30", l)
		}
		out = append(out, l)
	}
	if len(out) > MaxLabels {
		return nil, invalid("a card has at most %d labels", MaxLabels)
	}
	slices.Sort(out)
	return out, nil
}

func activity(ctx context.Context, tx *sql.Tx, p identity.Principal, client, project string, number int, action, detail string, at int64) error {
	return logActivity(ctx, tx, p.Org, p.UserID, client, project, number, action, detail, at)
}

func logActivity(ctx context.Context, tx *sql.Tx, org, actor, client, project string, number int, action, detail string, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO card_activity(org, project, number, actor, client, action, detail, at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		org, project, number, clip(actor, 100), clip(client, 100), action, detail, at)
	return err
}
