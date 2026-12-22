// Package oauth is FireGuild's built-in OAuth 2.1 authorization server,
// following the MCP authorization specification (2026-07-28):
//
//   - discovery: protected resource metadata (RFC 9728) and authorization
//     server metadata (RFC 8414);
//   - client identification: Client ID Metadata Documents (preferred) and
//     dynamic client registration (RFC 7591, kept for older clients);
//   - authorization code with PKCE S256 only, tokens bound to the MCP
//     resource (RFC 8707), the iss response parameter (RFC 9207), rotating
//     refresh tokens with reuse detection, and revocation (RFC 7009).
//
// People sign in with a password they set through an invite link.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/i18n"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
)

// Server is the authorization server.
type Server struct {
	Store *store.Store
	Audit *audit.Log
	// Issuer is the public base URL, for example https://guild.example.com.
	Issuer string
	// Resource is the canonical MCP endpoint URL (Issuer + "/mcp").
	Resource string
	// DynamicRegistration enables RFC 7591 registration (default on).
	DynamicRegistration bool
	// FetchClientMetadata downloads Client ID Metadata Documents. Nil uses
	// a fetcher that only reaches public https addresses.
	FetchClientMetadata func(ctx context.Context, url string) ([]byte, error)
	// TrustProxyHeaders uses X-Forwarded-For for rate limiting and audit
	// (set it when a reverse proxy such as Caddy is in front).
	TrustProxyHeaders bool

	once    sync.Once
	cimd    *cimd
	limiter *limiter
}

// Session lifetimes.
const (
	webSessionTTL = 12 * time.Hour
	codeTTL       = time.Minute
	sessionCookie = "fg_session"
	loginCSRF     = "fg_login_csrf"
)

// scopeHelp describes each scope on the consent page.
var scopeHelp = map[string]string{
	identity.ScopeSkillsRead:    "Read the skills that apply to you.",
	identity.ScopeSkillsPropose: "Propose new skills and new versions.",
	identity.ScopeSkillsReview:  "Approve or reject proposals you are allowed to review. Publishing affects your whole team.",
	identity.ScopeMemoryRead:    "Read the team memory you can see: decisions, gotchas, rules, facts and your working notes.",
	identity.ScopeMemoryWrite:   "Record decisions, gotchas, rules and facts, write your working notes and flag items.",
	identity.ScopeConnectors:    "Call the tools of the connectors (other systems, like trackers or monitoring) your organization grants you, with the credential it set up.",
	identity.ScopeCardsRead:     "Read the cards of your projects.",
	identity.ScopeCardsWrite:    "Create cards and move them in your projects, as your role in each project allows.",
	identity.ScopeAdmin:         "Administer the organization. Only owners and admins can grant it.",
}

func (s *Server) init() {
	s.once.Do(func() {
		fetch := s.FetchClientMetadata
		if fetch == nil {
			fetch = safeFetch
		}
		s.cimd = &cimd{fetch: fetch, ttl: time.Hour}
		s.limiter = &limiter{max: 10, window: 15 * time.Minute, hits: map[string][]time.Time{}}
	})
}

// ResourceMetadataURL is where the protected resource metadata for the MCP endpoint lives.
func (s *Server) ResourceMetadataURL() string {
	return s.Issuer + "/.well-known/oauth-protected-resource" + strings.TrimPrefix(s.Resource, s.Issuer)
}

// Register adds the authorization server's routes to mux.
func (s *Server) Register(mux *http.ServeMux) {
	s.init()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.protectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.serverMetadata)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/authorize", s.consent)
	mux.HandleFunc("GET /oauth/login", s.loginPage)
	mux.HandleFunc("POST /oauth/login", s.login)
	mux.HandleFunc("POST /oauth/logout", s.logout)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/register", s.register)
	mux.HandleFunc("POST /oauth/revoke", s.revoke)
	mux.HandleFunc("OPTIONS /oauth/{endpoint}", cors(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	mux.HandleFunc("GET /invite/{code}", s.invite)
	mux.HandleFunc("POST /invite/{code}", s.invite)
}

func cors(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Mcp-Protocol-Version")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

// ---- Discovery ----

func (s *Server) protectedResource(w http.ResponseWriter, _ *http.Request) {
	cors(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"resource":                 s.Resource,
			"authorization_servers":    []string{s.Issuer},
			"scopes_supported":         identity.DefaultScopes,
			"bearer_methods_supported": []string{"header"},
			"resource_name":            "FireGuild",
		})
	})(w, nil)
}

func (s *Server) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	meta := map[string]any{
		"issuer":                                         s.Issuer,
		"authorization_endpoint":                         s.Issuer + "/oauth/authorize",
		"token_endpoint":                                 s.Issuer + "/oauth/token",
		"revocation_endpoint":                            s.Issuer + "/oauth/revoke",
		"scopes_supported":                               append(slices.Clone(identity.AllScopes), "offline_access"),
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	}
	if s.DynamicRegistration {
		meta["registration_endpoint"] = s.Issuer + "/oauth/register"
	}
	cors(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, meta) })(w, nil)
}

// ---- Clients ----

func (s *Server) client(r *http.Request, id string) (client, error) {
	if id == "" {
		return client{}, errors.New("client_id is missing")
	}
	if isMetadataURL(id) {
		return s.cimd.get(r.Context(), id)
	}
	c, err := s.Store.GetClient(id)
	if err != nil {
		return client{}, errors.New("unknown client_id")
	}
	return client{ID: c.ID, Name: c.Name, RedirectURIs: c.RedirectURIs}, nil
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	cors(func(w http.ResponseWriter, r *http.Request) {
		if !s.DynamicRegistration {
			oauthError(w, http.StatusForbidden, "access_denied", "dynamic client registration is disabled; use a client ID metadata document")
			return
		}
		if !s.limiter.allow("register:" + s.clientIP(r)) {
			oauthError(w, http.StatusTooManyRequests, "slow_down", "too many registrations")
			return
		}
		var req struct {
			ClientName              string   `json:"client_name"`
			RedirectURIs            []string `json:"redirect_uris"`
			GrantTypes              []string `json:"grant_types"`
			ResponseTypes           []string `json:"response_types"`
			TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "body must be JSON client metadata")
			return
		}
		if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 10 {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "give 1 to 10 redirect_uris")
			return
		}
		for _, u := range req.RedirectURIs {
			if err := validRedirectURI(u); err != nil {
				oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
				return
			}
		}
		for _, g := range req.GrantTypes {
			if g != "authorization_code" && g != "refresh_token" {
				oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "unsupported grant type "+g)
				return
			}
		}
		name := strings.TrimSpace(req.ClientName)
		if len(name) > 100 {
			name = name[:100]
		}
		if name == "" {
			name = "MCP client"
		}
		c, err := s.Store.RegisterClient(name, req.RedirectURIs)
		if err != nil {
			oauthError(w, http.StatusInternalServerError, "server_error", "could not register the client")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"client_id":                  c.ID,
			"client_id_issued_at":        c.CreatedAt.Unix(),
			"client_name":                c.Name,
			"redirect_uris":              c.RedirectURIs,
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none",
		})
	})(w, r)
}

// ---- Authorization ----

// authParams are the authorization request parameters we carry through
// login and consent.
var authParams = []string{"response_type", "client_id", "redirect_uri", "code_challenge", "code_challenge_method", "state", "scope", "resource"}

type authRequest struct {
	values url.Values
	client client
}

// checkRequest validates an authorization request. Errors before the client
// and redirect URI are trusted are shown to the user; later errors go back
// to the client in the redirect.
func (s *Server) checkRequest(r *http.Request, v url.Values) (*authRequest, string, string, bool) {
	c, err := s.client(r, v.Get("client_id"))
	if err != nil {
		return nil, "Unknown application", err.Error(), false
	}
	redirect := v.Get("redirect_uri")
	if redirect == "" || !c.allows(redirect) {
		return nil, "Wrong return address", "The application asked to return to an address it did not register.", false
	}
	return &authRequest{values: v, client: c}, "", "", true
}

// redirectError sends an OAuth error back to the client.
func (s *Server) redirectError(w http.ResponseWriter, r *http.Request, ar *authRequest, code, desc string) {
	u, _ := url.Parse(ar.values.Get("redirect_uri"))
	q := u.Query()
	q.Set("error", code)
	if desc != "" {
		q.Set("error_description", desc)
	}
	if st := ar.values.Get("state"); st != "" {
		q.Set("state", st)
	}
	q.Set("iss", s.Issuer)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// protocolError checks the parts of the request that are reported to the client.
func (s *Server) protocolError(v url.Values) (string, string) {
	if v.Get("response_type") != "code" {
		return "unsupported_response_type", "only response_type=code is supported"
	}
	if v.Get("code_challenge") == "" || v.Get("code_challenge_method") != "S256" {
		return "invalid_request", "PKCE with code_challenge_method=S256 is required"
	}
	if res := v.Get("resource"); res != "" && strings.TrimSuffix(res, "/") != s.Resource {
		return "invalid_target", "this server only issues tokens for " + s.Resource
	}
	return "", ""
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	ar, title, msg, ok := s.checkRequest(r, v)
	if !ok {
		message(w, r, http.StatusBadRequest, title, msg)
		return
	}
	if code, desc := s.protocolError(v); code != "" {
		s.redirectError(w, r, ar, code, desc)
		return
	}
	ws, _, err := s.session(r)
	if err != nil {
		s.showLogin(w, r, ar.client.Name, "", "", http.StatusOK)
		return
	}
	s.showConsent(w, r, ar, ws, "")
}

func (s *Server) session(r *http.Request) (store.WebSession, string, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return store.WebSession{}, "", errors.New("no session")
	}
	ws, err := s.Store.WebSession(c.Value)
	return ws, c.Value, err
}

func (s *Server) secure() bool { return strings.HasPrefix(s.Issuer, "https://") }

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode})
}

func (s *Server) showLogin(w http.ResponseWriter, r *http.Request, clientName, login, errMsg string, status int) {
	csrf := randomString()
	s.setCookie(w, loginCSRF, csrf, 3600)
	cont := r.URL.RequestURI()
	if r.Method == http.MethodPost {
		cont = r.PostFormValue("continue")
	}
	render(w, r, status, "login", map[string]any{"Title": "Sign in", "ClientName": clientName, "CSRF": csrf,
		"Continue": cont, "Login": login, "Error": errMsg})
}

// safeContinue only allows returning to the authorization endpoint or the panel.
func safeContinue(c string) string {
	if strings.Contains(c, "//") || strings.ContainsAny(c, "\\\r\n") {
		return ""
	}
	if strings.HasPrefix(c, "/oauth/authorize?") || c == "/panel" || strings.HasPrefix(c, "/panel/") {
		return c
	}
	return ""
}

// loginPage shows the sign-in form for the panel (?continue=/panel/...).
func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	cont := safeContinue(r.URL.Query().Get("continue"))
	if cont == "" {
		cont = "/panel/"
	}
	if _, _, err := s.session(r); err == nil {
		http.Redirect(w, r, cont, http.StatusSeeOther)
		return
	}
	csrf := randomString()
	s.setCookie(w, loginCSRF, csrf, 3600)
	render(w, r, http.StatusOK, "login", map[string]any{"Title": "Sign in", "CSRF": csrf, "Continue": cont})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	cont := safeContinue(r.PostFormValue("continue"))
	c, err := r.Cookie(loginCSRF)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.PostFormValue("csrf"))) != 1 {
		message(w, r, http.StatusForbidden, "Expired form", "Go back to your application and connect again.")
		return
	}
	login := strings.TrimSpace(r.PostFormValue("login"))
	name := ""
	if cont != "" {
		if u, err := url.Parse(cont); err == nil {
			if cl, err := s.client(r, u.Query().Get("client_id")); err == nil {
				name = cl.Name
			}
		}
	}
	ip := s.clientIP(r)
	account, address := "account:"+strings.ToLower(login), "ip:"+ip
	now := time.Now()
	until, err := s.Store.LoginLock(now, account, address)
	if err != nil {
		message(w, r, http.StatusInternalServerError, "Something went wrong", "Try again.")
		return
	}
	if !until.IsZero() {
		_ = s.Audit.Record(audit.Event{Actor: login, Action: "auth.login.throttled", Detail: map[string]any{"ip": ip, "until": until.UTC().Format(time.RFC3339)}})
		w.Header().Set("Retry-After", strconv.Itoa(int(until.Sub(now).Seconds())+1))
		s.showLogin(w, r, name, login, i18n.T(i18n.Pick(r), "Too many failed attempts. Wait %s and try again.", waitText(i18n.Pick(r), until.Sub(now))), http.StatusTooManyRequests)
		return
	}
	u, err := s.Store.CheckPassword(login, r.PostFormValue("password"))
	if err != nil {
		detail := map[string]any{"ip": ip}
		for key, policy := range map[string]lockPolicy{account: accountLock, address: addressLock} {
			n, locked, err := s.Store.LoginFailed(key, now, failuresForgotten, policy.wait)
			if err != nil {
				continue
			}
			if key == account {
				detail["failures"] = n
			}
			if !locked.IsZero() {
				detail["locked_"+strings.SplitN(key, ":", 2)[0]] = locked.UTC().Format(time.RFC3339)
			}
		}
		_ = s.Audit.Record(audit.Event{Actor: login, Action: "auth.login.failed", Detail: detail})
		s.showLogin(w, r, name, login, "Wrong user or password.", http.StatusUnauthorized)
		return
	}
	_ = s.Store.LoginSucceeded(account)
	cookie, err := s.Store.CreateWebSession(u.ID, webSessionTTL)
	if err != nil {
		message(w, r, http.StatusInternalServerError, "Something went wrong", "Try again.")
		return
	}
	_ = s.Audit.Record(audit.Event{Actor: u.ID, Action: "auth.login", Detail: map[string]any{"ip": s.clientIP(r)}})
	s.setCookie(w, sessionCookie, cookie, int(webSessionTTL.Seconds()))
	s.setCookie(w, loginCSRF, "", -1)
	if cont == "" {
		message(w, r, http.StatusOK, "Signed in", "You can close this page and go back to your application.")
		return
	}
	http.Redirect(w, r, cont, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	ws, cookie, err := s.session(r)
	if err == nil && subtle.ConstantTimeCompare([]byte(ws.CSRF), []byte(r.PostFormValue("csrf"))) == 1 {
		_ = s.Store.DeleteWebSession(cookie)
		s.setCookie(w, sessionCookie, "", -1)
	}
	if cont := safeContinue(r.PostFormValue("continue")); cont != "" {
		http.Redirect(w, r, cont, http.StatusSeeOther)
		return
	}
	message(w, r, http.StatusOK, "Signed out", "You can close this page.")
}

type scopeOption struct {
	Name, Help string
	Checked    bool
}

// requestedScopes keeps the hub scopes of a request, defaulting to read and propose.
func requestedScopes(raw string) []string {
	var out []string
	for _, sc := range strings.Fields(raw) {
		if identity.ValidScope(sc) && !slices.Contains(out, sc) {
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		out = slices.Clone(identity.DefaultScopes)
	}
	return out
}

func (s *Server) showConsent(w http.ResponseWriter, r *http.Request, ar *authRequest, ws store.WebSession, errMsg string) {
	orgs, err := s.Store.UserOrgs(ws.UserID)
	if err != nil || len(orgs) == 0 {
		message(w, r, http.StatusForbidden, "No organization", "Your account is not a member of any organization yet. Ask an admin to add you.")
		return
	}
	var projects []string
	anyAdmin := false
	for _, m := range orgs {
		anyAdmin = anyAdmin || m.Role == identity.RoleOwner || m.Role == identity.RoleAdmin
		p, err := s.Store.Principal(m.Org, ws.UserID)
		if err != nil {
			continue
		}
		for slug := range p.Projects {
			projects = append(projects, slug)
		}
	}
	slices.Sort(projects)
	projects = slices.Compact(projects)
	want := requestedScopes(ar.values.Get("scope"))
	var scopes []scopeOption
	for _, sc := range identity.AllScopes {
		if sc == identity.ScopeAdmin && !anyAdmin {
			continue // nobody could grant it here
		}
		scopes = append(scopes, scopeOption{Name: sc, Help: scopeHelp[sc], Checked: slices.Contains(want, sc)})
	}
	params := map[string]string{}
	for _, k := range authParams {
		if v := ar.values.Get(k); v != "" {
			params[k] = v
		}
	}
	redirect, _ := url.Parse(ar.values.Get("redirect_uri"))
	host := redirect.Scheme + "://" + redirect.Host
	cont := "/oauth/authorize?" + ar.values.Encode()
	render(w, r, http.StatusOK, "consent", map[string]any{"Title": "Allow access", "ClientName": ar.client.Name,
		"User": ws.UserID, "RedirectHost": host, "CSRF": ws.CSRF, "Params": params, "Orgs": orgs,
		"Projects": projects, "Scopes": scopes, "Continue": cont, "Error": errMsg})
}

func (s *Server) consent(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		message(w, r, http.StatusBadRequest, "Bad request", "The form could not be read.")
		return
	}
	v := url.Values{}
	for _, k := range authParams {
		if x := r.PostForm.Get(k); x != "" {
			v.Set(k, x)
		}
	}
	ar, title, msg, ok := s.checkRequest(r, v)
	if !ok {
		message(w, r, http.StatusBadRequest, title, msg)
		return
	}
	ws, _, err := s.session(r)
	if err != nil {
		s.showLogin(w, r, ar.client.Name, "", "Your session expired. Sign in again.", http.StatusUnauthorized)
		return
	}
	if subtle.ConstantTimeCompare([]byte(ws.CSRF), []byte(r.PostForm.Get("csrf"))) != 1 {
		message(w, r, http.StatusForbidden, "Expired form", "Go back to your application and connect again.")
		return
	}
	if code, desc := s.protocolError(v); code != "" {
		s.redirectError(w, r, ar, code, desc)
		return
	}
	if r.PostForm.Get("decision") != "allow" {
		_ = s.Audit.Record(audit.Event{Actor: ws.UserID, Action: "oauth.deny", Target: ar.client.ID})
		s.redirectError(w, r, ar, "access_denied", "the user denied access")
		return
	}
	var scopes []string
	for _, sc := range r.PostForm["scope_grant"] {
		if identity.ValidScope(sc) && !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 0 {
		s.showConsent(w, r, ar, ws, "Choose at least one permission.")
		return
	}
	org, project := r.PostForm.Get("org"), r.PostForm.Get("project")
	code, err := s.Store.CreateCode(store.AuthGrant{
		ClientID: ar.client.ID, RedirectURI: v.Get("redirect_uri"), Challenge: v.Get("code_challenge"),
		UserID: ws.UserID, Org: org, Scopes: scopes, Project: project, Resource: s.Resource,
	}, codeTTL)
	if err != nil {
		s.showConsent(w, r, ar, ws, err.Error())
		return
	}
	_ = s.Audit.Record(audit.Event{Org: org, Actor: ws.UserID, Action: "oauth.authorize", Target: ar.client.ID,
		Detail: map[string]any{"client": ar.client.Name, "scopes": scopes, "project": project}})
	u, _ := url.Parse(v.Get("redirect_uri"))
	q := u.Query()
	q.Set("code", code)
	if st := v.Get("state"); st != "" {
		q.Set("state", st)
	}
	q.Set("iss", s.Issuer)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// ---- Token endpoint ----

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	cors(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_request", "send application/x-www-form-urlencoded parameters")
			return
		}
		f := r.PostForm
		clientID := f.Get("client_id")
		if clientID == "" {
			if id, _, ok := r.BasicAuth(); ok {
				clientID, _ = url.QueryUnescape(id)
			}
		}
		if clientID == "" {
			oauthError(w, http.StatusUnauthorized, "invalid_client", "client_id is required")
			return
		}
		if res := f.Get("resource"); res != "" && strings.TrimSuffix(res, "/") != s.Resource {
			oauthError(w, http.StatusBadRequest, "invalid_target", "this server only issues tokens for "+s.Resource)
			return
		}
		var pair store.TokenPair
		var err error
		switch f.Get("grant_type") {
		case "authorization_code":
			pair, err = s.exchange(clientID, f)
		case "refresh_token":
			pair, err = s.Store.Refresh(f.Get("refresh_token"), clientID, strings.TrimSuffix(f.Get("resource"), "/"))
		default:
			oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
			return
		}
		if err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "the code or refresh token is invalid, expired or already used")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token":  pair.Access,
			"token_type":    "Bearer",
			"expires_in":    int(pair.AccessTTL.Seconds()),
			"refresh_token": pair.Refresh,
			"scope":         strings.Join(pair.Scopes, " "),
		})
	})(w, r)
}

func (s *Server) exchange(clientID string, f url.Values) (store.TokenPair, error) {
	code := f.Get("code")
	g, err := s.Store.ConsumeCode(code)
	if err != nil {
		return store.TokenPair{}, err
	}
	if g.ClientID != clientID || g.RedirectURI != f.Get("redirect_uri") {
		return store.TokenPair{}, store.ErrInvalidGrant
	}
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(g.Challenge)) != 1 {
		return store.TokenPair{}, store.ErrInvalidGrant
	}
	return s.Store.IssueTokens(g, store.CodeFamily(code))
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	cors(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.PostForm.Get("token") == "" {
			oauthError(w, http.StatusBadRequest, "invalid_request", "token is required")
			return
		}
		_ = s.Store.RevokeByValue(r.PostForm.Get("token"))
		w.WriteHeader(http.StatusOK)
	})(w, r)
}

// ---- Invites ----

func (s *Server) invite(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	user, err := s.Store.InviteUser(code)
	if err != nil {
		message(w, r, http.StatusNotFound, "Link not valid", err.Error())
		return
	}
	if r.Method == http.MethodGet {
		csrf := randomString()
		s.setCookie(w, loginCSRF, csrf, 3600)
		render(w, r, http.StatusOK, "invite", map[string]any{"Title": "Set your password", "User": user, "Min": store.MinPasswordLength, "CSRF": csrf})
		return
	}
	c, err := r.Cookie(loginCSRF)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.PostFormValue("csrf"))) != 1 {
		message(w, r, http.StatusForbidden, "Expired form", "Open the invite link again.")
		return
	}
	again := func(msg string) {
		csrf := randomString()
		s.setCookie(w, loginCSRF, csrf, 3600)
		render(w, r, http.StatusBadRequest, "invite", map[string]any{"Title": "Set your password", "User": user, "Min": store.MinPasswordLength, "CSRF": csrf, "Error": msg})
	}
	if r.PostFormValue("password") != r.PostFormValue("confirm") {
		again("The passwords do not match.")
		return
	}
	if _, err := s.Store.UseInvite(code, r.PostFormValue("password")); err != nil {
		again(err.Error())
		return
	}
	_ = s.Audit.Record(audit.Event{Actor: user, Action: "auth.password.set"})
	s.setCookie(w, loginCSRF, "", -1)
	render(w, r, http.StatusOK, "message", map[string]any{"Title": "Password saved",
		"Message": i18n.T(i18n.Pick(r), "Done, %s. Connect your agent to %s and it will ask you to sign in, or open the panel to see your organization.", user, s.Resource),
		"Link":    "/panel/", "LinkText": "Open the panel"})
}

// ---- Helpers ----

func randomString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) clientIP(r *http.Request) string {
	if s.TrustProxyHeaders {
		// The last address is the one the proxy in front added; earlier
		// ones come from the client and can be made up.
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			all := strings.Split(xff[len(xff)-1], ",")
			if last := strings.TrimSpace(all[len(all)-1]); last != "" {
				return last
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Failed sign-ins lock an account, and an address, for a while that
// doubles with each further failure (docs/spec/08). The account's count
// starts over when it signs in; the address's does not, so one known
// password cannot reset a guessing run.
type lockPolicy struct {
	free  int           // failures in a row before the first wait
	first time.Duration // the first wait
	max   time.Duration // the longest wait
}

var (
	accountLock = lockPolicy{free: 5, first: time.Minute, max: time.Hour}
	addressLock = lockPolicy{free: 20, first: time.Minute, max: time.Hour}
)

// failuresForgotten: failures older than this no longer count.
const failuresForgotten = 24 * time.Hour

func (p lockPolicy) wait(failures int) time.Duration {
	if failures < p.free {
		return 0
	}
	d := p.first
	for i := p.free; i < failures && d < p.max; i++ {
		d *= 2
	}
	return min(d, p.max)
}

func waitText(lang string, d time.Duration) string {
	if m := int(d.Round(time.Minute).Minutes()); m > 1 {
		return i18n.T(lang, "%d minutes", m)
	}
	return i18n.T(lang, "a minute")
}

// limiter is a small sliding-window rate limiter for registrations.
type limiter struct {
	max    int
	window time.Duration
	mu     sync.Mutex
	hits   map[string][]time.Time
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	recent := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.max {
		l.hits[key] = recent
		return false
	}
	l.hits[key] = append(recent, now)
	if len(l.hits) > 10000 {
		for k, v := range l.hits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > l.window {
				delete(l.hits, k)
			}
		}
	}
	return true
}
