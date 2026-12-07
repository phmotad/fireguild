package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/memory"
)

// TestSessionsPanel: the team sees a session's timeline; a project can
// show only a summary; ana sees her sessions as the others do.
func TestSessionsPanel(t *testing.T) {
	f := setup(t)
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	ana.Project = "app"
	for _, ev := range []memory.Event{
		{Type: memory.EventSessionStart, Payload: map[string]any{"source": "startup", "cwd": "/home/ana/app", "git_branch": "feat/cache"}},
		{Type: memory.EventPrompt, Payload: map[string]any{"prompt": "cache the catalog", "cwd": "/home/ana/app"}},
		{Type: memory.EventToolUse, Payload: map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "/home/ana/app/catalog.go"}}},
		{Type: memory.EventToolUse, Payload: map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./catalog"}}},
	} {
		ev.Client, ev.SessionID, ev.Project = "claude-code", "cc-42", "app"
		_, err := f.hub.Memory.RecordEvent(t.Context(), ana, ev)
		must(t, err)
	}

	bob := f.signIn(t, "bob")
	code, page := bob.get("/panel/o/acme/sessions")
	if code != http.StatusOK || !strings.Contains(page, "cache the catalog") || !strings.Contains(page, "/sessions/ana/cc-42") {
		t.Fatalf("list: %d %s", code, page)
	}
	if _, page = bob.get("/panel/o/acme/sessions/ana/cc-42"); !strings.Contains(page, "go test ./catalog") || !strings.Contains(page, "catalog.go") ||
		!strings.Contains(page, "feat/cache") || !strings.Contains(page, "Timeline") {
		t.Fatalf("detail: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/sessions", url.Values{"action": {"visibility"}, "project": {"app"}, "mode": {"summary"}}); !strings.Contains(page, "Sessions of project app are now summary") {
		t.Fatalf("set visibility: %s", page)
	}

	a := f.signIn(t, "ana")
	if _, page = a.get("/panel/o/acme/sessions/ana/cc-42"); !strings.Contains(page, "go test ./catalog") || !strings.Contains(page, "See it as others do") {
		t.Fatalf("her own, whole: %s", page)
	}
	if _, page = a.get("/panel/o/acme/sessions/ana/cc-42?view=team"); strings.Contains(page, "go test ./catalog") || strings.Contains(page, "cache the catalog") ||
		!strings.Contains(page, "catalog.go") || !strings.Contains(page, "<strong>summary</strong>") {
		t.Fatalf("as others see it: %s", page)
	}
	if _, page = a.post("/panel/o/acme/sessions", url.Values{"action": {"visibility"}, "project": {""}, "mode": {"private"}}); !strings.Contains(page, "admins") {
		t.Fatalf("member sets the organization's: %s", page)
	}
}
