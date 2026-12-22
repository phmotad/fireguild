package server

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
)

const panelPassword = "correct horse battery"

type panelUser struct {
	t    *testing.T
	c    *http.Client
	base string
	csrf string
}

// signIn logs a person into the panel through the login page.
func (f *fixture) signIn(t *testing.T, user string) *panelUser {
	t.Helper()
	must(t, f.hub.Store.SetPassword(user, panelPassword))
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(f.srv.URL + "/panel/")
	must(t, err)
	page := body(t, resp)
	if !strings.Contains(resp.Request.URL.Path, "/oauth/login") {
		t.Fatalf("an anonymous visit should land on the login page, got %s", resp.Request.URL)
	}
	form := hidden(page)
	form.Set("login", user)
	form.Set("password", panelPassword)
	resp, err = c.PostForm(f.srv.URL+"/oauth/login", form)
	must(t, err)
	page = body(t, resp)
	if !strings.HasPrefix(resp.Request.URL.Path, "/panel/") {
		t.Fatalf("login should return to the panel, got %s: %s", resp.Request.URL, page)
	}
	u := &panelUser{t: t, c: c, base: f.srv.URL}
	u.csrf = hidden(page).Get("csrf")
	if u.csrf == "" {
		t.Fatal("panel pages carry a CSRF token")
	}
	return u
}

func (u *panelUser) get(path string) (int, string) {
	u.t.Helper()
	resp, err := u.c.Get(u.base + path)
	must(u.t, err)
	return resp.StatusCode, body(u.t, resp)
}

// post sends a panel form with the CSRF token and follows the redirect.
func (u *panelUser) post(path string, form url.Values) (int, string) {
	u.t.Helper()
	if form.Get("csrf") == "" {
		form.Set("csrf", u.csrf)
	}
	req, _ := http.NewRequest(http.MethodPost, u.base+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := u.c.Do(req)
	must(u.t, err)
	return resp.StatusCode, body(u.t, resp)
}

func TestPanelSignInAndIsolation(t *testing.T) {
	f := setup(t)

	// Deep links survive the login.
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(f.srv.URL + "/panel/o/acme/members")
	must(t, err)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/oauth/login?continue=%2Fpanel%2Fo%2Facme%2Fmembers" {
		t.Fatalf("got %d %q", resp.StatusCode, loc)
	}
	if got := safeContinueProbe(t, f, "//evil.example.com/panel/"); strings.Contains(got, "evil") {
		t.Fatal("the login page never returns to another host")
	}

	bob := f.signIn(t, "bob")
	if code, page := bob.get("/panel/o/acme/"); code != 200 || !strings.Contains(page, "fireguild setup -server") {
		t.Fatalf("overview: %d", code)
	}
	if code, _ := bob.get("/panel/o/other/"); code != http.StatusNotFound {
		t.Fatalf("bob is not in org other, got %d", code)
	}
	if code, _ := bob.get("/panel/instance"); code != http.StatusForbidden {
		t.Fatalf("the instance page is for superadmins, got %d", code)
	}

	// Forms need the session's CSRF token and a same-origin post.
	if code, _ := bob.post("/panel/o/acme/teams", url.Values{"csrf": {"wrong"}, "action": {"create"}, "team": {"x"}}); code != http.StatusForbidden {
		t.Fatalf("a wrong CSRF token must be refused, got %d", code)
	}
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/panel/o/acme/teams",
		strings.NewReader(url.Values{"csrf": {bob.csrf}, "action": {"create"}, "team": {"x"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example.com")
	resp, err = bob.c.Do(req)
	must(t, err)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a cross-site post must be refused, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func safeContinueProbe(t *testing.T, f *fixture, cont string) string {
	resp, err := http.Get(f.srv.URL + "/oauth/login?continue=" + url.QueryEscape(cont))
	must(t, err)
	return hidden(body(t, resp)).Get("continue")
}

var inviteRe = regexp.MustCompile(`/invite/[A-Za-z0-9_-]+`)

func TestPanelMembersTeamsProjects(t *testing.T) {
	f := setup(t)
	st := f.hub.Store
	bob, ana := f.signIn(t, "bob"), f.signIn(t, "ana")

	// A member sees the list but cannot invite or change roles.
	if code, page := ana.get("/panel/o/acme/members"); code != 200 || strings.Contains(page, "Invite a person") {
		t.Fatalf("members page for a member: %d", code)
	}
	if code, _ := ana.post("/panel/o/acme/invite", url.Values{"user": {"carl"}, "role": {"member"}}); code != http.StatusForbidden {
		t.Fatalf("members cannot invite, got %d", code)
	}

	// The owner invites a new person: account, membership and a one-time link.
	code, page := bob.post("/panel/o/acme/invite", url.Values{"user": {"carl"}, "name": {"Carl"}, "role": {"member"}})
	link := inviteRe.FindString(page)
	if code != 200 || link == "" {
		t.Fatalf("invite: %d %s", code, page)
	}
	if p, err := st.Principal("acme", "carl"); err != nil || p.OrgRole != identity.RoleMember {
		t.Fatalf("carl should be a member: %+v %v", p, err)
	}
	if _, err := st.InviteUser(strings.TrimPrefix(link, "/invite/")); err != nil {
		t.Fatalf("the invite link works: %v", err)
	}

	// An admin cannot touch owners nor make new ones.
	must(t, st.SetMember("acme", "ana", identity.RoleAdmin))
	if code, _ := ana.post("/panel/o/acme/members", url.Values{"action": {"role"}, "user": {"bob"}, "role": {"member"}}); code != http.StatusForbidden {
		t.Fatalf("an admin cannot demote an owner, got %d", code)
	}
	if code, _ := ana.post("/panel/o/acme/members", url.Values{"action": {"role"}, "user": {"carl"}, "role": {"owner"}}); code != http.StatusForbidden {
		t.Fatalf("an admin cannot make owners, got %d", code)
	}
	must(t, st.SetMember("acme", "ana", identity.RoleMember))

	// Team maintainers manage their own team only.
	if code, page := bob.post("/panel/o/acme/teams", url.Values{"action": {"member"}, "team": {"mobile"}, "user": {"carl"}, "role": {"member"}}); code != 200 || !strings.Contains(page, "carl is Member of mobile") {
		t.Fatalf("team member: %d", code)
	}
	if code, _ := ana.post("/panel/o/acme/teams", url.Values{"action": {"member"}, "team": {"mobile"}, "user": {"gus"}, "role": {"member"}}); code != http.StatusForbidden {
		t.Fatalf("a team member is not a maintainer, got %d", code)
	}

	// Private projects stay hidden until granted.
	if code, _ := ana.get("/panel/o/acme/projects/secret"); code != http.StatusNotFound {
		t.Fatalf("ana cannot see the private project yet, got %d", code)
	}
	if code, _ := bob.post("/panel/o/acme/projects/secret", url.Values{"action": {"grant"}, "subject": {"user:ana"}, "role": {"reader"}}); code != 200 {
		t.Fatalf("grant: %d", code)
	}
	if code, page := ana.get("/panel/o/acme/projects/secret"); code != 200 || strings.Contains(page, "Add repository") {
		t.Fatalf("a reader sees the project but cannot edit it: %d", code)
	}
	if code, _ := ana.post("/panel/o/acme/projects/secret", url.Values{"action": {"repo-add"}, "repo": {"https://github.com/acme/x"}}); code != http.StatusForbidden {
		t.Fatalf("a reader cannot edit, got %d", code)
	}

	// Everything above is in the org's audit, marked as done in the panel.
	events, err := f.hub.Audit.Read(func(e audit.Event) bool { return e.Org == "acme" && e.Detail["via"] == "panel" }, 50)
	must(t, err)
	actions := map[string]bool{}
	for _, e := range events {
		actions[e.Action] = true
	}
	for _, a := range []string{"user.create", "member.set", "user.invite", "team.member.set", "project.grant"} {
		if !actions[a] {
			t.Errorf("audit misses %s: %v", a, actions)
		}
	}
	if code, _ := ana.get("/panel/o/acme/audit"); code != http.StatusForbidden {
		t.Fatalf("members do not read the audit, got %d", code)
	}
	if code, page := bob.get("/panel/o/acme/audit"); code != 200 || !strings.Contains(page, "project.grant") {
		t.Fatalf("owners read the audit: %d", code)
	}
}

func TestPanelProposalsAndTokens(t *testing.T) {
	f := setup(t)
	acme, err := f.hub.Org("acme")
	must(t, err)
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	ana.Scopes = identity.DefaultScopes
	prop, err := acme.Proposals.Propose(ana, "team:mobile", "release-notes", map[string][]byte{
		"SKILL.md": []byte("---\nname: release-notes\ndescription: Write release notes\n---\nList the changes.\n"),
	}, "we repeat this every sprint")
	must(t, err)

	anaWeb, bob := f.signIn(t, "ana"), f.signIn(t, "bob")
	if _, page := bob.get("/panel/o/acme/proposals"); !strings.Contains(page, "release-notes") || !strings.Contains(page, "you can review") {
		t.Fatal("the team maintainer sees the proposal in the queue")
	}
	if code, page := anaWeb.get("/panel/o/acme/proposals/" + prop.ID); code != 200 || strings.Contains(page, "Approve and publish") || !strings.Contains(page, "do not maintain") {
		t.Fatal("the author sees the proposal but, not maintaining the team, cannot approve it")
	}
	if _, page := anaWeb.post("/panel/o/acme/proposals/"+prop.ID, url.Values{"decision": {"approve"}}); strings.Contains(page, "Decision saved") {
		t.Fatal("ana does not maintain team:mobile, so she cannot approve")
	}
	if _, page := bob.get("/panel/o/acme/proposals/" + prop.ID); !strings.Contains(page, "List the changes.") {
		t.Fatal("the proposal page shows the proposed files")
	}
	if code, page := bob.post("/panel/o/acme/proposals/"+prop.ID, url.Values{"decision": {"approve"}, "note": {"thanks"}}); code != 200 || !strings.Contains(page, "Decision saved") {
		t.Fatalf("approve: %d", code)
	}
	if p, _ := acme.Proposals.Get(prop.ID); p.Status != proposals.StatusPublished || p.DecidedBy != "bob" {
		t.Fatalf("proposal not approved by bob: %+v", p)
	}
	if _, page := anaWeb.get("/panel/o/acme/skills?layer=team:mobile"); !strings.Contains(page, "release-notes") {
		t.Fatal("the approved skill is in the catalog")
	}
	if code, _ := f.signIn(t, "gus").get("/panel/o/acme/skill?layer=team:mobile&name=release-notes"); code != http.StatusNotFound {
		t.Fatal("a guest outside the team cannot read the team's skills")
	}

	// Removing a skill is a proposal too: ana proposes, bob approves.
	if _, page := anaWeb.get("/panel/o/acme/skill?layer=team:mobile&name=release-notes"); !strings.Contains(page, "Propose removal") {
		t.Fatal("a team member may propose removing the team's skill")
	}
	code, page := anaWeb.post("/panel/o/acme/skill/remove", url.Values{"layer": {"team:mobile"}, "name": {"release-notes"}, "reason": {"merged into the release skill"}})
	if code != 200 || !strings.Contains(page, "Removal proposed") || !strings.Contains(page, "SKILL.md") {
		t.Fatalf("propose removal: %d", code)
	}
	pending, err := acme.Proposals.List(proposals.StatusPending)
	must(t, err)
	if len(pending) != 1 || !pending[0].Remove {
		t.Fatalf("one pending removal: %+v", pending)
	}
	if _, page := bob.get("/panel/o/acme/proposals/" + pending[0].ID); !strings.Contains(page, "Approve and remove") {
		t.Fatal("the maintainer is asked to approve the removal")
	}
	if code, page := bob.post("/panel/o/acme/proposals/"+pending[0].ID, url.Values{"decision": {"approve"}}); code != 200 || !strings.Contains(page, "Decision saved") {
		t.Fatalf("approve removal: %d", code)
	}
	if code, _ := anaWeb.get("/panel/o/acme/skill?layer=team:mobile&name=release-notes"); code != http.StatusNotFound {
		t.Fatal("the removed skill is gone from the catalog")
	}

	// Tokens: shown once, limited to what the person may grant.
	code, page = anaWeb.post("/panel/o/acme/tokens", url.Values{"action": {"create"}, "name": {"ci"}, "ttl": {"30d"}, "scope": {"skills:read"}})
	if code != 200 || !regexp.MustCompile(`fg_[A-Za-z0-9_-]{20,}`).MatchString(page) {
		t.Fatalf("token create: %d", code)
	}
	if code, _ := anaWeb.post("/panel/o/acme/tokens", url.Values{"action": {"create"}, "name": {"x"}, "ttl": {"30d"}, "scope": {"admin"}}); code != http.StatusForbidden {
		t.Fatalf("a member cannot grant admin, got %d", code)
	}
	if _, page := anaWeb.post("/panel/o/acme/tokens", url.Values{"action": {"create"}, "name": {"x"}, "ttl": {"never"}, "scope": {"skills:read"}}); !strings.Contains(page, "only service accounts") {
		t.Fatal("personal tokens always expire")
	}
	toks, err := f.hub.Store.ListTokens("acme", "bob")
	must(t, err)
	if code, _ := anaWeb.post("/panel/o/acme/tokens", url.Values{"action": {"revoke"}, "id": {toks[0].ID}, "owner": {"bob"}}); code != http.StatusForbidden {
		t.Fatalf("ana cannot revoke bob's token, got %d", code)
	}
}

// A member's token can carry what their OAuth sign-in can: cards included,
// admin not.
func TestPanelMemberTokenScopes(t *testing.T) {
	f := setup(t)
	ana := f.signIn(t, "ana")
	_, page := ana.get("/panel/o/acme/tokens")
	for _, sc := range identity.DefaultScopes {
		if !strings.Contains(page, `value="`+sc+`"`) {
			t.Errorf("a member cannot choose %s", sc)
		}
	}
	if strings.Contains(page, `value="`+identity.ScopeAdmin+`"`) {
		t.Error("a member is offered the admin scope")
	}
	ana.post("/panel/o/acme/tokens", url.Values{"action": {"create"}, "name": {"ci"}, "ttl": {"30d"},
		"scope": {identity.ScopeCardsRead, identity.ScopeCardsWrite}})
	list, err := f.hub.Store.ListTokens("acme", "ana")
	must(t, err)
	for _, tok := range list {
		if tok.Name == "ci" && strings.Contains(strings.Join(tok.Scopes, " "), identity.ScopeCardsWrite) {
			return
		}
	}
	t.Errorf("no token with cards:write: %+v", list)
}
