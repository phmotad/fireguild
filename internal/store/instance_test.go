package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func TestOneInstancePerDatabase(t *testing.T) {
	url := pgtest.URL(t)
	first, err := lockInstance(url, 50*time.Millisecond)
	must(t, err)
	if _, err := LockInstance(url); !errors.Is(err, ErrInstanceRunning) {
		t.Fatalf("a second server on the same database must refuse: %v", err)
	}
	elsewhere, err := LockInstance(pgtest.URL(t))
	must(t, err)
	must(t, elsewhere.Close())

	admin, err := sql.Open("pgx", url)
	must(t, err)
	defer admin.Close()
	kill := func() {
		_, err := admin.Exec(`SELECT pg_terminate_backend(pid) FROM pg_locks WHERE ` + lockRow)
		must(t, err)
	}
	held := func() bool {
		var n int
		must(t, admin.QueryRow(`SELECT count(*) FROM pg_locks WHERE `+lockRow+` AND granted`).Scan(&n))
		return n == 1
	}

	// Its connection drops and nobody else is there: it is taken back.
	kill()
	deadline := time.Now().Add(5 * time.Second)
	for !held() {
		if time.Now().After(deadline) {
			t.Fatal("the lock was not taken back")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-first.Lost():
		t.Fatalf("nobody else took it: %v", err)
	default:
	}
	must(t, first.Close())
	// Released at once, or as soon as Postgres ends the session.
	for deadline := time.Now().Add(3 * time.Second); held(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("closing releases it")
		}
	}

	// It drops and another server takes it first: the first one is told.
	slow, err := lockInstance(url, 300*time.Millisecond)
	must(t, err)
	defer slow.Close()
	kill()
	var second *InstanceLock
	for deadline = time.Now().Add(5 * time.Second); second == nil; {
		if second, err = LockInstance(url); err != nil && !errors.Is(err, ErrInstanceRunning) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("the second server never got the lock")
		}
	}
	defer second.Close()
	select {
	case err := <-slow.Lost():
		if !errors.Is(err, ErrInstanceRunning) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first server is not told it lost the database")
	}
}

func TestPending(t *testing.T) {
	url := pgtest.URL(t)
	cur, pending, err := Pending(url)
	must(t, err)
	if cur != 0 || len(pending) != LatestSchema() {
		t.Fatalf("a new database: %d %d", cur, len(pending))
	}
	s, err := Open(url)
	must(t, err)
	defer s.Close()
	if cur, pending, err = Pending(url); err != nil || cur != LatestSchema() || len(pending) != 0 {
		t.Fatalf("up to date: %d %v %v", cur, pending, err)
	}
	_, err = s.owner.Exec(`UPDATE fireguild_schema SET version = $1`, LatestSchema()-1)
	must(t, err)
	_, pending, err = Pending(url)
	must(t, err)
	if len(pending) != 1 || pending[0].Number != LatestSchema() || len(pending[0].Changes) == 0 {
		t.Fatalf("one behind: %+v", pending)
	}
	_, err = s.owner.Exec(`UPDATE fireguild_schema SET version = $1`, LatestSchema()+1)
	must(t, err)
	if _, _, err := Pending(url); err == nil {
		t.Fatal("a newer database is refused")
	}
}
