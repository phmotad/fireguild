package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func seed(t *testing.T) *Store {
	t.Helper()
	s, err := Open(pgtest.URL(t))
	must(t, err)
	t.Cleanup(func() { s.Close() })
	for _, u := range []User{{ID: "root", Superadmin: true}, {ID: "ana"}, {ID: "bia"}, {ID: "gus"}, {ID: "rev-bot", Kind: identity.KindService}} {
		_, err := s.CreateUser(u)
		must(t, err)
	}
	_, err = s.CreateOrg(Org{Slug: "acme", AutoPublishLow: true}, "root")
	must(t, err)
	must(t, s.SetMember("acme", "ana", identity.RoleMember))
	must(t, s.SetMember("acme", "bia", identity.RoleMember))
	must(t, s.SetMember("acme", "gus", identity.RoleGuest))
	must(t, s.SetMember("acme", "rev-bot", identity.RoleMember))
	must(t, s.CreateTeam("acme", "mobile", "Mobile"))
	must(t, s.SetTeamMember("acme", "mobile", "bia", identity.TeamMaintainer))
	_, err = s.CreateProject(Project{Org: "acme", Slug: "app", Repos: []string{"git@github.com:Acme/App.git"}})
	must(t, err)
	_, err = s.CreateProject(Project{Org: "acme", Slug: "secret", Visibility: identity.VisibilityPrivate})
	must(t, err)
	must(t, s.Grant("acme", "secret", "team:mobile", identity.ProjectMaintainer))
	must(t, s.Grant("acme", "app", "user:gus", identity.ProjectReader))
	return s
}

func TestProjectRoles(t *testing.T) {
	s := seed(t)
	cases := []struct {
		user string
		want map[string]string
	}{
		{"root", map[string]string{"app": "maintainer", "secret": "maintainer"}},
		{"ana", map[string]string{"app": "contributor"}},
		{"bia", map[string]string{"app": "contributor", "secret": "maintainer"}},
		{"gus", map[string]string{"app": "reader"}},
	}
	for _, c := range cases {
		p, err := s.Principal("acme", c.user)
		must(t, err)
		if len(p.Projects) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.user, p.Projects, c.want)
		}
		for k, v := range c.want {
			if p.Projects[k] != v {
				t.Fatalf("%s: got %v, want %v", c.user, p.Projects, c.want)
			}
		}
	}
	must(t, s.UpdateProject("acme", "app", identity.VisibilityPrivate, identity.ProjectReader))
	p, _ := s.Principal("acme", "ana")
	if len(p.Projects) != 0 {
		t.Fatalf("ana must lose access to a private project without a grant, got %v", p.Projects)
	}
}

func TestTokens(t *testing.T) {
	s := seed(t)
	ctx := context.Background()
	plain, tok, err := s.CreateToken(TokenRequest{Org: "acme", UserID: "ana", Name: "laptop"})
	must(t, err)
	p, err := s.ResolveToken(ctx, identity.HashToken(plain))
	must(t, err)
	if p.UserID != "ana" || p.TokenID != tok.ID || !p.HasScope(identity.ScopeSkillsPropose) || p.HasScope(identity.ScopeSkillsReview) {
		t.Fatalf("unexpected principal %+v", p)
	}

	if _, _, err := s.CreateToken(TokenRequest{Org: "acme", UserID: "ana", Scopes: []string{identity.ScopeAdmin}}); err == nil {
		t.Fatal("a member must not get the admin scope")
	}
	if _, _, err := s.CreateToken(TokenRequest{Org: "acme", UserID: "ana", Scopes: []string{"skills:everything"}}); err == nil {
		t.Fatal("unknown scopes must be rejected")
	}

	pinned, _, err := s.CreateToken(TokenRequest{Org: "acme", UserID: "bia", Project: "app"})
	must(t, err)
	p, err = s.ResolveToken(ctx, identity.HashToken(pinned))
	must(t, err)
	if p.PinnedProject != "app" || len(p.Projects) != 1 || p.Projects["app"] == "" {
		t.Fatalf("pinned token must only reach its project, got %+v", p)
	}

	short, _, err := s.CreateToken(TokenRequest{Org: "acme", UserID: "rev-bot", TTL: time.Hour, Scopes: []string{identity.ScopeSkillsRead}})
	must(t, err)
	s.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := s.ResolveToken(ctx, identity.HashToken(short)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("expired tokens must not resolve")
	}
	s.now = time.Now

	must(t, s.RevokeToken(tok.ID))
	if _, err := s.ResolveToken(ctx, identity.HashToken(plain)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("revoked tokens must not resolve")
	}
	must(t, s.SetUserDisabled("bia", true))
	if _, err := s.ResolveToken(ctx, identity.HashToken(pinned)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("disabling a user must revoke their tokens")
	}
}

func TestInvariants(t *testing.T) {
	s := seed(t)
	if err := s.SetMember("acme", "root", identity.RoleAdmin); err == nil {
		t.Fatal("the last owner must not be demoted")
	}
	if err := s.RemoveMember("acme", "root"); err == nil {
		t.Fatal("the last owner must not be removed")
	}
	if err := s.SetMember("acme", "rev-bot", identity.RoleOwner); err == nil {
		t.Fatal("service accounts cannot be owners")
	}
	if err := s.SetTeamMember("acme", "mobile", "nobody", identity.TeamMember); err == nil {
		t.Fatal("team members must be org members")
	}
	if err := s.AddRepo("acme", "secret", "https://github.com/acme/app"); err == nil {
		t.Fatal("a repository belongs to one project")
	}
	got, err := s.ProjectByRepo("acme", "https://GitHub.com/acme/app.git")
	if err != nil || got != "app" {
		t.Fatalf("repo lookup: %q %v", got, err)
	}
	must(t, s.RemoveMember("acme", "ana"))
	if _, err := s.Principal("acme", "ana"); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed members have no access")
	}
}

func TestNormalizeRepo(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:Acme/Site.git":                   "github.com/acme/site",
		"https://github.com/acme/site":                   "github.com/acme/site",
		"https://user@dev.azure.com/acme/proj/_git/site": "dev.azure.com/acme/proj/_git/site",
		"ssh://git@ssh.dev.azure.com/v3/acme/proj/site":  "ssh.dev.azure.com/v3/acme/proj/site",
		"  https://gitlab.com/group/sub/repo.git/  ":     "gitlab.com/group/sub/repo",
		"not-a-repo": "",
	} {
		if got := NormalizeRepo(in); got != want {
			t.Errorf("NormalizeRepo(%q) = %q, want %q", in, got, want)
		}
	}
}
