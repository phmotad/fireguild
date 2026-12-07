package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/llm"
)

func TestPanelModels(t *testing.T) {
	t.Setenv("FIREGUILD_SECRET_KEY", "panel-test-master-key-0123")
	var gotKey string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"llama3.1:8b"},{"id":"qwen2.5:7b"}]}`)
		case "/v1/chat/completions":
			io.WriteString(w, `{"model":"llama3.1:8b","choices":[{"message":{"content":"short summary"}}],"usage":{"prompt_tokens":1000000,"completion_tokens":0}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	f := setup(t)

	ana := f.signIn(t, "ana")
	if code, _ := ana.get("/panel/o/acme/llm"); code != http.StatusForbidden {
		t.Fatalf("members do not manage models: %d", code)
	}
	if _, page := ana.get("/panel/o/acme/"); strings.Contains(page, "/llm") {
		t.Fatal("no Models link for members")
	}

	bob := f.signIn(t, "bob")
	code, page := bob.get("/panel/o/acme/llm")
	if code != http.StatusOK || !strings.Contains(page, "Anthropic (Claude)") || !strings.Contains(page, "OpenRouter") || strings.Contains(page, "no master key") {
		t.Fatalf("models page (%d): %s", code, page)
	}
	const key = "sk-test-abcdef123456"
	_, page = bob.post("/panel/o/acme/llm", url.Values{"action": {"provider"}, "preset": {"custom"}, "name": {"house"},
		"base_url": {provider.URL + "/v1"}, "key": {key}, "local": {"on"}})
	if !strings.Contains(page, "Provider house saved") || !strings.Contains(page, "…3456") || strings.Contains(page, key) || !strings.Contains(page, "local") {
		t.Fatalf("save provider: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/llm", url.Values{"action": {"test"}, "name": {"house"}}); !strings.Contains(page, "answers with 2 models") ||
		!strings.Contains(page, "qwen2.5:7b") || gotKey != "Bearer "+key {
		t.Fatalf("test: %s", page)
	}
	_, page = bob.post("/panel/o/acme/llm", url.Values{"action": {"route"}, "task": {"summarize"},
		"provider_0": {"house"}, "model_0": {"llama3.1:8b"}, "in_0": {"0,5"}, "out_0": {"2"}})
	if !strings.Contains(page, "Models of summarize saved") || !strings.Contains(page, `value="llama3.1:8b"`) {
		t.Fatalf("route: %s", page)
	}
	res, err := f.hub.LLM.Complete(context.Background(), "acme", "summarize", llm.Request{Messages: []llm.Message{{Role: "user", Content: "summarize"}}})
	if err != nil || res.Text != "short summary" || res.Cost != 0.5 {
		t.Fatalf("complete: %+v %v", res, err)
	}
	if _, page = bob.get("/panel/o/acme/llm"); !strings.Contains(page, "US$ 0.50") {
		t.Fatalf("usage: %s", page)
	}
	if _, page = bob.post("/panel/o/acme/llm", url.Values{"action": {"settings"}, "budget": {"10,5"}, "embed": {"house"}, "embed_model": {"nomic-embed-text"}}); !strings.Contains(page, "Policy saved") {
		t.Fatalf("settings: %s", page)
	}
	st, err := f.hub.LLM.Settings(context.Background(), "acme")
	if err != nil || st.MonthlyBudget != 10.5 || st.EmbedModel != "nomic-embed-text" {
		t.Fatalf("settings: %+v %v", st, err)
	}
	if emb := f.hub.Memory.EmbeddingsFor("acme"); !emb {
		t.Fatal("the org's memory now has vectors")
	}
	if _, page = bob.post("/panel/o/acme/llm", url.Values{"action": {"remove"}, "name": {"house"}}); !strings.Contains(page, "in use by summarize, embeddings") {
		t.Fatalf("remove in use: %s", page)
	}

	// Another organization sees nothing of it.
	eve := f.signIn(t, "eve")
	if _, page = eve.get("/panel/o/other/llm"); strings.Contains(page, "house") {
		t.Fatal("other org sees acme's provider")
	}

	events, err := f.hub.Audit.Read(func(e audit.Event) bool { return e.Org == "acme" && strings.HasPrefix(e.Action, "llm.") }, 20)
	must(t, err)
	raw, _ := json.Marshal(events)
	if len(events) != 3 || strings.Contains(string(raw), key) {
		t.Fatalf("audit (keys never logged): %s", raw)
	}
}
