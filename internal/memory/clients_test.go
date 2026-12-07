package memory

import (
	"slices"
	"strings"
	"testing"
)

func TestNormalizeCursor(t *testing.T) {
	common := func(name string, extra map[string]any) map[string]any {
		m := map[string]any{"hook_event_name": name, "conversation_id": "conv-1", "generation_id": "g1",
			"workspace_roots": []any{"/home/ana/app"}, "user_email": "ana@example.com", "transcript_path": "/x"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	start := NormalizeEvent(ClientCursor, common("sessionStart", map[string]any{"session_id": "conv-1", "composer_mode": "agent"}))
	if start["hook_event_name"] != EventSessionStart || start["session_id"] != "conv-1" || start["cwd"] != "/home/ana/app" || start["user_email"] != nil {
		t.Fatalf("sessionStart: %v", start)
	}
	prompt := NormalizeEvent(ClientCursor, common("beforeSubmitPrompt", map[string]any{"prompt": "fix it", "attachments": []any{"a"}}))
	if prompt["hook_event_name"] != EventPrompt || prompt["session_id"] != "conv-1" || prompt["prompt"] != "fix it" || prompt["attachments"] != nil {
		t.Fatalf("prompt: %v", prompt)
	}
	edit := NormalizeEvent(ClientCursor, common("afterFileEdit", map[string]any{"file_path": "/home/ana/app/a.go", "edits": []any{map[string]any{"old_string": "a", "new_string": "b"}}}))
	in := edit["tool_input"].(map[string]any)
	if edit["hook_event_name"] != EventToolUse || edit["tool_name"] != "Edit" || in["file_path"] != "/home/ana/app/a.go" || edit["file_path"] != nil {
		t.Fatalf("edit: %v", edit)
	}
	shell := NormalizeEvent(ClientCursor, common("afterShellExecution", map[string]any{"command": "go test ./...", "output": "secret output", "duration": 10}))
	if shell["tool_name"] != "Bash" || shell["tool_input"].(map[string]any)["command"] != "go test ./..." || shell["output"] != nil {
		t.Fatalf("shell: %v", shell)
	}
	if ev := NormalizeEvent(ClientCursor, common("stop", nil)); KnownEvent(ev["hook_event_name"].(string)) {
		t.Fatalf("stop is not kept: %v", ev)
	}
	if ev := NormalizeEvent(ClientCursor, common("sessionEnd", map[string]any{"session_id": "conv-1", "reason": "completed"})); ev["hook_event_name"] != EventSessionEnd {
		t.Fatalf("sessionEnd: %v", ev)
	}
}

func TestNormalizeCodex(t *testing.T) {
	patch := "*** Begin Patch\n*** Update File: src/app.py\n*** Move to: src/main.py\n@@\n-a\n+b\n*** Add File: hello.txt\n+hi\n*** Delete File: old.txt\n*** End Patch"
	ev := NormalizeEvent(ClientCodex, map[string]any{"hook_event_name": "PostToolUse", "session_id": "s", "cwd": "/w/app",
		"tool_name": "apply_patch", "tool_input": map[string]any{"command": patch}, "tool_response": "Success. Updated the following files"})
	in := ev["tool_input"].(map[string]any)
	if ev["tool_response"] != nil || in["command"] != nil || in["command_bytes"] != len(patch) {
		t.Fatalf("apply_patch: %v", ev)
	}
	sum := summarize([]storedEvent{
		{typ: EventPrompt, client: "codex", payload: map[string]any{"prompt": "rename the app", "cwd": "/w/app"}, ts: 1},
		{typ: EventToolUse, client: "codex", payload: ev, ts: 2},
		{typ: EventToolUse, client: "codex", payload: NormalizeEvent(ClientCodex, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "pytest"}, "tool_response": "1 passed"}), ts: 3},
	})
	want := []string{"hello.txt", "old.txt", "src/app.py", "src/main.py"}
	if sum == nil || !slices.Equal(sum.files, want) || !strings.Contains(sum.body, "pytest") || strings.Contains(sum.body, "Failures") {
		t.Fatalf("summary: %+v", sum)
	}
	// Claude Code's payloads pass as they are.
	raw := map[string]any{"hook_event_name": "PostToolUse", "tool_response": "Error: x"}
	if got := NormalizeEvent("claude-code", raw); got["tool_response"] != "Error: x" {
		t.Fatalf("claude-code: %v", got)
	}
}
