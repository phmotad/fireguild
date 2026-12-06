package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

func TestPasswordsAndInvites(t *testing.T) {
	s := seed(t)
	if err := s.SetPassword("ana", "short"); err == nil {
		t.Fatal("short passwords must be refused")
	}
	if _, err := s.CreateInvite("rev-bot", time.Hour); err == nil {
		t.Fatal("service accounts do not log in")
	}
	code, err := s.CreateInvite("ana", time.Hour)
	must(t, err)
	if _, err := s.UseInvite(code, "a good long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UseInvite(code, "another good password"); err == nil {
		t.Fatal("invites work once")
	}
	if u, err := s.CheckPassword("ana", "a good long password"); err != nil || u.ID != "ana" {
		t.Fatalf("login: %v", err)
	}
	if _, err := s.CheckPassword("ana", "wrong password!!"); !errors.Is(err, ErrBadLogin) {
		t.Fatal("wrong passwords fail")
	}
	if _, err := s.CheckPassword("nobody", "whatever password"); !errors.Is(err, ErrBadLogin) {
		t.Fatal("unknown users fail the same way")
	}
	must(t, s.SetUserDisabled("ana", true))
	if _, err := s.CheckPassword("ana", "a good long password"); !errors.Is(err, ErrBadLogin) {
		t.Fatal("disabled users cannot log in")
	}
}

func TestOAuthTokens(t *testing.T) {
	s := seed(t)
	s.Resource = "https://guild.example.com/mcp"
	ctx := context.Background()
	g := AuthGrant{ClientID: "fgc_x", RedirectURI: "http://127.0.0.1/cb", Challenge: "c", UserID: "ana", Org: "acme",
		Scopes: identity.DefaultScopes, Resource: s.Resource}
	if _, err := s.CreateCode(AuthGrant{UserID: "ana", Org: "acme", Scopes: []string{identity.ScopeAdmin}}, time.Minute); err == nil {
		t.Fatal("a member cannot be granted the admin scope")
	}
	if _, err := s.CreateCode(AuthGrant{UserID: "ana", Org: "acme", Scopes: identity.DefaultScopes, Project: "secret"}, time.Minute); err == nil {
		t.Fatal("a code cannot pin a project the user cannot access")
	}
	code, err := s.CreateCode(g, time.Minute)
	must(t, err)
	got, err := s.ConsumeCode(code)
	must(t, err)
	pair, err := s.IssueTokens(got, CodeFamily(code))
	must(t, err)

	if _, err := s.ResolveToken(ctx, identity.HashToken(pair.Access)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveToken(ctx, identity.HashToken(pair.Refresh)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("refresh tokens are not access tokens")
	}
	s.Resource = "https://other.example.com/mcp"
	if _, err := s.ResolveToken(ctx, identity.HashToken(pair.Access)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("a token bound to another resource is refused")
	}
	s.Resource = "https://guild.example.com/mcp"

	// Replaying the code revokes what it produced.
	if _, err := s.ConsumeCode(code); !errors.Is(err, ErrInvalidGrant) {
		t.Fatal("codes are single use")
	}
	if _, err := s.ResolveToken(ctx, identity.HashToken(pair.Access)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("a replayed code revokes its tokens")
	}

	// Refresh rotation and reuse detection.
	code, _ = s.CreateCode(g, time.Minute)
	got, _ = s.ConsumeCode(code)
	pair, err = s.IssueTokens(got, CodeFamily(code))
	must(t, err)
	if _, err := s.Refresh(pair.Refresh, "another-client", ""); !errors.Is(err, ErrInvalidGrant) {
		t.Fatal("a refresh token belongs to its client")
	}
	next, err := s.Refresh(pair.Refresh, "fgc_x", s.Resource)
	must(t, err)
	if _, err := s.ResolveToken(ctx, identity.HashToken(next.Access)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(pair.Refresh, "fgc_x", ""); !errors.Is(err, ErrInvalidGrant) {
		t.Fatal("an old refresh token is refused")
	}
	if _, err := s.ResolveToken(ctx, identity.HashToken(next.Access)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("reusing an old refresh token revokes the whole family")
	}

	// Expired codes fail; revocation by value ends a family.
	code, _ = s.CreateCode(g, time.Minute)
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if _, err := s.ConsumeCode(code); !errors.Is(err, ErrInvalidGrant) {
		t.Fatal("expired codes fail")
	}
	s.now = time.Now
	code, _ = s.CreateCode(g, time.Minute)
	got, _ = s.ConsumeCode(code)
	pair, _ = s.IssueTokens(got, CodeFamily(code))
	must(t, s.RevokeByValue(pair.Refresh))
	if _, err := s.ResolveToken(ctx, identity.HashToken(pair.Access)); !errors.Is(err, identity.ErrUnknownToken) {
		t.Fatal("revoking the refresh token ends the session")
	}
}
