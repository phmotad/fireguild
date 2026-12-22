package panel

import (
	"errors"
	"net/url"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/sessions"
)

func (q *req) sessionsOn() error {
	if q.pn.Sessions == nil {
		return errors.New("sessions are not available on this server")
	}
	return nil
}

// sessionViewer is who looks: the person, or, with view=team, the person
// looking at their own sessions as a teammate would.
func (q *req) sessionViewer() (sessions.Viewer, bool) {
	team := q.r.URL.Query().Get("view") == "team"
	return sessions.Viewer{P: q.p, AsTeam: team}, team
}

// visibilityRow is one line of the visibility settings.
type visibilityRow struct {
	Project string
	Mode    string
	// Own: the project chose it; otherwise it follows the organization.
	Own       bool
	CanChange bool
}

func (pn *Panel) sessionsPage(q *req) error {
	if err := q.sessionsOn(); err != nil {
		return err
	}
	ctx := q.r.Context()
	v := q.r.URL.Query()
	viewer, team := q.sessionViewer()
	f := sessions.Filter{Project: v.Get("project"), User: v.Get("user"), Limit: 100}
	list, err := pn.Sessions.List(ctx, viewer, f)
	if err != nil {
		return err
	}
	settings, err := pn.Sessions.Settings(ctx, q.org)
	if err != nil {
		return err
	}
	chosen := map[string]string{}
	for _, s := range settings {
		chosen[s.Project] = s.Mode
	}
	orgMode := chosen[""]
	if orgMode == "" {
		orgMode = sessions.Default
	}
	var rows []visibilityRow
	for _, slug := range q.projects() {
		m, own := chosen[slug]
		if !own {
			m = orgMode
		}
		rows = append(rows, visibilityRow{Project: slug, Mode: m, Own: own,
			CanChange: q.admin() || q.p.ProjectRole(slug) == identity.ProjectMaintainer})
	}
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	return q.render("sessions", "Sessions", "sessions", map[string]any{"Sessions": list, "Filter": f, "Team": team,
		"Projects": q.projects(), "Members": members, "OrgMode": orgMode, "Visibility": rows, "Modes": sessions.Modes})
}

func (pn *Panel) sessionsAction(q *req) error {
	if err := q.sessionsOn(); err != nil {
		return err
	}
	back := "/panel/o/" + q.org + "/sessions"
	if q.form("action") != "visibility" {
		return q.back(back, errors.New("unknown action"))
	}
	project, mode := q.form("project"), q.form("mode")
	if err := pn.Sessions.SetMode(q.r.Context(), q.p, project, mode); err != nil {
		return q.back(back, err)
	}
	msg := q.t("Sessions of the organization are now %s.", q.label("mode", mode))
	if project != "" {
		msg = q.t("Sessions of project %s are now %s.", project, q.label("mode", mode))
	}
	if mode == "" {
		msg = q.t("Project %s now follows the organization.", project)
	}
	target := project
	if target == "" {
		target = q.org
	}
	return q.done(back, msg, "sessions.visibility", target, map[string]any{"mode": mode})
}

func (pn *Panel) sessionPage(q *req) error {
	if err := q.sessionsOn(); err != nil {
		return err
	}
	viewer, team := q.sessionViewer()
	user, id := q.r.PathValue("user"), q.r.PathValue("id")
	d, err := pn.Sessions.Get(q.r.Context(), viewer, user, id)
	if err != nil {
		return err
	}
	self := "/panel/o/" + q.org + "/sessions/" + url.PathEscape(user) + "/" + url.PathEscape(id)
	return q.render("session", q.t("Session of %s", user), "sessions", map[string]any{"S": d, "Team": team,
		"Mine": user == q.p.UserID, "Self": self})
}
