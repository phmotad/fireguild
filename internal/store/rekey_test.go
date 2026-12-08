package store

import (
	"errors"
	"testing"

	"github.com/phmotad/fireguild/internal/secret"
)

func TestRekey(t *testing.T) {
	s := seed(t)
	prev, err := secret.New("the old master key, long enough")
	must(t, err)
	next, err := secret.New("the new master key, long enough")
	must(t, err)
	seal := func(plain, where string) string {
		v, err := prev.Seal(plain, where)
		must(t, err)
		return v
	}
	d := s.all("admin")
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO llm_providers(org, name, preset, kind, base_url, api_key, updated_by, updated_at) VALUES('acme','openrouter','openrouter','openai','https://x',$1,'root',1)`, []any{seal("llm key", "llm:acme:openrouter")}},
		{`INSERT INTO git_hooks(org, provider, secret, secret_hint, token, updated_by, updated_at) VALUES('acme','github',$1,'h',$2,'root',1)`, []any{seal("hook secret", "git:acme:github:secret"), seal("api token", "git:acme:github:token")}},
		{`INSERT INTO connectors(org, slug, kind, url, secret, oauth_client_secret, created_by, created_at, updated_by, updated_at) VALUES('acme','ops','mcp','https://x',$1,$2,'root',1,'root',1)`, []any{seal("org key", "connector:acme:ops"), seal("client secret", "connector:acme:ops:client")}},
		{`INSERT INTO connector_accounts(org, connector, user_id, kind, secret, created_at, updated_at) VALUES('acme','ops','ana','key',$1,1,1)`, []any{seal("ana's key", "connector:acme:ops:user:ana")}},
		{`INSERT INTO connectors(org, slug, kind, url, created_by, created_at, updated_by, updated_at) VALUES('acme','plain','mcp','https://x','root',1,'root',1)`, nil},
	} {
		_, err := d.Exec(q.sql, q.args...)
		must(t, err)
	}

	rep, err := s.Rekey(prev, next)
	must(t, err)
	total := 0
	for _, n := range rep.Resealed {
		total += n
	}
	if total != 6 || rep.Already != 0 {
		t.Fatalf("rekey: %+v", rep)
	}
	check := func(query, where, want string) {
		t.Helper()
		var sealed string
		must(t, d.QueryRow(query).Scan(&sealed))
		if got, err := next.Open(sealed, where); err != nil || got != want {
			t.Fatalf("%s: %q, %v", where, got, err)
		}
		if _, err := prev.Open(sealed, where); err == nil {
			t.Fatalf("%s still opens with the old key", where)
		}
	}
	check(`SELECT api_key FROM llm_providers`, "llm:acme:openrouter", "llm key")
	check(`SELECT secret FROM git_hooks`, "git:acme:github:secret", "hook secret")
	check(`SELECT token FROM git_hooks`, "git:acme:github:token", "api token")
	check(`SELECT secret FROM connectors WHERE slug='ops'`, "connector:acme:ops", "org key")
	check(`SELECT oauth_client_secret FROM connectors WHERE slug='ops'`, "connector:acme:ops:client", "client secret")
	check(`SELECT secret FROM connector_accounts`, "connector:acme:ops:user:ana", "ana's key")

	// Again: nothing to do.
	rep, err = s.Rekey(prev, next)
	must(t, err)
	if len(rep.Resealed) != 0 || rep.Already != 6 {
		t.Fatalf("second rekey: %+v", rep)
	}

	// A value neither key opens stops it, and nothing changes.
	other, _ := secret.New("a third key nobody kept, long")
	bad, _ := other.Seal("lost", "llm:acme:lost")
	_, err = d.Exec(`INSERT INTO llm_providers(org, name, preset, kind, base_url, api_key, updated_by, updated_at) VALUES('acme','lost','x','openai','https://x',$1,'root',1)`, bad)
	must(t, err)
	newer, _ := secret.New("yet another key, long enough")
	if _, err := s.Rekey(next, newer); !errors.Is(err, ErrUnsealable) {
		t.Fatalf("unsealable: %v", err)
	}
	check(`SELECT api_key FROM llm_providers WHERE name='openrouter'`, "llm:acme:openrouter", "llm key")
}
