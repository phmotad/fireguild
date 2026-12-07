package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
)

// maxHookBody bounds one hook call; tool output is dropped anyway.
const maxHookBody = 1 << 20

var clientName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// hooks receives agent hook calls (POST /hooks/{client}): Claude Code sends
// the same JSON its command hooks get on stdin; Cursor's and Codex's are
// turned into that shape first. Events are trimmed and
// redacted before they are stored. SessionStart answers with the session
// context, which Claude Code adds to the conversation; every other event
// gets an empty 204. A failure never blocks the agent: Claude Code treats
// it as a non-blocking error.
func (h *Hub) hooks(w http.ResponseWriter, r *http.Request) {
	client := r.PathValue("client")
	if !clientName.MatchString(client) {
		http.Error(w, "unknown client", http.StatusNotFound)
		return
	}
	p, ok := identity.FromTokenInfo(auth.TokenInfoFromContext(r.Context()))
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !p.HasScope(identity.ScopeMemoryWrite) {
		http.Error(w, "this token lacks the memory:write scope", http.StatusForbidden)
		return
	}
	project, err := h.sessionProject(p, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	p.Project = project
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, maxHookBody)).Decode(&raw); err != nil {
		http.Error(w, "the body must be the hook's JSON", http.StatusBadRequest)
		return
	}
	raw = memory.NormalizeEvent(client, raw)
	typ, _ := raw["hook_event_name"].(string)
	if !memory.KnownEvent(typ) {
		w.WriteHeader(http.StatusNoContent) // hooks the hub does not keep
		return
	}
	session, _ := raw["session_id"].(string)
	ev := memory.Event{Client: client, SessionID: session, Project: project, Type: typ, Payload: h.Memory.CleanEvent(raw)}
	res, err := h.Memory.RecordEvent(r.Context(), p, ev)
	switch {
	case errors.Is(err, memory.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, identity.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	case err != nil:
		h.Logger.Error("hook event not stored", "org", p.Org, "user", p.UserID, "event", typ, "err", err)
		http.Error(w, "not stored", http.StatusInternalServerError)
		return
	}
	if res != nil {
		h.Logger.Info("session summarized", "org", p.Org, "user", p.UserID, "item", res.Item.ID)
	}
	if typ == memory.EventSessionStart && p.HasScope(identity.ScopeMemoryRead) {
		pack, err := h.Memory.Context(r.Context(), p, project, 0)
		if err != nil {
			h.Logger.Warn("session context for hook failed", "err", err)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		text := "# FireGuild team memory\n\n" + pack.Markdown()
		answer := map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": memory.EventSessionStart, "additionalContext": text,
		}}
		if client == memory.ClientCursor {
			answer = map[string]any{"additional_context": text}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(answer)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// staleSessionIdle is how long a session without SessionEnd waits before
// it is summarized anyway.
const staleSessionIdle = 2 * time.Hour
