// Package sessions shows agent sessions to the team (docs/spec/07): the
// hook events the hub kept, as a timeline, under the visibility the
// organization and each project chose (D14). A person always sees all of
// their own sessions, and can see them as the team does.
package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Visibility of sessions.
const (
	// Full: the timeline, with the prompts (secrets already masked).
	Full = "full"
	// Summary: the card, pull requests, files touched, duration and
	// counts; no prompts or commands.
	Summary = "summary"
	// Private: only the person and the organization's admins.
	Private = "private"
	// Default is the visibility when nobody chose one.
	Default = Full
)

// Modes lists them, most open first.
var Modes = []string{Full, Summary, Private}

func validMode(m string) bool { return slices.Contains(Modes, m) }

var (
	// ErrNotFound: no such session, or the principal cannot see it.
	ErrNotFound = errors.New("no such session, or you cannot see it")
	// ErrInvalid: the input is wrong.
	ErrInvalid = errors.New("invalid")
)

// Service reads sessions.
type Service struct {
	db  *sql.DB
	now func() time.Time
}

// New returns the service.
func New(db *sql.DB) *Service { return &Service{db: db, now: time.Now} }

// Setting is the visibility chosen for the organization (Project "") or a
// project.
type Setting struct {
	Project   string    `json:"project,omitempty"`
	Mode      string    `json:"mode"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Settings returns the organization's choice and each project's.
func (s *Service) Settings(ctx context.Context, org string) ([]Setting, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT project, mode, updated_by, updated_at FROM session_visibility WHERE org = $1 ORDER BY project`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Setting{}
	for rows.Next() {
		var st Setting
		var at int64
		if err := rows.Scan(&st.Project, &st.Mode, &st.UpdatedBy, &at); err != nil {
			return nil, err
		}
		st.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, st)
	}
	return out, rows.Err()
}

// modes maps each project with a choice to it; "" is the organization's.
func (s *Service) modes(ctx context.Context, org string) (map[string]string, error) {
	ctx = tenant.Org(ctx, org)
	list, err := s.Settings(ctx, org)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, st := range list {
		m[st.Project] = st.Mode
	}
	return m, nil
}

func modeOf(modes map[string]string, project string) string {
	if m, ok := modes[project]; ok && project != "" {
		return m
	}
	if m, ok := modes[""]; ok {
		return m
	}
	return Default
}

// Mode is the visibility of a project's sessions ("" for the organization's).
func (s *Service) Mode(ctx context.Context, org, project string) (string, error) {
	ctx = tenant.Org(ctx, org)
	m, err := s.modes(ctx, org)
	if err != nil {
		return "", err
	}
	return modeOf(m, project), nil
}

// SetMode sets the organization's visibility (project "", admins) or a
// project's (its maintainers and admins). mode "" takes a project's choice
// away, so it follows the organization's.
func (s *Service) SetMode(ctx context.Context, p identity.Principal, project, mode string) error {
	ctx = tenant.Org(ctx, p.Org)
	if mode != "" && !validMode(mode) {
		return fmt.Errorf("%w: visibility is full, summary or private", ErrInvalid)
	}
	switch {
	case project == "":
		if !p.IsOrgAdmin() {
			return fmt.Errorf("%w: only the organization's admins set its session visibility", identity.ErrForbidden)
		}
		if mode == "" {
			mode = Default
		}
	case p.ProjectRole(project) == "" && !p.IsOrgAdmin():
		return ErrNotFound
	case p.ProjectRole(project) != identity.ProjectMaintainer && !p.IsOrgAdmin():
		return fmt.Errorf("%w: only the project's maintainers and the organization's admins set its session visibility", identity.ErrForbidden)
	}
	if mode == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM session_visibility WHERE org = $1 AND project = $2`, p.Org, project)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO session_visibility(org, project, mode, updated_by, updated_at) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (org, project) DO UPDATE SET mode = $3, updated_by = $4, updated_at = $5`, p.Org, project, mode, p.UserID, s.now().Unix())
	return err
}

// Viewer is who looks: a principal, or, for "how others see me", any
// member of the session's project who is not an admin.
type Viewer struct {
	P identity.Principal
	// AsTeam shows the principal's own sessions as a teammate would see
	// them.
	AsTeam bool
}

// view is what the viewer sees of a session of user's in project under
// mode: Full, Summary, or "" for nothing.
func (v Viewer) view(user, project, mode string) string {
	if v.AsTeam {
		if user != v.P.UserID || project == "" || mode == Private {
			return ""
		}
		return mode
	}
	if user == v.P.UserID || v.P.IsOrgAdmin() {
		return Full
	}
	if project == "" || v.P.ProjectRole(project) == "" || mode == Private {
		return ""
	}
	return mode
}

// Session is one agent session, as a list shows it.
type Session struct {
	ID        string        `json:"id"`
	User      string        `json:"user"`
	Client    string        `json:"client"`
	Project   string        `json:"project,omitempty"`
	Start     time.Time     `json:"start"`
	End       time.Time     `json:"end"`
	Duration  time.Duration `json:"-"`
	Prompts   int           `json:"prompts"`
	ToolCalls int           `json:"tool_calls"`
	// Ended: the client said the session ended (Codex never does).
	Ended bool `json:"ended"`
	// Title is the first prompt, shown only when the viewer sees it all.
	Title string `json:"title,omitempty"`
	// Cards are the cards the session's branch named.
	Cards []string `json:"cards,omitempty"`
	// View is what the viewer sees: full or summary.
	View string `json:"view"`
	// Mode is the visibility of the session's project.
	Mode string `json:"mode"`
}

// Filter chooses sessions.
type Filter struct {
	User    string
	Project string
	// Since and Until keep the sessions with an event in [Since, Until);
	// zero is open.
	Since, Until time.Time
	Limit        int
}

const maxList = 200

// List returns the sessions the viewer can see, newest first.
func (s *Service) List(ctx context.Context, v Viewer, f Filter) ([]Session, error) {
	ctx = tenant.Org(ctx, v.P.Org)
	modes, err := s.modes(ctx, v.P.Org)
	if err != nil {
		return nil, err
	}
	where := []string{"org = $1"}
	args := []any{v.P.Org}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if v.AsTeam {
		add("user_id = ?", v.P.UserID)
	} else if !v.P.IsOrgAdmin() {
		var readable []string
		for pr := range v.P.Projects {
			readable = append(readable, pr)
		}
		args = append(args, v.P.UserID, strings.Join(readable, ","))
		where = append(where, fmt.Sprintf("(user_id = $%d OR project = ANY(string_to_array($%d, ',')))", len(args)-1, len(args)))
	}
	if f.User != "" {
		add("user_id = ?", f.User)
	}
	if f.Project != "" {
		add("project = ?", f.Project)
	}
	having := ""
	if !f.Since.IsZero() {
		args = append(args, f.Since.Unix())
		having = fmt.Sprintf(" HAVING max(ts) >= $%d", len(args))
	}
	if !f.Until.IsZero() {
		args = append(args, f.Until.Unix())
		if having == "" {
			having = fmt.Sprintf(" HAVING min(ts) < $%d", len(args))
		} else {
			having += fmt.Sprintf(" AND min(ts) < $%d", len(args))
		}
	}
	limit := f.Limit
	if limit <= 0 || limit > maxList {
		limit = 50
	}
	// Sessions are grouped from their events; the project is the one the
	// session names (an event before the project was known has none).
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, session_id, min(client), max(project), min(ts), max(ts),
		count(*) FILTER (WHERE type = 'UserPromptSubmit'), count(*) FILTER (WHERE type = 'PostToolUse'),
		bool_or(type = 'SessionEnd'),
		(array_agg(payload->>'prompt' ORDER BY id) FILTER (WHERE type = 'UserPromptSubmit'))[1]
		FROM memory_events WHERE `+strings.Join(where, " AND ")+` AND type <> 'fireguild.summarized'
		GROUP BY user_id, session_id`+having+` ORDER BY max(ts) DESC LIMIT `+strconv.Itoa(limit*3), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		var start, end int64
		var title sql.NullString
		if err := rows.Scan(&x.User, &x.ID, &x.Client, &x.Project, &start, &end, &x.Prompts, &x.ToolCalls, &x.Ended, &title); err != nil {
			return nil, err
		}
		x.Mode = modeOf(modes, x.Project)
		x.View = v.view(x.User, x.Project, x.Mode)
		if x.View == "" {
			continue
		}
		x.Start, x.End = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
		x.Duration = x.End.Sub(x.Start)
		if x.View == Full && title.Valid {
			x.Title = oneLine(title.String, 120)
		}
		out = append(out, x)
		if len(out) == limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].Cards, err = s.cards(ctx, v, out[i].ID, out[i].User); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// cards are the refs of the cards a session linked to that the viewer can
// read.
func (s *Service) cards(ctx context.Context, v Viewer, session, user string) ([]string, error) {
	ctx = tenant.Org(ctx, v.P.Org)
	rows, err := s.db.QueryContext(ctx, `SELECT l.project, cp.key || '-' || l.number FROM card_links l
		JOIN card_projects cp ON cp.org = l.org AND cp.project = l.project
		WHERE l.org = $1 AND l.kind = 'session' AND l.key = $2 AND l.actor = $3 ORDER BY l.project, l.number`, v.P.Org, session, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var project, ref string
		if err := rows.Scan(&project, &ref); err != nil {
			return nil, err
		}
		if v.AsTeam || v.P.IsOrgAdmin() || v.P.ProjectRole(project) != "" {
			out = append(out, ref)
		}
	}
	return out, rows.Err()
}

// Step is one moment of a session's timeline.
type Step struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // start, prompt, tool, compact, end
	Tool string    `json:"tool,omitempty"`
	Text string    `json:"text,omitempty"`
	// Error is a failed tool call's message.
	Error string `json:"error,omitempty"`
}

// PR is a pull request of a card the session worked on.
type PR struct {
	Card  string `json:"card"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
	State string `json:"state"`
}

// Detail is one session, as much as the viewer may see.
type Detail struct {
	Session
	Branch string   `json:"branch,omitempty"`
	Files  []string `json:"files"`
	PRs    []PR     `json:"prs"`
	// Timeline and Commands come only with the full view.
	Timeline []Step   `json:"timeline,omitempty"`
	Commands []string `json:"commands,omitempty"`
	Tools    []string `json:"tools"`
	Failures int      `json:"failures"`
}

// maxSteps bounds a timeline; a long session shows its last steps.
const maxSteps = 1000

// editTools change files.
var editTools = []string{"Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch"}

// Get returns a session of user's.
func (s *Service) Get(ctx context.Context, v Viewer, user, id string) (Detail, error) {
	ctx = tenant.Org(ctx, v.P.Org)
	if v.AsTeam && user != v.P.UserID {
		return Detail{}, ErrNotFound
	}
	var d Detail
	var err error
	if d.Session, err = s.one(ctx, v, user, id); err != nil {
		return Detail{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT type, payload, ts FROM memory_events
		WHERE org = $1 AND user_id = $2 AND session_id = $3 AND type <> 'fireguild.summarized' ORDER BY id`, v.P.Org, user, id)
	if err != nil {
		return Detail{}, err
	}
	defer rows.Close()
	tools := map[string]int{}
	cwd := ""
	var steps []Step
	for rows.Next() {
		var typ string
		var raw []byte
		var ts int64
		if err := rows.Scan(&typ, &raw, &ts); err != nil {
			return Detail{}, err
		}
		var pl map[string]any
		json.Unmarshal(raw, &pl)
		if c, _ := pl["cwd"].(string); c != "" && cwd == "" {
			cwd = c
		}
		if b, _ := pl["git_branch"].(string); b != "" {
			d.Branch = b
		}
		st := Step{At: time.Unix(ts, 0).UTC()}
		switch typ {
		case "SessionStart":
			st.Kind, st.Text = "start", str(pl, "source")
		case "UserPromptSubmit":
			st.Kind, st.Text = "prompt", str(pl, "prompt")
		case "PreCompact":
			st.Kind = "compact"
		case "SessionEnd":
			st.Kind, st.Text = "end", str(pl, "reason")
		case "PostToolUse":
			st.Kind, st.Tool = "tool", str(pl, "tool_name")
			tools[st.Tool]++
			in, _ := pl["tool_input"].(map[string]any)
			st.Text = describe(st.Tool, in, cwd)
			if slices.Contains(editTools, st.Tool) {
				for _, f := range touched(in, cwd) {
					d.Files = append(d.Files, f)
				}
			}
			if st.Tool == "Bash" && st.Text != "" {
				d.Commands = append(d.Commands, oneLine(st.Text, 200))
			}
			if e := str(pl, "tool_error"); e != "" {
				st.Error = oneLine(e, 300)
				d.Failures++
			}
		default:
			continue
		}
		steps = append(steps, st)
	}
	if err := rows.Err(); err != nil {
		return Detail{}, err
	}
	slices.Sort(d.Files)
	d.Files = slices.Compact(d.Files)
	if d.Files == nil {
		d.Files = []string{}
	}
	for n := range tools {
		d.Tools = append(d.Tools, n)
	}
	sort.Slice(d.Tools, func(i, j int) bool {
		a, b := d.Tools[i], d.Tools[j]
		return tools[a] > tools[b] || tools[a] == tools[b] && a < b
	})
	for i, n := range d.Tools {
		d.Tools[i] = fmt.Sprintf("%s ×%d", n, tools[n])
	}
	if d.Tools == nil {
		d.Tools = []string{}
	}
	if d.View == Full {
		if len(steps) > maxSteps {
			steps = steps[len(steps)-maxSteps:]
		}
		d.Timeline = steps
	} else {
		d.Commands = nil
	}
	if d.PRs, err = s.prs(ctx, v, d.Cards); err != nil {
		return Detail{}, err
	}
	return d, nil
}

// one finds a single session, if the viewer may see it.
func (s *Service) one(ctx context.Context, v Viewer, user, id string) (Session, error) {
	ctx = tenant.Org(ctx, v.P.Org)
	modes, err := s.modes(ctx, v.P.Org)
	if err != nil {
		return Session{}, err
	}
	var x Session
	var start, end int64
	var title sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT min(client), max(project), min(ts), max(ts),
		count(*) FILTER (WHERE type = 'UserPromptSubmit'), count(*) FILTER (WHERE type = 'PostToolUse'), bool_or(type = 'SessionEnd'),
		(array_agg(payload->>'prompt' ORDER BY id) FILTER (WHERE type = 'UserPromptSubmit'))[1]
		FROM memory_events WHERE org = $1 AND user_id = $2 AND session_id = $3 AND type <> 'fireguild.summarized' HAVING count(*) > 0`,
		v.P.Org, user, id).Scan(&x.Client, &x.Project, &start, &end, &x.Prompts, &x.ToolCalls, &x.Ended, &title)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	x.ID, x.User = id, user
	x.Mode = modeOf(modes, x.Project)
	if x.View = v.view(user, x.Project, x.Mode); x.View == "" {
		return Session{}, ErrNotFound
	}
	x.Start, x.End = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
	x.Duration = x.End.Sub(x.Start)
	if x.View == Full && title.Valid {
		x.Title = oneLine(title.String, 120)
	}
	if x.Cards, err = s.cards(ctx, v, id, user); err != nil {
		return Session{}, err
	}
	return x, nil
}

func (s *Service) prs(ctx context.Context, v Viewer, refs []string) ([]PR, error) {
	ctx = tenant.Org(ctx, v.P.Org)
	out := []PR{}
	if len(refs) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT cp.key || '-' || l.number, l.title, l.url, l.state FROM card_links l
		JOIN card_projects cp ON cp.org = l.org AND cp.project = l.project
		WHERE l.org = $1 AND l.kind = 'pr' AND (cp.key || '-' || l.number) = ANY(string_to_array($2, ','))
		ORDER BY l.updated_at DESC LIMIT 50`, v.P.Org, strings.Join(refs, ","))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pr PR
		if err := rows.Scan(&pr.Card, &pr.Title, &pr.URL, &pr.State); err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

func str(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

// describe says in a line what a tool call did.
func describe(tool string, in map[string]any, cwd string) string {
	switch tool {
	case "Bash":
		return str(in, "command")
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit":
		f := str(in, "file_path")
		if f == "" {
			f = str(in, "notebook_path")
		}
		if f != "" {
			return relPath(cwd, f)
		}
	case "apply_patch":
		return strings.Join(touched(in, cwd), ", ")
	case "Grep", "Glob":
		return str(in, "pattern")
	case "WebFetch":
		return str(in, "url")
	case "WebSearch":
		return str(in, "query")
	}
	if len(in) == 0 {
		return ""
	}
	b, _ := json.Marshal(in)
	return oneLine(string(b), 200)
}

func touched(in map[string]any, cwd string) []string {
	var out []string
	for _, k := range []string{"file_path", "notebook_path"} {
		if f := str(in, k); f != "" {
			out = append(out, relPath(cwd, f))
		}
	}
	list, _ := in["files"].([]any)
	for _, x := range list {
		if f, _ := x.(string); f != "" {
			out = append(out, relPath(cwd, f))
		}
	}
	return out
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

// relPath makes a path relative to the session's folder.
func relPath(cwd, f string) string {
	f = strings.ReplaceAll(f, `\`, "/")
	c := strings.TrimRight(strings.ReplaceAll(cwd, `\`, "/"), "/")
	if c != "" && strings.HasPrefix(strings.ToLower(f), strings.ToLower(c)+"/") {
		return path.Clean(f[len(c)+1:])
	}
	return path.Clean(f)
}
