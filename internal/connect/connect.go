// Package connect is the gateway's registry of connectors: other MCP
// servers whose tools the hub offers, under its own name, to the people and
// projects an organization grants them to (docs/spec/04, 11).
//
// The hub calls a connector with its own credential, never the client's
// token. Owners and admins register connectors and choose the tools; an
// organization credential (one account the whole team acts through) is an
// owner's decision. Every call is recorded.
package connect

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/egress"
	"github.com/phmotad/fireguild/internal/tenant"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/secret"
)

// Kinds of connector.
const (
	KindMCP = "mcp" // a remote MCP server (streamable HTTP)
)

// Credentials a connector calls with.
const (
	AuthNone = "none" // no credential: the server is open to the hub
	AuthOrg  = "org"  // one credential of the organization, shared by everyone granted
	// AuthUser: each person connects their own account with OAuth, and the
	// hub calls as that person.
	AuthUser = "user"
	// AuthUserKey: each person gives their own key or token.
	AuthUserKey = "user_key"
)

// PerPerson reports whether each person brings their own credential.
func PerPerson(auth string) bool { return auth == AuthUser || auth == AuthUserKey }

// Grant kinds: who may use a connector.
const (
	GrantProject = "project" // sessions working in the project
	GrantTeam    = "team"    // members of the team
	GrantUser    = "user"    // one person or service account
)

// Separator joins a connector and its tool in the names agents see.
const Separator = "__"

// Errors.
var (
	ErrNotFound  = errors.New("connector not found")
	ErrInvalid   = errors.New("invalid connector")
	ErrForbidden = errors.New("forbidden")
	ErrDenied    = errors.New("this tool is not available to you")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

var slugRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,28}[a-z0-9])?$`)
var headerRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// Connector is a registered connector. Its credential never leaves the
// service: HasSecret and SecretHint say whether there is one.
type Connector struct {
	Org    string `json:"org"`
	Slug   string `json:"slug"`
	Title  string `json:"title,omitempty"`
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Auth   string `json:"auth"`
	Header string `json:"header,omitempty"`
	// BaseURL is where an OpenAPI connector's calls go; URL is then the
	// address of its document, and HasSpec says the document was uploaded.
	BaseURL    string `json:"base_url,omitempty"`
	HasSpec    bool   `json:"has_spec,omitempty"`
	HasSecret  bool   `json:"has_secret"`
	SecretHint string `json:"secret_hint,omitempty"`
	// ClientID is the OAuth client the hub uses with the server's
	// authorization server (AuthUser); ClientSource says where it came from:
	// manual, registered (dynamic registration) or metadata (the hub's
	// client metadata document).
	ClientID     string    `json:"oauth_client_id,omitempty"`
	ClientSource string    `json:"oauth_client_source,omitempty"`
	Disabled     bool      `json:"disabled,omitempty"`
	SyncedAt     time.Time `json:"synced_at,omitzero"`
	SyncError    string    `json:"sync_error,omitempty"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedBy    string    `json:"updated_by"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Destination is where the connector's calls, and its credential, go.
func (c Connector) Destination() string {
	if c.Kind == KindOpenAPI {
		return c.BaseURL
	}
	return c.URL
}

// SyncNeedsAccount reports whether reading the tools needs a person's
// account: an MCP server where each person brings a credential. An OpenAPI
// connector reads its document without one.
func (c Connector) SyncNeedsAccount() bool { return c.Kind != KindOpenAPI && PerPerson(c.Auth) }

// Name is the connector's title, or its slug.
func (c Connector) Name() string {
	if c.Title != "" {
		return c.Title
	}
	return c.Slug
}

// Input registers or changes a connector. An empty Secret keeps the stored
// one.
type Input struct {
	Slug  string
	Title string
	// Kind is mcp (the default) or openapi.
	Kind string
	// URL is the MCP server's address, or the OpenAPI document's.
	URL string
	// BaseURL is where an OpenAPI connector's calls go; empty takes the
	// document's first server (or keeps the one stored).
	BaseURL string
	// Spec is an uploaded OpenAPI document, used instead of URL. Empty
	// keeps the stored one unless URL is given.
	Spec   string
	Auth   string
	Header string
	Secret string
	// ClientID and ClientSecret register the hub by hand with an
	// authorization server that offers no automatic registration
	// (AuthUser). An empty ClientSecret keeps the stored one.
	ClientID     string
	ClientSecret string
}

// Tool is a tool a connector offers.
type Tool struct {
	Connector   string          `json:"connector"`
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
	// Op is how an OpenAPI tool is called.
	Op   *Operation `json:"op,omitempty"`
	Hash string     `json:"hash"`
	// Enabled tools are offered once their definition is the one approved.
	Enabled bool `json:"enabled"`
	// Policy says whether calls run freely (allow) or wait for the person's
	// OK (approve).
	Policy string `json:"policy"`
	// Changed: the server changed an enabled tool's description or schema
	// since it was approved; the tool is held until someone approves it again.
	Changed bool `json:"changed,omitempty"`
	// Gone: the server no longer lists the tool.
	Gone   bool      `json:"gone,omitempty"`
	SeenAt time.Time `json:"seen_at"`
}

// FullName is the name agents see: connector__tool.
func (t Tool) FullName() string { return t.Connector + Separator + t.Name }

// Live reports whether the tool is offered: enabled, approved as it is and
// still listed.
func (t Tool) Live() bool { return t.Enabled && !t.Changed && !t.Gone }

// Grant gives a project, team or person the use of a connector.
type Grant struct {
	Connector string    `json:"connector"`
	Kind      string    `json:"kind"`
	Subject   string    `json:"subject"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Service is the connector registry and the gateway's client.
type Service struct {
	db      *sql.DB
	box     *secret.Box
	hc      *http.Client
	egress  egress.Policy
	log     *slog.Logger
	timeout time.Duration
	now     func() time.Time
	// publicURL is the hub's address, for OAuth redirects and links.
	publicURL string

	mu      sync.Mutex
	remotes map[string]*remote
}

// Options build the service.
type Options struct {
	Box *secret.Box
	// HTTP is the client for connector servers; nil uses a default one.
	HTTP *http.Client
	Log  *slog.Logger
	// Timeout bounds one call to a connector; zero means DefaultTimeout.
	Timeout time.Duration
	// PublicURL is the hub's address, for OAuth redirects and links.
	PublicURL string
	// Egress is what the operator lets connectors reach besides public
	// addresses. HTTP, when set, must already enforce it; when nil, the
	// service builds its client from Egress.
	Egress egress.Policy
}

// DefaultTimeout bounds a call to a connector.
const DefaultTimeout = 60 * time.Second

// New builds the service.
func New(db *sql.DB, o Options) *Service {
	s := &Service{db: db, box: o.Box, hc: o.HTTP, egress: o.Egress, log: o.Log, timeout: o.Timeout, now: time.Now, publicURL: strings.TrimRight(o.PublicURL, "/"), remotes: map[string]*remote{}}
	if s.box == nil {
		s.box, _ = secret.New("")
	}
	if s.egress.IsZero() {
		s.egress = egress.EnvPolicy()
	}
	if s.hc == nil {
		s.hc = s.egress.Client(0)
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if s.timeout <= 0 {
		s.timeout = DefaultTimeout
	}
	return s
}

// SecretsEnabled reports whether credentials can be stored.
func (s *Service) SecretsEnabled() bool { return s.box.Enabled() }

func where(org, slug string) string { return "connector:" + org + ":" + slug }

const connectorColumns = `org, slug, title, kind, url, base_url, spec <> '', auth, header, secret <> '', secret_hint, oauth_client_id, oauth_client_source, disabled, synced_at, sync_error, created_by, created_at, updated_by, updated_at`

func scanConnector(sc interface{ Scan(...any) error }) (Connector, error) {
	var c Connector
	var synced, created, updated int64
	err := sc.Scan(&c.Org, &c.Slug, &c.Title, &c.Kind, &c.URL, &c.BaseURL, &c.HasSpec, &c.Auth, &c.Header, &c.HasSecret, &c.SecretHint, &c.ClientID, &c.ClientSource, &c.Disabled,
		&synced, &c.SyncError, &c.CreatedBy, &created, &c.UpdatedBy, &updated)
	if synced > 0 {
		c.SyncedAt = time.Unix(synced, 0).UTC()
	}
	c.CreatedAt, c.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return c, err
}

// List returns an organization's connectors.
func (s *Service) List(ctx context.Context, org string) ([]Connector, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT `+connectorColumns+` FROM connectors WHERE org = $1 ORDER BY slug`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connector{}
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get returns one connector.
func (s *Service) Get(ctx context.Context, org, slug string) (Connector, error) {
	ctx = tenant.Org(ctx, org)
	c, err := scanConnector(s.db.QueryRowContext(ctx, `SELECT `+connectorColumns+` FROM connectors WHERE org = $1 AND slug = $2`, org, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// Save registers or changes a connector as by. Only an owner (owner true)
// sets an organization credential or changes where a connector that has one
// sends it: an admin could otherwise point the team's credential at another
// server.
func (s *Service) Save(ctx context.Context, org string, in Input, by string, owner bool) (Connector, error) {
	ctx = tenant.Org(ctx, org)
	in.Slug, in.Title = strings.TrimSpace(in.Slug), strings.TrimSpace(in.Title)
	in.URL, in.Header, in.Secret = strings.TrimSpace(in.URL), strings.TrimSpace(in.Header), strings.TrimSpace(in.Secret)
	in.ClientID, in.ClientSecret = strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.Auth == "" {
		in.Auth = AuthNone
	}
	if in.Kind == "" {
		in.Kind = KindMCP
	}
	if in.Kind != KindMCP && in.Kind != KindOpenAPI {
		return Connector{}, invalid("a connector is an MCP server (mcp) or an API described by OpenAPI (openapi)")
	}
	if !slugRE.MatchString(in.Slug) || strings.Contains(in.Slug, "--") {
		return Connector{}, invalid("a connector name is 2 to 30 lowercase letters, digits and single dashes, like linear or sentry")
	}
	if len(in.Title) > 80 {
		return Connector{}, invalid("the title is at most 80 characters")
	}
	old, err := s.Get(ctx, org, in.Slug)
	exists := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Connector{}, err
	}
	if in.Kind == KindOpenAPI {
		if err := s.checkOpenAPI(ctx, org, &in, old, exists); err != nil {
			return Connector{}, err
		}
	} else {
		in.BaseURL, in.Spec = "", ""
		if !webURL(in.URL) {
			return Connector{}, invalid("the address must be an http(s) URL of the MCP server, like https://mcp.linear.app/mcp")
		}
	}
	if in.Auth != AuthUser {
		in.ClientID, in.ClientSecret = "", ""
	}
	switch in.Auth {
	case AuthNone:
		in.Header, in.Secret = "", ""
	case AuthUser:
		in.Header, in.Secret = "Authorization", ""
		if len(in.ClientID) > 200 {
			return Connector{}, invalid("the client ID is at most 200 characters")
		}
		if in.ClientSecret != "" && !s.box.Enabled() {
			return Connector{}, secret.ErrNoKey
		}
	case AuthUserKey:
		in.Secret = ""
		if in.Header == "" {
			in.Header = "Authorization"
		}
		if !headerRE.MatchString(in.Header) || reservedHeader(in.Header) {
			return Connector{}, invalid("the credential goes in an HTTP header, like Authorization or X-API-Key")
		}
		if !s.box.Enabled() {
			return Connector{}, secret.ErrNoKey
		}
	case AuthOrg:
		if !owner {
			return Connector{}, fmt.Errorf("%w: only an owner sets an organization credential, which everyone granted acts through", ErrForbidden)
		}
		if in.Header == "" {
			in.Header = "Authorization"
		}
		if !headerRE.MatchString(in.Header) || reservedHeader(in.Header) {
			return Connector{}, invalid("the credential goes in an HTTP header, like Authorization or X-API-Key")
		}
		if in.Secret == "" && (!exists || !old.HasSecret) {
			return Connector{}, invalid("an organization credential needs the secret (token or key)")
		}
		if in.Secret != "" && !s.box.Enabled() {
			return Connector{}, secret.ErrNoKey
		}
		if strings.EqualFold(in.Header, "Authorization") && in.Secret != "" && !strings.Contains(in.Secret, " ") {
			in.Secret = "Bearer " + in.Secret
		}
	default:
		return Connector{}, invalid("the credential is none, org (one account of the organization), user (each person connects with OAuth) or user_key (each person gives a key)")
	}
	if exists && old.Auth == AuthOrg && !owner {
		return Connector{}, fmt.Errorf("%w: this connector holds the organization's credential; only an owner changes it", ErrForbidden)
	}
	dest := in.URL
	if in.Kind == KindOpenAPI {
		dest = in.BaseURL
	}
	moved := exists && (old.Kind != in.Kind || old.Destination() != dest)
	if exists && old.HasSecret && in.Secret == "" && (moved || !strings.EqualFold(old.Header, in.Header)) {
		return Connector{}, invalid("give the credential again to send it to another address or header")
	}
	sealed, hint := "", ""
	if in.Secret != "" {
		if sealed, err = s.box.Seal(in.Secret, where(org, in.Slug)); err != nil {
			return Connector{}, err
		}
		hint = secret.Hint(in.Secret)
	}
	sealedClient := ""
	if in.ClientSecret != "" {
		if sealedClient, err = s.box.Seal(in.ClientSecret, where(org, in.Slug)+":client"); err != nil {
			return Connector{}, err
		}
	}
	at := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Connector{}, err
	}
	defer tx.Rollback()
	// The people's accounts and the OAuth client belong to the server and
	// credential the connector had: a new address, kind of credential or
	// client drops them, and everyone connects again.
	if exists && (moved || old.URL != in.URL || old.Auth != in.Auth || !strings.EqualFold(old.Header, in.Header) || clientChanged(old, in)) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM connector_accounts WHERE org = $1 AND connector = $2`, org, in.Slug); err != nil {
			return Connector{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE connectors SET oauth_client_id = '', oauth_client_secret = '', oauth_client_source = '', oauth_meta = '' WHERE org = $1 AND slug = $2`, org, in.Slug); err != nil {
			return Connector{}, err
		}
	}
	if in.ClientID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO connectors(org, slug, kind, url, created_by, created_at, updated_by, updated_at) VALUES($1,$2,'mcp',$3,$4,$5,$4,$5)
			ON CONFLICT (org, slug) DO NOTHING`, org, in.Slug, in.URL, by, at); err != nil {
			return Connector{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE connectors SET oauth_client_id = $1, oauth_client_source = 'manual',
			oauth_client_secret = CASE WHEN $2 = '' THEN oauth_client_secret ELSE $2 END WHERE org = $3 AND slug = $4`, in.ClientID, sealedClient, org, in.Slug); err != nil {
			return Connector{}, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO connectors(org, slug, title, kind, url, auth, header, secret, secret_hint, created_by, created_at, updated_by, updated_at, base_url, spec)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$10,$11,$12,$13)
		ON CONFLICT (org, slug) DO UPDATE SET title = EXCLUDED.title, kind = EXCLUDED.kind, url = EXCLUDED.url, auth = EXCLUDED.auth, header = EXCLUDED.header,
			base_url = EXCLUDED.base_url, spec = EXCLUDED.spec,
			secret = CASE WHEN EXCLUDED.auth <> 'org' THEN '' WHEN EXCLUDED.secret = '' THEN connectors.secret ELSE EXCLUDED.secret END,
			secret_hint = CASE WHEN EXCLUDED.auth <> 'org' THEN '' WHEN EXCLUDED.secret = '' THEN connectors.secret_hint ELSE EXCLUDED.secret_hint END,
			updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		org, in.Slug, in.Title, in.Kind, in.URL, in.Auth, in.Header, sealed, hint, by, at, in.BaseURL, in.Spec)
	if err != nil {
		return Connector{}, err
	}
	if err := tx.Commit(); err != nil {
		return Connector{}, err
	}
	s.drop(org, in.Slug)
	return s.Get(ctx, org, in.Slug)
}

func webURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && u.Fragment == ""
}

// checkOpenAPI reads the document of an OpenAPI connector being saved, so
// a broken one is refused now, and settles where its calls go: the address
// given, the one stored, or the document's first server. A sync never
// changes it: the document does not decide where the credential goes.
func (s *Service) checkOpenAPI(ctx context.Context, org string, in *Input, old Connector, exists bool) error {
	ctx = tenant.Org(ctx, org)
	if in.Auth == AuthUser {
		return invalid("an OpenAPI connector takes no credential, the organization's or each person's key; signing in with OAuth is for MCP servers")
	}
	if in.URL != "" && !webURL(in.URL) {
		return invalid("the document's address must be an http(s) URL, like https://api.example.com/openapi.json")
	}
	if len(in.Spec) > MaxSpec {
		return invalid("the OpenAPI document has more than %d MB", MaxSpec>>20)
	}
	var raw []byte
	var err error
	switch {
	case in.Spec != "":
		raw = []byte(in.Spec)
	case in.URL != "":
		raw, err = s.fetchSpec(ctx, in.URL)
	case exists && old.Kind == KindOpenAPI && old.HasSpec:
		raw, err = s.specBytes(ctx, org, in.Slug, "")
		in.Spec = string(raw)
	default:
		return invalid("give the address of the OpenAPI document or upload it")
	}
	if err != nil {
		return invalid("%v", err)
	}
	doc, err := parseSpec(raw)
	if err != nil {
		return invalid("the OpenAPI document: %v", err)
	}
	if in.BaseURL == "" && exists && old.Kind == KindOpenAPI {
		in.BaseURL = old.BaseURL
	}
	if in.BaseURL == "" {
		in.BaseURL = doc.server(in.URL)
	}
	if in.BaseURL == "" {
		return invalid("the document names no server: give the API's base address, like https://api.example.com/v1")
	}
	if !webURL(in.BaseURL) || strings.Contains(in.BaseURL, "?") {
		return invalid("the API's base address must be an http(s) URL without a query, like https://api.example.com/v1")
	}
	return nil
}

func reservedHeader(h string) bool {
	switch strings.ToLower(h) {
	case "host", "content-length", "content-type", "accept", "connection", "transfer-encoding", "cookie",
		"mcp-session-id", "mcp-protocol-version", "last-event-id":
		return true
	}
	return false
}

// SetDisabled turns a connector off or on: an off connector offers nothing.
func (s *Service) SetDisabled(ctx context.Context, org, slug string, off bool, by string) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `UPDATE connectors SET disabled = $1, updated_by = $2, updated_at = $3 WHERE org = $4 AND slug = $5`,
		off, by, s.now().Unix(), org, slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.drop(org, slug)
	return nil
}

// Remove deletes a connector with its tools and grants. The record of its
// calls stays.
func (s *Service) Remove(ctx context.Context, org, slug string) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `DELETE FROM connectors WHERE org = $1 AND slug = $2`, org, slug)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.drop(org, slug)
	return nil
}

// Tools lists a connector's tools.
func (s *Service) Tools(ctx context.Context, org, slug string) ([]Tool, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT connector, name, title, description, input_schema, annotations, hash, enabled, approved_hash, gone, seen_at, op, policy
		FROM connector_tools WHERE org = $1 AND connector = $2 ORDER BY gone, name`, org, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTools(rows)
}

func scanTools(rows *sql.Rows) ([]Tool, error) {
	out := []Tool{}
	for rows.Next() {
		var t Tool
		var schema, ann, approved, op string
		var seen int64
		if err := rows.Scan(&t.Connector, &t.Name, &t.Title, &t.Description, &schema, &ann, &t.Hash, &t.Enabled, &approved, &t.Gone, &seen, &op, &t.Policy); err != nil {
			return nil, err
		}
		if op != "" {
			t.Op = &Operation{}
			if err := json.Unmarshal([]byte(op), t.Op); err != nil {
				return nil, err
			}
		}
		t.InputSchema = json.RawMessage(schema)
		if ann != "" {
			t.Annotations = json.RawMessage(ann)
		}
		t.Changed = t.Enabled && approved != t.Hash
		t.SeenAt = time.Unix(seen, 0).UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTools enables exactly the named tools of a connector (all listed ones
// with all), approving their definitions as they are now. It returns the
// names it did not find.
func (s *Service) SetTools(ctx context.Context, org, slug string, names []string, all bool) (missing []string, err error) {
	ctx = tenant.Org(ctx, org)
	if _, err := s.Get(ctx, org, slug); err != nil {
		return nil, err
	}
	tools, err := s.Tools(ctx, org, slug)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, t := range tools {
		known[t.Name] = !t.Gone
	}
	want := []string{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		if !known[n] {
			missing = append(missing, n)
			continue
		}
		want = append(want, n)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE connector_tools SET enabled = false, approved_hash = '' WHERE org = $1 AND connector = $2`, org, slug); err != nil {
		return nil, err
	}
	q := `UPDATE connector_tools SET enabled = true, approved_hash = hash WHERE org = $1 AND connector = $2 AND NOT gone`
	args := []any{org, slug}
	if !all {
		q += ` AND name = ANY($3)`
		args = append(args, want)
	}
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return nil, err
	}
	return missing, tx.Commit()
}

// Grants lists who may use a connector.
func (s *Service) Grants(ctx context.Context, org, slug string) ([]Grant, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT connector, kind, subject, created_by, created_at FROM connector_grants
		WHERE org = $1 AND connector = $2 ORDER BY kind, subject`, org, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		var at int64
		if err := rows.Scan(&g.Connector, &g.Kind, &g.Subject, &g.CreatedBy, &at); err != nil {
			return nil, err
		}
		g.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, g)
	}
	return out, rows.Err()
}

// ParseGrant reads "project:app", "team:mobile" or "user:ana".
func ParseGrant(s string) (kind, subject string, err error) {
	kind, subject, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || subject == "" || !slices.Contains([]string{GrantProject, GrantTeam, GrantUser}, kind) {
		return "", "", invalid("a grant is project:<slug>, team:<slug> or user:<id>")
	}
	return kind, subject, nil
}

// Grant gives a project, team or member the use of a connector.
func (s *Service) Grant(ctx context.Context, org, slug, kind, subject, by string) error {
	ctx = tenant.Org(ctx, org)
	if _, err := s.Get(ctx, org, slug); err != nil {
		return err
	}
	var q string
	switch kind {
	case GrantProject:
		q = `SELECT count(*) FROM projects WHERE org = $1 AND slug = $2`
	case GrantTeam:
		q = `SELECT count(*) FROM teams WHERE org = $1 AND slug = $2`
	case GrantUser:
		q = `SELECT count(*) FROM members WHERE org = $1 AND user_id = $2`
	default:
		return invalid("a grant is to a project, team or user")
	}
	var n int
	if err := s.db.QueryRowContext(ctx, q, org, subject).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s %s is not in this organization", kind, subject)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO connector_grants(org, connector, kind, subject, created_by, created_at) VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT DO NOTHING`, org, slug, kind, subject, by, s.now().Unix())
	return err
}

// Revoke takes a grant back.
func (s *Service) Revoke(ctx context.Context, org, slug, kind, subject string) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `DELETE FROM connector_grants WHERE org = $1 AND connector = $2 AND kind = $3 AND subject = $4`, org, slug, kind, subject)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// hashTool fingerprints what an agent reads of a tool: if a server changes
// a tool's description or schema after approval, the hub holds it (a
// changed description can carry instructions to the agent).
func hashTool(title, description, schema, annotations string) string {
	h := sha256.New()
	for _, p := range []string{title, description, schema, annotations} {
		fmt.Fprintf(h, "%d:%s\n", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// argsHash fingerprints a call's arguments for the record, without
// keeping them.
func argsHash(args json.RawMessage) string {
	var v any
	if len(args) > 0 && json.Unmarshal(args, &v) == nil {
		args, _ = json.Marshal(v) // map keys sorted: the same arguments, the same hash
	}
	sum := sha256.Sum256(args)
	return hex.EncodeToString(sum[:])
}

// Offer is a connector a person can use, and how.
type Offer struct {
	Connector Connector `json:"connector"`
	// Via says what grants it: "you", "team <t>" or "project <p>" (in that
	// project's sessions).
	Via   []string `json:"via"`
	Tools []string `json:"tools"`
	// Account is the person's own credential, for connectors where each
	// person brings one; nil when they have not connected.
	Account *Account `json:"account,omitempty"`
}

// Offers lists the connectors granted to a person, with their live tools,
// for the person to see what their agents can call.
func (s *Service) Offers(ctx context.Context, p identity.Principal) ([]Offer, error) {
	ctx = tenant.Org(ctx, p.Org)
	list, err := s.List(ctx, p.Org)
	if err != nil {
		return nil, err
	}
	var out []Offer
	for _, c := range list {
		if c.Disabled {
			continue
		}
		grants, err := s.Grants(ctx, p.Org, c.Slug)
		if err != nil {
			return nil, err
		}
		o := Offer{Connector: c}
		for _, g := range grants {
			switch {
			case g.Kind == GrantUser && g.Subject == p.UserID:
				o.Via = append(o.Via, "you")
			case g.Kind == GrantTeam && p.InTeam(g.Subject):
				o.Via = append(o.Via, "team "+g.Subject)
			case g.Kind == GrantProject && p.ProjectRole(g.Subject) != "":
				o.Via = append(o.Via, "project "+g.Subject)
			}
		}
		if len(o.Via) == 0 {
			continue
		}
		tools, err := s.Tools(ctx, p.Org, c.Slug)
		if err != nil {
			return nil, err
		}
		for _, t := range tools {
			if t.Live() {
				o.Tools = append(o.Tools, t.FullName())
			}
		}
		if PerPerson(c.Auth) {
			a, ok, err := s.AccountOf(ctx, p.Org, c.Slug, p.UserID)
			if err != nil {
				return nil, err
			}
			if ok {
				o.Account = &a
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// ReadOnly reports whether the server says the tool only reads.
func (t Tool) ReadOnly() bool {
	var a struct {
		ReadOnly bool `json:"readOnlyHint"`
	}
	return len(t.Annotations) > 0 && json.Unmarshal(t.Annotations, &a) == nil && a.ReadOnly
}

// clientChanged reports whether a save changes the OAuth client registered
// by hand.
func clientChanged(old Connector, in Input) bool {
	if in.ClientSecret != "" {
		return true
	}
	if old.ClientSource == "manual" {
		return old.ClientID != in.ClientID
	}
	return in.ClientID != ""
}
