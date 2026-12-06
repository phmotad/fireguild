package store

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/phmotad/fireguild/internal/identity"
)

// migrations upgrade the schema; index i brings the database to version i+1.
var migrations = []string{
	schema,
	`
ALTER TABLE users  ADD COLUMN password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE tokens ADD COLUMN kind      TEXT NOT NULL DEFAULT 'pat';
ALTER TABLE tokens ADD COLUMN client_id TEXT NOT NULL DEFAULT '';
ALTER TABLE tokens ADD COLUMN family    TEXT NOT NULL DEFAULT '';
ALTER TABLE tokens ADD COLUMN resource  TEXT NOT NULL DEFAULT '';
CREATE INDEX tokens_family ON tokens(family);
CREATE TABLE oauth_clients (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL DEFAULT '',
	redirect_uris TEXT NOT NULL,
	created_at    INTEGER NOT NULL
);
CREATE TABLE oauth_codes (
	hash         TEXT PRIMARY KEY,
	client_id    TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	challenge    TEXT NOT NULL,
	user_id      TEXT NOT NULL,
	org          TEXT NOT NULL,
	scopes       TEXT NOT NULL,
	project      TEXT NOT NULL DEFAULT '',
	resource     TEXT NOT NULL,
	expires_at   INTEGER NOT NULL,
	used         INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE web_sessions (
	hash       TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	csrf       TEXT NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE invites (
	hash       TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL,
	used_at    INTEGER
);
`,
}

func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func randomToken(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// ---- Passwords and invites ----

// MinPasswordLength is enforced when a password is set.
const MinPasswordLength = 12

// ErrBadLogin is returned for any failed login, without saying why.
var ErrBadLogin = errors.New("wrong user or password")

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("fireguild-dummy-password"), bcrypt.DefaultCost)

// SetPassword sets a person's password.
func (s *Store) SetPassword(user, password string) error {
	if len(password) < MinPasswordLength {
		return fmt.Errorf("the password needs at least %d characters", MinPasswordLength)
	}
	u, err := s.GetUser(user)
	if err != nil {
		return err
	}
	if u.Kind != identity.KindPerson {
		return errors.New("service accounts do not log in; issue them a token")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE users SET password_hash=? WHERE id=?`, string(h), user)
	return err
}

// CheckPassword authenticates a person by id or e-mail.
func (s *Store) CheckPassword(login, password string) (User, error) {
	login = strings.TrimSpace(login)
	var id, hash string
	var disabled bool
	err := s.db.QueryRow(`SELECT id,password_hash,disabled FROM users WHERE kind='person' AND (id=? OR (email<>'' AND lower(email)=lower(?)))`, login, login).
		Scan(&id, &hash, &disabled)
	if err != nil || hash == "" {
		// Spend the same time as a real check, so timing does not reveal accounts.
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return User{}, ErrBadLogin
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || disabled {
		return User{}, ErrBadLogin
	}
	return s.GetUser(id)
}

// CreateInvite returns a one-time code that lets a person set their password.
func (s *Store) CreateInvite(user string, ttl time.Duration) (string, error) {
	u, err := s.GetUser(user)
	if err != nil {
		return "", err
	}
	if u.Kind != identity.KindPerson {
		return "", errors.New("service accounts do not log in; issue them a token")
	}
	code := randomToken("")
	_, err = s.db.Exec(`INSERT INTO invites(hash,user_id,expires_at) VALUES(?,?,?)`, identity.HashToken(code), user, s.now().Add(ttl).Unix())
	return code, err
}

// InviteUser returns the account an unused, unexpired invite is for.
func (s *Store) InviteUser(code string) (string, error) {
	var user string
	err := s.db.QueryRow(`SELECT user_id FROM invites WHERE hash=? AND used_at IS NULL AND expires_at>?`,
		identity.HashToken(code), s.now().Unix()).Scan(&user)
	if err != nil {
		return "", errors.New("this link is invalid, used or expired; ask an admin for a new one")
	}
	return user, nil
}

// UseInvite sets the password and burns the invite.
func (s *Store) UseInvite(code, password string) (string, error) {
	user, err := s.InviteUser(code)
	if err != nil {
		return "", err
	}
	if err := s.SetPassword(user, password); err != nil {
		return "", err
	}
	_, err = s.db.Exec(`UPDATE invites SET used_at=? WHERE hash=?`, s.now().Unix(), identity.HashToken(code))
	return user, err
}

// ---- Browser sessions ----

// WebSession is a logged-in browser.
type WebSession struct {
	UserID string
	CSRF   string
}

// CreateWebSession logs a browser in and returns the cookie value.
func (s *Store) CreateWebSession(user string, ttl time.Duration) (string, error) {
	cookie, csrf := randomToken(""), randomToken("")
	_, err := s.db.Exec(`INSERT INTO web_sessions(hash,user_id,csrf,expires_at) VALUES(?,?,?,?)`,
		identity.HashToken(cookie), user, csrf, s.now().Add(ttl).Unix())
	return cookie, err
}

// WebSession resolves a cookie; disabled accounts have no session.
func (s *Store) WebSession(cookie string) (WebSession, error) {
	var ws WebSession
	var disabled bool
	err := s.db.QueryRow(`SELECT w.user_id,w.csrf,u.disabled FROM web_sessions w JOIN users u ON u.id=w.user_id
		WHERE w.hash=? AND w.expires_at>?`, identity.HashToken(cookie), s.now().Unix()).Scan(&ws.UserID, &ws.CSRF, &disabled)
	if err != nil || disabled {
		return WebSession{}, notFound("session", "")
	}
	return ws, nil
}

// DeleteWebSession logs a browser out.
func (s *Store) DeleteWebSession(cookie string) error {
	_, err := s.db.Exec(`DELETE FROM web_sessions WHERE hash=?`, identity.HashToken(cookie))
	return err
}

// UserOrgs lists the orgs an account belongs to, with its role.
func (s *Store) UserOrgs(user string) ([]Member, error) {
	rows, err := s.db.Query(`SELECT org,role FROM members WHERE user_id=? ORDER BY org`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		m := Member{UserID: user}
		if err := rows.Scan(&m.Org, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- OAuth clients ----

// Client is a dynamically registered OAuth client.
type Client struct {
	ID           string    `json:"client_id"`
	Name         string    `json:"client_name,omitempty"`
	RedirectURIs []string  `json:"redirect_uris"`
	CreatedAt    time.Time `json:"-"`
}

// RegisterClient stores a public client (RFC 7591).
func (s *Store) RegisterClient(name string, redirectURIs []string) (Client, error) {
	c := Client{ID: randomToken("fgc_")[:28], Name: name, RedirectURIs: redirectURIs, CreatedAt: s.now().UTC().Truncate(time.Second)}
	b, _ := json.Marshal(redirectURIs)
	_, err := s.db.Exec(`INSERT INTO oauth_clients(id,name,redirect_uris,created_at) VALUES(?,?,?,?)`, c.ID, c.Name, string(b), c.CreatedAt.Unix())
	return c, err
}

// GetClient loads a registered client.
func (s *Store) GetClient(id string) (Client, error) {
	c := Client{ID: id}
	var uris string
	var created int64
	err := s.db.QueryRow(`SELECT name,redirect_uris,created_at FROM oauth_clients WHERE id=?`, id).Scan(&c.Name, &uris, &created)
	if err != nil {
		return Client{}, exists(err, "client", id)
	}
	c.CreatedAt = time.Unix(created, 0).UTC()
	return c, json.Unmarshal([]byte(uris), &c.RedirectURIs)
}

// ---- Authorization codes ----

// Grant is what an authorization code or a token stands for.
type AuthGrant struct {
	ClientID    string
	RedirectURI string
	Challenge   string // PKCE S256 challenge
	UserID      string
	Org         string
	Scopes      []string
	Project     string
	Resource    string
}

// CreateCode stores a single-use authorization code.
func (s *Store) CreateCode(g AuthGrant, ttl time.Duration) (string, error) {
	if err := s.checkGrant(g.Org, g.UserID, g.Scopes, g.Project); err != nil {
		return "", err
	}
	code := randomToken("")
	_, err := s.db.Exec(`INSERT INTO oauth_codes(hash,client_id,redirect_uri,challenge,user_id,org,scopes,project,resource,expires_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, identity.HashToken(code), g.ClientID, g.RedirectURI, g.Challenge, g.UserID, g.Org,
		strings.Join(g.Scopes, " "), g.Project, g.Resource, s.now().Add(ttl).Unix())
	return code, err
}

// ErrInvalidGrant is the OAuth invalid_grant error.
var ErrInvalidGrant = errors.New("invalid_grant")

// ConsumeCode returns the grant behind a code exactly once. A code that is
// presented again revokes every token issued from it (OAuth 2.1 §4.1.3).
func (s *Store) ConsumeCode(code string) (AuthGrant, error) {
	hash := identity.HashToken(code)
	tx, err := s.db.Begin()
	if err != nil {
		return AuthGrant{}, err
	}
	defer tx.Rollback()
	var g AuthGrant
	var scopes string
	var exp int64
	var used bool
	err = tx.QueryRow(`SELECT client_id,redirect_uri,challenge,user_id,org,scopes,project,resource,expires_at,used FROM oauth_codes WHERE hash=?`, hash).
		Scan(&g.ClientID, &g.RedirectURI, &g.Challenge, &g.UserID, &g.Org, &scopes, &g.Project, &g.Resource, &exp, &used)
	if err != nil {
		return AuthGrant{}, ErrInvalidGrant
	}
	if used {
		_, _ = tx.Exec(`UPDATE tokens SET revoked_at=? WHERE family=? AND revoked_at IS NULL`, s.now().Unix(), "code:"+hash)
		_ = tx.Commit()
		return AuthGrant{}, ErrInvalidGrant
	}
	if s.now().Unix() > exp {
		return AuthGrant{}, ErrInvalidGrant
	}
	if _, err := tx.Exec(`UPDATE oauth_codes SET used=1 WHERE hash=?`, hash); err != nil {
		return AuthGrant{}, err
	}
	g.Scopes = strings.Fields(scopes)
	return g, tx.Commit()
}

// CodeFamily names the token family created from a code, so a replayed code
// can revoke what it produced.
func CodeFamily(code string) string { return "code:" + identity.HashToken(code) }

// ---- OAuth tokens ----

// TokenPair is what the token endpoint returns.
type TokenPair struct {
	Access, Refresh string
	AccessTTL       time.Duration
	Scopes          []string
}

// Lifetimes of OAuth tokens.
const (
	AccessTTL  = time.Hour
	RefreshTTL = 30 * 24 * time.Hour
)

// IssueTokens creates an access token and a refresh token for a grant.
func (s *Store) IssueTokens(g AuthGrant, family string) (TokenPair, error) {
	if err := s.checkGrant(g.Org, g.UserID, g.Scopes, g.Project); err != nil {
		return TokenPair{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return TokenPair{}, err
	}
	defer tx.Rollback()
	now := s.now().UTC()
	insert := func(kind string, ttl time.Duration) (string, error) {
		plain := randomToken("fg_")
		hash := identity.HashToken(plain)
		_, err := tx.Exec(`INSERT INTO tokens(id,hash,org,user_id,name,scopes,project,expires_at,created_at,kind,client_id,family,resource)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, "tok_"+hash[:12], hash, g.Org, g.UserID, "oauth", strings.Join(g.Scopes, " "),
			g.Project, now.Add(ttl).Unix(), now.Unix(), kind, g.ClientID, family, g.Resource)
		return plain, err
	}
	access, err := insert(KindAccess, AccessTTL)
	if err != nil {
		return TokenPair{}, err
	}
	refresh, err := insert(KindRefresh, RefreshTTL)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{Access: access, Refresh: refresh, AccessTTL: AccessTTL, Scopes: g.Scopes}, tx.Commit()
}

// Refresh rotates a refresh token. Presenting a refresh token that was
// already rotated or revoked revokes its whole family: someone else has it.
func (s *Store) Refresh(refresh, clientID, resource string) (TokenPair, error) {
	t, err := scanToken(s.db.QueryRow(`SELECT `+tokenCols+` FROM tokens WHERE hash=? AND kind='refresh'`, identity.HashToken(refresh)))
	if err != nil {
		return TokenPair{}, ErrInvalidGrant
	}
	if subtle.ConstantTimeCompare([]byte(t.ClientID), []byte(clientID)) != 1 {
		return TokenPair{}, ErrInvalidGrant
	}
	if !t.RevokedAt.IsZero() {
		_ = s.revokeFamily(t.Family)
		return TokenPair{}, ErrInvalidGrant
	}
	if s.now().After(t.ExpiresAt) || (resource != "" && resource != t.Resource) {
		return TokenPair{}, ErrInvalidGrant
	}
	if _, err := s.db.Exec(`UPDATE tokens SET revoked_at=? WHERE id=?`, s.now().Unix(), t.ID); err != nil {
		return TokenPair{}, err
	}
	return s.IssueTokens(AuthGrant{ClientID: t.ClientID, UserID: t.UserID, Org: t.Org, Scopes: t.Scopes, Project: t.Project, Resource: t.Resource}, t.Family)
}

func (s *Store) revokeFamily(family string) error {
	if family == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE tokens SET revoked_at=? WHERE family=? AND revoked_at IS NULL`, s.now().Unix(), family)
	return err
}

// RevokeByValue revokes a token given in clear text (RFC 7009). Revoking a
// refresh token ends its whole family. Unknown tokens are ignored.
func (s *Store) RevokeByValue(token string) error {
	t, err := scanToken(s.db.QueryRow(`SELECT `+tokenCols+` FROM tokens WHERE hash=?`, identity.HashToken(token)))
	if err != nil {
		return nil
	}
	if t.Kind == KindRefresh {
		return s.revokeFamily(t.Family)
	}
	_, err = s.db.Exec(`UPDATE tokens SET revoked_at=? WHERE id=? AND revoked_at IS NULL`, s.now().Unix(), t.ID)
	return err
}
