package panel

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/store"
)

// The connectors pages: owners and admins register other MCP servers,
// choose their tools and grant them; everyone sees what is granted to them
// (docs/spec/04, 11).

type connectorRow struct {
	connect.Connector
	Tools, Live, Held int
	Grants            []connect.Grant
}

func (pn *Panel) connectorsPage(q *req) error {
	if pn.Connect == nil {
		return errors.New("connectors are not available on this server")
	}
	ctx := q.r.Context()
	data := map[string]any{"Secrets": pn.Connect.SecretsEnabled()}
	offers, err := pn.Connect.Offers(ctx, q.p)
	if err != nil {
		return err
	}
	data["Offers"] = offers
	if data["Approvals"], err = pn.Connect.Approvals(ctx, q.org, q.user.ID); err != nil {
		return err
	}
	if q.admin() {
		if data["Profiles"], err = pn.Connect.Profiles(ctx, q.org); err != nil {
			return err
		}
		list, err := pn.Connect.List(ctx, q.org)
		if err != nil {
			return err
		}
		rows := make([]connectorRow, 0, len(list))
		for _, c := range list {
			row := connectorRow{Connector: c}
			tools, err := pn.Connect.Tools(ctx, q.org, c.Slug)
			if err != nil {
				return err
			}
			for _, t := range tools {
				if t.Gone {
					continue
				}
				row.Tools++
				switch {
				case t.Live():
					row.Live++
				case t.Changed:
					row.Held++
				}
			}
			if row.Grants, err = pn.Connect.Grants(ctx, q.org, c.Slug); err != nil {
				return err
			}
			rows = append(rows, row)
		}
		calls, err := pn.Connect.Calls(ctx, q.org, "", 20)
		if err != nil {
			return err
		}
		data["Connectors"], data["Calls"] = rows, calls
		if pn.CodeMode {
			data["CodeMode"] = true
			if data["Runs"], err = pn.Connect.Runs(ctx, q.org, 20); err != nil {
				return err
			}
		}
	}
	return q.render("connectors", "Connectors", "connectors", data)
}

func (pn *Panel) connectorsAction(q *req) error {
	if pn.Connect == nil {
		return errors.New("connectors are not available on this server")
	}
	back := "/panel/o/" + q.org + "/connectors"
	switch q.form("action") {
	case "approve", "deny":
		// Anyone decides their own waiting calls.
		a, err := pn.Connect.Decide(q.r.Context(), q.org, q.user.ID, q.form("id"), q.form("action") == "approve")
		if err != nil {
			return q.back(back+"#approvals", err)
		}
		msg := q.t("Denied: %s will not run.", a.FullName())
		if a.Status == connect.ApprovalApproved {
			msg = q.t("Approved once: ask your agent to call %s again with the same arguments, within 30 minutes.", a.FullName())
		}
		return q.done(back+"#approvals", msg, "connector.approval", a.Connector, map[string]any{"tool": a.Tool, "status": a.Status})
	}
	if !q.admin() {
		return errForbidden
	}
	switch q.form("action") {
	case "profile":
		pr, err := pn.Connect.SaveProfile(q.r.Context(), q.org, q.form("name"), connect.SplitList(q.r.PostFormValue("tools")), q.user.ID)
		if err != nil {
			return q.back(back+"#profiles", err)
		}
		return q.done(back+"#profiles", q.t("Profile %s saved: %s.", pr.Name, plural(len(pr.Tools), q.t("entry"), q.t("entries"))), "connector.profile", pr.Name, map[string]any{"tools": pr.Tools})
	case "profile-remove":
		if err := pn.Connect.RemoveProfile(q.r.Context(), q.org, q.form("name")); err != nil {
			return q.back(back+"#profiles", err)
		}
		return q.done(back+"#profiles", q.t("Profile %s removed.", q.form("name")), "connector.profile.remove", q.form("name"), nil)
	case "add":
	default:
		return q.back(back, errBadForm)
	}
	in := connect.Input{Slug: q.form("slug"), Title: q.form("title"), Kind: q.form("kind"), URL: q.form("url"), BaseURL: q.form("base_url"), Spec: q.r.PostFormValue("spec"),
		Auth: q.form("auth"), Header: q.form("header"), Secret: q.r.PostFormValue("secret"), ClientID: q.form("client_id"), ClientSecret: q.r.PostFormValue("client_secret")}
	if _, err := pn.Connect.Get(q.r.Context(), q.org, in.Slug); err == nil {
		return q.back(back, errors.New(q.t("a connector named %s exists; change it on its page", in.Slug)))
	}
	c, err := pn.Connect.Save(q.r.Context(), q.org, in, q.user.ID, q.owner())
	if err != nil {
		return q.back(back, err)
	}
	if err := q.record("connector.save", c.Slug, saveDetail(c, in)); err != nil {
		return err
	}
	page := back + "/" + c.Slug
	if c.SyncNeedsAccount() {
		q.flash("ok:" + q.t("Connector saved. Each person connects their own account; connect yours below to read the tools."))
		http.Redirect(q.w, q.r, page, http.StatusSeeOther)
		return nil
	}
	res, err := pn.Connect.Sync(q.r.Context(), q.org, c.Slug, q.user.ID)
	if err != nil {
		return q.back(page, errors.New(q.t("saved, but the tools could not be read: %s", err.Error())))
	}
	return q.done(page, q.t("Connector saved; %s found. Enable the ones agents may call, then grant the connector.", plural(res.Tools, q.t("tool"), q.t("tools"))),
		"connector.sync", c.Slug, map[string]any{"tools": res.Tools, "added": res.Added})
}

func (pn *Panel) connectorPage(q *req) error {
	if pn.Connect == nil {
		return errors.New("connectors are not available on this server")
	}
	if !q.admin() {
		return errForbidden
	}
	ctx := q.r.Context()
	c, err := pn.Connect.Get(ctx, q.org, q.r.PathValue("slug"))
	if errors.Is(err, connect.ErrNotFound) {
		return store.ErrNotFound
	}
	if err != nil {
		return err
	}
	tools, err := pn.Connect.Tools(ctx, q.org, c.Slug)
	if err != nil {
		return err
	}
	grants, err := pn.Connect.Grants(ctx, q.org, c.Slug)
	if err != nil {
		return err
	}
	calls, err := pn.Connect.Calls(ctx, q.org, c.Slug, 50)
	if err != nil {
		return err
	}
	projects, err := pn.Store.ListProjects(q.org)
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
	accounts, err := pn.Connect.Accounts(ctx, q.org, c.Slug)
	if err != nil {
		return err
	}
	var mine *connect.Account
	for i := range accounts {
		if accounts[i].User == q.user.ID {
			mine = &accounts[i]
		}
	}
	// An admin who is not an owner sees, but cannot change, a connector that
	// holds the organization's credential.
	editable := q.owner() || c.Auth != connect.AuthOrg
	return q.render("connector", c.Name(), "connectors", map[string]any{"C": c, "Tools": tools, "Grants": grants, "Calls": calls,
		"Projects": projects, "Teams": teams, "Members": members, "Editable": editable, "Secrets": pn.Connect.SecretsEnabled(),
		"Accounts": accounts, "Mine": mine, "PerPerson": connect.PerPerson(c.Auth), "Redirect": pn.Connect.RedirectURL()})
}

func (pn *Panel) connectorAction(q *req) error {
	if pn.Connect == nil {
		return errors.New("connectors are not available on this server")
	}
	if !q.admin() {
		return errForbidden
	}
	ctx := q.r.Context()
	slug := q.r.PathValue("slug")
	c, err := pn.Connect.Get(ctx, q.org, slug)
	if errors.Is(err, connect.ErrNotFound) {
		return store.ErrNotFound
	}
	if err != nil {
		return err
	}
	page := "/panel/o/" + q.org + "/connectors/" + slug
	switch q.form("action") {
	case "save":
		in := connect.Input{Slug: slug, Title: q.form("title"), Kind: c.Kind, URL: q.form("url"), BaseURL: q.form("base_url"), Spec: q.r.PostFormValue("spec"),
			Auth: q.form("auth"), Header: q.form("header"), Secret: q.r.PostFormValue("secret"), ClientID: q.form("client_id"), ClientSecret: q.r.PostFormValue("client_secret")}
		c, err := pn.Connect.Save(ctx, q.org, in, q.user.ID, q.owner())
		if err != nil {
			return q.back(page, err)
		}
		return q.done(page, "Connector saved.", "connector.save", slug, saveDetail(c, in))
	case "sync":
		res, err := pn.Connect.Sync(ctx, q.org, slug, q.user.ID)
		if err != nil {
			return q.back(page, err)
		}
		msg := q.t("Tools read: %s", plural(res.Tools, q.t("tool"), q.t("tools")))
		if len(res.Added) > 0 {
			msg += ", " + plural(len(res.Added), q.t("new one (disabled)"), q.t("new ones (disabled)"))
		}
		if len(res.Changed) > 0 {
			msg += ", " + plural(len(res.Changed), q.t("changed one held until you approve again"), q.t("changed ones held until you approve again"))
		}
		if len(res.Gone) > 0 {
			msg += ", " + plural(len(res.Gone), q.t("tool gone"), q.t("tools gone"))
		}
		if len(res.Skipped) > 0 {
			msg += ", " + plural(len(res.Skipped), q.t("tool skipped"), q.t("tools skipped")) + " (" + strings.Join(res.Skipped, ", ") + ")"
		}
		return q.done(page, msg+".", "connector.sync", slug, map[string]any{"tools": res.Tools, "added": res.Added, "changed": res.Changed, "gone": res.Gone})
	case "tools":
		if err := q.r.ParseForm(); err != nil {
			return q.back(page, errBadForm)
		}
		policies := map[string]string{}
		on := 0
		for k, v := range q.r.PostForm {
			if name, ok := strings.CutPrefix(k, "policy:"); ok && len(v) == 1 {
				policies[name] = v[0]
				if v[0] != connect.PolicyOff {
					on++
				}
			}
		}
		if _, err := pn.Connect.SetPolicies(ctx, q.org, slug, policies); err != nil {
			return q.back(page, err)
		}
		return q.done(page, q.t("Tools saved: %s on.", plural(on, q.t("tool"), q.t("tools"))), "connector.tools", slug, map[string]any{"policies": policies})
	case "grant":
		kind, subject, err := connect.ParseGrant(q.form("grant"))
		if err != nil {
			return q.back(page, err)
		}
		if err := pn.Connect.Grant(ctx, q.org, slug, kind, subject, q.user.ID); err != nil {
			return q.back(page, err)
		}
		return q.done(page, q.t("Granted to %s %s.", kind, subject), "connector.grant", slug, map[string]any{"kind": kind, "subject": subject})
	case "revoke":
		kind, subject, err := connect.ParseGrant(q.form("grant"))
		if err != nil {
			return q.back(page, err)
		}
		if err := pn.Connect.Revoke(ctx, q.org, slug, kind, subject); err != nil {
			return q.back(page, err)
		}
		return q.done(page, q.t("Grant to %s %s removed.", kind, subject), "connector.revoke", slug, map[string]any{"kind": kind, "subject": subject})
	case "off", "on":
		off := q.form("action") == "off"
		if err := pn.Connect.SetDisabled(ctx, q.org, slug, off, q.user.ID); err != nil {
			return q.back(page, err)
		}
		msg := q.t("Connector turned on.")
		if off {
			msg = q.t("Connector turned off: agents no longer see its tools.")
		}
		return q.done(page, msg, "connector."+q.form("action"), slug, nil)
	case "remove":
		if q.form("confirm") != slug {
			return q.back(page, errors.New("type the connector's name to remove it"))
		}
		if c.Auth == connect.AuthOrg && !q.owner() {
			return q.back(page, errors.New("only an owner removes a connector that holds the organization's credential"))
		}
		if err := pn.Connect.Remove(ctx, q.org, slug); err != nil {
			return q.back(page, err)
		}
		return q.done("/panel/o/"+q.org+"/connectors", q.t("Connector %s removed; the record of its calls stays.", slug), "connector.remove", slug, nil)
	}
	return q.back(page, errBadForm)
}

// saveDetail is what the audit keeps of a save: never the credential or
// the document.
func saveDetail(c connect.Connector, in connect.Input) map[string]any {
	d := map[string]any{"kind": c.Kind, "url": c.URL, "auth": c.Auth, "header": c.Header, "secret_changed": strings.TrimSpace(in.Secret) != "", "client_id": c.ClientID}
	if c.Kind == connect.KindOpenAPI {
		d["base_url"], d["spec_uploaded"] = c.BaseURL, strings.TrimSpace(in.Spec) != ""
	}
	return d
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// connectorAccount: a person connects, gives or forgets their own
// credential for a connector. Anyone in the organization may; the
// connector's grants decide whether their agents can use it.
func (pn *Panel) connectorAccount(q *req) error {
	if pn.Connect == nil {
		return errors.New("connectors are not available on this server")
	}
	ctx := q.r.Context()
	slug := q.r.PathValue("slug")
	c, err := pn.Connect.Get(ctx, q.org, slug)
	if errors.Is(err, connect.ErrNotFound) {
		return store.ErrNotFound
	}
	if err != nil {
		return err
	}
	back := "/panel/o/" + q.org + "/connectors"
	if q.form("back") == "connector" && q.admin() {
		back += "/" + slug
	}
	switch q.form("action") {
	case "connect":
		to, err := pn.Connect.StartOAuth(ctx, q.org, slug, q.user.ID)
		if err != nil {
			return q.back(back, err)
		}
		http.Redirect(q.w, q.r, to, http.StatusSeeOther)
		return nil
	case "key":
		if err := pn.Connect.SaveKey(ctx, q.org, slug, q.user.ID, q.r.PostFormValue("key")); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("Your key for %s is saved.", c.Name()), "connector.account", slug, map[string]any{"kind": connect.AccountKey})
	case "disconnect":
		if err := pn.Connect.Disconnect(ctx, q.org, slug, q.user.ID); err != nil && !errors.Is(err, connect.ErrNotFound) {
			return q.back(back, err)
		}
		return q.done(back, q.t("Your %s account is disconnected.", c.Name()), "connector.account.remove", slug, nil)
	}
	return q.back(back, errBadForm)
}

// connectorCallback is where a connector's authorization server sends the
// person back after signing in.
func (pn *Panel) connectorCallback(q *req) error {
	if pn.Connect == nil {
		return errors.New("connectors are not available on this server")
	}
	v := q.r.URL.Query()
	org, slug, err := pn.Connect.FinishOAuth(q.r.Context(), q.user.ID, v.Get("state"), v.Get("code"), v.Get("iss"))
	back := "/panel/"
	if org != "" {
		back = "/panel/o/" + org + "/connectors"
	}
	if err != nil {
		return q.back(back, err)
	}
	q.org = org
	return q.done(back, q.t("Your %s account is connected.", slug), "connector.account", slug, map[string]any{"kind": connect.AccountOAuth})
}
