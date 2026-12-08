package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func TestMigrateCommand(t *testing.T) {
	dir := t.TempDir()
	db := pgtest.URL(t)
	cfg := filepath.Join(dir, "fireguild.yaml")
	if err := os.WriteFile(cfg, []byte("data_dir: "+filepath.ToSlash(filepath.Join(dir, "data"))+"\ndatabase_url: "+db+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(append(args, "-config", cfg), &out)
		return out.String(), err
	}
	if out, err := cli("migrate", "-check"); err != nil || !strings.Contains(out, "is new") {
		t.Fatalf("new: %v %s", err, out)
	}
	if out, err := cli("migrate", "-skip-backup"); err != nil || !strings.Contains(out, "schema") {
		t.Fatalf("migrate: %v %s", err, out)
	}
	if out, err := cli("migrate", "-check"); err != nil || !strings.Contains(out, "nothing to migrate") {
		t.Fatalf("up to date: %v %s", err, out)
	}

	admin, err := sql.Open("pgx", db)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(`DROP TABLE login_failures; UPDATE fireguild_schema SET version = version - 1`); err != nil {
		t.Fatal(err)
	}
	out, err := cli("migrate", "-check")
	if err != nil || !strings.Contains(out, "CREATE TABLE login_failures") {
		t.Fatalf("one behind: %v %s", err, out)
	}

	// A server holds the database: migrate waits for it to stop.
	lock, err := store.LockInstance(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli("migrate", "-skip-backup"); err == nil || !strings.Contains(err.Error(), "another FireGuild server") {
		t.Fatalf("migrate under a running server: %v", err)
	}
	lock.Close()
	if out, err := cli("migrate", "-skip-backup"); err != nil || !strings.Contains(out, "without a backup") {
		t.Fatalf("migrate: %v %s", err, out)
	}
	if out, _ := cli("migrate", "-check"); !strings.Contains(out, "nothing to migrate") {
		t.Fatalf("after: %s", out)
	}
}
