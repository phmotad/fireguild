// Package store keeps the hub's registry: accounts, organizations, members,
// teams, projects, grants and tokens. v0.1 uses SQLite (decision D12); the
// queries stay portable so a Postgres implementation can follow in v0.2.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/skills"
)

// ErrNotFound is returned when a record does not exist.
var ErrNotFound = errors.New("not found")

// Store is the registry database.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// Resource is this server's canonical MCP URL. OAuth tokens bound to
	// another resource are refused.
	Resource string
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL DEFAULT '',
	email      TEXT NOT NULL DEFAULT '',
	kind       TEXT NOT NULL DEFAULT 'person',
	superadmin INTEGER NOT NULL DEFAULT 0,
	disabled   INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS orgs (
	slug              TEXT PRIMARY KEY,
	name              TEXT NOT NULL DEFAULT '',
	auto_publish_low  INTEGER NOT NULL DEFAULT 1,
	created_at        INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS members (
	org        TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	role       TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (org, user_id)
);
CREATE TABLE IF NOT EXISTS teams (
	org  TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	slug TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (org, slug)
);
CREATE TABLE IF NOT EXISTS team_members (
	org     TEXT NOT NULL,
	team    TEXT NOT NULL,
	user_id TEXT NOT NULL,
	role    TEXT NOT NULL,
	PRIMARY KEY (org, team, user_id),
	FOREIGN KEY (org, team) REFERENCES teams(org, slug) ON DELETE CASCADE,
	FOREIGN KEY (org, user_id) REFERENCES members(org, user_id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS projects (
	org          TEXT NOT NULL REFERENCES orgs(slug) ON DELETE CASCADE,
	slug         TEXT NOT NULL,
	name         TEXT NOT NULL DEFAULT '',
	description  TEXT NOT NULL DEFAULT '',
	visibility   TEXT NOT NULL DEFAULT 'internal',
	default_role TEXT NOT NULL DEFAULT 'contributor',
	created_at   INTEGER NOT NULL,
	PRIMARY KEY (org, slug)
);
CREATE TABLE IF NOT EXISTS project_repos (
	org     TEXT NOT NULL,
	project TEXT NOT NULL,
	repo    TEXT NOT NULL,
	PRIMARY KEY (org, repo),
	FOREIGN KEY (org, project) REFERENCES projects(org, slug) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS project_grants (
	org          TEXT NOT NULL,
	project      TEXT NOT NULL,
	subject_kind TEXT NOT NULL,
	subject      TEXT NOT NULL,
	role         TEXT NOT NULL,
	PRIMARY KEY (org, project, subject_kind, subject),
	FOREIGN KEY (org, project) REFERENCES projects(org, slug) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS tokens (
	id           TEXT PRIMARY KEY,
	hash         TEXT NOT NULL UNIQUE,
	org          TEXT NOT NULL,
	user_id      TEXT NOT NULL,
	name         TEXT NOT NULL DEFAULT '',
	scopes       TEXT NOT NULL,
	project      TEXT NOT NULL DEFAULT '',
	expires_at   INTEGER,
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER,
	revoked_at   INTEGER,
	FOREIGN KEY (org, user_id) REFERENCES members(org, user_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS tokens_member ON tokens(org, user_id);
`

// Open opens (and creates or migrates) the database at path.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return &Store{db: db, now: time.Now}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func unix(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Unix()
}

func fromUnix(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return time.Unix(n.Int64, 0).UTC()
}

func notFound(what, id string) error { return fmt.Errorf("%w: %s %s", ErrNotFound, what, id) }

func exists(err error, what, id string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return notFound(what, id)
	}
	return err
}

func conflict(err error, what string) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("%s already exists", what)
	}
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		return fmt.Errorf("%s refers to something that does not exist", what)
	}
	return err
}

// ---- Users ----

// User is an account of the instance: a person or a service account.
type User struct {
	ID         string    `json:"id"`
	Name       string    `json:"name,omitempty"`
	Email      string    `json:"email,omitempty"`
	Kind       string    `json:"kind"`
	Superadmin bool      `json:"superadmin,omitempty"`
	Disabled   bool      `json:"disabled,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// CreateUser adds an account.
func (s *Store) CreateUser(u User) (User, error) {
	if err := skills.ValidateSlug(u.ID); err != nil {
		return User{}, fmt.Errorf("user id: %w", err)
	}
	if u.Kind == "" {
		u.Kind = identity.KindPerson
	}
	if u.Kind != identity.KindPerson && u.Kind != identity.KindService {
		return User{}, fmt.Errorf("kind must be %s or %s", identity.KindPerson, identity.KindService)
	}
	if u.Kind == identity.KindService && u.Superadmin {
		return User{}, errors.New("a service account cannot be superadmin")
	}
	u.CreatedAt = s.now().UTC().Truncate(time.Second)
	_, err := s.db.Exec(`INSERT INTO users(id,name,email,kind,superadmin,created_at) VALUES(?,?,?,?,?,?)`,
		u.ID, u.Name, u.Email, u.Kind, u.Superadmin, u.CreatedAt.Unix())
	return u, conflict(err, "user "+u.ID)
}

// GetUser loads an account.
func (s *Store) GetUser(id string) (User, error) {
	var u User
	var created int64
	err := s.db.QueryRow(`SELECT id,name,email,kind,superadmin,disabled,created_at FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Name, &u.Email, &u.Kind, &u.Superadmin, &u.Disabled, &created)
	u.CreatedAt = time.Unix(created, 0).UTC()
	return u, exists(err, "user", id)
}

// ListUsers returns every account.
func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id,name,email,kind,superadmin,disabled,created_at FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		var created int64
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Kind, &u.Superadmin, &u.Disabled, &created); err != nil {
			return nil, err
		}
		u.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUserDisabled disables or enables an account. Disabling revokes every
// token of the account at once.
func (s *Store) SetUserDisabled(id string, disabled bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE users SET disabled=? WHERE id=?`, disabled, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("user", id)
	}
	if disabled {
		if _, err := tx.Exec(`UPDATE tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, s.now().Unix(), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetSuperadmin grants or removes the instance superadmin role.
func (s *Store) SetSuperadmin(id string, on bool) error {
	u, err := s.GetUser(id)
	if err != nil {
		return err
	}
	if on && u.Kind == identity.KindService {
		return errors.New("a service account cannot be superadmin")
	}
	_, err = s.db.Exec(`UPDATE users SET superadmin=? WHERE id=?`, on, id)
	return err
}

// ---- Organizations ----

// Org is an organization (tenant).
type Org struct {
	Slug           string    `json:"slug"`
	Name           string    `json:"name,omitempty"`
	AutoPublishLow bool      `json:"auto_publish_low_risk"`
	CreatedAt      time.Time `json:"created_at"`
}

// CreateOrg adds an organization and makes owner its first owner.
func (s *Store) CreateOrg(o Org, owner string) (Org, error) {
	if err := skills.ValidateSlug(o.Slug); err != nil {
		return Org{}, fmt.Errorf("org slug: %w", err)
	}
	if _, err := s.GetUser(owner); err != nil {
		return Org{}, fmt.Errorf("owner: %w", err)
	}
	o.CreatedAt = s.now().UTC().Truncate(time.Second)
	tx, err := s.db.Begin()
	if err != nil {
		return Org{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO orgs(slug,name,auto_publish_low,created_at) VALUES(?,?,?,?)`,
		o.Slug, o.Name, o.AutoPublishLow, o.CreatedAt.Unix()); err != nil {
		return Org{}, conflict(err, "org "+o.Slug)
	}
	if _, err := tx.Exec(`INSERT INTO members(org,user_id,role,created_at) VALUES(?,?,?,?)`,
		o.Slug, owner, identity.RoleOwner, o.CreatedAt.Unix()); err != nil {
		return Org{}, err
	}
	return o, tx.Commit()
}

// GetOrg loads an organization.
func (s *Store) GetOrg(slug string) (Org, error) {
	var o Org
	var created int64
	err := s.db.QueryRow(`SELECT slug,name,auto_publish_low,created_at FROM orgs WHERE slug=?`, slug).
		Scan(&o.Slug, &o.Name, &o.AutoPublishLow, &created)
	o.CreatedAt = time.Unix(created, 0).UTC()
	return o, exists(err, "org", slug)
}

// ListOrgs returns every organization.
func (s *Store) ListOrgs() ([]Org, error) {
	rows, err := s.db.Query(`SELECT slug,name,auto_publish_low,created_at FROM orgs ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Org{}
	for rows.Next() {
		var o Org
		var created int64
		if err := rows.Scan(&o.Slug, &o.Name, &o.AutoPublishLow, &created); err != nil {
			return nil, err
		}
		o.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

// SetAutoPublish changes the org's auto-publish policy for low-risk personal skills.
func (s *Store) SetAutoPublish(org string, on bool) error {
	res, err := s.db.Exec(`UPDATE orgs SET auto_publish_low=? WHERE slug=?`, on, org)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("org", org)
	}
	return nil
}

// ---- Members ----

// Member is an account's membership in an organization.
type Member struct {
	Org    string            `json:"org"`
	UserID string            `json:"user"`
	Name   string            `json:"name,omitempty"`
	Kind   string            `json:"kind"`
	Role   string            `json:"role"`
	Teams  map[string]string `json:"teams,omitempty"`
}

// SetMember adds an account to an org or changes its role. An org always
// keeps at least one owner.
func (s *Store) SetMember(org, user, role string) error {
	if !identity.ValidOrgRole(role) {
		return fmt.Errorf("role must be one of owner, admin, member, guest")
	}
	u, err := s.GetUser(user)
	if err != nil {
		return err
	}
	if u.Kind == identity.KindService && role == identity.RoleOwner {
		return errors.New("a service account cannot be an owner")
	}
	if _, err := s.GetOrg(org); err != nil {
		return err
	}
	if role != identity.RoleOwner {
		if err := s.keepOwner(org, user); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(`INSERT INTO members(org,user_id,role,created_at) VALUES(?,?,?,?)
		ON CONFLICT(org,user_id) DO UPDATE SET role=excluded.role`, org, user, role, s.now().Unix())
	return err
}

func (s *Store) keepOwner(org, user string) error {
	var others int
	var isOwner bool
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM members WHERE org=? AND role='owner' AND user_id<>?`, org, user).Scan(&others); err != nil {
		return err
	}
	_ = s.db.QueryRow(`SELECT role='owner' FROM members WHERE org=? AND user_id=?`, org, user).Scan(&isOwner)
	if isOwner && others == 0 {
		return fmt.Errorf("org %s needs at least one owner", org)
	}
	return nil
}

// RemoveMember removes an account from an org, with its team memberships,
// grants and tokens.
func (s *Store) RemoveMember(org, user string) error {
	if err := s.keepOwner(org, user); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM project_grants WHERE org=? AND subject_kind='user' AND subject=?`, org, user); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM members WHERE org=? AND user_id=?`, org, user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("member", org+"/"+user)
	}
	return tx.Commit()
}

// ListMembers returns an org's members with their teams.
func (s *Store) ListMembers(org string) ([]Member, error) {
	rows, err := s.db.Query(`SELECT m.user_id,u.name,u.kind,m.role FROM members m JOIN users u ON u.id=m.user_id
		WHERE m.org=? ORDER BY m.user_id`, org)
	if err != nil {
		return nil, err
	}
	out := []Member{}
	for rows.Next() {
		m := Member{Org: org}
		if err := rows.Scan(&m.UserID, &m.Name, &m.Kind, &m.Role); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	rows.Close()
	for i := range out {
		if out[i].Teams, err = s.userTeams(org, out[i].UserID); err != nil {
			return nil, err
		}
	}
	return out, rows.Err()
}

func (s *Store) userTeams(org, user string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT team,role FROM team_members WHERE org=? AND user_id=?`, org, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var t, r string
		if err := rows.Scan(&t, &r); err != nil {
			return nil, err
		}
		out[t] = r
	}
	return out, rows.Err()
}

// ---- Teams ----

// Team is a group of members.
type Team struct {
	Org     string            `json:"org"`
	Slug    string            `json:"slug"`
	Name    string            `json:"name,omitempty"`
	Members map[string]string `json:"members"`
}

// CreateTeam adds a team.
func (s *Store) CreateTeam(org, slug, name string) error {
	if err := skills.ValidateSlug(slug); err != nil {
		return fmt.Errorf("team slug: %w", err)
	}
	_, err := s.db.Exec(`INSERT INTO teams(org,slug,name) VALUES(?,?,?)`, org, slug, name)
	return conflict(err, "team "+org+"/"+slug)
}

// SetTeamMember adds a member to a team or changes their team role.
func (s *Store) SetTeamMember(org, team, user, role string) error {
	if !identity.ValidTeamRole(role) {
		return fmt.Errorf("team role must be maintainer or member")
	}
	_, err := s.db.Exec(`INSERT INTO team_members(org,team,user_id,role) VALUES(?,?,?,?)
		ON CONFLICT(org,team,user_id) DO UPDATE SET role=excluded.role`, org, team, user, role)
	return conflict(err, "team member "+user+" (is the team created and the user a member of the org?)")
}

// RemoveTeamMember removes a member from a team.
func (s *Store) RemoveTeamMember(org, team, user string) error {
	res, err := s.db.Exec(`DELETE FROM team_members WHERE org=? AND team=? AND user_id=?`, org, team, user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("team member", team+"/"+user)
	}
	return nil
}

// ListTeams returns an org's teams with their members.
func (s *Store) ListTeams(org string) ([]Team, error) {
	rows, err := s.db.Query(`SELECT slug,name FROM teams WHERE org=? ORDER BY slug`, org)
	if err != nil {
		return nil, err
	}
	out := []Team{}
	for rows.Next() {
		t := Team{Org: org, Members: map[string]string{}}
		if err := rows.Scan(&t.Slug, &t.Name); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	rows.Close()
	for i := range out {
		mr, err := s.db.Query(`SELECT user_id,role FROM team_members WHERE org=? AND team=?`, org, out[i].Slug)
		if err != nil {
			return nil, err
		}
		for mr.Next() {
			var u, r string
			if err := mr.Scan(&u, &r); err != nil {
				mr.Close()
				return nil, err
			}
			out[i].Members[u] = r
		}
		mr.Close()
	}
	return out, nil
}

// ---- Projects ----

// Project is a unit of work inside an org: a product, client or repository set.
type Project struct {
	Org         string    `json:"org"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name,omitempty"`
	Description string    `json:"description,omitempty"`
	Visibility  string    `json:"visibility"`
	DefaultRole string    `json:"default_role"`
	Repos       []string  `json:"repos"`
	Grants      []Grant   `json:"grants,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Grant gives a user or a team a role in a project.
type Grant struct {
	Subject string `json:"subject"` // user:<id> or team:<slug>
	Role    string `json:"role"`
}

func checkProjectSettings(visibility, defaultRole string) error {
	if visibility != identity.VisibilityInternal && visibility != identity.VisibilityPrivate {
		return fmt.Errorf("visibility must be internal or private")
	}
	if !identity.ValidProjectRole(defaultRole) {
		return fmt.Errorf("default role must be reader, contributor or maintainer")
	}
	return nil
}

// CreateProject adds a project.
func (s *Store) CreateProject(p Project) (Project, error) {
	if err := skills.ValidateSlug(p.Slug); err != nil {
		return Project{}, fmt.Errorf("project slug: %w", err)
	}
	if p.Visibility == "" {
		p.Visibility = identity.VisibilityInternal
	}
	if p.DefaultRole == "" {
		p.DefaultRole = identity.ProjectContributor
	}
	if err := checkProjectSettings(p.Visibility, p.DefaultRole); err != nil {
		return Project{}, err
	}
	p.CreatedAt = s.now().UTC().Truncate(time.Second)
	_, err := s.db.Exec(`INSERT INTO projects(org,slug,name,description,visibility,default_role,created_at) VALUES(?,?,?,?,?,?,?)`,
		p.Org, p.Slug, p.Name, p.Description, p.Visibility, p.DefaultRole, p.CreatedAt.Unix())
	if err != nil {
		return Project{}, conflict(err, "project "+p.Org+"/"+p.Slug)
	}
	repos := p.Repos
	p.Repos = []string{}
	for _, r := range repos {
		if err := s.AddRepo(p.Org, p.Slug, r); err != nil {
			return Project{}, err
		}
		p.Repos = append(p.Repos, NormalizeRepo(r))
	}
	return p, nil
}

// UpdateProject changes a project's visibility and default role.
func (s *Store) UpdateProject(org, slug, visibility, defaultRole string) error {
	if err := checkProjectSettings(visibility, defaultRole); err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE projects SET visibility=?, default_role=? WHERE org=? AND slug=?`, visibility, defaultRole, org, slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("project", org+"/"+slug)
	}
	return nil
}

// GetProject loads a project with its repositories and grants.
func (s *Store) GetProject(org, slug string) (Project, error) {
	p := Project{Org: org, Repos: []string{}}
	var created int64
	err := s.db.QueryRow(`SELECT slug,name,description,visibility,default_role,created_at FROM projects WHERE org=? AND slug=?`, org, slug).
		Scan(&p.Slug, &p.Name, &p.Description, &p.Visibility, &p.DefaultRole, &created)
	if err != nil {
		return Project{}, exists(err, "project", org+"/"+slug)
	}
	p.CreatedAt = time.Unix(created, 0).UTC()
	rows, err := s.db.Query(`SELECT repo FROM project_repos WHERE org=? AND project=? ORDER BY repo`, org, slug)
	if err != nil {
		return Project{}, err
	}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			rows.Close()
			return Project{}, err
		}
		p.Repos = append(p.Repos, r)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT subject_kind,subject,role FROM project_grants WHERE org=? AND project=? ORDER BY subject_kind,subject`, org, slug)
	if err != nil {
		return Project{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, subj, role string
		if err := rows.Scan(&kind, &subj, &role); err != nil {
			return Project{}, err
		}
		p.Grants = append(p.Grants, Grant{Subject: kind + ":" + subj, Role: role})
	}
	return p, rows.Err()
}

// ListProjects returns an org's projects.
func (s *Store) ListProjects(org string) ([]Project, error) {
	rows, err := s.db.Query(`SELECT slug FROM projects WHERE org=? ORDER BY slug`, org)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			rows.Close()
			return nil, err
		}
		slugs = append(slugs, slug)
	}
	rows.Close()
	out := []Project{}
	for _, slug := range slugs {
		p, err := s.GetProject(org, slug)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// AddRepo links a repository URL to a project. A repository belongs to at
// most one project per org, so the project can be found from a git remote.
func (s *Store) AddRepo(org, project, repo string) error {
	n := NormalizeRepo(repo)
	if n == "" {
		return fmt.Errorf("invalid repository %q", repo)
	}
	_, err := s.db.Exec(`INSERT INTO project_repos(org,project,repo) VALUES(?,?,?)`, org, project, n)
	return conflict(err, "repository "+n+" (already linked, or the project does not exist)")
}

// RemoveRepo unlinks a repository from a project.
func (s *Store) RemoveRepo(org, project, repo string) error {
	res, err := s.db.Exec(`DELETE FROM project_repos WHERE org=? AND project=? AND repo=?`, org, project, NormalizeRepo(repo))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("repository", repo)
	}
	return nil
}

// ProjectByRepo finds the project a repository URL belongs to.
func (s *Store) ProjectByRepo(org, repo string) (string, error) {
	var slug string
	err := s.db.QueryRow(`SELECT project FROM project_repos WHERE org=? AND repo=?`, org, NormalizeRepo(repo)).Scan(&slug)
	return slug, exists(err, "repository", repo)
}

// NormalizeRepo reduces git remote URLs to host/path, so that
// "git@github.com:Acme/Site.git" and "https://github.com/acme/site" match.
func NormalizeRepo(raw string) string {
	r := strings.TrimSpace(raw)
	if r == "" {
		return ""
	}
	if !strings.Contains(r, "://") {
		// scp-like: user@host:path
		if at := strings.Index(r, "@"); at >= 0 {
			r = r[at+1:]
		}
		r = strings.Replace(r, ":", "/", 1)
	} else if u, err := url.Parse(r); err == nil {
		r = u.Hostname() + u.Path
	}
	r = strings.ToLower(strings.Trim(r, "/"))
	r = strings.TrimSuffix(r, ".git")
	if !strings.Contains(r, "/") {
		return ""
	}
	return r
}

func parseSubject(subject string) (kind, id string, err error) {
	kind, id, ok := strings.Cut(subject, ":")
	if !ok || (kind != "user" && kind != "team") || id == "" {
		return "", "", fmt.Errorf("subject must be user:<id> or team:<slug>, got %q", subject)
	}
	return kind, id, nil
}

// Grant gives a user or team a role in a project, replacing any previous grant.
func (s *Store) Grant(org, project, subject, role string) error {
	kind, id, err := parseSubject(subject)
	if err != nil {
		return err
	}
	if !identity.ValidProjectRole(role) {
		return fmt.Errorf("role must be reader, contributor or maintainer")
	}
	if _, err := s.GetProject(org, project); err != nil {
		return err
	}
	var n int
	if kind == "user" {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM members WHERE org=? AND user_id=?`, org, id).Scan(&n)
	} else {
		err = s.db.QueryRow(`SELECT COUNT(*) FROM teams WHERE org=? AND slug=?`, org, id).Scan(&n)
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound(kind, org+"/"+id)
	}
	_, err = s.db.Exec(`INSERT INTO project_grants(org,project,subject_kind,subject,role) VALUES(?,?,?,?,?)
		ON CONFLICT(org,project,subject_kind,subject) DO UPDATE SET role=excluded.role`, org, project, kind, id, role)
	return err
}

// Revoke removes a grant.
func (s *Store) Revoke(org, project, subject string) error {
	kind, id, err := parseSubject(subject)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM project_grants WHERE org=? AND project=? AND subject_kind=? AND subject=?`, org, project, kind, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("grant", subject)
	}
	return nil
}

// ---- Tokens ----

// Token is the stored part of a bearer token (never the token itself).
type Token struct {
	ID         string    `json:"id"`
	Org        string    `json:"org"`
	UserID     string    `json:"user"`
	Name       string    `json:"name,omitempty"`
	Scopes     []string  `json:"scopes"`
	Project    string    `json:"project,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitzero"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at,omitzero"`
	RevokedAt  time.Time `json:"revoked_at,omitzero"`
	// Kind is pat (issued with the CLI), access or refresh (issued by OAuth).
	Kind     string `json:"kind"`
	ClientID string `json:"client_id,omitempty"`
	Family   string `json:"-"`
	Resource string `json:"resource,omitempty"`
}

// Token kinds.
const (
	KindPAT     = "pat"
	KindAccess  = "access"
	KindRefresh = "refresh"
)

// TokenRequest describes a token to create.
type TokenRequest struct {
	Org, UserID, Name string
	Scopes            []string // DefaultScopes when empty
	Project           string   // optional pin
	TTL               time.Duration
}

// CreateToken issues a token for a member and returns it in clear text once.
func (s *Store) CreateToken(req TokenRequest) (string, Token, error) {
	scopes := req.Scopes
	if len(scopes) == 0 {
		scopes = identity.DefaultScopes
	}
	if err := s.checkGrant(req.Org, req.UserID, scopes, req.Project); err != nil {
		return "", Token{}, err
	}
	plain, err := identity.NewToken()
	if err != nil {
		return "", Token{}, err
	}
	now := s.now().UTC().Truncate(time.Second)
	t := Token{
		ID: "tok_" + identity.HashToken(plain)[:12], Org: req.Org, UserID: req.UserID, Name: req.Name,
		Scopes: slices.Clone(scopes), Project: req.Project, CreatedAt: now,
	}
	if req.TTL > 0 {
		t.ExpiresAt = now.Add(req.TTL)
	}
	_, err = s.db.Exec(`INSERT INTO tokens(id,hash,org,user_id,name,scopes,project,expires_at,created_at,kind) VALUES(?,?,?,?,?,?,?,?,?,'pat')`,
		t.ID, identity.HashToken(plain), t.Org, t.UserID, t.Name, strings.Join(t.Scopes, " "), t.Project, unix(t.ExpiresAt), now.Unix())
	if err != nil {
		return "", Token{}, err
	}
	return plain, t, nil
}

// checkGrant verifies that an account may hold scopes (and a project pin) in an org.
func (s *Store) checkGrant(org, user string, scopes []string, project string) error {
	for _, sc := range scopes {
		if !identity.ValidScope(sc) {
			return fmt.Errorf("unknown scope %q (valid: %s)", sc, strings.Join(identity.AllScopes, ", "))
		}
	}
	u, err := s.GetUser(user)
	if err != nil {
		return err
	}
	if u.Disabled {
		return fmt.Errorf("user %s is disabled", u.ID)
	}
	var role string
	if err := s.db.QueryRow(`SELECT role FROM members WHERE org=? AND user_id=?`, org, user).Scan(&role); err != nil {
		return exists(err, "member", org+"/"+user)
	}
	if slices.Contains(scopes, identity.ScopeAdmin) && role != identity.RoleOwner && role != identity.RoleAdmin {
		return errors.New("only owners and admins can hold the admin scope")
	}
	if project != "" {
		p, err := s.Principal(org, user)
		if err != nil {
			return err
		}
		if p.ProjectRole(project) == "" {
			return fmt.Errorf("%s has no access to project %s", user, project)
		}
	}
	return nil
}

const tokenCols = `id,org,user_id,name,scopes,project,expires_at,created_at,last_used_at,revoked_at,kind,client_id,family,resource`

func scanToken(sc interface{ Scan(...any) error }) (Token, error) {
	var t Token
	var scopes string
	var created int64
	var exp, used, revoked sql.NullInt64
	if err := sc.Scan(&t.ID, &t.Org, &t.UserID, &t.Name, &scopes, &t.Project, &exp, &created, &used, &revoked,
		&t.Kind, &t.ClientID, &t.Family, &t.Resource); err != nil {
		return Token{}, err
	}
	t.Scopes = strings.Fields(scopes)
	t.ExpiresAt, t.LastUsedAt, t.RevokedAt = fromUnix(exp), fromUnix(used), fromUnix(revoked)
	t.CreatedAt = time.Unix(created, 0).UTC()
	return t, nil
}

// ListTokens returns an org's tokens, optionally only one user's.
func (s *Store) ListTokens(org, user string) ([]Token, error) {
	rows, err := s.db.Query(`SELECT `+tokenCols+` FROM tokens WHERE org=? AND (?='' OR user_id=?) ORDER BY created_at`, org, user, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken revokes a token by id.
// A token issued by OAuth takes its whole sign-in (its family) with it.
func (s *Store) RevokeToken(id string) error {
	var family sql.NullString
	_ = s.db.QueryRow(`SELECT family FROM tokens WHERE id=?`, id).Scan(&family)
	res, err := s.db.Exec(`UPDATE tokens SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, s.now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("active token", id)
	}
	return s.revokeFamily(family.String)
}

// ResolveToken implements identity.Resolver.
func (s *Store) ResolveToken(ctx context.Context, hash string) (identity.Principal, error) {
	t, err := scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM tokens WHERE hash=?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return identity.Principal{}, identity.ErrUnknownToken
	}
	if err != nil {
		return identity.Principal{}, err
	}
	now := s.now()
	if t.Kind == KindRefresh || !t.RevokedAt.IsZero() || (!t.ExpiresAt.IsZero() && now.After(t.ExpiresAt)) {
		return identity.Principal{}, identity.ErrUnknownToken
	}
	if s.Resource != "" && t.Resource != "" && t.Resource != s.Resource {
		// Issued for another resource (RFC 8707): never accept it here.
		return identity.Principal{}, identity.ErrUnknownToken
	}
	p, err := s.Principal(t.Org, t.UserID)
	if errors.Is(err, ErrNotFound) {
		return identity.Principal{}, identity.ErrUnknownToken
	}
	if err != nil {
		return identity.Principal{}, err
	}
	p.Scopes, p.TokenID, p.Expires = t.Scopes, t.ID, t.ExpiresAt
	if t.Project != "" {
		role := p.Projects[t.Project]
		p.PinnedProject = t.Project
		p.Projects = map[string]string{}
		if role != "" {
			p.Projects[t.Project] = role
		}
	}
	if t.LastUsedAt.IsZero() || now.Sub(t.LastUsedAt) > time.Minute {
		_, _ = s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at=? WHERE id=?`, now.Unix(), t.ID)
	}
	return p, nil
}

// Principal computes an account's effective access in an org (without token scopes).
func (s *Store) Principal(org, user string) (identity.Principal, error) {
	u, err := s.GetUser(user)
	if err != nil {
		return identity.Principal{}, err
	}
	if u.Disabled {
		return identity.Principal{}, notFound("active user", user)
	}
	var role string
	if err := s.db.QueryRow(`SELECT role FROM members WHERE org=? AND user_id=?`, org, user).Scan(&role); err != nil {
		return identity.Principal{}, exists(err, "member", org+"/"+user)
	}
	teams, err := s.userTeams(org, user)
	if err != nil {
		return identity.Principal{}, err
	}
	acc := identity.Access{OrgRole: role, Teams: teams}
	rows, err := s.db.Query(`SELECT slug,visibility,default_role FROM projects WHERE org=?`, org)
	if err != nil {
		return identity.Principal{}, err
	}
	idx := map[string]int{}
	for rows.Next() {
		var pa identity.ProjectAccess
		if err := rows.Scan(&pa.Slug, &pa.Visibility, &pa.DefaultRole); err != nil {
			rows.Close()
			return identity.Principal{}, err
		}
		pa.TeamGrants = map[string]string{}
		idx[pa.Slug] = len(acc.Projects)
		acc.Projects = append(acc.Projects, pa)
	}
	rows.Close()
	grows, err := s.db.Query(`SELECT project,subject_kind,subject,role FROM project_grants WHERE org=?`, org)
	if err != nil {
		return identity.Principal{}, err
	}
	defer grows.Close()
	for grows.Next() {
		var project, kind, subj, r string
		if err := grows.Scan(&project, &kind, &subj, &r); err != nil {
			return identity.Principal{}, err
		}
		i, ok := idx[project]
		if !ok {
			continue
		}
		if kind == "user" && subj == user {
			acc.Projects[i].UserGrant = r
		} else if kind == "team" {
			acc.Projects[i].TeamGrants[subj] = r
		}
	}
	return identity.Principal{
		Org: org, UserID: u.ID, Name: u.Name, Kind: u.Kind, OrgRole: role, Superadmin: u.Superadmin,
		Teams: teams, Projects: acc.ProjectRoles(),
	}, grows.Err()
}

// Snapshot writes a consistent copy of the database to path (which must
// not exist), while the server keeps running.
func (s *Store) Snapshot(path string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, path)
	return err
}

// SchemaVersion is the migration level of the database.
func (s *Store) SchemaVersion() (int, error) {
	var v int
	err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v)
	return v, err
}

// LatestSchema is the migration level this build creates.
func LatestSchema() int { return len(migrations) }
