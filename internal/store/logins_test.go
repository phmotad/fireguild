package store

import (
	"testing"
	"time"
)

func TestLoginFailures(t *testing.T) {
	s := seed(t)
	now := time.Unix(1_800_000_000, 0)
	lock := func(n int) time.Duration {
		if n >= 3 {
			return time.Duration(n) * time.Minute
		}
		return 0
	}
	for i := 1; i <= 2; i++ {
		n, until, err := s.LoginFailed("account:ana", now, time.Hour, lock)
		must(t, err)
		if n != i || !until.IsZero() {
			t.Fatalf("failure %d: got %d %v", i, n, until)
		}
	}
	if u, err := s.LoginLock(now, "account:ana", "ip:1.2.3.4"); err != nil || !u.IsZero() {
		t.Fatalf("two failures do not lock: %v %v", u, err)
	}
	n, until, err := s.LoginFailed("account:ana", now, time.Hour, lock)
	must(t, err)
	if n != 3 || !until.Equal(now.Add(3*time.Minute)) {
		t.Fatalf("the third failure locks for 3m, got %d %v", n, until)
	}
	if u, _ := s.LoginLock(now.Add(time.Minute), "ip:1.2.3.4", "account:ana"); !u.Equal(until) {
		t.Fatalf("any locked key locks the sign-in, got %v", u)
	}
	if u, _ := s.LoginLock(now.Add(4*time.Minute), "account:ana"); !u.IsZero() {
		t.Fatalf("the lock ends, got %v", u)
	}

	// Old failures are forgotten; a sign-in forgets them all.
	later := now.Add(2 * time.Hour)
	if n, _, _ := s.LoginFailed("account:ana", later, time.Hour, lock); n != 1 {
		t.Fatalf("failures older than an hour are forgotten, got %d", n)
	}
	must(t, s.LoginSucceeded("account:ana"))
	if n, _, _ := s.LoginFailed("account:ana", later, time.Hour, lock); n != 1 {
		t.Fatalf("a sign-in starts the count over, got %d", n)
	}
}
