package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/secret"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/store/pgtest"
	"github.com/phmotad/fireguild/internal/tenant"
)

// fake answers both protocols and remembers the last request.
type fake struct {
	mu      sync.Mutex
	path    string
	headers http.Header
	body    map[string]any
	calls   int
}

func (f *fake) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.path, f.headers, f.body = r.URL.Path, r.Header.Clone(), map[string]any{}
		f.calls++
		_ = json.Unmarshal(raw, &f.body)
		model, _ := f.body["model"].(string)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case model == "broken":
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"message":"model overloaded"}}`)
		case r.URL.Path == "/v1/messages":
			io.WriteString(w, `{"model":"`+model+`","content":[{"type":"text","text":"{\"ok\":"},{"type":"text","text":"true}"}],
				"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":50}}`)
		case r.URL.Path == "/chat/completions":
			cost := ""
			if _, ok := f.body["usage"]; ok {
				cost = `,"cost":0.0042`
			}
			io.WriteString(w, `{"model":"`+model+`","choices":[{"message":{"content":"`+"```json\\n{\\\"ok\\\": true}\\n```"+`"}}],
				"usage":{"prompt_tokens":1000,"completion_tokens":500`+cost+`}}`)
		case r.URL.Path == "/models" || r.URL.Path == "/v1/models":
			io.WriteString(w, `{"data":[{"id":"models/gemini-x"},{"id":"a-model"}]}`)
		case r.URL.Path == "/embeddings":
			io.WriteString(w, `{"data":[{"index":0,"embedding":[0.1,0.2,0.3]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fake) last() (string, http.Header, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.path, f.headers, f.body
}

func TestProtocols(t *testing.T) {
	ctx := context.Background()
	f := &fake{}
	srv := f.server(t)
	req := Request{System: "Be brief.", Messages: []Message{{Role: "user", Content: "hi"}}, JSON: true}

	// OpenAI's own API takes max_completion_tokens; others take max_tokens.
	oa := Provider{Name: "gpt", Preset: "openai", Kind: KindOpenAI, BaseURL: srv.URL, Key: "sk-1"}
	req.Model = "gpt-x"
	res, err := oa.Complete(ctx, nil, req)
	if err != nil {
		t.Fatal(err)
	}
	path, h, body := f.last()
	msgs := body["messages"].([]any)
	if path != "/chat/completions" || h.Get("Authorization") != "Bearer sk-1" || body["max_completion_tokens"] == nil || body["max_tokens"] != nil ||
		msgs[0].(map[string]any)["role"] != "system" || !strings.Contains(msgs[0].(map[string]any)["content"].(string), "JSON object") {
		t.Fatalf("openai request: %s %v %v", path, h, body)
	}
	var v struct{ OK bool }
	if err := DecodeJSON(res.Text, &v); err != nil || !v.OK || res.InputTokens != 1000 || res.OutputTokens != 500 || res.CostReported {
		t.Fatalf("openai answer: %+v %v", res, err)
	}
	or := Provider{Name: "or", Preset: "openrouter", Kind: KindOpenAI, BaseURL: srv.URL, Key: "sk-or"}
	if res, err = or.Complete(ctx, nil, req); err != nil || !res.CostReported || res.Cost != 0.0042 {
		t.Fatalf("openrouter reports the cost: %+v %v", res, err)
	}
	if _, _, body = f.last(); body["max_tokens"] == nil {
		t.Fatal("compatible servers get max_tokens")
	}

	cl := Provider{Name: "claude", Preset: "anthropic", Kind: KindAnthropic, BaseURL: srv.URL, Key: "sk-ant"}
	req.Model = "claude-x"
	if res, err = cl.Complete(ctx, nil, req); err != nil {
		t.Fatal(err)
	}
	path, h, body = f.last()
	if path != "/v1/messages" || h.Get("x-api-key") != "sk-ant" || h.Get("anthropic-version") != anthropicVersion || h.Get("Authorization") != "" ||
		!strings.Contains(body["system"].(string), "Be brief.") || body["max_tokens"].(float64) != 1024 {
		t.Fatalf("anthropic request: %s %v %v", path, h, body)
	}
	if res.Text != `{"ok":true}` || res.InputTokens != 150 || res.OutputTokens != 20 {
		t.Fatalf("anthropic answer: %+v", res)
	}

	for _, p := range []Provider{oa, cl} {
		ids, err := p.Models(ctx, nil)
		if err != nil || strings.Join(ids, ",") != "a-model,gemini-x" {
			t.Fatalf("%s models: %v %v", p.Name, ids, err)
		}
	}
	req.Model = "broken"
	if _, err := oa.Complete(ctx, nil, req); !errors.Is(err, ErrAPI) || !strings.Contains(err.Error(), "model overloaded") {
		t.Fatalf("errors carry the provider's message: %v", err)
	}
	if err := DecodeJSON("no json here", &v); err == nil {
		t.Fatal("no object")
	}
}

func setupService(t *testing.T, box *secret.Box, cfg Config) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.CreateUser(store.User{ID: "bob"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateOrg(store.Org{Slug: "acme"}, "bob"); err != nil {
		t.Fatal(err)
	}
	s, err := New(st.DB(), cfg, Options{Box: box, Redact: redact.Default})
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

func TestService(t *testing.T) {
	ctx := context.Background()
	f := &fake{}
	srv := f.server(t)
	box, _ := secret.New("test-master-key-0123456789")
	s, st := setupService(t, box, Config{
		Providers: []ProviderConfig{{Name: "house", Preset: "custom", BaseURL: srv.URL, Local: true}},
		Tasks:     map[string][]Target{"extract": {{Provider: "house", Model: "llama-house"}}},
	})

	// Keys are sealed; providers list without them.
	if _, err := s.SaveProvider(ctx, "acme", ProviderInput{Name: "house", Preset: "openai"}, "bob"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("names of the server's providers are taken: %v", err)
	}
	if _, err := s.SaveProvider(ctx, "acme", ProviderInput{Name: "x", Preset: "custom"}, "bob"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("custom needs an address: %v", err)
	}
	claude, err := s.SaveProvider(ctx, "acme", ProviderInput{Name: "claude", Preset: "anthropic", BaseURL: srv.URL, Key: "sk-ant-secret-9876", Local: true}, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if claude.KeyHint != "…9876" || !claude.HasKey || claude.Local || claude.Kind != KindAnthropic {
		t.Fatalf("a cloud API is never local: %+v", claude)
	}
	var stored string
	if err := st.DB().QueryRowContext(admin, `SELECT api_key FROM llm_providers WHERE name = 'claude'`).Scan(&stored); err != nil || strings.Contains(stored, "sk-ant") {
		t.Fatalf("the key is sealed in the database: %q %v", stored, err)
	}
	// Saving again without a key keeps it.
	if _, err := s.SaveProvider(ctx, "acme", ProviderInput{Name: "claude", Preset: "anthropic", BaseURL: srv.URL}, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveProvider(ctx, "acme", ProviderInput{Name: "ollama", Preset: "ollama", BaseURL: srv.URL}, "bob"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Providers(ctx, "acme")
	if err != nil || len(list) != 3 || list[2].Name != "house" || !list[2].Shared || !list[1].Local {
		t.Fatalf("providers: %+v %v", list, err)
	}
	if models, err := s.Test(ctx, "acme", "claude"); err != nil || len(models) != 2 {
		t.Fatalf("test: %v %v", models, err)
	}
	_, h, _ := f.last()
	if h.Get("x-api-key") != "sk-ant-secret-9876" {
		t.Fatal("the stored key is used")
	}

	// A task falls back to its next model; every call is accounted for,
	// priced by the model's prices, and secrets never leave.
	if _, err := s.Complete(ctx, "acme", "summarize", Request{Messages: []Message{{Role: "user", Content: "x"}}}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("no route: %v", err)
	}
	must(t, s.SetRoute(ctx, "acme", "summarize", []Target{
		{Provider: "claude", Model: "broken"},
		{Provider: "claude", Model: "claude-good", PriceIn: 3, PriceOut: 15},
	}))
	if err := s.SetRoute(ctx, "acme", "summarize", []Target{{Provider: "nope", Model: "m"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown provider: %v", err)
	}
	res, err := s.Complete(ctx, "acme", "summarize", Request{Messages: []Message{{Role: "user", Content: "deploy with password=hunter2-very-secret please"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, body := f.last()
	sent, _ := json.Marshal(body)
	if strings.Contains(string(sent), "hunter2") || res.Model != "claude-good" {
		t.Fatalf("masked and answered by the second model: %s %+v", sent, res)
	}
	if want := (150*3.0 + 20*15.0) / 1e6; res.Cost != want {
		t.Fatalf("cost %v, want %v", res.Cost, want)
	}
	usage, err := s.Usage(ctx, "acme")
	if err != nil || len(usage) != 2 || usage[0].Model != "broken" || usage[0].Failures != 1 || !strings.Contains(usage[0].LastError, "overloaded") ||
		usage[1].Calls != 1 || usage[1].InputTokens != 150 {
		t.Fatalf("usage: %+v %v", usage, err)
	}

	// Tasks without a route of their own use the server's default.
	targets, inherited, err := s.Route(ctx, "acme", "extract")
	if err != nil || !inherited || targets[0].Model != "llama-house" {
		t.Fatalf("inherited: %+v %v %v", targets, inherited, err)
	}
	if _, err := s.Complete(ctx, "acme", "extract", Request{Messages: []Message{{Role: "user", Content: "x"}}}); err != nil {
		t.Fatal(err)
	}

	// Local only: cloud models are skipped.
	must(t, s.SaveSettings(ctx, "acme", Settings{LocalOnly: true}))
	if _, err := s.Complete(ctx, "acme", "summarize", Request{Messages: []Message{{Role: "user", Content: "x"}}}); !errors.Is(err, ErrAllFailed) ||
		!strings.Contains(err.Error(), "only to local") {
		t.Fatalf("local only: %v", err)
	}
	must(t, s.SetRoute(ctx, "acme", "summarize", []Target{{Provider: "claude", Model: "claude-good"}, {Provider: "ollama", Model: "llama3"}}))
	if res, err = s.Complete(ctx, "acme", "summarize", Request{Messages: []Message{{Role: "user", Content: "x"}}}); err != nil || res.Model != "llama3" {
		t.Fatalf("the local model answers: %+v %v", res, err)
	}

	// Budget: once the month's cost reaches it, tasks stop.
	must(t, s.SaveSettings(ctx, "acme", Settings{MonthlyBudget: 0.000001}))
	if _, err := s.Complete(ctx, "acme", "summarize", Request{Messages: []Message{{Role: "user", Content: "x"}}}); !errors.Is(err, ErrBudget) {
		t.Fatalf("budget: %v", err)
	}

	// Embeddings per organization.
	if s.For("acme") != nil {
		t.Fatal("no default and no choice: no vectors")
	}
	if err := s.SaveSettings(ctx, "acme", Settings{EmbedProvider: "claude", EmbedModel: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Anthropic has no embeddings: %v", err)
	}
	if err := s.SaveSettings(ctx, "acme", Settings{EmbedProvider: "ollama"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("provider and model go together: %v", err)
	}
	must(t, s.SaveSettings(ctx, "acme", Settings{EmbedProvider: "ollama", EmbedModel: "nomic-embed-text", LocalOnly: true}))
	emb := s.For("acme")
	if emb == nil || emb.Model() != "nomic-embed-text" {
		t.Fatalf("embedder: %v", emb)
	}
	if vecs, err := emb.Embed(ctx, []string{"hello"}); err != nil || len(vecs[0]) != 3 {
		t.Fatalf("embed: %v %v", vecs, err)
	}

	// A provider in use cannot go; one out of use can.
	if err := s.RemoveProvider(ctx, "acme", "ollama"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "summarize") || !strings.Contains(err.Error(), "embeddings") {
		t.Fatalf("in use: %v", err)
	}
	must(t, s.SetRoute(ctx, "acme", "summarize", nil))
	must(t, s.SaveSettings(ctx, "acme", Settings{}))
	must(t, s.RemoveProvider(ctx, "acme", "ollama"))

	// Without a master key nothing secret can be stored.
	off, _ := New(st.DB(), Config{}, Options{})
	if _, err := off.SaveProvider(ctx, "acme", ProviderInput{Name: "gpt", Preset: "openai", Key: "sk-1"}, "bob"); !errors.Is(err, secret.ErrNoKey) {
		t.Fatalf("no master key: %v", err)
	}
	if _, err := off.SaveProvider(ctx, "acme", ProviderInput{Name: "llama", Preset: "ollama"}, "bob"); err != nil {
		t.Fatalf("keyless providers need no master key: %v", err)
	}
	if _, err := off.Test(ctx, "acme", "claude"); !errors.Is(err, secret.ErrNoKey) {
		t.Fatalf("a sealed key needs the master key: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// admin scopes the tests' own SQL to every organization (row-level
// security holds in tests too).
var admin = tenant.All(context.Background(), tenant.Admin)
