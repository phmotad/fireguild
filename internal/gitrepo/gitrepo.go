// Package gitrepo wraps the git CLI for the skills repository. The main
// checkout always stays on the main branch; proposals are written in
// temporary worktrees so the served tree never sees half-written files.
package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// MainBranch is the branch that is served.
const MainBranch = "main"

// Repo is a git repository on disk.
type Repo struct {
	Dir         string
	AuthorName  string
	AuthorEmail string
	mu          sync.Mutex
}

// Open returns a Repo for dir, initializing it with an empty first commit
// if it is not a repository yet.
func Open(dir string) (*Repo, error) {
	r := &Repo{Dir: dir, AuthorName: "FireGuild", AuthorEmail: "fireguild@localhost"}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if _, err := r.git("init", "-q", "-b", MainBranch); err != nil {
			return nil, err
		}
		if _, err := r.git("commit", "-q", "--allow-empty", "-m", "Initialize skills repository"); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Repo) git(args ...string) (string, error) {
	return r.gitIn(r.Dir, args...)
}

func (r *Repo) gitIn(dir string, args ...string) (string, error) {
	full := append([]string{
		"-C", dir,
		"-c", "user.name=" + r.AuthorName,
		"-c", "user.email=" + r.AuthorEmail,
		"-c", "commit.gpgsign=false",
		"-c", "core.autocrlf=false",
	}, args...)
	cmd := exec.Command("git", full...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// Head returns the commit of the main branch.
func (r *Repo) Head() (string, error) {
	return r.git("rev-parse", MainBranch)
}

// CommitDir creates branch from main and replaces the directory subdir with
// files (slash-separated paths relative to subdir) in a single commit.
// It returns the new commit id.
func (r *Repo) CommitDir(branch, subdir string, files map[string][]byte, message string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	tmp, err := os.MkdirTemp("", "fireguild-wt-*")
	if err != nil {
		return "", err
	}
	os.Remove(tmp) // git worktree add wants to create it
	if _, err := r.git("worktree", "add", "-q", "-b", branch, tmp, MainBranch); err != nil {
		return "", err
	}
	defer func() {
		r.git("worktree", "remove", "--force", tmp)
		os.RemoveAll(tmp)
	}()

	target := filepath.Join(tmp, filepath.FromSlash(subdir))
	if err := os.RemoveAll(target); err != nil {
		return "", err
	}
	for rel, b := range files {
		p := filepath.Join(target, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return "", err
		}
	}
	if _, err := r.gitIn(tmp, "add", "-A", "--", filepath.ToSlash(subdir)); err != nil {
		return "", err
	}
	if _, err := r.gitIn(tmp, "commit", "-q", "--allow-empty", "-m", message); err != nil {
		return "", err
	}
	return r.gitIn(tmp, "rev-parse", "HEAD")
}

// Merge merges branch into main in the main checkout, with a merge commit.
func (r *Repo) Merge(branch, message string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, err := r.git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if cur != MainBranch {
		return "", fmt.Errorf("skills repository must be on %s, it is on %s", MainBranch, cur)
	}
	if _, err := r.git("merge", "-q", "--no-ff", "-m", message, branch); err != nil {
		r.git("merge", "--abort")
		return "", err
	}
	return r.git("rev-parse", "HEAD")
}

// DeleteBranch removes a branch that is no longer needed.
func (r *Repo) DeleteBranch(branch string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.git("branch", "-D", branch)
	return err
}

// Show returns the content of path at rev, byte for byte.
func (r *Repo) Show(rev, path string) ([]byte, error) {
	cmd := exec.Command("git", "-C", r.Dir, "show", rev+":"+path)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git show %s:%s: %v: %s", rev, path, err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}
