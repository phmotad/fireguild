// Package setup writes FireGuild into the MCP configuration of coding
// agents on a developer's machine. It never writes a token: either the
// agent signs in with OAuth on first use, or the config references an
// environment variable that holds a token.
package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ServerName is the key FireGuild uses in every client config.
const ServerName = "fireguild"

// Options describe what to write.
type Options struct {
	// Endpoint is the MCP URL, for example https://guild.example.com/mcp.
	Endpoint string
	// Repo is the folder's git remote, sent as Fireguild-Repo.
	Repo string
	// Project, when set, is sent as Fireguild-Project instead of the repo.
	Project string
	// Profile, when set, is sent as Fireguild-Profile: the connector tools
	// the session lists up front.
	Profile string
	// TokenEnv names an environment variable holding a token. Empty means
	// the client signs in with OAuth.
	TokenEnv string
	// Command is the path of the fireguild binary, for command hooks.
	Command string
}

// Endpoint turns a server address into its MCP endpoint.
func Endpoint(server string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(server), "/")
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		return "", fmt.Errorf("server must be an http(s) URL, got %q", server)
	}
	if !strings.HasSuffix(s, "/mcp") {
		s += "/mcp"
	}
	return s, nil
}

// GitRemote returns the origin remote of dir, or "" if there is none.
func GitRemote(dir string) string {
	out, err := exec.Command("git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// GitBranch is the branch checked out in dir; "" outside a repository or
// on a detached HEAD.
func GitBranch(dir string) string {
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "-q", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (o Options) headers(tokenRef string) map[string]string {
	h := map[string]string{}
	if o.Project != "" {
		h["Fireguild-Project"] = o.Project
	} else if o.Repo != "" {
		h["Fireguild-Repo"] = o.Repo
	}
	if o.Profile != "" {
		h["Fireguild-Profile"] = o.Profile
	}
	if o.TokenEnv != "" && tokenRef != "" {
		h["Authorization"] = "Bearer " + tokenRef
	}
	return h
}

// Change is one file written (or that would be written).
type Change struct {
	Client string
	Path   string
	Before []byte
	After  []byte
	// Show is what a dry run prints: the FireGuild part only, so a shared
	// global file is not dumped to the terminal.
	Show []byte
	Note string
}

// ClaudeCode writes the project-scoped .mcp.json read by Claude Code.
// Claude Code expands ${VAR} in it, so a token stays in the environment.
func ClaudeCode(dir string, o Options) (Change, error) {
	path := filepath.Join(dir, ".mcp.json")
	server := map[string]any{"type": "http", "url": o.Endpoint}
	if h := o.headers("${" + o.TokenEnv + "}"); len(h) > 0 {
		server["headers"] = h
	}
	return mergeJSON("claude-code", path, server)
}

// Cursor writes the project-scoped .cursor/mcp.json.
func Cursor(dir string, o Options) (Change, error) {
	path := filepath.Join(dir, ".cursor", "mcp.json")
	server := map[string]any{"url": o.Endpoint}
	if h := o.headers("${env:" + o.TokenEnv + "}"); len(h) > 0 {
		server["headers"] = h
	}
	return mergeJSON("cursor", path, server)
}

func mergeJSON(clientName, path string, server map[string]any) (Change, error) {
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
	servers, _ := doc["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers[ServerName] = server
	doc["mcpServers"] = servers
	after, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Change{}, err
	}
	shown, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{ServerName: server}}, "", "  ")
	return Change{Client: clientName, Path: path, Before: before, After: append(after, '\n'), Show: append(shown, '\n')}, nil
}

// Codex writes ~/.codex/config.toml. That file is global, so the folder's
// repository is not sent; only a fixed project (o.Project) is.
func Codex(home string, o Options) (Change, error) {
	path := filepath.Join(home, ".codex", "config.toml")
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Change{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[mcp_servers.%s]\nurl = %s\n", ServerName, strconv.Quote(o.Endpoint))
	if o.TokenEnv != "" {
		fmt.Fprintf(&b, "bearer_token_env_var = %s\n", strconv.Quote(o.TokenEnv))
	}
	var hh []string
	if o.Project != "" {
		hh = append(hh, strconv.Quote("Fireguild-Project")+" = "+strconv.Quote(o.Project))
	}
	if o.Profile != "" {
		hh = append(hh, strconv.Quote("Fireguild-Profile")+" = "+strconv.Quote(o.Profile))
	}
	if len(hh) > 0 {
		fmt.Fprintf(&b, "http_headers = { %s }\n", strings.Join(hh, ", "))
	}
	after := replaceTOMLTable(string(before), "mcp_servers."+ServerName, b.String())
	note := ""
	if o.Project == "" {
		note = "Codex config is global: the project is not detected per folder (use -project or a token pinned to a project)"
	}
	return Change{Client: "codex", Path: path, Before: before, After: []byte(after), Show: []byte(b.String()), Note: note}, nil
}

// replaceTOMLTable removes table name (and its sub-tables) from doc and
// appends block. It works on lines, which is enough for config files.
func replaceTOMLTable(doc, name, block string) string {
	var out []string
	skipping := false
	for _, line := range strings.Split(doc, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			header := strings.Trim(t, "[] ")
			skipping = header == name || strings.HasPrefix(header, name+".")
		}
		if !skipping {
			out = append(out, line)
		}
	}
	res := strings.TrimRight(strings.Join(out, "\n"), "\n")
	if res != "" {
		res += "\n\n"
	}
	return res + block
}

// Apply writes a change, keeping a .bak copy of the previous file.
func Apply(c Change) error {
	if bytes.Equal(c.Before, c.After) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o755); err != nil {
		return err
	}
	if len(c.Before) > 0 {
		if err := os.WriteFile(c.Path+".bak", c.Before, 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(c.Path, c.After, 0o644)
}

// Clients lists the supported clients.
func Clients() []string {
	out := []string{"claude-code", "cursor", "codex", "hermes"}
	sort.Strings(out)
	return out
}
