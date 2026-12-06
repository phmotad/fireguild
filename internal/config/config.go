// Package config loads the FireGuild configuration file.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/skills"
)

// Config is the whole server configuration.
type Config struct {
	// Listen is the HTTP address, for example ":8080".
	Listen string `yaml:"listen"`
	// DataDir holds skills repositories, proposals and the audit log.
	DataDir string `yaml:"data_dir"`
	// CatalogTTL is how often skills are re-read from disk (default 5s).
	CatalogTTL time.Duration `yaml:"catalog_ttl"`
	Orgs       []Org         `yaml:"orgs"`
}

// Org is one organization (tenant).
type Org struct {
	Slug string `yaml:"slug"`
	Name string `yaml:"name"`
	// SkillsRepo defaults to <data_dir>/orgs/<slug>/skills.
	SkillsRepo string `yaml:"skills_repo"`
	// AutoPublishLowRisk publishes low-risk proposals without review (default true).
	AutoPublishLowRisk *bool    `yaml:"auto_publish_low_risk"`
	Teams              []Team   `yaml:"teams"`
	Members            []Member `yaml:"members"`
}

// Team groups members; owners approve the team's proposals.
type Team struct {
	Slug   string   `yaml:"slug"`
	Name   string   `yaml:"name"`
	Owners []string `yaml:"owners"`
}

// Member is a person with access to the organization.
type Member struct {
	ID    string   `yaml:"id"`
	Name  string   `yaml:"name"`
	Role  string   `yaml:"role"`
	Teams []string `yaml:"teams"`
	// TokenSHA256 is the hex SHA-256 of the member's token (fireguild token new).
	TokenSHA256 string `yaml:"token_sha256"`
}

// Load reads and validates a config file.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(os.ExpandEnv(string(b))))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	if !filepath.IsAbs(c.DataDir) {
		c.DataDir = filepath.Join(filepath.Dir(path), c.DataDir)
	}
	if c.CatalogTTL == 0 {
		c.CatalogTTL = 5 * time.Second
	}
	for i := range c.Orgs {
		o := &c.Orgs[i]
		if o.SkillsRepo == "" {
			o.SkillsRepo = filepath.Join(c.DataDir, "orgs", o.Slug, "skills")
		} else if !filepath.IsAbs(o.SkillsRepo) {
			o.SkillsRepo = filepath.Join(filepath.Dir(path), o.SkillsRepo)
		}
	}
	return &c, c.validate()
}

func (c *Config) validate() error {
	if len(c.Orgs) == 0 {
		return errors.New("config needs at least one org")
	}
	orgs := map[string]bool{}
	hashes := map[string]string{}
	for _, o := range c.Orgs {
		if err := skills.ValidateSlug(o.Slug); err != nil {
			return fmt.Errorf("org slug: %w", err)
		}
		if orgs[o.Slug] {
			return fmt.Errorf("org %s is listed twice", o.Slug)
		}
		orgs[o.Slug] = true
		teams := map[string]bool{}
		for _, t := range o.Teams {
			if err := skills.ValidateSlug(t.Slug); err != nil {
				return fmt.Errorf("org %s team slug: %w", o.Slug, err)
			}
			teams[t.Slug] = true
		}
		members := map[string]bool{}
		for _, m := range o.Members {
			if err := skills.ValidateSlug(m.ID); err != nil {
				return fmt.Errorf("org %s member id: %w", o.Slug, err)
			}
			if members[m.ID] {
				return fmt.Errorf("org %s: member %s is listed twice", o.Slug, m.ID)
			}
			members[m.ID] = true
			if m.Role != identity.RoleOrgOwner && m.Role != identity.RoleMember {
				return fmt.Errorf("org %s member %s: role must be %s or %s", o.Slug, m.ID, identity.RoleOrgOwner, identity.RoleMember)
			}
			for _, t := range m.Teams {
				if !teams[t] {
					return fmt.Errorf("org %s member %s: unknown team %s", o.Slug, m.ID, t)
				}
			}
			h := strings.ToLower(m.TokenSHA256)
			if len(h) != 64 {
				return fmt.Errorf("org %s member %s: token_sha256 must be 64 hex characters (fireguild token new)", o.Slug, m.ID)
			}
			if other, dup := hashes[h]; dup {
				return fmt.Errorf("org %s member %s: token already used by %s", o.Slug, m.ID, other)
			}
			hashes[h] = o.Slug + "/" + m.ID
		}
		for _, t := range o.Teams {
			for _, owner := range t.Owners {
				if !members[owner] {
					return fmt.Errorf("org %s team %s: owner %s is not a member", o.Slug, t.Slug, owner)
				}
			}
		}
	}
	return nil
}

// Principals maps token hashes to principals.
func (c *Config) Principals() map[string]identity.Principal {
	out := map[string]identity.Principal{}
	for _, o := range c.Orgs {
		owns := map[string][]string{}
		for _, t := range o.Teams {
			for _, owner := range t.Owners {
				owns[owner] = append(owns[owner], t.Slug)
			}
		}
		for _, m := range o.Members {
			out[strings.ToLower(m.TokenSHA256)] = identity.Principal{
				Org: o.Slug, UserID: m.ID, Name: m.Name, Role: m.Role,
				Teams: m.Teams, Owns: owns[m.ID],
			}
		}
	}
	return out
}

// AutoPublish reports the effective auto-publish policy.
func (o Org) AutoPublish() bool { return o.AutoPublishLowRisk == nil || *o.AutoPublishLowRisk }
