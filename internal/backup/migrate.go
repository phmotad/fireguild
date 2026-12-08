package backup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/store"
)

// Upgrade is the backup taken before a migration and how it was checked.
type Upgrade struct {
	Path     string `json:"path"`
	From, To int
	// Restored: the backup was loaded into a scratch database and the new
	// migrations ran there. When the database role may not create one,
	// the archive is only read through, and Note says so.
	Restored bool   `json:"restored"`
	Note     string `json:"note,omitempty"`
}

// BeforeMigrate backs the instance up when this build would migrate its
// database, into data_dir/backups, and checks the backup: it restores it
// into a scratch database and runs the migrations there first. A new
// database, or one already up to date, needs nothing: nil.
func BeforeMigrate(cfg *config.Config, version string) (*Upgrade, error) {
	current, pending, err := store.Pending(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	if current == 0 || len(pending) == 0 {
		return nil, nil
	}
	up := &Upgrade{From: current, To: store.LatestSchema()}
	dir := filepath.Join(cfg.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	up.Path = filepath.Join(dir, fmt.Sprintf("before-schema-%d-%s.tar.gz", up.To, time.Now().UTC().Format("20060102-150405")))
	tmp := up.Path + ".partial"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = create(cfg, current, version, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, up.Path)
	}
	if err != nil {
		os.Remove(tmp)
		return nil, fmt.Errorf("backup: %w", err)
	}
	up.Restored, up.Note, err = Verify(up.Path, cfg.DatabaseURL)
	if err != nil {
		return up, fmt.Errorf("the backup %s does not restore: %w", up.Path, err)
	}
	return up, nil
}

// Verify checks that the archive restores. It unpacks it (rebuilding the
// skills repositories) and loads its database into a scratch database
// beside the one at databaseURL, brought to this build's schema, then
// dropped. Without the right to create databases it reads the dump's table
// of contents instead: restored is false and note says why.
func Verify(archive, databaseURL string) (restored bool, note string, err error) {
	tmp, err := os.MkdirTemp("", "fireguild-verify-*")
	if err != nil {
		return false, "", err
	}
	defer os.RemoveAll(tmp)
	f, err := os.Open(archive)
	if err != nil {
		return false, "", err
	}
	_, err = unpack(f, tmp)
	f.Close()
	if err != nil {
		return false, "", err
	}
	dumpFile := filepath.Join(tmp, databaseName)

	u, err := url.Parse(databaseURL)
	if err != nil {
		return false, "", err
	}
	b := make([]byte, 4)
	rand.Read(b)
	scratch := strings.TrimPrefix(u.Path, "/") + "_fgcheck_" + hex.EncodeToString(b)
	admin, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return false, "", err
	}
	defer admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+quoteIdent(scratch)); err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "42501" {
			return false, "", fmt.Errorf("scratch database: %w", err)
		}
		if err := listDump(dumpFile); err != nil {
			return false, "", err
		}
		return false, "the database role may not create databases, so the backup was read through but not restored", nil
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		admin.ExecContext(ctx, `DROP DATABASE IF EXISTS `+quoteIdent(scratch)+` WITH (FORCE)`)
	}()
	su := *u
	su.Path = "/" + scratch
	if err := pgRestore(su.String(), dumpFile); err != nil {
		return false, "", err
	}
	st, err := store.Open(su.String())
	if err != nil {
		return false, "", fmt.Errorf("the migrations fail on the restored copy: %w", err)
	}
	return true, "", st.Close()
}

func listDump(file string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := Command(ctx, "pg_restore", "--list")
	cmd.Stdin = f
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pg_restore --list: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
