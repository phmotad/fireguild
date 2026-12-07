// Package gitrepo wraps the git CLI for the skills repository. The main
// checkout always stays on the main branch; proposals are written in
// temporary worktrees so the served tree never sees half-written files.
package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MainBranch is the branch that is served.
const MainBranch = "main"

// Repo is a git repository on disk.
type Repo struct {
	Dir         string
	AuthorName  string
	AuthorEmail string
	mu          sync.Mutex
	auth        string // Authorization header for the remote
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

// ---- Remote ----

// RemoteName is the remote FireGuild pushes proposals to.
const RemoteName = "origin"

// NetTimeout bounds every git command that talks to the remote.
var NetTimeout = 2 * time.Minute

// SetAuth sets the HTTP Authorization header value git sends to the
// remote. It is passed in the environment, never on the command line.
func (r *Repo) SetAuth(header string) {
	r.mu.Lock()
	r.auth = header
	r.mu.Unlock()
}

// netGit runs a git command that talks to the remote.
func (r *Repo) netGit(args ...string) (string, error) {
	full := append([]string{"-C", r.Dir, "-c", "core.autocrlf=false"}, args...)
	ctx, cancel := context.WithTimeout(context.Background(), NetTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if r.auth != "" {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: "+r.auth)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

func (r *Repo) remoteMain() string { return "refs/remotes/" + RemoteName + "/" + MainBranch }

// Attach points the repository at a remote and lines main up with it:
// an empty remote gets main pushed; an empty local repository takes the
// remote's main; a remote ahead is fast-forwarded and one behind is pushed.
// Diverged histories are refused unless adopt is set, which keeps the
// local main in a backup branch and takes the remote's.
func (r *Repo) Attach(remoteURL string, adopt bool) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.git("remote", "get-url", RemoteName); err != nil {
		if _, err := r.git("remote", "add", RemoteName, remoteURL); err != nil {
			return "", err
		}
	} else if _, err := r.git("remote", "set-url", RemoteName, remoteURL); err != nil {
		return "", err
	}
	if _, err := r.netGit("fetch", "-q", "--prune", RemoteName); err != nil {
		return "", err
	}
	if _, err := r.git("rev-parse", "--verify", "-q", r.remoteMain()); err != nil {
		if _, err := r.netGit("push", "-q", RemoteName, MainBranch+":"+MainBranch); err != nil {
			return "", err
		}
		return "the remote was empty: pushed the local skills", nil
	}
	if files, _ := r.git("ls-tree", "-r", "--name-only", MainBranch); files == "" {
		if _, err := r.git("reset", "-q", "--hard", r.remoteMain()); err != nil {
			return "", err
		}
		return "no local skills yet: took the remote's main", nil
	}
	if r.isAncestor(MainBranch, r.remoteMain()) {
		if _, err := r.git("merge", "-q", "--ff-only", r.remoteMain()); err != nil {
			return "", err
		}
		return "fast-forwarded to the remote's main", nil
	}
	if r.isAncestor(r.remoteMain(), MainBranch) {
		if _, err := r.netGit("push", "-q", RemoteName, MainBranch+":"+MainBranch); err != nil {
			return "", err
		}
		return "pushed local skills the remote did not have", nil
	}
	if !adopt {
		return "", errors.New("the local and remote main branches have diverged; rerun with -adopt to keep the local main in a backup branch and take the remote's")
	}
	backup := "local-before-remote"
	if _, err := r.git("branch", "-f", backup, MainBranch); err != nil {
		return "", err
	}
	if _, err := r.git("reset", "-q", "--hard", r.remoteMain()); err != nil {
		return "", err
	}
	return "took the remote's main; the previous local main is in branch " + backup, nil
}

func (r *Repo) isAncestor(a, b string) bool {
	_, err := r.git("merge-base", "--is-ancestor", a, b)
	return err == nil
}

// HasRemote reports whether a remote is attached.
func (r *Repo) HasRemote() bool {
	_, err := r.git("remote", "get-url", RemoteName)
	return err == nil
}

// Push sends a branch to the remote.
func (r *Repo) Push(branch string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.netGit("push", "-q", RemoteName, branch+":"+branch)
	return err
}

// Pull fetches the remote and fast-forwards main. It reports whether main
// moved. Main never has commits of its own once a remote is attached, so a
// fast-forward is always possible unless someone rewrote the remote.
func (r *Repo) Pull() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.netGit("fetch", "-q", "--prune", RemoteName); err != nil {
		return false, err
	}
	before, err := r.git("rev-parse", MainBranch)
	if err != nil {
		return false, err
	}
	after, err := r.git("rev-parse", r.remoteMain())
	if err != nil {
		return false, err
	}
	if before == after {
		return false, nil
	}
	if _, err := r.git("merge", "-q", "--ff-only", r.remoteMain()); err != nil {
		return false, fmt.Errorf("main cannot fast-forward to the remote (was it rewritten?): %w", err)
	}
	return true, nil
}

// Published reports whether commit is part of main.
func (r *Repo) Published(commit string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.isAncestor(commit, MainBranch)
}

// DeleteRemoteBranch removes a branch from the remote.
func (r *Repo) DeleteRemoteBranch(branch string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := r.netGit("push", "-q", RemoteName, "--delete", branch)
	return err
}

// RemoteURL is the attached remote's URL, or "".
func (r *Repo) RemoteURL() string {
	u, _ := r.git("remote", "get-url", RemoteName)
	return u
}
