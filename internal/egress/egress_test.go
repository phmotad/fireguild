package egress

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8":                true,
		"2606:4700:4700::1111":   true,
		"127.0.0.1":              false,
		"10.1.2.3":               false,
		"172.16.0.1":             false,
		"192.168.1.1":            false,
		"169.254.169.254":        false, // cloud metadata
		"100.64.0.1":             false,
		"0.0.0.0":                false,
		"255.255.255.255":        false,
		"::1":                    false,
		"::":                     false,
		"fc00::1":                false,
		"fd12:3456::1":           false,
		"fe80::1":                false,
		"::ffff:10.0.0.1":        false, // IPv4-mapped
		"::ffff:169.254.169.254": false,
		"::ffff:8.8.8.8":         true,
		"64:ff9b::a9fe:a9fe":     false, // NAT64 of 169.254.169.254
		"64:ff9b::808:808":       true,  // NAT64 of 8.8.8.8
		"2002:0a00:0001::1":      false, // 6to4 of 10.0.0.1
		"2001:0:4136:e378::1":    false, // Teredo
		"ff02::1":                false,
		"2001:4860:4860::8888":   true,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestParse(t *testing.T) {
	p, err := Parse("ollama", " 10.0.0.0/8", "192.168.1.5", "[::1]", "Models.Internal.")
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"ollama": true, "OLLAMA": true, "models.internal": true, "10.9.9.9": true, "192.168.1.5": true,
		"192.168.1.6": false, "::1": true, "[::1]": true, "::ffff:10.0.0.1": true, "redis": false, "127.0.0.1": false,
	} {
		if got := p.AllowsHost(host); got != want {
			t.Errorf("AllowsHost(%s) = %v, want %v", host, got, want)
		}
	}
	for _, bad := range []string{"http://ollama", "ollama:11434", "user@host"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
	t.Setenv(Env, "redis, 172.20.0.0/16")
	p, err = FromEnv("ollama")
	if err != nil {
		t.Fatal(err)
	}
	if !p.AllowsHost("redis") || !p.AllowsHost("172.20.3.4") || !p.AllowsHost("ollama") {
		t.Error("FromEnv lost an entry")
	}
	p = Policy{}.WithURLs("http://embed.lan:8000/v1", "http://10.5.5.5:11434/v1", "https://api.openai.com/v1", "::bad")
	if !p.AllowsHost("embed.lan") || !p.AllowsHost("10.5.5.5") || p.AllowsHost("10.5.5.6") {
		t.Error("WithURLs did not allow the configured hosts")
	}
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func get(c *http.Client, raw string) error {
	resp, err := c.Get(raw)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return nil
}

func TestTransportBlocks(t *testing.T) {
	ok := serve(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	port := ok.URL[strings.LastIndex(ok.URL, ":")+1:]
	c := Default(5 * time.Second)
	for _, raw := range []string{
		ok.URL,                                  // 127.0.0.1
		"http://localhost:" + port,              // a name that resolves to loopback
		"http://[::1]:" + port,                  // IPv6 loopback
		"http://[::ffff:127.0.0.1]:" + port,     // IPv4-mapped
		"http://169.254.169.254:" + port + "/x", // metadata
		"http://10.255.255.1:" + port,           // private
		"http://[fd00::1]:" + port,              // unique local
	} {
		err := get(c, raw)
		if err == nil || !errors.Is(err, ErrBlocked) {
			t.Errorf("GET %s: err = %v, want blocked", raw, err)
		}
	}
}

func TestAllowList(t *testing.T) {
	ok := serve(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	u, _ := url.Parse(ok.URL)
	byAddr, _ := Parse("127.0.0.0/8")
	if err := get(byAddr.Client(5*time.Second), ok.URL); err != nil {
		t.Fatalf("allowed range: %v", err)
	}
	// The compose's Ollama: allowed by name, whatever it resolves to.
	byName, _ := Parse("localhost")
	if err := get(byName.Client(5*time.Second), "http://localhost:"+u.Port()); err != nil {
		t.Fatalf("allowed name: %v", err)
	}
	if err := get(byName.Client(5*time.Second), ok.URL); !errors.Is(err, ErrBlocked) {
		t.Fatalf("the address behind an allowed name is not allowed by itself: %v", err)
	}
}

func TestRedirectToInternal(t *testing.T) {
	internal := serve(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "secret") })
	// An allowed server (standing in for a public one) redirects to an
	// address that is not allowed: following it must fail on the dial.
	front := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/latest/meta-data", http.StatusFound)
	})
	fu, _ := url.Parse(front.URL)
	p, _ := Parse("localhost")
	follow := &http.Client{Transport: p.Transport(), Timeout: 5 * time.Second} // follows any redirect
	if err := get(follow, "http://localhost:"+fu.Port()); !errors.Is(err, ErrBlocked) {
		t.Fatalf("redirect to an internal address: err = %v, want blocked", err)
	}
	// The default client does not even follow a redirect to another host.
	both, _ := Parse("localhost", "127.0.0.1")
	if err := get(both.Client(5*time.Second), "http://localhost:"+fu.Port()); err == nil || !strings.Contains(err.Error(), "another address") {
		t.Fatalf("redirect to another host: err = %v", err)
	}
}

func TestSameOrigin(t *testing.T) {
	r := func(raw string) *http.Request { req, _ := http.NewRequest("GET", raw, nil); return req }
	first := r("https://api.example.com/v1")
	if err := SameOrigin(r("https://api.example.com/v2"), []*http.Request{first}); err != nil {
		t.Error(err)
	}
	for _, raw := range []string{"http://api.example.com/v1", "https://evil.example/v1", "https://api.example.com:8443/v1"} {
		if SameOrigin(r(raw), []*http.Request{first}) == nil {
			t.Errorf("followed %s", raw)
		}
	}
	via := []*http.Request{first, first, first, first, first}
	if SameOrigin(r("https://api.example.com/v3"), via) == nil {
		t.Error("followed a sixth redirect")
	}
}

// The check runs on the dialed address, not the name: a resolver answer
// cannot slip an internal address past it.
func TestControlSeesResolvedAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	tr := Policy{}.Transport()
	_, err = tr.DialContext(t.Context(), "tcp", net.JoinHostPort("localhost", port))
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("dial localhost: err = %v, want blocked", err)
	}
}
