package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/redact"
)

// Event is one hook call from an agent (Claude Code first), after
// trimming and redaction.
type Event struct {
	Client    string
	SessionID string
	Project   string
	Type      string
	Payload   map[string]any
}

// Event types the hub keeps; the rest of a client's hooks are ignored.
const (
	EventSessionStart = "SessionStart"
	EventPrompt       = "UserPromptSubmit"
	EventToolUse      = "PostToolUse"
	EventCompact      = "PreCompact"
	EventSessionEnd   = "SessionEnd"
	// eventSummarized marks a session already turned into a session item.
	eventSummarized = "fireguild.summarized"
)

// KnownEvent reports whether t is an event type the hub stores.
func KnownEvent(t string) bool {
	return t == EventSessionStart || t == EventPrompt || t == EventToolUse || t == EventCompact || t == EventSessionEnd
}

// Limits on what an event keeps.
const (
	maxEventString = 4 << 10
	maxEventDepth  = 6
)

// dropped are payload fields never stored: local paths of the agent's own
// files, and tool output, which can hold whole files and command output.
var dropped = []string{"transcript_path", "tool_response", "agent_transcript_path", "user_email"}

// bulky are tool_input fields that carry file content: only their size is kept.
var bulky = []string{"content", "new_string", "old_string", "new_source", "edits"}

// CleanEvent trims a raw hook payload and masks secrets and the configured
// personal data in every string, before anything is stored.
func (s *Service) CleanEvent(raw map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range raw {
		if slices.Contains(dropped, k) {
			continue
		}
		if k == "tool_input" {
			if in, ok := v.(map[string]any); ok {
				trimmed := map[string]any{}
				for ik, iv := range in {
					if slices.Contains(bulky, ik) {
						b, _ := json.Marshal(iv)
						trimmed[ik+"_bytes"] = len(b)
						continue
					}
					trimmed[ik] = iv
				}
				v = trimmed
			}
		}
		out[k] = s.cleanValue(v, 0)
	}
	// A failed tool call reports its error as a string; keep its start.
	if r, ok := raw["tool_response"].(string); ok && r != "" {
		out["tool_error"] = s.cleanValue(truncate(r, 500), 0)
	}
	return out
}

func (s *Service) cleanValue(v any, depth int) any {
	if depth > maxEventDepth {
		return "[too deep]"
	}
	switch x := v.(type) {
	case string:
		return redact.Text(truncate(x, maxEventString), s.redact).Text
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, vv := range x {
			m[k] = s.cleanValue(vv, depth+1)
		}
		return m
	case []any:
		n := min(len(x), 50)
		l := make([]any, n)
		for i := range n {
			l[i] = s.cleanValue(x[i], depth+1)
		}
		return l
	}
	return v
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// RecordEvent stores a cleaned event for the principal. On SessionEnd the
// session is summarized into a session item, whose result is returned.
func (s *Service) RecordEvent(ctx context.Context, p identity.Principal, ev Event) (*Result, error) {
	ctx = tenant.Org(ctx, p.Org)
	if !KnownEvent(ev.Type) {
		return nil, invalid("unknown event %q", ev.Type)
	}
	ev.SessionID = strings.TrimSpace(ev.SessionID)
	if ev.SessionID == "" || len(ev.SessionID) > 200 {
		return nil, invalid("the event has no session_id")
	}
	if ev.Project != "" && p.ProjectRole(ev.Project) == "" {
		return nil, forbidden("you have no access to project %s", ev.Project)
	}
	payload, _ := json.Marshal(ev.Payload)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO memory_events(org, user_id, client, session_id, project, type, payload, ts)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8)`, p.Org, p.UserID, ev.Client, ev.SessionID, ev.Project, ev.Type, string(payload), s.now().Unix()); err != nil {
		return nil, err
	}
	if ev.Type != EventSessionEnd {
		return nil, nil
	}
	res, err := s.SummarizeSession(ctx, p, ev.SessionID)
	if err != nil {
		return nil, err
	}
	return res, nil
}

type storedEvent struct {
	typ     string
	client  string
	project string
	payload map[string]any
	ts      int64
}

// SummarizeSession turns a session's events into one episodic session item
// (private to its owner by default): what was asked, which files changed,
// which commands ran. A resumed session gets another item for what came
// after the last summary; nil means there was nothing new.
// The summary is built from the events, without an LLM; consolidation
// with an LLM comes later (docs/spec/05-memoria.md).
func (s *Service) SummarizeSession(ctx context.Context, p identity.Principal, sessionID string) (*Result, error) {
	ctx = tenant.Org(ctx, p.Org)
	rows, err := s.db.QueryContext(ctx, `SELECT type, client, project, payload, ts FROM memory_events
		WHERE org = $1 AND user_id = $2 AND session_id = $3 ORDER BY id`, p.Org, p.UserID, sessionID)
	if err != nil {
		return nil, err
	}
	var evs []storedEvent
	for rows.Next() {
		var e storedEvent
		var raw []byte
		if err := rows.Scan(&e.typ, &e.client, &e.project, &raw, &e.ts); err != nil {
			rows.Close()
			return nil, err
		}
		json.Unmarshal(raw, &e.payload)
		if e.typ == eventSummarized {
			evs = evs[:0] // a resumed session: summarize what came after
			continue
		}
		evs = append(evs, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sum := summarize(evs)
	if sum == nil {
		return nil, nil
	}
	project := sum.project
	if project != "" && p.ProjectRole(project) == "" {
		project = ""
	}
	res, err := s.Record(ctx, p, Input{Kind: "session", Project: project, Visibility: VisibilityPrivate, Title: sum.title, Body: sum.body,
		Provenance: Provenance{Client: sum.client, SessionID: sessionID, Files: sum.files}})
	if err != nil {
		return nil, fmt.Errorf("session summary: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO memory_events(org, user_id, client, session_id, project, type, payload, ts)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8)`, p.Org, p.UserID, sum.client, sessionID, project, eventSummarized,
		fmt.Sprintf(`{"item":%q}`, res.Item.ID), s.now().Unix()); err != nil {
		return nil, err
	}
	return &res, nil
}

type summary struct {
	title, body, client, project string
	files                        []string
}

// editTools change files; their file_path is what the session touched.
var editTools = []string{"Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch"}

func summarize(evs []storedEvent) *summary {
	var prompts, commands, files, failed []string
	tools := map[string]int{}
	sum := &summary{}
	var start, end int64
	cwd := ""
	compactions := 0
	for _, e := range evs {
		if start == 0 {
			start = e.ts
		}
		end = e.ts
		if sum.client == "" {
			sum.client = e.client
		}
		if sum.project == "" {
			sum.project = e.project
		}
		if c, _ := e.payload["cwd"].(string); c != "" && cwd == "" {
			cwd = c
		}
		switch e.typ {
		case EventPrompt:
			if t, _ := e.payload["prompt"].(string); strings.TrimSpace(t) != "" {
				prompts = append(prompts, oneLine(t, 200))
			}
		case EventCompact:
			compactions++
		case EventToolUse:
			name, _ := e.payload["tool_name"].(string)
			tools[name]++
			in, _ := e.payload["tool_input"].(map[string]any)
			if slices.Contains(editTools, name) {
				for _, k := range []string{"file_path", "notebook_path"} {
					if f, _ := in[k].(string); f != "" {
						files = append(files, relPath(cwd, f))
					}
				}
				list, _ := in["files"].([]any) // Codex's apply_patch
				for _, x := range list {
					if f, _ := x.(string); f != "" {
						files = append(files, relPath(cwd, f))
					}
				}
			}
			if name == "Bash" {
				if c, _ := in["command"].(string); c != "" {
					commands = append(commands, oneLine(c, 120))
				}
			}
			if msg, _ := e.payload["tool_error"].(string); msg != "" {
				failed = append(failed, name+": "+oneLine(msg, 120))
			}
		}
	}
	if len(prompts) == 0 && len(tools) == 0 {
		return nil
	}
	slices.Sort(files)
	files = slices.Compact(files)
	sum.files = files
	day := time.Unix(start, 0).UTC().Format("2006-01-02")
	sum.title = "Session " + day
	if sum.project != "" {
		sum.title += " · " + sum.project
	}
	if len(prompts) > 0 {
		sum.title += ": " + oneLine(prompts[0], 80)
	}

	var b strings.Builder
	calls := 0
	for _, n := range tools {
		calls += n
	}
	fmt.Fprintf(&b, "%s, %s, %d prompts, %d tool calls", sum.client, (time.Duration(end-start) * time.Second).String(), len(prompts), calls)
	if compactions > 0 {
		fmt.Fprintf(&b, ", %d compactions", compactions)
	}
	b.WriteString(".\n")
	list := func(title string, items []string, max int) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		for i, it := range items {
			if i == max {
				fmt.Fprintf(&b, "- … and %d more\n", len(items)-max)
				break
			}
			fmt.Fprintf(&b, "- %s\n", it)
		}
	}
	list("Asked", prompts, 10)
	list("Files changed", files, 30)
	list("Commands", commands, 10)
	list("Failures", failed, 5)
	if len(tools) > 0 {
		names := make([]string, 0, len(tools))
		for n := range tools {
			names = append(names, n)
		}
		sort.Slice(names, func(i, j int) bool {
			return tools[names[i]] > tools[names[j]] || tools[names[i]] == tools[names[j]] && names[i] < names[j]
		})
		parts := make([]string, len(names))
		for i, n := range names {
			parts[i] = fmt.Sprintf("%s ×%d", n, tools[n])
		}
		fmt.Fprintf(&b, "\nTools: %s\n", strings.Join(parts, ", "))
	}
	sum.body = truncate(b.String(), MaxBody-100)
	return sum
}

func oneLine(s string, n int) string {
	return truncate(strings.Join(strings.Fields(s), " "), n)
}

// relPath makes an absolute file path relative to the session's folder, so
// sessions on different machines link to the same file node.
func relPath(cwd, f string) string {
	f = strings.ReplaceAll(f, `\`, "/")
	c := strings.TrimRight(strings.ReplaceAll(cwd, `\`, "/"), "/")
	if c != "" && strings.HasPrefix(strings.ToLower(f), strings.ToLower(c)+"/") {
		return path.Clean(f[len(c)+1:])
	}
	return path.Clean(f)
}

// StaleSession is a session whose agent never sent SessionEnd.
type StaleSession struct {
	Org, UserID, SessionID string
}

// StaleSessions lists sessions with no event for idle and events newer
// than their last summary, from the last week.
func (s *Service) StaleSessions(ctx context.Context, idle time.Duration) ([]StaleSession, error) {
	ctx = tenant.All(ctx, tenant.Worker)
	now := s.now()
	rows, err := s.db.QueryContext(ctx, `SELECT org, user_id, session_id FROM memory_events
		WHERE ts >= $1 GROUP BY org, user_id, session_id
		HAVING max(ts) < $2 AND max(id) FILTER (WHERE type <> $3) > coalesce(max(id) FILTER (WHERE type = $3), 0) LIMIT 100`,
		now.Add(-7*24*time.Hour).Unix(), now.Add(-idle).Unix(), eventSummarized)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StaleSession
	for rows.Next() {
		var st StaleSession
		if err := rows.Scan(&st.Org, &st.UserID, &st.SessionID); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// PruneEvents deletes raw events older than the retention period and
// returns how many it deleted. Session items stay.
func (s *Service) PruneEvents(ctx context.Context, retention time.Duration) (int64, error) {
	ctx = tenant.All(ctx, tenant.Worker)
	res, err := s.db.ExecContext(ctx, `DELETE FROM memory_events WHERE ts < $1`, s.now().Add(-retention).Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// EventRetention is how long raw events are kept unless configured.
const EventRetention = 90 * 24 * time.Hour

// SkipSession marks a session as done without summarizing it, for sessions
// that cannot be summarized (the person left the organization).
func (s *Service) SkipSession(ctx context.Context, st StaleSession) error {
	ctx = tenant.Org(ctx, st.Org)
	_, err := s.db.ExecContext(ctx, `INSERT INTO memory_events(org, user_id, client, session_id, type, ts) VALUES($1,$2,'',$3,$4,$5)`,
		st.Org, st.UserID, st.SessionID, eventSummarized, s.now().Unix())
	return err
}
