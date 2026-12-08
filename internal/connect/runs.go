package connect

import (
	"context"
	"errors"
	"github.com/phmotad/fireguild/internal/tenant"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// ErrApprovalInCode: a tool that asks the person runs only when called
// directly, never from Code Mode.
var ErrApprovalInCode = errors.New("this tool asks the person before each call, so it cannot run inside code: call it directly")

// maxRunCode bounds the code kept in the record.
const maxRunCode = 64 << 10

// Run is one Code Mode run, for the record.
type Run struct {
	ID         string    `json:"id"`
	User       string    `json:"user"`
	Client     string    `json:"client,omitempty"`
	Project    string    `json:"project,omitempty"`
	Code       string    `json:"code"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	Calls      int       `json:"calls"`
	DurationMS int64     `json:"duration_ms"`
	At         time.Time `json:"at"`
}

// CodeTools lists the tools the principal may call from code: the live,
// granted ones that do not ask first.
func (s *Service) CodeTools(ctx context.Context, p identity.Principal) ([]Tool, error) {
	ctx = tenant.Org(ctx, p.Org)
	all, err := s.Usable(ctx, p)
	if err != nil {
		return nil, err
	}
	out := []Tool{}
	for _, t := range all {
		if t.Policy != PolicyApprove {
			out = append(out, t)
		}
	}
	return out, nil
}

// StartRun records a run before it starts, so the code is kept even if
// the hub stops during it.
func (s *Service) StartRun(ctx context.Context, p identity.Principal, client, code string) (string, error) {
	ctx = tenant.Org(ctx, p.Org)
	id := randomString()
	if len(code) > maxRunCode {
		code = code[:maxRunCode]
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO code_runs(id, org, user_id, token_id, client, project, code, status, at) VALUES($1,$2,$3,$4,$5,$6,$7,'running',$8)`,
		id, p.Org, p.UserID, p.TokenID, truncate(client, 100), p.Project, truncate(code, maxRunCode), s.now().Unix())
	return id, err
}

// FinishRun records how a run ended.
func (s *Service) FinishRun(ctx context.Context, org, id, errMsg string, calls int, duration time.Duration) error {
	ctx = tenant.Org(ctx, org)
	status := "ok"
	if errMsg != "" {
		status = "error"
	}
	_, err := s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE code_runs SET status = $1, error = $2, calls = $3, duration_ms = $4 WHERE id = $5`,
		status, truncate(errMsg, 500), calls, duration.Milliseconds(), id)
	return err
}

// Runs lists an organization's recent runs, newest first.
func (s *Service) Runs(ctx context.Context, org string, limit int) ([]Run, error) {
	ctx = tenant.Org(ctx, org)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, client, project, code, status, error, calls, duration_ms, at FROM code_runs
		WHERE org = $1 ORDER BY at DESC, id LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var at int64
		if err := rows.Scan(&r.ID, &r.User, &r.Client, &r.Project, &r.Code, &r.Status, &r.Error, &r.Calls, &r.DurationMS, &at); err != nil {
			return nil, err
		}
		r.At = time.Unix(at, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}
