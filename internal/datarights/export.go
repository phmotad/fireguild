// Package datarights exports an organization's data and erases a person's
// (LGPD and GDPR; docs/spec/08).
package datarights

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/store"
	"github.com/phmotad/fireguild/internal/tenant"
)

// Format is the export archive's format version.
const Format = 1

// Manifest describes an export.
type Manifest struct {
	Format    int            `json:"format"`
	Version   string         `json:"fireguild_version"`
	Org       string         `json:"org"`
	CreatedAt time.Time      `json:"created_at"`
	Tables    map[string]int `json:"tables"`
	Memory    int            `json:"memory_items"`
	Audit     int            `json:"audit_events"`
	Skills    bool           `json:"skills"`
	Files     int            `json:"files"`
	// Left out says what an export never carries, for whoever reads it.
	Left []string `json:"left_out"`
}

// skippedTables hold credentials or single-use secrets only.
var skippedTables = map[string]bool{
	"tokens": true, "oauth_codes": true, "connector_oauth_states": true,
}

// secretColumns are sealed credentials and search internals, dropped from
// each row.
var secretColumns = map[string][]string{
	"connectors":         {"secret", "secret_hint", "oauth_client_secret"},
	"connector_accounts": {"secret", "hint"},
	"git_hooks":          {"secret", "secret_hint", "token", "token_hint"},
	"llm_providers":      {"api_key", "key_hint"},
	"memory_chunks":      {"embedding", "tsv"},
}

// Dropped says whether an export leaves a column out.
func Dropped(table, col string) bool {
	return skippedTables[table] || slices.Contains(secretColumns[table], col)
}

// privateItems are memory items only their owner sees; an export carries
// what the organization's admins see, so not these.
const privateItems = `(SELECT id FROM memory_items WHERE org = $1 AND visibility = 'private')`

// extraWhere keeps private memory out of the tables that point at it.
var extraWhere = map[string]string{
	"memory_items":    ` AND visibility <> 'private'`,
	"memory_chunks":   ` AND item_id NOT IN ` + privateItems,
	"memory_feedback": ` AND item_id NOT IN ` + privateItems,
	"memory_edges": ` AND NOT (src_type = 'memory' AND src_id IN ` + privateItems + `)
		AND NOT (dst_type = 'memory' AND dst_id IN ` + privateItems + `)`,
}

// OrgTables lists the tables with an org column.
func OrgTables(ctx context.Context, st *store.Store) ([]string, error) {
	rows, err := st.DB().QueryContext(ctx, `SELECT c.table_name FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = current_schema() AND c.column_name = 'org' AND t.table_type = 'BASE TABLE' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Export writes everything an organization has to out, as a gzipped tar:
// its skills repository as a git bundle, its files (proposals), every
// table as JSON lines, its memory as markdown and its audit events. Never
// credentials, and never memory private to one person.
func Export(ctx context.Context, cfg *config.Config, st *store.Store, log *audit.Log, org, version string, out io.Writer) (Manifest, error) {
	m := Manifest{Format: Format, Version: version, Org: org, CreatedAt: time.Now().UTC().Truncate(time.Second), Tables: map[string]int{},
		Left: []string{"tokens and OAuth codes", "credentials (connector, model and webhook secrets)", "memory items private to one person", "vector embeddings"}}
	if _, err := st.GetOrg(org); err != nil {
		return m, err
	}
	ctx = tenant.Org(ctx, org)
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	now := time.Now()
	put := func(name string, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: now}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}

	tables, err := OrgTables(ctx, st)
	if err != nil {
		return m, err
	}
	for _, t := range tables {
		if skippedTables[t] {
			continue
		}
		drop := "ARRAY[" + quoteList(secretColumns[t]) + "]::text[]"
		b, n, err := lines(ctx, st, `SELECT (to_jsonb(t) - `+drop+`)::text FROM `+quoteIdent(t)+` t WHERE org = $1`+extraWhere[t]+` ORDER BY 1`, org)
		if err != nil {
			return m, fmt.Errorf("table %s: %w", t, err)
		}
		if err := put("tables/"+t+".jsonl", b); err != nil {
			return m, err
		}
		m.Tables[t] = n
	}
	// Tables without an org column, through the rows that are the org's.
	for name, q := range map[string]string{
		"memory_versions": `SELECT to_jsonb(v)::text FROM memory_versions v JOIN memory_items i ON i.id = v.item_id
			WHERE i.org = $1 AND i.visibility <> 'private' ORDER BY 1`,
		"users": `SELECT jsonb_build_object('id', u.id, 'name', u.name, 'email', u.email, 'kind', u.kind, 'disabled', u.disabled, 'created_at', u.created_at)::text
			FROM users u JOIN members m ON m.user_id = u.id WHERE m.org = $1 ORDER BY 1`,
		"orgs": `SELECT jsonb_build_object('slug', slug, 'name', name, 'auto_publish_low', auto_publish_low, 'created_at', created_at)::text FROM orgs WHERE slug = $1`,
	} {
		b, n, err := lines(ctx, st, q, org)
		if err != nil {
			return m, fmt.Errorf("table %s: %w", name, err)
		}
		if err := put("tables/"+name+".jsonl", b); err != nil {
			return m, err
		}
		m.Tables[name] = n
	}

	if m.Memory, err = memoryMarkdown(ctx, st, org, put); err != nil {
		return m, err
	}

	var events strings.Builder
	err = log.Each(func(e audit.Event) bool { return e.Org == org }, func(e audit.Event) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		events.Write(b)
		events.WriteByte('\n')
		m.Audit++
		return nil
	})
	if err != nil {
		return m, err
	}
	if err := put("audit.jsonl", []byte(events.String())); err != nil {
		return m, err
	}

	if repo := cfg.SkillsRepo(org); isRepo(repo) {
		tmp, err := os.MkdirTemp("", "fireguild-export-*")
		if err != nil {
			return m, err
		}
		defer os.RemoveAll(tmp)
		bundle := filepath.Join(tmp, "skills.bundle")
		if out, err := exec.Command("git", "-C", repo, "bundle", "create", "-q", bundle, "--all").CombinedOutput(); err != nil {
			return m, fmt.Errorf("skills bundle: %v: %s", err, strings.TrimSpace(string(out)))
		}
		b, err := os.ReadFile(bundle)
		if err != nil {
			return m, err
		}
		if err := put("skills.bundle", b); err != nil {
			return m, err
		}
		m.Skills = true
	}
	if dir := cfg.ProposalsDir(org); dirExists(dir) {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			m.Files++
			return put("proposals/"+filepath.ToSlash(rel), b)
		})
		if err != nil {
			return m, err
		}
	}

	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := put("manifest.json", mb); err != nil {
		return m, err
	}
	if err := put("README.md", []byte(readme)); err != nil {
		return m, err
	}
	if err := tw.Close(); err != nil {
		return m, err
	}
	return m, gz.Close()
}

const readme = `# FireGuild export

- manifest.json: what is here, and what an export never carries.
- tables/<table>.jsonl: every row of the organization, one JSON object a line.
- memory/<kind>/<id>.md: each memory item as markdown, with its fields on top.
- audit.jsonl: the organization's audit events.
- skills.bundle: the skills repository with its history (git clone skills.bundle skills).
- proposals/: the skill proposals' records.
`

func lines(ctx context.Context, st *store.Store, q, org string) ([]byte, int, error) {
	rows, err := st.DB().QueryContext(ctx, q, org)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var b strings.Builder
	n := 0
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, 0, err
		}
		b.WriteString(s)
		b.WriteByte('\n')
		n++
	}
	return []byte(b.String()), n, rows.Err()
}

// memoryMarkdown writes each item the admins see as memory/<kind>/<id>.md.
func memoryMarkdown(ctx context.Context, st *store.Store, org string, put func(string, []byte) error) (int, error) {
	rows, err := st.DB().QueryContext(ctx, `SELECT id, kind, layer, status, visibility, project, team, title, body, created_by, created_at, updated_at, version
		FROM memory_items WHERE org = $1 AND visibility <> 'private' ORDER BY id`, org)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, kind, layer, status, vis, project, team, title, body, by string
		var created, updated int64
		var version int
		if err := rows.Scan(&id, &kind, &layer, &status, &vis, &project, &team, &title, &body, &by, &created, &updated, &version); err != nil {
			return n, err
		}
		var b strings.Builder
		b.WriteString("---\n")
		for _, kv := range [][2]string{{"id", id}, {"kind", kind}, {"layer", layer}, {"status", status}, {"visibility", vis},
			{"project", project}, {"team", team}, {"created_by", by},
			{"created_at", time.Unix(created, 0).UTC().Format(time.RFC3339)}, {"updated_at", time.Unix(updated, 0).UTC().Format(time.RFC3339)},
			{"version", fmt.Sprint(version)}} {
			if kv[1] != "" {
				q, _ := json.Marshal(kv[1])
				fmt.Fprintf(&b, "%s: %s\n", kv[0], q)
			}
		}
		b.WriteString("---\n\n# " + title + "\n\n" + strings.TrimSpace(body) + "\n")
		if err := put("memory/"+safeName(kind)+"/"+safeName(id)+".md", []byte(b.String())); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r < ' ' {
			return '_'
		}
		return r
	}, s)
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	return s
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func quoteList(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = "'" + strings.ReplaceAll(c, "'", "''") + "'"
	}
	sort.Strings(q)
	return strings.Join(q, ",")
}

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func dirExists(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}
