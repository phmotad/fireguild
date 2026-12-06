// Package identity maps bearer tokens to principals.
//
// v0.1 slice 1 uses static tokens whose SHA-256 is listed in the config file.
// OAuth 2.1 replaces this in the next slice; the TokenVerifier contract stays.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

// Roles.
const (
	RoleOrgOwner = "org_owner"
	RoleMember   = "member"
)

// Scopes.
const (
	ScopeSkillsRead    = "skills:read"
	ScopeSkillsPropose = "skills:propose"
	ScopeAdmin         = "admin"
)

// Principal is an authenticated person in one organization.
type Principal struct {
	Org    string   `json:"org"`
	UserID string   `json:"user"`
	Name   string   `json:"name"`
	Role   string   `json:"role"`
	Teams  []string `json:"teams"`
	// Owns lists the teams this person owns (may approve team proposals).
	Owns []string `json:"owns,omitempty"`
}

// Scopes returns the scopes granted to the principal's role.
func (p Principal) Scopes() []string {
	s := []string{ScopeSkillsRead, ScopeSkillsPropose}
	if p.Role == RoleOrgOwner {
		s = append(s, ScopeAdmin)
	}
	return s
}

// InTeam reports whether the principal belongs to team.
func (p Principal) InTeam(team string) bool {
	for _, t := range p.Teams {
		if t == team {
			return true
		}
	}
	return false
}

// Directory resolves token hashes to principals.
type Directory struct {
	byHash map[string]Principal
}

// NewDirectory builds a directory from token hashes.
func NewDirectory(byHash map[string]Principal) *Directory {
	return &Directory{byHash: byHash}
}

// HashToken returns the hex SHA-256 of a token, as stored in the config.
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

const principalKey = "fireguild.principal"

// Verify implements auth.TokenVerifier.
func (d *Directory) Verify(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	p, ok := d.byHash[HashToken(token)]
	if !ok {
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{
		Scopes:     p.Scopes(),
		Expiration: time.Now().Add(time.Hour),
		UserID:     p.Org + "/" + p.UserID,
		Extra:      map[string]any{principalKey: p},
	}, nil
}

// FromTokenInfo extracts the principal set by Verify.
func FromTokenInfo(ti *auth.TokenInfo) (Principal, bool) {
	if ti == nil {
		return Principal{}, false
	}
	p, ok := ti.Extra[principalKey].(Principal)
	return p, ok
}
