package server

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

const redirectURL = "http://127.0.0.1:9/callback"

var hiddenRe = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

func hidden(page string) url.Values {
	v := url.Values{}
	for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
		v.Set(m[1], html.UnescapeString(m[2]))
	}
	return v
}

// browser is a cookie-keeping HTTP client that stops at the client's redirect URI.
func browser(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, _ []*http.Request) error {
		if strings.HasPrefix(req.URL.String(), redirectURL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return string(b)
}

func oauthHub(t *testing.T) (*Hub, *httptest.Server) {
	t.Helper()
	cfg := config.Default(t.TempDir())
	cfg.DatabaseURL = pgtest.URL(t)
	hub, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	must(t, err)
	t.Cleanup(func() { hub.Close() })
	srv := httptest.NewUnstartedServer(nil)
	srv.Start()
	t.Cleanup(srv.Close)
	cfg.PublicURL = srv.URL
	hub.Store.Resource = srv.URL + "/mcp"
	srv.Config.Handler = hub.Handler()

	st := hub.Store
	for _, id := range []string{"ana", "bob"} {
		_, err := st.CreateUser(store.User{ID: id, Email: id + "@example.com"})
		must(t, err)
	}
	_, err = st.CreateOrg(store.Org{Slug: "acme"}, "bob")
	must(t, err)
	must(t, st.SetMember("acme", "ana", identity.RoleMember))
	_, err = st.CreateProject(store.Project{Org: "acme", Slug: "app"})
	must(t, err)
	return hub, srv
}

func setPasswordByInvite(t *testing.T, hub *Hub, srv *httptest.Server, user, password string) {
	t.Helper()
	code, err := hub.Store.CreateInvite(user, 0+24*60*60*1e9)
	must(t, err)
	b := browser(t)
	resp, err := b.Get(srv.URL + "/invite/" + code)
	must(t, err)
	form := hidden(body(t, resp))
	form.Set("password", password)
	form.Set("confirm", password)
	resp, err = b.PostForm(srv.URL+"/invite/"+code, form)
	must(t, err)
	if page := body(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(page, "Password saved") {
		t.Fatalf("invite: %d %s", resp.StatusCode, page)
	}
	resp, _ = b.Get(srv.URL + "/invite/" + code)
	if body(t, resp); resp.StatusCode != http.StatusNotFound {
		t.Fatal("an invite works only once")
	}
}

// signInAndConsent plays the person in the browser: sign in, then allow.
func signInAndConsent(t *testing.T, b *http.Client, authURL, login, password string, consent url.Values) (*http.Response, string) {
	t.Helper()
	resp, err := b.Get(authURL)
	must(t, err)
	page := body(t, resp)
	if !strings.Contains(page, "Sign in") {
		t.Fatalf("want the login page, got %d %s", resp.StatusCode, page)
	}
	form := hidden(page)
	form.Set("login", login)
	form.Set("password", password)
	resp, err = b.PostForm(resp.Request.URL.Scheme+"://"+resp.Request.URL.Host+"/oauth/login", form)
	must(t, err)
	page = body(t, resp)
	if !strings.Contains(page, "Allow ") {
		t.Fatalf("want the consent page, got %d %s", resp.StatusCode, page)
	}
	form = hidden(page)
	for k, v := range consent {
		form[k] = v
	}
	resp, err = b.PostForm(resp.Request.URL.Scheme+"://"+resp.Request.URL.Host+"/oauth/authorize", form)
	must(t, err)
	return resp, page
}

func TestOAuthWithMCPClient(t *testing.T) {
	hub, srv := oauthHub(t)
	setPasswordByInvite(t, hub, srv, "ana", "correct horse battery")

	// Discovery: the 401 points at the protected resource metadata.
	resp, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	must(t, err)
	body(t, resp)
	if !strings.Contains(resp.Header.Get("WWW-Authenticate"), `resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("missing resource_metadata in %q", resp.Header.Get("WWW-Authenticate"))
	}

	b := browser(t)
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{ClientName: "Test agent", RedirectURIs: []string{redirectURL}},
		},
		RedirectURL: redirectURL,
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			resp, _ := signInAndConsent(t, b, args.URL, "ana@example.com", "correct horse battery", url.Values{
				"org": {"acme"}, "project": {"app"}, "decision": {"allow"},
				"scope_grant": {identity.ScopeSkillsRead, identity.ScopeSkillsPropose},
			})
			loc, err := url.Parse(resp.Header.Get("Location"))
			if err != nil || resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("want a redirect to the client, got %d %v", resp.StatusCode, err)
			}
			q := loc.Query()
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	must(t, err)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", OAuthHandler: handler, MaxRetries: -1,
	}, nil)
	must(t, err)
	defer cs.Close()

	var me identity.Principal
	call(t, cs, "whoami", map[string]any{}, &me)
	if me.UserID != "ana" || me.Org != "acme" || me.PinnedProject != "app" || len(me.Scopes) != 2 {
		t.Fatalf("unexpected principal %+v", me)
	}
	tokens, _ := hub.Store.ListTokens("acme", "ana")
	kinds := map[string]int{}
	for _, tk := range tokens {
		kinds[tk.Kind]++
		if tk.Resource != srv.URL+"/mcp" {
			t.Fatalf("token not bound to the resource: %+v", tk)
		}
	}
	if kinds[store.KindAccess] != 1 || kinds[store.KindRefresh] != 1 {
		t.Fatalf("want one access and one refresh token, got %v", kinds)
	}
}

func TestAuthorizationEndpointGuards(t *testing.T) {
	hub, srv := oauthHub(t)
	setPasswordByInvite(t, hub, srv, "bob", "another long password")

	// Metadata advertises PKCE S256, CIMD and the iss parameter.
	resp, err := http.Get(srv.URL + "/.well-known/oauth-authorization-server")
	must(t, err)
	var meta map[string]any
	must(t, json.Unmarshal([]byte(body(t, resp)), &meta))
	if meta["issuer"] != srv.URL || meta["client_id_metadata_document_supported"] != true ||
		meta["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("unexpected metadata %v", meta)
	}

	resp, err = http.Post(srv.URL+"/oauth/register", "application/json",
		strings.NewReader(`{"client_name":"evil","redirect_uris":["http://evil.example.com/cb"]}`))
	must(t, err)
	if body(t, resp); resp.StatusCode != http.StatusBadRequest {
		t.Fatal("plain http redirect URIs outside loopback must be refused")
	}
	c, err := hub.Store.RegisterClient("agent", []string{redirectURL})
	must(t, err)

	base := url.Values{"response_type": {"code"}, "client_id": {c.ID}, "redirect_uri": {redirectURL},
		"code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGcSFY_jMQ"}, "code_challenge_method": {"S256"},
		"state": {"xyz"}, "resource": {srv.URL + "/mcp"}}
	b := browser(t)

	// An unregistered redirect URI is never followed.
	bad := url.Values{}
	for k, v := range base {
		bad[k] = v
	}
	bad.Set("redirect_uri", "https://attacker.example.com/cb")
	resp, err = b.Get(srv.URL + "/oauth/authorize?" + bad.Encode())
	must(t, err)
	if body(t, resp); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("want an error page, got %d", resp.StatusCode)
	}

	// Without PKCE the error goes back to the client.
	noPKCE := url.Values{}
	for k, v := range base {
		noPKCE[k] = v
	}
	noPKCE.Del("code_challenge")
	resp, err = b.Get(srv.URL + "/oauth/authorize?" + noPKCE.Encode())
	must(t, err)
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=invalid_request") || !strings.Contains(loc, "state=xyz") {
		t.Fatalf("want invalid_request back to the client, got %q", loc)
	}

	// A token for another resource is refused at authorization time.
	other := url.Values{}
	for k, v := range base {
		other[k] = v
	}
	other.Set("resource", "https://other.example.com/mcp")
	resp, err = b.Get(srv.URL + "/oauth/authorize?" + other.Encode())
	must(t, err)
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=invalid_target") {
		t.Fatalf("want invalid_target, got %q", loc)
	}

	// Full flow, then a wrong verifier, then the right one, then a replay.
	resp, _ = signInAndConsent(t, b, srv.URL+"/oauth/authorize?"+base.Encode(), "bob", "another long password", url.Values{
		"org": {"acme"}, "decision": {"allow"}, "scope_grant": {identity.ScopeSkillsRead, identity.ScopeAdmin},
	})
	loc, _ := url.Parse(resp.Header.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" || loc.Query().Get("iss") != srv.URL {
		t.Fatalf("want a code and iss, got %s", loc)
	}
	exchange := func(verifier string) (int, map[string]any) {
		resp, err := http.PostForm(srv.URL+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
			"redirect_uri": {redirectURL}, "client_id": {c.ID}, "code_verifier": {verifier}, "resource": {srv.URL + "/mcp"}})
		must(t, err)
		var out map[string]any
		_ = json.Unmarshal([]byte(body(t, resp)), &out)
		return resp.StatusCode, out
	}
	if status, _ := exchange("wrong-verifier-wrong-verifier-wrong-verifier"); status != http.StatusBadRequest {
		t.Fatal("a wrong PKCE verifier must fail")
	}
	// The failed attempt burned the code: single use, whatever happens.
	if status, _ := exchange("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); status != http.StatusBadRequest {
		t.Fatal("a code can only be presented once")
	}
}

func TestDenyAndAdminScope(t *testing.T) {
	hub, srv := oauthHub(t)
	setPasswordByInvite(t, hub, srv, "ana", "correct horse battery")
	c, err := hub.Store.RegisterClient("agent", []string{redirectURL})
	must(t, err)
	q := url.Values{"response_type": {"code"}, "client_id": {c.ID}, "redirect_uri": {redirectURL},
		"code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGcSFY_jMQ"}, "code_challenge_method": {"S256"}, "state": {"s1"}}
	b := browser(t)
	resp, _ := signInAndConsent(t, b, srv.URL+"/oauth/authorize?"+q.Encode(), "ana", "correct horse battery", url.Values{
		"org": {"acme"}, "decision": {"deny"}, "scope_grant": {identity.ScopeSkillsRead},
	})
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=access_denied") {
		t.Fatalf("deny must return access_denied, got %q", loc)
	}
	// Already signed in: the consent page comes straight away. A member
	// asking for the admin scope is refused on the page, not silently granted.
	resp, err = b.Get(srv.URL + "/oauth/authorize?" + q.Encode())
	must(t, err)
	consent := body(t, resp)
	if !strings.Contains(consent, `value="`+identity.ScopeCardsWrite+`"`) || strings.Contains(consent, `value="`+identity.ScopeAdmin+`"`) {
		t.Error("a member is offered every scope but admin")
	}
	form := hidden(consent)
	form.Set("org", "acme")
	form.Set("decision", "allow")
	form["scope_grant"] = []string{identity.ScopeAdmin}
	resp, err = b.PostForm(srv.URL+"/oauth/authorize", form)
	must(t, err)
	if page := body(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(page, "only owners and admins") {
		t.Fatalf("want the consent page with an error, got %d", resp.StatusCode)
	}
	// Wrong password is refused and does not reveal which part was wrong.
	b2 := browser(t)
	resp, _ = b2.Get(srv.URL + "/oauth/authorize?" + q.Encode())
	form = hidden(body(t, resp))
	form.Set("login", "ana")
	form.Set("password", "not the password")
	resp, err = b2.PostForm(srv.URL+"/oauth/login", form)
	must(t, err)
	if page := body(t, resp); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(page, "Wrong user or password") {
		t.Fatalf("want 401 login page, got %d", resp.StatusCode)
	}
}
