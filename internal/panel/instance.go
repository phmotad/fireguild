package panel

import (
	"errors"
	"net/http"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
)

// The instance page is the superadmin's: organizations and accounts. It does
// not open the content of an organization (spec 11).

func (pn *Panel) instance(q *req) error {
	orgs, err := pn.Store.ListOrgs()
	if err != nil {
		return err
	}
	users, err := pn.Store.ListUsers()
	if err != nil {
		return err
	}
	return q.render("instance", "Instance", "instance", map[string]any{"Orgs": orgs, "Users": users})
}

func (pn *Panel) instanceCreateOrg(q *req) error {
	back := "/panel/instance"
	slug, owner := q.form("org"), q.form("owner")
	if slug == "" || owner == "" {
		return q.back(back, errBadForm)
	}
	o, err := pn.Store.CreateOrg(store.Org{Slug: slug, Name: q.form("name"), AutoPublishLow: true}, owner)
	if err != nil {
		return q.back(back, err)
	}
	if _, err := pn.Org(o.Slug); err != nil {
		return err
	}
	q.org = o.Slug
	return q.done(back, q.t("Organization %s created with %s as owner.", o.Slug, owner), "org.create", o.Slug, map[string]any{"owner": owner})
}

func (pn *Panel) instanceCreateUser(q *req) error {
	back := "/panel/instance"
	u, err := pn.Store.CreateUser(store.User{ID: q.form("user"), Name: q.form("name"), Email: q.form("email"), Kind: identity.KindPerson})
	if err != nil {
		return q.back(back, err)
	}
	if err := q.record("user.create", u.ID, map[string]any{"kind": u.Kind}); err != nil {
		return err
	}
	return pn.sendInvite(q, u.ID, back)
}

func (pn *Panel) sendInvite(q *req, user, back string) error {
	code, err := pn.Store.CreateInvite(user, inviteTTL)
	if err != nil {
		return q.back(back, err)
	}
	if err := q.record("user.invite", user, map[string]any{"ttl": inviteTTL.String()}); err != nil {
		return err
	}
	return q.render("invited", "Invite", "instance", map[string]any{
		"User": user, "Link": pn.PublicURL + "/invite/" + code, "Back": back, "Days": int(inviteTTL.Hours() / 24),
	})
}

func (pn *Panel) instanceUserAction(q *req) error {
	back := "/panel/instance"
	user := q.r.PathValue("user")
	if user == q.user.ID && q.form("action") != "invite" {
		return q.back(back, errors.New("you cannot disable your own account here; use the CLI on the server"))
	}
	switch q.form("action") {
	case "disable":
		if err := pn.Store.SetUserDisabled(user, true); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s was disabled and their tokens revoked.", user), "user.disable", user, nil)
	case "enable":
		if err := pn.Store.SetUserDisabled(user, false); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s was enabled.", user), "user.enable", user, nil)
	case "invite":
		return pn.sendInvite(q, user, back)
	}
	return q.back(back, errBadForm)
}

func (pn *Panel) instanceAudit(q *req) error {
	events, err := pn.Audit.Read(nil, 500)
	if err != nil {
		return err
	}
	return q.render("audit", "Instance audit", "instance", map[string]any{"Events": events, "Scope": "all organizations"})
}

// fail writes a standalone error page.
func fail(w http.ResponseWriter, lang string, status int, title, msg string) {
	_ = writePage(w, lang, status, "message", map[string]any{"Title": title, "Message": msg})
}
