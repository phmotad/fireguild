package skills

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Layer kinds, from the most general to the most specific.
const (
	KindOrg     = "org"
	KindTeam    = "team"
	KindProject = "project"
	KindUser    = "user"
)

// Layer says who a skill belongs to: the whole organization, a team, a project or a person.
type Layer struct {
	Kind string // org, team, project or user
	Name string // team or project slug, or user id; empty for org
}

// OrgLayer is the organization-wide layer.
var OrgLayer = Layer{Kind: KindOrg}

// String renders the layer as "org", "team:<slug>" or "user:<id>".
func (l Layer) String() string {
	if l.Kind == KindOrg {
		return KindOrg
	}
	return l.Kind + ":" + l.Name
}

// Dir is the layer's directory inside the skills repository.
func (l Layer) Dir() string {
	switch l.Kind {
	case KindTeam:
		return "teams/" + l.Name
	case KindProject:
		return "projects/" + l.Name
	case KindUser:
		return "users/" + l.Name
	default:
		return "org"
	}
}

// URISegment is the layer's part of a skill:// URI.
func (l Layer) URISegment() string {
	if l.Kind == KindOrg {
		return KindOrg
	}
	return l.Kind + "/" + l.Name
}

// rank orders layers for resolution: a higher rank wins unless the lower one is required.
func (l Layer) rank() int {
	switch l.Kind {
	case KindUser:
		return 3
	case KindProject:
		return 2
	case KindTeam:
		return 1
	default:
		return 0
	}
}

// ParseLayer parses "org", "team:<slug>", "project:<slug>" or "user:<id>".
func ParseLayer(s string) (Layer, error) {
	if s == KindOrg {
		return OrgLayer, nil
	}
	kind, name, ok := strings.Cut(s, ":")
	if !ok || (kind != KindTeam && kind != KindProject && kind != KindUser) {
		return Layer{}, fmt.Errorf("invalid layer %q: use org, team:<slug>, project:<slug> or user:<id>", s)
	}
	if err := validateSlug(name); err != nil {
		return Layer{}, fmt.Errorf("invalid layer %q: %w", s, err)
	}
	return Layer{Kind: kind, Name: name}, nil
}

func validateSlug(s string) error {
	if s == "" || len(s) > 64 {
		return fmt.Errorf("%q must have 1-64 characters", s)
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') || s == "." || s == ".." {
			return fmt.Errorf("%q may only contain lowercase letters, digits, '-', '_' and '.'", s)
		}
	}
	return nil
}

// ValidateSlug checks an org, team or user identifier.
func ValidateSlug(s string) error { return validateSlug(s) }

func utf8Valid(b []byte) bool { return utf8.Valid(b) }
