package memory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/tenant"
	"strconv"
	"strings"
	"unicode"

	"github.com/phmotad/fireguild/internal/embed"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/redact"
)

// Input is what an agent or a person asks to store.
type Input struct {
	Kind       string
	Project    string
	Team       string
	Visibility string // default: team when Team is set, else org
	Title      string
	Body       string
	Provenance Provenance
	Confidence float64 // default 0.5
	// Draft keeps the item a draft whatever its evidence: proposals of the
	// consolidation wait for a person.
	Draft bool
	// DerivedFrom are the items it was extracted from (derived_from edges).
	DerivedFrom []string
}

// Outcome says what the write gate did.
type Outcome string

const (
	// Created: a new item.
	Created Outcome = "created"
	// Duplicate: the same text already existed; its provenance was added
	// to that item, which is returned.
	Duplicate Outcome = "duplicate"
	// NearDuplicate: a new draft item linked to a very similar existing one
	// (near_duplicate_of), for a curator to merge or keep.
	NearDuplicate Outcome = "near_duplicate"
)

// Result is what Record returns.
type Result struct {
	Item     Item             `json:"item"`
	Outcome  Outcome          `json:"outcome"`
	Similar  string           `json:"similar_to,omitempty"`
	Redacted []redact.Finding `json:"redacted,omitempty"`
	// Notes explain the status and anything that went wrong but did not
	// stop the write (for example, the embeddings API being down).
	Notes []string `json:"notes,omitempty"`
}

// Record stores an episodic or semantic item through the write gate
// (docs/spec/06-curadoria.md, level 1):
//
//   - secrets and configured personal data are masked; when masking would
//     leave little of the text, the item is rejected;
//   - an exact duplicate (same normalized text, kind and project) adds its
//     provenance to the existing item instead of creating one;
//   - a near duplicate (embedding similarity above the threshold) becomes a
//     draft linked to the existing item;
//   - a semantic item without evidence stays a draft, out of default search;
//     so does a rule written by someone who does not maintain its scope.
func (s *Service) Record(ctx context.Context, p identity.Principal, in Input) (Result, error) {
	ctx = tenant.Org(ctx, p.Org)
	layer := LayerOf(in.Kind)
	switch layer {
	case "":
		return Result{}, invalid("unknown kind %q", in.Kind)
	case LayerWorking:
		return Result{}, invalid("working notes are written with the working note, not recorded")
	}
	sc, err := s.scopeOf(p, in)
	if err != nil {
		return Result{}, err
	}
	if err := checkWrite(p, sc); err != nil {
		return Result{}, err
	}
	res := Result{Outcome: Created}
	title, body, err := s.clean(in.Title, in.Body, MaxBody, &res)
	if err != nil {
		return res, err
	}
	conf := in.Confidence
	if conf == 0 {
		conf = 0.5
	}
	if conf < 0 || conf > 1 {
		return res, invalid("confidence must be between 0 and 1")
	}
	now := s.now()
	prov := in.Provenance
	prov.Actor, prov.At, prov.Sources = p.UserID, now.Unix(), nil
	prov = s.cleanProvenance(prov)
	hash := contentHash(in.Kind, title, body)

	// Exact duplicate among the items the writer can see.
	if dup, err := s.findDuplicate(ctx, p, sc.project, in.Kind, hash); err != nil {
		return res, err
	} else if dup != "" {
		it, err := s.addSource(ctx, dup, prov)
		if err != nil {
			return res, err
		}
		res.Item, res.Outcome = it, Duplicate
		res.Notes = append(res.Notes, "the same text was already recorded; your provenance was added to it")
		return res, nil
	}

	status := StatusActive
	if in.Draft {
		status = StatusDraft
	}
	if layer == LayerSemantic && !in.Draft {
		switch {
		case !prov.HasEvidence():
			status = StatusDraft
			res.Notes = append(res.Notes, "no evidence given (commit, PR, card, file, URL or a justification): kept as a draft, out of search until a curator approves it")
		case in.Kind == "rule" && !maintains(p, sc):
			status = StatusDraft
			res.Notes = append(res.Notes, "rules need a maintainer of their scope: kept as a draft for review")
		}
	}

	chunks := chunk(title, body)
	vecs, model := s.embedChunks(ctx, p.Org, chunks, &res)
	similar := ""
	if layer == LayerSemantic && len(vecs) > 0 {
		if similar, err = s.findSimilar(ctx, p, sc.project, in.Kind, vecs[0], model); err != nil {
			return res, err
		}
		if similar != "" {
			status = StatusDraft
			res.Outcome, res.Similar = NearDuplicate, similar
			res.Notes = append(res.Notes, "very similar to "+similar+": kept as a draft linked to it, for a curator to merge or keep")
		}
	}

	it := Item{ID: newID(), Org: p.Org, Project: sc.project, Team: sc.team, Owner: p.UserID, Layer: layer, Kind: in.Kind,
		Status: status, Visibility: sc.visibility, Title: title, Body: body, Provenance: prov, Confidence: conf,
		CreatedBy: p.UserID, CreatedAt: now.UTC().Truncate(1e9), UpdatedAt: now.UTC().Truncate(1e9), Version: 1}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err := insertItem(ctx, tx, it, hash); err != nil {
		return res, err
	}
	if err := writeChunks(ctx, tx, it, chunks, vecs, model); err != nil {
		return res, err
	}
	if similar != "" {
		if err := addEdge(ctx, tx, it.Org, NodeMemory, it.ID, "near_duplicate_of", NodeMemory, similar, p.UserID, now.Unix()); err != nil {
			return res, err
		}
	}
	if err := provenanceEdges(ctx, tx, it, now.Unix()); err != nil {
		return res, err
	}
	for _, src := range in.DerivedFrom {
		if err := addEdge(ctx, tx, it.Org, NodeMemory, it.ID, "derived_from", NodeMemory, src, p.UserID, now.Unix()); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	res.Item = it
	return res, nil
}

func (s *Service) scopeOf(p identity.Principal, in Input) (scope, error) {
	sc := scope{project: strings.TrimSpace(in.Project), team: strings.TrimSpace(in.Team), visibility: in.Visibility}
	if sc.project == "" && p.PinnedProject != "" {
		sc.project = p.PinnedProject
	}
	if sc.visibility == "" {
		sc.visibility = VisibilityOrg
		if sc.team != "" {
			sc.visibility = VisibilityTeam
		}
	}
	switch sc.visibility {
	case VisibilityOrg, VisibilityPrivate:
		if sc.team != "" && sc.visibility == VisibilityOrg {
			return sc, invalid("a team is only set with team visibility")
		}
	case VisibilityTeam:
		if sc.team == "" {
			return sc, invalid("team visibility needs a team")
		}
	default:
		return sc, invalid("visibility must be private, team or org")
	}
	return sc, nil
}

// clean masks secrets and checks sizes.
func (s *Service) clean(title, body string, maxBody int, res *Result) (string, string, error) {
	title = strings.Join(strings.Fields(title), " ")
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	if title == "" || body == "" {
		return "", "", invalid("title and body are required")
	}
	if len([]rune(title)) > MaxTitle {
		return "", "", invalid("the title has more than %d characters", MaxTitle)
	}
	if len(body) > maxBody {
		return "", "", fmt.Errorf("%w: the text has %d bytes, more than %d: split it into smaller items, one idea each", ErrRejected, len(body), maxBody)
	}
	rt, rb := redact.Text(title, s.redact), redact.Text(body, s.redact)
	res.Redacted = mergeFindings(rt.Findings, rb.Findings)
	if share := float64(rb.Masked) / float64(len(body)); share > maxMaskedShare {
		return "", "", fmt.Errorf("%w: most of the text is secrets or personal data (%.0f%% masked); store a description without them", ErrRejected, share*100)
	}
	if len(res.Redacted) > 0 {
		res.Notes = append(res.Notes, "secrets or personal data were masked before storing")
	}
	return rt.Text, rb.Text, nil
}

func (s *Service) cleanProvenance(p Provenance) Provenance {
	m := func(v string) string { return redact.Text(v, s.redact).Text }
	p.Evidence, p.SourceURL, p.PRURL = m(p.Evidence), m(p.SourceURL), m(p.PRURL)
	return p
}

func mergeFindings(a, b []redact.Finding) []redact.Finding {
	if len(a) == 0 {
		return b
	}
	counts := map[string]int{}
	var order []string
	for _, f := range append(a, b...) {
		if _, ok := counts[f.Kind]; !ok {
			order = append(order, f.Kind)
		}
		counts[f.Kind] += f.Count
	}
	out := make([]redact.Finding, 0, len(order))
	for _, k := range order {
		out = append(out, redact.Finding{Kind: k, Count: counts[k]})
	}
	return out
}

// contentHash identifies the same text: case and spacing do not count.
func contentHash(kind, title, body string) string {
	norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	h := sha256.Sum256([]byte(kind + "\n" + norm(title) + "\n" + norm(body)))
	return hex.EncodeToString(h[:])
}

func (s *Service) findDuplicate(ctx context.Context, p identity.Principal, project, kind, hash string) (string, error) {
	ctx = tenant.Org(ctx, p.Org)
	f := readFilter(p, []any{hash, project, kind}, []string{StatusDraft, StatusActive, StatusNeedsReview})
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT i.id FROM memory_items i
		WHERE i.content_hash = $1 AND i.project = $2 AND i.kind = $3 AND `+f.sql+` ORDER BY i.created_at LIMIT 1`, f.args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// maxSources caps the folded provenance kept on one item.
const maxSources = 50

func (s *Service) addSource(ctx context.Context, id string, prov Provenance) (Item, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()
	it, err := getItem(ctx, tx, id, true)
	if err != nil {
		return Item{}, err
	}
	if len(it.Provenance.Sources) < maxSources {
		it.Provenance.Sources = append(it.Provenance.Sources, prov.source())
	}
	pj, _ := json.Marshal(it.Provenance)
	now := s.now().Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE memory_items SET provenance = $1::jsonb, last_verified_at = $2, updated_at = $2 WHERE id = $3`,
		string(pj), now, id); err != nil {
		return Item{}, err
	}
	it.LastVerifiedAt = fromUnix(sql.NullInt64{Int64: now, Valid: true})
	it.UpdatedAt = it.LastVerifiedAt
	return it, tx.Commit()
}

func (s *Service) findSimilar(ctx context.Context, p identity.Principal, project, kind string, vec []float32, model string) (string, error) {
	ctx = tenant.Org(ctx, p.Org)
	d := len(vec)
	f := readFilter(p, []any{vectorLiteral(vec), model, project, kind}, []string{StatusDraft, StatusActive, StatusNeedsReview})
	var id string
	var dist float64
	q := fmt.Sprintf(`SELECT c.item_id, (c.embedding::vector(%[1]d) <=> $1::vector(%[1]d)) AS dist
		FROM memory_chunks c JOIN memory_items i ON i.id = c.item_id
		WHERE c.dims = %[1]d AND c.model = $2 AND i.project = $3 AND i.kind = $4 AND `+f.sql+`
		ORDER BY dist LIMIT 1`, d)
	err := s.db.QueryRowContext(ctx, q, f.args...).Scan(&id, &dist)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if 1-dist >= s.nearDuplicate {
		return id, nil
	}
	return "", nil
}

func insertItem(ctx context.Context, tx *sql.Tx, it Item, hash string) error {
	pj, _ := json.Marshal(it.Provenance)
	_, err := tx.ExecContext(ctx, `INSERT INTO memory_items(id, org, project, team, owner, layer, kind, status, visibility, title, body,
		provenance, confidence, content_hash, day, created_by, created_at, updated_at, version)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13,$14,$15,$16,$17,$17,1)`,
		it.ID, it.Org, it.Project, it.Team, it.Owner, it.Layer, it.Kind, it.Status, it.Visibility, it.Title, it.Body,
		string(pj), it.Confidence, hash, it.Day, it.CreatedBy, it.CreatedAt.Unix())
	if err != nil {
		return err
	}
	return addVersion(ctx, tx, it, "created")
}

func addVersion(ctx context.Context, tx *sql.Tx, it Item, reason string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO memory_versions(item_id, version, title, body, status, changed_by, changed_at, reason)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, it.ID, it.Version, it.Title, it.Body, it.Status, it.CreatedBy, it.UpdatedAt.Unix(), reason)
	return err
}

func addEdge(ctx context.Context, tx *sql.Tx, org, srcType, srcID, rel, dstType, dstID, by string, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO memory_edges(org, src_type, src_id, rel, dst_type, dst_id, created_by, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, org, srcType, srcID, rel, dstType, dstID, by, at)
	return err
}

// provenanceEdges links an item to the commit, card, PR and files its
// provenance names: the graph search walks these.
func provenanceEdges(ctx context.Context, tx *sql.Tx, it Item, at int64) error {
	p := it.Provenance
	link := func(rel, typ, id string) error {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
		}
		return addEdge(ctx, tx, it.Org, NodeMemory, it.ID, rel, typ, id, it.CreatedBy, at)
	}
	if err := link("from_commit", "commit", strings.ToLower(p.CommitSHA)); err != nil {
		return err
	}
	if err := link("about_card", "card", p.CardID); err != nil {
		return err
	}
	if err := link("from_pr", "pr", p.PRURL); err != nil {
		return err
	}
	for _, f := range p.Files {
		if err := link("touches_file", "file", strings.TrimPrefix(f, "./")); err != nil {
			return err
		}
	}
	return nil
}

// ---- Chunks and embeddings ----

// chunkSize is the target chunk length in bytes.
const chunkSize = 1500

type piece struct{ title, text string }

// chunk splits a body at paragraph boundaries into pieces of about
// chunkSize; each carries the item title for search and embedding.
func chunk(title, body string) []piece {
	var out []piece
	var cur strings.Builder
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, piece{title, t})
		}
		cur.Reset()
	}
	for _, para := range strings.Split(body, "\n\n") {
		for len(para) > chunkSize {
			cut := cutAt(para, chunkSize)
			flush()
			cur.WriteString(para[:cut])
			flush()
			para = strings.TrimLeftFunc(para[cut:], unicode.IsSpace)
		}
		if cur.Len() > 0 && cur.Len()+len(para)+2 > chunkSize {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(para)
	}
	flush()
	if len(out) == 0 {
		out = append(out, piece{title, title})
	}
	return out
}

// cutAt finds a place near n to cut s: a line break, a sentence end or a
// space, never inside a UTF-8 sequence.
func cutAt(s string, n int) int {
	window := s[:n]
	for _, sep := range []string{"\n", ". ", " "} {
		if i := strings.LastIndex(window, sep); i > n/2 {
			return i + len(sep)
		}
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return n
}

func embedText(c piece) string { return c.title + "\n\n" + c.text }

// embedChunks gets the vectors for new chunks. A failure leaves them
// without vectors; the backfill fills them in later.
func (s *Service) embedChunks(ctx context.Context, org string, chunks []piece, res *Result) ([][]float32, string) {
	ctx = tenant.Org(ctx, org)
	emb := s.embedderFor(org)
	if emb == nil {
		return nil, ""
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = embedText(c)
	}
	vecs, err := emb.Embed(ctx, texts)
	if err != nil {
		s.log.Warn("embeddings failed; the item is stored without vectors and the backfill will retry", "err", err)
		if res != nil {
			res.Notes = append(res.Notes, "the embeddings API failed: the item is searchable by text now and by meaning once the backfill catches up")
		}
		return nil, ""
	}
	s.ensureIndex(ctx, len(vecs[0]))
	return vecs, emb.Model()
}

func vectorLiteral(v []float32) string {
	var b strings.Builder
	b.Grow(len(v) * 10)
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

func writeChunks(ctx context.Context, tx *sql.Tx, it Item, chunks []piece, vecs [][]float32, model string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM memory_chunks WHERE item_id = $1`, it.ID); err != nil {
		return err
	}
	for i, c := range chunks {
		var vec any
		dims := 0
		if i < len(vecs) {
			vec, dims = vectorLiteral(vecs[i]), len(vecs[i])
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_chunks(item_id, org, ord, title, text, embedding, dims, model)
			VALUES($1,$2,$3,$4,$5,$6::vector,$7,$8)`, it.ID, it.Org, i, c.title, c.text, vec, dims, model); err != nil {
			return err
		}
	}
	return nil
}

// maxIndexDims is the largest vector HNSW indexes.
const maxIndexDims = 2000

// ensureIndex creates the HNSW index for one vector size. Vectors of any
// size share a column; each size gets a partial expression index, so a
// model change needs no migration.
func (s *Service) ensureIndex(ctx context.Context, dims int) {
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	if s.indexed[dims] {
		return
	}
	if dims > maxIndexDims {
		s.log.Warn("vectors larger than the HNSW limit are searched without an index; ask the model for fewer dimensions", "dims", dims, "limit", maxIndexDims)
		s.indexed[dims] = true
		return
	}
	q := fmt.Sprintf(`CREATE INDEX IF NOT EXISTS memory_chunks_hnsw_%[1]d ON memory_chunks
		USING hnsw ((embedding::vector(%[1]d)) vector_cosine_ops) WHERE dims = %[1]d`, dims)
	ddl := s.DDL
	if ddl == nil {
		ddl = func(ctx context.Context, q string) error { _, err := s.db.ExecContext(ctx, q); return err }
	}
	if err := ddl(ctx, q); err != nil {
		s.log.Warn("could not create the vector index", "dims", dims, "err", err)
		return
	}
	s.indexed[dims] = true
}

// Backfill embeds chunks that have no vector, or one from another model
// than their organization's, and returns how many it embedded. The server
// runs it periodically. An organization whose embeddings fail is skipped
// until the next run.
func (s *Service) Backfill(ctx context.Context, max int) (int, error) {
	rows, err := s.db.QueryContext(tenant.All(ctx, tenant.Worker), `SELECT DISTINCT org FROM memory_chunks ORDER BY org`)
	if err != nil {
		return 0, err
	}
	var orgs []string
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			rows.Close()
			return 0, err
		}
		orgs = append(orgs, o)
	}
	rows.Close()
	done := 0
	var firstErr error
	for _, org := range orgs {
		if done >= max {
			break
		}
		emb := s.embedderFor(org)
		if emb == nil {
			continue
		}
		n, err := s.backfillOrg(ctx, org, emb, max-done)
		done += n
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", org, err)
		}
	}
	return done, firstErr
}

func (s *Service) backfillOrg(ctx context.Context, org string, emb embed.Embedder, max int) (int, error) {
	ctx = tenant.Org(ctx, org)
	model := emb.Model()
	done := 0
	for done < max {
		rows, err := s.db.QueryContext(ctx, `SELECT id, title, text FROM memory_chunks
			WHERE org = $2 AND (embedding IS NULL OR model <> $1) ORDER BY id LIMIT 64`, model, org)
		if err != nil {
			return done, err
		}
		var ids []int64
		var texts []string
		for rows.Next() {
			var id int64
			var c piece
			if err := rows.Scan(&id, &c.title, &c.text); err != nil {
				rows.Close()
				return done, err
			}
			ids, texts = append(ids, id), append(texts, embedText(c))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return done, err
		}
		if len(ids) == 0 {
			break
		}
		vecs, err := emb.Embed(ctx, texts)
		if err != nil {
			return done, err
		}
		s.ensureIndex(ctx, len(vecs[0]))
		for i, id := range ids {
			if _, err := s.db.ExecContext(ctx, `UPDATE memory_chunks SET embedding = $1::vector, dims = $2, model = $3 WHERE id = $4`,
				vectorLiteral(vecs[i]), len(vecs[i]), model, id); err != nil {
				return done, err
			}
		}
		done += len(ids)
	}
	return done, nil
}
