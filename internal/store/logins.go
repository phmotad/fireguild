package store

import (
	"database/sql"
	"errors"
	"time"
)

// LoginLock is when the first of keys stops being locked; zero when none
// is.
func (s *Store) LoginLock(now time.Time, keys ...string) (time.Time, error) {
	var until int64
	for _, k := range keys {
		var u int64
		err := s.db.QueryRow(`SELECT locked_until FROM login_failures WHERE key = ?`, k).Scan(&u)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, err
		}
		if u > now.Unix() && u > until {
			until = u
		}
	}
	if until == 0 {
		return time.Time{}, nil
	}
	return time.Unix(until, 0), nil
}

// LoginFailed counts a failed sign-in for key and returns the failures in
// a row, those older than forget forgotten. lock says, from that count,
// how long key stays locked (zero: not locked).
func (s *Store) LoginFailed(key string, now time.Time, forget time.Duration, lock func(failures int) time.Duration) (int, time.Time, error) {
	t, err := s.db.Begin()
	if err != nil {
		return 0, time.Time{}, err
	}
	defer t.Rollback()
	if _, err := t.Exec(`DELETE FROM login_failures WHERE last_at < ? AND locked_until < ?`, now.Add(-forget).Unix(), now.Unix()); err != nil {
		return 0, time.Time{}, err
	}
	var n int
	if err := t.QueryRow(`INSERT INTO login_failures(key, failures, last_at) VALUES(?, 1, ?)
		ON CONFLICT (key) DO UPDATE SET failures = login_failures.failures + 1, last_at = excluded.last_at RETURNING failures`,
		key, now.Unix()).Scan(&n); err != nil {
		return 0, time.Time{}, err
	}
	var until time.Time
	if d := lock(n); d > 0 {
		until = now.Add(d)
		if _, err := t.Exec(`UPDATE login_failures SET locked_until = ? WHERE key = ?`, until.Unix(), key); err != nil {
			return 0, time.Time{}, err
		}
	}
	return n, until, t.Commit()
}

// LoginSucceeded forgets the failures of key.
func (s *Store) LoginSucceeded(key string) error {
	_, err := s.db.Exec(`DELETE FROM login_failures WHERE key = ?`, key)
	return err
}
