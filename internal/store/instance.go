package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"
)

// instanceLock is the advisory lock a serving hub holds on its database
// (docs/spec/10, D15). Advisory locks belong to one database, so hubs on
// other databases of the same server do not meet.
const instanceLock = 7350118205

// lockRow finds the lock in pg_locks, where a bigint key is split in two.
var lockRow = fmt.Sprintf("locktype = 'advisory' AND classid = %d AND objid = %d AND objsubid = 1", instanceLock>>32, instanceLock&0xffffffff)

// ErrInstanceRunning: another hub serves this database.
var ErrInstanceRunning = errors.New("another FireGuild server is running on this database (one instance per database): stop it first")

// InstanceLock is held while a hub serves a database. It lives on its own
// connection; when that connection drops, the lock is taken again.
type InstanceLock struct {
	db    *sql.DB
	conn  *sql.Conn
	lost  chan error
	stop  chan struct{}
	done  chan struct{}
	every time.Duration
}

// LockInstance takes the database for this hub, or returns
// ErrInstanceRunning.
func LockInstance(url string) (*InstanceLock, error) {
	return lockInstance(url, 15*time.Second)
}

func lockInstance(url string, every time.Duration) (*InstanceLock, error) {
	d, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1)
	l := &InstanceLock{db: d, lost: make(chan error, 1), stop: make(chan struct{}), done: make(chan struct{}), every: every}
	if err := l.take(); err != nil {
		d.Close()
		return nil, err
	}
	go l.watch()
	return l, nil
}

func (l *InstanceLock) take() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := l.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	var ok bool
	if err := c.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, int64(instanceLock)).Scan(&ok); err != nil {
		c.Close()
		return fmt.Errorf("database: %w", err)
	}
	if !ok {
		c.Close()
		return ErrInstanceRunning
	}
	l.conn = c
	return nil
}

// watch checks the lock's connection. A dropped connection released the
// lock: it is taken again, and if another hub took it meanwhile, Lost
// says so.
func (l *InstanceLock) watch() {
	defer close(l.done)
	t := time.NewTicker(l.every)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
		if l.conn == nil {
			if err := l.take(); errors.Is(err, ErrInstanceRunning) {
				l.lost <- err
				return
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := l.conn.PingContext(ctx)
		if err == nil {
			var held bool
			err = l.conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE `+lockRow+` AND pid = pg_backend_pid() AND granted)`).Scan(&held)
			if err == nil && !held {
				err = errors.New("lock released")
			}
		}
		cancel()
		if err == nil {
			continue
		}
		// Throw the connection away rather than back into the pool.
		l.conn.Raw(func(any) error { return driver.ErrBadConn })
		l.conn.Close()
		l.conn = nil
		switch err := l.take(); {
		case errors.Is(err, ErrInstanceRunning):
			l.lost <- err
			return
		case err != nil:
			// The database is away; no other hub can take it either. Try
			// again on the next tick.
		}
	}
}

// Lost receives when another hub took the database after this one lost
// its connection: this hub must stop.
func (l *InstanceLock) Lost() <-chan error { return l.lost }

// Close releases the lock.
func (l *InstanceLock) Close() error {
	close(l.stop)
	<-l.done
	if l.conn != nil {
		// All of this session's holds: take() may have run twice on it.
		// If that fails, the connection is thrown away and Postgres
		// releases the lock when it sees the session end.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if _, err := l.conn.ExecContext(ctx, `SELECT pg_advisory_unlock_all()`); err != nil {
			l.conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		cancel()
		l.conn.Close()
	}
	return l.db.Close()
}
