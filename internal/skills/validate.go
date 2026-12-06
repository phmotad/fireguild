package skills

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Risk levels for publishing a skill change.
const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"
)

// Draft is a proposed skill: its files, keyed by slash-separated relative path.
type Draft struct {
	Name  string
	Layer Layer
	Files map[string][]byte
	Front Frontmatter
}

// ValidateDraft checks paths, limits, frontmatter and secrets.
func ValidateDraft(name string, layer Layer, files map[string][]byte) (*Draft, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("a skill needs at least SKILL.md")
	}
	if len(files) > MaxFiles {
		return nil, fmt.Errorf("%d files, the limit is %d", len(files), MaxFiles)
	}
	var total int
	for p, b := range files {
		if err := validRelPath(p); err != nil {
			return nil, err
		}
		total += len(b)
		if found := ScanSecrets(b); len(found) > 0 {
			return nil, fmt.Errorf("%s looks like it contains a secret (%s); remove it before proposing", p, strings.Join(found, ", "))
		}
	}
	if total > MaxBytes {
		return nil, fmt.Errorf("%d bytes, the limit is %d", total, MaxBytes)
	}
	md, ok := files[SkillFile]
	if !ok {
		return nil, errors.New("a skill needs SKILL.md at its root")
	}
	fm, _, err := ParseSkillMD(md)
	if err != nil {
		return nil, err
	}
	if fm.Name != name {
		return nil, fmt.Errorf("frontmatter name %q does not match the skill name %q", fm.Name, name)
	}
	return &Draft{Name: name, Layer: layer, Files: files, Front: fm}, nil
}

func validRelPath(p string) error {
	if p == "" || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || path.Clean(p) != p ||
		p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, ":") {
		return fmt.Errorf("invalid file path %q: use a relative path with forward slashes", p)
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Errorf("invalid file path %q: hidden files are not allowed", p)
		}
	}
	return nil
}

// Risk assesses a draft. existing is the current skill in the same layer, if any.
//
//   - high: org layer, required, scripts, allowed-tools, or any change touching a
//     name that is required at org level
//   - medium: team layer
//   - low: user layer without scripts or allowed-tools
func Risk(d *Draft, requiredAtOrg bool) string {
	hasScripts := false
	for p := range d.Files {
		if strings.HasPrefix(p, "scripts/") {
			hasScripts = true
		}
	}
	switch {
	case d.Layer.Kind == KindOrg, d.Front.Required, hasScripts, d.Front.AllowedTools != nil, requiredAtOrg:
		return RiskHigh
	case d.Layer.Kind == KindTeam:
		return RiskMedium
	default:
		return RiskLow
	}
}

var secretPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"private key", regexp.MustCompile(`-----BEGIN (RSA |EC |OPENSSH |DSA |PGP )?PRIVATE KEY-----`)},
	{"AWS access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36}\b|\bgithub_pat_[A-Za-z0-9_]{60,}\b`)},
	{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`)},
	{"API key", regexp.MustCompile(`\bsk-(ant-)?[A-Za-z0-9_-]{32,}\b`)},
	{"Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"Azure DevOps or generic token assignment", regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key)\s*[:=]\s*["']?[A-Za-z0-9/+_=-]{24,}`)},
}

// ScanSecrets returns the kinds of secret that b seems to contain.
func ScanSecrets(b []byte) []string {
	var found []string
	for _, p := range secretPatterns {
		if p.re.Match(b) {
			found = append(found, p.name)
		}
	}
	return found
}
