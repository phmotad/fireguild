package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/stdlib"

	"github.com/phmotad/fireguild/internal/tenant"
)

// AppRole is the role the hub's queries run as when it connects as a role
// that bypasses row-level security (a superuser, as in the compose file):
// it has no BYPASSRLS, so the policies hold (docs/spec/10, D16).
const AppRole = "fireguild_app"

// orgSetting is the Postgres setting the policies read.
const orgSetting = "fireguild.org"

// rlsTables enables row-level security on every table with an org column,
// with one policy: a row is visible, and may be written, only when its org
// is the transaction's (or the scope is "*", for the paths that cross
// organizations). FORCE makes it hold for the tables' owner too.
const rlsTables = `
DO $$
DECLARE t text;
BEGIN
	FOR t IN SELECT c.table_name FROM information_schema.columns c
		JOIN information_schema.tables x ON x.table_schema = c.table_schema AND x.table_name = c.table_name
		WHERE c.table_schema = current_schema() AND c.column_name = 'org' AND x.table_type = 'BASE TABLE'
	LOOP
		EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
		EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
		EXECUTE format('DROP POLICY IF EXISTS org_isolation ON %I', t);
		EXECUTE format($p$CREATE POLICY org_isolation ON %I
			USING (org = current_setting('fireguild.org', true) OR current_setting('fireguild.org', true) = '*')
			WITH CHECK (org = current_setting('fireguild.org', true) OR current_setting('fireguild.org', true) = '*')$p$, t);
	END LOOP;
END $$;
`

// appRole makes sure the hub's queries are subject to row-level security.
// Connected as a superuser, it creates AppRole, grants it the tables and
// returns its name, to be taken on every connection. Connected as an
// ordinary owner, the forced policies already hold: it returns "". A role
// with BYPASSRLS that is no superuser cannot switch: an error.
func appRole(d *sql.DB) (string, error) {
	var super, bypass bool
	if err := d.QueryRow(`SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&super, &bypass); err != nil {
		return "", err
	}
	if !super && !bypass {
		return "", nil
	}
	if !super {
		return "", errors.New("the database role has BYPASSRLS: connect as a role without it, or as a superuser, so row-level security holds")
	}
	// Roles belong to the cluster: other databases may create it at the
	// same moment.
	if _, err := d.Exec(`DO $$ BEGIN
		IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '` + AppRole + `') THEN
			CREATE ROLE ` + AppRole + ` NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
		END IF;
	EXCEPTION WHEN duplicate_object OR unique_violation THEN NULL;
	END $$`); err != nil {
		return "", fmt.Errorf("create role %s: %w", AppRole, err)
	}
	for _, q := range []string{
		`GRANT USAGE ON SCHEMA public TO ` + AppRole,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ` + AppRole,
		`GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO ` + AppRole,
	} {
		if _, err := d.Exec(q); err != nil {
			return "", fmt.Errorf("grant %s: %w", AppRole, err)
		}
	}
	return AppRole, nil
}

// connector opens connections that take role and tell Postgres, before
// each statement, the organization its context is scoped to.
type connector struct {
	driver.Connector
	role string
}

func newConnector(url, role string) (*connector, error) {
	inner, err := stdlib.GetDefaultDriver().(driver.DriverContext).OpenConnector(url)
	if err != nil {
		return nil, err
	}
	return &connector{Connector: inner, role: role}, nil
}

func (c *connector) Connect(ctx context.Context) (driver.Conn, error) {
	dc, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	sc, ok := dc.(*stdlib.Conn)
	if !ok {
		dc.Close()
		return nil, fmt.Errorf("unexpected driver connection %T", dc)
	}
	if c.role != "" {
		if _, err := sc.Conn().Exec(ctx, `SET ROLE `+c.role); err != nil {
			sc.Close()
			return nil, err
		}
	}
	return &conn{Conn: sc}, nil
}

// conn remembers the scope it last told Postgres, so a statement costs an
// extra round trip only when its organization differs from the previous
// one's on the same connection.
type conn struct {
	*stdlib.Conn
	known bool
	org   string
}

func (c *conn) scope(ctx context.Context) error {
	want := tenant.Of(ctx)
	if c.known && c.org == want {
		return nil
	}
	if _, err := c.Conn.Conn().Exec(ctx, `SELECT set_config('`+orgSetting+`', $1, false)`, want); err != nil {
		c.known = false
		return err
	}
	c.known, c.org = true, want
	return nil
}

func (c *conn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.scope(ctx); err != nil {
		return nil, err
	}
	return c.Conn.ExecContext(ctx, q, args)
}

func (c *conn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.scope(ctx); err != nil {
		return nil, err
	}
	return c.Conn.QueryContext(ctx, q, args)
}

func (c *conn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	if err := c.scope(ctx); err != nil {
		return nil, err
	}
	return c.Conn.PrepareContext(ctx, q)
}

func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	t, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &txn{Tx: t, c: c}, nil
}

// txn forgets the scope when a transaction does not commit: the setting
// made inside it is undone.
type txn struct {
	driver.Tx
	c *conn
}

func (t *txn) Commit() error {
	err := t.Tx.Commit()
	if err != nil {
		t.c.known = false
	}
	return err
}

func (t *txn) Rollback() error {
	t.c.known = false
	return t.Tx.Rollback()
}
