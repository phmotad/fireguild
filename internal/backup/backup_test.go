package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

// usePgTools runs pg_dump and pg_restore from PATH or, when only Docker has
// them, inside the container FIREGUILD_TEST_PG_CONTAINER names; there the
// database is reached on the container's own port.
func usePgTools(t *testing.T) {
	if _, err := exec.LookPath("pg_dump"); err == nil {
		return
	}
	container := os.Getenv("FIREGUILD_TEST_PG_CONTAINER")
	if container == "" {
		t.Skip("needs pg_dump on PATH or FIREGUILD_TEST_PG_CONTAINER")
	}
	prev := Command
	t.Cleanup(func() { Command = prev })
	Command = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		for i, a := range args {
			if rest, ok := strings.CutPrefix(a, "--dbname="); ok {
				u, err := url.Parse(rest)
				if err != nil {
					t.Fatal(err)
				}
				u.Host = "127.0.0.1:5432"
				args[i] = "--dbname=" + u.String()
			}
		}
		return exec.CommandContext(ctx, "docker", append([]string{"exec", "-i", container, name}, args...)...)
	}
}

func TestBackupAndRestore(t *testing.T) {
	usePgTools(t)
	cfg := config.Default(t.TempDir())
	cfg.DatabaseURL = pgtest.URL(t)
	st, err := store.Open(cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUser(store.User{ID: "paulo", Superadmin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateOrg(store.Org{Slug: "acme"}, "paulo"); err != nil {
		t.Fatal(err)
	}
	repo, err := gitrepo.Open(cfg.SkillsRepo("acme"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitDir("main-skill", "org/review", map[string][]byte{"SKILL.md": []byte("---\nname: review\ndescription: d\n---\nx\n")}, "add"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Merge("main-skill", "publish"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitDir("proposal/p1", "org/pending", map[string][]byte{"SKILL.md": []byte("---\nname: pending\ndescription: d\n---\nx\n")}, "propose"); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(cfg.ProposalsDir("acme"), 0o755)
	os.WriteFile(filepath.Join(cfg.ProposalsDir("acme"), "p1.json"), []byte(`{"id":"p1"}`), 0o600)
	os.WriteFile(filepath.Join(cfg.DataDir, "audit.log"), []byte(`{"action":"x"}`+"\n"), 0o600)
	os.MkdirAll(filepath.Join(cfg.DataDir, "backups"), 0o700)
	os.WriteFile(filepath.Join(cfg.DataDir, "backups", "old.tar.gz"), []byte("old"), 0o600)

	var buf bytes.Buffer
	m, err := Create(cfg, st, "test", &buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Orgs) != 1 || m.Orgs[0] != "acme" || m.Schema != store.LatestSchema() {
		t.Fatalf("manifest %+v", m)
	}
	names := tarNames(t, buf.Bytes())
	for _, want := range []string{"manifest.json", "database.dump", "orgs/acme/skills.bundle", "orgs/acme/proposals/p1.json", "audit.log"} {
		if !names[want] {
			t.Errorf("archive misses %s: %v", want, names)
		}
	}
	for name := range names {
		if strings.HasPrefix(name, "backups/") || strings.Contains(name, "/skills/.git/") {
			t.Errorf("archive should not hold %s", name)
		}
	}

	// Restore into a new instance and check everything is there.
	target := filepath.Join(t.TempDir(), "data")
	targetDB := pgtest.URL(t)
	if _, _, err := Restore(bytes.NewReader(buf.Bytes()), target, targetDB, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "database.dump")); err == nil {
		t.Error("the dump is not left in the data directory")
	}
	rst, err := store.Open(targetDB)
	if err != nil {
		t.Fatal(err)
	}
	if o, err := rst.GetOrg("acme"); err != nil || o.Slug != "acme" {
		t.Fatalf("org restored: %v", err)
	}
	rst.Close()
	skillsDir := filepath.Join(target, "orgs", "acme", "skills")
	if _, err := os.Stat(filepath.Join(skillsDir, "org", "review", "SKILL.md")); err != nil {
		t.Fatal("main is checked out")
	}
	if out, err := exec.Command("git", "-C", skillsDir, "rev-parse", "--verify", "proposal/p1").CombinedOutput(); err != nil {
		t.Fatalf("proposal branches are restored: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(target, "audit.log")); !strings.Contains(string(b), `"x"`) {
		t.Fatal("audit restored")
	}

	// Restore never writes into a database that has data, even with -force.
	if _, _, err := Restore(bytes.NewReader(buf.Bytes()), t.TempDir(), targetDB, true); !errors.Is(err, ErrDatabaseNotEmpty) {
		t.Fatalf("got %v", err)
	}
	// Restoring over a data directory needs -force and keeps the old files aside.
	if _, _, err := Restore(bytes.NewReader(buf.Bytes()), target, pgtest.URL(t), false); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("got %v", err)
	}
	os.MkdirAll(filepath.Join(target, "backups"), 0o700)
	os.WriteFile(filepath.Join(target, "backups", "keep.tar.gz"), []byte("x"), 0o600)
	_, moved, err := Restore(bytes.NewReader(buf.Bytes()), target, pgtest.URL(t), true)
	if err != nil || moved == "" {
		t.Fatalf("force restore: %q %v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(moved, "audit.log")); err != nil {
		t.Fatal("the previous instance is kept")
	}
	if _, err := os.Stat(filepath.Join(target, "backups", "keep.tar.gz")); err != nil {
		t.Error("local backups stay where they are")
	}
}

func TestRestoreRefusesUnsafeArchives(t *testing.T) {
	db := pgtest.URL(t)
	for _, name := range []string{"../escape", "/abs", `a\b`, "C:/x"} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		writeBytes(tw, "manifest.json", []byte(`{"format":2,"schema":1}`))
		writeBytes(tw, name, []byte("x"))
		tw.Close()
		gz.Close()
		d := filepath.Join(t.TempDir(), "d")
		if _, _, err := Restore(&buf, d, db, false); err == nil || !strings.Contains(err.Error(), "unsafe") {
			t.Errorf("%q: got %v", name, err)
		}
		if left, _ := os.ReadDir(d); len(left) != 0 {
			t.Errorf("a failed restore leaves nothing behind, found %v", left)
		}
	}
	if _, _, err := Restore(strings.NewReader("not gzip"), t.TempDir(), db, false); err == nil {
		t.Error("garbage is refused")
	}
}

func tarNames(t *testing.T, b []byte) map[string]bool {
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	out := map[string]bool{}
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		out[h.Name] = true
	}
	return out
}
