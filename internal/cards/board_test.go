package cards

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/tenant"
)

func TestBoard(t *testing.T) {
	s, who := setup(t)
	ctx := context.Background()
	ana := who("ana")
	var refs []string
	for _, title := range []string{"One", "Two", "Three"} {
		c, err := s.Create(ctx, ana, "", Input{Project: "app", Title: title, Column: "To do"})
		must(t, err)
		refs = append(refs, c.Ref)
	}
	order := func(column string) string {
		t.Helper()
		list, err := s.List(ctx, ana, Filter{Project: "app", Column: column})
		must(t, err)
		var out []string
		for _, c := range list {
			out = append(out, c.Title)
		}
		return strings.Join(out, ",")
	}
	changes, stop := s.Subscribe("acme", "app")
	defer stop()
	heard := func() bool {
		select {
		case <-changes:
			return true
		case <-time.After(time.Second):
			return false
		}
	}

	// Reorder within a column, then move across columns to a place.
	_, err := s.Update(ctx, ana, "", refs[2], "", Patch{Before: ptr(refs[0])})
	must(t, err)
	if got := order("to do"); got != "Three,One,Two" || !heard() {
		t.Fatalf("reordered: %s", got)
	}
	_, err = s.Update(ctx, ana, "", refs[1], "", Patch{Before: ptr(refs[0])})
	must(t, err)
	if got := order("to do"); got != "Three,Two,One" {
		t.Fatalf("between: %s", got)
	}
	_, err = s.Update(ctx, ana, "", refs[0], "", Patch{Column: ptr("In progress"), Before: ptr("")})
	must(t, err)
	c, err := s.Create(ctx, ana, "", Input{Project: "app", Title: "Four", Column: "In progress"})
	must(t, err)
	_, err = s.Update(ctx, ana, "", c.Ref, "", Patch{Column: ptr("in progress"), Before: ptr(refs[0])})
	must(t, err)
	if got := order("in progress"); got != "Four,One" {
		t.Fatalf("placed: %s", got)
	}
	d, err := s.Get(ctx, ana, refs[0], "")
	must(t, err)
	if d.Activity[0].Action != "moved" || d.Activity[0].Detail != "To do → In progress" {
		t.Fatalf("activity of a move: %+v", d.Activity)
	}
	if _, err := s.Update(ctx, ana, "", refs[1], "", Patch{Before: ptr(c.Ref)}); err == nil {
		t.Fatal("before a card of another column")
	}

	// Badges: branch, pull request and the sessions working now.
	for len(changes) > 0 {
		<-changes
	}
	_, err = s.LinkPR(ctx, "acme", PullRequest{Provider: "github", Key: "github|x|8", Number: 8, Title: "One", Branch: "feat/" + refs[0] + "-one", State: StateOpen})
	must(t, err)
	if !heard() {
		t.Fatal("a linked pull request changes the board")
	}
	_, err = s.LinkSession(ctx, ana, "claude-code", "live-1", "", "feat/"+refs[0]+"-one")
	must(t, err)
	_, err = s.LinkSession(ctx, ana, "claude-code", "old-1", "", "feat/"+refs[1]+"-two")
	must(t, err)
	now := time.Now().Unix()
	for _, ev := range []struct {
		session, typ string
		ts           int64
	}{{"live-1", "SessionStart", now - 60}, {"old-1", "SessionStart", now - 7200}, {"live-2", "SessionStart", now}} {
		_, err := s.db.ExecContext(admin, `INSERT INTO memory_events(org, user_id, client, session_id, project, type, payload, ts) VALUES('acme','ana','claude-code',$1,'app',$2,'{}',$3)`,
			ev.session, ev.typ, ev.ts)
		must(t, err)
	}
	b, err := s.Board(ctx, ana, "app")
	must(t, err)
	one := b[1]
	if one == nil || one.Branch != "feat/"+refs[0]+"-one" || one.PR == nil || one.PR.State != StateOpen || strings.Join(one.Working, ",") != "ana" {
		t.Fatalf("board of %s: %+v", refs[0], one)
	}
	if two := b[2]; two != nil && len(two.Working) > 0 {
		t.Fatalf("an idle session is not working: %+v", two)
	}
	_, err = s.db.ExecContext(admin, `INSERT INTO memory_events(org, user_id, client, session_id, project, type, payload, ts) VALUES('acme','ana','claude-code','live-1','app','SessionEnd','{}',$1)`, now)
	must(t, err)
	must(t, s.SessionTouched(ctx, "acme", "ana", "live-1"))
	if !heard() {
		t.Fatal("a session that ends changes the board")
	}
	if b, _ = s.Board(ctx, ana, "app"); len(b[1].Working) != 0 {
		t.Fatalf("ended: %+v", b[1])
	}
	if _, err := s.Board(ctx, who("gus"), "vault"); err != ErrNotFound {
		t.Fatalf("private board: %v", err)
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
