// Package server wires organizations, identity and the MCP endpoint.
package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/skills"
)

// Version is set at build time.
var Version = "dev"

// Org is the runtime state of one organization.
type Org struct {
	Slug      string
	Catalog   *skills.Catalog
	Proposals *proposals.Service
}

// Hub serves every organization in the config.
type Hub struct {
	Orgs      map[string]*Org
	Directory *identity.Directory
	Audit     *audit.Log
	Logger    *slog.Logger
}

// New opens skills repositories and builds the runtime from a config.
func New(cfg *config.Config, logger *slog.Logger) (*Hub, error) {
	log, err := audit.Open(filepath.Join(cfg.DataDir, "audit.log"))
	if err != nil {
		return nil, err
	}
	h := &Hub{
		Orgs:      map[string]*Org{},
		Directory: identity.NewDirectory(cfg.Principals()),
		Audit:     log,
		Logger:    logger,
	}
	for _, o := range cfg.Orgs {
		repo, err := gitrepo.Open(o.SkillsRepo)
		if err != nil {
			return nil, fmt.Errorf("org %s: %w", o.Slug, err)
		}
		cat := skills.NewCatalog(o.Slug, o.SkillsRepo, cfg.CatalogTTL)
		if err := cat.Reload(); err != nil {
			return nil, fmt.Errorf("org %s: %w", o.Slug, err)
		}
		for _, p := range cat.Problems() {
			logger.Warn("skill not loaded", "org", o.Slug, "problem", p)
		}
		h.Orgs[o.Slug] = &Org{
			Slug:    o.Slug,
			Catalog: cat,
			Proposals: &proposals.Service{
				Org: o.Slug, Repo: repo, Catalog: cat, Audit: log,
				Dir:            filepath.Join(cfg.DataDir, "orgs", o.Slug, "proposals"),
				AutoPublishLow: o.AutoPublish(),
			},
		}
	}
	return h, nil
}

// Handler returns the HTTP routes: /mcp (authenticated) and /healthz.
func (h *Hub) Handler() http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		p, ok := identity.FromTokenInfo(auth.TokenInfoFromContext(r.Context()))
		if !ok {
			return nil
		}
		org, ok := h.Orgs[p.Org]
		if !ok {
			return nil
		}
		return h.newMCPServer(org, p)
	}, nil)

	mux := http.NewServeMux()
	mux.Handle("/mcp", auth.RequireBearerToken(h.Directory.Verify, nil)(mcpHandler))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, "ok")
	})
	return mux
}
