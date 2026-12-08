package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/cards"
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
	must(t, f.hub.Store.DB().QueryRowContext(admin, `SELECT string_agg(payload::text, ' ') FROM memory_events`).Scan(&stored))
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

// TestHooksCursorAndCodex: their payloads become the same session items.
func TestHooksCursorAndCodex(t *testing.T) {
	f := setup(t)
	post := func(client string, body map[string]any) (int, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/hooks/"+client, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+f.tokens["ana"])
		req.Header.Set(HeaderProject, "app")
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		out, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(out)
	}
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	_, err = f.hub.Memory.Record(t.Context(), ana, memory.Input{Kind: "gotcha", Project: "app", Title: "Checkout needs the sandbox flag",
		Body: "Run checkout tests with SANDBOX=1.", Provenance: memory.Provenance{Evidence: "CI"}})
	must(t, err)

	cursor := func(name string, extra map[string]any) map[string]any {
		m := map[string]any{"hook_event_name": name, "conversation_id": "cur-1", "workspace_roots": []any{"/home/ana/app"}, "user_email": "ana@example.com"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	code, body := post("cursor", cursor("sessionStart", map[string]any{"session_id": "cur-1"}))
	var ctx struct {
		AdditionalContext string `json:"additional_context"`
	}
	must(t, json.Unmarshal([]byte(body), &ctx))
	if code != http.StatusOK || !strings.Contains(ctx.AdditionalContext, "sandbox flag") {
		t.Fatalf("cursor sessionStart: %d %s", code, body)
	}
	for _, e := range []map[string]any{
		cursor("beforeSubmitPrompt", map[string]any{"prompt": "speed up the cursor checkout"}),
		cursor("afterFileEdit", map[string]any{"file_path": "/home/ana/app/cart.go", "edits": []any{map[string]any{"old_string": "a", "new_string": "b"}}}),
		cursor("afterShellExecution", map[string]any{"command": "go test ./cart", "output": "PRIVATE-OUTPUT"}),
		cursor("stop", map[string]any{"status": "completed"}),
		cursor("sessionEnd", map[string]any{"session_id": "cur-1", "reason": "completed"}),
	} {
		if code, body := post("cursor", e); code != http.StatusNoContent {
			t.Fatalf("cursor %v: %d %s", e["hook_event_name"], code, body)
		}
	}
	hits, err := f.hub.Memory.Search(t.Context(), ana, memory.Query{Text: "cursor checkout", Kinds: []string{"session"}})
	must(t, err)
	if len(hits) != 1 {
		t.Fatalf("cursor session: %+v", hits)
	}
	d, err := f.hub.Memory.Get(t.Context(), ana, hits[0].ID)
	must(t, err)
	if !strings.Contains(d.Item.Body, "cart.go") || !strings.Contains(d.Item.Body, "go test ./cart") || !strings.HasPrefix(d.Item.Body, "cursor,") {
		t.Fatalf("cursor summary: %s", d.Item.Body)
	}

	// Codex: Claude Code's shape, no SessionEnd; its context answer is Claude Code's.
	codex := func(name string, extra map[string]any) map[string]any {
		m := map[string]any{"hook_event_name": name, "session_id": "cdx-1", "cwd": "/home/ana/app", "turn_id": "t1", "model": "gpt"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if code, body := post("codex", codex("SessionStart", map[string]any{"source": "startup"})); code != http.StatusOK || !strings.Contains(body, `"additionalContext"`) {
		t.Fatalf("codex SessionStart: %d %s", code, body)
	}
	post("codex", codex("UserPromptSubmit", map[string]any{"prompt": "rename the codex module"}))
	post("codex", codex("PostToolUse", map[string]any{"tool_name": "apply_patch", "tool_input": map[string]any{"command": "*** Begin Patch\n*** Update File: mod.py\n@@\n-a\n+b\n*** End Patch"}, "tool_response": "Success"}))
	res, err := f.hub.Memory.SummarizeSession(t.Context(), ana, "cdx-1")
	must(t, err)
	if res == nil || !strings.Contains(res.Item.Body, "mod.py") || strings.Contains(res.Item.Body, "Failures") {
		t.Fatalf("codex summary: %+v", res)
	}
	var stored string
	must(t, f.hub.Store.DB().QueryRowContext(admin, `SELECT string_agg(payload::text, ' ') FROM memory_events`).Scan(&stored))
	if strings.Contains(stored, "ana@example.com") || strings.Contains(stored, "PRIVATE-OUTPUT") || strings.Contains(stored, "Begin Patch") {
		t.Fatalf("stored: %s", stored)
	}
}

// TestHookCards: a session on a branch named after a card links to it and
// hears of it; a working branch without a card gets a nudge.
func TestHookCards(t *testing.T) {
	f := setup(t)
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	card, err := f.hub.Cards.Create(t.Context(), ana, "", cards.Input{Project: "app", Title: "Retry failed payments", Column: "In progress", Assignee: "me"})
	must(t, err)
	start := func(session, branch string) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": session, "cwd": "/home/ana/app", "source": "startup", "git_branch": branch})
		req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/hooks/claude-code", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+f.tokens["ana"])
		req.Header.Set(HeaderProject, "app")
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		defer resp.Body.Close()
		var out struct {
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		json.NewDecoder(resp.Body).Decode(&out)
		return out.HookSpecificOutput.AdditionalContext
	}
	text := start("cc-7", "feat/"+strings.ToLower(card.Ref)+"-retry")
	if !strings.Contains(text, "# Card") || !strings.Contains(text, card.Ref+" Retry failed payments (In progress, assigned to ana)") {
		t.Fatalf("card context: %s", text)
	}
	d, err := f.hub.Cards.Get(t.Context(), ana, card.Ref, "")
	must(t, err)
	if len(d.Links) != 2 || d.Links[1].Kind != "session" || d.Links[1].Key != "cc-7" || d.Activity[0].Action != "session" || d.Activity[0].Client != "claude-code" {
		t.Fatalf("session linked: %+v", d)
	}
	if text := start("cc-8", "feat/no-card"); !strings.Contains(text, "# No card") || !strings.Contains(text, "feat/"+strings.Split(card.Ref, "-")[0]+"-12-short-name") {
		t.Fatalf("nudge: %s", text)
	}
	if text := start("cc-9", "main"); strings.Contains(text, "card") {
		t.Fatalf("no nudge on main: %s", text)
	}
}
