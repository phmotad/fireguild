package server

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
)

// tryLogin posts the login form once, from a fresh page.
func tryLogin(t *testing.T, f *fixture, c *http.Client, user, password string) (*http.Response, string) {
	t.Helper()
	resp, err := c.Get(f.srv.URL + "/oauth/login?continue=%2Fpanel%2F")
	must(t, err)
	form := hidden(body(t, resp))
	form.Set("login", user)
	form.Set("password", password)
	resp, err = c.PostForm(f.srv.URL+"/oauth/login", form)
	must(t, err)
	return resp, body(t, resp)
}

func TestLoginThrottle(t *testing.T) {
	f := setup(t)
	must(t, f.hub.Store.SetPassword("bob", panelPassword))
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 5; i++ {
		if resp, _ := tryLogin(t, f, c, "Bob", "wrong"); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: got %d", i+1, resp.StatusCode)
		}
	}
	// Locked: even the right password waits, and says for how long.
	resp, page := tryLogin(t, f, c, "bob", panelPassword)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || !strings.Contains(page, "Wait a minute") {
		t.Fatalf("want 429 with Retry-After, got %d %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	// Other accounts from the same address still sign in.
	must(t, f.hub.Store.SetPassword("ana", panelPassword))
	if resp, _ := tryLogin(t, f, c, "ana", panelPassword); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ana is not locked, got %d", resp.StatusCode)
	}
	events, err := f.hub.Audit.Read(func(e audit.Event) bool { return strings.HasPrefix(e.Action, "auth.login") }, 50)
	must(t, err)
	seen := map[string]int{}
	for _, e := range events {
		seen[e.Action]++
		if e.Action == "auth.login.failed" && e.Detail["failures"] == nil {
			t.Fatal("a failure says how many in a row")
		}
		for _, v := range e.Detail {
			if s, ok := v.(string); ok && strings.Contains(s, panelPassword) {
				t.Fatal("no password in the audit log")
			}
		}
	}
	if seen["auth.login.failed"] != 5 || seen["auth.login.throttled"] != 1 || seen["auth.login"] != 1 {
		t.Fatalf("audit: %v", seen)
	}
}

func TestLoginKeepsQuery(t *testing.T) {
	f := setup(t)
	must(t, f.hub.Store.SetPassword("bob", panelPassword))
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(f.srv.URL + "/panel/o/acme/members?project=web&q=a+b")
	must(t, err)
	page := body(t, resp)
	if got := hidden(page).Get("continue"); got != "/panel/o/acme/members?project=web&q=a+b" {
		t.Fatalf("continue: %q", got)
	}
	form := hidden(page)
	form.Set("login", "bob")
	form.Set("password", panelPassword)
	resp, err = c.PostForm(f.srv.URL+"/oauth/login", form)
	must(t, err)
	body(t, resp)
	if resp.Request.URL.Path != "/panel/o/acme/members" || resp.Request.URL.Query().Get("project") != "web" || resp.Request.URL.Query().Get("q") != "a b" {
		t.Fatalf("back to %s", resp.Request.URL)
	}
	// A query that would look like another host falls back to the path.
	c2 := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = c2.Get(f.srv.URL + "/panel/o/acme/members?x=//evil.example.com")
	must(t, err)
	if loc, _ := url.QueryUnescape(resp.Header.Get("Location")); loc != "/oauth/login?continue=/panel/o/acme/members" {
		t.Fatalf("got %q", loc)
	}
}
