package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Tool policies. A tool that is off is not offered at all.
const (
	PolicyOff     = "off"
	PolicyAllow   = "allow"   // agents call it freely
	PolicyApprove = "approve" // each call waits for the person's OK
)

// defaultPolicy: tools that only read run freely; tools that may write
// start asking (docs/spec/04).
func defaultPolicy(annotations string) string {
	if (Tool{Annotations: json.RawMessage(annotations)}).ReadOnly() {
		return PolicyAllow
	}
	return PolicyApprove
}

// Approval windows: a pending call waits an hour for the person; an
// approved one must be called again within half an hour.
const (
	approvalPending = time.Hour
	approvalValid   = 30 * time.Minute
	// maxApprovalArgs bounds the arguments kept to show the person.
	maxApprovalArgs = 16 << 10
)

// Approval statuses.
const (
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalDenied   = "denied"
	ApprovalUsed     = "used"
)

// Errors of the approval flow.
var (
	ErrNeedsApproval = errors.New("this call needs your approval")
	ErrDeclined      = errors.New("you declined this call")
)

// NeedApproval: the call waits for the person, who approves it on URL; the
// agent then calls again with the same arguments.
type NeedApproval struct {
	ID, Tool, URL string
}

func (e *NeedApproval) Error() string {
	return fmt.Sprintf("%s needs your approval for this call: approve it at %s, then call it again with the same arguments", e.Tool, e.URL)
}

func (e *NeedApproval) Is(target error) bool { return target == ErrNeedsApproval }

// SetPolicies sets the policy of the named tools: off, allow or approve.
// Turning a tool on approves its definition as it is now. It returns the
// names it did not find.
func (s *Service) SetPolicies(ctx context.Context, org, slug string, policies map[string]string) (missing []string, err error) {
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	names := make([]string, 0, len(policies))
	for n := range policies {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		pol := policies[name]
		if !known[name] {
			missing = append(missing, name)
			continue
		}
		switch pol {
		case PolicyOff:
			_, err = tx.ExecContext(ctx, `UPDATE connector_tools SET enabled = false, approved_hash = '' WHERE org = $1 AND connector = $2 AND name = $3`, org, slug, name)
		case PolicyAllow, PolicyApprove:
			_, err = tx.ExecContext(ctx, `UPDATE connector_tools SET enabled = true, approved_hash = hash, policy = $4 WHERE org = $1 AND connector = $2 AND name = $3`, org, slug, name, pol)
		default:
			return nil, invalid("a tool's policy is off, allow or approve")
		}
		if err != nil {
			return nil, err
		}
	}
	return missing, tx.Commit()
}

// Lookup returns a tool the principal may call now, with its policy.
func (s *Service) Lookup(ctx context.Context, p identity.Principal, fullName string) (Tool, error) {
	ctx = tenant.Org(ctx, p.Org)
	slug, name, _ := strings.Cut(fullName, Separator)
	return s.usable(ctx, p, slug, name)
}

// approve settles a call of a tool that asks: one the person approved in
// the panel is used once; otherwise the call waits, and the person is told
// where to approve it.
func (s *Service) approve(ctx context.Context, p identity.Principal, slug, name, hash string, args json.RawMessage) error {
	ctx = tenant.Org(ctx, p.Org)
	now := s.now()
	s.db.ExecContext(ctx, `DELETE FROM connector_approvals WHERE created_at < $1`, now.Add(-24*time.Hour).Unix())
	var id string
	err := s.db.QueryRowContext(ctx, `UPDATE connector_approvals SET status = 'used', args = '' WHERE id = (
		SELECT id FROM connector_approvals WHERE org = $1 AND user_id = $2 AND connector = $3 AND tool = $4 AND args_hash = $5
			AND status = 'approved' AND decided_at >= $6 ORDER BY decided_at LIMIT 1 FOR UPDATE) RETURNING id`,
		p.Org, p.UserID, slug, name, hash, now.Add(-approvalValid).Unix()).Scan(&id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// The same call already waiting is not asked twice.
	err = s.db.QueryRowContext(ctx, `SELECT id FROM connector_approvals WHERE org = $1 AND user_id = $2 AND connector = $3 AND tool = $4 AND args_hash = $5
		AND status = 'pending' AND created_at >= $6`, p.Org, p.UserID, slug, name, hash, now.Add(-approvalPending).Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = randomString()
		shown := string(args)
		if len(shown) > maxApprovalArgs {
			shown = shown[:maxApprovalArgs] + " …"
		}
		_, err = s.db.ExecContext(ctx, `INSERT INTO connector_approvals(id, org, user_id, connector, tool, args_hash, args, status, created_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,'pending',$8)`, id, p.Org, p.UserID, slug, name, hash, strings.ToValidUTF8(shown, ""), now.Unix())
	}
	if err != nil {
		return err
	}
	return &NeedApproval{ID: id, Tool: slug + Separator + name, URL: s.publicURL + "/panel/o/" + p.Org + "/connectors#approvals"}
}

// Approval is a call waiting for, or given, the person's OK.
type Approval struct {
	ID        string    `json:"id"`
	User      string    `json:"user"`
	Connector string    `json:"connector"`
	Tool      string    `json:"tool"`
	Args      string    `json:"args,omitempty"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	DecidedAt time.Time `json:"decided_at,omitzero"`
}

// FullName is connector__tool.
func (a Approval) FullName() string { return a.Connector + Separator + a.Tool }

// Approvals lists a person's calls waiting for their OK, newest first.
// Only the person sees the arguments.
func (s *Service) Approvals(ctx context.Context, org, user string) ([]Approval, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, connector, tool, args, status, created_at, decided_at FROM connector_approvals
		WHERE org = $1 AND user_id = $2 AND status = 'pending' AND created_at >= $3 ORDER BY created_at DESC, id LIMIT 50`,
		org, user, s.now().Add(-approvalPending).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		var a Approval
		var created, decided int64
		if err := rows.Scan(&a.ID, &a.User, &a.Connector, &a.Tool, &a.Args, &a.Status, &created, &decided); err != nil {
			return nil, err
		}
		a.CreatedAt = time.Unix(created, 0).UTC()
		if decided > 0 {
			a.DecidedAt = time.Unix(decided, 0).UTC()
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Decide approves or denies one of the person's waiting calls. Nobody
// decides for someone else: the call acts with their grants and account.
func (s *Service) Decide(ctx context.Context, org, user, id string, ok bool) (Approval, error) {
	ctx = tenant.Org(ctx, org)
	status := ApprovalDenied
	if ok {
		status = ApprovalApproved
	}
	var a Approval
	err := s.db.QueryRowContext(ctx, `UPDATE connector_approvals SET status = $1, decided_at = $2, args = CASE WHEN $1 = 'denied' THEN '' ELSE args END
		WHERE id = $3 AND org = $4 AND user_id = $5 AND status = 'pending' AND created_at >= $6 RETURNING connector, tool`,
		status, s.now().Unix(), id, org, user, s.now().Add(-approvalPending).Unix()).Scan(&a.Connector, &a.Tool)
	if errors.Is(err, sql.ErrNoRows) {
		return a, invalid("this call is not waiting for you: it was decided, expired or is someone else's")
	}
	a.ID, a.User, a.Status = id, user, status
	return a, err
}

// Profile is a named set of tools a session lists up front; the rest stay
// reachable through search. Tools are connector__tool or connector__*.
type Profile struct {
	Name      string    `json:"name"`
	Tools     []string  `json:"tools"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

var patternRE = regexp.MustCompile(`^[a-z0-9-]{2,30}__([A-Za-z0-9_.-]{1,128}|\*)$`)

// Matches reports whether the profile lists the tool.
func (pr Profile) Matches(fullName string) bool {
	for _, pat := range pr.Tools {
		if pat == fullName || (strings.HasSuffix(pat, "__*") && strings.HasPrefix(fullName, strings.TrimSuffix(pat, "*"))) {
			return true
		}
	}
	return false
}

// Profiles lists an organization's profiles.
func (s *Service) Profiles(ctx context.Context, org string) ([]Profile, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT name, tools, updated_by, updated_at FROM connector_profiles WHERE org = $1 ORDER BY name`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		var pr Profile
		var tools string
		var at int64
		if err := rows.Scan(&pr.Name, &tools, &pr.UpdatedBy, &at); err != nil {
			return nil, err
		}
		pr.Tools = splitList(tools)
		pr.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, pr)
	}
	return out, rows.Err()
}

// GetProfile returns one profile.
func (s *Service) GetProfile(ctx context.Context, org, name string) (Profile, error) {
	ctx = tenant.Org(ctx, org)
	list, err := s.Profiles(ctx, org)
	if err != nil {
		return Profile{}, err
	}
	for _, pr := range list {
		if pr.Name == name {
			return pr, nil
		}
	}
	return Profile{}, ErrNotFound
}

// SaveProfile creates or replaces a profile.
func (s *Service) SaveProfile(ctx context.Context, org, name string, tools []string, by string) (Profile, error) {
	ctx = tenant.Org(ctx, org)
	name = strings.TrimSpace(name)
	if !slugRE.MatchString(name) {
		return Profile{}, invalid("a profile name is 2 to 30 lowercase letters, digits and dashes, like dev or support")
	}
	clean := []string{}
	seen := map[string]bool{}
	for _, t := range tools {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		if !patternRE.MatchString(t) {
			return Profile{}, invalid("%q: a profile lists connector__tool or connector__* (every tool of a connector)", t)
		}
		seen[t] = true
		clean = append(clean, t)
	}
	if len(clean) > 500 {
		return Profile{}, invalid("a profile lists at most 500 tools")
	}
	at := s.now().Unix()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO connector_profiles(org, name, tools, updated_by, updated_at) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (org, name) DO UPDATE SET tools = EXCLUDED.tools, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		org, name, strings.Join(clean, ","), by, at); err != nil {
		return Profile{}, err
	}
	return Profile{Name: name, Tools: clean, UpdatedBy: by, UpdatedAt: time.Unix(at, 0).UTC()}, nil
}

// RemoveProfile deletes a profile; sessions asking for it list no tools up
// front.
func (s *Service) RemoveProfile(ctx context.Context, org, name string) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `DELETE FROM connector_profiles WHERE org = $1 AND name = $2`, org, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SplitList reads a list separated by commas, spaces or lines.
func SplitList(s string) []string { return splitList(s) }

func splitList(s string) []string {
	out := []string{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		out = append(out, f)
	}
	return out
}

// Search ranks the tools the principal may call by how well they match the
// query: words in the name count most, then the title, then the
// description.
func (s *Service) Search(ctx context.Context, p identity.Principal, query string, limit int) ([]Tool, error) {
	ctx = tenant.Org(ctx, p.Org)
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	tools, err := s.Usable(ctx, p)
	if err != nil {
		return nil, err
	}
	var terms []string
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
	}) {
		if len(w) >= 2 {
			terms = append(terms, w)
		}
	}
	type hit struct {
		t     Tool
		score int
	}
	var hits []hit
	for _, t := range tools {
		name := strings.ToLower(strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(t.FullName()))
		title, desc := strings.ToLower(t.Title), strings.ToLower(t.Description)
		score := 0
		for _, w := range terms {
			switch {
			case strings.Contains(name, w):
				score += 3
			case strings.Contains(title, w):
				score += 2
			case strings.Contains(desc, w):
				score++
			}
		}
		if score > 0 || len(terms) == 0 {
			hits = append(hits, hit{t, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := []Tool{}
	for i := 0; i < len(hits) && i < limit; i++ {
		out = append(out, hits[i].t)
	}
	return out, nil
}
