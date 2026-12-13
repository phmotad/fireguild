// Package config loads the FireGuild instance configuration. Organizations,
// members, projects and tokens live in the database and are managed with
// the CLI (and later the panel), not in this file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/phmotad/fireguild/internal/codemode"
	"github.com/phmotad/fireguild/internal/forge"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
)

// Config is the instance configuration.
type Config struct {
	// Listen is the HTTP address, for example ":8080".
	Listen string `yaml:"listen"`
	// DataDir holds the skills repositories, proposals and the audit log.
	DataDir string `yaml:"data_dir"`
	// DatabaseURL is the Postgres connection URL, for example
	// postgres://fireguild:secret@db:5432/fireguild. Also settable with
	// FIREGUILD_DATABASE_URL, which keeps the password out of the file.
	DatabaseURL string `yaml:"database_url"`
	// CatalogTTL is how often skills are re-read from disk (default 5s).
	CatalogTTL time.Duration `yaml:"catalog_ttl"`
	// PublicURL is the address people and agents use, for example
	// https://guild.example.com. It is the OAuth issuer, and the MCP
	// endpoint is PublicURL + "/mcp". Default http://localhost:<port>.
	PublicURL string `yaml:"public_url"`
	// DynamicClientRegistration lets clients register themselves (RFC 7591).
	// Default true; clients with a metadata document never need it.
	DynamicClientRegistration *bool `yaml:"dynamic_client_registration"`
	// TrustProxy uses X-Forwarded-For for the client address. Set it only
	// when a reverse proxy is in front (the deploy/ compose does).
	TrustProxy bool `yaml:"trust_proxy"`
	// Remotes maps an organization to the hosted repository its skills
	// live in. With a remote, every proposal is a pull request there.
	Remotes map[string]forge.Config `yaml:"remotes"`
	// Memory configures embeddings, redaction and search.
	Memory memory.Config `yaml:"memory"`
	// LLM lists model providers the server offers to every organization
	// and the default model of each task. Organizations add their own in
	// the panel.
	LLM llm.Config `yaml:"llm"`
	// CodeMode lets agents run code against their connector tools
	// (docs/spec/04). Off unless enabled.
	CodeMode CodeMode `yaml:"code_mode"`
	// Metrics serves /metrics in the Prometheus format (D18). Off unless
	// enabled; it then needs FIREGUILD_METRICS_TOKEN, which scrapers send
	// as a bearer token.
	Metrics Metrics `yaml:"metrics"`
	// Egress lists internal destinations the hub may reach on behalf of
	// organizations (docs/security.md). Also FIREGUILD_EGRESS_ALLOW.
	Egress Egress `yaml:"egress"`
}

// Egress configures which non-public addresses connectors, model
// providers, embeddings and git provider APIs may use. Public addresses are
// always allowed; the hosts of the llm: and memory.embeddings addresses in
// this file are allowed too.
type Egress struct {
	// Allow takes addresses (10.0.0.5), ranges (10.0.0.0/8) and host names
	// (ollama).
	Allow []string `yaml:"allow"`
}

// Metrics configures /metrics.
type Metrics struct {
	Enabled bool `yaml:"enabled"`
}

// MetricsTokenEnv holds the token /metrics asks for.
const MetricsTokenEnv = "FIREGUILD_METRICS_TOKEN"

// CodeMode configures code_run.
type CodeMode struct {
	Enabled bool            `yaml:"enabled"`
	Limits  codemode.Limits `yaml:"limits"`
}

// DCR reports whether dynamic client registration is on.
func (c *Config) DCR() bool {
	return c.DynamicClientRegistration == nil || *c.DynamicClientRegistration
}

// Default returns the configuration used when no file exists.
func Default(base string) *Config {
	c := &Config{}
	c.fill(base)
	return c
}

// Load reads a config file. A missing file yields the defaults, with paths
// relative to the file's directory.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Default(filepath.Dir(path)), nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(os.ExpandEnv(string(b))))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && err.Error() != "EOF" {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.fill(filepath.Dir(path))
	return &c, nil
}

func (c *Config) fill(base string) {
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if !filepath.IsAbs(c.DataDir) {
		c.DataDir = filepath.Join(base, c.DataDir)
	}
	if c.DatabaseURL == "" {
		c.DatabaseURL = os.Getenv("FIREGUILD_DATABASE_URL")
	}
	if c.CatalogTTL == 0 {
		c.CatalogTTL = 5 * time.Second
	}
	if c.PublicURL == "" {
		c.PublicURL = os.Getenv("FIREGUILD_PUBLIC_URL")
	}
	if v := os.Getenv("FIREGUILD_CODE_MODE"); v == "true" || v == "1" {
		c.CodeMode.Enabled = true
	}
	if v := os.Getenv("FIREGUILD_METRICS"); v == "true" || v == "1" {
		c.Metrics.Enabled = true
	}
	if v := os.Getenv("FIREGUILD_TRUST_PROXY"); v == "true" || v == "1" {
		c.TrustProxy = true
	}
	if c.PublicURL == "" {
		port := "8080"
		if _, p, ok := strings.Cut(c.Listen, ":"); ok && p != "" {
			port = p
		}
		c.PublicURL = "http://localhost:" + port
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	for org, r := range c.Remotes {
		if r.SyncInterval == 0 {
			r.SyncInterval = 2 * time.Minute
		}
		c.Remotes[org] = r
	}
}

// SkillsRepo is where an org's skills repository lives.
func (c *Config) SkillsRepo(org string) string {
	return filepath.Join(c.DataDir, "orgs", org, "skills")
}

// ProposalsDir is where an org's proposal records live.
func (c *Config) ProposalsDir(org string) string {
	return filepath.Join(c.DataDir, "orgs", org, "proposals")
}
