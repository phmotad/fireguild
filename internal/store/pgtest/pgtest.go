// Package pgtest gives each test a fresh, empty Postgres database.
//
// Tests need FIREGUILD_TEST_DATABASE_URL to point at a Postgres server where
// that user may create databases, for example
//
//	docker run -d --name fireguild-pg -p 127.0.0.1:55432:5432 \
//	  -e POSTGRES_USER=fireguild -e POSTGRES_PASSWORD=fireguild pgvector/pgvector:pg17
//	FIREGUILD_TEST_DATABASE_URL=postgres://fireguild:fireguild@127.0.0.1:55432/fireguild?sslmode=disable
//
// Without it the tests that need a database are skipped.
package pgtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
)

// Env names the variable holding the server URL.
const Env = "FIREGUILD_TEST_DATABASE_URL"

// URL creates a database for this test, drops it when the test ends and
// returns its URL.
func URL(t testing.TB) string {
	t.Helper()
	base := os.Getenv(Env)
	if base == "" {
		t.Skip("set " + Env + " to run tests that need Postgres")
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("%s: %v", Env, err)
	}
	b := make([]byte, 6)
	rand.Read(b)
	name := "fgt_" + hex.EncodeToString(b)

	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
		admin.Close()
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.ExecContext(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`); err != nil {
			t.Logf("drop test database %s: %v", name, err)
		}
		admin.Close()
	})
	u.Path = "/" + name
	return u.String()
}
