package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
)

func TestHooks(t *testing.T) {
	f := setup(t)
	post := func(token, client string, headers map[string]string, body any) (*http.Response, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/hooks/"+client, bytes.NewReader(b))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		out, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(out)
	}
	inApp := map[string]string{HeaderProject: "app"}
	ev := func(typ string, extra map[string]any) map[string]any {
		m := map[string]any{"hook_event_name": typ, "session_id": "cc-1", "cwd": "/home/ana/app", "transcript_path": "/home/ana/.claude/t.jsonl"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	// Some memory to bring back at SessionStart.
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	_, err = f.hub.Memory.Record(t.Context(), ana, memory.Input{Kind: "gotcha", Project: "app", Title: "Checkout needs the sandbox flag",
		Body: "Run checkout tests with SANDBOX=1.", Provenance: memory.Provenance{Evidence: "CI"}})
	must(t, err)

	resp, body := post(f.tokens["ana"], "claude-code", inApp, ev("SessionStart", map[string]any{"source": "startup"}))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SessionStart: %d %s", resp.StatusCode, body)
	}
	var out struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	must(t, json.Unmarshal([]byte(body), &out))
	if out.HookSpecificOutput.HookEventName != "SessionStart" || !strings.Contains(out.HookSpecificOutput.AdditionalContext, "sandbox flag") {
		t.Fatalf("context: %s", body)
	}
	for _, e := range []map[string]any{
		ev("UserPromptSubmit", map[string]any{"prompt": "fix checkout; the key is sk-proj-abcdefghijklmnopqrstuvwx0123"}),
		ev("PostToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "/home/ana/app/checkout.go", "old_string": "a", "new_string": "b"}, "tool_response": map[string]any{"ok": true}}),
		ev("Stop", nil), // not kept
	} {
		if resp, body := post(f.tokens["ana"], "claude-code", inApp, e); resp.StatusCode != http.StatusNoContent || body != "" {
			t.Fatalf("%v: %d %q", e["hook_event_name"], resp.StatusCode, body)
		}
	}
	if resp, body := post(f.tokens["ana"], "claude-code", inApp, ev("SessionEnd", map[string]any{"reason": "exit"})); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("SessionEnd: %d %s", resp.StatusCode, body)
	}

	// The session is now a private item of ana's, without the secret.
	hits, err := f.hub.Memory.Search(t.Context(), ana, memory.Query{Text: "fix checkout", Kinds: []string{"session"}})
	must(t, err)
	if len(hits) != 1 || hits[0].Project != "app" {
		t.Fatalf("session item: %+v", hits)
	}
	d, err := f.hub.Memory.Get(t.Context(), ana, hits[0].ID)
	must(t, err)
	if strings.Contains(d.Item.Body, "sk-proj") || !strings.Contains(d.Item.Body, "checkout.go") || d.Item.Visibility != memory.VisibilityPrivate {
		t.Fatalf("session body: %s", d.Item.Body)
	}
	var stored string
	must(t, f.hub.Store.DB().QueryRow(`SELECT string_agg(payload::text, ' ') FROM memory_events`).Scan(&stored))
	if strings.Contains(stored, "sk-proj") || strings.Contains(stored, "transcript_path") || strings.Contains(stored, `"ok"`) {
		t.Fatalf("stored events: %s", stored)
	}

	// Refusals.
	if resp, _ := post("", "claude-code", nil, ev("UserPromptSubmit", nil)); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d", resp.StatusCode)
	}
	readOnly, _, err := f.hub.Store.CreateToken(store.TokenRequest{Org: "acme", UserID: "ana", Scopes: []string{identity.ScopeSkillsRead, identity.ScopeMemoryRead}})
	must(t, err)
	if resp, _ := post(readOnly, "claude-code", nil, ev("UserPromptSubmit", nil)); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("no memory:write: %d", resp.StatusCode)
	}
	if resp, _ := post(f.tokens["ana"], "claude-code", map[string]string{HeaderProject: "secret"}, ev("UserPromptSubmit", nil)); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("project without access: %d", resp.StatusCode)
	}
	if resp, _ := post(f.tokens["ana"], "Bad_Client", nil, ev("UserPromptSubmit", nil)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("bad client: %d", resp.StatusCode)
	}
	if resp, _ := post(f.tokens["ana"], "claude-code", nil, map[string]any{"hook_event_name": "UserPromptSubmit"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no session: %d", resp.StatusCode)
	}
}
