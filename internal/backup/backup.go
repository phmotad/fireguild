// Package backup writes and restores a whole FireGuild instance: the
// database, every organization's skills repository with its proposal
// branches, the proposal records and the audit log.
//
// An archive is a gzipped tar with a manifest. The database goes in as a
// SQLite snapshot (VACUUM INTO) and each skills repository as a git bundle,
// so both are consistent even while the server keeps running.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/store"
)

// Format is the archive layout version.
const Format = 1

// Names inside the archive.
const (
	manifestName = "manifest.json"
	databaseName = "fireguild.db"
	bundleSuffix = ".bundle"
)

// Manifest describes an archive.
type Manifest struct {
	Format    int       `json:"format"`
	Version   string    `json:"fireguild_version"`
	CreatedAt time.Time `json:"created_at"`
	Schema    int       `json:"schema"`
	Orgs      []string  `json:"orgs"`
	Files     int       `json:"files"`
}

// skip lists data-dir entries that are never archived: the live database
// (it goes in as a snapshot) and local backups.
func skip(rel string) bool {
	switch {
	case rel == databaseName, rel == databaseName+"-wal", rel == databaseName+"-shm", rel == databaseName+"-journal":
		return true
	case rel == "backups" || strings.HasPrefix(rel, "backups/"):
		return true
	}
	top, _, _ := strings.Cut(rel, "/")
	return top == stagingDir || strings.HasPrefix(top, asidePrefix)
}

// Folders restore uses inside the data directory. They live there, not
// next to it, so restore also works when the data directory is a mounted
// volume that cannot be renamed.
const (
	stagingDir  = ".restoring"
	asidePrefix = ".before-restore-"
)

// Create writes an archive of the instance to out.
func Create(cfg *config.Config, st *store.Store, version string, out io.Writer) (Manifest, error) {
	m := Manifest{Format: Format, Version: version, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	var err error
	if m.Schema, err = st.SchemaVersion(); err != nil {
		return m, err
	}
	tmp, err := os.MkdirTemp("", "fireguild-backup-*")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)

	snap := filepath.Join(tmp, databaseName)
	if err := st.Snapshot(snap); err != nil {
		return m, fmt.Errorf("database snapshot: %w", err)
	}
	type entry struct{ name, src string }
	entries := []entry{{databaseName, snap}}

	orgsDir := filepath.Join(cfg.DataDir, "orgs")
	orgDirs, _ := os.ReadDir(orgsDir)
	repos := map[string]bool{}
	for _, d := range orgDirs {
		if !d.IsDir() {
			continue
		}
		repo := filepath.Join(orgsDir, d.Name(), "skills")
		if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
			continue
		}
		b := filepath.Join(tmp, d.Name()+bundleSuffix)
		if err := git(repo, "bundle", "create", "-q", b, "--all"); err != nil {
			return m, fmt.Errorf("org %s: %w", d.Name(), err)
		}
		entries = append(entries, entry{"orgs/" + d.Name() + "/skills" + bundleSuffix, b})
		repos["orgs/"+d.Name()+"/skills"] = true
		m.Orgs = append(m.Orgs, d.Name())
	}

	err = filepath.WalkDir(cfg.DataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(cfg.DataDir, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if skip(rel) || repos[rel] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			entries = append(entries, entry{rel, p})
		}
		return nil
	})
	if err != nil {
		return m, err
	}
	sort.SliceStable(entries[1:], func(i, j int) bool { return entries[i+1].name < entries[j+1].name })
	m.Files = len(entries)

	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := writeBytes(tw, manifestName, mb); err != nil {
		return m, err
	}
	for _, e := range entries {
		if err := writeFile(tw, e.name, e.src); err != nil {
			return m, err
		}
	}
	if err := tw.Close(); err != nil {
		return m, err
	}
	return m, gz.Close()
}

func writeBytes(tw *tar.Writer, name string, b []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: time.Now()}); err != nil {
		return err
	}
	_, err := tw.Write(b)
	return err
}

func writeFile(tw *tar.Writer, name, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, info.Size())
	return err
}

func git(dir string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.autocrlf=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ErrNotEmpty is returned when restoring over an existing instance.
var ErrNotEmpty = errors.New("the data directory already holds an instance")

// Restore unpacks an archive into dataDir and rebuilds the skills
// repositories. It unpacks into a staging folder first, so a failed restore
// leaves dataDir as it was. dataDir must not hold a database unless force
// is set; then its previous content is moved into a .before-restore-<time>
// folder inside it, whose path is returned.
func Restore(in io.Reader, dataDir string, force bool) (Manifest, string, error) {
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return Manifest{}, "", err
	}
	if _, err := os.Stat(filepath.Join(dataDir, databaseName)); err == nil && !force {
		return Manifest{}, "", fmt.Errorf("%w: %s (use -force to set it aside)", ErrNotEmpty, dataDir)
	}
	stage := filepath.Join(dataDir, stagingDir)
	os.RemoveAll(stage)
	if err := os.MkdirAll(stage, 0o700); err != nil {
		return Manifest{}, "", err
	}
	m, err := unpack(in, stage)
	if err != nil {
		os.RemoveAll(stage)
		return m, "", err
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return m, "", err
	}
	aside := ""
	for _, e := range entries {
		if e.Name() == stagingDir || strings.HasPrefix(e.Name(), asidePrefix) {
			continue
		}
		if aside == "" {
			aside = filepath.Join(dataDir, asidePrefix+time.Now().UTC().Format("20060102-150405"))
			if err := os.Mkdir(aside, 0o700); err != nil {
				return m, "", err
			}
		}
		if err := os.Rename(filepath.Join(dataDir, e.Name()), filepath.Join(aside, e.Name())); err != nil {
			return m, aside, err
		}
	}
	staged, err := os.ReadDir(stage)
	if err != nil {
		return m, aside, err
	}
	for _, e := range staged {
		if err := os.Rename(filepath.Join(stage, e.Name()), filepath.Join(dataDir, e.Name())); err != nil {
			return m, aside, err
		}
	}
	return m, aside, os.Remove(stage)
}

// unpack extracts an archive into dataDir, rebuilds the repositories and
// checks that the database opens.
func unpack(in io.Reader, dataDir string) (Manifest, error) {
	var m Manifest
	gz, err := gzip.NewReader(in)
	if err != nil {
		return m, fmt.Errorf("not a FireGuild backup: %w", err)
	}
	tr := tar.NewReader(gz)
	first := true
	var bundles []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, err
		}
		if first {
			if h.Name != manifestName {
				return m, errors.New("not a FireGuild backup: no manifest")
			}
			if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&m); err != nil {
				return m, fmt.Errorf("manifest: %w", err)
			}
			if m.Format != Format {
				return m, fmt.Errorf("backup format %d is not supported by this build (%d)", m.Format, Format)
			}
			if m.Schema > store.LatestSchema() {
				return m, fmt.Errorf("the backup comes from a newer FireGuild (schema %d, this build knows %d); upgrade first", m.Schema, store.LatestSchema())
			}
			first = false
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		target, err := safeJoin(dataDir, h.Name)
		if err != nil {
			return m, err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return m, err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return m, err
		}
		_, err = io.Copy(f, tr)
		f.Close()
		if err != nil {
			return m, err
		}
		if strings.HasSuffix(h.Name, "/skills"+bundleSuffix) {
			bundles = append(bundles, target)
		}
	}
	if first {
		return m, errors.New("not a FireGuild backup: empty archive")
	}
	for _, b := range bundles {
		if err := unbundle(b, strings.TrimSuffix(b, bundleSuffix)); err != nil {
			return m, err
		}
		os.Remove(b)
	}
	st, err := store.Open(filepath.Join(dataDir, databaseName))
	if err != nil {
		return m, fmt.Errorf("restored database does not open: %w", err)
	}
	return m, st.Close()
}

// safeJoin refuses archive names that would land outside dir.
func safeJoin(dir, name string) (string, error) {
	clean := path.Clean(name)
	if clean == "." || path.IsAbs(clean) || strings.HasPrefix(clean, "../") || clean == ".." || strings.Contains(clean, ":") || strings.Contains(name, `\`) {
		return "", fmt.Errorf("unsafe path in backup: %q", name)
	}
	return filepath.Join(dir, filepath.FromSlash(clean)), nil
}

// unbundle recreates a repository with every branch of the bundle and main
// checked out.
func unbundle(bundle, dir string) error {
	bundle, err := filepath.Abs(bundle)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"fetch", "-q", "--update-head-ok", bundle, "+refs/heads/*:refs/heads/*"},
		{"reset", "-q", "--hard", "main"},
	} {
		if err := git(dir, args...); err != nil {
			return fmt.Errorf("restore %s: %w", dir, err)
		}
	}
	return nil
}
