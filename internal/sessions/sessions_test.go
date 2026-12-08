package sessions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
	"github.com/phmotad/fireguild/internal/tenant"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Org acme: owner bob, members ana and carl, guest gus; project app
// (internal, ana is its maintainer) and vault (private).
func TestSessions(t *testing.T) {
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
	for _, p := range []store.Project{{Org: "acme", Slug: "app"}, {Org: "acme", Slug: "vault", Visibility: identity.VisibilityPrivate}} {
		_, err = st.CreateProject(p)
		must(t, err)
	}
	must(t, st.Grant("acme", "app", "user:ana", identity.ProjectMaintainer))
	who := func(user string) identity.Principal {
		p, err := st.Principal("acme", user)
		must(t, err)
		return p
	}
	ctx := context.Background()
	db := st.DB()
	event := func(user, session, project, typ, payload string, ts int64) {
		_, err := db.ExecContext(admin, `INSERT INTO memory_events(org, user_id, client, session_id, project, type, payload, ts) VALUES('acme',$1,'claude-code',$2,$3,$4,$5::jsonb,$6)`,
			user, session, project, typ, payload, ts)
		must(t, err)
	}
	event("ana", "s1", "app", "SessionStart", `{"source":"startup","cwd":"/home/ana/app","git_branch":"feat/APP-1-retry"}`, 1000)
	event("ana", "s1", "app", "UserPromptSubmit", `{"prompt":"retry failed payments","cwd":"/home/ana/app"}`, 1010)
	event("ana", "s1", "app", "PostToolUse", `{"tool_name":"Edit","tool_input":{"file_path":"/home/ana/app/pay/client.go","new_string":"[120 bytes]"}}`, 1020)
	event("ana", "s1", "app", "PostToolUse", `{"tool_name":"Bash","tool_input":{"command":"go test ./pay/..."},"tool_error":"exit status 1"}`, 1030)
	event("ana", "s1", "app", "SessionEnd", `{"reason":"exit"}`, 1600)
	event("ana", "s1", "app", "fireguild.summarized", `{"item":"x"}`, 1601)
	event("ana", "s2", "", "UserPromptSubmit", `{"prompt":"what is in my home folder"}`, 2000)
	event("bob", "s3", "vault", "UserPromptSubmit", `{"prompt":"rotate the keys"}`, 3000)

	svc := New(db)
	cs := cards.New(db, redact.Default)
	card, err := cs.Create(ctx, who("ana"), "", cards.Input{Project: "app", Title: "Retry payments"})
	must(t, err)
	_, err = cs.LinkSession(ctx, who("ana"), "claude-code", "s1", "", "feat/"+card.Ref+"-retry")
	must(t, err)
	_, err = cs.LinkPR(ctx, "acme", cards.PullRequest{Provider: "github", Key: "github|x|5", Number: 5, Title: card.Ref + " retry", State: cards.StateOpen})
	must(t, err)

	ids := func(v Viewer) string {
		t.Helper()
		list, err := svc.List(ctx, v, Filter{})
		must(t, err)
		var out []string
		for _, s := range list {
			out = append(out, s.ID+":"+s.View)
		}
		return strings.Join(out, " ")
	}
	ana, bob, carl, gus := who("ana"), who("bob"), who("carl"), who("gus")

	// Full by default: members of the project see the timeline.
	if got := ids(Viewer{P: carl}); got != "s1:full" {
		t.Fatalf("carl: %s", got)
	}
	if got := ids(Viewer{P: ana}); got != "s2:full s1:full" {
		t.Fatalf("ana sees her own: %s", got)
	}
	if got := ids(Viewer{P: bob}); got != "s3:full s2:full s1:full" {
		t.Fatalf("admins see all: %s", got)
	}
	if got := ids(Viewer{P: gus}); got != "" {
		t.Fatalf("guest outside the project: %s", got)
	}
	d, err := svc.Get(ctx, Viewer{P: carl}, "ana", "s1")
	must(t, err)
	if d.Title != "retry failed payments" || len(d.Timeline) != 5 || d.Timeline[3].Error != "exit status 1" || d.Timeline[2].Text != "pay/client.go" ||
		strings.Join(d.Files, ",") != "pay/client.go" || len(d.Commands) != 1 || d.Branch != "feat/APP-1-retry" || !d.Ended ||
		strings.Join(d.Cards, ",") != card.Ref || len(d.PRs) != 1 || d.Duration.Seconds() != 600 || d.Failures != 1 {
		t.Fatalf("full detail: %+v", d)
	}
	if _, err := svc.Get(ctx, Viewer{P: carl}, "ana", "s2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a session without project: %v", err)
	}

	// Summary: no prompts, timeline or commands.
	if err := svc.SetMode(ctx, carl, "app", Summary); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("member sets: %v", err)
	}
	if err := svc.SetMode(ctx, ana, "", Private); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("maintainer sets the organization's: %v", err)
	}
	if err := svc.SetMode(ctx, ana, "app", "secret"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad mode: %v", err)
	}
	must(t, svc.SetMode(ctx, ana, "app", Summary))
	d, err = svc.Get(ctx, Viewer{P: carl}, "ana", "s1")
	must(t, err)
	if d.View != Summary || d.Title != "" || d.Timeline != nil || d.Commands != nil || strings.Join(d.Files, ",") != "pay/client.go" || len(d.PRs) != 1 {
		t.Fatalf("summary detail: %+v", d)
	}
	// How others see me: ana sees s1 as a summary, and not s2.
	if got := ids(Viewer{P: ana, AsTeam: true}); got != "s1:summary" {
		t.Fatalf("as the team: %s", got)
	}
	if _, err := svc.Get(ctx, Viewer{P: ana, AsTeam: true}, "ana", "s2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("as the team, s2: %v", err)
	}
	if _, err := svc.Get(ctx, Viewer{P: ana, AsTeam: true}, "bob", "s3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("as the team, someone else's: %v", err)
	}

	// Private: only ana and the admins.
	must(t, svc.SetMode(ctx, bob, "", Private))
	must(t, svc.SetMode(ctx, ana, "app", "")) // follows the organization again
	if got := ids(Viewer{P: carl}); got != "" {
		t.Fatalf("private: %s", got)
	}
	if d, err := svc.Get(ctx, Viewer{P: bob}, "ana", "s1"); err != nil || d.View != Full || len(d.Timeline) != 5 {
		t.Fatalf("admin under private: %+v %v", d, err)
	}
	if got := ids(Viewer{P: ana, AsTeam: true}); got != "" {
		t.Fatalf("as the team, private: %s", got)
	}
	settings, err := svc.Settings(ctx, "acme")
	must(t, err)
	if len(settings) != 1 || settings[0].Project != "" || settings[0].Mode != Private || settings[0].UpdatedBy != "bob" {
		t.Fatalf("settings: %+v", settings)
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
