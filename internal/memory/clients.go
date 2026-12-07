package memory

import (
	"strings"
)

// Hook clients whose payloads differ from Claude Code's. The hub stores
// every client's events in Claude Code's shape, so one summarizer reads them
// all.
const (
	ClientCursor = "cursor"
	ClientCodex  = "codex"
)

// cursorEvents maps Cursor's hook names to the stored event types.
var cursorEvents = map[string]string{
	"sessionStart":        EventSessionStart,
	"beforeSubmitPrompt":  EventPrompt,
	"afterFileEdit":       EventToolUse,
	"afterShellExecution": EventToolUse,
	"preCompact":          EventCompact,
	"sessionEnd":          EventSessionEnd,
}

// NormalizeEvent turns a client's raw hook payload into Claude Code's
// shape: hook_event_name, session_id, cwd, and tool_name with tool_input
// for tool use. Payloads of other clients are returned as they are.
// Fields that are personal or bulky are dropped here, before cleaning.
func NormalizeEvent(client string, raw map[string]any) map[string]any {
	switch client {
	case ClientCursor:
		return normalizeCursor(raw)
	case ClientCodex:
		return normalizeCodex(raw)
	}
	return raw
}

func normalizeCursor(raw map[string]any) map[string]any {
	name, _ := raw["hook_event_name"].(string)
	out := map[string]any{}
	for k, v := range raw {
		switch k {
		case "user_email", "output", "workspace_roots", "edits", "file_path", "command", "attachments":
			continue // personal, bulky, or moved below
		}
		out[k] = v
	}
	out["hook_event_name"] = cursorEvents[name]
	if s, _ := raw["session_id"].(string); s == "" {
		out["session_id"] = raw["conversation_id"]
	}
	if roots, ok := raw["workspace_roots"].([]any); ok && len(roots) > 0 {
		out["cwd"] = roots[0]
	}
	switch name {
	case "afterFileEdit":
		out["tool_name"] = "Edit"
		out["tool_input"] = map[string]any{"file_path": raw["file_path"], "edits": raw["edits"]}
	case "afterShellExecution":
		out["tool_name"] = "Bash"
		out["tool_input"] = map[string]any{"command": raw["command"]}
	}
	return out
}

func normalizeCodex(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	// Codex sends a tool's output as a string even when it worked: it is
	// not an error message, so it is not kept.
	delete(out, "tool_response")
	delete(out, "last_assistant_message")
	if out["tool_name"] == "apply_patch" {
		in, _ := raw["tool_input"].(map[string]any)
		patch, _ := in["command"].(string)
		out["tool_input"] = map[string]any{"files": patchFiles(patch), "command_bytes": len(patch)}
	}
	return out
}

// patchFiles lists the files an apply_patch envelope adds, updates, moves
// or deletes.
func patchFiles(patch string) []any {
	var files []any
	for _, line := range strings.Split(patch, "\n") {
		line = strings.TrimSpace(line)
		for _, p := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "} {
			if f, ok := strings.CutPrefix(line, p); ok && f != "" {
				files = append(files, strings.TrimSpace(f))
			}
		}
	}
	return files
}
