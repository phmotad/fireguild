package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHook(t *testing.T) {
	var got struct{ path, auth, project, body string }
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.path, got.auth, got.project, got.body = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Fireguild-Project"), string(b)
		w.WriteHeader(status)
		io.WriteString(w, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"ctx"}}`)
	}))
	defer srv.Close()
	run := func(args ...string) (string, string) {
		var out, errOut bytes.Buffer
		if err := cmdHook(strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"s1"}`), &out, &errOut, args); err != nil {
			t.Fatalf("hook never fails the agent: %v", err)
		}
		return out.String(), errOut.String()
	}

	t.Setenv("FG_TEST_TOKEN", "")
	if out, errOut := run("-server", srv.URL, "-token-env", "FG_TEST_TOKEN"); out != "" || !strings.Contains(errOut, "FG_TEST_TOKEN is not set") {
		t.Fatalf("no token: %q %q", out, errOut)
	}

	t.Setenv("FG_TEST_TOKEN", "tok")
	out, errOut := run("-server", srv.URL, "-token-env", "FG_TEST_TOKEN", "-project", "app")
	if errOut != "" || !strings.Contains(out, `"additionalContext":"ctx"`) {
		t.Fatalf("passthrough: %q %q", out, errOut)
	}
	if got.path != "/hooks/claude-code" || got.auth != "Bearer tok" || got.project != "app" || !strings.Contains(got.body, `"session_id":"s1"`) {
		t.Fatalf("request: %+v", got)
	}

	status = http.StatusForbidden
	if out, errOut := run("-server", srv.URL, "-token-env", "FG_TEST_TOKEN"); out != "" || !strings.Contains(errOut, "403") {
		t.Fatalf("refused: %q %q", out, errOut)
	}
	if out, errOut := run("-server", "http://127.0.0.1:1", "-token-env", "FG_TEST_TOKEN", "-timeout", "2s"); out != "" || errOut == "" {
		t.Fatalf("unreachable: %q %q", out, errOut)
	}
}
