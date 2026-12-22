// Package panel is FireGuild's web panel: the same administration as the
// CLI, for the people of each organization, behind the browser sign-in of
// the authorization server.
//
// Every page acts as the signed-in person, with the permissions of spec 11.
// Being superadmin does not open an organization's content: it only opens
// the instance page.
package panel

import (
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/consolidate"
	"github.com/phmotad/fireguild/internal/curate"
	"github.com/phmotad/fireguild/internal/gitevents"
	"github.com/phmotad/fireguild/internal/i18n"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/sessions"
	"github.com/phmotad/fireguild/internal/skills"
	"github.com/phmotad/fireguild/internal/store"
)

// Runtime is what the panel needs of an organization besides the registry.
type Runtime struct {
	Catalog   *skills.Catalog
	Proposals *proposals.Service
}

// Panel serves /panel/.
type Panel struct {
	Store *store.Store
	Audit *audit.Log
	// PublicURL is the instance's public base URL (for invite links and setup help).
	PublicURL string
	// Org opens the runtime of an organization.
	Org func(slug string) (Runtime, error)
	// Memory is the team memory; nil hides the memory pages.
	Memory *memory.Service
	// LLM holds the organizations' model providers; nil hides the page.
	LLM *llm.Service
	// Git receives the organizations' git webhooks; nil hides the page.
	Git *gitevents.Service
	// Consolidation proposes knowledge each day; nil hides its controls.
	Consolidation *consolidate.Service
	// Curation reviews the knowledge each week; nil hides its controls.
	Curation *curate.Service
	// Connect holds the gateway's connectors; nil hides the page.
	Connect *connect.Service
	// Cards are the projects' own cards; nil hides the page.
	Cards *cards.Service
	// Sessions shows agent sessions; nil hides the page.
	Sessions *sessions.Service
	// CodeMode shows the record of Code Mode runs.
	CodeMode bool
	// EvalPrincipal gives the eyes reference cases search with.
	EvalPrincipal func(org string) func(user string) (identity.Principal, error)
}

const (
	sessionCookie = "fg_session" // set by the authorization server's login
	flashCookie   = "fg_flash"
)

// Register mounts the panel routes.
func (pn *Panel) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", redirectTo("/panel/"))
	mux.HandleFunc("GET /panel", redirectTo("/panel/"))
	mux.HandleFunc("GET /panel/{$}", pn.signedIn(pn.home))
	mux.HandleFunc("GET /panel/lang", setLang)

	mux.HandleFunc("GET "+connect.CallbackPath, pn.signedIn(pn.connectorCallback))
	mux.HandleFunc("GET "+connect.ClientMetadataPath, func(w http.ResponseWriter, _ *http.Request) {
		if pn.Connect == nil {
			http.NotFound(w, nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(pn.Connect.ClientMetadata())
	})
	mux.HandleFunc("GET /panel/static/board.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		io.WriteString(w, boardJS)
	})
	mux.HandleFunc("GET /panel/static/panel.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		io.WriteString(w, panelJS)
	})
	mux.HandleFunc("GET /panel/me", pn.signedIn(pn.profile))
	mux.HandleFunc("POST /panel/me", pn.signedIn(pn.profileSave))
	mux.HandleFunc("POST /panel/me/theme", pn.signedIn(pn.profileTheme))
	mux.HandleFunc("GET /panel/instance", pn.signedIn(pn.superadmin(pn.instance)))
	mux.HandleFunc("POST /panel/instance/orgs", pn.signedIn(pn.superadmin(pn.instanceCreateOrg)))
	mux.HandleFunc("POST /panel/instance/users", pn.signedIn(pn.superadmin(pn.instanceCreateUser)))
	mux.HandleFunc("POST /panel/instance/users/{user}", pn.signedIn(pn.superadmin(pn.instanceUserAction)))
	mux.HandleFunc("GET /panel/instance/audit", pn.signedIn(pn.superadmin(pn.instanceAudit)))

	org := func(pattern string, h func(*req) error) {
		mux.HandleFunc(pattern, pn.signedIn(pn.member(h)))
	}
	org("GET /panel/o/{org}/{$}", pn.overview)
	org("GET /panel/o/{org}/review", pn.reviewInbox)
	org("POST /panel/o/{org}/settings", pn.settings)
	org("GET /panel/o/{org}/skills", pn.skillList)
	org("GET /panel/o/{org}/skill", pn.skillShow)
	org("POST /panel/o/{org}/skill/remove", pn.skillRemove)
	org("GET /panel/o/{org}/proposals", pn.proposalList)
	org("GET /panel/o/{org}/proposals/{id}", pn.proposalShow)
	org("POST /panel/o/{org}/proposals/{id}", pn.proposalDecide)
	org("GET /panel/o/{org}/memory", pn.memoryList)
	org("GET /panel/o/{org}/memory/{id}", pn.memoryShow)
	org("POST /panel/o/{org}/memory/{id}", pn.memoryAction)
	org("GET /panel/o/{org}/memory-review", pn.memoryReview)
	org("POST /panel/o/{org}/memory-review", pn.memoryReviewAction)
	org("GET /panel/o/{org}/curation", pn.curationPage)
	org("POST /panel/o/{org}/curation", pn.curationAction)
	org("GET /panel/o/{org}/memory-eval", pn.memoryEval)
	org("POST /panel/o/{org}/memory-eval", pn.memoryEvalAction)
	org("GET /panel/o/{org}/llm", pn.llmPage)
	org("POST /panel/o/{org}/llm", pn.llmAction)
	org("GET /panel/o/{org}/cards", pn.cardsPage)
	org("POST /panel/o/{org}/cards", pn.cardsAction)
	org("GET /panel/o/{org}/cards/live", pn.cardsLive)
	org("GET /panel/o/{org}/cards/{ref}", pn.cardPage)
	org("GET /panel/o/{org}/sessions", pn.sessionsPage)
	org("GET /panel/o/{org}/people", pn.peoplePage)
	org("GET /panel/o/{org}/people/{user}", pn.personPage)
	org("POST /panel/o/{org}/sessions", pn.sessionsAction)
	org("GET /panel/o/{org}/sessions/{user}/{id}", pn.sessionPage)
	org("POST /panel/o/{org}/cards/{ref}", pn.cardAction)
	org("GET /panel/o/{org}/connectors", pn.connectorsPage)
	org("POST /panel/o/{org}/connectors", pn.connectorsAction)
	org("GET /panel/o/{org}/connectors/{slug}", pn.connectorPage)
	org("POST /panel/o/{org}/connectors/{slug}", pn.connectorAction)
	org("POST /panel/o/{org}/connectors/{slug}/account", pn.connectorAccount)
	org("GET /panel/o/{org}/git", pn.gitPage)
	org("POST /panel/o/{org}/git", pn.gitAction)
	org("GET /panel/o/{org}/members", pn.members)
	org("POST /panel/o/{org}/members", pn.memberAction)
	org("POST /panel/o/{org}/invite", pn.invite)
	org("GET /panel/o/{org}/teams", pn.teams)
	org("POST /panel/o/{org}/teams", pn.teamAction)
	org("GET /panel/o/{org}/projects", pn.projects)
	org("POST /panel/o/{org}/projects", pn.projectCreate)
	org("GET /panel/o/{org}/projects/{project}", pn.projectShow)
	org("POST /panel/o/{org}/projects/{project}", pn.projectAction)
	org("GET /panel/o/{org}/tokens", pn.tokens)
	org("POST /panel/o/{org}/tokens", pn.tokenAction)
	org("GET /panel/o/{org}/audit", pn.orgAudit)
}

func redirectTo(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, path, http.StatusSeeOther) }
}

// req is one request of a signed-in person.
type req struct {
	w     http.ResponseWriter
	r     *http.Request
	pn    *Panel
	user  store.User
	csrf  string
	orgs  []store.Member
	lang  string // the page's language (internal/i18n)
	prefs store.Prefs

	// Set on organization pages.
	org string
	p   identity.Principal
	rt  Runtime
}

// setLang keeps the chosen language in a cookie for a year and goes back
// to the panel page it was chosen on.
func setLang(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("l")
	if !i18n.Supported(lang) {
		lang = i18n.English
	}
	http.SetCookie(w, &http.Cookie{Name: i18n.Cookie, Value: lang, Path: "/", MaxAge: 365 * 24 * 3600,
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	next := r.URL.Query().Get("next")
	if !strings.HasPrefix(next, "/panel/") || strings.Contains(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		next = "/panel/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// errForbidden makes a handler answer 403.
var errForbidden = errors.New("you do not have permission for this")

func (pn *Panel) signedIn(h func(*req) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		var ws store.WebSession
		if err == nil {
			ws, err = pn.Store.WebSession(c.Value)
		}
		if err != nil {
			// Back to the same page, query included (?project=…), unless
			// the sign-in page would refuse it.
			cont := r.URL.RequestURI()
			if strings.Contains(cont, "//") || strings.ContainsAny(cont, "\\\r\n") {
				cont = r.URL.Path
			}
			if r.Method != http.MethodGet {
				cont = "/panel/"
			}
			http.Redirect(w, r, "/oauth/login?continue="+url.QueryEscape(cont), http.StatusSeeOther)
			return
		}
		u, err := pn.Store.GetUser(ws.UserID)
		if err != nil {
			fail(w, i18n.Pick(r), http.StatusInternalServerError, "Something went wrong", "Try again.")
			return
		}
		q := &req{w: w, r: r, pn: pn, user: u, csrf: ws.CSRF, lang: i18n.Pick(r)}
		if q.prefs, err = pn.Store.Prefs(u.ID); err == nil && q.prefs.Lang != "" && i18n.Supported(q.prefs.Lang) {
			q.lang = q.prefs.Lang
		}
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil || !sameOrigin(r) ||
				subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(ws.CSRF)) != 1 {
				fail(w, i18n.Pick(r), http.StatusForbidden, "Expired form", "Reload the page and try again.")
				return
			}
		}
		if q.orgs, err = pn.Store.UserOrgs(u.ID); err != nil {
			fail(w, i18n.Pick(r), http.StatusInternalServerError, "Something went wrong", "Try again.")
			return
		}
		if err := h(q); err != nil {
			q.fail(err)
		}
	}
}

// sameOrigin refuses cross-site posts when the browser says where they come from.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func (pn *Panel) superadmin(h func(*req) error) func(*req) error {
	return func(q *req) error {
		if !q.user.Superadmin {
			return errForbidden
		}
		return h(q)
	}
}

func (pn *Panel) member(h func(*req) error) func(*req) error {
	return func(q *req) error {
		q.org = q.r.PathValue("org")
		p, err := pn.Store.Principal(q.org, q.user.ID)
		if err != nil {
			fail(q.w, q.lang, http.StatusNotFound, "Not found", "This organization does not exist or you are not a member of it.")
			return nil
		}
		// The person acts in the browser; review rights still follow their roles.
		p.Scopes = []string{identity.ScopeSkillsRead, identity.ScopeSkillsPropose, identity.ScopeSkillsReview, identity.ScopeMemoryRead, identity.ScopeMemoryWrite, identity.ScopeConnectors}
		q.p = p
		if q.rt, err = pn.Org(q.org); err != nil {
			return err
		}
		return h(q)
	}
}

func (q *req) admin() bool { return q.p.IsOrgAdmin() }
func (q *req) owner() bool { return q.p.OrgRole == identity.RoleOwner }

// record writes an audit event for a change made in the panel.
func (q *req) record(action, target string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["via"] = "panel"
	return q.pn.Audit.Record(audit.Event{Org: q.org, Actor: q.user.ID, Action: action, Target: target, Detail: detail})
}

// done records a change and returns to a page with a confirmation.
func (q *req) done(back, msg, action, target string, detail map[string]any) error {
	if err := q.record(action, target, detail); err != nil {
		return err
	}
	q.flash("ok:" + q.t(msg))
	http.Redirect(q.w, q.r, back, http.StatusSeeOther)
	return nil
}

// back returns to a page with an error the person can fix.
func (q *req) back(path string, err error) error {
	q.flash("err:" + i18n.Message(q.lang, humanError(err)))
	http.Redirect(q.w, q.r, path, http.StatusSeeOther)
	return nil
}

func (q *req) flash(v string) {
	http.SetCookie(q.w, &http.Cookie{Name: flashCookie, Value: url.QueryEscape(v), Path: "/panel/", MaxAge: 60,
		HttpOnly: true, Secure: strings.HasPrefix(q.pn.PublicURL, "https://"), SameSite: http.SameSiteLaxMode})
}

func (q *req) takeFlash() (ok, bad string) {
	c, err := q.r.Cookie(flashCookie)
	if err != nil {
		return "", ""
	}
	http.SetCookie(q.w, &http.Cookie{Name: flashCookie, Path: "/panel/", MaxAge: -1})
	v, _ := url.QueryUnescape(c.Value)
	if msg, found := strings.CutPrefix(v, "ok:"); found {
		return msg, ""
	}
	return "", strings.TrimPrefix(v, "err:")
}

func humanError(err error) string {
	msg := err.Error()
	for _, p := range []string{"forbidden: ", "store: "} {
		msg = strings.ReplaceAll(msg, p, "")
	}
	return msg
}

func (q *req) fail(err error) {
	switch {
	case errors.Is(err, errForbidden), errors.Is(err, identity.ErrForbidden):
		fail(q.w, q.lang, http.StatusForbidden, "Not allowed", humanError(err))
	case errors.Is(err, store.ErrNotFound), errors.Is(err, cards.ErrNotFound), errors.Is(err, sessions.ErrNotFound):
		fail(q.w, q.lang, http.StatusNotFound, "Not found", humanError(err))
	default:
		fail(q.w, q.lang, http.StatusInternalServerError, "Something went wrong", humanError(err))
	}
}

// render writes a panel page.
func (q *req) render(page, title, nav string, data map[string]any) error {
	ok, bad := q.takeFlash()
	v := map[string]any{
		"Title": title, "Nav": nav, "User": q.user, "CSRF": q.csrf, "Orgs": q.orgs,
		"Org": q.org, "Role": q.p.OrgRole, "Admin": q.org != "" && q.admin(), "Owner": q.org != "" && q.owner(),
		"OK": ok, "Err": bad, "Path": q.r.URL.Path, "D": data,
		"Theme": q.prefs.Theme, "Density": q.prefs.Density, "Zone": q.prefs.TimeZone,
	}
	if q.org != "" {
		v["Pending"] = len(q.reviewable())
		v["MemoryOn"] = q.pn.Memory != nil
		v["LLMOn"] = q.pn.LLM != nil
		v["GitOn"] = q.pn.Git != nil
		v["ConnectOn"] = q.pn.Connect != nil
		v["CardsOn"] = q.pn.Cards != nil
		v["SessionsOn"] = q.pn.Sessions != nil
		v["MemoryPending"] = len(q.reviewQueue()) + len(q.suggestions())
		v["CurationOn"] = q.pn.Curation != nil
		if q.pn.Curation != nil {
			v["CurationPending"] = len(q.curation())
		}
		v["ReviewCount"] = v["Pending"].(int) + v["MemoryPending"].(int)
		if n, ok := v["CurationPending"].(int); ok {
			v["ReviewCount"] = v["ReviewCount"].(int) + n
		}
	}
	return writePage(q.w, q.lang, http.StatusOK, page, v)
}

// renderPart writes a piece of a page (the board, refreshed in place),
// leaving the flash message for the next whole page.
func (q *req) renderPart(name string, data map[string]any) error {
	return writePage(q.w, q.lang, http.StatusOK, name, map[string]any{"Org": q.org, "CSRF": q.csrf, "User": q.user, "D": data, "Zone": q.prefs.TimeZone})
}

// t translates a text for the person, formatting it with args.
func (q *req) t(text string, args ...any) string { return i18n.T(q.lang, text, args...) }

// label is a database value's name for the person ("needs_review" → "Needs review").
func (q *req) label(group, value string) string { return labelIn(q.lang, group, value) }

func (q *req) form(name string) string { return strings.TrimSpace(q.r.PostFormValue(name)) }

// seesLayer says whether the person may read skills of a layer in the panel.
func (q *req) seesLayer(l skills.Layer) bool {
	switch l.Kind {
	case skills.KindOrg:
		return true
	case skills.KindTeam:
		return q.p.InTeam(l.Name) || q.admin()
	case skills.KindProject:
		return q.p.ProjectRole(l.Name) != ""
	case skills.KindUser:
		return l.Name == q.user.ID
	}
	return false
}

// reviewable lists pending proposals the person may decide.
func (q *req) reviewable() []*proposals.Proposal {
	list, err := q.rt.Proposals.List(proposals.StatusPending)
	if err != nil {
		return nil
	}
	var out []*proposals.Proposal
	for _, p := range list {
		if proposals.CanDecide(q.p, p) {
			out = append(out, p)
		}
	}
	return out
}
