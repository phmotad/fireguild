package memory

import (
	"strings"
	"testing"
	"time"
)

func TestCleanEvent(t *testing.T) {
	e := setup(t)
	got := e.svc.CleanEvent(map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "s1", "transcript_path": "/home/ana/.claude/x.jsonl",
		"tool_name":     "Write",
		"tool_input":    map[string]any{"file_path": "/w/app/main.go", "content": strings.Repeat("x", 9000)},
		"tool_response": map[string]any{"filePath": "/w/app/main.go"},
		"prompt":        "deploy with token ghp_abcdefghijklmnopqrstuvwxyz0123456789AB " + strings.Repeat("y", 10000),
	})
	if _, ok := got["transcript_path"]; ok {
		t.Error("local transcript paths are dropped")
	}
	if _, ok := got["tool_response"]; ok {
		t.Error("tool output is dropped")
	}
	in := got["tool_input"].(map[string]any)
	if _, ok := in["content"]; ok || in["content_bytes"] != 9002 || in["file_path"] != "/w/app/main.go" {
		t.Errorf("tool input: %v", in)
	}
	p := got["prompt"].(string)
	if strings.Contains(p, "ghp_") || len(p) > maxEventString+100 {
		t.Errorf("prompt is masked and trimmed: %d bytes", len(p))
	}
	failed := e.svc.CleanEvent(map[string]any{"tool_response": "Error: password=hunter2hunter2 rejected"})
	if msg := failed["tool_error"].(string); strings.Contains(msg, "hunter2") || !strings.HasPrefix(msg, "Error:") {
		t.Errorf("tool error: %q", msg)
	}
}

func TestSessionSummary(t *testing.T) {
	e := setup(t)
	ana := e.who(t, "ana")
	clock := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	e.svc.now = func() time.Time { return clock }
	send := func(typ string, payload map[string]any) *Result {
		t.Helper()
		payload["cwd"] = `C:\work\app`
		res, err := e.svc.RecordEvent(e.ctx, ana, Event{Client: "claude-code", SessionID: "sess-1", Project: "app", Type: typ, Payload: e.svc.CleanEvent(payload)})
		must(t, err)
		clock = clock.Add(5 * time.Minute)
		return res
	}
	send(EventSessionStart, map[string]any{"source": "startup"})
	send(EventPrompt, map[string]any{"prompt": "Fix the double charge in checkout"})
	send(EventToolUse, map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": `C:\work\app\checkout\pay.go`, "old_string": "a", "new_string": "b"}})
	send(EventToolUse, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./checkout/..."}, "tool_response": "FAIL: TestPay"})
	send(EventToolUse, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": `C:\work\app\checkout\pay_test.go`, "content": "x"}})
	res := send(EventSessionEnd, map[string]any{"reason": "prompt_input_exit"})
	if res == nil {
		t.Fatal("SessionEnd summarizes")
	}
	it := res.Item
	if it.Kind != "session" || it.Layer != LayerEpisodic || it.Visibility != VisibilityPrivate || it.Project != "app" || it.Status != StatusActive {
		t.Fatalf("session item: %+v", it)
	}
	for _, want := range []string{"Fix the double charge", "checkout/pay.go", "checkout/pay_test.go", "go test ./checkout/...", "Bash: FAIL: TestPay", "Edit ×1", "25m0s"} {
		if !strings.Contains(it.Body+it.Title, want) {
			t.Errorf("summary misses %q:\n%s\n%s", want, it.Title, it.Body)
		}
	}
	// Linked to the files it touched, private to ana.
	d, err := e.svc.Get(e.ctx, ana, it.ID)
	must(t, err)
	if len(d.Edges) != 2 || d.Edges[0].DstType != "file" {
		t.Fatalf("edges: %+v", d.Edges)
	}
	if _, err := e.svc.Get(e.ctx, e.who(t, "bob"), it.ID); err == nil {
		t.Fatal("sessions are private")
	}
	// Nothing new, nothing to summarize.
	if res, err := e.svc.SummarizeSession(e.ctx, ana, "sess-1"); err != nil || res != nil {
		t.Fatalf("second summary: %v %v", res, err)
	}

	// The session is resumed and never ends: once idle it is found, and
	// only the new part is summarized.
	clock = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	send(EventPrompt, map[string]any{"prompt": "Look at the flaky test"})
	if st, _ := e.svc.StaleSessions(e.ctx, 2*time.Hour); len(st) != 0 {
		t.Fatalf("not stale yet: %v", st)
	}
	clock = clock.Add(3 * time.Hour)
	stale, err := e.svc.StaleSessions(e.ctx, 2*time.Hour)
	must(t, err)
	if len(stale) != 1 {
		t.Fatalf("stale: %+v", stale)
	}
	again, err := e.svc.SummarizeSession(e.ctx, ana, stale[0].SessionID)
	must(t, err)
	if again == nil || again.Item.ID == it.ID || !strings.Contains(again.Item.Body, "flaky") || strings.Contains(again.Item.Body, "double charge") {
		t.Fatalf("resumed part: %+v", again)
	}
	if st, _ := e.svc.StaleSessions(e.ctx, 2*time.Hour); len(st) != 0 {
		t.Fatalf("summarized: %v", st)
	}
	// Skipping marks a session done without an item.
	send(EventPrompt, map[string]any{"prompt": "one more"})
	clock = clock.Add(3 * time.Hour)
	stale, _ = e.svc.StaleSessions(e.ctx, 2*time.Hour)
	must(t, e.svc.SkipSession(e.ctx, stale[0]))
	if st, _ := e.svc.StaleSessions(e.ctx, 2*time.Hour); len(st) != 0 {
		t.Fatalf("skipped: %v", st)
	}

	// Retention removes raw events, not session items.
	clock = clock.Add(100 * 24 * time.Hour)
	n, err := e.svc.PruneEvents(e.ctx, EventRetention)
	must(t, err)
	if n == 0 {
		t.Fatal("old events pruned")
	}
	if _, err := e.svc.Get(e.ctx, ana, it.ID); err != nil {
		t.Fatal("session item stays")
	}
	if _, err := e.svc.RecordEvent(e.ctx, ana, Event{Client: "x", SessionID: "s", Project: "vault", Type: EventPrompt}); err == nil {
		t.Fatal("events in projects without access are refused")
	}
}

func TestRelPath(t *testing.T) {
	for _, c := range [][3]string{
		{`C:\work\app`, `C:\work\app\a\b.go`, "a/b.go"},
		{"/home/ana/app", "/home/ana/app/x.go", "x.go"},
		{"/home/ana/app", "/etc/hosts", "/etc/hosts"},
		{"", "rel/./x.go", "rel/x.go"},
	} {
		if got := relPath(c[0], c[1]); got != c[2] {
			t.Errorf("relPath(%q, %q) = %q", c[0], c[1], got)
		}
	}
}
