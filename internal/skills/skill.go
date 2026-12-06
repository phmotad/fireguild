// Package skills loads Agent Skills (a directory with a SKILL.md file) from a
// layered skills repository and resolves the effective set for a viewer.
package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Limits from the MCP Skills extension: servers should not exceed these per skill.
const (
	MaxFiles = 512
	MaxBytes = 16 << 20
)

// SkillFile is the entry point of every skill.
const SkillFile = "SKILL.md"

var nameRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidateName checks a skill name against the Agent Skills naming rules.
func ValidateName(name string) error {
	if len(name) == 0 || len(name) > 64 || !nameRe.MatchString(name) {
		return fmt.Errorf("invalid skill name %q: use 1-64 lowercase letters, digits and single hyphens", name)
	}
	return nil
}

// Frontmatter holds the fields FireGuild understands. Unknown fields are kept in Extra.
type Frontmatter struct {
	Name         string         `yaml:"name" json:"name"`
	Description  string         `yaml:"description" json:"description"`
	Owner        string         `yaml:"owner,omitempty" json:"owner,omitempty"`
	Required     bool           `yaml:"required,omitempty" json:"required,omitempty"`
	Risk         string         `yaml:"risk,omitempty" json:"risk,omitempty"`
	Tags         []string       `yaml:"tags,omitempty" json:"tags,omitempty"`
	AllowedTools any            `yaml:"allowed-tools,omitempty" json:"allowed-tools,omitempty"`
	Extra        map[string]any `yaml:"-" json:"-"`
}

// File is one file of a skill, as listed in its manifest.
type File struct {
	Path   string `json:"path"`   // slash-separated, relative to the skill directory
	Digest string `json:"digest"` // "sha256:<hex>"
	Size   int64  `json:"size"`
}

// Skill is a loaded skill directory.
type Skill struct {
	Name  string
	Layer Layer
	Dir   string // absolute path on disk
	Front Frontmatter
	Body  string
	Files []File
}

// HasScripts reports whether the skill ships executable helpers.
func (s *Skill) HasScripts() bool {
	for _, f := range s.Files {
		if strings.HasPrefix(f.Path, "scripts/") {
			return true
		}
	}
	return false
}

// File returns the manifest entry for a relative path.
func (s *Skill) File(path string) (File, bool) {
	for _, f := range s.Files {
		if f.Path == path {
			return f, true
		}
	}
	return File{}, false
}

// ParseSkillMD splits a SKILL.md into frontmatter and body and validates the
// required fields.
func ParseSkillMD(data []byte) (Frontmatter, string, error) {
	var fm Frontmatter
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimPrefix(text, "\uFEFF")
	if !strings.HasPrefix(text, "---\n") {
		return fm, "", errors.New("SKILL.md must start with YAML frontmatter (---)")
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return fm, "", errors.New("SKILL.md frontmatter is not closed (---)")
	}
	head := rest[:end]
	body := strings.TrimPrefix(rest[end+len("\n---"):], "\n")

	if err := yaml.Unmarshal([]byte(head), &fm); err != nil {
		return fm, "", fmt.Errorf("invalid frontmatter: %w", err)
	}
	var all map[string]any
	if err := yaml.Unmarshal([]byte(head), &all); err == nil {
		for _, k := range []string{"name", "description", "owner", "required", "risk", "tags", "allowed-tools"} {
			delete(all, k)
		}
		if len(all) > 0 {
			fm.Extra = all
		}
	}
	if err := ValidateName(fm.Name); err != nil {
		return fm, "", err
	}
	if strings.TrimSpace(fm.Description) == "" {
		return fm, "", errors.New("frontmatter field description is required")
	}
	if len(fm.Description) > 1024 {
		return fm, "", errors.New("frontmatter field description must have at most 1024 characters")
	}
	switch fm.Risk {
	case "", "low", "medium", "high":
	default:
		return fm, "", fmt.Errorf("frontmatter field risk must be low, medium or high, not %q", fm.Risk)
	}
	return fm, body, nil
}

// Digest returns the manifest digest of raw bytes.
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// LoadSkill reads a skill directory. The directory name must match the
// frontmatter name.
func LoadSkill(dir string, layer Layer) (*Skill, error) {
	data, err := os.ReadFile(filepath.Join(dir, SkillFile))
	if err != nil {
		return nil, err
	}
	fm, body, err := ParseSkillMD(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	if base := filepath.Base(dir); base != fm.Name {
		return nil, fmt.Errorf("%s: directory name %q does not match skill name %q", dir, base, fm.Name)
	}
	s := &Skill{Name: fm.Name, Layer: layer, Dir: dir, Front: fm, Body: body}

	var total int64
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") && p != dir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		s.Files = append(s.Files, File{Path: filepath.ToSlash(rel), Digest: Digest(b), Size: int64(len(b))})
		total += int64(len(b))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(s.Files) > MaxFiles {
		return nil, fmt.Errorf("%s: %d files, the limit is %d", dir, len(s.Files), MaxFiles)
	}
	if total > MaxBytes {
		return nil, fmt.Errorf("%s: %d bytes, the limit is %d", dir, total, MaxBytes)
	}
	sort.Slice(s.Files, func(i, j int) bool { return s.Files[i].Path < s.Files[j].Path })
	return s, nil
}

// ReadFile returns the current bytes of a skill file and checks them against
// the manifest, so a file changed on disk after loading is never served as
// the old version.
func (s *Skill) ReadFile(rel string) ([]byte, File, error) {
	f, ok := s.File(rel)
	if !ok {
		return nil, File{}, fs.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, filepath.FromSlash(rel)))
	if err != nil {
		return nil, File{}, err
	}
	if Digest(b) != f.Digest || int64(len(b)) != f.Size {
		return nil, File{}, errors.New("file changed since the catalog was loaded; retry")
	}
	return b, f, nil
}

// IsText reports whether b looks like UTF-8 text.
func IsText(b []byte) bool {
	return !bytes.ContainsRune(b, 0) && utf8Valid(b)
}
