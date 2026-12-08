package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/metrics"
	"github.com/phmotad/fireguild/internal/tenant"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/identity"
)

// Version is what the hub calls itself to connector servers.
var Version = "dev"

// MaxResult bounds what one call may return to the agent.
const MaxResult = 1 << 20

// remote is an open session with a connector server.
type remote struct {
	sess *mcp.ClientSession
	fp   string // what the session was opened with: address, header, credential
	used time.Time
}

// idle closes sessions nobody used for a while: with each person's own
// credential there is one session per person.
const idle = 15 * time.Minute

// key names a session: the connector's, or one person's for connectors
// where each person brings a credential.
func key(org, slug, user string) string { return org + "/" + slug + "/" + user }

// drop closes every session of a connector, so the next call opens one with
// its current settings.
func (s *Service) drop(org, slug string) {
	s.closeWhere(func(k string) bool { return strings.HasPrefix(k, org+"/"+slug+"/") })
}

// dropUser closes a person's session with a connector.
func (s *Service) dropUser(org, slug, user string) {
	k := key(org, slug, user)
	s.closeWhere(func(x string) bool { return x == k })
}

func (s *Service) closeWhere(match func(string) bool) {
	s.mu.Lock()
	var gone []*remote
	for k, r := range s.remotes {
		if match(k) {
			gone = append(gone, r)
			delete(s.remotes, k)
		}
	}
	s.mu.Unlock()
	for _, r := range gone {
		go r.sess.Close()
	}
}

// Close ends every connector session.
func (s *Service) Close() {
	s.mu.Lock()
	rs := s.remotes
	s.remotes = map[string]*remote{}
	s.mu.Unlock()
	for _, r := range rs {
		r.sess.Close()
	}
}

// credential returns the header a call carries: the organization's, the
// person's, or none.
func (s *Service) credential(ctx context.Context, c Connector, user string) (header, value string, err error) {
	ctx = tenant.Org(ctx, c.Org)
	if PerPerson(c.Auth) {
		return s.userCredential(ctx, c, user)
	}
	if c.Auth != AuthOrg {
		return "", "", nil
	}
	var sealed string
	if err := s.db.QueryRowContext(ctx, `SELECT secret FROM connectors WHERE org = $1 AND slug = $2`, c.Org, c.Slug).Scan(&sealed); err != nil {
		return "", "", err
	}
	if sealed == "" {
		return "", "", fmt.Errorf("connector %s has no credential", c.Slug)
	}
	v, err := s.box.Open(sealed, where(c.Org, c.Slug))
	if err != nil {
		return "", "", fmt.Errorf("connector %s: cannot open its credential: %w", c.Slug, err)
	}
	return c.Header, v, nil
}

// withHeader adds the connector's credential to every request.
type withHeader struct {
	base        http.RoundTripper
	name, value string
}

func (t withHeader) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.name != "" {
		r = r.Clone(r.Context())
		r.Header.Set(t.name, t.value)
	}
	return t.base.RoundTrip(r)
}

// session returns an open session with the connector, opening one if
// needed.
func (s *Service) session(ctx context.Context, c Connector, user string) (*mcp.ClientSession, error) {
	ctx = tenant.Org(ctx, c.Org)
	if !PerPerson(c.Auth) {
		user = ""
	}
	name, value, err := s.credential(ctx, c, user)
	if err != nil {
		return nil, err
	}
	fp := argsHash(json.RawMessage(fmt.Sprintf("%q", c.URL+"\n"+name+"\n"+value)))
	k := key(c.Org, c.Slug, user)
	now := s.now()
	s.mu.Lock()
	r := s.remotes[k]
	if r != nil && r.fp == fp {
		r.used = now
		s.mu.Unlock()
		return r.sess, nil
	}
	s.mu.Unlock()
	s.closeWhere(func(x string) bool {
		if x == k {
			return true
		}
		old := s.remotes[x]
		return old != nil && now.Sub(old.used) > idle
	})
	base := s.hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	// The SDK keeps redirects within the server's origin, so the credential
	// never follows a redirect elsewhere.
	hc := &http.Client{Transport: withHeader{base: base, name: name, value: value}, Timeout: s.hc.Timeout}
	cl := mcp.NewClient(&mcp.Implementation{Name: "fireguild", Version: Version}, nil)
	cctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	sess, err := cl.Connect(cctx, &mcp.StreamableClientTransport{Endpoint: c.URL, HTTPClient: hc, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		if user != "" && (strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "Unauthorized")) {
			reason := "the server no longer accepts your credential"
			s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE connector_accounts SET error = $1 WHERE org = $2 AND connector = $3 AND user_id = $4`,
				reason, c.Org, c.Slug, user)
			return nil, s.needAccount(c, reason)
		}
		return nil, fmt.Errorf("cannot reach %s: %w", c.URL, err)
	}
	s.mu.Lock()
	if old := s.remotes[k]; old != nil {
		go old.sess.Close()
	}
	s.remotes[k] = &remote{sess: sess, fp: fp, used: now}
	s.mu.Unlock()
	return sess, nil
}

// stale reports whether an error means the session is gone (the server
// restarted or forgot it), so a new one may be opened and the request sent
// again: the server never received it.
func stale(err error) bool {
	return errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, mcp.ErrSessionMissing)
}

// SyncResult says what a sync changed.
type SyncResult struct {
	Tools   int      `json:"tools"`
	Added   []string `json:"added,omitempty"`
	Changed []string `json:"changed,omitempty"` // enabled tools held until approved again
	Gone    []string `json:"gone,omitempty"`
	Skipped []string `json:"skipped,omitempty"` // names agents could not call
}

// Sync reads the connector's tools from its server, as user where each
// person brings a credential. New tools come disabled; an enabled tool
// whose definition changed is held until someone approves it again.
func (s *Service) Sync(ctx context.Context, org, slug, user string) (SyncResult, error) {
	ctx = tenant.Org(ctx, org)
	c, err := s.Get(ctx, org, slug)
	if err != nil {
		return SyncResult{}, err
	}
	res, err := s.sync(ctx, c, user)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if _, uerr := s.db.ExecContext(ctx, `UPDATE connectors SET synced_at = $1, sync_error = $2 WHERE org = $3 AND slug = $4`,
		s.now().Unix(), truncate(msg, 500), org, slug); uerr != nil && err == nil {
		err = uerr
	}
	return res, err
}

// mcpTools lists the tools of an MCP connector.
func (s *Service) mcpTools(ctx context.Context, c Connector, user string) ([]toolDef, error) {
	ctx = tenant.Org(ctx, c.Org)
	var listed []*mcp.Tool
	for attempt := 0; ; attempt++ {
		sess, err := s.session(ctx, c, user)
		if err != nil {
			return nil, err
		}
		listed, err = listTools(ctx, sess, s.timeout)
		if err == nil {
			break
		}
		s.dropUser(c.Org, c.Slug, sessionUser(c, user))
		if attempt > 0 || !stale(err) {
			return nil, fmt.Errorf("listing the tools of %s: %w", c.URL, err)
		}
	}
	defs := make([]toolDef, 0, len(listed))
	for _, t := range listed {
		schema, err := json.Marshal(t.InputSchema)
		if err != nil || string(schema) == "null" {
			schema = []byte(`{"type":"object"}`)
		}
		ann := ""
		if t.Annotations != nil {
			b, _ := json.Marshal(t.Annotations)
			ann = string(b)
		}
		defs = append(defs, toolDef{Name: t.Name, Title: t.Title, Description: t.Description, Schema: schema, Annotations: ann})
	}
	return defs, nil
}

func (s *Service) sync(ctx context.Context, c Connector, user string) (SyncResult, error) {
	ctx = tenant.Org(ctx, c.Org)
	var listed []toolDef
	var res SyncResult
	var err error
	if c.Kind == KindOpenAPI {
		listed, res.Skipped, err = s.openAPITools(ctx, c)
	} else {
		listed, err = s.mcpTools(ctx, c, user)
	}
	if err != nil {
		return SyncResult{}, err
	}
	old, err := s.Tools(ctx, c.Org, c.Slug)
	if err != nil {
		return SyncResult{}, err
	}
	before := map[string]Tool{}
	for _, t := range old {
		before[t.Name] = t
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SyncResult{}, err
	}
	defer tx.Rollback()
	at := s.now().Unix()
	seen := map[string]bool{}
	skippedNames := 0
	for _, t := range listed {
		if seen[t.Name] {
			continue
		}
		seen[t.Name] = true
		if !validName(c.Slug + Separator + t.Name) {
			res.Skipped = append(res.Skipped, t.Name)
			skippedNames++
			continue
		}
		schema, ann := t.Schema, t.Annotations
		// An operation's method and path are part of what was approved.
		h := hashTool(t.Title, t.Description, string(schema), ann)
		if t.Op != "" {
			h = hashTool(t.Title, t.Description, string(schema), ann+"\n"+t.Op)
		}
		prev, had := before[t.Name]
		switch {
		case !had || prev.Gone:
			res.Added = append(res.Added, t.Name)
		case prev.Enabled && prev.Hash != h && !prev.Changed:
			res.Changed = append(res.Changed, t.Name)
		}
		// A new tool's policy follows what it says of itself; an admin's choice is kept.
		if _, err := tx.ExecContext(ctx, `INSERT INTO connector_tools(org, connector, name, title, description, input_schema, annotations, hash, gone, seen_at, op, policy)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,false,$9,$10,$11)
			ON CONFLICT (org, connector, name) DO UPDATE SET title = EXCLUDED.title, description = EXCLUDED.description,
				input_schema = EXCLUDED.input_schema, annotations = EXCLUDED.annotations, hash = EXCLUDED.hash, gone = false, seen_at = EXCLUDED.seen_at, op = EXCLUDED.op`,
			c.Org, c.Slug, t.Name, truncate(t.Title, 200), truncate(t.Description, 8000), string(schema), ann, h, at, t.Op, defaultPolicy(ann)); err != nil {
			return SyncResult{}, err
		}
	}
	for _, t := range old {
		if !seen[t.Name] && !t.Gone {
			res.Gone = append(res.Gone, t.Name)
			if _, err := tx.ExecContext(ctx, `UPDATE connector_tools SET gone = true WHERE org = $1 AND connector = $2 AND name = $3`, c.Org, c.Slug, t.Name); err != nil {
				return SyncResult{}, err
			}
		}
	}
	res.Tools = len(seen) - skippedNames
	return res, tx.Commit()
}

func listTools(ctx context.Context, sess *mcp.ClientSession, timeout time.Duration) ([]*mcp.Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out []*mcp.Tool
	params := &mcp.ListToolsParams{}
	for page := 0; page < 50; page++ {
		res, err := sess.ListTools(ctx, params)
		if err != nil {
			return nil, err
		}
		out = append(out, res.Tools...)
		if res.NextCursor == "" {
			return out, nil
		}
		params.Cursor = res.NextCursor
	}
	return out, errors.New("the server lists more than 50 pages of tools")
}

func validName(n string) bool {
	if len(n) > 128 {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// usableQuery selects the live tools of a principal's grants.
const usableQuery = `SELECT t.connector, t.name, t.title, t.description, t.input_schema, t.annotations, t.hash, t.enabled, t.approved_hash, t.gone, t.seen_at, t.op, t.policy
	FROM connector_tools t JOIN connectors c ON c.org = t.org AND c.slug = t.connector
	WHERE t.org = $1 AND NOT c.disabled AND t.enabled AND NOT t.gone AND t.approved_hash = t.hash
	AND EXISTS (SELECT 1 FROM connector_grants g WHERE g.org = t.org AND g.connector = t.connector AND (
		(g.kind = 'user' AND g.subject = $2) OR (g.kind = 'team' AND g.subject = ANY($3)) OR (g.kind = 'project' AND g.subject = $4 AND $4 <> '')))`

func grantArgs(p identity.Principal) []any {
	project := ""
	if p.Project != "" && p.ProjectRole(p.Project) != "" {
		project = p.Project
	}
	teams := p.TeamNames()
	if teams == nil {
		teams = []string{}
	}
	return []any{p.Org, p.UserID, teams, project}
}

// Usable lists the tools the principal may call in this session: live tools
// of connectors granted to the person, one of their teams or the session's
// project. It does not check the token's scope: the caller does.
func (s *Service) Usable(ctx context.Context, p identity.Principal) ([]Tool, error) {
	ctx = tenant.Org(ctx, p.Org)
	rows, err := s.db.QueryContext(ctx, usableQuery+` ORDER BY t.connector, t.name`, grantArgs(p)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTools(rows)
}

// usable returns one tool if the principal may call it now: grants, the
// tool's approval and the connector's state are read again on every call.
func (s *Service) usable(ctx context.Context, p identity.Principal, slug, name string) (Tool, error) {
	ctx = tenant.Org(ctx, p.Org)
	rows, err := s.db.QueryContext(ctx, usableQuery+` AND t.connector = $5 AND t.name = $6`, append(grantArgs(p), slug, name)...)
	if err != nil {
		return Tool{}, err
	}
	defer rows.Close()
	ts, err := scanTools(rows)
	if err != nil {
		return Tool{}, err
	}
	if len(ts) == 0 {
		return Tool{}, ErrDenied
	}
	return ts[0], nil
}

// Call statuses in the record.
const (
	StatusOK        = "ok"
	StatusToolError = "tool_error" // the tool answered with an error
	StatusFailed    = "failed"     // the call did not complete
	StatusDenied    = "denied"
	StatusNoAccount = "no_account" // the person has not connected their account
	StatusApproval  = "needs_approval"
	StatusDeclined  = "declined"
)

// CallInfo describes who calls, for the record.
type CallInfo struct {
	Client string
	// Approval is the person's answer, asked in their client, for a tool
	// that asks: "elicitation" (they said yes) or "declined". Empty: the
	// hub looks for an approval given in the panel.
	Approval string
	// RunID is the Code Mode run the call comes from, if any.
	RunID string
}

// Call calls connector__tool as the principal and records the call. A tool
// error comes back as the result, as the server sent it.
func (s *Service) Call(ctx context.Context, p identity.Principal, fullName string, args json.RawMessage, info CallInfo) (*mcp.CallToolResult, error) {
	ctx = tenant.Org(ctx, p.Org)
	start := s.now()
	slug, name, _ := strings.Cut(fullName, Separator)
	rec := callRecord{p: p, info: info, connector: slug, tool: name, args: argsHash(args), credential: AuthNone}
	tool, err := s.usable(ctx, p, slug, name)
	if err != nil {
		s.record(ctx, rec, StatusDenied, err, start)
		return nil, err
	}
	c, err := s.Get(ctx, p.Org, slug)
	if err != nil {
		s.record(ctx, rec, StatusDenied, err, start)
		return nil, ErrDenied
	}
	rec.credential = c.Auth
	rec.run = info.RunID
	if tool.Policy == PolicyApprove && info.RunID != "" {
		s.record(ctx, rec, StatusDenied, ErrApprovalInCode, start)
		return nil, ErrApprovalInCode
	}
	if tool.Policy == PolicyApprove {
		switch info.Approval {
		case "declined":
			s.record(ctx, rec, StatusDeclined, nil, start)
			return nil, ErrDeclined
		case "elicitation":
			rec.approval = "client"
		default:
			if err := s.approve(ctx, p, slug, name, rec.args, args); err != nil {
				status := StatusFailed
				if errors.Is(err, ErrNeedsApproval) {
					status = StatusApproval
				}
				s.record(ctx, rec, status, nil, start)
				return nil, err
			}
			rec.approval = "panel"
		}
	}
	if c.Kind == KindOpenAPI {
		res, err := s.callOperation(ctx, c, tool, p.UserID, args)
		switch {
		case errors.Is(err, ErrNoAccount):
			s.record(ctx, rec, StatusNoAccount, err, start)
			return nil, err
		case err != nil:
			s.record(ctx, rec, StatusFailed, err, start)
			return nil, err
		}
		status := StatusOK
		if res.IsError {
			status = StatusToolError
		}
		s.record(ctx, rec, status, nil, start)
		return res, nil
	}
	var arguments any = map[string]any{}
	if len(args) > 0 && string(args) != "null" {
		arguments = args
	}
	var res *mcp.CallToolResult
	for attempt := 0; ; attempt++ {
		sess, err := s.session(ctx, c, p.UserID)
		if errors.Is(err, ErrNoAccount) {
			s.record(ctx, rec, StatusNoAccount, err, start)
			return nil, err
		}
		if err != nil {
			s.record(ctx, rec, StatusFailed, err, start)
			return nil, err
		}
		cctx, cancel := context.WithTimeout(ctx, s.timeout)
		res, err = sess.CallTool(cctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
		cancel()
		if err == nil {
			break
		}
		if attempt == 0 && stale(err) {
			s.dropUser(c.Org, c.Slug, sessionUser(c, p.UserID))
			continue
		}
		s.record(ctx, rec, StatusFailed, err, start)
		return nil, fmt.Errorf("%s: %w", fullName, err)
	}
	if b, _ := json.Marshal(res); len(b) > MaxResult {
		err := fmt.Errorf("%s answered with %d KB, more than the %d KB the hub passes on", fullName, len(b)/1024, MaxResult/1024)
		s.record(ctx, rec, StatusFailed, err, start)
		return nil, err
	}
	status := StatusOK
	if res.IsError {
		status = StatusToolError
	}
	s.record(ctx, rec, status, nil, start)
	return res, nil
}

type callRecord struct {
	p                     identity.Principal
	info                  CallInfo
	connector, tool, args string
	credential, approval  string
	run                   string
}

// Gateway metrics (D18): by organization and connector, never by person.
var (
	gatewayCalls    = metrics.Default.NewCounter("fireguild_gateway_calls_total", "Connector tool calls through the gateway, by result.", "org", "connector", "status")
	gatewayDuration = metrics.Default.NewHistogram("fireguild_gateway_call_duration_seconds", "How long connector tool calls took.", metrics.DurationBuckets, "org", "connector")
)

func (s *Service) record(ctx context.Context, r callRecord, status string, err error, start time.Time) {
	gatewayCalls.Inc(r.p.Org, r.connector, status)
	gatewayDuration.Observe(s.now().Sub(start).Seconds(), r.p.Org, r.connector)
	msg := ""
	if err != nil {
		msg = truncate(err.Error(), 500)
	}
	// The record is written even when the caller has gone.
	if _, e := s.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO connector_calls(org, user_id, token_id, client, project, connector, tool, credential, args_hash, status, error, duration_ms, at, approval, run_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		r.p.Org, r.p.UserID, r.p.TokenID, truncate(r.info.Client, 100), r.p.Project, truncate(r.connector, 100), truncate(r.tool, 200), r.credential,
		r.args, status, msg, s.now().Sub(start).Milliseconds(), start.Unix(), r.approval, r.run); e != nil {
		s.log.Error("connector call not recorded", "org", r.p.Org, "connector", r.connector, "tool", r.tool, "err", e)
	}
}

// CallRow is one recorded call.
type CallRow struct {
	ID         int64  `json:"id"`
	User       string `json:"user"`
	Client     string `json:"client,omitempty"`
	Project    string `json:"project,omitempty"`
	Connector  string `json:"connector"`
	Tool       string `json:"tool"`
	Credential string `json:"credential"`
	ArgsHash   string `json:"args_hash"`
	Status     string `json:"status"`
	// Approval says who let a call of a tool that asks run: the person in
	// their client, or in the panel.
	Approval string `json:"approval,omitempty"`
	// RunID is the Code Mode run the call came from.
	RunID    string    `json:"run_id,omitempty"`
	Error    string    `json:"error,omitempty"`
	Duration int64     `json:"duration_ms"`
	At       time.Time `json:"at"`
}

// Calls lists an organization's recent calls, newest first; connector
// narrows them to one.
func (s *Service) Calls(ctx context.Context, org, connector string, limit int) ([]CallRow, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT id, user_id, client, project, connector, tool, credential, args_hash, status, error, duration_ms, at, approval, run_id FROM connector_calls WHERE org = $1`
	args := []any{org}
	if connector != "" {
		q += ` AND connector = $2`
		args = append(args, connector)
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY at DESC, id DESC LIMIT $%d`, len(args))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CallRow{}
	for rows.Next() {
		var c CallRow
		var at int64
		if err := rows.Scan(&c.ID, &c.User, &c.Client, &c.Project, &c.Connector, &c.Tool, &c.Credential, &c.ArgsHash, &c.Status, &c.Error, &c.Duration, &at, &c.Approval, &c.RunID); err != nil {
			return nil, err
		}
		c.At = time.Unix(at, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func sessionUser(c Connector, user string) string {
	if PerPerson(c.Auth) {
		return user
	}
	return ""
}
