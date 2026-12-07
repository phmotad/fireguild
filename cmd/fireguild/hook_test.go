package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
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

// Without -project or -repo, the project comes from the event's folder.
func TestHookFolderRepo(t *testing.T) {
	var repo, branch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo = r.Header.Get("Fireguild-Repo")
		var ev struct {
			Branch string `json:"git_branch"`
		}
		json.NewDecoder(r.Body).Decode(&ev)
		branch = ev.Branch
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:acme/app.git"}, {"checkout", "-q", "-b", "feat/APP-3-retry"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Skipf("git: %v %s", err, out)
		}
	}
	t.Setenv("FG_TEST_TOKEN", "tok")
	slash := filepath.ToSlash(dir)
	for client, body := range map[string]string{
		"codex":  `{"hook_event_name":"UserPromptSubmit","session_id":"s","cwd":"` + slash + `"}`,
		"cursor": `{"hook_event_name":"beforeSubmitPrompt","conversation_id":"c","workspace_roots":["` + slash + `"]}`,
	} {
		repo = ""
		var out, errOut bytes.Buffer
		cmdHook(strings.NewReader(body), &out, &errOut, []string{"-server", srv.URL, "-client", client, "-token-env", "FG_TEST_TOKEN"})
		if repo != "git@github.com:acme/app.git" || branch != "feat/APP-3-retry" || errOut.Len() > 0 || out.Len() > 0 {
			t.Fatalf("%s: repo %q branch %q, %q %q", client, repo, branch, out.String(), errOut.String())
		}
	}
}
