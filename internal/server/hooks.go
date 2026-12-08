package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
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
	branch, _ := raw["git_branch"].(string)
	raw = memory.NormalizeEvent(client, raw)
	if branch != "" {
		raw["git_branch"] = branch // the session screen shows it
	}
	typ, _ := raw["hook_event_name"].(string)
	if !memory.KnownEvent(typ) {
		w.WriteHeader(http.StatusNoContent) // hooks the hub does not keep
		return
	}
	hookEvents.Inc(p.Org, typ)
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
	if typ == memory.EventSessionEnd && h.Cards != nil {
		// Boards stop showing the session as working.
		if err := h.Cards.SessionTouched(r.Context(), p.Org, p.UserID, session); err != nil {
			h.Logger.Warn("boards not told the session ended", "err", err)
		}
	}
	cardNote := h.sessionCards(r, p, client, session, branch)
	if typ == memory.EventSessionStart && (p.HasScope(identity.ScopeMemoryRead) || cardNote != "") {
		var text string
		if p.HasScope(identity.ScopeMemoryRead) {
			pack, err := h.Memory.Context(r.Context(), p, project, 0)
			if err != nil {
				h.Logger.Warn("session context for hook failed", "err", err)
			} else {
				text = "# FireGuild team memory\n\n" + pack.Markdown()
			}
		}
		if cardNote != "" {
			text = strings.TrimSpace(text + "\n\n" + cardNote)
		}
		if text == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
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

// sessionCards links a session to the cards its branch is named after and
// says, for the agent's context, which card it works on, or that a working
// branch names none. "" when there is nothing to say.
func (h *Hub) sessionCards(r *http.Request, p identity.Principal, client, session, branch string) string {
	if h.Cards == nil || branch == "" || session == "" || !p.HasScope(identity.ScopeCardsRead) {
		return ""
	}
	linked, err := h.Cards.LinkSession(r.Context(), p, client, session, store.NormalizeRepo(r.Header.Get("Fireguild-Repo")), branch)
	if err != nil {
		h.Logger.Warn("session not linked to cards", "org", p.Org, "user", p.UserID, "err", err)
		return ""
	}
	if len(linked) > 0 {
		var b strings.Builder
		b.WriteString("# Card\n\nThis session works on branch `" + branch + "`, so on:\n")
		for _, c := range linked {
			who := "nobody assigned"
			if c.Assignee != "" {
				who = "assigned to " + c.Assignee
			}
			fmt.Fprintf(&b, "- %s %s (%s, %s)\n", c.Ref, c.Title, c.Column, who)
		}
		b.WriteString("\nRead it with card_get and move it with card_update as the work goes (In progress, Review). Name the pull request after it too: the card moves to done when the pull request merges.")
		return b.String()
	}
	if cards.IsDefaultBranch(branch) || p.Project == "" {
		return ""
	}
	key := "APP"
	if k, err := h.Cards.Key(r.Context(), p, p.Project); err == nil {
		key = k
	}
	return "# No card\n\nBranch `" + branch + "` names no card of project " + p.Project +
		". Before the work grows, find its card with cards_list or create one with card_create, then rename the branch after it (feat/" +
		key + "-12-short-name): the branch, the pull request and this session then link to the card."
}

// staleSessionIdle is how long a session without SessionEnd waits before
// it is summarized anyway.
const staleSessionIdle = 2 * time.Hour
