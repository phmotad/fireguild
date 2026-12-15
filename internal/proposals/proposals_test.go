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
		AutoPublishLow: func() bool { return true },
	}
}

func skillMD(name string, extra string) map[string][]byte {
	return map[string][]byte{"SKILL.md": []byte("---\nname: " + name + "\ndescription: Use for " + name + "\n" + extra + "---\nSteps.\n")}
}

func person(id, orgRole string, teams map[string]string, projects map[string]string, scopes ...string) identity.Principal {
	if len(scopes) == 0 {
		scopes = identity.DefaultScopes
	}
	return identity.Principal{Org: "acme", UserID: id, Kind: identity.KindPerson, OrgRole: orgRole,
		Teams: teams, Projects: projects, Scopes: scopes}
}

var (
	review = []string{identity.ScopeSkillsRead, identity.ScopeSkillsPropose, identity.ScopeSkillsReview}
	ana    = person("ana", identity.RoleMember, map[string]string{"mobile": identity.TeamMember},
		map[string]string{"app": identity.ProjectContributor, "site": identity.ProjectReader})
	carla = person("carla", identity.RoleMember, map[string]string{"mobile": identity.TeamMaintainer},
		map[string]string{"app": identity.ProjectMaintainer}, review...)
	bob   = person("bob", identity.RoleMember, map[string]string{"web": identity.TeamMaintainer}, nil, review...)
	admin = person("root", identity.RoleAdmin, nil, nil, review...)
)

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

func TestTeamProposalNeedsMaintainer(t *testing.T) {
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
	if _, err := s.Approve(p.ID, bob, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("maintainer of another team must not approve, got %v", err)
	}
	p, err = s.Approve(p.ID, carla, "ok")
	if err != nil || p.Status != StatusPublished {
		t.Fatalf("approve failed: %v", err)
	}
	if len(s.Catalog.Effective(skills.Viewer{UserID: "ana", Teams: []string{"mobile"}})) != 1 {
		t.Fatal("approved skill should be served")
	}
	if _, err := s.Approve(p.ID, admin, ""); err == nil {
		t.Fatal("deciding twice must fail")
	}
}

func TestProjectLayer(t *testing.T) {
	s := newService(t)
	if _, err := s.Propose(ana, "project:site", "deploy-site", skillMD("deploy-site", ""), ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a reader must not propose in the project, got %v", err)
	}
	p, err := s.Propose(ana, "project:app", "release-app", skillMD("release-app", ""), "")
	if err != nil || p.Status != StatusPending {
		t.Fatalf("contributor proposal should be pending: %v %+v", err, p)
	}
	if _, err := s.Approve(p.ID, bob, ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("someone without the maintainer role in the project must not approve")
	}
	if _, err := s.Approve(p.ID, carla, ""); err != nil {
		t.Fatal(err)
	}
	inApp := skills.Viewer{UserID: "ana", Project: "app"}
	if len(s.Catalog.Effective(inApp)) != 1 || len(s.Catalog.Effective(skills.Viewer{UserID: "ana"})) != 0 {
		t.Fatal("project skills are served only inside their project")
	}
}

func TestOwnProposalsAndScopes(t *testing.T) {
	s := newService(t)
	p, err := s.Propose(carla, "team:mobile", "own-skill", skillMD("own-skill", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	noReview := carla
	noReview.UserID, noReview.Scopes = "carla2", identity.DefaultScopes
	if _, err := s.Approve(p.ID, noReview, ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("a token without skills:review must not approve")
	}
	readOnly := ana
	readOnly.Scopes = []string{identity.ScopeSkillsRead}
	if _, err := s.Propose(readOnly, "user:ana", "x-skill", skillMD("x-skill", ""), ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("a token without skills:propose must not propose")
	}
	if _, err := s.Approve(p.ID, System{ID: "cli"}, ""); err != nil {
		t.Fatal(err)
	}
	// A maintainer of the layer approves their own proposal.
	own, err := s.Propose(carla, "team:mobile", "own-other", skillMD("own-other", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Approve(own.ID, carla, ""); err != nil || got.Status != StatusPublished || got.DecidedBy != carla.UserID {
		t.Fatalf("the layer's maintainer approves their own proposal: %+v %v", got, err)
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
	guest := person("gus", identity.RoleGuest, nil, nil)
	if _, err := s.Propose(guest, "org", "x-skill", skillMD("x-skill", ""), ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("guests must not propose org skills")
	}
	p, err := s.Propose(ana, "org", "review-pr", skillMD("review-pr", "required: true\n"), "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Risk != skills.RiskHigh || p.Status != StatusPending {
		t.Fatalf("org proposal must be pending high risk, got %s %s", p.Status, p.Risk)
	}
	if _, err := s.Approve(p.ID, carla, ""); !errors.Is(err, ErrForbidden) {
		t.Fatal("team maintainer must not approve high risk")
	}
	if _, err := s.Approve(p.ID, admin, ""); err != nil {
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

func TestRemoval(t *testing.T) {
	s := newService(t)
	p, err := s.Propose(ana, "team:mobile", "release-app", skillMD("release-app", ""), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(p.ID, carla, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProposeRemoval(ana, "team:mobile", "no-such-skill", ""); err == nil {
		t.Fatal("removing a skill that does not exist fails")
	}
	if _, err := s.ProposeRemoval(bob, "team:mobile", "release-app", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("only who may propose to the layer proposes a removal: %v", err)
	}

	// A team skill: the removal waits for a maintainer, like any change.
	r, err := s.ProposeRemoval(ana, "team:mobile", "release-app", "nobody uses it")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusPending || r.Risk != skills.RiskMedium || !r.Remove || len(r.Files) != 0 {
		t.Fatalf("want a pending medium-risk removal: %+v", r)
	}
	if s.Catalog.Find(mustLayer(t, "team:mobile"), "release-app") == nil {
		t.Fatal("the skill stays until the removal is approved")
	}
	if _, err := s.Approve(r.ID, bob, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("bob does not maintain team:mobile: %v", err)
	}
	if r, err = s.Approve(r.ID, carla, "ok"); err != nil || r.Status != StatusPublished {
		t.Fatalf("approve removal: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(s.Repo.Dir, "teams", "mobile", "release-app")); !os.IsNotExist(err) {
		t.Fatalf("the directory is gone from main: %v", err)
	}
	if s.Catalog.Find(mustLayer(t, "team:mobile"), "release-app") != nil {
		t.Fatal("the removed skill is no longer served")
	}
	ev, err := s.Audit.Read(func(e audit.Event) bool { return e.Action == "skill.remove" && e.Target == r.ID }, 1)
	if err != nil || len(ev) != 1 || ev[0].Actor != "carla" {
		t.Fatalf("the audit log records the removal: %+v %v", ev, err)
	}

	// A personal skill goes at once under the low-risk policy.
	if _, err := s.Propose(ana, "user:ana", "my-notes", skillMD("my-notes", ""), ""); err != nil {
		t.Fatal(err)
	}
	if r, err = s.ProposeRemoval(ana, "user:ana", "my-notes", ""); err != nil || r.Status != StatusPublished || r.Risk != skills.RiskLow {
		t.Fatalf("personal removal is published by policy: %+v %v", r, err)
	}

	// Org and required skills are high risk.
	if p, err = s.Propose(admin, "org", "house-style", skillMD("house-style", ""), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(p.ID, admin, ""); err != nil {
		t.Fatal(err)
	}
	if r, err = s.ProposeRemoval(admin, "org", "house-style", ""); err != nil || r.Risk != skills.RiskHigh {
		t.Fatalf("org removal is high risk: %+v %v", r, err)
	}
}
