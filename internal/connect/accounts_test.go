package connect

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
)

// forge is a fake system with its own OAuth authorization server and an
// MCP endpoint that answers as the person the token belongs to.
type forge struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	registered int
	codes      map[string][2]string // code -> challenge, person
	access     map[string]string    // access token -> person
	refresh    map[string]string    // refresh token -> person
	revoked    []string
	grants     []string
	n          int
	keys       map[string]string // X-Api-Key -> person (user_key)
}

type meOut struct {
	User string `json:"user"`
}

func newForge(t *testing.T) *forge {
	f := &forge{t: t, codes: map[string][2]string{}, access: map[string]string{}, refresh: map[string]string{}, keys: map[string]string{"key-ana": "ana"}}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	base := f.srv.URL
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		who := r.Context().Value(whoKey{}).(string)
		s := mcp.NewServer(&mcp.Implementation{Name: "forge", Version: "1"}, nil)
		mcp.AddTool(s, &mcp.Tool{Name: "me", Description: "Who am I."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, meOut, error) {
			return nil, meOut{User: who}, nil
		})
		return s
	}, nil)
	serveMCP := func(w http.ResponseWriter, r *http.Request, who string) {
		if who == "" {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+base+`/.well-known/oauth-protected-resource/mcp", scope="tickets"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, who)))
	}
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		who := f.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		f.mu.Unlock()
		serveMCP(w, r, who)
	})
	mux.HandleFunc("/keyed", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		who := f.keys[r.Header.Get("X-Api-Key")]
		f.mu.Unlock()
		serveMCP(w, r, who)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": base + "/mcp", "authorization_servers": []string{base}, "scopes_supported": []string{"tickets", "admin"}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"registration_endpoint": base + "/register", "revocation_endpoint": base + "/revoke", "code_challenge_methods_supported": []string{"S256"},
			"authorization_response_iss_parameter_supported": true, "response_types_supported": []string{"code"}})
	})
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		if len(in.RedirectURIs) != 1 || in.RedirectURIs[0] != "http://hub.test"+CallbackPath {
			http.Error(w, "bad redirect", 400)
			return
		}
		f.mu.Lock()
		f.registered++
		f.mu.Unlock()
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]any{"client_id": "c1", "client_secret": "s1"})
	})
	// The test plays the browser: the person who signs in is ?login=.
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != "c1" || q.Get("redirect_uri") != "http://hub.test"+CallbackPath || q.Get("code_challenge_method") != "S256" ||
			q.Get("resource") != base+"/mcp" || q.Get("scope") != "tickets" || q.Get("state") == "" {
			http.Error(w, "bad authorize request: "+r.URL.RawQuery, 400)
			return
		}
		f.mu.Lock()
		f.n++
		code := fmt.Sprintf("code-%d", f.n)
		f.codes[code] = [2]string{q.Get("code_challenge"), q.Get("login")}
		f.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}, "iss": {base}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, sec, ok := r.BasicAuth()
		r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		fail := func(msg string) {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": msg})
		}
		if !ok || id != "c1" || sec != "s1" {
			fail("client")
			return
		}
		if r.PostForm.Get("resource") != base+"/mcp" {
			fail("resource")
			return
		}
		f.grants = append(f.grants, r.PostForm.Get("grant_type"))
		var who string
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			c, ok := f.codes[r.PostForm.Get("code")]
			delete(f.codes, r.PostForm.Get("code"))
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != c[0] || r.PostForm.Get("redirect_uri") != "http://hub.test"+CallbackPath {
				fail("code")
				return
			}
			who = c[1]
		case "refresh_token":
			rt := r.PostForm.Get("refresh_token")
			if who, ok = f.refresh[rt]; !ok {
				fail("refresh reused or unknown")
				return
			}
			delete(f.refresh, rt) // rotation: a refresh token works once
		default:
			fail("grant")
			return
		}
		f.n++
		at, rt := fmt.Sprintf("at-%s-%d", who, f.n), fmt.Sprintf("rt-%s-%d", who, f.n)
		f.access[at], f.refresh[rt] = who, who
		json.NewEncoder(w).Encode(map[string]any{"access_token": at, "refresh_token": rt, "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		f.revoked = append(f.revoked, r.PostForm.Get("token"))
		delete(f.refresh, r.PostForm.Get("token"))
		f.mu.Unlock()
	})
	return f
}

type whoKey struct{}

// signIn plays the person's browser: start, sign in at the forge as login,
// come back to the hub.
func signIn(t *testing.T, svc *Service, user, login string) (state, code, iss string) {
	t.Helper()
	to, err := svc.StartOAuth(context.Background(), "acme", "forge", user)
	must(t, err)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(to + "&login=" + login)
	must(t, err)
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: %d %v", resp.StatusCode, err)
	}
	q := back.Query()
	return q.Get("state"), q.Get("code"), q.Get("iss")
}

func me(t *testing.T, svc *Service, user string) (string, error) {
	t.Helper()
	p := principal(t, svc, user)
	res, err := svc.Call(context.Background(), p, "forge__me", nil, CallInfo{})
	if err != nil {
		return "", err
	}
	var out meOut
	b, _ := json.Marshal(res.StructuredContent)
	json.Unmarshal(b, &out)
	return out.User, nil
}

var stores = map[*Service]*store.Store{}

func principal(t *testing.T, svc *Service, user string) identity.Principal {
	t.Helper()
	p, err := stores[svc].Principal("acme", user)
	must(t, err)
	return p
}

func TestPersonalOAuth(t *testing.T) {
	ctx := context.Background()
	svc, st := setup(t)
	svc.publicURL = "http://hub.test"
	fg := newForge(t)
	stores[svc] = st

	// An admin may register it: there is no shared credential.
	c, err := svc.Save(ctx, "acme", Input{Slug: "forge", URL: fg.srv.URL + "/mcp", Auth: AuthUser}, "gus", false)
	must(t, err)
	if c.Header != "Authorization" || c.HasSecret {
		t.Fatalf("saved: %+v", c)
	}
	if _, err := svc.Sync(ctx, "acme", "forge", "gus"); !errors.Is(err, ErrNoAccount) || !strings.Contains(err.Error(), "http://hub.test/panel/o/acme/connectors") {
		t.Fatalf("sync without an account: %v", err)
	}

	// Bob cannot finish Ana's sign-in; Ana can, once.
	state, code, iss := signIn(t, svc, "ana", "ana")
	if _, _, err := svc.FinishOAuth(ctx, "bob", state, code, iss); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Bob finished Ana's sign-in: %v", err)
	}
	if _, _, err := svc.FinishOAuth(ctx, "ana", state, code, "https://evil.example"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another issuer: %v", err)
	}
	state, code, iss = signIn(t, svc, "ana", "ana")
	org, slug, err := svc.FinishOAuth(ctx, "ana", state, code, iss)
	must(t, err)
	if org != "acme" || slug != "forge" {
		t.Fatalf("finish: %s %s", org, slug)
	}
	if _, _, err := svc.FinishOAuth(ctx, "ana", state, code, iss); err == nil {
		t.Fatal("a state worked twice")
	}
	res, err := svc.Sync(ctx, "acme", "forge", "ana")
	must(t, err)
	if res.Tools != 1 {
		t.Fatalf("sync as Ana: %+v", res)
	}
	_, err = svc.SetPolicies(ctx, "acme", "forge", map[string]string{"me": PolicyAllow})
	must(t, err)
	must(t, svc.Grant(ctx, "acme", "forge", GrantUser, "ana", "gus"))
	must(t, svc.Grant(ctx, "acme", "forge", GrantUser, "bob", "gus"))

	if who, err := me(t, svc, "ana"); err != nil || who != "ana" {
		t.Fatalf("Ana's call: %q %v", who, err)
	}
	if _, err := me(t, svc, "bob"); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("Bob without an account: %v", err)
	}
	state, code, iss = signIn(t, svc, "bob", "bob")
	_, _, err = svc.FinishOAuth(ctx, "bob", state, code, iss)
	must(t, err)
	if who, err := me(t, svc, "bob"); err != nil || who != "bob" {
		t.Fatalf("Bob's call: %q %v", who, err)
	}
	if fg.registered != 1 {
		t.Fatalf("the hub registered %d times", fg.registered)
	}

	// Two hours later the tokens expired: the hub refreshes once, even with
	// calls at the same time, and goes on as Ana.
	later := time.Now().Add(2 * time.Hour)
	svc.now = func() time.Time { return later }
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			who, err := me(t, svc, "ana")
			if err == nil && who != "ana" {
				err = fmt.Errorf("answered as %q", who)
			}
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		must(t, err)
	}
	fg.mu.Lock()
	refreshes := strings.Count(strings.Join(fg.grants, " "), "refresh_token")
	fg.mu.Unlock()
	if refreshes != 1 {
		t.Fatalf("refreshed %d times: %v", refreshes, fg.grants)
	}

	accounts, err := svc.Accounts(ctx, "acme", "forge")
	must(t, err)
	if len(accounts) != 2 || accounts[0].User != "ana" || accounts[0].Kind != AccountOAuth {
		t.Fatalf("accounts: %+v", accounts)
	}

	// Ana disconnects: the grant is revoked at the forge, and her calls stop.
	must(t, svc.Disconnect(ctx, "acme", "forge", "ana"))
	if len(fg.revoked) != 1 || !strings.HasPrefix(fg.revoked[0], "rt-ana-") {
		t.Fatalf("revoked: %v", fg.revoked)
	}
	if _, err := me(t, svc, "ana"); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("after disconnecting: %v", err)
	}

	// A new address drops everyone's accounts and the client.
	_, err = svc.Save(ctx, "acme", Input{Slug: "forge", URL: fg.srv.URL + "/mcp/", Auth: AuthUser}, "gus", false)
	must(t, err)
	if a, _ := svc.Accounts(ctx, "acme", "forge"); len(a) != 0 {
		t.Fatalf("accounts survived a new address: %+v", a)
	}
	if c, _ := svc.Get(ctx, "acme", "forge"); c.ClientID != "" {
		t.Fatalf("client survived: %+v", c)
	}

	calls, err := svc.Calls(ctx, "acme", "forge", 50)
	must(t, err)
	var noAccount, asUser int
	for _, c := range calls {
		if c.Status == StatusNoAccount {
			noAccount++
		}
		if c.Status == StatusOK && c.Credential == AuthUser {
			asUser++
		}
	}
	if noAccount != 2 || asUser != 6 {
		t.Fatalf("calls: %d without an account, %d as the person: %+v", noAccount, asUser, calls)
	}
}

func TestPersonalKey(t *testing.T) {
	ctx := context.Background()
	svc, st := setup(t)
	stores[svc] = st
	fg := newForge(t)
	_, err := svc.Save(ctx, "acme", Input{Slug: "forge", URL: fg.srv.URL + "/keyed", Auth: AuthUserKey, Header: "X-Api-Key"}, "gus", false)
	must(t, err)
	if err := svc.SaveKey(ctx, "acme", "forge", "nobody", "key-x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a key for a non-member: %v", err)
	}
	must(t, svc.SaveKey(ctx, "acme", "forge", "ana", "key-ana"))
	_, err = svc.Sync(ctx, "acme", "forge", "ana")
	must(t, err)
	_, err = svc.SetPolicies(ctx, "acme", "forge", map[string]string{"me": PolicyAllow})
	must(t, err)
	must(t, svc.Grant(ctx, "acme", "forge", GrantTeam, "mobile", "gus"))
	if who, err := me(t, svc, "ana"); err != nil || who != "ana" {
		t.Fatalf("Ana's call: %q %v", who, err)
	}
	a, ok, err := svc.AccountOf(ctx, "acme", "forge", "ana")
	must(t, err)
	if !ok || a.Kind != AccountKey || strings.Contains(a.Hint, "key-ana") {
		t.Fatalf("account: %+v", a)
	}
	// A key the server refuses: the person is told to connect again.
	must(t, svc.SaveKey(ctx, "acme", "forge", "ana", "wrong"))
	if _, err := me(t, svc, "ana"); !errors.Is(err, ErrNoAccount) || !strings.Contains(err.Error(), "no longer accepts") {
		t.Fatalf("refused key: %v", err)
	}
	if a, _, _ := svc.AccountOf(ctx, "acme", "forge", "ana"); a.Error == "" {
		t.Fatal("the refusal is not shown to the person")
	}
}
