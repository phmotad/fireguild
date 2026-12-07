package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Viewer is who is asking: it decides which team, project and user layers
// are visible. Project is the session's current project, if any.
type Viewer struct {
	UserID  string
	Teams   []string
	Project string
}

func (v Viewer) sees(l Layer) bool {
	switch l.Kind {
	case KindOrg:
		return true
	case KindTeam:
		for _, t := range v.Teams {
			if t == l.Name {
				return true
			}
		}
		return false
	case KindProject:
		return v.Project != "" && l.Name == v.Project
	case KindUser:
		return l.Name == v.UserID
	}
	return false
}

// Resolved is a skill in a viewer's effective set.
type Resolved struct {
	*Skill
	// Shadows lists less specific layers this skill overrides.
	Shadows []string
	// Blocked lists more specific layers whose override was ignored
	// because this skill is required.
	Blocked []string
}

// Catalog is the set of skills in one organization's skills repository.
type Catalog struct {
	org  string
	root string
	ttl  time.Duration

	mu       sync.RWMutex
	skills   []*Skill
	problems []string
	loadedAt time.Time
}

// NewCatalog creates a catalog for the repository at root. It reloads from
// disk at most once per ttl; Invalidate forces the next read to reload.
func NewCatalog(org, root string, ttl time.Duration) *Catalog {
	return &Catalog{org: org, root: root, ttl: ttl}
}

// Org returns the organization slug.
func (c *Catalog) Org() string { return c.org }

// Invalidate makes the next read reload from disk.
func (c *Catalog) Invalidate() {
	c.mu.Lock()
	c.loadedAt = time.Time{}
	c.mu.Unlock()
}

// Problems returns skills that failed to load in the last reload.
func (c *Catalog) Problems() []string {
	c.snapshot()
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.problems...)
}

// Reload reads the whole repository again.
func (c *Catalog) Reload() error {
	var loaded []*Skill
	var problems []string

	add := func(layer Layer, dir string) {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			problems = append(problems, err.Error())
			return
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			s, err := LoadSkill(filepath.Join(dir, e.Name()), layer)
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			loaded = append(loaded, s)
		}
	}

	add(OrgLayer, filepath.Join(c.root, "org"))
	for _, kind := range []string{KindTeam, KindProject, KindUser} {
		parent := filepath.Join(c.root, kind+"s")
		groups, err := os.ReadDir(parent)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, g := range groups {
			if !g.IsDir() || strings.HasPrefix(g.Name(), ".") {
				continue
			}
			if err := validateSlug(g.Name()); err != nil {
				problems = append(problems, fmt.Sprintf("%s/%s: %v", kind+"s", g.Name(), err))
				continue
			}
			add(Layer{Kind: kind, Name: g.Name()}, filepath.Join(parent, g.Name()))
		}
	}

	c.mu.Lock()
	c.skills, c.problems, c.loadedAt = loaded, problems, time.Now()
	c.mu.Unlock()
	return nil
}

func (c *Catalog) snapshot() []*Skill {
	c.mu.RLock()
	fresh := !c.loadedAt.IsZero() && time.Since(c.loadedAt) < c.ttl
	skills := c.skills
	c.mu.RUnlock()
	if fresh {
		return skills
	}
	if err := c.Reload(); err != nil {
		return skills
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.skills
}

// Visible returns every skill the viewer may read, including shadowed ones.
func (c *Catalog) Visible(v Viewer) []*Skill {
	var out []*Skill
	for _, s := range c.snapshot() {
		if v.sees(s.Layer) {
			out = append(out, s)
		}
	}
	return out
}

// Effective resolves skills by name: user beats project beats team beats org, except that a
// required org skill can never be overridden. Among teams, the alphabetically
// first team wins, so the result is deterministic.
func (c *Catalog) Effective(v Viewer) []Resolved {
	byName := map[string][]*Skill{}
	for _, s := range c.Visible(v) {
		byName[s.Name] = append(byName[s.Name], s)
	}
	out := make([]Resolved, 0, len(byName))
	for _, group := range byName {
		sort.Slice(group, func(i, j int) bool {
			if group[i].Layer.rank() != group[j].Layer.rank() {
				return group[i].Layer.rank() > group[j].Layer.rank()
			}
			return group[i].Layer.Name < group[j].Layer.Name
		})
		winner := group[0]
		for _, s := range group {
			if s.Layer.Kind == KindOrg && s.Front.Required {
				winner = s
			}
		}
		r := Resolved{Skill: winner}
		for _, s := range group {
			if s == winner {
				continue
			}
			if s.Layer.rank() < winner.Layer.rank() {
				r.Shadows = append(r.Shadows, s.Layer.String())
			} else {
				r.Blocked = append(r.Blocked, s.Layer.String())
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// URI returns the skill:// URI of a file in a skill.
func (c *Catalog) URI(s *Skill, rel string) string {
	return fmt.Sprintf("skill://%s/%s/%s/%s", c.org, s.Layer.URISegment(), s.Name, rel)
}

// Lookup finds a visible skill and file by URI.
func (c *Catalog) Lookup(v Viewer, uri string) (*Skill, string, error) {
	rest, ok := strings.CutPrefix(uri, "skill://"+c.org+"/")
	if !ok {
		return nil, "", fmt.Errorf("unknown skill URI %q", uri)
	}
	parts := strings.Split(rest, "/")
	var layer Layer
	switch {
	case len(parts) >= 3 && parts[0] == KindOrg:
		layer, parts = OrgLayer, parts[1:]
	case len(parts) >= 4 && (parts[0] == KindTeam || parts[0] == KindProject || parts[0] == KindUser):
		layer, parts = Layer{Kind: parts[0], Name: parts[1]}, parts[2:]
	default:
		return nil, "", fmt.Errorf("unknown skill URI %q", uri)
	}
	name, rel := parts[0], strings.Join(parts[1:], "/")
	if rel != path.Clean(rel) || strings.HasPrefix(rel, "../") {
		return nil, "", fmt.Errorf("unknown skill URI %q", uri)
	}
	if !v.sees(layer) {
		return nil, "", fmt.Errorf("unknown skill URI %q", uri)
	}
	for _, s := range c.Visible(v) {
		if s.Layer == layer && s.Name == name {
			if _, ok := s.File(rel); ok {
				return s, rel, nil
			}
		}
	}
	return nil, "", fmt.Errorf("unknown skill URI %q", uri)
}

// Find returns the skill with this name in exactly this layer, if any.
func (c *Catalog) Find(layer Layer, name string) *Skill {
	for _, s := range c.snapshot() {
		if s.Layer == layer && s.Name == name {
			return s
		}
	}
	return nil
}

// RequiredOrgSkill reports whether an org skill with this name is required.
func (c *Catalog) RequiredOrgSkill(name string) bool {
	s := c.Find(OrgLayer, name)
	return s != nil && s.Front.Required
}

// All returns every loaded skill, in every layer. Callers filter what a
// person may see.
func (c *Catalog) All() []*Skill { return c.snapshot() }
