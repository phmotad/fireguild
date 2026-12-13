// Package llm calls the language models an organization chose for each
// task (summaries, extraction, contradictions), with fallback, a monthly
// budget, a local-only policy and usage accounting. Two protocols cover
// the providers people use:
//
//   - the OpenAI chat completions protocol: OpenAI (GPT), Google Gemini's
//     OpenAI-compatible endpoint, OpenRouter, Ollama (Llama, Qwen, Mistral
//     and other open models), vLLM, LM Studio and Azure OpenAI's v1 API;
//   - Anthropic's Messages API, for Claude.
//
// Decision D13 in docs/spec/10-decisions.md.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/egress"
)

// Protocols.
const (
	KindOpenAI    = "openai"
	KindAnthropic = "anthropic"
)

// Preset fills in a provider's protocol and address.
type Preset struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// BaseURL is the default API root; custom has none.
	BaseURL string `json:"base_url"`
	// Local providers run on the team's own machines: text sent to them
	// stays in the team's network.
	Local bool `json:"local"`
	// NeedsKey is false for servers that usually run without one.
	NeedsKey bool `json:"needs_key"`
	// Embeddings says whether the provider serves an embeddings API.
	Embeddings bool `json:"embeddings"`
}

// Presets are the providers the panel and the CLI offer.
var Presets = []Preset{
	{Name: "openai", Label: "OpenAI (GPT)", Kind: KindOpenAI, BaseURL: "https://api.openai.com/v1", NeedsKey: true, Embeddings: true},
	{Name: "anthropic", Label: "Anthropic (Claude)", Kind: KindAnthropic, BaseURL: "https://api.anthropic.com", NeedsKey: true},
	{Name: "gemini", Label: "Google Gemini", Kind: KindOpenAI, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", NeedsKey: true, Embeddings: true},
	{Name: "openrouter", Label: "OpenRouter (many models, one key)", Kind: KindOpenAI, BaseURL: "https://openrouter.ai/api/v1", NeedsKey: true},
	{Name: "ollama", Label: "Ollama (Llama, Qwen, Mistral… on your server)", Kind: KindOpenAI, BaseURL: "http://ollama:11434/v1", Local: true, Embeddings: true},
	{Name: "custom", Label: "Other OpenAI-compatible server (vLLM, LM Studio, Azure OpenAI)", Kind: KindOpenAI, Embeddings: true},
}

// PresetByName finds a preset.
func PresetByName(name string) (Preset, bool) {
	for _, p := range Presets {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

// Provider is a configured account at a provider, ready to call.
type Provider struct {
	Name    string
	Preset  string
	Kind    string
	BaseURL string
	Key     string
	Local   bool
}

// Message is one turn of a conversation.
type Message struct {
	Role    string `json:"role"` // user or assistant
	Content string `json:"content"`
}

// Request is a completion request, the same for every provider.
type Request struct {
	Model    string
	System   string
	Messages []Message
	// MaxTokens bounds the answer (default 1024).
	MaxTokens int
	// JSON asks for one JSON object as the answer; read it with DecodeJSON.
	JSON bool
}

// Response is a completion.
type Response struct {
	Text         string  `json:"text"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	Cost         float64 `json:"cost"`
	// CostReported is set when the provider said what the call cost
	// (OpenRouter does); otherwise the cost comes from the prices set on
	// the model, if any.
	CostReported bool `json:"cost_reported"`
}

// ErrAPI wraps failures reported by a provider.
var ErrAPI = errors.New("LLM API")

const jsonInstruction = "Answer with exactly one JSON object and nothing else: no prose, no code fences."

// timeout bounds one call.
const timeout = 2 * time.Minute

// Complete runs a request against the provider.
func (p Provider) Complete(ctx context.Context, hc *http.Client, r Request) (Response, error) {
	if r.Model == "" {
		return Response{}, fmt.Errorf("%w: no model", ErrAPI)
	}
	if r.MaxTokens <= 0 {
		r.MaxTokens = 1024
	}
	if r.JSON {
		r.System = strings.TrimSpace(r.System + "\n\n" + jsonInstruction)
	}
	if p.Kind == KindAnthropic {
		return p.anthropic(ctx, hc, r)
	}
	return p.openai(ctx, hc, r)
}

func (p Provider) openai(ctx context.Context, hc *http.Client, r Request) (Response, error) {
	msgs := make([]Message, 0, len(r.Messages)+1)
	if r.System != "" {
		msgs = append(msgs, Message{Role: "system", Content: r.System})
	}
	msgs = append(msgs, r.Messages...)
	body := map[string]any{"model": r.Model, "messages": msgs}
	// OpenAI's newer models take max_completion_tokens and refuse
	// max_tokens; the compatible servers take max_tokens.
	if p.Preset == "openai" {
		body["max_completion_tokens"] = r.MaxTokens
	} else {
		body["max_tokens"] = r.MaxTokens
	}
	if p.Preset == "openrouter" {
		body["usage"] = map[string]any{"include": true}
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int      `json:"prompt_tokens"`
			CompletionTokens int      `json:"completion_tokens"`
			Cost             *float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := p.call(ctx, hc, http.MethodPost, "/chat/completions", body, &out); err != nil {
		return Response{}, err
	}
	if len(out.Choices) == 0 {
		return Response{}, fmt.Errorf("%w: the answer has no choices", ErrAPI)
	}
	res := Response{Text: out.Choices[0].Message.Content, Model: out.Model,
		InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens}
	if out.Usage.Cost != nil {
		res.Cost, res.CostReported = *out.Usage.Cost, true
	}
	if res.Model == "" {
		res.Model = r.Model
	}
	return res, nil
}

// anthropicVersion is the Messages API version header.
const anthropicVersion = "2023-06-01"

func (p Provider) anthropic(ctx context.Context, hc *http.Client, r Request) (Response, error) {
	body := map[string]any{"model": r.Model, "max_tokens": r.MaxTokens, "messages": r.Messages}
	if r.System != "" {
		body["system"] = r.System
	}
	var out struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	}
	if err := p.call(ctx, hc, http.MethodPost, "/v1/messages", body, &out); err != nil {
		return Response{}, err
	}
	var text strings.Builder
	for _, c := range out.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	res := Response{Text: text.String(), Model: out.Model, OutputTokens: out.Usage.OutputTokens,
		InputTokens: out.Usage.InputTokens + out.Usage.CacheCreationInputTokens + out.Usage.CacheReadInputTokens}
	if res.Model == "" {
		res.Model = r.Model
	}
	return res, nil
}

// Models lists the models the account can use. It costs nothing, so it is
// also how a provider is tested.
func (p Provider) Models(ctx context.Context, hc *http.Client) ([]string, error) {
	path := "/models"
	if p.Kind == KindAnthropic {
		path = "/v1/models?limit=1000"
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := p.call(ctx, hc, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.Data))
	for _, d := range out.Data {
		ids = append(ids, strings.TrimPrefix(d.ID, "models/"))
	}
	sort.Strings(ids)
	return ids, nil
}

func (p Provider) call(ctx context.Context, hc *http.Client, method, path string, body, out any) error {
	if hc == nil {
		hc = egress.Default(0)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(p.BaseURL, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.Kind == KindAnthropic {
		req.Header.Set("anthropic-version", anthropicVersion)
		if p.Key != "" {
			req.Header.Set("x-api-key", p.Key)
		}
	} else if p.Key != "" {
		req.Header.Set("Authorization", "Bearer "+p.Key)
	}
	if p.Preset == "openrouter" {
		req.Header.Set("X-Title", "FireGuild")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrAPI, p.Name, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrAPI, p.Name, err)
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%w: %s: %s: %s", ErrAPI, p.Name, resp.Status, apiMessage(raw))
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: %s: bad answer: %v", ErrAPI, p.Name, err)
	}
	return nil
}

// apiMessage picks the error message out of an error body, short.
func apiMessage(raw []byte) string {
	var e struct {
		Error any `json:"error"`
	}
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &e) == nil && e.Error != nil {
		switch v := e.Error.(type) {
		case string:
			msg = v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				msg = m
			}
		}
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}

// DecodeJSON reads the JSON object of an answer asked with Request.JSON,
// tolerating code fences and text around it.
func DecodeJSON(text string, v any) error {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return fmt.Errorf("%w: the answer has no JSON object", ErrAPI)
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), v); err != nil {
		return fmt.Errorf("%w: the answer is not valid JSON: %v", ErrAPI, err)
	}
	return nil
}
