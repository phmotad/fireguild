package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/phmotad/fireguild/internal/identity"
)

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const itemColumns = `id, org, project, team, owner, layer, kind, status, visibility, title, body, provenance, confidence, day,
	created_by, created_at, updated_at, last_verified_at, retrieved_count, useful_count, version, superseded_by`

func scanItem(sc interface{ Scan(...any) error }) (Item, error) {
	var it Item
	var prov []byte
	var created, updated int64
	var verified sql.NullInt64
	err := sc.Scan(&it.ID, &it.Org, &it.Project, &it.Team, &it.Owner, &it.Layer, &it.Kind, &it.Status, &it.Visibility,
		&it.Title, &it.Body, &prov, &it.Confidence, &it.Day, &it.CreatedBy, &created, &updated, &verified,
		&it.RetrievedCount, &it.UsefulCount, &it.Version, &it.SupersededBy)
	if err != nil {
		return it, err
	}
	if len(prov) > 0 {
		if err := json.Unmarshal(prov, &it.Provenance); err != nil {
			return it, err
		}
	}
	it.CreatedAt = fromUnix(sql.NullInt64{Int64: created, Valid: true})
	it.UpdatedAt = fromUnix(sql.NullInt64{Int64: updated, Valid: true})
	it.LastVerifiedAt = fromUnix(verified)
	return it, nil
}

func getItem(ctx context.Context, q querier, id string, lock bool) (Item, error) {
	query := `SELECT ` + itemColumns + ` FROM memory_items WHERE id = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	it, err := scanItem(q.QueryRowContext(ctx, query, id))
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	return it, err
}

// Detail is an item with its history and links.
type Detail struct {
	Item     Item      `json:"item"`
	Versions []Version `json:"versions"`
	Edges    []Edge    `json:"edges"`
}

// Get returns an item the principal can see, with versions and edges.
// Items out of reach are reported as not found.
func (s *Service) Get(ctx context.Context, p identity.Principal, id string) (Detail, error) {
	it, err := getItem(ctx, s.db, id, false)
	if err != nil {
		return Detail{}, err
	}
	if !canRead(p, it) {
		return Detail{}, ErrNotFound
	}
	d := Detail{Item: it}
	rows, err := s.db.QueryContext(ctx, `SELECT version, title, body, status, changed_by, changed_at, reason
		FROM memory_versions WHERE item_id = $1 ORDER BY version DESC`, id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var v Version
		var at int64
		if err := rows.Scan(&v.Version, &v.Title, &v.Body, &v.Status, &v.ChangedBy, &at, &v.Reason); err != nil {
			rows.Close()
			return d, err
		}
		v.ChangedAt = fromUnix(sql.NullInt64{Int64: at, Valid: true})
		d.Versions = append(d.Versions, v)
	}
	rows.Close()
	if d.Edges, err = s.edges(ctx, p, id); err != nil {
		return d, err
	}
	return d, rows.Err()
}

// edges lists an item's links, leaving out memory items the principal
// cannot see.
func (s *Service) edges(ctx context.Context, p identity.Principal, id string) ([]Edge, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT src_type, src_id, rel, dst_type, dst_id, created_by, created_at FROM memory_edges
		WHERE org = $1 AND ((src_type = 'memory' AND src_id = $2) OR (dst_type = 'memory' AND dst_id = $2))
		ORDER BY created_at, rel`, p.Org, id)
	if err != nil {
		return nil, err
	}
	var all []Edge
	for rows.Next() {
		var e Edge
		var at int64
		if err := rows.Scan(&e.SrcType, &e.SrcID, &e.Rel, &e.DstType, &e.DstID, &e.CreatedBy, &at); err != nil {
			rows.Close()
			return nil, err
		}
		e.CreatedAt = fromUnix(sql.NullInt64{Int64: at, Valid: true})
		all = append(all, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := all[:0]
	for _, e := range all {
		other, typ := e.DstID, e.DstType
		if e.DstType == NodeMemory && e.DstID == id {
			other, typ = e.SrcID, e.SrcType
		}
		if typ == NodeMemory && other != id {
			o, err := getItem(ctx, s.db, other, false)
			if err != nil || !canRead(p, o) {
				continue
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func itemScope(it Item) scope {
	return scope{project: it.Project, team: it.Team, visibility: it.Visibility}
}

// canEdit: the author, or whoever curates the item's scope.
func canEdit(p identity.Principal, it Item) error {
	if !canRead(p, it) {
		return ErrNotFound
	}
	if err := checkWrite(p, itemScope(it)); err != nil {
		return err
	}
	if it.CreatedBy != p.UserID && !maintains(p, itemScope(it)) {
		return forbidden("only the author or a maintainer of the item's scope can change it")
	}
	return nil
}

// Update replaces an item's title and body, keeping the old text as a
// version. It passes the same masking and size checks as Record.
func (s *Service) Update(ctx context.Context, p identity.Principal, id, title, body, reason string) (Result, error) {
	res := Result{Outcome: Created}
	cur, err := getItem(ctx, s.db, id, false)
	if err != nil {
		return res, err
	}
	if err := canEdit(p, cur); err != nil {
		return res, err
	}
	if cur.Layer == LayerWorking {
		return res, invalid("working notes are appended to, not edited")
	}
	title, body, err = s.clean(title, body, MaxBody, &res)
	if err != nil {
		return res, err
	}
	chunks := chunk(title, body)
	vecs, model := s.embedChunks(ctx, cur.Org, chunks, &res)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	it, err := getItem(ctx, tx, id, true)
	if err != nil {
		return res, err
	}
	it.Title, it.Body, it.Version, it.UpdatedAt = title, body, it.Version+1, s.now().UTC().Truncate(1e9)
	it.CreatedBy = p.UserID // the version's author
	if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET title = $1, body = $2, content_hash = $3, version = $4, updated_at = $5 WHERE id = $6`,
		title, body, contentHash(it.Kind, title, body), it.Version, it.UpdatedAt.Unix(), id); err != nil {
		return res, err
	}
	if err := addVersion(ctx, tx, it, strings.TrimSpace(reason)); err != nil {
		return res, err
	}
	if err := writeChunks(ctx, tx, it, chunks, vecs, model); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Item, _ = getItem(ctx, s.db, id, false)
	return res, nil
}

// SetStatus moves an item through its life cycle. Approving a draft,
// reviewing and archiving others' items is for maintainers of the scope;
// authors may archive their own items.
func (s *Service) SetStatus(ctx context.Context, p identity.Principal, id, status, reason string) (Item, error) {
	if !ValidStatus(status) {
		return Item{}, invalid("unknown status %q", status)
	}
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
	own := it.CreatedBy == p.UserID && status == StatusArchived
	if !own && !maintains(p, itemScope(it)) {
		return Item{}, forbidden("changing the status needs a maintainer of the item's scope")
	}
	if it.Status == status {
		return it, nil
	}
	it.Status, it.Version, it.UpdatedAt, it.CreatedBy = status, it.Version+1, s.now().UTC().Truncate(1e9), p.UserID
	if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET status = $1, version = $2, updated_at = $3 WHERE id = $4`,
		status, it.Version, it.UpdatedAt.Unix(), id); err != nil {
		return Item{}, err
	}
	if err := addVersion(ctx, tx, it, strings.TrimSpace(reason)); err != nil {
		return Item{}, err
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	return getItem(ctx, s.db, id, false)
}

// Link adds a typed edge from an item the principal may edit to another
// node: a memory item it can see, or a commit, file, card, PR or entity.
func (s *Service) Link(ctx context.Context, p identity.Principal, src, rel, dstType, dstID string) error {
	if !ValidRelation(rel) {
		return invalid("unknown relation %q", rel)
	}
	dstType, dstID = strings.TrimSpace(dstType), strings.TrimSpace(dstID)
	if dstType == "" || dstID == "" {
		return invalid("the target needs a type and an id")
	}
	it, err := getItem(ctx, s.db, src, false)
	if err != nil {
		return err
	}
	if err := canEdit(p, it); err != nil {
		return err
	}
	if dstType == NodeMemory {
		dst, err := getItem(ctx, s.db, dstID, false)
		if err != nil || !canRead(p, dst) {
			return ErrNotFound
		}
		if dst.ID == it.ID {
			return invalid("an item cannot link to itself")
		}
		if rel == "supersedes" {
			if err := canEdit(p, dst); err != nil {
				return fmt.Errorf("superseding archives %s: %w", dst.ID, err)
			}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := addEdge(ctx, tx, it.Org, NodeMemory, it.ID, rel, dstType, dstID, p.UserID, s.now().Unix()); err != nil {
		return err
	}
	if rel == "supersedes" && dstType == NodeMemory {
		if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET superseded_by = $1, status = $2, updated_at = $3 WHERE id = $4 AND org = $5`,
			it.ID, StatusArchived, s.now().Unix(), dstID, it.Org); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- Working notes ----

// AppendWorking adds a timestamped entry to the principal's working note
// for today in project ("" for none), creating it on the first entry.
// Working notes are private to their owner.
func (s *Service) AppendWorking(ctx context.Context, p identity.Principal, project, text string) (Result, error) {
	res := Result{Outcome: Created}
	project = strings.TrimSpace(project)
	if project == "" {
		project = p.PinnedProject
	}
	if project != "" && p.ProjectRole(project) == "" {
		return res, forbidden("you have no access to project %s", project)
	}
	if p.PinnedProject != "" && project != p.PinnedProject {
		return res, forbidden("this token is pinned to project %s", p.PinnedProject)
	}
	now := s.now().In(s.loc)
	day := now.Format("2006-01-02")
	title := "Working notes " + day
	if project != "" {
		title += " · " + project
	}
	_, entry, err := s.clean(title, text, MaxBody, &res)
	if err != nil {
		return res, err
	}
	entry = "**" + now.Format("15:04") + "** " + entry

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM memory_items WHERE org = $1 AND owner = $2 AND project = $3 AND day = $4 AND layer = 'working' FOR UPDATE`,
		p.Org, p.UserID, project, day).Scan(&id)
	var it Item
	switch {
	case errors.Is(err, sql.ErrNoRows):
		it = Item{ID: newID(), Org: p.Org, Project: project, Owner: p.UserID, Layer: LayerWorking, Kind: "note", Status: StatusActive,
			Visibility: VisibilityPrivate, Title: title, Body: entry, Provenance: Provenance{Actor: p.UserID, At: now.Unix()},
			Confidence: 0.5, Day: day, CreatedBy: p.UserID, CreatedAt: now.UTC().Truncate(1e9), UpdatedAt: now.UTC().Truncate(1e9), Version: 1}
		if err := insertItem(ctx, tx, it, contentHash(it.Kind, title, entry)); err != nil {
			return res, err
		}
	case err != nil:
		return res, err
	default:
		if it, err = getItem(ctx, tx, id, false); err != nil {
			return res, err
		}
		if len(it.Body)+len(entry) > MaxWorkingNote {
			return res, fmt.Errorf("%w: today's working note is full (%d bytes); record what matters as decisions or facts", ErrRejected, MaxWorkingNote)
		}
		it.Body += "\n\n" + entry
		it.UpdatedAt = now.UTC().Truncate(1e9)
		if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET body = $1, content_hash = $2, updated_at = $3 WHERE id = $4`,
			it.Body, contentHash(it.Kind, it.Title, it.Body), it.UpdatedAt.Unix(), it.ID); err != nil {
			return res, err
		}
	}
	if err := s.rechunk(ctx, tx, it); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Item = it
	return res, nil
}

// rechunk rewrites an item's chunks, keeping the rows (and vectors) of
// chunks whose text did not change, so appending to a note only embeds the
// new part. New chunks get their vectors from the backfill.
func (s *Service) rechunk(ctx context.Context, tx *sql.Tx, it Item) error {
	chunks := chunk(it.Title, it.Body)
	rows, err := tx.QueryContext(ctx, `SELECT ord, title, text FROM memory_chunks WHERE item_id = $1`, it.ID)
	if err != nil {
		return err
	}
	old := map[int]piece{}
	for rows.Next() {
		var ord int
		var c piece
		if err := rows.Scan(&ord, &c.title, &c.text); err != nil {
			rows.Close()
			return err
		}
		old[ord] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for ord, c := range chunks {
		if o, ok := old[ord]; ok && o == c {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM memory_chunks WHERE item_id = $1 AND ord = $2`, it.ID, ord); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_chunks(item_id, org, ord, title, text) VALUES($1,$2,$3,$4,$5)`,
			it.ID, it.Org, ord, c.title, c.text); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM memory_chunks WHERE item_id = $1 AND ord >= $2`, it.ID, len(chunks))
	return err
}

// Working returns the principal's working note for a day (YYYY-MM-DD,
// default today) in a project.
func (s *Service) Working(ctx context.Context, p identity.Principal, project, day string) (Item, error) {
	if day == "" {
		day = s.now().In(s.loc).Format("2006-01-02")
	}
	if project == "" {
		project = p.PinnedProject
	}
	it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM memory_items
		WHERE org = $1 AND owner = $2 AND project = $3 AND day = $4 AND layer = 'working'`, p.Org, p.UserID, project, day))
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	if err == nil && !canRead(p, it) {
		return Item{}, ErrNotFound
	}
	return it, err
}
