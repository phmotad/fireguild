// Package gitevents turns git webhooks into team memory: when a pull
// request is merged on GitHub, GitLab or Azure DevOps, the hub summarizes
// it (description, changed files and, with a model, the diff) into a
// pr_summary item of the repository's project, linked to the files, the
// merge commit and the card the branch names (docs/spec/05-memory.md,
// consolidation).
//
// A webhook only queues the merge; a worker summarizes it, so the provider
// gets its answer at once and a model that is slow or down costs a retry,
// not the event.
package gitevents

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/egress"
	"github.com/phmotad/fireguild/internal/tenant"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/redact"
	"github.com/phmotad/fireguild/internal/secret"
)

// Delivery statuses.
const (
	StatusPending = "pending" // waiting for the worker
	StatusDone    = "done"    // summarized into memory
	StatusIgnored = "ignored" // the repository is not linked to a project
	StatusFailed  = "failed"  // gave up after maxAttempts
)

// Actor is who writes the summaries in memory.
const Actor = "git"

// maxAttempts before a delivery is marked failed; a person can retry it.
const maxAttempts = 5

// MaxBody bounds a webhook request.
const MaxBody = 4 << 20

// Errors.
var (
	ErrNotFound  = errors.New("no such webhook")
	ErrSignature = errors.New("the webhook signature or secret does not match")
	ErrInvalid   = errors.New("invalid webhook")
	ErrNoKey     = errors.New("webhooks need the server's master key (FIREGUILD_SECRET_KEY) to keep their secrets")
)

// Completer runs a model task; *llm.Service is one.
type Completer interface {
	Complete(ctx context.Context, org, task string, r llm.Request) (llm.Response, error)
}

// Options wire the service to the rest of the hub.
type Options struct {
	Box    *secret.Box
	Memory *memory.Service
	LLM    Completer // nil: summaries without a model
	// Project finds the project a repository (host/path) belongs to; "" when
	// none does.
	Project func(org, repo string) (string, error)
	Redact  redact.Options
	HTTP    *http.Client
	Log     *slog.Logger
	// OnPR hears of every pull request event, opened, updated, merged or
	// closed, title and body masked: cards link to it. Its error is logged.
	OnPR func(ctx context.Context, org string, pr MergedPR) error
}

// Service receives webhooks and summarizes merges.
type Service struct {
	db      *sql.DB
	box     *secret.Box
	mem     *memory.Service
	llm     Completer
	project func(org, repo string) (string, error)
	onPR    func(ctx context.Context, org string, pr MergedPR) error
	redact  redact.Options
	hc      *http.Client
	log     *slog.Logger
	now     func() time.Time
	wake    chan struct{}
}

// New returns the service.
func New(db *sql.DB, o Options) *Service {
	s := &Service{db: db, box: o.Box, mem: o.Memory, llm: o.LLM, project: o.Project, onPR: o.OnPR, redact: o.Redact, hc: o.HTTP,
		log: o.Log, now: time.Now, wake: make(chan struct{}, 1)}
	if s.hc == nil {
		s.hc = egress.Default(30 * time.Second)
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s
}

// Hook is the webhook of one provider in an organization.
type Hook struct {
	Provider   string    `json:"provider"`
	SecretHint string    `json:"secret_hint"`
	HasToken   bool      `json:"has_token"`
	TokenHint  string    `json:"token_hint,omitempty"`
	UpdatedBy  string    `json:"updated_by"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func where(org, provider, what string) string { return "git:" + org + ":" + provider + ":" + what }

// Enable creates the provider's webhook, or gives it a new secret, and
// returns the secret: it is shown once, to paste in the provider.
func (s *Service) Enable(ctx context.Context, org, provider, by string) (string, error) {
	ctx = tenant.Org(ctx, org)
	if !ValidProvider(provider) {
		return "", fmt.Errorf("%w: provider must be github, gitlab or azure", ErrInvalid)
	}
	if !s.box.Enabled() {
		return "", ErrNoKey
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	plain := "fgwh_" + hex.EncodeToString(b)
	sealed, err := s.box.Seal(plain, where(org, provider, "secret"))
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO git_hooks(org,provider,secret,secret_hint,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT (org,provider) DO UPDATE SET secret=EXCLUDED.secret, secret_hint=EXCLUDED.secret_hint,
		updated_by=EXCLUDED.updated_by, updated_at=EXCLUDED.updated_at`,
		org, provider, sealed, secret.Hint(plain), by, s.now().Unix())
	return plain, err
}

// SetToken stores the API token used to list the changed files of a merge
// (read access to the repositories is enough); "" removes it.
func (s *Service) SetToken(ctx context.Context, org, provider, token, by string) error {
	ctx = tenant.Org(ctx, org)
	token = strings.TrimSpace(token)
	sealed, hint := "", ""
	if token != "" {
		var err error
		if sealed, err = s.box.Seal(token, where(org, provider, "token")); err != nil {
			if errors.Is(err, secret.ErrNoKey) {
				return ErrNoKey
			}
			return err
		}
		hint = secret.Hint(token)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE git_hooks SET token=$1, token_hint=$2, updated_by=$3, updated_at=$4 WHERE org=$5 AND provider=$6`,
		sealed, hint, by, s.now().Unix(), org, provider)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Disable removes the provider's webhook; deliveries already received stay.
func (s *Service) Disable(ctx context.Context, org, provider string) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `DELETE FROM git_hooks WHERE org=$1 AND provider=$2`, org, provider)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Hooks lists the organization's webhooks.
func (s *Service) Hooks(ctx context.Context, org string) ([]Hook, error) {
	ctx = tenant.Org(ctx, org)
	rows, err := s.db.QueryContext(ctx, `SELECT provider, secret_hint, token<>'', token_hint, updated_by, updated_at
		FROM git_hooks WHERE org=$1 ORDER BY provider`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hook
	for rows.Next() {
		var h Hook
		var at int64
		if err := rows.Scan(&h.Provider, &h.SecretHint, &h.HasToken, &h.TokenHint, &h.UpdatedBy, &at); err != nil {
			return nil, err
		}
		h.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}

// hookSecrets opens the secret and the token of a webhook.
func (s *Service) hookSecrets(ctx context.Context, org, provider string) (sec, token string, err error) {
	ctx = tenant.Org(ctx, org)
	var sealedSecret, sealedToken string
	err = s.db.QueryRowContext(ctx, `SELECT secret, token FROM git_hooks WHERE org=$1 AND provider=$2`, org, provider).Scan(&sealedSecret, &sealedToken)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if sec, err = s.box.Open(sealedSecret, where(org, provider, "secret")); err != nil {
		return "", "", fmt.Errorf("webhook secret of %s: %w", provider, err)
	}
	if sealedToken != "" {
		if token, err = s.box.Open(sealedToken, where(org, provider, "token")); err != nil {
			return "", "", fmt.Errorf("API token of %s: %w", provider, err)
		}
	}
	return sec, token, nil
}

// Receipt is the answer to a webhook.
type Receipt struct {
	Status   string `json:"status"` // queued, duplicate, skipped
	Delivery int64  `json:"delivery,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Receive checks and queues one webhook request.
func (s *Service) Receive(ctx context.Context, org, provider string, h http.Header, body []byte) (Receipt, error) {
	ctx = tenant.Org(ctx, org)
	if !ValidProvider(provider) {
		return Receipt{}, ErrNotFound
	}
	sec, _, err := s.hookSecrets(ctx, org, provider)
	if err != nil {
		return Receipt{}, err
	}
	if !verify(provider, h, body, sec) {
		return Receipt{}, ErrSignature
	}
	m, reason, err := parse(provider, h, body)
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if m == nil {
		return Receipt{Status: "skipped", Reason: reason}, nil
	}
	// The description may carry secrets: mask it before it is stored.
	m.Title = redact.Text(m.Title, s.redact).Text
	m.Body = redact.Text(m.Body, s.redact).Text
	if s.onPR != nil {
		if err := s.onPR(ctx, org, *m); err != nil {
			s.log.Warn("pull request not linked to cards", "org", org, "pr", m.Key(), "err", err)
		}
	}
	if m.State != StateMerged {
		return Receipt{Status: "skipped", Reason: "pull request " + m.State + ", not merged"}, nil
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return Receipt{}, err
	}
	now := s.now().Unix()
	var id int64
	err = s.db.QueryRowContext(ctx, `INSERT INTO git_deliveries(org,provider,key,repo,number,title,status,next_at,payload,received_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (org,key) DO NOTHING RETURNING id`,
		org, provider, m.Key(), m.Repo, m.Number, trim(m.Title, 300), StatusPending, now, payload, now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Receipt{Status: "duplicate", Reason: "this merge was already received"}, nil
	}
	if err != nil {
		return Receipt{}, err
	}
	s.Wake()
	return Receipt{Status: "queued", Delivery: id}, nil
}

// Wake makes the worker look at the queue now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Delivery is one merge received.
type Delivery struct {
	ID          int64     `json:"id"`
	Provider    string    `json:"provider"`
	Repo        string    `json:"repo"`
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Project     string    `json:"project,omitempty"`
	Status      string    `json:"status"`
	Attempts    int       `json:"attempts"`
	Error       string    `json:"error,omitempty"`
	Note        string    `json:"note,omitempty"`
	ItemID      string    `json:"item_id,omitempty"`
	URL         string    `json:"url,omitempty"`
	ReceivedAt  time.Time `json:"received_at"`
	ProcessedAt time.Time `json:"processed_at,omitzero"`
}

// Deliveries lists the organization's latest deliveries, newest first.
func (s *Service) Deliveries(ctx context.Context, org string, limit int) ([]Delivery, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, provider, repo, number, title, project, status, attempts, error, note, item_id,
		COALESCE(payload->>'url',''), received_at, processed_at FROM git_deliveries WHERE org=$1 ORDER BY received_at DESC, id DESC LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		var rec, proc int64
		if err := rows.Scan(&d.ID, &d.Provider, &d.Repo, &d.Number, &d.Title, &d.Project, &d.Status, &d.Attempts, &d.Error, &d.Note,
			&d.ItemID, &d.URL, &rec, &proc); err != nil {
			return nil, err
		}
		d.ReceivedAt = time.Unix(rec, 0).UTC()
		if proc > 0 {
			d.ProcessedAt = time.Unix(proc, 0).UTC()
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Retry queues a delivery again: one that failed, or that was ignored
// before its repository was linked to a project.
func (s *Service) Retry(ctx context.Context, org string, id int64) error {
	ctx = tenant.Org(ctx, org)
	res, err := s.db.ExecContext(ctx, `UPDATE git_deliveries SET status=$1, attempts=0, next_at=0, error=''
		WHERE org=$2 AND id=$3 AND status IN ($4,$5)`, StatusPending, org, id, StatusFailed, StatusIgnored)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: delivery %d is not failed or ignored", ErrInvalid, id)
	}
	s.Wake()
	return nil
}

// Run works the queue until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if _, err := s.ProcessPending(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("git deliveries: queue failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// ProcessPending summarizes the deliveries that are due and returns how
// many it handled.
func (s *Service) ProcessPending(ctx context.Context) (int, error) {
	ctx = tenant.All(ctx, tenant.Worker)
	n := 0
	for {
		var id int64
		var org string
		err := s.db.QueryRowContext(ctx, `UPDATE git_deliveries SET attempts=attempts+1, next_at=$1
			WHERE id = (SELECT id FROM git_deliveries WHERE status=$2 AND next_at<=$3 ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id, org`, s.now().Add(10*time.Minute).Unix(), StatusPending, s.now().Unix()).Scan(&id, &org)
		if errors.Is(err, sql.ErrNoRows) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		n++
		if err := s.process(ctx, org, id); err != nil {
			if ctx.Err() != nil {
				return n, ctx.Err()
			}
			s.fail(ctx, id, err)
		}
	}
}

func (s *Service) fail(ctx context.Context, id int64, cause error) {
	var attempts int
	if err := s.db.QueryRowContext(ctx, `SELECT attempts FROM git_deliveries WHERE id=$1`, id).Scan(&attempts); err != nil {
		s.log.Warn("git delivery failed", "id", id, "err", cause)
		return
	}
	status, next := StatusPending, s.now().Add(time.Duration(1<<attempts)*time.Minute).Unix()
	if attempts >= maxAttempts {
		status = StatusFailed
	}
	s.log.Warn("git delivery failed", "id", id, "attempt", attempts, "err", cause)
	s.db.ExecContext(ctx, `UPDATE git_deliveries SET status=$1, next_at=$2, error=$3 WHERE id=$4`, status, next, trim(cause.Error(), 500), id)
}

func (s *Service) process(ctx context.Context, org string, id int64) error {
	ctx = tenant.Org(ctx, org)
	var provider string
	var raw []byte
	if err := s.db.QueryRowContext(ctx, `SELECT provider, payload FROM git_deliveries WHERE id=$1`, id).Scan(&provider, &raw); err != nil {
		return err
	}
	var m MergedPR
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	project, err := s.project(org, m.Repo)
	if err != nil {
		return err
	}
	if project == "" {
		_, err := s.db.ExecContext(ctx, `UPDATE git_deliveries SET status=$1, note=$2, processed_at=$3 WHERE id=$4`, StatusIgnored,
			"repository "+m.Repo+" is not linked to a project: add it to one, then retry", s.now().Unix(), id)
		return err
	}
	var notes []string
	_, token, err := s.hookSecrets(ctx, org, provider)
	if err != nil && !errors.Is(err, ErrNotFound) {
		notes = append(notes, err.Error())
	}
	files, err := s.files(ctx, m, token)
	if err != nil {
		notes = append(notes, "changed files not read: "+err.Error())
	} else if files == nil && m.FilesAPI != "" && token == "" && provider != GitHub {
		notes = append(notes, "no API token: changed files not read")
	}
	title, body, how := s.summarize(ctx, org, m, files)
	notes = append(notes, how)

	paths := make([]string, 0, len(files))
	for _, f := range files {
		if len(paths) == maxFiles {
			break
		}
		paths = append(paths, f.Path)
	}
	p := identity.Principal{Org: org, UserID: Actor, Name: "Git webhook", Kind: identity.KindService, OrgRole: identity.RoleMember,
		Projects: map[string]string{project: identity.ProjectContributor}, Scopes: []string{identity.ScopeMemoryWrite}}
	res, err := s.mem.Record(ctx, p, memory.Input{Kind: "pr_summary", Project: project, Visibility: memory.VisibilityOrg,
		Title: title, Body: body, Confidence: 0.8,
		Provenance: memory.Provenance{Client: provider, PRURL: m.URL, CommitSHA: m.MergeSHA, CardID: cardID(m), Files: paths}})
	if err != nil {
		return err
	}
	if res.Outcome == memory.Duplicate {
		notes = append(notes, "the same summary already existed")
	}
	if err := s.mem.RecordFileChanges(ctx, org, project, m.URL, fileChanges(files)); err != nil {
		notes = append(notes, "changed files not kept for the curation: "+err.Error())
	}
	// The description is in memory now (masked); the queue keeps only what
	// lists and links need.
	m.Body = ""
	slim, _ := json.Marshal(m)
	_, err = s.db.ExecContext(ctx, `UPDATE git_deliveries SET status=$1, project=$2, item_id=$3, note=$4, error='', payload=$5, processed_at=$6 WHERE id=$7`,
		StatusDone, project, res.Item.ID, trim(strings.Join(notes, "; "), 500), slim, s.now().Unix(), id)
	return err
}

// fileChanges are what the weekly curation needs to find knowledge about
// code that moved: a renamed file counts as its old name, renamed.
func fileChanges(files []File) []memory.FileChange {
	out := make([]memory.FileChange, 0, len(files))
	for _, f := range files {
		c := memory.FileChange{Path: f.Path, Change: f.Status, Lines: f.Additions + f.Deletions}
		if f.Status == "renamed" {
			if f.OldPath == "" {
				continue
			}
			c.Path = f.OldPath
		}
		out = append(out, c)
	}
	return out
}

func trim(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
