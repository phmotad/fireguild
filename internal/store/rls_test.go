package store

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/store/pgtest"
	"github.com/phmotad/fireguild/internal/tenant"
)

func orgsOf(t *testing.T, ctx context.Context, s *Store) string {
	t.Helper()
	rows, err := s.DB().QueryContext(ctx, `SELECT DISTINCT org FROM projects ORDER BY org`)
	must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var o string
		must(t, rows.Scan(&o))
		out = append(out, o)
	}
	must(t, rows.Err())
	return strings.Join(out, ",")
}

func TestRowLevelSecurity(t *testing.T) {
	s := seed(t)
	_, err := s.CreateOrg(Org{Slug: "other"}, "root")
	must(t, err)
	_, err = s.CreateProject(Project{Org: "other", Slug: "theirs"})
	must(t, err)
	bg := context.Background()

	// The hub's queries cannot bypass the policies.
	var bypass bool
	must(t, s.DB().QueryRow(`SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass))
	if bypass {
		t.Fatal("the hub queries as a role that bypasses row-level security")
	}

	// Every table with an org column is held to it, owner included.
	rows, err := s.DB().Query(`SELECT c.relname FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = 'org'
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind = 'r' AND NOT (c.relrowsecurity AND c.relforcerowsecurity)`)
	must(t, err)
	for rows.Next() {
		var name string
		must(t, rows.Scan(&name))
		t.Errorf("table %s has an org column but no forced row-level security", name)
	}
	rows.Close()

	// A query without an org filter sees only its scope.
	if got := orgsOf(t, tenant.Org(bg, "acme"), s); got != "acme" {
		t.Fatalf("scoped to acme, saw %q", got)
	}
	if got := orgsOf(t, bg, s); got != "" {
		t.Fatalf("without a scope, saw %q", got)
	}
	if got := orgsOf(t, tenant.All(bg, tenant.Admin), s); got != "acme,other" {
		t.Fatalf("crossing organizations, saw %q", got)
	}
	// Nor can it write into another organization.
	_, err = s.DB().ExecContext(tenant.Org(bg, "acme"), `INSERT INTO projects(org, slug, visibility, default_role, created_at) VALUES('other', 'sneaky', 'internal', 'reader', 0)`)
	if err == nil || !strings.Contains(err.Error(), "row-level security") {
		t.Fatalf("a write into another organization must be refused, got %v", err)
	}
	_, err = s.DB().ExecContext(tenant.Org(bg, "acme"), `UPDATE projects SET default_role = 'maintainer' WHERE org = 'other'`)
	must(t, err)
	if p, _ := s.GetProject("other", "theirs"); p.DefaultRole == "maintainer" {
		t.Fatal("an update reached another organization")
	}
}

// One connection serves several organizations in turn, and a rolled back
// transaction undoes the scope it set.
func TestScopeOnOneConnection(t *testing.T) {
	s := seed(t)
	_, err := s.CreateOrg(Org{Slug: "other"}, "root")
	must(t, err)
	_, err = s.CreateProject(Project{Org: "other", Slug: "theirs"})
	must(t, err)
	s.DB().SetMaxOpenConns(1)
	bg := context.Background()
	acme, other := tenant.Org(bg, "acme"), tenant.Org(bg, "other")
	for i := 0; i < 3; i++ {
		if orgsOf(t, acme, s) != "acme" || orgsOf(t, other, s) != "other" {
			t.Fatal("the scope did not follow the context")
		}
	}
	orgsOf(t, acme, s)
	tx, err := s.DB().BeginTx(other, nil)
	must(t, err)
	var n int
	must(t, tx.QueryRowContext(other, `SELECT count(*) FROM projects`).Scan(&n))
	must(t, tx.Rollback())
	if got := orgsOf(t, other, s); got != "other" {
		t.Fatalf("after a rollback, scoped to other, saw %q", got)
	}
}

// A hub that connects as the tables' owner, no superuser (a managed
// Postgres), is held by the forced policies.
func TestOwnerRole(t *testing.T) {
	base := pgtest.URL(t) // a fresh database, created by the superuser
	u, err := url.Parse(base)
	must(t, err)
	super, err := sql.Open("pgx", base)
	must(t, err)
	role := "fgt_owner_" + strings.TrimPrefix(u.Path, "/fgt_")
	for _, q := range []string{
		`CREATE ROLE ` + role + ` LOGIN PASSWORD 'owner' NOSUPERUSER NOBYPASSRLS`,
		`CREATE EXTENSION IF NOT EXISTS vector`,
		`GRANT ALL ON SCHEMA public TO ` + role,
		`ALTER DATABASE ` + strings.TrimPrefix(u.Path, "/") + ` OWNER TO ` + role,
	} {
		_, err := super.Exec(q)
		must(t, err)
	}
	t.Cleanup(func() {
		// This runs before pgtest drops the database: hand it back, drop
		// what the role owns there, then the role.
		_, _ = super.Exec(`ALTER DATABASE ` + strings.TrimPrefix(u.Path, "/") + ` OWNER TO CURRENT_USER`)
		_, _ = super.Exec(`DROP OWNED BY ` + role + ` CASCADE`)
		if _, err := super.Exec(`DROP ROLE IF EXISTS ` + role); err != nil {
			t.Logf("drop role: %v", err)
		}
		super.Close()
	})
	u.User = url.UserPassword(role, "owner")
	s, err := Open(u.String())
	must(t, err)
	defer s.Close()
	if !strings.Contains(s.RowSecurity(), "forced") {
		t.Fatalf("an owner that is no superuser keeps its role: %s", s.RowSecurity())
	}
	_, err = s.CreateUser(User{ID: "root"})
	must(t, err)
	for _, o := range []string{"acme", "other"} {
		_, err = s.CreateOrg(Org{Slug: o}, "root")
		must(t, err)
		_, err = s.CreateProject(Project{Org: o, Slug: "p"})
		must(t, err)
	}
	if got := orgsOf(t, tenant.Org(context.Background(), "acme"), s); got != "acme" {
		t.Fatalf("the owner, scoped to acme, saw %q", got)
	}
}
