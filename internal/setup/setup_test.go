package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeCodeMergesAndNeverWritesTokens(t *testing.T) {
	dir := t.TempDir()
	existing := `{"mcpServers":{"other":{"type":"stdio","command":"x"}},"keep":true}`
	if err := os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := ClaudeCode(dir, Options{Endpoint: "https://g.example.com/mcp", Repo: "git@github.com:acme/site.git", TokenEnv: "FIREGUILD_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(c); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	b, _ := os.ReadFile(filepath.Join(dir, ".mcp.json"))
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	servers := doc["mcpServers"].(map[string]any)
	fg := servers["fireguild"].(map[string]any)
	h := fg["headers"].(map[string]any)
	if servers["other"] == nil || doc["keep"] != true {
		t.Fatal("other servers and keys must be kept")
	}
	if fg["type"] != "http" || h["Fireguild-Repo"] != "git@github.com:acme/site.git" || h["Authorization"] != "Bearer ${FIREGUILD_TOKEN}" {
		t.Fatalf("unexpected entry %v", fg)
	}
	if _, err := os.Stat(filepath.Join(dir, ".mcp.json.bak")); err != nil {
		t.Fatal("a backup of the previous file is kept")
	}

	// OAuth mode: no Authorization header at all.
	c, _ = Cursor(dir, Options{Endpoint: "https://g.example.com/mcp", Project: "site"})
	if strings.Contains(string(c.After), "Authorization") || !strings.Contains(string(c.After), `"Fireguild-Project": "site"`) {
		t.Fatalf("unexpected cursor config %s", c.After)
	}

	if err := os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ClaudeCode(dir, Options{Endpoint: "x"}); err == nil {
		t.Fatal("an invalid file is never overwritten")
	}
}

func TestCodexReplacesItsTable(t *testing.T) {
	doc := "model = \"o4\"\n\n[mcp_servers.fireguild]\nurl = \"old\"\n\n[mcp_servers.fireguild.env]\nA = \"1\"\n\n[mcp_servers.github]\nurl = \"gh\"\n"
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(doc), 0o644)
	c, err := Codex(home, Options{Endpoint: "https://g.example.com/mcp", TokenEnv: "FIREGUILD_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(c.After)
	for _, want := range []string{`model = "o4"`, "[mcp_servers.github]", `url = "https://g.example.com/mcp"`, `bearer_token_env_var = "FIREGUILD_TOKEN"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, `"old"`) || strings.Contains(got, "fireguild.env") || strings.Count(got, "[mcp_servers.fireguild]") != 1 {
		t.Fatalf("old table not replaced:\n%s", got)
	}
	if c.Note == "" {
		t.Fatal("codex without a project should explain the limitation")
	}
}

func TestEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"https://g.example.com":      "https://g.example.com/mcp",
		"https://g.example.com/":     "https://g.example.com/mcp",
		"https://g.example.com/mcp/": "https://g.example.com/mcp",
	} {
		if got, err := Endpoint(in); err != nil || got != want {
			t.Errorf("Endpoint(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := Endpoint("g.example.com"); err == nil {
		t.Error("a scheme is required")
	}
}
