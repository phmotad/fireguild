package backup

import (
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func TestBeforeMigrate(t *testing.T) {
	usePgTools(t)
	cfg := config.Default(t.TempDir())
	cfg.DatabaseURL = pgtest.URL(t)

	// A new database needs no backup.
	if up, err := BeforeMigrate(cfg, "test"); err != nil || up != nil {
		t.Fatalf("new database: %+v %v", up, err)
	}
	st, err := store.Open(cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(store.User{ID: "paulo", Superadmin: true}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if up, err := BeforeMigrate(cfg, "test"); err != nil || up != nil {
		t.Fatalf("up to date: %+v %v", up, err)
	}

	// The database is one schema behind this build.
	admin, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	if _, err := admin.Exec(`ALTER TABLE users DROP COLUMN prefs; UPDATE fireguild_schema SET version = version - 1`); err != nil {
		t.Fatal(err)
	}
	up, err := BeforeMigrate(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	if up == nil || !up.Restored || up.From != store.LatestSchema()-1 || up.To != store.LatestSchema() {
		t.Fatalf("upgrade: %+v", up)
	}
	if fi, err := os.Stat(up.Path); err != nil || fi.Size() == 0 || !strings.Contains(up.Path, "backups") {
		t.Fatalf("backup file: %v", err)
	}
	// The scratch copy is gone, and the database itself was not touched.
	var scratch, version int
	if err := admin.QueryRow(`SELECT count(*) FROM pg_database WHERE datname LIKE '%\_fgcheck\_%'`).Scan(&scratch); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(`SELECT version FROM fireguild_schema`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if scratch != 0 || version != store.LatestSchema()-1 {
		t.Fatalf("scratch databases left: %d, schema %d", scratch, version)
	}

	// A role that may not create databases: the archive is read, not restored.
	u, _ := url.Parse(cfg.DatabaseURL)
	role := "fgt_nocreate_" + strings.TrimPrefix(u.Path, "/fgt_")
	if _, err := admin.Exec(`CREATE ROLE ` + role + ` LOGIN PASSWORD 'x' NOCREATEDB`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(`DROP ROLE IF EXISTS ` + role) })
	u.User = url.UserPassword(role, "x")
	restored, note, err := Verify(up.Path, u.String())
	if err != nil || restored || !strings.Contains(note, "not restored") {
		t.Fatalf("without CREATEDB: %v %v %q", restored, err, note)
	}

	// A broken archive fails the check.
	bad := up.Path + ".bad"
	if err := os.WriteFile(bad, []byte("not a backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Verify(bad, cfg.DatabaseURL); err == nil {
		t.Fatal("a broken archive passes the check")
	}
}
