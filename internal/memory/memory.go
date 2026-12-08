// Package memory is the team memory: working notes, episodes and the
// semantic knowledge (decisions, gotchas, rules, facts) described in
// docs/spec/05-memoria.md, with the write gate of docs/spec/06-curadoria.md
// (level 1) and hybrid search (text + vector + graph, fused with RRF).
//
// Everything lives in Postgres: items with versions, chunks with a tsvector
// and an embedding, and typed edges. Visibility filters are part of every
// query, so an item outside the caller's reach never enters a ranking.
package memory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/phmotad/fireguild/internal/embed"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/redact"
)

// Layers.
const (
	LayerWorking  = "working"
	LayerEpisodic = "episodic"
	LayerSemantic = "semantic"
)

// Kinds, by layer.
var kinds = map[string][]string{
	LayerWorking:  {"note"},
	LayerEpisodic: {"session", "pr_summary"},
	LayerSemantic: {"decision", "gotcha", "rule", "fact", "module_note"},
}

// LayerOf returns the layer a kind belongs to ("" if unknown).
func LayerOf(kind string) string {
	for layer, ks := range kinds {
		if slices.Contains(ks, kind) {
			return layer
		}
	}
	return ""
}

// Statuses.
const (
	StatusDraft       = "draft"
	StatusActive      = "active"
	StatusNeedsReview = "needs_review"
	StatusArchived    = "archived"
)

// ValidStatus reports whether s is a status.
func ValidStatus(s string) bool {
	return s == StatusDraft || s == StatusActive || s == StatusNeedsReview || s == StatusArchived
}

// Visibility.
const (
	VisibilityPrivate = "private" // the owner only
	VisibilityTeam    = "team"    // members of the item's team
	VisibilityOrg     = "org"     // everyone who can see the item's project (or the org)
)

// Relations between nodes. Memory items are nodes of type "memory"; other
// node types name what the system already knows: commit, file, card, pr,
// user, entity.
var relations = []string{
	"supersedes", "contradicts", "confirms", "touches_file", "from_commit",
	"about_card", "from_pr", "authored_by", "mentions_entity", "depends_on", "near_duplicate_of", "derived_from",
}

// ValidRelation reports whether rel is a known relation.
func ValidRelation(rel string) bool { return slices.Contains(relations, rel) }

// NodeMemory is the node type of memory items in edges.
const NodeMemory = "memory"

// Provenance says where an item came from. Evidence is any of the
// references or a free-text justification.
type Provenance struct {
	Actor     string   `json:"actor,omitempty"`
	Client    string   `json:"client,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
	CommitSHA string   `json:"commit_sha,omitempty"`
	PRURL     string   `json:"pr_url,omitempty"`
	CardID    string   `json:"card_id,omitempty"`
	SourceURL string   `json:"source_url,omitempty"`
	Files     []string `json:"files,omitempty"`
	Evidence  string   `json:"evidence,omitempty"`
	At        int64    `json:"at,omitempty"`
	// Sources collects the provenance of exact duplicates that were folded
	// into this item.
	Sources []Source `json:"sources,omitempty"`
}

// Source is the provenance of a folded duplicate.
type Source struct {
	Actor     string   `json:"actor,omitempty"`
	Client    string   `json:"client,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
	CommitSHA string   `json:"commit_sha,omitempty"`
	PRURL     string   `json:"pr_url,omitempty"`
	CardID    string   `json:"card_id,omitempty"`
	SourceURL string   `json:"source_url,omitempty"`
	Files     []string `json:"files,omitempty"`
	Evidence  string   `json:"evidence,omitempty"`
	At        int64    `json:"at,omitempty"`
}

func (p Provenance) source() Source {
	return Source{Actor: p.Actor, Client: p.Client, SessionID: p.SessionID, CommitSHA: p.CommitSHA, PRURL: p.PRURL,
		CardID: p.CardID, SourceURL: p.SourceURL, Files: p.Files, Evidence: p.Evidence, At: p.At}
}

// HasEvidence reports whether the provenance backs the item with a
// reference or a justification. The session and client say where an item
// came from, not why it is true, so they do not count.
func (p Provenance) HasEvidence() bool {
	return p.CommitSHA != "" || p.PRURL != "" || p.CardID != "" || p.SourceURL != "" ||
		len(p.Files) > 0 || strings.TrimSpace(p.Evidence) != ""
}

// Item is a memory item.
type Item struct {
	ID             string     `json:"id"`
	Org            string     `json:"org"`
	Project        string     `json:"project,omitempty"`
	Team           string     `json:"team,omitempty"`
	Owner          string     `json:"owner,omitempty"`
	Layer          string     `json:"layer"`
	Kind           string     `json:"kind"`
	Status         string     `json:"status"`
	Visibility     string     `json:"visibility"`
	Title          string     `json:"title"`
	Body           string     `json:"body"`
	Provenance     Provenance `json:"provenance"`
	Confidence     float64    `json:"confidence"`
	Day            string     `json:"day,omitempty"`
	CreatedBy      string     `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	LastVerifiedAt time.Time  `json:"last_verified_at,omitzero"`
	RetrievedCount int        `json:"retrieved_count"`
	UsefulCount    int        `json:"useful_count"`
	Version        int        `json:"version"`
	SupersededBy   string     `json:"superseded_by,omitempty"`
}

// Version is one entry of an item's history.
type Version struct {
	Version   int       `json:"version"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Status    string    `json:"status"`
	ChangedBy string    `json:"changed_by"`
	ChangedAt time.Time `json:"changed_at"`
	Reason    string    `json:"reason,omitempty"`
}

// Edge is a typed link.
type Edge struct {
	SrcType   string    `json:"src_type"`
	SrcID     string    `json:"src_id"`
	Rel       string    `json:"rel"`
	DstType   string    `json:"dst_type"`
	DstID     string    `json:"dst_id"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Errors.
var (
	ErrNotFound = errors.New("memory item not found")
	ErrInvalid  = errors.New("invalid memory item")
	// ErrRejected is returned when the write gate refuses an item.
	ErrRejected = errors.New("rejected by the write gate")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func forbidden(format string, args ...any) error {
	return fmt.Errorf("%w: %s", identity.ErrForbidden, fmt.Sprintf(format, args...))
}

// Weights tune the fusion of the ranked lists (RRF). The reference set
// (docs/spec/06-curadoria.md) decides the values.
type Weights struct {
	Text   float64 `yaml:"text"`
	Vector float64 `yaml:"vector"`
	Graph  float64 `yaml:"graph"`
	// K is the RRF constant (default 60).
	K float64 `yaml:"k"`
}

// DefaultWeights favor text and vector equally and use the graph as a
// tie-breaker.
var DefaultWeights = Weights{Text: 1, Vector: 1, Graph: 0.5, K: 60}

// Config is the memory section of the instance configuration.
type Config struct {
	Embeddings embed.Config `yaml:"embeddings"`
	// NearDuplicate is the cosine similarity above which a new item is
	// held as a draft linked to the existing one (default 0.92).
	NearDuplicate float64 `yaml:"near_duplicate"`
	// Redact selects the personal-data detectors; secrets are always masked.
	Redact *redact.Options `yaml:"redact"`
	// Weights tune hybrid search.
	Weights *Weights `yaml:"weights"`
	// Timezone sets when a working day starts (default UTC), for example
	// America/Sao_Paulo.
	Timezone string `yaml:"timezone"`
	// EventsRetention is how long raw hook events are kept (default 90
	// days); session summaries stay.
	EventsRetention time.Duration `yaml:"events_retention"`
	// ConsolidationHour is the local hour (0-23, in Timezone) after which
	// the previous day is consolidated into draft knowledge (default 3);
	// -1 turns the daily run off.
	ConsolidationHour *int `yaml:"consolidation_hour"`
	// CurationWeekday is the day of the weekly curation (default monday,
	// at ConsolidationHour, or 3 when that is off); "off" turns it off.
	CurationWeekday string `yaml:"curation_weekday"`
}

// Weekday parses a curation weekday: ok is false for "off".
func Weekday(name string) (day time.Weekday, ok bool, err error) {
	switch n := strings.ToLower(strings.TrimSpace(name)); n {
	case "":
		return time.Monday, true, nil
	case "off":
		return 0, false, nil
	default:
		for d := time.Sunday; d <= time.Saturday; d++ {
			if strings.ToLower(d.String()) == n {
				return d, true, nil
			}
		}
	}
	return 0, false, fmt.Errorf("memory curation_weekday must be a day of the week (monday) or off, got %q", name)
}

// Limits of the write gate.
const (
	MaxTitle = 200
	MaxBody  = 32 << 10
	// MaxWorkingNote caps a day's working note.
	MaxWorkingNote = 256 << 10
	// maxMaskedShare is the share of masked text above which an item is
	// rejected: what is left would not say anything.
	maxMaskedShare = 0.5
)

// Service reads and writes the memory of every organization.
type Service struct {
	// DDL runs schema statements (vector indexes made on demand) as the
	// owner of the tables; nil uses the service's own connection.
	DDL func(ctx context.Context, q string) error

	db            *sql.DB
	embedder      embed.Embedder
	embedders     Embedders
	redact        redact.Options
	nearDuplicate float64
	weights       Weights
	loc           *time.Location
	log           *slog.Logger
	now           func() time.Time

	indexMu sync.Mutex
	indexed map[int]bool
}

// New builds the service. embedder may be nil: search then uses text and
// graph only, and the near-duplicate check is skipped.
func New(db *sql.DB, cfg Config, embedder embed.Embedder, log *slog.Logger) (*Service, error) {
	s := &Service{db: db, embedder: embedder, redact: redact.Default, nearDuplicate: 0.92,
		weights: DefaultWeights, loc: time.UTC, log: log, now: time.Now, indexed: map[int]bool{}}
	if cfg.Redact != nil {
		s.redact = *cfg.Redact
	}
	if cfg.NearDuplicate > 0 {
		if cfg.NearDuplicate >= 1 {
			return nil, fmt.Errorf("memory near_duplicate must be below 1, got %v", cfg.NearDuplicate)
		}
		s.nearDuplicate = cfg.NearDuplicate
	}
	if cfg.Weights != nil {
		s.weights = *cfg.Weights
		if s.weights.K <= 0 {
			s.weights.K = DefaultWeights.K
		}
	}
	if cfg.Timezone != "" {
		loc, err := time.LoadLocation(cfg.Timezone)
		if err != nil {
			return nil, fmt.Errorf("memory timezone: %w", err)
		}
		s.loc = loc
	}
	if h := cfg.ConsolidationHour; h != nil && (*h < -1 || *h > 23) {
		return nil, fmt.Errorf("memory consolidation_hour must be 0 to 23, or -1 for off")
	}
	if _, _, err := Weekday(cfg.CurationWeekday); err != nil {
		return nil, err
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	return s, nil
}

// Embeddings reports whether the server has a default embedding model.
func (s *Service) Embeddings() bool { return s.embedder != nil }

// Embedders picks an organization's embedder; nil means no vectors.
type Embedders interface {
	For(org string) embed.Embedder
}

// SetEmbedders lets each organization choose its embedding model. Without
// it every organization uses the default given to New.
func (s *Service) SetEmbedders(e Embedders) { s.embedders = e }

// embedderFor is the embedder of an organization.
func (s *Service) embedderFor(org string) embed.Embedder {
	if s.embedders != nil {
		return s.embedders.For(org)
	}
	return s.embedder
}

// EmbeddingsFor reports whether an organization's memory has vectors.
func (s *Service) EmbeddingsFor(org string) bool { return s.embedderFor(org) != nil }

func newID() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "mem_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

func unix(t time.Time) int64 { return t.Unix() }

func fromUnix(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return time.Unix(n.Int64, 0).UTC()
}

// ---- Access ----

// canRead applies the visibility rules of docs/spec/11 to one item.
func canRead(p identity.Principal, it Item) bool {
	if p.Org != it.Org {
		return false
	}
	if it.Project != "" {
		if p.ProjectRole(it.Project) == "" {
			return false
		}
		if p.PinnedProject != "" && p.PinnedProject != it.Project {
			return false
		}
	} else if p.OrgRole == identity.RoleGuest {
		return false
	}
	switch it.Visibility {
	case VisibilityPrivate:
		return it.Owner == p.UserID
	case VisibilityTeam:
		return p.InTeam(it.Team)
	}
	return true
}

// scope is where an item is written.
type scope struct {
	project, team, visibility string
}

// checkWrite says whether p may write in the scope.
func checkWrite(p identity.Principal, sc scope) error {
	if sc.project != "" {
		if identity.ProjectRank(p.ProjectRole(sc.project)) < identity.ProjectRank(identity.ProjectContributor) {
			return forbidden("writing memory in project %s needs the contributor role", sc.project)
		}
	} else {
		if p.OrgRole == identity.RoleGuest {
			return forbidden("guests write memory only inside their projects")
		}
	}
	if p.PinnedProject != "" && sc.project != p.PinnedProject {
		return forbidden("this token is pinned to project %s", p.PinnedProject)
	}
	if sc.visibility == VisibilityTeam && !p.InTeam(sc.team) {
		return forbidden("you are not a member of team %s", sc.team)
	}
	return nil
}

// maintains reports whether p curates the scope: a maintainer of the
// project, of the team (team items) or an org admin.
func maintains(p identity.Principal, sc scope) bool {
	if p.IsOrgAdmin() {
		return true
	}
	if sc.visibility == VisibilityTeam && p.Teams[sc.team] == identity.TeamMaintainer {
		return true
	}
	return sc.project != "" && p.ProjectRole(sc.project) == identity.ProjectMaintainer
}

// filter is the SQL form of canRead for items aliased i, with arguments
// starting at $n. statuses empty means any status.
type filter struct {
	sql  string
	args []any
}

func readFilter(p identity.Principal, args []any, statuses []string) filter {
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	projects := make([]string, 0, len(p.Projects))
	for pr := range p.Projects {
		if p.PinnedProject == "" || pr == p.PinnedProject {
			projects = append(projects, pr)
		}
	}
	teams := p.TeamNames()
	var b strings.Builder
	fmt.Fprintf(&b, "i.org = %s", arg(p.Org))
	if p.OrgRole == identity.RoleGuest {
		fmt.Fprintf(&b, " AND i.project = ANY(%s)", arg(projects))
	} else {
		fmt.Fprintf(&b, " AND (i.project = '' OR i.project = ANY(%s))", arg(projects))
	}
	fmt.Fprintf(&b, " AND (i.visibility = 'org' OR (i.visibility = 'private' AND i.owner = %s) OR (i.visibility = 'team' AND i.team = ANY(%s)))",
		arg(p.UserID), arg(teams))
	if len(statuses) > 0 {
		fmt.Fprintf(&b, " AND i.status = ANY(%s)", arg(statuses))
	}
	return filter{b.String(), args}
}
