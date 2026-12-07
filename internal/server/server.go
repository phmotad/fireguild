// Package server wires the registry, organizations and the MCP endpoint.
package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/oauth"
	"github.com/phmotad/fireguild/internal/panel"
	"github.com/phmotad/fireguild/internal/proposals"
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
	Store  *store.Store
	Audit  *audit.Log
	Logger *slog.Logger

	mu   sync.Mutex
	orgs map[string]*Org
}

// New opens the registry and the audit log.
func New(cfg *config.Config, logger *slog.Logger) (*Hub, error) {
	st, err := store.Open(cfg.Database)
	if err != nil {
		return nil, err
	}
	log, err := audit.Open(filepath.Join(cfg.DataDir, "audit.log"))
	if err != nil {
		st.Close()
		return nil, err
	}
	st.Resource = cfg.PublicURL + "/mcp"
	return &Hub{Config: cfg, Store: st, Audit: log, Logger: logger, orgs: map[string]*Org{}}, nil
}

// Close releases the database.
func (h *Hub) Close() error { return h.Store.Close() }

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
	h.orgs[slug] = o
	return o, nil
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
func (h *Hub) Handler() http.Handler {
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
		return h.newMCPServer(org, p)
	}, nil)

	as := &oauth.Server{
		Store: h.Store, Audit: h.Audit, Issuer: h.Config.PublicURL, Resource: h.Config.PublicURL + "/mcp",
		DynamicRegistration: h.Config.DCR(), TrustProxyHeaders: h.Config.TrustProxy,
	}
	mux := http.NewServeMux()
	as.Register(mux)
	pn := &panel.Panel{Store: h.Store, Audit: h.Audit, PublicURL: h.Config.PublicURL,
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
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, "ok")
	})
	return mux
}
