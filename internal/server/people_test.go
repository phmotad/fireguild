package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/memory"
)

// TestPeople: someone's week, without ranking, as far as the viewer sees.
func TestPeople(t *testing.T) {
	f := setup(t)
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	c, err := f.hub.Cards.Create(t.Context(), ana, "claude-code", cards.Input{Project: "app", Title: "Cache the catalog", Assignee: "me"})
	must(t, err)
	_, err = f.hub.Cards.Update(t.Context(), ana, "claude-code", c.Ref, "", cards.Patch{Column: ptrTo("In progress")})
	must(t, err)
	_, err = f.hub.Cards.LinkPR(t.Context(), "acme", cards.PullRequest{Provider: "github", Key: "github|x|7", Number: 7, Title: "Cache the catalog",
		URL: "https://github.com/acme/app/pull/7", Branch: "feat/" + c.Ref + "-cache", State: cards.StateOpen, Actor: "ana-gh"})
	must(t, err)
	ana.Project = "app"
	_, err = f.hub.Memory.RecordEvent(t.Context(), ana, memory.Event{Client: "claude-code", SessionID: "cc-1", Project: "app", Type: memory.EventPrompt,
		Payload: map[string]any{"prompt": "cache the catalog for five minutes"}})
	must(t, err)
	_, err = f.hub.Memory.Record(t.Context(), ana, memory.Input{Kind: "gotcha", Project: "app", Title: "The catalog cache needs a warmup",
		Body: "Warm it at boot.", Provenance: memory.Provenance{Evidence: "load test"}})
	must(t, err)

	bob := f.signIn(t, "bob")
	if code, page := bob.get("/panel/o/acme/people"); code != http.StatusOK || !strings.Contains(page, "/people/ana") || !strings.Contains(page, "no ranking") {
		t.Fatalf("people: %d %s", code, page)
	}
	_, page := bob.get("/panel/o/acme/people/ana")
	for _, want := range []string{c.Ref + "</a> Cache the catalog", "moved Backlog → In progress (via claude-code)", "https://github.com/acme/app/pull/7",
		"cache the catalog for five minutes", "The catalog cache needs a warmup", "Open cards assigned", "previous week"} {
		if !strings.Contains(page, want) {
			t.Fatalf("person page lacks %q: %s", want, page)
		}
	}
	if _, page = bob.get("/panel/o/acme/people/ana?week=2020-01-06"); strings.Contains(page, "moved Backlog") || !strings.Contains(page, "No card this week") ||
		!strings.Contains(page, "next week") {
		t.Fatalf("an old week: %s", page)
	}
	if code, _ := bob.get("/panel/o/acme/people/nobody"); code != http.StatusNotFound {
		t.Fatalf("not a member: %d", code)
	}
}

func ptrTo[T any](v T) *T { return &v }
