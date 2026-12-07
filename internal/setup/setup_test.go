package setup

import (
	"encoding/json"
	"errors"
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

func TestClaudeCodeHooks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".claude", "settings.local.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(`{"permissions":{"allow":["Bash(go test:*)"]},"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"lint.sh"}]}]}}`), 0o644)
	o := Options{Endpoint: "https://guild.example.com/mcp", Repo: "git@github.com:acme/app.git", Command: `C:\Program Files\fg\fireguild.exe`}
	for range 2 { // running setup twice does not duplicate the hooks
		ch, err := ClaudeCodeHooks(dir, o)
		if err != nil {
			t.Fatal(err)
		}
		if err := Apply(ch); err != nil {
			t.Fatal(err)
		}
	}
	var doc map[string]any
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["permissions"] == nil {
		t.Fatal("other settings are kept")
	}
	hooks := doc["hooks"].(map[string]any)
	post := hooks["PostToolUse"].([]any)
	if len(post) != 2 || post[0].(map[string]any)["matcher"] != "Bash" {
		t.Fatalf("other hooks are kept, ours once: %s", b)
	}
	ours := post[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	h := ours["headers"].(map[string]any)
	if ours["type"] != "http" || ours["url"] != "https://guild.example.com/hooks/claude-code" ||
		h["Authorization"] != "Bearer $FIREGUILD_TOKEN" || h["Fireguild-Repo"] != "git@github.com:acme/app.git" ||
		ours["allowedEnvVars"].([]any)[0] != "FIREGUILD_TOKEN" {
		t.Fatalf("hook: %v", ours)
	}
	start := hooks["SessionStart"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	if start["type"] != "command" || start["command"] != `"C:/Program Files/fg/fireguild.exe" hook -server "https://guild.example.com" -client claude-code -repo "git@github.com:acme/app.git"` {
		t.Fatalf("SessionStart runs fireguild hook: %v", start)
	}
	// Without the binary there is no SessionStart hook, and a note says so.
	ch, _ := ClaudeCodeHooks(t.TempDir(), Options{Endpoint: o.Endpoint})
	if strings.Contains(string(ch.After), "SessionStart") || !strings.Contains(ch.Note, "binary") {
		t.Fatalf("no binary: %s", ch.Note)
	}
	for _, ev := range []string{"SessionStart", "UserPromptSubmit", "PreCompact", "SessionEnd"} {
		if len(hooks[ev].([]any)) != 1 {
			t.Errorf("%s: %v", ev, hooks[ev])
		}
	}
	if strings.Contains(string(b), "fg_") {
		t.Fatal("no token is written")
	}
}

func TestHermes(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	os.WriteFile(path, []byte("# my hermes\nmodel:\n  default: some-model # keep me\nmcp_servers:\n  github:\n    command: npx\n"), 0o644)
	o := Options{Endpoint: "https://guild.example.com/mcp", Project: "app", Repo: "ignored"}
	for range 2 {
		ch, err := Hermes(home, o)
		if err != nil {
			t.Fatal(err)
		}
		if err := Apply(ch); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	s := string(b)
	for _, want := range []string{"# my hermes", "# keep me", "github:", "command: npx", "fireguild:", "url: https://guild.example.com/mcp",
		"Authorization: Bearer ${FIREGUILD_TOKEN}", "Fireguild-Project: app"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Count(s, "fireguild:") != 1 || strings.Contains(s, "Fireguild-Repo") {
		t.Fatalf("one entry, no repo:\n%s", s)
	}
	// A fresh config.
	ch, err := Hermes(t.TempDir(), Options{Endpoint: "http://localhost:8080/mcp", TokenEnv: "FG"})
	if err != nil || !strings.Contains(string(ch.After), "Bearer ${FG}") || !strings.Contains(ch.Note, "no project") {
		t.Fatalf("%s %v", ch.After, err)
	}
}

func TestCursorAndCodexHooks(t *testing.T) {
	home := t.TempDir()
	cursor := filepath.Join(home, ".cursor", "hooks.json")
	codex := filepath.Join(home, ".codex", "hooks.json")
	os.MkdirAll(filepath.Dir(cursor), 0o755)
	os.MkdirAll(filepath.Dir(codex), 0o755)
	os.WriteFile(cursor, []byte(`{"version":1,"hooks":{"afterFileEdit":[{"command":"./hooks/format.sh"}]}}`), 0o644)
	os.WriteFile(codex, []byte(`{"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"audit.sh"}]}]}}`), 0o644)
	o := Options{Endpoint: "https://guild.example.com/mcp", Repo: "git@github.com:acme/app.git", Command: `C:\tools\fireguild.exe`, TokenEnv: "MY_TOKEN"}
	for range 2 { // twice: ours once
		for _, f := range []func() (Change, error){
			func() (Change, error) { return CursorHooks(home, o) },
			func() (Change, error) { return CodexHooks(filepath.Join(home, ".codex"), o) },
		} {
			ch, err := f()
			if err != nil {
				t.Fatal(err)
			}
			if err := Apply(ch); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := func(client, timeout string) string {
		return "C:/tools/fireguild.exe hook -server https://guild.example.com -client " + client + " -timeout " + timeout + " -token-env MY_TOKEN"
	}

	var cur struct {
		Version int                         `json:"version"`
		Hooks   map[string][]map[string]any `json:"hooks"`
	}
	b, _ := os.ReadFile(cursor)
	if err := json.Unmarshal(b, &cur); err != nil {
		t.Fatal(err)
	}
	if cur.Version != 1 || len(cur.Hooks["afterFileEdit"]) != 2 || cur.Hooks["afterFileEdit"][0]["command"] != "./hooks/format.sh" {
		t.Fatalf("cursor keeps its hooks: %s", b)
	}
	for _, ev := range []string{"sessionStart", "beforeSubmitPrompt", "afterShellExecution", "preCompact", "sessionEnd"} {
		if len(cur.Hooks[ev]) != 1 {
			t.Fatalf("cursor %s: %s", ev, b)
		}
	}
	if got := cur.Hooks["sessionStart"][0]["command"]; got != want("cursor", "9s") {
		t.Fatalf("cursor command: %v", got)
	}
	if strings.Contains(string(b), "acme/app") {
		t.Fatal("a personal hooks file serves every folder: no repo in it")
	}

	var cdx struct {
		Hooks map[string][]struct {
			Matcher string           `json:"matcher"`
			Hooks   []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	b, _ = os.ReadFile(codex)
	if err := json.Unmarshal(b, &cdx); err != nil {
		t.Fatal(err)
	}
	post := cdx.Hooks["PostToolUse"]
	if len(post) != 2 || post[0].Hooks[0]["command"] != "audit.sh" || post[1].Matcher != "Bash|apply_patch" {
		t.Fatalf("codex PostToolUse: %s", b)
	}
	if h := post[1].Hooks[0]; h["type"] != "command" || h["command"] != want("codex", "4s") {
		t.Fatalf("codex hook: %v", h)
	}
	if len(cdx.Hooks["SessionStart"]) != 1 || len(cdx.Hooks["UserPromptSubmit"]) != 1 || cdx.Hooks["SessionEnd"] != nil {
		t.Fatalf("codex events: %s", b)
	}

	// A chosen project goes into the command; a path with spaces is quoted.
	ch, err := CursorHooks(t.TempDir(), Options{Endpoint: o.Endpoint, Project: "app", Command: "/opt/my tools/fireguild"})
	if err != nil || !strings.Contains(string(ch.After), `\"/opt/my tools/fireguild\" hook -server https://guild.example.com -client cursor -timeout 9s -project app`) {
		t.Fatalf("project: %v %s", err, ch.After)
	}
	if _, err := CodexHooks(t.TempDir(), Options{Endpoint: o.Endpoint}); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("no binary: %v", err)
	}
}
