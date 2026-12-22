package server

import (
	"bufio"
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/phmotad/fireguild/internal/cards"
)

// TestLiveBoard: the board refreshes itself from a fragment when the
// stream says it changed, and a dragged card moves without a page.
func TestLiveBoard(t *testing.T) {
	f := setup(t)
	bob := f.signIn(t, "bob")
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	one, err := f.hub.Cards.Create(t.Context(), ana, "", cards.Input{Project: "app", Title: "Cache the catalog", Column: "To do"})
	must(t, err)
	two, err := f.hub.Cards.Create(t.Context(), ana, "", cards.Input{Project: "app", Title: "Faster search", Column: "To do"})
	must(t, err)
	_, err = f.hub.Cards.LinkPR(t.Context(), "acme", cards.PullRequest{Provider: "github", Key: "github|x|3", Number: 3, Title: "cache",
		Branch: "feat/" + one.Ref + "-cache", State: cards.StateOpen})
	must(t, err)

	resp, err := bob.c.Get(f.srv.URL + "/panel/o/acme/cards?project=app")
	must(t, err)
	page := body(t, resp)
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("csp: %s", csp)
	}
	if !strings.Contains(page, `<script src="/panel/static/board.js" defer></script>`) || !strings.Contains(page, `data-board`) ||
		!strings.Contains(page, "PR · Open") || !strings.Contains(page, "feat/"+one.Ref+"-cache") {
		t.Fatalf("board page: %s", page)
	}
	// The CSP forbids inline handlers: none may be in the page.
	if m := regexp.MustCompile(` on[a-z]+="`).FindString(page); m != "" {
		t.Fatalf("inline handler %q", m)
	}
	if code, js := bob.get("/panel/static/board.js"); code != http.StatusOK || !strings.Contains(js, "EventSource") || !strings.Contains(js, "data-autosubmit") {
		t.Fatalf("script: %d", code)
	}
	if _, frag := bob.get("/panel/o/acme/cards?project=app&fragment=board"); strings.Contains(frag, "<html") || !strings.Contains(frag, `data-ref="`+one.Ref+`"`) {
		t.Fatalf("fragment: %s", frag)
	}

	// The stream.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, f.srv.URL+"/panel/o/acme/cards/live?project=app", nil)
	stream, err := bob.c.Do(req)
	must(t, err)
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %s", stream.StatusCode, stream.Header.Get("Content-Type"))
	}
	lines := bufio.NewScanner(stream.Body)
	for lines.Scan() && lines.Text() != ": connected" {
	}

	// Dragging two above one in another column: 204, and the stream says so.
	code, msg := bob.post("/panel/o/acme/cards/"+two.Ref, url.Values{"action": {"move"}, "ajax": {"1"}, "column": {"in-progress"}, "before": {""}})
	if code != http.StatusNoContent {
		t.Fatalf("drag: %d %s", code, msg)
	}
	got := ""
	for lines.Scan() {
		if strings.HasPrefix(lines.Text(), "event: ") {
			got = lines.Text()
			break
		}
	}
	if got != "event: change" {
		t.Fatalf("stream event: %q", got)
	}
	if d, _ := f.hub.Cards.Get(t.Context(), ana, two.Ref, ""); d.Column != "In progress" {
		t.Fatalf("moved: %+v", d.Card)
	}
	if code, msg := bob.post("/panel/o/acme/cards/"+two.Ref, url.Values{"action": {"move"}, "ajax": {"1"}, "column": {"later"}}); code != http.StatusBadRequest || !strings.Contains(msg, "no column") {
		t.Fatalf("bad drag: %d %s", code, msg)
	}
	if code, _ := bob.get("/panel/o/acme/cards/live?project=nope"); code != http.StatusNotFound {
		t.Fatalf("stream of an unknown project: %d", code)
	}
}
