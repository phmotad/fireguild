package panel

import (
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
)

var errBadForm = errors.New("the form is incomplete")

// inviteTTL is how long an invite link works.
const inviteTTL = 7 * 24 * time.Hour

// ---- Members ----

func (pn *Panel) members(q *req) error {
	list, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	rows := make([]map[string]any, 0, len(list))
	for _, m := range list {
		rows = append(rows, map[string]any{"M": m, "CanEdit": q.canManageMember(m.Role, ""), "Me": m.UserID == q.user.ID})
	}
	roles := []string{identity.RoleGuest, identity.RoleMember, identity.RoleAdmin}
	if q.owner() {
		roles = append(roles, identity.RoleOwner)
	}
	return q.render("members", "Members", "members", map[string]any{"Rows": rows, "Roles": roles})
}

// canManageMember: owners manage anyone; admins manage everyone but owners
// and cannot make owners. newRole "" checks only the current role.
func (q *req) canManageMember(current, newRole string) bool {
	if q.owner() {
		return true
	}
	return q.admin() && current != identity.RoleOwner && newRole != identity.RoleOwner
}

func (q *req) memberRole(user string) string {
	list, _ := q.pn.Store.ListMembers(q.org)
	for _, m := range list {
		if m.UserID == user {
			return m.Role
		}
	}
	return ""
}

func (pn *Panel) memberAction(q *req) error {
	back := "/panel/o/" + q.org + "/members"
	user, role := q.form("user"), q.form("role")
	current := q.memberRole(user)
	switch q.form("action") {
	case "role":
		if !q.canManageMember(current, role) {
			return errForbidden
		}
		if err := pn.Store.SetMember(q.org, user, role); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s is now %s.", user, q.label("role", role)), "member.set", user, map[string]any{"role": role})
	case "remove":
		if !q.canManageMember(current, "") {
			return errForbidden
		}
		if err := pn.Store.RemoveMember(q.org, user); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s was removed from the organization.", user), "member.remove", user, nil)
	case "service":
		if !q.admin() {
			return errForbidden
		}
		if role == "" {
			role = identity.RoleMember
		}
		if role == identity.RoleOwner {
			return q.back(back, errors.New("a service account cannot be an owner"))
		}
		if _, err := pn.Store.CreateUser(store.User{ID: user, Name: q.form("name"), Kind: identity.KindService}); err != nil {
			return q.back(back, err)
		}
		if err := pn.Store.SetMember(q.org, user, role); err != nil {
			return q.back(back, err)
		}
		if err := q.record("user.create", user, map[string]any{"kind": identity.KindService}); err != nil {
			return err
		}
		return q.done(back, q.t("Service account %s created. Issue it a token on the Tokens page.", user), "member.set", user, map[string]any{"role": role})
	}
	return q.back(back, errBadForm)
}

// invite adds a person to the organization. A new account gets a link to
// set its password; an existing account is just added.
func (pn *Panel) invite(q *req) error {
	back := "/panel/o/" + q.org + "/members"
	user, role := q.form("user"), q.form("role")
	if user == "" || role == "" {
		return q.back(back, errBadForm)
	}
	if !q.canManageMember("", role) {
		return errForbidden
	}
	if current := q.memberRole(user); current != "" {
		return q.back(back, errors.New(q.t("%s is already a member (%s)", user, current)))
	}
	created := false
	if _, err := pn.Store.GetUser(user); errors.Is(err, store.ErrNotFound) {
		if _, err := pn.Store.CreateUser(store.User{ID: user, Name: q.form("name"), Email: q.form("email"), Kind: identity.KindPerson}); err != nil {
			return q.back(back, err)
		}
		created = true
		if err := q.record("user.create", user, map[string]any{"kind": identity.KindPerson}); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := pn.Store.SetMember(q.org, user, role); err != nil {
		return q.back(back, err)
	}
	if err := q.record("member.set", user, map[string]any{"role": role}); err != nil {
		return err
	}
	if !created {
		q.flash("ok:" + q.t("%s already had an account and was added as %s.", user, q.label("role", role)))
		http.Redirect(q.w, q.r, back, http.StatusSeeOther)
		return nil
	}
	code, err := pn.Store.CreateInvite(user, inviteTTL)
	if err != nil {
		return err
	}
	if err := q.record("user.invite", user, map[string]any{"ttl": inviteTTL.String()}); err != nil {
		return err
	}
	return q.render("invited", "Invite", "members", map[string]any{
		"User": user, "Link": pn.PublicURL + "/invite/" + code, "Back": back, "Days": int(inviteTTL.Hours() / 24),
	})
}

// ---- Teams ----

func (pn *Panel) teams(q *req) error {
	list, err := pn.Store.ListTeams(q.org)
	if err != nil {
		return err
	}
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	type row struct {
		T       store.Team
		Members []string
		CanEdit bool
	}
	var rows []row
	for _, t := range list {
		names := make([]string, 0, len(t.Members))
		for u := range t.Members {
			names = append(names, u)
		}
		sort.Strings(names)
		rows = append(rows, row{T: t, Members: names, CanEdit: q.canManageTeam(t.Slug)})
	}
	return q.render("teams", "Teams", "teams", map[string]any{"Rows": rows, "People": members})
}

func (q *req) canManageTeam(team string) bool {
	return q.admin() || q.p.Teams[team] == identity.TeamMaintainer
}

func (pn *Panel) teamAction(q *req) error {
	back := "/panel/o/" + q.org + "/teams"
	team, user := q.form("team"), q.form("user")
	switch q.form("action") {
	case "create":
		if !q.admin() {
			return errForbidden
		}
		if err := pn.Store.CreateTeam(q.org, team, q.form("name")); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("Team %s created.", team), "team.create", team, nil)
	case "member":
		if !q.canManageTeam(team) {
			return errForbidden
		}
		role := q.form("role")
		if err := pn.Store.SetTeamMember(q.org, team, user, role); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s is %s of %s.", user, q.label("role", role), team), "team.member.set", team, map[string]any{"user": user, "role": role})
	case "unmember":
		if !q.canManageTeam(team) {
			return errForbidden
		}
		if err := pn.Store.RemoveTeamMember(q.org, team, user); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s left %s.", user, team), "team.member.remove", team, map[string]any{"user": user})
	}
	return q.back(back, errBadForm)
}

// ---- Projects ----

func (pn *Panel) projects(q *req) error {
	list, err := pn.Store.ListProjects(q.org)
	if err != nil {
		return err
	}
	var rows []map[string]any
	for _, p := range list {
		role := q.p.ProjectRole(p.Slug)
		if role == "" {
			continue
		}
		rows = append(rows, map[string]any{"P": p, "MyRole": role})
	}
	return q.render("projects", "Projects", "projects", map[string]any{"Rows": rows})
}

func (q *req) canEditProject(slug string) bool {
	return q.admin() || q.p.ProjectRole(slug) == identity.ProjectMaintainer
}

func (pn *Panel) projectCreate(q *req) error {
	back := "/panel/o/" + q.org + "/projects"
	if !q.admin() {
		return errForbidden
	}
	p := store.Project{Org: q.org, Slug: q.form("project"), Name: q.form("name"), Description: q.form("description"),
		Visibility: q.form("visibility"), DefaultRole: q.form("default_role")}
	if repo := q.form("repo"); repo != "" {
		p.Repos = []string{repo}
	}
	created, err := pn.Store.CreateProject(p)
	if err != nil {
		return q.back(back, err)
	}
	return q.done(back+"/"+created.Slug, q.t("Project %s created.", created.Slug), "project.create", created.Slug,
		map[string]any{"visibility": created.Visibility, "default_role": created.DefaultRole, "repos": created.Repos})
}

func (pn *Panel) projectShow(q *req) error {
	slug := q.r.PathValue("project")
	if q.p.ProjectRole(slug) == "" {
		fail(q.w, q.lang, http.StatusNotFound, "Not found", "This project does not exist or you cannot see it.")
		return nil
	}
	p, err := pn.Store.GetProject(q.org, slug)
	if err != nil {
		return err
	}
	teams, err := pn.Store.ListTeams(q.org)
	if err != nil {
		return err
	}
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	return q.render("project", p.Slug, "projects", map[string]any{
		"P": p, "MyRole": q.p.ProjectRole(slug), "CanEdit": q.canEditProject(slug), "Teams": teams, "People": members,
		"Setup": "fireguild setup -server " + pn.PublicURL,
	})
}

func (pn *Panel) projectAction(q *req) error {
	slug := q.r.PathValue("project")
	back := "/panel/o/" + q.org + "/projects/" + slug
	if !q.canEditProject(slug) {
		return errForbidden
	}
	switch q.form("action") {
	case "settings":
		vis, def := q.form("visibility"), q.form("default_role")
		if err := pn.Store.UpdateProject(q.org, slug, vis, def); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Project settings saved.", "project.update", slug, map[string]any{"visibility": vis, "default_role": def})
	case "repo-add":
		repo := q.form("repo")
		if err := pn.Store.AddRepo(q.org, slug, repo); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Repository added.", "project.repo.add", slug, map[string]any{"repo": store.NormalizeRepo(repo)})
	case "repo-remove":
		repo := q.form("repo")
		if err := pn.Store.RemoveRepo(q.org, slug, repo); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Repository removed.", "project.repo.remove", slug, map[string]any{"repo": repo})
	case "grant":
		subject, role := q.form("subject"), q.form("role")
		if err := pn.Store.Grant(q.org, slug, subject, role); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s is %s of the project.", subject, q.label("role", role)), "project.grant", slug, map[string]any{"subject": subject, "role": role})
	case "revoke":
		subject := q.form("subject")
		if err := pn.Store.Revoke(q.org, slug, subject); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Access removed.", "project.revoke", slug, map[string]any{"subject": subject})
	}
	return q.back(back, errBadForm)
}

// ---- Tokens ----

type tokenRow struct {
	store.Token
	Label string
}

func (pn *Panel) tokens(q *req) error {
	owners := []string{q.user.ID}
	var services []store.Member
	if q.admin() {
		members, err := pn.Store.ListMembers(q.org)
		if err != nil {
			return err
		}
		for _, m := range members {
			if m.Kind == identity.KindService {
				services = append(services, m)
				owners = append(owners, m.UserID)
			}
		}
	}
	now := time.Now()
	var rows []tokenRow
	for _, owner := range owners {
		list, err := pn.Store.ListTokens(q.org, owner)
		if err != nil {
			return err
		}
		for _, t := range list {
			// Access tokens live an hour and come with a refresh token: the
			// refresh token stands for the whole OAuth session.
			if t.Kind == store.KindAccess || !t.RevokedAt.IsZero() || (!t.ExpiresAt.IsZero() && t.ExpiresAt.Before(now)) {
				continue
			}
			label := t.Name
			if t.Kind == store.KindRefresh {
				label = q.t("Sign-in from %s", pn.clientLabel(t.ClientID))
			}
			rows = append(rows, tokenRow{Token: t, Label: label})
		}
	}
	projects := make([]string, 0, len(q.p.Projects))
	for slug := range q.p.Projects {
		projects = append(projects, slug)
	}
	sort.Strings(projects)
	return q.render("tokens", "Tokens", "tokens", map[string]any{
		"Rows": rows, "Services": services, "Projects": projects, "Scopes": q.grantableScopes(),
		"Endpoint": pn.PublicURL + "/mcp",
	})
}

// clientLabel names the application of a sign-in: the host for a client
// known by its address, the name it registered with otherwise.
func (pn *Panel) clientLabel(id string) string {
	if strings.HasPrefix(id, "https://") {
		return strings.SplitN(strings.TrimPrefix(id, "https://"), "/", 2)[0]
	}
	if c, err := pn.Store.GetClient(id); err == nil && c.Name != "" {
		return c.Name
	}
	return id
}

func (q *req) grantableScopes() []string {
	if q.admin() {
		return identity.AllScopes
	}
	return []string{identity.ScopeSkillsRead, identity.ScopeSkillsPropose, identity.ScopeSkillsReview, identity.ScopeMemoryRead, identity.ScopeMemoryWrite, identity.ScopeConnectors,
		identity.ScopeCardsRead, identity.ScopeCardsWrite}
}

// canManageTokensOf: your own tokens, and admins for service accounts.
func (q *req) canManageTokensOf(user string) bool {
	if user == q.user.ID {
		return true
	}
	if !q.admin() {
		return false
	}
	u, err := q.pn.Store.GetUser(user)
	return err == nil && u.Kind == identity.KindService
}

var ttlChoices = map[string]time.Duration{
	"30d": 30 * 24 * time.Hour, "90d": 90 * 24 * time.Hour, "365d": 365 * 24 * time.Hour, "never": 0,
}

func (pn *Panel) tokenAction(q *req) error {
	back := "/panel/o/" + q.org + "/tokens"
	switch q.form("action") {
	case "create":
		owner := q.form("owner")
		if owner == "" {
			owner = q.user.ID
		}
		if !q.canManageTokensOf(owner) {
			return errForbidden
		}
		ttl, ok := ttlChoices[q.form("ttl")]
		if !ok || (ttl == 0 && owner == q.user.ID) {
			return q.back(back, errors.New("choose how long the token lasts; only service accounts may have tokens that never expire"))
		}
		var scopes []string
		for _, s := range q.r.PostForm["scope"] {
			if !slices.Contains(q.grantableScopes(), s) {
				return errForbidden
			}
			scopes = append(scopes, s)
		}
		if len(scopes) == 0 {
			return q.back(back, errors.New("pick at least one permission"))
		}
		name := q.form("name")
		if name == "" {
			return q.back(back, errors.New("give the token a name, such as the machine or job that uses it"))
		}
		secret, t, err := pn.Store.CreateToken(store.TokenRequest{Org: q.org, UserID: owner, Name: name, Scopes: scopes,
			Project: q.form("project"), TTL: ttl})
		if err != nil {
			return q.back(back, err)
		}
		if err := q.record("token.create", t.ID, map[string]any{"user": owner, "name": name, "scopes": scopes, "project": t.Project}); err != nil {
			return err
		}
		return q.render("token-created", "New token", "tokens", map[string]any{"T": t, "Secret": secret, "Back": back,
			"Endpoint": pn.PublicURL + "/mcp"})
	case "revoke":
		id := q.form("id")
		owner := ""
		for _, o := range []string{q.user.ID, q.form("owner")} {
			list, err := pn.Store.ListTokens(q.org, o)
			if err != nil {
				return err
			}
			for _, t := range list {
				if t.ID == id {
					owner = t.UserID
				}
			}
		}
		if owner == "" || !q.canManageTokensOf(owner) {
			return errForbidden
		}
		if err := pn.Store.RevokeToken(id); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Token revoked.", "token.revoke", id, map[string]any{"user": owner})
	}
	return q.back(back, errBadForm)
}

// ---- Audit ----

func (pn *Panel) orgAudit(q *req) error {
	if !q.admin() {
		return errForbidden
	}
	events, err := pn.Audit.Read(func(e audit.Event) bool { return e.Org == q.org }, 300)
	if err != nil {
		return err
	}
	return q.render("audit", "Audit", "audit", auditData(q, events, q.org))
}

// auditData narrows the events to one area (the action's first word,
// ?area=skill) and lists the areas for the filter.
func auditData(q *req, events []audit.Event, scope string) map[string]any {
	area := q.r.URL.Query().Get("area")
	counts := map[string]int{}
	var shown []audit.Event
	for _, e := range events {
		a, _, _ := strings.Cut(e.Action, ".")
		counts[a]++
		if area == "" || a == area {
			shown = append(shown, e)
		}
	}
	areas := make([]string, 0, len(counts))
	for a := range counts {
		areas = append(areas, a)
	}
	sort.Strings(areas)
	return map[string]any{"Events": shown, "Scope": scope, "Area": area, "Areas": areas, "Counts": counts, "All": len(events)}
}
