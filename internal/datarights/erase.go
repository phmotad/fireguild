package datarights

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/tenant"
)

// Report says what an erasure removed and what it kept under a pseudonym.
type Report struct {
	User string `json:"user"`
	// Pseudonym replaces the person's id where the team keeps the work.
	// It is random: the id cannot be found back from it.
	Pseudonym string         `json:"pseudonym"`
	Orgs      []string       `json:"orgs"`
	Deleted   map[string]int `json:"deleted"`
	Renamed   map[string]int `json:"pseudonymized"`
	Skills    []string       `json:"personal_skills_removed,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
}

// deletes remove what is the person's own: raw sessions, their notes and
// session summaries, feedback, credentials, approvals and code runs.
// $1 is the person's id. Order matters: edges before the items they name.
var deletes = []struct{ name, col, q string }{
	{"memory_edges", "", `DELETE FROM memory_edges WHERE (src_type = 'memory' AND src_id IN (SELECT id FROM erased_items))
		OR (dst_type = 'memory' AND dst_id IN (SELECT id FROM erased_items))
		OR (dst_type = 'session' AND dst_id IN (SELECT session_id FROM memory_events WHERE user_id = $1))`},
	{"memory_items", "", `DELETE FROM memory_items WHERE id IN (SELECT id FROM erased_items)`},
	{"memory_events", "user_id", `DELETE FROM memory_events WHERE user_id = $1`},
	{"memory_feedback", "user_id", `DELETE FROM memory_feedback WHERE user_id = $1`},
	{"memory_eval_cases", "user_id", `DELETE FROM memory_eval_cases WHERE user_id = $1`},
	{"card_links", "", `DELETE FROM card_links WHERE kind = 'session' AND actor = $1`},
	{"code_runs", "user_id", `DELETE FROM code_runs WHERE user_id = $1`},
	{"connector_approvals", "user_id", `DELETE FROM connector_approvals WHERE user_id = $1`},
	{"connector_accounts", "user_id", `DELETE FROM connector_accounts WHERE user_id = $1`},
	{"connector_oauth_states", "user_id", `DELETE FROM connector_oauth_states WHERE user_id = $1`},
	{"connector_grants", "subject", `DELETE FROM connector_grants WHERE kind = 'user' AND subject = $1`},
	{"project_grants", "subject", `DELETE FROM project_grants WHERE subject_kind = 'user' AND subject = $1`},
	{"oauth_codes", "user_id", `DELETE FROM oauth_codes WHERE user_id = $1`},
	{"tokens", "user_id", `DELETE FROM tokens WHERE user_id = $1`},
	{"login_failures", "", `DELETE FROM login_failures WHERE key = 'account:' || lower($1)`},
	// Memberships, team memberships, web sessions and invites go with it.
	{"users", "", `DELETE FROM users WHERE id = $1`},
}

// renames keep the team's work and put the pseudonym ($2) in place of the
// person ($1): the decisions, cards and runs stay, without saying who.
var renames = []struct{ table, col string }{
	{"memory_items", "created_by"}, {"memory_items", "owner"},
	{"memory_edges", "created_by"},
	{"memory_eval_cases", "created_by"}, {"memory_eval_runs", "run_by"},
	{"cards", "created_by"}, {"cards", "updated_by"},
	{"card_activity", "actor"}, {"card_links", "actor"},
	{"connector_calls", "user_id"},
	{"connector_grants", "created_by"}, {"connector_profiles", "updated_by"},
	{"connectors", "created_by"}, {"connectors", "updated_by"},
	{"consolidation_runs", "started_by"}, {"curation_runs", "started_by"},
	{"curation_proposals", "decided_by"},
	{"git_hooks", "updated_by"}, {"llm_providers", "updated_by"},
	{"session_visibility", "updated_by"},
}

// PersonColumns are the columns, by table, that name a person; Erase
// handles each of them (a test keeps the list complete).
func PersonColumns() map[string][]string {
	out := map[string][]string{}
	for _, r := range renames {
		out[r.table] = append(out[r.table], r.col)
	}
	for _, d := range deletes {
		if d.col != "" {
			out[d.name] = append(out[d.name], d.col)
		}
	}
	// Deleted with the account (ON DELETE CASCADE), or cleared.
	for t, c := range map[string]string{"members": "user_id", "team_members": "user_id", "web_sessions": "user_id", "invites": "user_id",
		"cards": "assignee", "memory_versions": "changed_by"} {
		out[t] = append(out[t], c)
	}
	return out
}

// ErrConfirm: an erasure is asked for by naming the person twice.
var ErrConfirm = errors.New("confirm with the same user id")

// Erase removes a person from the instance for good, at their request
// (LGPD art. 18, GDPR art. 17). What is theirs goes: their account,
// memberships and tokens, raw session events, working notes, session
// summaries and private memory, feedback, credentials, approvals and code
// runs, and their personal skills. The team's work stays under a random
// pseudonym: shared decisions and facts, cards, runs and calls. Text the
// person wrote inside shared items is kept as written.
func Erase(ctx context.Context, cfg *config.Config, st *store.Store, user, confirm string) (Report, error) {
	r := Report{User: user, Deleted: map[string]int{}, Renamed: map[string]int{}}
	if user == "" || confirm != user {
		return r, ErrConfirm
	}
	u, err := st.GetUser(user)
	if err != nil {
		return r, err
	}
	if u.Superadmin {
		users, err := st.ListUsers()
		if err != nil {
			return r, err
		}
		others := 0
		for _, o := range users {
			if o.Superadmin && !o.Disabled && o.ID != user {
				others++
			}
		}
		if others == 0 {
			return r, errors.New("this is the last superadmin: make someone else superadmin first")
		}
	}
	orgs, err := st.UserOrgs(user)
	if err != nil {
		return r, err
	}
	for _, m := range orgs {
		r.Orgs = append(r.Orgs, m.Org)
		if m.Role != "owner" {
			continue
		}
		members, err := st.ListMembers(m.Org)
		if err != nil {
			return r, err
		}
		owners := 0
		for _, o := range members {
			if o.Role == "owner" && o.UserID != user {
				owners++
			}
		}
		if owners == 0 {
			return r, fmt.Errorf("%s is the last owner of %s: name another owner first", user, m.Org)
		}
	}
	b := make([]byte, 6)
	rand.Read(b)
	r.Pseudonym = "erased-" + hex.EncodeToString(b)

	ctx = tenant.All(ctx, tenant.Admin)
	tx, err := st.DB().BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	// What the person's own items are: working notes and session summaries
	// they wrote, and anything private to them.
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE erased_items ON COMMIT DROP AS
		SELECT id FROM memory_items WHERE owner = $1 AND (visibility = 'private' OR layer IN ('working', 'episodic'))`, user); err != nil {
		return r, err
	}
	n := func(res sql.Result) int { c, _ := res.RowsAffected(); return int(c) }
	for _, d := range deletes {
		var args []any
		if strings.Contains(d.q, "$1") {
			args = append(args, user)
		}
		res, err := tx.ExecContext(ctx, d.q, args...)
		if err != nil {
			return r, fmt.Errorf("erase %s: %w", d.name, err)
		}
		if c := n(res); c > 0 {
			r.Deleted[d.name] += c
		}
	}
	for _, rn := range renames {
		res, err := tx.ExecContext(ctx, `UPDATE `+quoteIdent(rn.table)+` SET `+quoteIdent(rn.col)+` = $2 WHERE `+quoteIdent(rn.col)+` = $1`, user, r.Pseudonym)
		if err != nil {
			return r, fmt.Errorf("pseudonymize %s.%s: %w", rn.table, rn.col, err)
		}
		if c := n(res); c > 0 {
			r.Renamed[rn.table+"."+rn.col] += c
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE cards SET assignee = '' WHERE assignee = $1`, user)
	if err != nil {
		return r, err
	}
	if c := n(res); c > 0 {
		r.Renamed["cards.assignee"] = c
	}
	res, err = tx.ExecContext(ctx, `UPDATE memory_versions SET changed_by = $2 WHERE changed_by = $1`, user, r.Pseudonym)
	if err != nil {
		return r, err
	}
	if c := n(res); c > 0 {
		r.Renamed["memory_versions.changed_by"] = c
	}
	if err := tx.Commit(); err != nil {
		return r, err
	}

	// Files: proposal records name their author and reviewer; personal
	// skills live under users/<id> in each skills repository.
	for _, m := range orgs {
		if err := renameInProposals(cfg.ProposalsDir(m.Org), user, r.Pseudonym); err != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s proposals: %v", m.Org, err))
		}
		removed, err := removePersonalSkills(cfg.SkillsRepo(m.Org), user)
		if err != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s personal skills: %v", m.Org, err))
		}
		if removed {
			r.Skills = append(r.Skills, m.Org)
		}
	}
	return r, nil
}

func renameInProposals(dir, user, pseudonym string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var rec map[string]any
		if json.Unmarshal(b, &rec) != nil {
			continue
		}
		changed := false
		for _, k := range []string{"author", "decided_by"} {
			if rec[k] == user {
				rec[k], changed = pseudonym, true
			}
		}
		if !changed {
			continue
		}
		out, err := json.MarshalIndent(rec, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(p, out, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// removePersonalSkills deletes users/<user> from the skills repository's
// main branch. Its history keeps the old commits: rewriting it, if asked,
// is manual (docs/self-host.md).
func removePersonalSkills(dir, user string) (bool, error) {
	if !isRepo(dir) || !dirExists(filepath.Join(dir, "users", user)) {
		return false, nil
	}
	repo, err := gitrepo.Open(dir)
	if err != nil {
		return false, err
	}
	branch := "erase/" + user
	if _, err := repo.CommitDir(branch, "users/"+user, nil, "Remove the personal skills of an erased person"); err != nil {
		return false, err
	}
	if _, err := repo.Merge(branch, "Erase personal skills"); err != nil {
		return false, err
	}
	_ = repo.DeleteBranch(branch)
	if repo.HasRemote() {
		if err := repo.Push(gitrepo.MainBranch); err != nil {
			return true, fmt.Errorf("removed here, not pushed to the remote: %w", err)
		}
	}
	return true, nil
}
