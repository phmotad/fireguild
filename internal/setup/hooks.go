package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultTokenEnv is the variable hooks and headless agents read the token
// from when none is given.
const DefaultTokenEnv = "FIREGUILD_TOKEN"

// hookEvents are the Claude Code events FireGuild records, with the tools
// whose use matters (the rest would only add traffic) and a timeout in
// seconds. SessionStart waits a little longer: it brings back the context.
//
// SessionStart runs before MCP is connected and takes only command hooks,
// so it calls `fireguild hook`, which posts the event and prints the
// context the server answers with. The rest are HTTP hooks: no process
// starts for each tool call.
var hookEvents = []struct {
	event, matcher string
	timeout        int
}{
	{"SessionStart", "", 10},
	{"UserPromptSubmit", "", 5},
	{"PostToolUse", "Write|Edit|MultiEdit|NotebookEdit|Bash", 5},
	{"PreCompact", "", 5},
	{"SessionEnd", "", 10},
}

// HooksURL is where an agent's hooks post, for an MCP endpoint.
func HooksURL(endpoint, client string) string {
	return strings.TrimSuffix(endpoint, "/mcp") + "/hooks/" + client
}

// ClaudeCodeHooks writes FireGuild's HTTP hooks into
// .claude/settings.local.json, the personal settings file that is not
// committed: each developer opts in with their own token. Hooks cannot
// sign in with OAuth, so they always read a token from o.TokenEnv
// (default FIREGUILD_TOKEN). Other hooks in the file are kept; earlier
// FireGuild hooks are replaced.
func ClaudeCodeHooks(dir string, o Options) (Change, error) {
	if o.TokenEnv == "" {
		o.TokenEnv = DefaultTokenEnv
	}
	path := filepath.Join(dir, ".claude", "settings.local.json")
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Change{}, err
	}
	doc := map[string]any{}
	if len(bytes.TrimSpace(before)) > 0 {
		if err := json.Unmarshal(before, &doc); err != nil {
			return Change{}, fmt.Errorf("%s is not valid JSON; fix it first: %w", path, err)
		}
	}
	url := HooksURL(o.Endpoint, "claude-code")
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	ours := map[string]any{}
	note := "hooks send sessions to FireGuild with the token in $" + o.TokenEnv + "; without it they fail quietly and the agent goes on"
	for _, he := range hookEvents {
		hook := map[string]any{
			"type": "http", "url": url, "timeout": he.timeout,
			"headers":        o.headers("$" + o.TokenEnv),
			"allowedEnvVars": []string{o.TokenEnv},
		}
		if he.event == "SessionStart" {
			if o.Command == "" {
				note += "; the session context at start needs the fireguild binary, run setup with an installed fireguild"
				continue
			}
			hook = map[string]any{"type": "command", "timeout": he.timeout, "command": hookCommand(o)}
		}
		group := map[string]any{"hooks": []any{hook}}
		if he.matcher != "" {
			group["matcher"] = he.matcher
		}
		groups := withoutOurs(hooks[he.event], url, o.Command)
		hooks[he.event] = append(groups, group)
		ours[he.event] = []any{group}
	}
	doc["hooks"] = hooks
	after, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Change{}, err
	}
	shown, _ := json.MarshalIndent(map[string]any{"hooks": ours}, "", "  ")
	return Change{Client: "claude-code hooks", Path: path, Before: before, After: append(after, '\n'), Show: append(shown, '\n'), Note: note}, nil
}

// hookCommand is the SessionStart command line. Forward slashes and quotes
// work in the shells Claude Code uses on every platform.
func hookCommand(o Options) string {
	exe := strings.ReplaceAll(o.Command, `\`, "/")
	cmd := fmt.Sprintf("%q hook -server %q -client claude-code", exe, strings.TrimSuffix(o.Endpoint, "/mcp"))
	if o.Project != "" {
		cmd += fmt.Sprintf(" -project %q", o.Project)
	} else if o.Repo != "" {
		cmd += fmt.Sprintf(" -repo %q", o.Repo)
	}
	if o.TokenEnv != DefaultTokenEnv {
		cmd += fmt.Sprintf(" -token-env %q", o.TokenEnv)
	}
	return cmd
}

// withoutOurs drops the hook groups that post to url or run `fireguild hook`.
func withoutOurs(v any, url, command string) []any {
	groups, _ := v.([]any)
	out := []any{}
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		list, _ := gm["hooks"].([]any)
		mine := false
		for _, h := range list {
			hm, _ := h.(map[string]any)
			if hm == nil {
				continue
			}
			if hm["url"] == url {
				mine = true
			}
			if c, _ := hm["command"].(string); strings.Contains(c, " hook -server ") && strings.Contains(c, "fireguild") {
				mine = true
			}
		}
		if !mine {
			out = append(out, g)
		}
	}
	return out
}

// Hermes writes the FireGuild server into Hermes Agent's config
// (~/.hermes/config.yaml, mcp_servers). Hermes usually runs headless, on a
// VPS or behind a chat app, so it authenticates with a token from the
// environment (Hermes resolves ${VAR}, including from ~/.hermes/.env)
// rather than a browser sign-in. It works in no folder, so the project
// comes from o.Project or a token pinned to a project.
func Hermes(hermesHome string, o Options) (Change, error) {
	if o.TokenEnv == "" {
		o.TokenEnv = DefaultTokenEnv
	}
	path := filepath.Join(hermesHome, "config.yaml")
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Change{}, err
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(before)) > 0 {
		if err := yaml.Unmarshal(before, &doc); err != nil {
			return Change{}, fmt.Errorf("%s is not valid YAML; fix it first: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return Change{}, fmt.Errorf("%s: the top level must be a mapping", path)
	}
	o.Repo = "" // Hermes is not tied to a folder
	headers := o.headers("${" + o.TokenEnv + "}")
	entry := map[string]any{"url": o.Endpoint, "headers": headers, "timeout": 120}
	var entryNode yaml.Node
	if err := entryNode.Encode(entry); err != nil {
		return Change{}, err
	}
	servers := mappingValue(root, "mcp_servers")
	setMapping(servers, ServerName, &entryNode)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return Change{}, err
	}
	shown, _ := yaml.Marshal(map[string]any{"mcp_servers": map[string]any{ServerName: entry}})
	note := "set " + o.TokenEnv + " in Hermes' environment (for example ~/.hermes/.env) to a FireGuild token"
	if o.Project == "" {
		note += "; no project is sent (use -project or a token pinned to a project)"
	}
	return Change{Client: "hermes", Path: path, Before: before, After: buf.Bytes(), Show: shown, Note: note}, nil
}

// mappingValue returns the mapping under key, creating it.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			if v.Kind != yaml.MappingNode {
				*v = yaml.Node{Kind: yaml.MappingNode}
			}
			return v
		}
	}
	v := &yaml.Node{Kind: yaml.MappingNode}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
	return v
}

// setMapping sets key in m to v, replacing an earlier value.
func setMapping(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
}

// HermesHome is Hermes' config folder: $HERMES_HOME, else ~/.hermes.
func HermesHome(home string) string {
	if h := os.Getenv("HERMES_HOME"); h != "" {
		return h
	}
	return filepath.Join(home, ".hermes")
}
