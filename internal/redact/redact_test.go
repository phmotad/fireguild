package redact

import (
	"strings"
	"testing"
)

func TestSecrets(t *testing.T) {
	for _, c := range []struct{ in, kind string }{
		{"token ghp_abcdefghijklmnopqrstuvwxyz0123456789AB here", "github-token"},
		{"github_pat_11ABCDEFG0abcdefghijklmnopqrstuvwxyz0123456789abcdefghij", "github-token"},
		{"glpat-abcdefghij0123456789xy", "gitlab-token"},
		{"key AKIAIOSFODNN7EXAMPLE", "aws-access-key"},
		{"OPENAI sk-proj-abcdefghijklmnopqrstuvwx0123", "api-key"},
		{"anthropic sk-ant-api03-abcdefghijklmnopqrstuv", "api-key"},
		{"xoxb-1234567890-abcdefghij", "slack-token"},
		{"Authorization: Bearer abcdefghijklmnop.qrstuvwx", "bearer-token"},
		{"postgres://fireguild:s3cr3t-pass@db:5432/fg", "url-password"},
		{"password = hunter2hunter2", "assigned-secret"},
		{`"api_key": "abcd1234efgh"`, "assigned-secret"},
		{"senha: minhaSenha123", "assigned-secret"},
		{"fg_abcdefghijklmnopqrstuvwxyz0123456789ABCD", "fireguild-token"},
		{"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U", "jwt"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----", "private-key"},
		{"random Zq8xT2mV9pL4kR7wN3bY6cH1fJ5sD0gA tail", "high-entropy"},
	} {
		r := Text(c.in, Default)
		if len(r.Findings) == 0 || r.Findings[0].Kind != c.kind {
			t.Errorf("%q: got %+v (%q)", c.in, r.Findings, r.Text)
		}
		if !strings.Contains(r.Text, "[redacted:"+c.kind+"]") {
			t.Errorf("%q: not masked: %q", c.in, r.Text)
		}
	}
	// The user name of a URL stays; only the password goes.
	if r := Text("postgres://fireguild:s3cr3t@db/x", Default); r.Text != "postgres://fireguild:[redacted:url-password]@db/x" {
		t.Errorf("url: %q", r.Text)
	}
}

func TestKeeps(t *testing.T) {
	for _, s := range []string{
		"commit 4f1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c fixed it",
		"sha256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"see internal/billing/retry_with_backoff_and_jitter.go",
		"the token expired yesterday",
		"password policy: at least 12 characters",
		"call 11987654321 later", // not a valid CPF
		"mail ana@acme.com",
	} {
		if r := Text(s, Default); r.Text != s {
			t.Errorf("%q became %q", s, r.Text)
		}
	}
}

func TestPersonalData(t *testing.T) {
	r := Text("CPF 529.982.247-25, e-mail ana@acme.com, fone (38) 99999-1234", Options{CPF: true, Emails: true, Phones: true})
	for _, k := range []string{"cpf", "email", "phone"} {
		if !strings.Contains(r.Text, "[redacted:"+k+"]") {
			t.Errorf("%s not masked: %q", k, r.Text)
		}
	}
	if r := Text("CPF 52998224725", Default); !strings.Contains(r.Text, "[redacted:cpf]") {
		t.Errorf("bare CPF: %q", r.Text)
	}
}
