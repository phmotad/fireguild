package connect

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/phmotad/fireguild/internal/secret"
)

// Each person's own credential for a connector: an OAuth sign-in with the
// server's authorization server (AuthUser) or a key (AuthUserKey). The hub
// is the OAuth client; tokens are sealed and refreshed by the hub, and the
// agent never sees them (docs/spec/04).

// Paths the hub serves for the OAuth client side.
const (
	CallbackPath       = "/panel/connectors/callback"
	ClientMetadataPath = "/oauth/connector-client"
)

// Account kinds.
const (
	AccountOAuth = "oauth"
	AccountKey   = "key"
)

// stateTTL bounds a sign-in started and not finished.
const stateTTL = 10 * time.Minute

// ErrNoAccount: the person has not connected their account, or the server
// no longer accepts it.
var ErrNoAccount = errors.New("no account connected")

// NeedAccount tells a person where to connect their account.
type NeedAccount struct {
	Connector string
	URL       string
	Reason    string
}

func (e *NeedAccount) Error() string {
	msg := "connect your " + e.Connector + " account first"
	if e.Reason != "" {
		msg = e.Reason + "; connect your " + e.Connector + " account again"
	}
	return msg + ": " + e.URL
}

func (e *NeedAccount) Is(target error) bool { return target == ErrNoAccount }

func (s *Service) needAccount(c Connector, reason string) error {
	return &NeedAccount{Connector: c.Name(), URL: s.publicURL + "/panel/o/" + c.Org + "/connectors", Reason: reason}
}

// RedirectURL is where the authorization servers send people back.
func (s *Service) RedirectURL() string { return s.publicURL + CallbackPath }

// ClientMetadata is the hub's OAuth client metadata document, for
// authorization servers that accept a URL as client ID.
func (s *Service) ClientMetadata() []byte {
	b, _ := json.Marshal(map[string]any{
		"client_id": s.publicURL + ClientMetadataPath, "client_name": "FireGuild", "client_uri": s.publicURL,
		"redirect_uris": []string{s.RedirectURL()}, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": "none",
	})
	return b
}

// Account is a person's credential for a connector, without the secret.
type Account struct {
	User      string    `json:"user"`
	Kind      string    `json:"kind"`
	Hint      string    `json:"hint,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Accounts lists who connected their account to a connector.
func (s *Service) Accounts(ctx context.Context, org, slug string) ([]Account, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, kind, hint, expires_at, error, updated_at FROM connector_accounts
		WHERE org = $1 AND connector = $2 ORDER BY user_id`, org, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		var exp, at int64
		if err := rows.Scan(&a.User, &a.Kind, &a.Hint, &exp, &a.Error, &at); err != nil {
			return nil, err
		}
		if exp > 0 {
			a.ExpiresAt = time.Unix(exp, 0).UTC()
		}
		a.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountOf returns a person's account for a connector, if any.
func (s *Service) AccountOf(ctx context.Context, org, slug, user string) (Account, bool, error) {
	ctx = tenant.Org(ctx, org)
	list, err := s.Accounts(ctx, org, slug)
	if err != nil {
		return Account{}, false, err
	}
	for _, a := range list {
		if a.User == user {
			return a, true, nil
		}
	}
	return Account{}, false, nil
}

func whereUser(org, slug, user string) string { return where(org, slug) + ":user:" + user }

// SaveKey stores a person's own key for a connector that asks each person
// for one.
func (s *Service) SaveKey(ctx context.Context, org, slug, user, key string) error {
	ctx = tenant.Org(ctx, org)
	c, err := s.Get(ctx, org, slug)
	if err != nil {
		return err
	}
	if c.Auth != AuthUserKey {
		return invalid("%s does not take a personal key", c.Name())
	}
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 4096 || strings.ContainsAny(key, "\r\n") {
		return invalid("give the key or token, on one line")
	}
	if strings.EqualFold(c.Header, "Authorization") && !strings.Contains(key, " ") {
		key = "Bearer " + key
	}
	sealed, err := s.box.Seal(key, whereUser(org, slug, user))
	if err != nil {
		return err
	}
	if err := s.putAccount(ctx, s.db, c, user, AccountKey, sealed, secret.Hint(key), 0); err != nil {
		return err
	}
	s.dropUser(org, slug, user)
	return nil
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Service) putAccount(ctx context.Context, db execer, c Connector, user, kind, sealed, hint string, expires int64) error {
	ctx = tenant.Org(ctx, c.Org)
	at := s.now().Unix()
	_, err := db.ExecContext(ctx, `INSERT INTO connector_accounts(org, connector, user_id, kind, secret, hint, expires_at, error, created_at, updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,'',$8,$8)
		ON CONFLICT (org, connector, user_id) DO UPDATE SET kind = EXCLUDED.kind, secret = EXCLUDED.secret, hint = EXCLUDED.hint,
			expires_at = EXCLUDED.expires_at, error = '', updated_at = EXCLUDED.updated_at`,
		c.Org, c.Slug, user, kind, sealed, hint, expires, at)
	if err != nil && strings.Contains(err.Error(), "foreign key") {
		return invalid("%s is not a member of this organization", user)
	}
	return err
}

// Disconnect forgets a person's account, revoking the OAuth grant where
// the server allows it.
func (s *Service) Disconnect(ctx context.Context, org, slug, user string) error {
	ctx = tenant.Org(ctx, org)
	var kind, sealed string
	err := s.db.QueryRowContext(ctx, `DELETE FROM connector_accounts WHERE org = $1 AND connector = $2 AND user_id = $3 RETURNING kind, secret`,
		org, slug, user).Scan(&kind, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.dropUser(org, slug, user)
	if kind == AccountOAuth {
		if c, err := s.Get(ctx, org, slug); err == nil {
			if tok, err := s.openToken(sealed, org, slug, user); err == nil {
				s.revoke(ctx, c, tok)
			}
		}
	}
	return nil
}

// token is an OAuth token as the hub keeps it, sealed.
type token struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token,omitempty"`
	Type    string `json:"token_type,omitempty"`
	Expiry  int64  `json:"expiry,omitempty"`
	Scope   string `json:"scope,omitempty"`
}

func (s *Service) openToken(sealed, org, slug, user string) (token, error) {
	var t token
	plain, err := s.box.Open(sealed, whereUser(org, slug, user))
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal([]byte(plain), &t)
}

func (s *Service) sealToken(t token, org, slug, user string) (string, error) {
	b, _ := json.Marshal(t)
	return s.box.Seal(string(b), whereUser(org, slug, user))
}

// userCredential returns the header a person's calls carry, refreshing an
// OAuth token about to expire. The row is locked while refreshing, so two
// calls never spend the same refresh token.
func (s *Service) userCredential(ctx context.Context, c Connector, user string) (string, string, error) {
	ctx = tenant.Org(ctx, c.Org)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	var kind, sealed string
	err = tx.QueryRowContext(ctx, `SELECT kind, secret FROM connector_accounts WHERE org = $1 AND connector = $2 AND user_id = $3 FOR UPDATE`,
		c.Org, c.Slug, user).Scan(&kind, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", s.needAccount(c, "")
	}
	if err != nil {
		return "", "", err
	}
	if kind == AccountKey {
		v, err := s.box.Open(sealed, whereUser(c.Org, c.Slug, user))
		return c.Header, v, err
	}
	tok, err := s.openToken(sealed, c.Org, c.Slug, user)
	if err != nil {
		return "", "", err
	}
	if tok.Expiry > 0 && s.now().Add(time.Minute).Unix() >= tok.Expiry {
		fresh, err := s.refresh(ctx, c, tok)
		if err != nil {
			msg := "the sign-in expired"
			if _, uerr := tx.ExecContext(ctx, `UPDATE connector_accounts SET error = $1 WHERE org = $2 AND connector = $3 AND user_id = $4`,
				truncate(msg+": "+err.Error(), 300), c.Org, c.Slug, user); uerr == nil {
				tx.Commit()
			}
			return "", "", s.needAccount(c, msg)
		}
		if fresh.Refresh == "" {
			fresh.Refresh = tok.Refresh
		}
		sealed, err := s.sealToken(fresh, c.Org, c.Slug, user)
		if err != nil {
			return "", "", err
		}
		if err := s.putAccount(ctx, tx, c, user, AccountOAuth, sealed, "", fresh.Expiry); err != nil {
			return "", "", err
		}
		if err := tx.Commit(); err != nil {
			return "", "", err
		}
		tok = fresh
	}
	return "Authorization", "Bearer " + tok.Access, nil
}

// oauthMeta is what the hub learned of a connector's authorization server.
type oauthMeta struct {
	Issuer         string   `json:"issuer"`
	Authorize      string   `json:"authorization_endpoint"`
	Token          string   `json:"token_endpoint"`
	Registration   string   `json:"registration_endpoint,omitempty"`
	Revocation     string   `json:"revocation_endpoint,omitempty"`
	AuthMethods    []string `json:"auth_methods,omitempty"`
	IssParam       bool     `json:"iss_param,omitempty"`
	ClientMetadata bool     `json:"client_metadata,omitempty"`
	Resource       string   `json:"resource"`
	Scopes         []string `json:"scopes,omitempty"`
}

// oauthClient is the hub's client for discovery and token requests: it
// never follows redirects and reads at most 1 MB.
func (s *Service) oauthClient() *http.Client {
	base := s.hc.Transport
	if base == nil {
		base = s.egress.Transport()
	}
	return &http.Client{Transport: base, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// allowedURL: the authorization server is https, or plain http on the
// connector's own host or a host the operator allowed for egress (a
// server on the hub's own network). Whether the hub may connect at all is
// decided on the connection (package egress).
func (s *Service) allowedURL(raw string, c Connector) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	cu, _ := url.Parse(c.URL)
	if cu != nil && strings.EqualFold(cu.Hostname(), u.Hostname()) {
		return true
	}
	return s.egress.AllowsHost(u.Hostname())
}

func (s *Service) getJSON(ctx context.Context, raw string, v any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("%s answered %s", raw, resp.Status)
	}
	return resp.StatusCode, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// discover finds a connector's authorization server, as the MCP
// authorization spec says: the server's 401 points to its protected
// resource metadata, which names the authorization server.
func (s *Service) discover(ctx context.Context, c Connector) (oauthMeta, error) {
	ctx = tenant.Org(ctx, c.Org)
	var m oauthMeta
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"fireguild","version":"` + Version + `"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return m, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return m, fmt.Errorf("cannot reach %s: %w", c.URL, err)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return m, invalid("%s did not ask for a sign-in (it answered %s): it may need a key instead, or none", c.URL, resp.Status)
	}
	var prmURLs []string
	var challengeScopes []string
	if cs, err := oauthex.ParseWWWAuthenticate(resp.Header.Values("WWW-Authenticate")); err == nil {
		for _, ch := range cs {
			if ch.Scheme == "bearer" {
				if v := ch.Params["resource_metadata"]; v != "" {
					prmURLs = append(prmURLs, v)
				}
				if v := ch.Params["scope"]; v != "" {
					challengeScopes = strings.Fields(v)
				}
			}
		}
	}
	cu, _ := url.Parse(c.URL)
	origin := cu.Scheme + "://" + cu.Host
	if p := strings.TrimRight(cu.Path, "/"); p != "" {
		prmURLs = append(prmURLs, origin+"/.well-known/oauth-protected-resource"+p)
	}
	prmURLs = append(prmURLs, origin+"/.well-known/oauth-protected-resource")

	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}
	found := false
	for _, u := range prmURLs {
		if !s.allowedURL(u, c) {
			continue
		}
		if _, err := s.getJSON(ctx, u, &prm); err == nil && len(prm.AuthorizationServers) > 0 {
			found = true
			break
		}
	}
	issuer := origin
	m.Resource = c.URL
	if found {
		r := strings.TrimRight(prm.Resource, "/")
		if r == "" || !(r == strings.TrimRight(c.URL, "/") || strings.HasPrefix(c.URL, r+"/")) {
			return m, invalid("%s describes itself as %q, not as this address", c.URL, prm.Resource)
		}
		m.Resource, issuer = prm.Resource, prm.AuthorizationServers[0]
		m.Scopes = prm.ScopesSupported
	}
	if len(challengeScopes) > 0 {
		m.Scopes = challengeScopes
	}
	if !s.allowedURL(issuer, c) {
		return m, invalid("the authorization server %s is not https", issuer)
	}
	var as struct {
		Issuer         string   `json:"issuer"`
		Authorize      string   `json:"authorization_endpoint"`
		Token          string   `json:"token_endpoint"`
		Registration   string   `json:"registration_endpoint"`
		Revocation     string   `json:"revocation_endpoint"`
		AuthMethods    []string `json:"token_endpoint_auth_methods_supported"`
		PKCE           []string `json:"code_challenge_methods_supported"`
		IssParam       bool     `json:"authorization_response_iss_parameter_supported"`
		ClientMetadata bool     `json:"client_id_metadata_document_supported"`
	}
	iu, err := url.Parse(issuer)
	if err != nil {
		return m, invalid("bad authorization server %q", issuer)
	}
	iorigin, ipath := iu.Scheme+"://"+iu.Host, strings.TrimRight(iu.Path, "/")
	candidates := []string{iorigin + "/.well-known/oauth-authorization-server" + ipath, iorigin + "/.well-known/openid-configuration" + ipath}
	if ipath != "" {
		candidates = append(candidates, iorigin+ipath+"/.well-known/openid-configuration")
	}
	ok := false
	for _, u := range candidates {
		if _, err := s.getJSON(ctx, u, &as); err == nil && as.Authorize != "" {
			ok = true
			break
		}
	}
	if !ok {
		return m, fmt.Errorf("no authorization server metadata at %s", issuer)
	}
	if strings.TrimRight(as.Issuer, "/") != strings.TrimRight(issuer, "/") {
		return m, invalid("the authorization server says it is %q, not %q", as.Issuer, issuer)
	}
	for _, u := range []string{as.Authorize, as.Token, as.Registration, as.Revocation} {
		if u != "" && !s.allowedURL(u, c) {
			return m, invalid("the authorization server's endpoint %s is not https", u)
		}
	}
	if as.Token == "" {
		return m, invalid("the authorization server has no token endpoint")
	}
	if !slices.Contains(as.PKCE, "S256") {
		return m, invalid("the authorization server does not support PKCE (S256), which MCP requires")
	}
	m.Issuer, m.Authorize, m.Token, m.Registration, m.Revocation = as.Issuer, as.Authorize, as.Token, as.Registration, as.Revocation
	m.AuthMethods, m.IssParam, m.ClientMetadata = as.AuthMethods, as.IssParam, as.ClientMetadata
	return m, nil
}

// meta returns the cached authorization server metadata, or discovers it.
func (s *Service) meta(ctx context.Context, c Connector, fresh bool) (oauthMeta, error) {
	ctx = tenant.Org(ctx, c.Org)
	var raw string
	if err := s.db.QueryRowContext(ctx, `SELECT oauth_meta FROM connectors WHERE org = $1 AND slug = $2`, c.Org, c.Slug).Scan(&raw); err != nil {
		return oauthMeta{}, err
	}
	var m oauthMeta
	if !fresh && raw != "" && json.Unmarshal([]byte(raw), &m) == nil && m.Token != "" {
		return m, nil
	}
	m, err := s.discover(ctx, c)
	if err != nil {
		return m, err
	}
	b, _ := json.Marshal(m)
	_, err = s.db.ExecContext(ctx, `UPDATE connectors SET oauth_meta = $1 WHERE org = $2 AND slug = $3`, string(b), c.Org, c.Slug)
	return m, err
}

// client returns the hub's OAuth client with the connector's authorization
// server: one registered by hand, the hub's metadata document when the
// server accepts it, or one registered dynamically.
func (s *Service) client(ctx context.Context, c Connector, m oauthMeta) (id, secretValue string, err error) {
	ctx = tenant.Org(ctx, c.Org)
	var sealed, source string
	if err := s.db.QueryRowContext(ctx, `SELECT oauth_client_id, oauth_client_secret, oauth_client_source FROM connectors WHERE org = $1 AND slug = $2`,
		c.Org, c.Slug).Scan(&id, &sealed, &source); err != nil {
		return "", "", err
	}
	if id != "" {
		if sealed != "" {
			if secretValue, err = s.box.Open(sealed, where(c.Org, c.Slug)+":client"); err != nil {
				return "", "", err
			}
		}
		return id, secretValue, nil
	}
	switch {
	case m.ClientMetadata && strings.HasPrefix(s.publicURL, "https://"):
		id, source = s.publicURL+ClientMetadataPath, "metadata"
	case m.Registration != "":
		reg, _ := json.Marshal(map[string]any{"redirect_uris": []string{s.RedirectURL()}, "client_name": "FireGuild",
			"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Registration, bytes.NewReader(reg))
		if err != nil {
			return "", "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.oauthClient().Do(req)
		if err != nil {
			return "", "", fmt.Errorf("registering with %s: %w", m.Registration, err)
		}
		defer resp.Body.Close()
		var out struct {
			ClientID     string `json:"client_id"`
			ClientSecret string `json:"client_secret"`
		}
		if resp.StatusCode/100 != 2 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out) != nil || out.ClientID == "" {
			return "", "", fmt.Errorf("the authorization server refused to register FireGuild (%s)", resp.Status)
		}
		id, secretValue, source = out.ClientID, out.ClientSecret, "registered"
		if secretValue != "" {
			if sealed, err = s.box.Seal(secretValue, where(c.Org, c.Slug)+":client"); err != nil {
				return "", "", err
			}
		}
	default:
		return "", "", invalid("the authorization server registers no clients on its own: register FireGuild there as an OAuth app with the redirect URL %s, then give its client ID and secret in the connector's settings", s.RedirectURL())
	}
	_, err = s.db.ExecContext(ctx, `UPDATE connectors SET oauth_client_id = $1, oauth_client_secret = $2, oauth_client_source = $3 WHERE org = $4 AND slug = $5`,
		id, sealed, source, c.Org, c.Slug)
	return id, secretValue, err
}

func randomString() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// StartOAuth begins a person's sign-in with the connector's authorization
// server and returns the address to send them to.
func (s *Service) StartOAuth(ctx context.Context, org, slug, user string) (string, error) {
	ctx = tenant.Org(ctx, org)
	c, err := s.Get(ctx, org, slug)
	if err != nil {
		return "", err
	}
	if c.Auth != AuthUser {
		return "", invalid("%s does not sign people in", c.Name())
	}
	if !s.box.Enabled() {
		return "", secret.ErrNoKey
	}
	m, err := s.meta(ctx, c, false)
	if err != nil {
		return "", err
	}
	id, _, err := s.client(ctx, c, m)
	if err != nil {
		return "", err
	}
	state, verifier := randomString(), randomString()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM connector_oauth_states WHERE created_at < $1`, s.now().Add(-stateTTL).Unix()); err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO connector_oauth_states(state, org, connector, user_id, verifier, created_at) VALUES($1,$2,$3,$4,$5,$6)`,
		state, org, slug, user, verifier, s.now().Unix()); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"response_type": {"code"}, "client_id": {id}, "redirect_uri": {s.RedirectURL()}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "resource": {m.Resource}}
	if len(m.Scopes) > 0 {
		q.Set("scope", strings.Join(m.Scopes, " "))
	}
	sep := "?"
	if strings.Contains(m.Authorize, "?") {
		sep = "&"
	}
	return m.Authorize + sep + q.Encode(), nil
}

// FinishOAuth completes the sign-in the authorization server returned to:
// the state must be one the same person started in the last minutes.
func (s *Service) FinishOAuth(ctx context.Context, user, state, code, iss string) (org, slug string, err error) {
	var verifier string
	var created int64
	err = s.db.QueryRowContext(tenant.All(ctx, tenant.Auth), `DELETE FROM connector_oauth_states WHERE state = $1 AND user_id = $2 RETURNING org, connector, verifier, created_at`,
		state, user).Scan(&org, &slug, &verifier, &created)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && s.now().Add(-stateTTL).Unix() > created) {
		return org, slug, invalid("this sign-in is not yours or took too long; start it again")
	}
	if err != nil {
		return org, slug, err
	}
	ctx = tenant.Org(ctx, org)
	c, err := s.Get(ctx, org, slug)
	if err != nil {
		return org, slug, err
	}
	if code == "" {
		return org, slug, invalid("the sign-in with %s did not finish: access was not allowed", c.Name())
	}
	m, err := s.meta(ctx, c, false)
	if err != nil {
		return org, slug, err
	}
	if m.IssParam && strings.TrimRight(iss, "/") != strings.TrimRight(m.Issuer, "/") {
		return org, slug, invalid("the sign-in came back from another authorization server")
	}
	tok, err := s.tokenRequest(ctx, c, m, url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {s.RedirectURL()}, "code_verifier": {verifier}, "resource": {m.Resource}})
	if err != nil {
		return org, slug, err
	}
	sealed, err := s.sealToken(tok, org, slug, user)
	if err != nil {
		return org, slug, err
	}
	if err := s.putAccount(ctx, s.db, c, user, AccountOAuth, sealed, "", tok.Expiry); err != nil {
		return org, slug, err
	}
	s.dropUser(org, slug, user)
	return org, slug, nil
}

func (s *Service) refresh(ctx context.Context, c Connector, t token) (token, error) {
	ctx = tenant.Org(ctx, c.Org)
	if t.Refresh == "" {
		return token{}, errors.New("no refresh token")
	}
	m, err := s.meta(ctx, c, false)
	if err != nil {
		return token{}, err
	}
	return s.tokenRequest(ctx, c, m, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}, "resource": {m.Resource}})
}

// tokenRequest calls the token endpoint with the hub's client credentials.
func (s *Service) tokenRequest(ctx context.Context, c Connector, m oauthMeta, form url.Values) (token, error) {
	ctx = tenant.Org(ctx, c.Org)
	id, sec, err := s.client(ctx, c, m)
	if err != nil {
		return token{}, err
	}
	basic := sec != "" && !(slices.Contains(m.AuthMethods, "client_secret_post") && !slices.Contains(m.AuthMethods, "client_secret_basic"))
	if !basic {
		form.Set("client_id", id)
		if sec != "" {
			form.Set("client_secret", sec)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		req.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(sec))
	}
	resp, err := s.oauthClient().Do(req)
	if err != nil {
		return token{}, fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		token
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil && resp.StatusCode == http.StatusOK {
		return token{}, fmt.Errorf("the token endpoint answered something that is not JSON")
	}
	if resp.StatusCode != http.StatusOK || out.Access == "" {
		msg := strings.TrimSpace(out.Error + " " + out.Description)
		if msg == "" {
			msg = resp.Status
		}
		return token{}, fmt.Errorf("the authorization server refused: %s", truncate(msg, 200))
	}
	if out.ExpiresIn > 0 {
		out.Expiry = s.now().Unix() + out.ExpiresIn
	}
	return out.token, nil
}

// revoke tells the authorization server to forget a token, if it can.
func (s *Service) revoke(ctx context.Context, c Connector, t token) {
	ctx = tenant.Org(ctx, c.Org)
	m, err := s.meta(ctx, c, false)
	if err != nil || m.Revocation == "" {
		return
	}
	id, sec, err := s.client(ctx, c, m)
	if err != nil {
		return
	}
	tok, hint := t.Refresh, "refresh_token"
	if tok == "" {
		tok, hint = t.Access, "access_token"
	}
	form := url.Values{"token": {tok}, "token_type_hint": {hint}}
	if sec == "" {
		form.Set("client_id", id)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Revocation, strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if sec != "" {
		req.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(sec))
	}
	if resp, err := s.oauthClient().Do(req); err == nil {
		resp.Body.Close()
	}
}
