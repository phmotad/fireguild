package memory

import (
	"context"
	"github.com/phmotad/fireguild/internal/tenant"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Location is the time zone a working day is counted in.
func (s *Service) Location() *time.Location { return s.loc }

// DayMaterial returns what an organization's people and agents produced on
// day (YYYY-MM-DD, in the memory's time zone): the working notes of that
// day and the episodes (sessions, pull request summaries) written in it.
// It is for the consolidation, which runs as the server: it does not
// filter by visibility, and its caller must keep private material private.
func (s *Service) DayMaterial(ctx context.Context, org, day string) ([]Item, error) {
	ctx = tenant.Org(ctx, org)
	start, err := time.ParseInLocation("2006-01-02", day, s.loc)
	if err != nil {
		return nil, invalid("day must be YYYY-MM-DD")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemColumns+` FROM memory_items
		WHERE org = $1 AND status = $2 AND (
			(layer = $3 AND day = $4) OR
			(layer = $5 AND created_at >= $6 AND created_at < $7))
		ORDER BY project, owner, created_at, id`,
		org, StatusActive, LayerWorking, day, LayerEpisodic, start.Unix(), start.AddDate(0, 0, 1).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Share opens one of the principal's private items to the project or the
// organization (visibility org) or to a team. A proposal extracted from a
// person's notes is private until that person shares it; then it is a
// draft like any other, for the scope's curators to approve.
func (s *Service) Share(ctx context.Context, p identity.Principal, id, visibility, team string) (Item, error) {
	ctx = tenant.Org(ctx, p.Org)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()
	it, err := getItem(ctx, tx, id, true)
	if err != nil {
		return Item{}, err
	}
	if !canRead(p, it) {
		return Item{}, ErrNotFound
	}
	if it.Visibility != VisibilityPrivate || it.Owner != p.UserID {
		return Item{}, forbidden("only the owner shares a private item")
	}
	if it.Layer == LayerWorking {
		return Item{}, invalid("working notes stay private; record what matters from them")
	}
	team = strings.TrimSpace(team)
	switch visibility {
	case VisibilityOrg:
		team = ""
	case VisibilityTeam:
		if team == "" {
			return Item{}, invalid("team visibility needs a team")
		}
	default:
		return Item{}, invalid("share with org or team")
	}
	sc := scope{project: it.Project, team: team, visibility: visibility}
	if err := checkWrite(p, sc); err != nil {
		return Item{}, err
	}
	it.Visibility, it.Team, it.Version, it.UpdatedAt, it.CreatedBy = visibility, team, it.Version+1, s.now().UTC().Truncate(1e9), p.UserID
	if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET visibility = $1, team = $2, version = $3, updated_at = $4 WHERE id = $5`,
		visibility, team, it.Version, it.UpdatedAt.Unix(), id); err != nil {
		return Item{}, err
	}
	if err := addVersion(ctx, tx, it, "shared with "+firstOf(team, "the project")); err != nil {
		return Item{}, err
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	return getItem(ctx, s.db, id, false)
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
