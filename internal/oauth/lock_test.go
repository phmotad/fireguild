package oauth

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestLockPolicy(t *testing.T) {
	p := lockPolicy{free: 5, first: time.Minute, max: time.Hour}
	for n, want := range map[int]time.Duration{1: 0, 4: 0, 5: time.Minute, 6: 2 * time.Minute, 8: 8 * time.Minute, 11: time.Hour, 50: time.Hour} {
		if got := p.wait(n); got != want {
			t.Errorf("wait(%d) = %v, want %v", n, got, want)
		}
	}
	if waitText("en", 30*time.Second) != "a minute" || waitText("en", 8*time.Minute) != "8 minutes" {
		t.Error("wait text")
	}
}

func TestClientIP(t *testing.T) {
	s := &Server{TrustProxyHeaders: true}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.2:4000"
	r.Header.Add("X-Forwarded-For", "6.6.6.6, 7.7.7.7")
	r.Header.Add("X-Forwarded-For", "203.0.113.9")
	if got := s.clientIP(r); got != "203.0.113.9" {
		t.Fatalf("the proxy's address wins, not the client's claims: %s", got)
	}
	s.TrustProxyHeaders = false
	if got := s.clientIP(r); got != "10.0.0.2" {
		t.Fatalf("without a trusted proxy the header is ignored: %s", got)
	}
}
