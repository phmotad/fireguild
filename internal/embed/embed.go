// Package embed turns text into vectors through an embeddings API that
// speaks the OpenAI protocol (POST {base_url}/embeddings). That covers
// OpenAI, Azure OpenAI's v1 endpoint, Ollama, vLLM, LM Studio and most
// gateways. Decision D6 in docs/spec/10-decisions.md.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/egress"
)

// Embedder turns texts into vectors, one per text and in the same order.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	// Model names the model; vectors of different models never mix.
	Model() string
}

// Config selects the embeddings API.
type Config struct {
	// BaseURL is the API root, for example https://api.openai.com/v1 or
	// http://ollama:11434/v1.
	BaseURL string `yaml:"base_url"`
	// Model is the embedding model, for example text-embedding-3-small.
	// Empty turns embeddings off: search then uses text only.
	Model string `yaml:"model"`
	// APIKeyEnv names the variable holding the key (default
	// FIREGUILD_EMBEDDINGS_API_KEY). Local servers usually need none.
	APIKeyEnv string `yaml:"api_key_env"`
	// Dimensions asks models that support it for shorter vectors.
	Dimensions int `yaml:"dimensions"`
	// Batch is how many texts go in one request (default 64).
	Batch int `yaml:"batch"`
	// Timeout bounds one request (default 30s).
	Timeout time.Duration `yaml:"timeout"`
	// Local marks a server that runs on the team's own machines (Ollama,
	// vLLM): organizations that send text only to local providers can use
	// it.
	Local bool `yaml:"local"`
	// APIKey is the key itself, for providers configured in the panel;
	// it wins over APIKeyEnv and is never read from the file.
	APIKey string `yaml:"-"`
}

// Enabled reports whether a model is configured.
func (c Config) Enabled() bool { return c.Model != "" }

// DefaultKeyEnv is the variable read when api_key_env is not set.
const DefaultKeyEnv = "FIREGUILD_EMBEDDINGS_API_KEY"

// New builds the API client; it returns nil, nil when embeddings are off.
func New(c Config, hc *http.Client) (Embedder, error) {
	if !c.Enabled() {
		return nil, nil
	}
	if c.BaseURL == "" {
		c.BaseURL = "https://api.openai.com/v1"
	}
	if !strings.HasPrefix(c.BaseURL, "https://") && !strings.HasPrefix(c.BaseURL, "http://") {
		return nil, fmt.Errorf("embeddings base_url must be an http(s) URL, got %q", c.BaseURL)
	}
	if c.APIKeyEnv == "" {
		c.APIKeyEnv = DefaultKeyEnv
	}
	if c.Batch <= 0 {
		c.Batch = 64
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	if hc == nil {
		hc = egress.Default(0)
	}
	key := c.APIKey
	if key == "" {
		key = os.Getenv(c.APIKeyEnv)
	}
	return &client{cfg: c, key: key, url: strings.TrimRight(c.BaseURL, "/") + "/embeddings", hc: hc}, nil
}

type client struct {
	cfg Config
	key string
	url string
	hc  *http.Client
}

func (c *client) Model() string { return c.cfg.Model }

func (c *client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += c.cfg.Batch {
		end := min(start+c.cfg.Batch, len(texts))
		vecs, err := c.request(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

type request struct {
	Model      string   `json:"model"`
	Input      []string `json:"input"`
	Dimensions int      `json:"dimensions,omitempty"`
}

type response struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// ErrAPI wraps failures reported by the embeddings API.
var ErrAPI = errors.New("embeddings API")

func (c *client) request(ctx context.Context, texts []string) ([][]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	body, _ := json.Marshal(request{Model: c.cfg.Model, Input: texts, Dimensions: c.cfg.Dimensions})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAPI, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAPI, err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("%w: %s: %s", ErrAPI, resp.Status, msg)
	}
	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%w: bad response: %v", ErrAPI, err)
	}
	if len(r.Data) != len(texts) {
		return nil, fmt.Errorf("%w: asked for %d vectors, got %d", ErrAPI, len(texts), len(r.Data))
	}
	out := make([][]float32, len(texts))
	for _, d := range r.Data {
		if d.Index < 0 || d.Index >= len(texts) || out[d.Index] != nil || len(d.Embedding) == 0 {
			return nil, fmt.Errorf("%w: bad vector index %d", ErrAPI, d.Index)
		}
		out[d.Index] = d.Embedding
	}
	dims := len(out[0])
	for _, v := range out {
		if len(v) != dims {
			return nil, fmt.Errorf("%w: vectors of different sizes", ErrAPI)
		}
	}
	return out, nil
}
