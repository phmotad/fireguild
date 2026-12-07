package cards

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/identity"
)

func TestFindRefs(t *testing.T) {
	for in, want := range map[string]string{
		"feat/APP-12-retry":            "APP-12",
		"feat/app-12-retry":            "APP-12",
		"APP-1 and app-1, then OPS-20": "APP-1,OPS-20",
		"1APP-3 APP-1234567890":        "",
		"utf-8 is not a card":          "UTF-8",
		"bugfix/APP-7_typo":            "APP-7",
		"main":                         "",
	} {
		if got := strings.Join(FindRefs(in), ","); got != want {
			t.Errorf("FindRefs(%q) = %q, want %q", in, got, want)
		}
	}
	if got := strings.Join(closingRefs("Related to APP-2.\nCloses APP-3, fixes: app-4; resolved APP-5"), ","); got != "APP-3,APP-4,APP-5" {
		t.Errorf("closing: %s", got)
	}
}

func TestLinks(t *testing.T) {
	s, who := setup(t)
	ctx := context.Background()
	ana, bob, gus := who("ana"), who("bob"), who("gus")
	c1, err := s.Create(ctx, ana, "", Input{Project: "app", Title: "Retry payments", Column: "In progress"})
	must(t, err)
	c2, err := s.Create(ctx, ana, "", Input{Project: "app", Title: "Faster search", Column: "Review"})
	must(t, err)
	secret, err := s.Create(ctx, bob, "", Input{Project: "vault", Title: "Rotate keys"})
	must(t, err)

	pr := PullRequest{Provider: "github", Key: "github|github.com/acme/app|42", Repo: "github.com/acme/app", Number: 42,
		Title: "Retry payments", Body: "Related to APP-2. Closes APP-99.", URL: "https://github.com/acme/app/pull/42",
		Branch: "feat/app-1-retry", State: StateOpen, Actor: "ana-gh"}
	linked, err := s.LinkPR(ctx, "acme", pr)
	must(t, err)
	if strings.Join(linked, ",") != "APP-1" {
		t.Fatalf("linked: %v (APP-2 is only mentioned, APP-99 does not exist)", linked)
	}
	_, err = s.LinkPR(ctx, "acme", pr) // a push: nothing new
	must(t, err)
	d, err := s.Get(ctx, gus, "APP-1", "")
	must(t, err)
	if len(d.Links) != 2 || d.Links[0].Kind != LinkPR || d.Links[0].State != StateOpen || d.Links[0].URL != pr.URL ||
		d.Links[1].Kind != LinkBranch || d.Links[1].Key != "feat/app-1-retry" {
		t.Fatalf("links: %+v", d.Links)
	}
	if len(d.Activity) != 2 || d.Activity[0].Action != "linked" || d.Activity[0].Client != "github" || d.Activity[0].Actor != "ana-gh" {
		t.Fatalf("activity: %+v", d.Activity)
	}

	// Merged: the card goes to the first done column.
	pr.State, pr.Actor = StateMerged, "bob-gh"
	_, err = s.LinkPR(ctx, "acme", pr)
	must(t, err)
	d, err = s.Get(ctx, ana, "APP-1", "")
	must(t, err)
	if d.Column != "Done" || !d.Done || d.Links[0].State != StateMerged || d.Activity[0].Action != "moved" ||
		d.Activity[0].Detail != "In progress → Done" || d.Activity[1].Action != "merged" {
		t.Fatalf("merged: %+v", d)
	}

	// Where merged cards go is the maintainers' call.
	if err := s.SetMergeColumn(ctx, ana, "app", ""); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("member sets merge column: %v", err)
	}
	must(t, s.SetMergeColumn(ctx, bob, "app", ""))
	closed := PullRequest{Provider: "gitlab", Key: "gitlab|gitlab.com/acme/app|7", Number: 7, Title: "APP-2: faster search", State: StateMerged, Actor: "bob"}
	_, err = s.LinkPR(ctx, "acme", closed)
	must(t, err)
	if got, _ := s.Get(ctx, ana, c2.Ref, ""); got.Column != "Review" || got.Links[0].State != StateMerged {
		t.Fatalf("left where it was: %+v", got)
	}
	must(t, s.SetMergeColumn(ctx, bob, "app", "in progress"))
	if v, _ := s.MergeColumn(ctx, ana, "app"); v != "in-progress" {
		t.Fatalf("merge column: %q", v)
	}
	if err := s.SetMergeColumn(ctx, bob, "app", "Later"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown column: %v", err)
	}

	// Sessions link to the card their branch names, if the person can read it.
	cards, err := s.LinkSession(ctx, ana, "claude-code", "s-1", "github.com/acme/app", "feat/APP-2-search")
	must(t, err)
	if len(cards) != 1 || cards[0].Ref != c2.Ref {
		t.Fatalf("session cards: %+v", cards)
	}
	_, err = s.LinkSession(ctx, ana, "claude-code", "s-1", "github.com/acme/app", "feat/APP-2-search")
	must(t, err)
	d, err = s.Get(ctx, ana, c2.Ref, "")
	must(t, err)
	sessions := 0
	for _, a := range d.Activity {
		if a.Action == "session" {
			sessions++
		}
	}
	if sessions != 1 || d.Activity[0].Actor != "ana" || d.Activity[0].Detail != "on feat/APP-2-search" {
		t.Fatalf("session activity once: %+v", d.Activity)
	}
	var kinds []string
	for _, l := range d.Links {
		kinds = append(kinds, l.Kind+":"+l.Key)
	}
	if strings.Join(kinds, " ") != "pr:gitlab|gitlab.com/acme/app|7 branch:feat/APP-2-search session:s-1" {
		t.Fatalf("links: %v", kinds)
	}
	if cards, err := s.LinkSession(ctx, ana, "claude-code", "s-2", "", "fix/"+secret.Ref+"-keys"); err != nil || len(cards) != 0 {
		t.Fatalf("private project: %+v %v", cards, err)
	}
	if cards, err := s.LinkSession(ctx, ana, "claude-code", "s-3", "", "main"); err != nil || cards != nil {
		t.Fatalf("default branch: %+v %v", cards, err)
	}
	_ = c1
}
