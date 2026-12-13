// Package server wires the registry, organizations and the MCP endpoint.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/codemode"
	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/consolidate"
	"github.com/phmotad/fireguild/internal/curate"
	"github.com/phmotad/fireguild/internal/egress"
	"github.com/phmotad/fireguild/internal/embed"
	"github.com/phmotad/fireguild/internal/forge"
	"github.com/phmotad/fireguild/internal/gitevents"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/oauth"
	"github.com/phmotad/fireguild/internal/panel"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/secret"
	"github.com/phmotad/fireguild/internal/sessions"
	"github.com/phmotad/fireguild/internal/skills"
	"github.com/phmotad/fireguild/internal/store"
)

// Version is set at build time.
var Version = "dev"

// Headers a client sends to choose the session's project. The setup command
// writes them from the folder's git remote.
const (
	HeaderProject = "Fireguild-Project"
	HeaderRepo    = "Fireguild-Repo"
)

// Org is the runtime state of one organization.
type Org struct {
	Slug      string
	Catalog   *skills.Catalog
	Proposals *proposals.Service
}

// Hub serves every organization in the registry.
type Hub struct {
	Config *config.Config
	// metricsToken is what /metrics asks scrapers for.
	metricsToken string
	Store        *store.Store
	Audit        *audit.Log
	Logger       *slog.Logger
	Memory       *memory.Service
	// LLM holds each organization's model providers and runs their tasks.
	LLM *llm.Service
	// Git turns merged pull requests into memory.
	Git *gitevents.Service
	// Consolidation proposes knowledge from each day's notes and episodes.
	Consolidation *consolidate.Service
	// Curation reviews the knowledge each week.
	Curation *curate.Service
	// Connect is the gateway's registry of connectors.
	Connect *connect.Service
	// Cards are the projects' own cards (docs/spec/07).
	Cards *cards.Service
	// Sessions shows agent sessions to the team.
	Sessions *sessions.Service
	// Code runs Code Mode's code; nil when Code Mode is off.
	Code *codemode.Runner

	mu   sync.Mutex
	orgs map[string]*Org

	// ctx ends the background sync of remotes on Close.
	ctx  context.Context
	stop context.CancelFunc
}

// New opens the registry and the audit log.
func New(cfg *config.Config, logger *slog.Logger) (*Hub, error) {
	metricsToken := strings.TrimSpace(os.Getenv(metricsTokenEnv))
	if cfg.Metrics.Enabled && len(metricsToken) < 16 {
		return nil, fmt.Errorf("metrics are on: set %s to a random token of at least 16 characters, which scrapers send as a bearer token", metricsTokenEnv)
	}
	st, err := store.Open(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	queues.Store(st)
	log, err := audit.Open(filepath.Join(cfg.DataDir, "audit.log"))
	if err != nil {
		st.Close()
		return nil, err
	}
	st.Resource = cfg.PublicURL + "/mcp"
	out, err := egressPolicy(cfg)
	if err != nil {
		st.Close()
		return nil, err
	}
	emb, err := embed.New(cfg.Memory.Embeddings, out.Client(0))
	if err != nil {
		st.Close()
		return nil, err
	}
	mem, err := memory.New(st.DB(), cfg.Memory, emb, logger)
	if err != nil {
		st.Close()
		return nil, err
	}
	mem.DDL = st.DDL
	logger.Info(st.RowSecurity())
	box, err := secret.FromEnv()
	if err != nil {
		st.Close()
		return nil, err
	}
	redactOpts := redact.Default
	if cfg.Memory.Redact != nil {
		redactOpts = *cfg.Memory.Redact
	}
	models, err := llm.New(st.DB(), cfg.LLM, llm.Options{Box: box, DefaultEmbed: emb, DefaultLocal: cfg.Memory.Embeddings.Local,
		Redact: redactOpts, Log: logger, HTTP: out.Client(0)})
	if err != nil {
		st.Close()
		return nil, err
	}
	mem.SetEmbedders(models)
	cardSvc := cards.New(st.DB(), redactOpts)
	git := gitevents.New(st.DB(), gitevents.Options{Box: box, Memory: mem, LLM: models, Redact: redactOpts, Log: logger, HTTP: out.Client(30 * time.Second),
		Project: func(org, repo string) (string, error) {
			p, err := st.ProjectByRepo(org, repo)
			if errors.Is(err, store.ErrNotFound) {
				return "", nil
			}
			return p, err
		},
		OnPR: func(ctx context.Context, org string, pr gitevents.MergedPR) error {
			actor := pr.Author
			if pr.State == gitevents.StateMerged && pr.MergedBy != "" {
				actor = pr.MergedBy
			}
			linked, err := cardSvc.LinkPR(ctx, org, cards.PullRequest{Provider: pr.Provider, Key: pr.Key(), Repo: pr.Repo, Number: pr.Number,
				Title: pr.Title, Body: pr.Body, URL: pr.URL, Branch: pr.Source, State: pr.State, Actor: actor})
			if len(linked) > 0 {
				logger.Info("pull request linked to cards", "org", org, "pr", pr.Key(), "state", pr.State, "cards", linked)
			}
			return err
		}})
	hour := 3
	if cfg.Memory.ConsolidationHour != nil {
		hour = *cfg.Memory.ConsolidationHour
	}
	cons := consolidate.New(st.DB(), consolidate.Options{Memory: mem, LLM: models, Principal: st.Principal, Hour: hour, Log: logger})
	weekday, on, _ := memory.Weekday(cfg.Memory.CurationWeekday) // memory.New checked it
	cur := curate.New(st.DB(), curate.Options{Memory: mem, LLM: models, Weekday: weekday, Hour: max(hour, 0), Off: !on, Log: logger})
	ctx, stop := context.WithCancel(context.Background())
	connect.Version = Version
	conn := connect.New(st.DB(), connect.Options{Box: box, Log: logger, PublicURL: cfg.PublicURL, HTTP: out.Client(0), Egress: out})
	var code *codemode.Runner
	if cfg.CodeMode.Enabled {
		code = &codemode.Runner{Limits: cfg.CodeMode.Limits}
	}
	return &Hub{Config: cfg, metricsToken: metricsToken, Store: st, Audit: log, Logger: logger, Memory: mem, LLM: models, Git: git, Consolidation: cons, Curation: cur,
		Connect: conn, Cards: cardSvc, Sessions: sessions.New(st.DB()), Code: code, orgs: map[string]*Org{}, ctx: ctx, stop: stop}, nil
}

// egressPolicy is what the hub may reach for organizations: public
// addresses, the operator's egress.allow and FIREGUILD_EGRESS_ALLOW, and
// the hosts of the model and embedding servers this file configures.
func egressPolicy(cfg *config.Config) (egress.Policy, error) {
	p, err := egress.FromEnv(cfg.Egress.Allow...)
	if err != nil {
		return egress.Policy{}, err
	}
	urls := []string{cfg.Memory.Embeddings.BaseURL}
	for _, pc := range cfg.LLM.Providers {
		base := pc.BaseURL
		if ps, ok := llm.PresetByName(pc.Preset); ok && base == "" {
			base = ps.BaseURL
		}
		urls = append(urls, base)
	}
	return p.WithURLs(urls...), nil
}

// backfillEvery is how often chunks without vectors are embedded.
const backfillEvery = time.Minute

// StartBackground starts the work a running server does besides answering
// requests: embedding memory written while the embeddings API was down, or
// before the model changed; summarizing merged pull requests from git
// webhooks; proposing knowledge from yesterday's notes and episodes;
// curating the knowledge each week;
// summarizing sessions whose agent never said
// they ended; pruning old hook events. Remote sync starts with each
// organization.
func (h *Hub) StartBackground() {
	go h.Git.Run(h.ctx)
	go h.Consolidation.Loop(h.ctx)
	go h.Curation.Loop(h.ctx)
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			h.sweepSessions()
			select {
			case <-h.ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	// Organizations may choose their own embedding model, so the backfill
	// runs even without a server default.
	go func() {
		t := time.NewTicker(backfillEvery)
		defer t.Stop()
		for {
			ctx, cancel := context.WithTimeout(h.ctx, 5*time.Minute)
			n, err := h.Memory.Backfill(ctx, 5000)
			cancel()
			if err != nil && h.ctx.Err() == nil {
				h.Logger.Warn("memory embeddings backfill failed; retrying later", "embedded", n, "err", err)
			} else if n > 0 {
				h.Logger.Info("memory embeddings backfilled", "chunks", n)
			}
			select {
			case <-h.ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// Close stops background work and releases the database.
func (h *Hub) Close() error {
	h.stop()
	h.Connect.Close()
	return h.Store.Close()
}

// Org returns the runtime of an organization, opening its skills repository
// on first use. Organizations created after start-up are picked up here.
func (h *Hub) Org(slug string) (*Org, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if o, ok := h.orgs[slug]; ok {
		return o, nil
	}
	if _, err := h.Store.GetOrg(slug); err != nil {
		return nil, err
	}
	dir := h.Config.SkillsRepo(slug)
	repo, err := gitrepo.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("org %s: %w", slug, err)
	}
	cat := skills.NewCatalog(slug, dir, h.Config.CatalogTTL)
	if err := cat.Reload(); err != nil {
		return nil, fmt.Errorf("org %s: %w", slug, err)
	}
	for _, p := range cat.Problems() {
		h.Logger.Warn("skill not loaded", "org", slug, "problem", p)
	}
	o := &Org{
		Slug:    slug,
		Catalog: cat,
		Proposals: &proposals.Service{
			Org: slug, Repo: repo, Catalog: cat, Audit: h.Audit, Dir: h.Config.ProposalsDir(slug),
			AutoPublishLow: func() bool {
				org, err := h.Store.GetOrg(slug)
				return err == nil && org.AutoPublishLow
			},
		},
	}
	if rc, ok := h.Config.Remotes[slug]; ok {
		if err := h.attachRemote(o, repo, rc); err != nil {
			return nil, fmt.Errorf("org %s: remote %s: %w", slug, rc.URL, err)
		}
	}
	h.orgs[slug] = o
	return o, nil
}

// attachRemote connects an org's skills repository to its forge and starts
// syncing it. A network failure is logged and retried by the sync; only a
// history conflict keeps the org closed, because serving it would let the
// local and remote skills drift apart.
func (h *Hub) attachRemote(o *Org, repo *gitrepo.Repo, rc forge.Config) error {
	f, err := forge.New(rc, os.Getenv(rc.TokenEnv), nil)
	if err != nil {
		return err
	}
	repo.SetAuth(f.GitAuth())
	if repo.RemoteURL() != rc.URL {
		msg, err := repo.Attach(rc.URL, false)
		if err != nil {
			if strings.Contains(err.Error(), "diverged") {
				return fmt.Errorf("%w (run: fireguild remote attach -org %s -adopt)", err, o.Slug)
			}
			h.Logger.Warn("remote not reachable yet; will retry", "org", o.Slug, "err", err)
		} else {
			h.Logger.Info("remote attached", "org", o.Slug, "result", msg)
		}
	}
	o.Proposals.Forge = f
	o.Proposals.PanelURL = h.Config.PublicURL
	go h.syncLoop(o, rc.SyncInterval)
	return nil
}

func (h *Hub) syncLoop(o *Org, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		h.syncOnce(o)
		select {
		case <-h.ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (h *Hub) syncOnce(o *Org) {
	ctx, cancel := context.WithTimeout(h.ctx, time.Minute)
	defer cancel()
	settled, err := o.Proposals.Sync(ctx)
	if err != nil && h.ctx.Err() == nil {
		h.Logger.Warn("remote sync failed", "org", o.Slug, "err", err)
	}
	for _, p := range settled {
		h.Logger.Info("proposal settled on the forge", "org", o.Slug, "proposal", p.ID, "status", p.Status)
	}
}

// errNoProject is returned when a session asks for a project it cannot use.
var errNoProject = errors.New("no access to this project")

// sessionProject picks the project for a session: the token's pin, else the
// Fireguild-Project header or ?project=, else the project of Fireguild-Repo.
func (h *Hub) sessionProject(p identity.Principal, r *http.Request) (string, error) {
	want := r.Header.Get(HeaderProject)
	if want == "" {
		want = r.URL.Query().Get("project")
	}
	if want == "" {
		if repo := r.Header.Get(HeaderRepo); repo != "" {
			if slug, err := h.Store.ProjectByRepo(p.Org, repo); err == nil {
				want = slug
			}
		}
	}
	if p.PinnedProject != "" {
		if want != "" && want != p.PinnedProject {
			return "", errNoProject
		}
		want = p.PinnedProject
	}
	if want != "" && p.ProjectRole(want) == "" {
		return "", errNoProject
	}
	return want, nil
}

// Handler returns the HTTP routes: /mcp (authenticated) and /healthz.
func (h *Hub) Handler() http.Handler { return measured(h.Routes()) }

// Routes is the hub's mux, without the request metrics.
func (h *Hub) Routes() *http.ServeMux {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		p, ok := identity.FromTokenInfo(auth.TokenInfoFromContext(r.Context()))
		if !ok {
			return nil
		}
		project, err := h.sessionProject(p, r)
		if err != nil {
			return nil
		}
		p.Project = project
		org, err := h.Org(p.Org)
		if err != nil {
			h.Logger.Error("org unavailable", "org", p.Org, "err", err)
			return nil
		}
		profile := r.Header.Get(HeaderProfile)
		if profile == "" {
			profile = r.URL.Query().Get("profile")
		}
		return h.newMCPServer(org, p, profile)
	}, nil)

	as := &oauth.Server{
		Store: h.Store, Audit: h.Audit, Issuer: h.Config.PublicURL, Resource: h.Config.PublicURL + "/mcp",
		DynamicRegistration: h.Config.DCR(), TrustProxyHeaders: h.Config.TrustProxy,
	}
	mux := http.NewServeMux()
	as.Register(mux)
	pn := &panel.Panel{Store: h.Store, Audit: h.Audit, PublicURL: h.Config.PublicURL, Memory: h.Memory, LLM: h.LLM, Git: h.Git, Consolidation: h.Consolidation, Curation: h.Curation, Connect: h.Connect, Cards: h.Cards, Sessions: h.Sessions, CodeMode: h.Code != nil, EvalPrincipal: h.EvalPrincipal,
		Org: func(slug string) (panel.Runtime, error) {
			o, err := h.Org(slug)
			if err != nil {
				return panel.Runtime{}, err
			}
			return panel.Runtime{Catalog: o.Catalog, Proposals: o.Proposals}, nil
		}}
	pn.Register(mux)
	mux.Handle("/mcp", auth.RequireBearerToken(identity.Verifier(h.Store), &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: as.ResourceMetadataURL(),
	})(mcpHandler))
	mux.Handle("POST /hooks/{client}", auth.RequireBearerToken(identity.Verifier(h.Store), &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: as.ResourceMetadataURL(),
	})(http.HandlerFunc(h.hooks)))
	mux.HandleFunc("POST /webhooks/{org}/{provider}", h.webhook)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /readyz", h.ready)
	if h.Config.Metrics.Enabled {
		mux.HandleFunc("GET /metrics", h.serveMetrics)
	}
	return mux
}

// EvalPrincipal returns the eyes a reference case searches with: the
// person's current access in the org, with memory read only.
func (h *Hub) EvalPrincipal(org string) func(user string) (identity.Principal, error) {
	return func(user string) (identity.Principal, error) {
		p, err := h.Store.Principal(org, user)
		if err != nil {
			return p, err
		}
		p.Scopes = []string{identity.ScopeMemoryRead}
		return p, nil
	}
}

// sweepSessions summarizes abandoned sessions and prunes old events.
func (h *Hub) sweepSessions() {
	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Minute)
	defer cancel()
	stale, err := h.Memory.StaleSessions(ctx, staleSessionIdle)
	if err != nil {
		if h.ctx.Err() == nil {
			h.Logger.Warn("listing stale sessions failed", "err", err)
		}
		return
	}
	for _, st := range stale {
		p, err := h.Store.Principal(st.Org, st.UserID)
		if err == nil {
			p.Scopes = []string{identity.ScopeMemoryWrite}
			_, err = h.Memory.SummarizeSession(ctx, p, st.SessionID)
		}
		if err != nil {
			h.Logger.Warn("session not summarized; skipping it", "org", st.Org, "user", st.UserID, "session", st.SessionID, "err", err)
			if err := h.Memory.SkipSession(ctx, st); err != nil {
				h.Logger.Warn("could not skip session", "err", err)
			}
		}
	}
	retention := h.Config.Memory.EventsRetention
	if retention <= 0 {
		retention = memory.EventRetention
	}
	if n, err := h.Memory.PruneEvents(ctx, retention); err != nil {
		h.Logger.Warn("pruning hook events failed", "err", err)
	} else if n > 0 {
		h.Logger.Info("pruned old hook events", "deleted", n)
	}
}
