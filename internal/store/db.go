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
)

// db wraps *sql.DB so queries can be written with ? placeholders, which
// are rewritten to Postgres' $1, $2, ...
type db struct{ *sql.DB }

func (d db) Exec(q string, args ...any) (sql.Result, error) { return d.DB.Exec(rebind(q), args...) }
func (d db) Query(q string, args ...any) (*sql.Rows, error) { return d.DB.Query(rebind(q), args...) }
func (d db) QueryRow(q string, args ...any) *sql.Row        { return d.DB.QueryRow(rebind(q), args...) }
func (d db) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(ctx, rebind(q), args...)
}
func (d db) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(ctx, rebind(q), args...)
}

func (d db) Begin() (tx, error) {
	t, err := d.DB.Begin()
	return tx{t}, err
}

type tx struct{ *sql.Tx }

func (t tx) Exec(q string, args ...any) (sql.Result, error) { return t.Tx.Exec(rebind(q), args...) }
func (t tx) Query(q string, args ...any) (*sql.Rows, error) { return t.Tx.Query(rebind(q), args...) }
func (t tx) QueryRow(q string, args ...any) *sql.Row        { return t.Tx.QueryRow(rebind(q), args...) }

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
// schema.
func Open(url string) (*Store, error) {
	if url == "" {
		return nil, errors.New("no database: set database_url in the config or FIREGUILD_DATABASE_URL")
	}
	sqldb, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	sqldb.SetMaxOpenConns(20)
	sqldb.SetConnMaxIdleTime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := sqldb.PingContext(ctx); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	d := db{sqldb}
	if err := migrate(d); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: d, now: time.Now}, nil
}

// migrationLock serializes migrations when several servers start at once.
const migrationLock = 7350118204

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
