package memory

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/identity"
)

// Query is a hybrid search.
type Query struct {
	Text    string
	Kinds   []string
	Layer   string
	Project string
	Since   time.Time
	// Statuses defaults to active and needs_review (the latter flagged).
	Statuses []string
	// Limit defaults to 10, at most 50.
	Limit int
	// Weights replace the configured fusion weights (evaluation tries
	// others without changing the configuration).
	Weights *Weights
	// NoCount leaves retrieved_count alone: evaluation is not use.
	NoCount bool
}

// Hit is one search result.
type Hit struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Kind       string    `json:"kind"`
	Layer      string    `json:"layer"`
	Project    string    `json:"project,omitempty"`
	Status     string    `json:"status"`
	Snippet    string    `json:"snippet"`
	UpdatedAt  time.Time `json:"updated_at"`
	Confidence float64   `json:"confidence"`
	Score      float64   `json:"score"`
	// Ranks is the item's position (1-based) in each list it entered.
	Ranks   map[string]int `json:"ranks"`
	Warning string         `json:"warning,omitempty"`
}

// listSize is how many candidates each list contributes.
const listSize = 50

// Search runs the text, vector and graph lists under the principal's
// visibility filter and fuses them with weighted RRF:
// score(d) = Σ weight_list / (k + rank_d).
func (s *Service) Search(ctx context.Context, p identity.Principal, q Query) ([]Hit, error) {
	ctx = tenant.Org(ctx, p.Org)
	q.Text = strings.TrimSpace(q.Text)
	if q.Text == "" {
		return nil, invalid("the query is empty")
	}
	if q.Limit <= 0 {
		q.Limit = 10
	}
	q.Limit = min(q.Limit, 50)
	if len(q.Statuses) == 0 {
		q.Statuses = []string{StatusActive, StatusNeedsReview}
	}
	for _, st := range q.Statuses {
		if !ValidStatus(st) {
			return nil, invalid("unknown status %q", st)
		}
	}
	if q.Project != "" && p.ProjectRole(q.Project) == "" {
		return nil, forbidden("you have no access to project %s", q.Project)
	}

	lists := map[string][]string{}
	var err error
	if lists["text"], err = s.textList(ctx, p, q); err != nil {
		return nil, fmt.Errorf("text search: %w", err)
	}
	if emb := s.embedderFor(p.Org); emb != nil {
		vecs, err := emb.Embed(ctx, []string{q.Text})
		if err != nil {
			s.log.Warn("query embedding failed; searching by text and graph only", "err", err)
		} else if lists["vector"], err = s.vectorList(ctx, p, q, vecs[0], emb.Model()); err != nil {
			return nil, fmt.Errorf("vector search: %w", err)
		}
	}
	w := s.weights
	if q.Weights != nil {
		w = *q.Weights
		if w.K <= 0 {
			w.K = DefaultWeights.K
		}
	}
	seeds := fuse(lists, w, 10)
	if lists["graph"], err = s.graphList(ctx, p, q, seeds); err != nil {
		return nil, fmt.Errorf("graph search: %w", err)
	}

	weights := map[string]float64{"text": w.Text, "vector": w.Vector, "graph": w.Graph}
	scores := map[string]float64{}
	ranks := map[string]map[string]int{}
	for name, ids := range lists {
		for i, id := range ids {
			scores[id] += weights[name] / (w.K + float64(i+1))
			if ranks[id] == nil {
				ranks[id] = map[string]int{}
			}
			ranks[id][name] = i + 1
		}
	}
	ids := make([]string, 0, len(scores))
	for id, sc := range scores {
		if sc > 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if scores[ids[i]] != scores[ids[j]] {
			return scores[ids[i]] > scores[ids[j]]
		}
		return ids[i] < ids[j]
	})
	if len(ids) > q.Limit {
		ids = ids[:q.Limit]
	}
	if len(ids) == 0 {
		return nil, nil
	}
	hits, err := s.hits(ctx, ids, q.Text)
	if err != nil {
		return nil, err
	}
	for i := range hits {
		hits[i].Score, hits[i].Ranks = scores[hits[i].ID], ranks[hits[i].ID]
		if hits[i].Status == StatusNeedsReview {
			hits[i].Warning = "needs review: someone flagged this item as possibly wrong or outdated"
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if q.NoCount {
		return hits, nil
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE memory_items SET retrieved_count = retrieved_count + 1, last_retrieved_at = $2 WHERE id = ANY($1)`, ids, s.now().Unix()); err != nil {
		s.log.Warn("could not count retrievals", "err", err)
	}
	return hits, nil
}

// fuse ranks the ids of the lists given and returns the best n.
func fuse(lists map[string][]string, w Weights, n int) []string {
	weights := map[string]float64{"text": w.Text, "vector": w.Vector}
	scores := map[string]float64{}
	for name, ids := range lists {
		for i, id := range ids {
			scores[id] += weights[name] / (w.K + float64(i+1))
		}
	}
	out := make([]string, 0, len(scores))
	for id := range scores {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if scores[out[i]] != scores[out[j]] {
			return scores[out[i]] > scores[out[j]]
		}
		return out[i] < out[j]
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// scopeFilter adds the query's own filters to the visibility filter.
func scopeFilter(p identity.Principal, q Query, args []any) filter {
	f := readFilter(p, args, q.Statuses)
	arg := func(v any) string {
		f.args = append(f.args, v)
		return fmt.Sprintf("$%d", len(f.args))
	}
	if len(q.Kinds) > 0 {
		f.sql += " AND i.kind = ANY(" + arg(q.Kinds) + ")"
	}
	if q.Layer != "" {
		f.sql += " AND i.layer = " + arg(q.Layer)
	}
	if q.Project != "" {
		f.sql += " AND i.project = " + arg(q.Project)
	}
	if !q.Since.IsZero() {
		f.sql += " AND i.updated_at >= " + arg(q.Since.Unix())
	}
	return f
}

// orQuery turns the words of a query into an OR of terms, parsed the same
// way as the stored text: plainto_tsquery joins terms with AND, which
// misses items that use only some of the words.
const orQuery = `replace(plainto_tsquery('fireguild', $1)::text, ' & ', ' | ')::tsquery`

func (s *Service) textList(ctx context.Context, p identity.Principal, q Query) ([]string, error) {
	ctx = tenant.Org(ctx, p.Org)
	f := scopeFilter(p, q, []any{q.Text})
	rows, err := s.db.QueryContext(ctx, `WITH query AS (SELECT `+orQuery+` AS q)
		SELECT c.item_id, max(ts_rank_cd(c.tsv, query.q, 1)) AS rank
		FROM memory_chunks c JOIN memory_items i ON i.id = c.item_id, query
		WHERE query.q <> ''::tsquery AND c.tsv @@ query.q AND `+f.sql+`
		GROUP BY c.item_id ORDER BY rank DESC, c.item_id LIMIT `+fmt.Sprint(listSize), f.args...)
	if err != nil {
		return nil, err
	}
	return collectIDs(rows)
}

func (s *Service) vectorList(ctx context.Context, p identity.Principal, q Query, vec []float32, model string) ([]string, error) {
	ctx = tenant.Org(ctx, p.Org)
	d := len(vec)
	f := scopeFilter(p, q, []any{vectorLiteral(vec), model})
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// With filters, HNSW may stop before finding enough rows; pgvector 0.8
	// keeps scanning. Older versions ignore the setting.
	if _, err := tx.ExecContext(ctx, `SELECT set_config('hnsw.iterative_scan', 'relaxed_order', true)`); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT item_id FROM (
			SELECT c.item_id, (c.embedding::vector(%[1]d) <=> $1::vector(%[1]d)) AS dist
			FROM memory_chunks c JOIN memory_items i ON i.id = c.item_id
			WHERE c.dims = %[1]d AND c.model = $2 AND `+f.sql+`
			ORDER BY dist LIMIT %[2]d) best
		GROUP BY item_id ORDER BY min(dist), item_id LIMIT %[3]d`, d, listSize*4, listSize), f.args...)
	if err != nil {
		return nil, err
	}
	return collectIDs(rows)
}

// graphList ranks the items linked to the seeds directly, or through a
// shared commit, file, card or PR, by how many such links they have. A
// seed can be ranked too, when another seed points to it.
func (s *Service) graphList(ctx context.Context, p identity.Principal, q Query, seeds []string) ([]string, error) {
	ctx = tenant.Org(ctx, p.Org)
	if len(seeds) == 0 {
		return nil, nil
	}
	f := scopeFilter(p, q, []any{p.Org, seeds})
	rows, err := s.db.QueryContext(ctx, `WITH seeds AS (SELECT unnest($2::text[]) AS id),
		hop AS (
			SELECT s.id AS seed,
			       CASE WHEN e.src_type = 'memory' AND e.src_id = s.id THEN e.dst_type ELSE e.src_type END AS t,
			       CASE WHEN e.src_type = 'memory' AND e.src_id = s.id THEN e.dst_id ELSE e.src_id END AS x
			FROM memory_edges e JOIN seeds s
			  ON (e.src_type = 'memory' AND e.src_id = s.id) OR (e.dst_type = 'memory' AND e.dst_id = s.id)
			WHERE e.org = $1),
		near AS (
			SELECT seed, x AS id FROM hop WHERE t = 'memory'
			UNION ALL
			SELECT hop.seed, CASE WHEN e.src_type = hop.t AND e.src_id = hop.x THEN e.dst_id ELSE e.src_id END
			FROM hop JOIN memory_edges e ON e.org = $1 AND (
				(e.src_type = hop.t AND e.src_id = hop.x AND e.dst_type = 'memory') OR
				(e.dst_type = hop.t AND e.dst_id = hop.x AND e.src_type = 'memory'))
			WHERE hop.t <> 'memory')
		SELECT near.id FROM near JOIN memory_items i ON i.id = near.id
		WHERE near.id <> near.seed AND `+f.sql+`
		GROUP BY near.id ORDER BY count(*) DESC, near.id LIMIT `+fmt.Sprint(listSize), f.args...)
	if err != nil {
		return nil, err
	}
	return collectIDs(rows)
}

func collectIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		var rest []any
		cols, _ := rows.Columns()
		for range cols[1:] {
			var x any
			rest = append(rest, &x)
		}
		if err := rows.Scan(append([]any{&id}, rest...)...); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Service) hits(ctx context.Context, ids []string, text string) ([]Hit, error) {
	rows, err := s.db.QueryContext(ctx, `WITH query AS (SELECT `+orQuery+` AS q)
		SELECT i.id, i.title, i.kind, i.layer, i.project, i.status, i.updated_at, i.confidence,
			CASE WHEN i.body_tsv @@ query.q THEN ts_headline('fireguild', i.body, query.q, 'MaxWords=40, MinWords=15, ShortWord=2, MaxFragments=2, StartSel=**, StopSel=**')
			     ELSE left(i.body, 280) END
		FROM (SELECT *, to_tsvector('fireguild', body) AS body_tsv FROM memory_items WHERE id = ANY($2)) i, query`, text, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		var h Hit
		var updated int64
		if err := rows.Scan(&h.ID, &h.Title, &h.Kind, &h.Layer, &h.Project, &h.Status, &updated, &h.Confidence, &h.Snippet); err != nil {
			return nil, err
		}
		h.UpdatedAt = time.Unix(updated, 0).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}
