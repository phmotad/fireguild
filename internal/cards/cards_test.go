package cards

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

// Org acme: owner bob, members ana and carl, guest gus (reader of app);
// project app (internal) and vault (private).
func setup(t *testing.T) (*Service, func(string) identity.Principal) {
	t.Helper()
	st, err := store.Open(pgtest.URL(t))
	must(t, err)
	t.Cleanup(func() { st.Close() })
	for _, id := range []string{"ana", "bob", "carl", "gus"} {
		_, err := st.CreateUser(store.User{ID: id})
		must(t, err)
	}
	_, err = st.CreateOrg(store.Org{Slug: "acme"}, "bob")
	must(t, err)
	must(t, st.SetMember("acme", "ana", identity.RoleMember))
	must(t, st.SetMember("acme", "carl", identity.RoleMember))
	must(t, st.SetMember("acme", "gus", identity.RoleGuest))
	for _, p := range []store.Project{{Org: "acme", Slug: "app"}, {Org: "acme", Slug: "vault", Visibility: identity.VisibilityPrivate}, {Org: "acme", Slug: "app-2"}} {
		_, err = st.CreateProject(p)
		must(t, err)
	}
	must(t, st.Grant("acme", "app", "user:gus", identity.ProjectReader))
	who := func(user string) identity.Principal {
		p, err := st.Principal("acme", user)
		must(t, err)
		return p
	}
	return New(st.DB(), redact.Default), who
}

func TestCards(t *testing.T) {
	s, who := setup(t)
	ctx := context.Background()
	ana, bob, gus := who("ana"), who("bob"), who("gus")

	c, err := s.Create(ctx, ana, "claude-code", Input{Project: "app", Title: "  Retry   failed payments ", Assignee: "me",
		Labels: []string{"Checkout", "bug", "bug"}, Body: "Use the key sk-proj-abcdefghijklmnopqrstuvwx0123 for the test account."})
	must(t, err)
	if c.Ref != "APP-1" || c.Title != "Retry failed payments" || c.Column != "Backlog" || c.Assignee != "ana" ||
		strings.Join(c.Labels, ",") != "bug,checkout" || strings.Contains(c.Body, "sk-proj") {
		t.Fatalf("created: %+v", c)
	}
	c2, err := s.Create(ctx, ana, "", Input{Project: "app", Title: "Faster search", Column: "to DO"})
	must(t, err)
	if c2.Ref != "APP-2" || c2.Column != "To do" {
		t.Fatalf("second: %+v", c2)
	}

	// Refusals and mistakes.
	if _, err := s.Create(ctx, gus, "", Input{Project: "app", Title: "x"}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("reader creates: %v", err)
	}
	if _, err := s.Create(ctx, ana, "", Input{Project: "vault", Title: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private project: %v", err)
	}
	for in, want := range map[*Input]string{
		{Project: "app", Title: "x", Column: "Later"}:         "columns: Backlog, To do, In progress, Review, Done",
		{Project: "app", Title: "x", Assignee: "mallory"}:     "not a member",
		{Project: "app", Title: "x", Labels: []string{"a b"}}: "label",
		{Project: "app", Title: " "}:                          "title",
		{Project: "", Title: "x"}:                             "which project",
	} {
		if _, err := s.Create(ctx, ana, "", *in); !errors.Is(err, ErrInvalid) && !strings.Contains(fmtErr(err), want) || !strings.Contains(fmtErr(err), want) {
			t.Errorf("%+v: %v", *in, err)
		}
	}

	// Moving, assigning, labels and history.
	u, err := s.Update(ctx, ana, "cursor", "app-1", "", Patch{Column: ptr("In progress"), Assignee: ptr("carl"), Labels: ptr([]string{"bug"})})
	must(t, err)
	if u.Column != "In progress" || u.Assignee != "carl" || strings.Join(u.Labels, ",") != "bug" || u.UpdatedBy != "ana" {
		t.Fatalf("updated: %+v", u)
	}
	if same, err := s.Update(ctx, ana, "", "#1", "app", Patch{Column: ptr("in-progress")}); err != nil || same.UpdatedAt != u.UpdatedAt {
		t.Fatalf("no change: %v %+v", err, same)
	}
	d, err := s.Get(ctx, gus, "APP-1", "")
	must(t, err)
	var acts []string
	for _, a := range d.Activity {
		acts = append(acts, a.Action+":"+a.Detail)
	}
	if got := strings.Join(acts, "|"); got != "moved:Backlog → In progress|assigned:carl|labeled:bug|created:in Backlog" && got != "labeled:bug|assigned:carl|moved:Backlog → In progress|created:in Backlog" {
		t.Fatalf("activity: %s", got)
	}
	if d.Activity[0].Client != "cursor" {
		t.Fatalf("client: %+v", d.Activity[0])
	}
	if _, err := s.Update(ctx, gus, "", "APP-1", "", Patch{Title: ptr("x")}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("reader updates: %v", err)
	}
	if _, err := s.Get(ctx, ana, "ZZZ-1", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}

	// Lists.
	vault, err := s.Create(ctx, bob, "", Input{Project: "vault", Title: "Rotate keys"})
	must(t, err)
	if vault.Ref != "VAULT-1" {
		t.Fatalf("vault: %+v", vault)
	}
	refs := func(p identity.Principal, f Filter) string {
		t.Helper()
		list, err := s.List(ctx, p, f)
		must(t, err)
		var out []string
		for _, c := range list {
			out = append(out, c.Ref)
		}
		return strings.Join(out, ",")
	}
	for name, tc := range map[string]struct {
		p    identity.Principal
		f    Filter
		want string
	}{
		"ana, all projects": {ana, Filter{}, "APP-2,APP-1"},
		"bob, all projects": {bob, Filter{}, "APP-2,APP-1,VAULT-1"},
		"assigned to carl":  {ana, Filter{Project: "app", Assignee: "carl"}, "APP-1"},
		"nobody's":          {ana, Filter{Project: "app", Assignee: "none"}, "APP-2"},
		"label":             {gus, Filter{Project: "app", Label: "BUG"}, "APP-1"},
		"text":              {ana, Filter{Project: "app", Text: "search"}, "APP-2"},
		"column":            {ana, Filter{Project: "app", Column: "in progress"}, "APP-1"},
	} {
		if got := refs(tc.p, tc.f); got != tc.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	_, err = s.Update(ctx, ana, "", "APP-2", "", Patch{Column: ptr("Done")})
	must(t, err)
	if got := refs(ana, Filter{Project: "app", Open: true}); got != "APP-1" {
		t.Fatalf("open: %s", got)
	}
	_, err = s.Update(ctx, ana, "", "APP-2", "", Patch{Archived: ptr(true)})
	must(t, err)
	if got, arch := refs(ana, Filter{Project: "app"}), refs(ana, Filter{Project: "app", Archived: true}); got != "APP-1" || arch != "APP-2" {
		t.Fatalf("archived: %s / %s", got, arch)
	}

	// Columns: only maintainers and admins; a column keeps its cards by name.
	if err := s.SetColumns(ctx, ana, "app", []ColumnInput{{Name: "Todo"}}); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("member sets columns: %v", err)
	}
	if err := s.SetColumns(ctx, bob, "app", []ColumnInput{{Name: "In progress"}, {Name: "Shipped", Done: true}}); err == nil || !strings.Contains(err.Error(), "Done has 1 cards") {
		t.Fatalf("drop a column with cards: %v", err)
	}
	must(t, s.SetColumns(ctx, bob, "app", []ColumnInput{{Name: "Backlog"}, {Name: "IN PROGRESS"}, {Name: "Done", Done: true}, {Name: "Blocked"}}))
	cols, err := s.Columns(ctx, gus, "app")
	must(t, err)
	var names []string
	for _, c := range cols {
		names = append(names, c.Name+":"+c.ID)
	}
	if got := strings.Join(names, ","); got != "Backlog:backlog,IN PROGRESS:in-progress,Done:done,Blocked:blocked" {
		t.Fatalf("columns: %s", got)
	}
	if c, err := s.Get(ctx, ana, "APP-1", ""); err != nil || c.Column != "IN PROGRESS" {
		t.Fatalf("card kept its column: %v %+v", err, c)
	}

	// Keys.
	if err := s.SetKey(ctx, bob, "app", "SHOP"); err == nil || !strings.Contains(err.Error(), "has cards") {
		t.Fatalf("key with cards: %v", err)
	}
	if key, err := s.Key(ctx, ana, "app-2"); err != nil || key != "APP2" {
		t.Fatalf("derived key: %v %s", err, key)
	}
	if err := s.SetKey(ctx, bob, "app-2", "app"); err == nil || !strings.Contains(err.Error(), "another project") {
		t.Fatalf("taken key: %v", err)
	}
	must(t, s.SetKey(ctx, bob, "app-2", "web"))
	c3, err := s.Create(ctx, ana, "", Input{Project: "app-2", Title: "Landing page"})
	must(t, err)
	if c3.Ref != "WEB-1" {
		t.Fatalf("new key: %+v", c3)
	}
}

func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestDeriveKey(t *testing.T) {
	for slug, want := range map[string]string{"app": "APP", "checkout-api": "CHECKO", "1st": "P1ST", "a": "AX", "web_2": "WEB2"} {
		if got := deriveKey(slug); got != want || !keyRE.MatchString(got) {
			t.Errorf("%s: %s", slug, got)
		}
	}
}
