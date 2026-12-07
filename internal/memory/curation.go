package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// The weekly curation (docs/spec/06-curadoria.md, level 3) reads memory as
// the server. The functions below do not filter by visibility; they never
// return private items, and their caller keeps each scope apart.

// curatable is the SQL condition, on alias a, for items the weekly curation
// looks at: active knowledge that people other than its owner can see.
func curatable(a string) string {
	return a + ".layer = 'semantic' AND " + a + ".status = 'active' AND " + a + ".visibility <> 'private'"
}

// sameScope says two aliased items are seen by the same people.
func sameScope(a, b string) string {
	return a + ".project = " + b + ".project AND " + a + ".visibility = " + b + ".visibility AND " + a + ".team = " + b + ".team"
}

func scanItems(rows *sql.Rows) ([]Item, error) {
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

// Curatable returns an organization's active, shared knowledge with the
// hash of each item's text (which changes when the text does).
func (s *Service) Curatable(ctx context.Context, org string, ids []string) ([]Item, map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixed("a", itemColumns)+`, a.content_hash FROM memory_items a
		WHERE a.org = $1 AND a.id = ANY($2) AND `+curatable("a")+` ORDER BY a.created_at, a.id`, org, ids)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []Item
	hashes := map[string]string{}
	for rows.Next() {
		var hash string
		it, err := scanItemWith(rows, &hash)
		if err != nil {
			return nil, nil, err
		}
		hashes[it.ID] = hash
		out = append(out, it)
	}
	return out, hashes, rows.Err()
}

// SimilarPairs returns pairs of curatable items in the same scope whose
// embeddings (of the first chunk) are at least min similar, most similar
// first. Without embeddings it returns nothing.
func (s *Service) SimilarPairs(ctx context.Context, org string, min float64, limit int) ([][2]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, b.id FROM (
		SELECT ia.id AS a, ib.id AS b, CASE WHEN ca.dims = cb.dims THEN ca.embedding <=> cb.embedding END AS dist
		FROM memory_chunks ca
		JOIN memory_chunks cb ON cb.org = ca.org AND cb.item_id > ca.item_id AND cb.ord = 0 AND cb.embedding IS NOT NULL
			AND cb.dims = ca.dims AND cb.model = ca.model
		JOIN memory_items ia ON ia.id = ca.item_id
		JOIN memory_items ib ON ib.id = cb.item_id
		WHERE ca.org = $1 AND ca.ord = 0 AND ca.embedding IS NOT NULL AND `+curatable("ia")+` AND `+curatable("ib")+` AND `+sameScope("ia", "ib")+`
	) p JOIN memory_items a ON a.id = p.a JOIN memory_items b ON b.id = p.b
	WHERE p.dist IS NOT NULL AND 1 - p.dist >= $2 ORDER BY p.dist LIMIT $3`, org, min, limit)
	if err != nil {
		return nil, err
	}
	return scanPairs(rows)
}

// FilePairs returns pairs of curatable items in the same scope that name
// the same file.
func (s *Service) FilePairs(ctx context.Context, org string, limit int) ([][2]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ia.id, ib.id FROM memory_edges ea
		JOIN memory_edges eb ON eb.org = ea.org AND eb.rel = 'touches_file' AND eb.src_type = 'memory' AND eb.dst_type = 'file'
			AND eb.dst_id = ea.dst_id AND eb.src_id > ea.src_id
		JOIN memory_items ia ON ia.id = ea.src_id
		JOIN memory_items ib ON ib.id = eb.src_id
		WHERE ea.org = $1 AND ea.rel = 'touches_file' AND ea.src_type = 'memory' AND ea.dst_type = 'file'
			AND `+curatable("ia")+` AND `+curatable("ib")+` AND `+sameScope("ia", "ib")+`
		ORDER BY ia.id, ib.id LIMIT $2`, org, limit)
	if err != nil {
		return nil, err
	}
	return scanPairs(rows)
}

func scanPairs(rows *sql.Rows) ([][2]string, error) {
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Aged returns curatable items below a confidence that nobody retrieved,
// received in a context pack, verified or changed since before.
func (s *Service) Aged(ctx context.Context, org string, before time.Time, below float64, limit int) ([]Item, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixed("a", itemColumns)+` FROM memory_items a
		WHERE a.org = $1 AND `+curatable("a")+` AND a.confidence < $2
			AND GREATEST(a.created_at, a.updated_at, a.last_retrieved_at, COALESCE(a.last_verified_at, 0)) < $3
		ORDER BY a.created_at, a.id LIMIT $4`, org, below, before.Unix(), limit)
	if err != nil {
		return nil, err
	}
	return scanItems(rows)
}

// FileChange is a change to one file of a repository linked to a project.
type FileChange struct {
	Path   string
	Change string // added, modified, removed, renamed (Path is the old name)
	Lines  int
}

// RecordFileChanges keeps the files a merged pull request changed, for the
// weekly curation to find knowledge about code that moved.
func (s *Service) RecordFileChanges(ctx context.Context, org, project, prURL string, changes []FileChange) error {
	if project == "" || len(changes) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := s.now().Unix()
	for _, c := range changes {
		path := strings.TrimPrefix(strings.TrimSpace(c.Path), "./")
		if path == "" || c.Change == "added" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO repo_file_changes(org, project, path, change, lines, pr_url, at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			org, project, path, c.Change, c.Lines, prURL, at); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CodeChange is a file an item names that was removed, renamed or changed
// a lot after the item was last written or verified.
type CodeChange struct {
	Item  Item
	Path  string
	Gone  bool // removed or renamed
	Lines int
	PRURL string // the latest pull request that changed it
}

// ChangedCode returns curatable project items whose files were removed or
// renamed, or changed by at least minLines lines, since the item was last
// written or verified.
func (s *Service) ChangedCode(ctx context.Context, org string, minLines, limit int) ([]CodeChange, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixed("a", itemColumns)+`, e.dst_id,
			bool_or(c.change IN ('removed', 'renamed')), COALESCE(SUM(c.lines), 0), (array_agg(c.pr_url ORDER BY c.at DESC))[1]
		FROM memory_items a
		JOIN memory_edges e ON e.org = a.org AND e.src_type = 'memory' AND e.src_id = a.id AND e.rel = 'touches_file' AND e.dst_type = 'file'
		JOIN repo_file_changes c ON c.org = a.org AND c.project = a.project AND c.path = e.dst_id
			AND c.at > GREATEST(a.updated_at, COALESCE(a.last_verified_at, 0))
		WHERE a.org = $1 AND a.project <> '' AND `+curatable("a")+`
		GROUP BY a.id, e.dst_id
		HAVING bool_or(c.change IN ('removed', 'renamed')) OR SUM(c.lines) >= $2
		ORDER BY a.id, e.dst_id LIMIT $3`, org, minLines, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CodeChange
	for rows.Next() {
		var c CodeChange
		it, err := scanItemWith(rows, &c.Path, &c.Gone, &c.Lines, &c.PRURL)
		if err != nil {
			return nil, err
		}
		c.Item = it
		out = append(out, c)
	}
	return out, rows.Err()
}

// Promotable is knowledge seen in several sessions, pull requests or days
// of notes: a candidate to become a rule.
type Promotable struct {
	Item    Item
	Sources int
}

// Promotable returns curatable gotchas, decisions and facts backed by at
// least min distinct sessions, pull requests or working notes (their own
// provenance, folded duplicates and derived_from links), that no rule was
// derived from yet.
func (s *Service) Promotable(ctx context.Context, org string, min, limit int) ([]Promotable, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixed("a", itemColumns)+` FROM memory_items a
		WHERE a.org = $1 AND `+curatable("a")+` AND a.kind IN ('gotcha', 'decision', 'fact')
			AND NOT EXISTS (SELECT 1 FROM memory_edges r JOIN memory_items ri ON ri.id = r.src_id
				WHERE r.org = a.org AND r.rel = 'derived_from' AND r.dst_type = 'memory' AND r.dst_id = a.id AND ri.kind = 'rule')
		ORDER BY a.useful_count DESC, a.created_at LIMIT 2000`, org)
	if err != nil {
		return nil, err
	}
	items, err := scanItems(rows)
	if err != nil {
		return nil, err
	}
	derived := map[string][]string{}
	drows, err := s.db.QueryContext(ctx, `SELECT e.src_id, e.dst_id FROM memory_edges e JOIN memory_items d ON d.id = e.dst_id
		WHERE e.org = $1 AND e.rel = 'derived_from' AND e.dst_type = 'memory' AND d.layer IN ('episodic', 'working')`, org)
	if err != nil {
		return nil, err
	}
	for drows.Next() {
		var src, dst string
		if err := drows.Scan(&src, &dst); err != nil {
			drows.Close()
			return nil, err
		}
		derived[src] = append(derived[src], dst)
	}
	drows.Close()
	if err := drows.Err(); err != nil {
		return nil, err
	}
	var out []Promotable
	for _, it := range items {
		seen := map[string]bool{}
		add := func(kind, v string) {
			if v = strings.TrimSpace(v); v != "" {
				seen[kind+":"+v] = true
			}
		}
		p := it.Provenance
		add("session", p.SessionID)
		add("pr", p.PRURL)
		for _, src := range p.Sources {
			add("session", src.SessionID)
			add("pr", src.PRURL)
		}
		for _, d := range derived[it.ID] {
			add("memory", d)
		}
		if len(seen) >= min {
			out = append(out, Promotable{Item: it, Sources: len(seen)})
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}

// scanItemWith scans an item followed by extra columns.
func scanItemWith(rows interface{ Scan(...any) error }, extra ...any) (Item, error) {
	var it Item
	var prov []byte
	var created, updated int64
	var verified sql.NullInt64
	dest := []any{&it.ID, &it.Org, &it.Project, &it.Team, &it.Owner, &it.Layer, &it.Kind, &it.Status, &it.Visibility,
		&it.Title, &it.Body, &prov, &it.Confidence, &it.Day, &it.CreatedBy, &created, &updated, &verified,
		&it.RetrievedCount, &it.UsefulCount, &it.Version, &it.SupersededBy}
	if err := rows.Scan(append(dest, extra...)...); err != nil {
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
