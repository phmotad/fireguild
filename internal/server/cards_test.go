package server

import (
	"net/url"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/store"
)

// TestCards: Ana's agent opens and moves a card in project app; Bob sees
// it on the board and shapes the columns; a token without the cards
// scopes gets no card tools.
func TestCards(t *testing.T) {
	f := setup(t)
	cs := f.mustConnect(t, "ana-app", nil)
	if names := toolNames(t, cs); !names["cards_list"] || !names["card_create"] || !names["card_update"] || !names["card_get"] {
		t.Fatalf("card tools: %v", names)
	}
	var c cards.Card
	res := call(t, cs, "card_create", map[string]any{"title": "Retry failed payments", "body": "Once, after 5 s.", "assignee": "me", "labels": []string{"checkout"}}, &c)
	if res.IsError || c.Ref != "APP-1" || c.Project != "app" || c.Assignee != "ana" {
		t.Fatalf("create: %s %+v", textOf(res), c)
	}
	res = call(t, cs, "card_update", map[string]any{"ref": "APP-1", "column": "In progress"}, &c)
	if res.IsError || c.Column != "In progress" {
		t.Fatalf("move: %s", textOf(res))
	}
	var list struct {
		Cards   []cards.Card   `json:"cards"`
		Columns []cards.Column `json:"columns"`
	}
	call(t, cs, "cards_list", map[string]any{"assignee": "me"}, &list)
	if len(list.Cards) != 1 || list.Cards[0].Ref != "APP-1" || len(list.Columns) != 5 || list.Columns[2].Cards != 1 {
		t.Fatalf("list: %+v", list)
	}
	var d cards.Detail
	call(t, cs, "card_get", map[string]any{"ref": "#1"}, &d)
	if len(d.Activity) != 2 || d.Activity[0].Client != "test" {
		t.Fatalf("get: %+v", d)
	}
	if res := call(t, cs, "card_get", map[string]any{"ref": "APP-99"}, nil); !res.IsError || !strings.Contains(textOf(res), "no such card") {
		t.Fatalf("missing: %s", textOf(res))
	}

	// Without the cards scopes, no card tools.
	plain, _, err := f.hub.Store.CreateToken(store.TokenRequest{Org: "acme", UserID: "ana", Scopes: []string{identity.ScopeSkillsRead}})
	must(t, err)
	f.tokens["plain"] = plain
	if names := toolNames(t, f.mustConnect(t, "plain", nil)); names["cards_list"] || names["card_create"] {
		t.Fatalf("no scope: %v", names)
	}

	// The panel. Gus, a guest, reads project app.
	must(t, f.hub.Store.Grant("acme", "app", "user:gus", identity.ProjectReader))
	bob, gus := f.signIn(t, "bob"), f.signIn(t, "gus")
	if _, page := bob.get("/panel/o/acme/cards?project=app"); !strings.Contains(page, "APP-1") || !strings.Contains(page, "Retry failed payments") || !strings.Contains(page, "Board settings") {
		t.Fatalf("board: %s", page)
	}
	if _, page := bob.post("/panel/o/acme/cards", url.Values{"action": {"create"}, "project": {"app"}, "title": {"Faster search"}, "column": {"to-do"}, "labels": {"search, perf"}}); !strings.Contains(page, "APP-2 created in To do") {
		t.Fatalf("create in panel: %s", page)
	}
	if _, page := bob.post("/panel/o/acme/cards/APP-2", url.Values{"action": {"move"}, "column": {"done"}}); !strings.Contains(page, "APP-2 saved") {
		t.Fatalf("move in panel: %s", page)
	}
	if _, page := bob.get("/panel/o/acme/cards/APP-2"); !strings.Contains(page, "moved") || !strings.Contains(page, "To do → Done") || !strings.Contains(page, "Nothing linked yet") {
		t.Fatalf("card page: %s", page)
	}
	if _, err := f.hub.Cards.LinkPR(t.Context(), "acme", cards.PullRequest{Provider: "github", Key: "github|github.com/acme/app|9", Number: 9,
		Title: "Faster search", URL: "https://github.com/acme/app/pull/9", Branch: "feat/APP-2-search", State: cards.StateOpen, Actor: "bob"}); err != nil {
		t.Fatal(err)
	}
	if _, page := bob.get("/panel/o/acme/cards/APP-2"); !strings.Contains(page, `href="https://github.com/acme/app/pull/9"`) || !strings.Contains(page, "feat/APP-2-search") {
		t.Fatalf("links on the card page: %s", page)
	}
	if _, page := bob.post("/panel/o/acme/cards", url.Values{"action": {"merge"}, "project": {"app"}, "column": {"review"}}); !strings.Contains(page, "Saved where merged cards go") ||
		!strings.Contains(page, `<option value="review" selected>`) {
		t.Fatalf("merge column: %s", page)
	}
	if _, page := bob.post("/panel/o/acme/cards", url.Values{"action": {"columns"}, "project": {"app"}, "columns": {"Backlog\nTo do\nIn progress\nReview\nDone *\nBlocked"}}); !strings.Contains(page, "Columns saved") || !strings.Contains(page, "Blocked") {
		t.Fatalf("columns: %s", page)
	}
	// Gus reads but does not write.
	if _, page := gus.get("/panel/o/acme/cards?project=app"); !strings.Contains(page, "APP-1") || strings.Contains(page, "New card in") || strings.Contains(page, "Board settings") {
		t.Fatalf("gus's board: %s", page)
	}
	if _, page := gus.post("/panel/o/acme/cards/APP-1", url.Values{"action": {"archive"}}); !strings.Contains(page, "not change its cards") {
		t.Fatalf("gus archives: %s", page)
	}
	if code, _ := bob.get("/panel/o/acme/cards/NOPE-1"); code != 404 {
		t.Fatalf("missing card page: %d", code)
	}
}
