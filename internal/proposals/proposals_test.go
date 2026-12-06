package proposals

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/skills"
)

func newService(t *testing.T) *Service {
	t.Helper()
	root := t.TempDir()
	repo, err := gitrepo.Open(filepath.Join(root, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	log, err := audit.Open(filepath.Join(root, "audit.log"))
	if err != nil {
		t.Fatal(err)
	}
	return &Service{
		Org: "acme", Repo: repo, Audit: log, Dir: filepath.Join(root, "proposals"),
		Catalog:        skills.NewCatalog("acme", repo.Dir, time.Minute),
		AutoPublishLow: true,
	}
}

func skillMD(name string, extra string) map[string][]byte {
	return map[string][]byte{"SKILL.md": []byte("---\nname: " + name + "\ndescription: Use for " + name + "\n" + extra + "---\nSteps.\n")}
}

var ana = identity.Principal{Org: "acme", UserID: "ana", Role: identity.RoleMember, Teams: []string{"mobile"}}

func TestLowRiskIsPublishedByPolicy(t *testing.T) {
	s := newService(t)
	p, err := s.Propose(ana, "user:ana", "my-notes", skillMD("my-notes", ""), "personal helper")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusPublished || p.Risk != skills.RiskLow {
		t.Fatalf("want published low risk, got %s %s", p.Status, p.Risk)
	}
	if _, err := os.Stat(filepath.Join(s.Repo.Dir, "users", "ana", "my-notes", "SKILL.md")); err != nil {
		t.Fatalf("skill not in main checkout: %v", err)
	}
	if len(s.Catalog.Effective(skills.Viewer{UserID: "ana"})) != 1 {
		t.Fatal("published skill should be effective for ana")
	}
}

func TestTeamProposalNeedsOwner(t *testing.T) {
	s := newService(t)
	p, err := s.Propose(ana, "team:mobile", "release-app", skillMD("release-app", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != StatusPending || p.Risk != skills.RiskMedium {
		t.Fatalf("want pending medium, got %s %s", p.Status, p.Risk)
	}
	if len(s.Catalog.Effective(skills.Viewer{UserID: "ana", Teams: []string{"mobile"}})) != 0 {
		t.Fatal("pending skill must not be served")
	}
	if _, err := s.Approve(p.ID, Approver{ID: "bob", Owns: []string{"web"}}, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner of another team must not approve, got %v", err)
	}
	p, err = s.Approve(p.ID, Approver{ID: "carla", Owns: []string{"mobile"}}, "ok")
	if err != nil || p.Status != StatusPublished {
		t.Fatalf("approve failed: %v", err)
	}
	if len(s.Catalog.Effective(skills.Viewer{UserID: "ana", Teams: []string{"mobile"}})) != 1 {
		t.Fatal("approved skill should be served")
	}
	if _, err := s.Approve(p.ID, Approver{ID: "admin", Admin: true}, ""); err == nil {
		t.Fatal("deciding twice must fail")
	}
}

func TestAuthorizationAndHighRisk(t *testing.T) {
	s := newService(t)
	if _, err := s.Propose(ana, "user:bob", "x-skill", skillMD("x-skill", ""), ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("proposing in another user's layer must be forbidden, got %v", err)
	}
	if _, err := s.Propose(ana, "team:web", "x-skill", skillMD("x-skill", ""), ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("proposing in another team must be forbidden, got %v", err)
	}
	p, err := s.Propose(ana, "org", "review-pr", skillMD("review-pr", "required: true\n"), "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Risk != skills.RiskHigh || p.Status != StatusPending {
		t.Fatalf("org proposal must be pending high risk, got %s %s", p.Status, p.Risk)
	}
	if _, err := s.Approve(p.ID, Approver{ID: "carla", Owns: []string{"mobile"}}, ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("team owner must not approve high risk")
	}
	if _, err := s.Approve(p.ID, Approver{ID: "admin", Admin: true}, ""); err != nil {
		t.Fatal(err)
	}
	// Overriding a required org skill in a personal layer is high risk, never auto-published.
	p, err = s.Propose(ana, "user:ana", "review-pr", skillMD("review-pr", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Risk != skills.RiskHigh || p.Status != StatusPending {
		t.Fatalf("override of required skill must be pending high risk, got %s %s", p.Status, p.Risk)
	}
	list, _ := s.List(StatusPending)
	if len(list) != 1 {
		t.Fatalf("want 1 pending, got %d", len(list))
	}
}
