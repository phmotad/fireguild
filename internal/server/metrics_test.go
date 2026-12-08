package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func get(t *testing.T, url, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	must(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// TestMetrics: /readyz checks the database; /metrics is off by default,
// asks for its token when on, and says nothing about people (D18).
func TestMetrics(t *testing.T) {
	f := setup(t)
	if code, body := get(t, f.srv.URL+"/readyz", ""); code != http.StatusOK || body != "ready\n" {
		t.Fatalf("readyz: %d %q", code, body)
	}
	if code, _ := get(t, f.srv.URL+"/metrics", ""); code != http.StatusNotFound {
		t.Fatalf("metrics are on by default: %d", code)
	}

	const token = "a scraper token, long enough"
	f.hub.Config.Metrics.Enabled = true
	f.hub.metricsToken = token
	f.srv = httptest.NewServer(f.hub.Handler())
	t.Cleanup(f.srv.Close)
	get(t, f.srv.URL+"/healthz", "")
	bob := f.signIn(t, "bob")
	bob.get("/panel/o/acme/members")
	for _, wrong := range []string{"", "not the token"} {
		if code, _ := get(t, f.srv.URL+"/metrics", wrong); code != http.StatusUnauthorized {
			t.Fatalf("metrics with token %q: %d", wrong, code)
		}
	}
	code, body := get(t, f.srv.URL+"/metrics", token)
	if code != http.StatusOK {
		t.Fatalf("metrics: %d %s", code, body)
	}
	for _, want := range []string{
		`fireguild_build_info{version="` + Version + `"} 1`,
		`fireguild_http_requests_total{route="GET /healthz",code="2xx"} 1`,
		`fireguild_http_requests_total{route="GET /panel/o/{org}/members",code="2xx"}`,
		`fireguild_http_request_duration_seconds_bucket{route="GET /healthz",le="+Inf"} 1`,
		"# TYPE fireguild_queue_depth gauge", "# TYPE fireguild_gateway_calls_total counter",
		"# TYPE fireguild_code_runs_total counter", "# TYPE fireguild_hook_events_total counter",
		"go_goroutines ", "process_start_time_seconds ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q:\n%s", want, body)
		}
	}
	for _, person := range []string{"bob", "ana"} {
		if strings.Contains(body, person) {
			t.Errorf("metrics name %s:\n%s", person, body)
		}
	}

	// On without a token, the hub does not start.
	cfg := config.Default(t.TempDir())
	cfg.DatabaseURL = pgtest.URL(t)
	cfg.Metrics.Enabled = true
	t.Setenv(config.MetricsTokenEnv, "")
	if _, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil || !strings.Contains(err.Error(), config.MetricsTokenEnv) {
		t.Fatalf("metrics without a token: %v", err)
	}
}
