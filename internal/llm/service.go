package llm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/egress"
	"github.com/phmotad/fireguild/internal/tenant"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phmotad/fireguild/internal/embed"
	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/secret"
)

// Task is a job the hub gives a language model.
type Task struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// Tasks are the jobs an organization picks models for. A cheap model is
// usually enough for summaries; contradictions deserve the best one.
var Tasks = []Task{
	{Name: "summarize", Label: "Summaries of pull requests and sessions"},
	{Name: "extract", Label: "Knowledge extraction in the nightly consolidation"},
	{Name: "contradictions", Label: "Contradiction checks in the weekly curation"},
}

// ValidTask reports whether name is a task.
func ValidTask(name string) bool {
	return slices.ContainsFunc(Tasks, func(t Task) bool { return t.Name == name })
}

// MaxTargets caps a task's fallback list.
const MaxTargets = 5

// Target is one model of a task, on a provider. Prices are in US dollars
// per million tokens; they price calls whose provider does not report a
// cost (0 leaves the cost unknown).
type Target struct {
	Provider string  `json:"provider" yaml:"provider"`
	Model    string  `json:"model" yaml:"model"`
	PriceIn  float64 `json:"price_in,omitempty" yaml:"price_in"`
	PriceOut float64 `json:"price_out,omitempty" yaml:"price_out"`
}

// ProviderConfig is a provider the server offers to every organization,
// set in the instance configuration with its key in the environment.
type ProviderConfig struct {
	Name      string `yaml:"name"`
	Preset    string `yaml:"preset"`
	BaseURL   string `yaml:"base_url"`
	APIKeyEnv string `yaml:"api_key_env"`
	// Local marks a custom server as running on the team's own machines.
	Local bool `yaml:"local"`
}

// Config is the llm section of the instance configuration.
type Config struct {
	Providers []ProviderConfig `yaml:"providers"`
	// Tasks are the default models of each task, for organizations that
	// did not choose their own.
	Tasks map[string][]Target `yaml:"tasks"`
}

// ProviderInfo describes a provider without its key.
type ProviderInfo struct {
	Name    string `json:"name"`
	Preset  string `json:"preset"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	HasKey  bool   `json:"has_key"`
	KeyHint string `json:"key_hint,omitempty"`
	Local   bool   `json:"local"`
	// Shared providers come from the server's configuration.
	Shared    bool      `json:"shared"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
}

// ProviderInput adds or changes an organization's provider. An empty Key
// keeps the stored one.
type ProviderInput struct {
	Name    string
	Preset  string
	BaseURL string
	Key     string
	Local   bool
}

// Settings are an organization's model policy.
type Settings struct {
	// MonthlyBudget stops the model tasks once the month's cost reaches it
	// (US dollars; 0 means no limit).
	MonthlyBudget float64 `json:"monthly_budget"`
	// LocalOnly sends text only to local providers.
	LocalOnly bool `json:"local_only"`
	// Embed* choose the embedding model; empty uses the server's default.
	EmbedProvider   string `json:"embed_provider,omitempty"`
	EmbedModel      string `json:"embed_model,omitempty"`
	EmbedDimensions int    `json:"embed_dimensions,omitempty"`
}

// Errors.
var (
	ErrInvalid       = errors.New("invalid model settings")
	ErrNotFound      = errors.New("provider not found")
	ErrNotConfigured = errors.New("no model is set for this task")
	ErrBudget        = errors.New("the organization's monthly model budget is used up")
	ErrAllFailed     = errors.New("every model of the task failed")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Service holds the organizations' providers and runs their tasks.
type Service struct {
	db       *sql.DB
	box      *secret.Box
	shared   map[string]Provider
	order    []string
	defaults map[string][]Target
	// defaultEmbed is the server's embedder; defaultLocal says whether it
	// runs on the team's machines.
	defaultEmbed embed.Embedder
	defaultLocal bool
	redact       redact.Options
	hc           *http.Client
	log          *slog.Logger
	now          func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	emb embed.Embedder
	at  time.Time
}

// cacheTTL bounds how long another server process keeps an old embedder.
const cacheTTL = 30 * time.Second

// Options build the service.
type Options struct {
	Box          *secret.Box
	DefaultEmbed embed.Embedder
	DefaultLocal bool
	Redact       redact.Options
	HTTP         *http.Client
	Log          *slog.Logger
}

// New checks the instance configuration and builds the service.
func New(db *sql.DB, cfg Config, o Options) (*Service, error) {
	s := &Service{db: db, box: o.Box, shared: map[string]Provider{}, defaults: map[string][]Target{},
		defaultEmbed: o.DefaultEmbed, defaultLocal: o.DefaultLocal, redact: o.Redact, hc: o.HTTP, log: o.Log,
		now: time.Now, cache: map[string]cached{}}
	if s.box == nil {
		s.box, _ = secret.New("")
	}
	if s.hc == nil {
		s.hc = egress.Default(0)
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	for _, pc := range cfg.Providers {
		p, err := build(pc.Name, pc.Preset, pc.BaseURL, pc.Local)
		if err != nil {
			return nil, fmt.Errorf("llm provider %q: %w", pc.Name, err)
		}
		if _, dup := s.shared[p.Name]; dup {
			return nil, fmt.Errorf("llm provider %q is listed twice", p.Name)
		}
		if pc.APIKeyEnv != "" {
			p.Key = os.Getenv(pc.APIKeyEnv)
		}
		s.shared[p.Name] = p
		s.order = append(s.order, p.Name)
	}
	for task, targets := range cfg.Tasks {
		if !ValidTask(task) {
			return nil, fmt.Errorf("llm tasks: unknown task %q", task)
		}
		for _, t := range targets {
			if _, ok := s.shared[t.Provider]; !ok || t.Model == "" {
				return nil, fmt.Errorf("llm tasks: %s needs a provider listed under llm.providers and a model", task)
			}
		}
		s.defaults[task] = targets
	}
	return s, nil
}

// SecretsEnabled reports whether keys can be stored (the master key is set).
func (s *Service) SecretsEnabled() bool { return s.box.Enabled() }

// build checks a provider's settings against its preset.
func build(name, preset, baseURL string, local bool) (Provider, error) {
	if !nameRE.MatchString(name) {
		return Provider{}, invalid("a provider name is lowercase letters, digits and dashes, like openrouter or ollama-gpu")
	}
	ps, ok := PresetByName(preset)
	if !ok {
		names := make([]string, len(Presets))
		for i, p := range Presets {
			names[i] = p.Name
		}
		return Provider{}, invalid("unknown preset %q (one of %s)", preset, strings.Join(names, ", "))
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = ps.BaseURL
	}
	if baseURL == "" {
		return Provider{}, invalid("a %s provider needs the server's address (base URL)", preset)
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return Provider{}, invalid("the base URL must be an http(s) address, like %s", "http://ollama:11434/v1")
	}
	// Only servers the team runs can be local; a cloud API never is.
	isLocal := ps.Local || (preset == "custom" && local)
	return Provider{Name: name, Preset: preset, Kind: ps.Kind, BaseURL: baseURL, Local: isLocal}, nil
}

func where(org, name string) string { return "llm:" + org + ":" + name }

// Providers lists the providers an organization can use: its own, then
// the server's.
func (s *Service) Providers(ctx context.Context, org string) ([]ProviderInfo, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT name, preset, kind, base_url, api_key <> '', key_hint, local, updated_by, updated_at
		FROM llm_providers WHERE org = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProviderInfo{}
	for rows.Next() {
		var p ProviderInfo
		var at int64
		if err := rows.Scan(&p.Name, &p.Preset, &p.Kind, &p.BaseURL, &p.HasKey, &p.KeyHint, &p.Local, &p.UpdatedBy, &at); err != nil {
			return nil, err
		}
		p.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, name := range s.order {
		p := s.shared[name]
		out = append(out, ProviderInfo{Name: p.Name, Preset: p.Preset, Kind: p.Kind, BaseURL: p.BaseURL,
			HasKey: p.Key != "", KeyHint: hintOrEmpty(p.Key), Local: p.Local, Shared: true})
	}
	return out, nil
}

func hintOrEmpty(k string) string {
	if k == "" {
		return ""
	}
	return secret.Hint(k)
}

// SaveProvider adds or changes an organization's provider.
func (s *Service) SaveProvider(ctx context.Context, org string, in ProviderInput, by string) (ProviderInfo, error) {
	ctx = tenant.Org(ctx, org)
	in.Name = strings.TrimSpace(in.Name)
	p, err := build(in.Name, in.Preset, in.BaseURL, in.Local)
	if err != nil {
		return ProviderInfo{}, err
	}
	if _, ok := s.shared[p.Name]; ok {
		return ProviderInfo{}, invalid("the server already offers a provider named %s; choose another name", p.Name)
	}
	sealed, hint := "", ""
	if key := strings.TrimSpace(in.Key); key != "" {
		if sealed, err = s.box.Seal(key, where(org, p.Name)); err != nil {
			return ProviderInfo{}, err
		}
		hint = secret.Hint(key)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO llm_providers(org, name, preset, kind, base_url, api_key, key_hint, local, updated_by, updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (org, name) DO UPDATE SET preset = EXCLUDED.preset, kind = EXCLUDED.kind, base_url = EXCLUDED.base_url,
			api_key = CASE WHEN EXCLUDED.api_key = '' THEN llm_providers.api_key ELSE EXCLUDED.api_key END,
			key_hint = CASE WHEN EXCLUDED.api_key = '' THEN llm_providers.key_hint ELSE EXCLUDED.key_hint END,
			local = EXCLUDED.local, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		org, p.Name, p.Preset, p.Kind, p.BaseURL, sealed, hint, p.Local, by, s.now().Unix())
	if err != nil {
		return ProviderInfo{}, err
	}
	s.forget(org)
	list, err := s.Providers(ctx, org)
	if err != nil {
		return ProviderInfo{}, err
	}
	for _, pi := range list {
		if pi.Name == p.Name && !pi.Shared {
			return pi, nil
		}
	}
	return ProviderInfo{}, ErrNotFound
}

// RemoveProvider deletes an organization's provider that no task or the
// embeddings use.
func (s *Service) RemoveProvider(ctx context.Context, org, name string) error {
	ctx = tenant.Org(ctx, org)
	var users []string
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT task FROM llm_routes WHERE org = $1 AND provider = $2 ORDER BY task`, org, name)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return err
		}
		users = append(users, t)
	}
	rows.Close()
	if st, err := s.Settings(ctx, org); err != nil {
		return err
	} else if st.EmbedProvider == name {
		users = append(users, "embeddings")
	}
	if len(users) > 0 {
		return invalid("%s is in use by %s; choose other models first", name, strings.Join(users, ", "))
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM llm_providers WHERE org = $1 AND name = $2`, org, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	s.forget(org)
	return nil
}

// provider returns a provider ready to call: the organization's own, or
// the server's.
func (s *Service) provider(ctx context.Context, org, name string) (Provider, error) {
	ctx = tenant.Org(ctx, org)
	var p Provider
	var sealed string
	err := s.db.QueryRowContext(ctx, `SELECT name, preset, kind, base_url, api_key, local FROM llm_providers WHERE org = $1 AND name = $2`, org, name).
		Scan(&p.Name, &p.Preset, &p.Kind, &p.BaseURL, &sealed, &p.Local)
	if errors.Is(err, sql.ErrNoRows) {
		if sp, ok := s.shared[name]; ok {
			return sp, nil
		}
		return p, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	if err != nil {
		return p, err
	}
	if sealed != "" {
		if p.Key, err = s.box.Open(sealed, where(org, name)); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Test lists the models a provider offers, which checks its address and
// key without paying for a call.
func (s *Service) Test(ctx context.Context, org, name string) ([]string, error) {
	ctx = tenant.Org(ctx, org)
	p, err := s.provider(ctx, org, name)
	if err != nil {
		return nil, err
	}
	return p.Models(ctx, s.hc)
}

// Route returns a task's models: the organization's, or the server's
// defaults (inherited).
func (s *Service) Route(ctx context.Context, org, task string) (targets []Target, inherited bool, err error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT provider, model, price_in, price_out FROM llm_routes
		WHERE org = $1 AND task = $2 ORDER BY position`, org, task)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.Provider, &t.Model, &t.PriceIn, &t.PriceOut); err != nil {
			return nil, false, err
		}
		targets = append(targets, t)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(targets) == 0 && len(s.defaults[task]) > 0 {
		return slices.Clone(s.defaults[task]), true, nil
	}
	return targets, false, nil
}

// SetRoute sets a task's models, first choice first. No targets goes back
// to the server's defaults.
func (s *Service) SetRoute(ctx context.Context, org, task string, targets []Target) error {
	ctx = tenant.Org(ctx, org)
	if !ValidTask(task) {
		return invalid("unknown task %q", task)
	}
	if len(targets) > MaxTargets {
		return invalid("a task takes at most %d models", MaxTargets)
	}
	for i, t := range targets {
		t.Provider, t.Model = strings.TrimSpace(t.Provider), strings.TrimSpace(t.Model)
		if t.Model == "" || t.PriceIn < 0 || t.PriceOut < 0 {
			return invalid("each model needs a name, and prices cannot be negative")
		}
		if _, err := s.provider(ctx, org, t.Provider); err != nil {
			return err
		}
		targets[i] = t
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM llm_routes WHERE org = $1 AND task = $2`, org, task); err != nil {
		return err
	}
	for i, t := range targets {
		if _, err := tx.ExecContext(ctx, `INSERT INTO llm_routes(org, task, position, provider, model, price_in, price_out)
			VALUES($1,$2,$3,$4,$5,$6,$7)`, org, task, i, t.Provider, t.Model, t.PriceIn, t.PriceOut); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Settings returns an organization's policy.
func (s *Service) Settings(ctx context.Context, org string) (Settings, error) {
	ctx = tenant.Org(ctx, org)
	var st Settings
	err := s.db.QueryRowContext(ctx, `SELECT monthly_budget, local_only, embed_provider, embed_model, embed_dimensions
		FROM llm_settings WHERE org = $1`, org).Scan(&st.MonthlyBudget, &st.LocalOnly, &st.EmbedProvider, &st.EmbedModel, &st.EmbedDimensions)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, nil
	}
	return st, err
}

// SaveSettings changes an organization's policy. Changing the embedding
// model re-embeds the organization's memory in the background.
func (s *Service) SaveSettings(ctx context.Context, org string, st Settings) error {
	ctx = tenant.Org(ctx, org)
	if st.MonthlyBudget < 0 || st.EmbedDimensions < 0 {
		return invalid("the budget and the dimensions cannot be negative")
	}
	st.EmbedProvider, st.EmbedModel = strings.TrimSpace(st.EmbedProvider), strings.TrimSpace(st.EmbedModel)
	if (st.EmbedProvider == "") != (st.EmbedModel == "") {
		return invalid("embeddings need both a provider and a model, or neither for the server's default")
	}
	if st.EmbedProvider != "" {
		p, err := s.provider(ctx, org, st.EmbedProvider)
		if err != nil {
			return err
		}
		if ps, _ := PresetByName(p.Preset); !ps.Embeddings {
			return invalid("%s does not serve embeddings; use OpenAI, Gemini, Ollama or another compatible server", p.Name)
		}
		if st.LocalOnly && !p.Local {
			return invalid("the organization sends text only to local providers, and %s is not one", p.Name)
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO llm_settings(org, monthly_budget, local_only, embed_provider, embed_model, embed_dimensions)
		VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (org) DO UPDATE SET monthly_budget = EXCLUDED.monthly_budget,
		local_only = EXCLUDED.local_only, embed_provider = EXCLUDED.embed_provider, embed_model = EXCLUDED.embed_model,
		embed_dimensions = EXCLUDED.embed_dimensions`,
		org, st.MonthlyBudget, st.LocalOnly, st.EmbedProvider, st.EmbedModel, st.EmbedDimensions)
	if err == nil {
		s.forget(org)
	}
	return err
}

// Complete runs a task with the organization's models, first choice first,
// falling back to the next one when a call fails. Text is masked for
// secrets before it leaves the server; every call is accounted for.
func (s *Service) Complete(ctx context.Context, org, task string, r Request) (Response, error) {
	ctx = tenant.Org(ctx, org)
	if !ValidTask(task) {
		return Response{}, invalid("unknown task %q", task)
	}
	targets, _, err := s.Route(ctx, org, task)
	if err != nil {
		return Response{}, err
	}
	if len(targets) == 0 {
		return Response{}, fmt.Errorf("%w: %s", ErrNotConfigured, task)
	}
	st, err := s.Settings(ctx, org)
	if err != nil {
		return Response{}, err
	}
	if st.MonthlyBudget > 0 {
		spent, err := s.MonthCost(ctx, org)
		if err != nil {
			return Response{}, err
		}
		if spent >= st.MonthlyBudget {
			return Response{}, fmt.Errorf("%w (US$ %.2f of %.2f)", ErrBudget, spent, st.MonthlyBudget)
		}
	}
	r.System = redact.Text(r.System, s.redact).Text
	msgs := make([]Message, len(r.Messages))
	for i, m := range r.Messages {
		msgs[i] = Message{Role: m.Role, Content: redact.Text(m.Content, s.redact).Text}
	}
	r.Messages = msgs

	var failures []string
	for _, t := range targets {
		p, err := s.provider(ctx, org, t.Provider)
		if err != nil {
			failures = append(failures, t.Provider+": "+err.Error())
			continue
		}
		if st.LocalOnly && !p.Local {
			failures = append(failures, t.Provider+": skipped, the organization sends text only to local providers")
			continue
		}
		call := r
		call.Model = t.Model
		res, err := p.Complete(ctx, s.hc, call)
		if err == nil && !res.CostReported {
			res.Cost = (float64(res.InputTokens)*t.PriceIn + float64(res.OutputTokens)*t.PriceOut) / 1e6
		}
		s.account(org, task, t, res, err)
		if err == nil {
			return res, nil
		}
		failures = append(failures, err.Error())
	}
	return Response{}, fmt.Errorf("%w: %s", ErrAllFailed, strings.Join(failures, "; "))
}

// account writes a call to the usage log; a failure to log only warns.
func (s *Service) account(org, task string, t Target, res Response, callErr error) {
	msg := ""
	if callErr != nil {
		msg = callErr.Error()
		if len(msg) > 500 {
			msg = msg[:500]
		}
	}
	_, err := s.db.ExecContext(tenant.Org(context.Background(), org), `INSERT INTO llm_usage(org, task, provider, model, input_tokens, output_tokens, cost, ok, error, at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		org, task, t.Provider, t.Model, res.InputTokens, res.OutputTokens, res.Cost, callErr == nil, msg, s.now().Unix())
	if err != nil {
		s.log.Warn("could not record model usage", "org", org, "err", err)
	}
}

// monthStart is the first instant of the current month, in UTC.
func (s *Service) monthStart() time.Time {
	n := s.now().UTC()
	return time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// MonthCost is what the organization's calls cost this month.
func (s *Service) MonthCost(ctx context.Context, org string) (float64, error) {
	ctx = tenant.Org(ctx, org)
	var c float64
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(cost), 0) FROM llm_usage WHERE org = $1 AND at >= $2`,
		org, s.monthStart().Unix()).Scan(&c)
	return c, err
}

// UsageRow sums the calls of one model in one task.
type UsageRow struct {
	Task         string  `json:"task"`
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	Calls        int     `json:"calls"`
	Failures     int     `json:"failures"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	Cost         float64 `json:"cost"`
	LastError    string  `json:"last_error,omitempty"`
}

// Usage sums this month's calls by task and model.
func (s *Service) Usage(ctx context.Context, org string) ([]UsageRow, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT task, provider, model, count(*), count(*) FILTER (WHERE NOT ok),
			coalesce(sum(input_tokens), 0), coalesce(sum(output_tokens), 0), coalesce(sum(cost), 0),
			coalesce((array_agg(error ORDER BY id DESC) FILTER (WHERE NOT ok))[1], '')
		FROM llm_usage WHERE org = $1 AND at >= $2 GROUP BY task, provider, model ORDER BY task, provider, model`,
		org, s.monthStart().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageRow{}
	for rows.Next() {
		var u UsageRow
		if err := rows.Scan(&u.Task, &u.Provider, &u.Model, &u.Calls, &u.Failures, &u.InputTokens, &u.OutputTokens, &u.Cost, &u.LastError); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// For returns the embedder an organization's memory uses: the model it
// chose, or the server's default. It implements memory.Embedders. Under
// a local-only policy a cloud embedder is not used.
func (s *Service) For(org string) embed.Embedder {
	s.mu.Lock()
	c, ok := s.cache[org]
	s.mu.Unlock()
	if ok && s.now().Sub(c.at) < cacheTTL {
		return c.emb
	}
	emb := s.embedderFor(org)
	s.mu.Lock()
	s.cache[org] = cached{emb: emb, at: s.now()}
	s.mu.Unlock()
	return emb
}

func (s *Service) embedderFor(org string) embed.Embedder {
	ctx := context.Background()
	st, err := s.Settings(ctx, org)
	if err != nil {
		s.log.Warn("could not read the organization's model settings", "org", org, "err", err)
		return nil
	}
	if st.EmbedProvider == "" {
		if st.LocalOnly && !s.defaultLocal {
			return nil
		}
		return s.defaultEmbed
	}
	p, err := s.provider(ctx, org, st.EmbedProvider)
	if err != nil {
		s.log.Warn("the organization's embeddings provider is not usable", "org", org, "err", err)
		return nil
	}
	if st.LocalOnly && !p.Local {
		return nil
	}
	emb, err := embed.New(embed.Config{BaseURL: p.BaseURL, Model: st.EmbedModel, APIKey: p.Key, Dimensions: st.EmbedDimensions}, s.hc)
	if err != nil {
		s.log.Warn("the organization's embeddings are not usable", "org", org, "err", err)
		return nil
	}
	return emb
}

func (s *Service) forget(org string) {
	s.mu.Lock()
	delete(s.cache, org)
	s.mu.Unlock()
}

// WeekCost is what one task cost in one ISO week.
type WeekCost struct {
	Week  string  `json:"week"` // 2026-W49
	Task  string  `json:"task"`
	Calls int     `json:"calls"`
	Cost  float64 `json:"cost"`
}

// WeeklyCost sums the calls of the last weeks by ISO week (in loc) and
// task, newest week first.
func (s *Service) WeeklyCost(ctx context.Context, org string, weeks int, loc *time.Location) ([]WeekCost, error) {
	ctx = tenant.Org(ctx, org)
	if loc == nil {
		loc = time.UTC
	}
	since := time.Now().In(loc).AddDate(0, 0, -7*weeks)
	rows, err := s.db.QueryContext(ctx, `SELECT to_char(to_timestamp(at) AT TIME ZONE $3, 'IYYY-"W"IW') AS week, task, count(*), coalesce(sum(cost), 0)
		FROM llm_usage WHERE org = $1 AND at >= $2 GROUP BY week, task ORDER BY week DESC, task`, org, since.Unix(), loc.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WeekCost
	for rows.Next() {
		var w WeekCost
		if err := rows.Scan(&w.Week, &w.Task, &w.Calls, &w.Cost); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
