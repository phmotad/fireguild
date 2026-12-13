package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver

	"github.com/phmotad/fireguild/internal/tenant"
)

// db wraps *sql.DB so queries can be written with ? placeholders, which
// are rewritten to Postgres' $1, $2, ... Its context says which
// organization the queries are scoped to (package tenant): s.in(org) for
// one, s.all(reason) for every one, s.db for tables without an org.
type db struct {
	*sql.DB
	ctx context.Context
}

func (d db) c() context.Context {
	if d.ctx == nil {
		return context.Background()
	}
	return d.ctx
}

func (d db) Exec(q string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(d.c(), rebind(q), args...)
}
func (d db) Query(q string, args ...any) (*sql.Rows, error) {
	return d.DB.QueryContext(d.c(), rebind(q), args...)
}
func (d db) QueryRow(q string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(d.c(), rebind(q), args...)
}
func (d db) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(d.scoped(ctx), rebind(q), args...)
}
func (d db) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return d.DB.QueryContext(d.scoped(ctx), rebind(q), args...)
}
func (d db) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(d.scoped(ctx), rebind(q), args...)
}

// scoped keeps ctx's deadline, with d's scope unless ctx has one.
func (d db) scoped(ctx context.Context) context.Context {
	if tenant.Of(ctx) == "" && d.ctx != nil {
		if sc := tenant.Of(d.ctx); sc != "" {
			return tenant.Org(ctx, sc)
		}
	}
	return ctx
}

func (d db) Begin() (tx, error) {
	t, err := d.DB.BeginTx(d.c(), nil)
	return tx{t, d.c()}, err
}

type tx struct {
	*sql.Tx
	ctx context.Context
}

func (t tx) Exec(q string, args ...any) (sql.Result, error) {
	return t.Tx.ExecContext(t.ctx, rebind(q), args...)
}
func (t tx) Query(q string, args ...any) (*sql.Rows, error) {
	return t.Tx.QueryContext(t.ctx, rebind(q), args...)
}
func (t tx) QueryRow(q string, args ...any) *sql.Row {
	return t.Tx.QueryRowContext(t.ctx, rebind(q), args...)
}

// in scopes the store's queries to org.
func (s *Store) in(org string) db {
	return db{s.db.DB, tenant.Org(context.Background(), org)}
}

// all lets the store's queries see every organization, for why.
func (s *Store) all(why tenant.Reason) db {
	return db{s.db.DB, tenant.All(context.Background(), why)}
}

// rebind turns ? placeholders into $n, leaving quoted text alone.
func rebind(q string) string {
	if !strings.Contains(q, "?") {
		return q
	}
	var b strings.Builder
	b.Grow(len(q) + 8)
	n, quoted := 0, false
	for i := 0; i < len(q); i++ {
		c := q[i]
		switch {
		case c == '\'':
			quoted = !quoted
			b.WriteByte(c)
		case c == '?' && !quoted:
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// Open connects to Postgres (a postgres:// URL), creating or migrating the
// schema. Queries then run under row-level security (rls.go).
func Open(url string) (*Store, error) {
	if url == "" {
		return nil, errors.New("no database: set database_url in the config or FIREGUILD_DATABASE_URL")
	}
	owner, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	owner.SetMaxOpenConns(2)
	owner.SetConnMaxIdleTime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := owner.PingContext(ctx); err != nil {
		owner.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := migrate(db{DB: owner}); err != nil {
		owner.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	role, err := appRole(owner)
	if err != nil {
		owner.Close()
		return nil, err
	}
	cn, err := newConnector(url, role)
	if err != nil {
		owner.Close()
		return nil, err
	}
	sqldb := sql.OpenDB(cn)
	sqldb.SetMaxOpenConns(20)
	sqldb.SetConnMaxIdleTime(5 * time.Minute)
	return &Store{db: db{DB: sqldb}, owner: owner, role: role, now: time.Now}, nil
}

// RowSecurity says how the hub's queries are held to their organization,
// for the startup log.
func (s *Store) RowSecurity() string {
	if s.role != "" {
		return "row-level security on: queries run as role " + s.role
	}
	return "row-level security on: forced on the tables' owner"
}

// DDL runs a schema statement (an index created on demand) as the owner of
// the tables, which the hub's role is not.
func (s *Store) DDL(ctx context.Context, q string) error {
	_, err := s.owner.ExecContext(ctx, q)
	return err
}

// migrationLock serializes migrations when several servers start at once.
const migrationLock int64 = 7350118204

func migrate(d db) error {
	t, err := d.Begin()
	if err != nil {
		return err
	}
	defer t.Rollback()
	if _, err := t.Exec(`SELECT pg_advisory_xact_lock(?)`, migrationLock); err != nil {
		return err
	}
	if _, err := t.Exec(`CREATE TABLE IF NOT EXISTS fireguild_schema (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	version := 0
	if err := t.QueryRow(`SELECT version FROM fireguild_schema`).Scan(&version); errors.Is(err, sql.ErrNoRows) {
		if _, err := t.Exec(`INSERT INTO fireguild_schema(version) VALUES(0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("the database is at schema %d, newer than this build (%d): upgrade FireGuild", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		if _, err := t.Exec(migrations[i]); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	if _, err := t.Exec(`UPDATE fireguild_schema SET version=?`, len(migrations)); err != nil {
		return err
	}
	// Every run: a table a migration added gets its policy too.
	if _, err := t.Exec(rlsTables); err != nil {
		return fmt.Errorf("row-level security: %w", err)
	}
	return t.Commit()
}

// SchemaVersion is the migration level of the database.
func (s *Store) SchemaVersion() (int, error) {
	var v int
	err := s.db.QueryRow(`SELECT version FROM fireguild_schema`).Scan(&v)
	return v, err
}

// LatestSchema is the migration level this build creates.
func LatestSchema() int { return len(migrations) }

// Postgres error codes the store translates.
const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
)

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// IsEmpty reports whether the database at url holds no tables yet, so a
// backup can be restored into it.
func IsEmpty(url string) (bool, error) {
	sqldb, err := sql.Open("pgx", url)
	if err != nil {
		return false, err
	}
	defer sqldb.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var n int
	err = sqldb.QueryRowContext(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog','information_schema')`).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("database: %w", err)
	}
	return n == 0, nil
}

// DB is the connection pool, for packages that keep their own tables (the
// memory). Their queries use $n placeholders.
func (s *Store) DB() *sql.DB { return s.db.DB }
