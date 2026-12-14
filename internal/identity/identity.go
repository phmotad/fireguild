// Package identity defines who is calling and what they may do: roles,
// scopes and the effective access of a principal in one organization.
// The model is described in docs/spec/11-projects-and-permissions.md.
//
// Tokens are opaque bearer tokens stored as SHA-256 hashes. OAuth 2.1 will
// issue tokens with the same scopes; the TokenVerifier contract stays.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/phmotad/fireguild/internal/skills"
)

// Organization roles.
const (
	RoleOwner  = "owner"
	RoleAdmin  = "admin"
	RoleMember = "member"
	RoleGuest  = "guest"
)

// Team roles.
const (
	TeamMaintainer = "maintainer"
	TeamMember     = "member"
)

// Project roles, from the weakest to the strongest.
const (
	ProjectReader      = "reader"
	ProjectContributor = "contributor"
	ProjectMaintainer  = "maintainer"
)

// Project visibility.
const (
	VisibilityInternal = "internal" // every member gets the project's default role
	VisibilityPrivate  = "private"  // only grants
)

// Account kinds.
const (
	KindPerson  = "person"
	KindService = "service"
)

// Token scopes.
const (
	ScopeSkillsRead    = "skills:read"
	ScopeSkillsPropose = "skills:propose"
	ScopeSkillsReview  = "skills:review"
	ScopeAdmin         = "admin"
	ScopeMemoryRead    = "memory:read"
	ScopeMemoryWrite   = "memory:write"
	// ScopeConnectors calls the tools of the connectors granted to the person.
	ScopeConnectors = "connectors:use"
	// ScopeCardsRead lists and reads the cards of the person's projects;
	// ScopeCardsWrite creates and changes them, as their project role allows.
	ScopeCardsRead  = "cards:read"
	ScopeCardsWrite = "cards:write"
)

// AllScopes lists every valid scope.
var AllScopes = []string{ScopeSkillsRead, ScopeSkillsPropose, ScopeSkillsReview, ScopeMemoryRead, ScopeMemoryWrite, ScopeConnectors, ScopeCardsRead, ScopeCardsWrite, ScopeAdmin}

// DefaultScopes is what a personal token gets unless more is asked for.
var DefaultScopes = []string{ScopeSkillsRead, ScopeSkillsPropose, ScopeMemoryRead, ScopeMemoryWrite, ScopeConnectors, ScopeCardsRead, ScopeCardsWrite}

// ValidOrgRole reports whether r is an organization role.
func ValidOrgRole(r string) bool {
	return r == RoleOwner || r == RoleAdmin || r == RoleMember || r == RoleGuest
}

// ValidTeamRole reports whether r is a team role.
func ValidTeamRole(r string) bool { return r == TeamMaintainer || r == TeamMember }

// ValidProjectRole reports whether r is a project role.
func ValidProjectRole(r string) bool { return ProjectRank(r) > 0 }

// ValidScope reports whether s is a known scope.
func ValidScope(s string) bool { return slices.Contains(AllScopes, s) }

// ProjectRank orders project roles; 0 means no access.
func ProjectRank(r string) int {
	switch r {
	case ProjectReader:
		return 1
	case ProjectContributor:
		return 2
	case ProjectMaintainer:
		return 3
	}
	return 0
}

// MaxProjectRole returns the stronger of two project roles.
func MaxProjectRole(a, b string) string {
	if ProjectRank(b) > ProjectRank(a) {
		return b
	}
	return a
}

// Principal is an authenticated account acting in one organization through
// one token. All fields are computed when the token is resolved.
type Principal struct {
	Org        string            `json:"org"`
	UserID     string            `json:"user"`
	Name       string            `json:"name,omitempty"`
	Kind       string            `json:"kind"`
	OrgRole    string            `json:"role"`
	Superadmin bool              `json:"superadmin,omitempty"`
	Teams      map[string]string `json:"teams,omitempty"`    // team -> team role
	Projects   map[string]string `json:"projects,omitempty"` // project -> effective role
	Scopes     []string          `json:"scopes"`
	TokenID    string            `json:"token_id,omitempty"`
	// PinnedProject restricts the token to one project.
	PinnedProject string    `json:"pinned_project,omitempty"`
	Expires       time.Time `json:"expires,omitzero"`
	// Project is the current session's project; set by the server.
	Project string `json:"project,omitempty"`
}

// HasScope reports whether the token carries scope.
func (p Principal) HasScope(scope string) bool { return slices.Contains(p.Scopes, scope) }

// IsOrgAdmin reports whether the principal is an owner or admin of the org.
func (p Principal) IsOrgAdmin() bool { return p.OrgRole == RoleOwner || p.OrgRole == RoleAdmin }

// InTeam reports whether the principal belongs to team.
func (p Principal) InTeam(team string) bool { _, ok := p.Teams[team]; return ok }

// TeamNames returns the principal's teams, sorted.
func (p Principal) TeamNames() []string {
	out := make([]string, 0, len(p.Teams))
	for t := range p.Teams {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// ProjectRole returns the principal's effective role in a project ("" if none).
func (p Principal) ProjectRole(project string) string { return p.Projects[project] }

// Viewer is what the skills catalog needs to resolve layers.
func (p Principal) Viewer() skills.Viewer {
	return skills.Viewer{UserID: p.UserID, Teams: p.TeamNames(), Project: p.Project}
}

// ReviewerID identifies the principal in proposal decisions.
func (p Principal) ReviewerID() string { return p.UserID }

// ErrForbidden is returned when a principal may not do something.
var ErrForbidden = errors.New("forbidden")

func forbidden(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrForbidden, fmt.Sprintf(format, args...))
}

// CanPropose checks whether the principal may propose a skill in layer.
func (p Principal) CanPropose(layer skills.Layer) error {
	if !p.HasScope(ScopeSkillsPropose) {
		return forbidden("this token lacks the %s scope", ScopeSkillsPropose)
	}
	switch layer.Kind {
	case skills.KindUser:
		if layer.Name != p.UserID {
			return forbidden("you can only propose in your own layer user:%s", p.UserID)
		}
	case skills.KindTeam:
		if !p.InTeam(layer.Name) && !p.IsOrgAdmin() {
			return forbidden("you are not a member of team %s", layer.Name)
		}
	case skills.KindProject:
		if ProjectRank(p.ProjectRole(layer.Name)) < ProjectRank(ProjectContributor) {
			return forbidden("you need the contributor role in project %s", layer.Name)
		}
	case skills.KindOrg:
		if p.OrgRole == RoleGuest {
			return forbidden("guests cannot propose organization skills")
		}
	}
	return nil
}

// CanReview applies the review policy: org and high-risk proposals need an
// org admin, team proposals a team maintainer, project proposals a project
// maintainer, personal proposals an org admin. Authors are not set apart:
// whoever may review a layer may approve their own proposal to it.
func (p Principal) CanReview(layer skills.Layer, risk string) bool {
	if !p.HasScope(ScopeSkillsReview) {
		return false
	}
	if p.IsOrgAdmin() {
		return true
	}
	if risk == skills.RiskHigh {
		return false
	}
	switch layer.Kind {
	case skills.KindTeam:
		return p.Teams[layer.Name] == TeamMaintainer
	case skills.KindProject:
		return p.ProjectRole(layer.Name) == ProjectMaintainer
	}
	return false
}

// HashToken returns the hex SHA-256 of a token, as stored.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewToken returns a random token with a recognizable prefix.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "fg_" + base64.RawURLEncoding.EncodeToString(b), nil
}

// ErrUnknownToken is returned by a Resolver for missing, revoked or expired tokens.
var ErrUnknownToken = errors.New("unknown token")

// Resolver turns a token hash into a principal.
type Resolver interface {
	ResolveToken(ctx context.Context, hash string) (Principal, error)
}

const principalKey = "fireguild.principal"

// Verifier adapts a Resolver to the MCP SDK's auth.TokenVerifier.
func Verifier(r Resolver) auth.TokenVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		p, err := r.ResolveToken(ctx, HashToken(token))
		if errors.Is(err, ErrUnknownToken) {
			return nil, auth.ErrInvalidToken
		}
		if err != nil {
			return nil, err
		}
		exp := time.Now().Add(time.Hour)
		if !p.Expires.IsZero() && p.Expires.Before(exp) {
			exp = p.Expires
		}
		return &auth.TokenInfo{
			Scopes:     p.Scopes,
			Expiration: exp,
			UserID:     p.Org + "/" + p.UserID,
			Extra:      map[string]any{principalKey: p},
		}, nil
	}
}

// FromTokenInfo extracts the principal set by the verifier.
func FromTokenInfo(ti *auth.TokenInfo) (Principal, bool) {
	if ti == nil {
		return Principal{}, false
	}
	p, ok := ti.Extra[principalKey].(Principal)
	return p, ok
}

// Access holds the raw data needed to compute a principal's project roles.
// ProjectRoles is pure, so the rules are testable without a database.
type Access struct {
	OrgRole  string
	Teams    map[string]string
	Projects []ProjectAccess
}

// ProjectAccess is one project and the grants relevant to one account.
type ProjectAccess struct {
	Slug        string
	Visibility  string
	DefaultRole string
	UserGrant   string            // role granted to the account directly
	TeamGrants  map[string]string // team -> role granted to that team
}

// ProjectRoles applies the rules of spec 11: org owners and admins maintain
// every project; members get the default role of internal projects; grants
// to the account and to its teams raise the role; guests only get grants.
func (a Access) ProjectRoles() map[string]string {
	out := map[string]string{}
	admin := a.OrgRole == RoleOwner || a.OrgRole == RoleAdmin
	for _, pr := range a.Projects {
		role := ""
		if admin {
			role = ProjectMaintainer
		}
		if a.OrgRole == RoleMember && pr.Visibility == VisibilityInternal {
			role = MaxProjectRole(role, pr.DefaultRole)
		}
		role = MaxProjectRole(role, pr.UserGrant)
		for team, r := range pr.TeamGrants {
			if _, in := a.Teams[team]; in {
				role = MaxProjectRole(role, r)
			}
		}
		if role != "" {
			out[pr.Slug] = role
		}
	}
	return out
}
