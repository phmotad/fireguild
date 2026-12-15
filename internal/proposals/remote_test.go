package proposals

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/phmotad/fireguild/internal/forge"
	"github.com/phmotad/fireguild/internal/skills"
)

// fakeForge plays GitHub against a bare repository on disk: merging moves
// the bare main to the pull request's head (a fast-forward).
type fakeForge struct {
	t    *testing.T
	bare string
	mu   sync.Mutex
	prs  map[int]*fakePR
	next int
	// async makes Merge only record the request, like Azure.
	async bool
}

type fakePR struct {
	branch, state, by string
	comments          []string
}

func (f *fakeForge) GitAuth() string { return "" }

func (f *fakeForge) Open(_ context.Context, branch, base, title, body string) (forge.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := gitOut(f.bare, "rev-parse", "--verify", "refs/heads/"+branch); err != nil {
		f.t.Fatalf("the branch must be pushed before the pull request is opened: %v", err)
	}
	if !strings.Contains(body, "Merging this pull request publishes") && !strings.Contains(body, "Merging this pull request removes") || !strings.HasPrefix(title, "[FireGuild]") {
		f.t.Fatalf("unexpected pull request %q / %q", title, body)
	}
	f.next++
	f.prs[f.next] = &fakePR{branch: branch, state: forge.Open}
	return forge.PR{Number: f.next, URL: "https://forge.example/pr/" + string(rune('0'+f.next))}, nil
}

func (f *fakeForge) Status(_ context.Context, n int) (forge.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return forge.Status{State: f.prs[n].state, By: f.prs[n].by}, nil
}

func (f *fakeForge) mergeNow(n int, by string) {
	pr := f.prs[n]
	head, err := gitOut(f.bare, "rev-parse", "refs/heads/"+pr.branch)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := gitOut(f.bare, "update-ref", "refs/heads/main", head); err != nil {
		f.t.Fatal(err)
	}
	pr.state, pr.by = forge.Merged, by
}

func (f *fakeForge) Merge(_ context.Context, n int, headSHA, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	head, _ := gitOut(f.bare, "rev-parse", "refs/heads/"+f.prs[n].branch)
	if head != headSHA {
		return forge.ErrConflict
	}
	if !f.async {
		f.mergeNow(n, "fireguild-bot")
	}
	return nil
}

func (f *fakeForge) Close(_ context.Context, n int, comment string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs[n].state = forge.Closed
	f.prs[n].comments = append(f.prs[n].comments, comment)
	return nil
}

func (f *fakeForge) Comment(_ context.Context, n int, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs[n].comments = append(f.prs[n].comments, text)
	return nil
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// remoteService is a service whose repository is attached to a bare remote.
func remoteService(t *testing.T) (*Service, *fakeForge) {
	t.Helper()
	s := newService(t)
	bare := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	msg, err := s.Repo.Attach(bare, false)
	if err != nil || !strings.Contains(msg, "empty") {
		t.Fatalf("attach to an empty remote pushes main: %q %v", msg, err)
	}
	f := &fakeForge{t: t, bare: bare, prs: map[int]*fakePR{}}
	s.Forge = f
	return s, f
}

func TestProposalsBecomePullRequests(t *testing.T) {
	s, f := remoteService(t)
	ctx := context.Background()

	// A team proposal opens a pull request; approving merges it there.
	p, err := s.Propose(ana, "team:mobile", "release-notes", skillMD("release-notes", ""), "every sprint")
	if err != nil {
		t.Fatal(err)
	}
	if p.PR != 1 || p.PRURL == "" || p.Status != StatusPending {
		t.Fatalf("expected an open pull request: %+v", p)
	}
	p, err = s.Approve(p.ID, carla, "looks good")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusPublished || !s.Repo.Published(p.Commit) || f.prs[1].state != forge.Merged {
		t.Fatalf("approval merges on the forge and main follows: %+v", p)
	}
	if len(f.prs[1].comments) != 1 || f.prs[1].comments[0] != "looks good" {
		t.Fatalf("the review note goes to the pull request: %v", f.prs[1].comments)
	}
	if s.Catalog.Find(mustLayer(t, "team:mobile"), "release-notes") == nil {
		t.Fatal("the published skill is served")
	}

	// Rejecting closes the pull request with the reason.
	p2, err := s.Propose(ana, "team:mobile", "bad-idea", skillMD("bad-idea", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reject(p2.ID, carla, "too vague"); err != nil {
		t.Fatal(err)
	}
	if f.prs[2].state != forge.Closed || !strings.Contains(f.prs[2].comments[0], "too vague") {
		t.Fatalf("rejection closes the pull request: %+v", f.prs[2])
	}

	// Merged or closed on the forge by a person: sync settles the proposal.
	p3, _ := s.Propose(ana, "team:mobile", "on-forge", skillMD("on-forge", ""), "")
	p4, _ := s.Propose(ana, "team:mobile", "closed-on-forge", skillMD("closed-on-forge", ""), "")
	f.mu.Lock()
	f.mergeNow(p3.PR, "octocat")
	f.prs[p4.PR].state, f.prs[p4.PR].by = forge.Closed, "octocat"
	f.mu.Unlock()
	settled, err := s.Sync(ctx)
	if err != nil || len(settled) != 2 {
		t.Fatalf("sync settles both: %v %v", settled, err)
	}
	if got, _ := s.Get(p3.ID); got.Status != StatusPublished || got.DecidedBy != "forge:octocat" {
		t.Fatalf("merged on the forge: %+v", got)
	}
	if got, _ := s.Get(p4.ID); got.Status != StatusRejected {
		t.Fatalf("closed on the forge: %+v", got)
	}
	if s.Catalog.Find(mustLayer(t, "team:mobile"), "on-forge") == nil {
		t.Fatal("a skill merged on the forge is served after sync")
	}

	// Commits pushed straight to the remote's main reach the catalog too.
	work := filepath.Join(t.TempDir(), "clone")
	for _, args := range [][]string{
		{"clone", "-q", f.bare, work},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	dir := filepath.Join(work, "org", "direct-edit")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "SKILL.md"), skillMD("direct-edit", "")["SKILL.md"], 0o644)
	for _, args := range [][]string{
		{"-c", "user.name=t", "-c", "user.email=t@x", "add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "-m", "direct"},
		{"push", "-q", "origin", "main"},
	} {
		if out, err := gitOut(work, args...); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if _, err := s.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if s.Catalog.Find(mustLayer(t, "org"), "direct-edit") == nil {
		t.Fatal("main follows the remote")
	}
}

func TestAsyncMergeWaitsForTheForge(t *testing.T) {
	s, f := remoteService(t)
	f.async = true
	p, err := s.Propose(ana, "team:mobile", "slow", skillMD("slow", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	p, err = s.Approve(p.ID, carla, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusPending || p.MergeRequestedBy != "carla" {
		t.Fatalf("until the forge merges, the proposal stays pending: %+v", p)
	}
	f.mu.Lock()
	f.mergeNow(p.PR, "")
	f.mu.Unlock()
	if _, err := s.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(p.ID); got.Status != StatusPublished || got.DecidedBy != "carla" {
		t.Fatalf("sync credits the reviewer who asked for the merge: %+v", got)
	}
}

func TestAttachRefusesDivergedHistory(t *testing.T) {
	s, f := remoteService(t)
	// Local main gets a skill the remote never saw, and the remote moves on.
	if _, err := s.Repo.CommitDir("tmp", "org/local-only", skillMD("local-only", ""), "local"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Repo.Merge("tmp", "local"); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "clone")
	if out, err := exec.Command("git", "clone", "-q", f.bare, work).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, args := range [][]string{
		{"-c", "user.name=t", "-c", "user.email=t@x", "commit", "-q", "--allow-empty", "-m", "remote"},
		{"push", "-q", "origin", "main"},
	} {
		if out, err := gitOut(work, args...); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if _, err := s.Repo.Attach(f.bare, false); err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("diverged histories are refused: %v", err)
	}
	msg, err := s.Repo.Attach(f.bare, true)
	if err != nil || !strings.Contains(msg, "local-before-remote") {
		t.Fatalf("adopt keeps the local main in a branch: %q %v", msg, err)
	}
	if out, err := gitOut(s.Repo.Dir, "ls-tree", "-r", "--name-only", "local-before-remote"); err != nil || !strings.Contains(out, "local-only") {
		t.Fatalf("backup branch: %q %v", out, err)
	}
}

func mustLayer(t *testing.T, s string) skills.Layer {
	t.Helper()
	l, err := skills.ParseLayer(s)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRemovalOnTheForge(t *testing.T) {
	s, f := remoteService(t)
	p, err := s.Propose(ana, "team:mobile", "old-flow", skillMD("old-flow", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(p.ID, carla, ""); err != nil {
		t.Fatal(err)
	}
	r, err := s.ProposeRemoval(ana, "team:mobile", "old-flow", "replaced by the new flow")
	if err != nil {
		t.Fatal(err)
	}
	if r.PR != 2 || !r.Remove || r.Status != StatusPending {
		t.Fatalf("a removal opens its own pull request: %+v", r)
	}
	if r, err = s.Approve(r.ID, carla, ""); err != nil || r.Status != StatusPublished || f.prs[2].state != forge.Merged {
		t.Fatalf("approving merges the removal: %+v %v", r, err)
	}
	if s.Catalog.Find(mustLayer(t, "team:mobile"), "old-flow") != nil {
		t.Fatal("the removed skill is no longer served")
	}
}
