package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/datarights"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
)

// people seeds what ana leaves in acme: a shared decision, a working note,
// a raw session, a card she made and holds, and a personal skill.
func people(t *testing.T, f *fixture) (decision, note string) {
	t.Helper()
	ctx := context.Background()
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	ana.Scopes = identity.DefaultScopes
	res, err := f.hub.Memory.Record(ctx, ana, memory.Input{Kind: "decision", Project: "app", Title: "Payments go through a queue",
		Body: "The gateway is slow; we queue the calls.", Confidence: 0.8})
	must(t, err)
	decision = res.Item.ID
	res, err = f.hub.Memory.AppendWorking(ctx, ana, "app", "ANA-PRIVATE-NOTE: ask about the refund flow.")
	must(t, err)
	note = res.Item.ID
	_, err = f.hub.Store.DB().ExecContext(admin, `INSERT INTO memory_events(org, user_id, client, session_id, project, type, payload, ts)
		VALUES('acme', 'ana', 'claude-code', 's-ana', 'app', 'UserPromptSubmit', '{"prompt":"ANA-PROMPT"}', 1)`)
	must(t, err)
	ana.Scopes = append(ana.Scopes, identity.ScopeCardsWrite, identity.ScopeCardsRead)
	_, err = f.hub.Cards.Create(ctx, ana, "cli", cards.Input{Project: "app", Title: "Queue the payments", Assignee: "me"})
	must(t, err)
	acme, err := f.hub.Org("acme")
	must(t, err)
	_, err = acme.Proposals.Repo.CommitDir("personal-ana", "users/ana/notes", map[string][]byte{"SKILL.md": []byte("---\nname: notes\n---\n")}, "ana's skill")
	must(t, err)
	_, err = acme.Proposals.Repo.Merge("personal-ana", "merge")
	must(t, err)

	// Another organization, and a model key: neither may leak.
	eve, err := f.hub.Store.Principal("other", "eve")
	must(t, err)
	eve.Scopes = identity.DefaultScopes
	_, err = f.hub.Memory.Record(ctx, eve, memory.Input{Kind: "fact", Title: "OTHER-ORG-ONLY", Body: "Not acme's."})
	must(t, err)
	_, err = f.hub.LLM.SaveProvider(ctx, "acme", llm.ProviderInput{Name: "claude", Preset: "anthropic", Key: "sk-ant-EXPORT-SECRET-9876"}, "bob")
	must(t, err)
	return decision, note
}

func untar(t *testing.T, b []byte) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(b))
	must(t, err)
	tr := tar.NewReader(gz)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		must(t, err)
		c, err := io.ReadAll(tr)
		must(t, err)
		out[h.Name] = string(c)
	}
}

func TestExport(t *testing.T) {
	t.Setenv("FIREGUILD_SECRET_KEY", "datarights-test-master-key-0123")
	f := setup(t)
	decision, note := people(t, f)
	var sealed string
	must(t, f.hub.Store.DB().QueryRowContext(admin, `SELECT api_key FROM llm_providers WHERE org = 'acme'`).Scan(&sealed))
	must(t, f.hub.Audit.Record(auditEvent("other", "other.secret-event")))

	var buf bytes.Buffer
	m, err := datarights.Export(context.Background(), f.hub.Config, f.hub.Store, f.hub.Audit, "acme", "test", &buf)
	must(t, err)
	files := untar(t, buf.Bytes())
	all := strings.Builder{}
	for _, c := range files {
		all.WriteString(c)
	}
	for _, leak := range []string{"sk-ant-EXPORT-SECRET-9876", sealed, "OTHER-ORG-ONLY", "ANA-PRIVATE-NOTE", "other.secret-event", "password_hash"} {
		if strings.Contains(all.String(), leak) {
			t.Errorf("the export carries %q", leak)
		}
	}
	if _, ok := files["memory/decision/"+decision+".md"]; !ok || !strings.Contains(files["memory/decision/"+decision+".md"], "Payments go through a queue") {
		t.Fatalf("the shared decision is in markdown: %v", keys(files))
	}
	if _, ok := files["memory/note/"+note+".md"]; ok {
		t.Fatal("a note private to its owner stays out")
	}
	for _, want := range []string{"skills.bundle", "manifest.json", "README.md", "audit.jsonl", "tables/cards.jsonl", "tables/memory_events.jsonl", "tables/users.jsonl"} {
		if _, ok := files[want]; !ok {
			t.Errorf("missing %s", want)
		}
	}
	if !strings.Contains(files["tables/memory_events.jsonl"], "ANA-PROMPT") || !strings.Contains(files["tables/cards.jsonl"], "Queue the payments") {
		t.Fatal("sessions and cards are exported")
	}
	if !m.Skills || m.Tables["tokens"] != 0 || m.Memory < 1 || m.Audit < 1 {
		t.Fatalf("manifest: %+v", m)
	}
}

// Every column that holds a credential is dropped from the export, and
// every column that names a person is handled by the erasure. New ones
// must join the lists.
func TestDataRightsCoverSchema(t *testing.T) {
	f := setup(t)
	rows, err := f.hub.Store.DB().QueryContext(admin, `SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = current_schema() ORDER BY 1, 2`)
	must(t, err)
	defer rows.Close()
	secret := regexp.MustCompile(`secret|api_key|password|verifier|^token$`)
	person := regexp.MustCompile(`^(user_id|actor|owner|assignee|subject)$|_by$`)
	notPerson := map[string]bool{"memory_items.superseded_by": true}
	handled := map[string]bool{}
	for table, cols := range datarights.PersonColumns() {
		for _, c := range cols {
			handled[table+"."+c] = true
		}
	}
	orgTables, err := datarights.OrgTables(admin, f.hub.Store)
	must(t, err)
	isOrg := map[string]bool{}
	for _, t := range orgTables {
		isOrg[t] = true
	}
	for rows.Next() {
		var table, col string
		must(t, rows.Scan(&table, &col))
		if isOrg[table] && secret.MatchString(col) && !datarights.Dropped(table, col) {
			t.Errorf("%s.%s looks like a credential and goes into exports", table, col)
		}
		if person.MatchString(col) && !notPerson[table+"."+col] && !handled[table+"."+col] {
			t.Errorf("%s.%s names a person and the erasure leaves it", table, col)
		}
	}
}

func TestErase(t *testing.T) {
	t.Setenv("FIREGUILD_SECRET_KEY", "datarights-test-master-key-0123")
	f := setup(t)
	decision, note := people(t, f)
	ctx := context.Background()
	st := f.hub.Store

	if _, err := datarights.Erase(ctx, f.hub.Config, st, "ana", "an"); !errors.Is(err, datarights.ErrConfirm) {
		t.Fatalf("a mistyped confirmation erases nothing: %v", err)
	}
	if _, err := datarights.Erase(ctx, f.hub.Config, st, "bob", "bob"); err == nil || !strings.Contains(err.Error(), "last owner") {
		t.Fatalf("the last owner stays: %v", err)
	}
	rep, err := datarights.Erase(ctx, f.hub.Config, st, "ana", "ana")
	must(t, err)
	if !strings.HasPrefix(rep.Pseudonym, "erased-") || rep.Deleted["memory_events"] != 1 || rep.Deleted["users"] != 1 || len(rep.Skills) != 1 {
		t.Fatalf("report: %+v", rep)
	}

	if _, err := st.GetUser("ana"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the account is gone: %v", err)
	}
	if _, err := st.ResolveToken(ctx, identity.HashToken(f.tokens["ana"])); err == nil {
		t.Fatal("her tokens stop working")
	}
	// Nothing names her any more.
	for table, cols := range datarights.PersonColumns() {
		for _, c := range cols {
			var n int
			must(t, st.DB().QueryRowContext(admin, `SELECT count(*) FROM `+table+` WHERE `+c+` = 'ana'`).Scan(&n))
			if n != 0 {
				t.Errorf("%s.%s still says ana (%d rows)", table, c, n)
			}
		}
	}
	var n int
	must(t, st.DB().QueryRowContext(admin, `SELECT count(*) FROM memory_items WHERE id = $1`, note).Scan(&n))
	if n != 0 {
		t.Fatal("her working note is erased")
	}
	var by, assignee string
	must(t, st.DB().QueryRowContext(admin, `SELECT created_by FROM memory_items WHERE id = $1`, decision).Scan(&by))
	must(t, st.DB().QueryRowContext(admin, `SELECT assignee FROM cards WHERE title = 'Queue the payments'`).Scan(&assignee))
	if by != rep.Pseudonym || assignee != "" {
		t.Fatalf("the team keeps the decision and the card, without her: %q %q", by, assignee)
	}
	acme, err := f.hub.Org("acme")
	must(t, err)
	if _, err := os.Stat(filepath.Join(acme.Proposals.Repo.Dir, "users", "ana")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("her personal skills leave main: %v", err)
	}
}

func auditEvent(org, action string) audit.Event {
	return audit.Event{Org: org, Actor: "eve", Action: action}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
