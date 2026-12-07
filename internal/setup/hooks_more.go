package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Cursor and Codex run only command hooks, so every event goes through
// `fireguild hook`. Their hooks live in the person's own config folder
// (~/.cursor, $CODEX_HOME), never in the repository, and serve every
// folder: the command finds the project from the folder the event names.

// cursorHookEvents are the Cursor hooks FireGuild records, with a timeout
// in seconds.
var cursorHookEvents = []struct {
	event   string
	timeout int
}{
	{"sessionStart", 10},
	{"beforeSubmitPrompt", 5},
	{"afterFileEdit", 5},
	{"afterShellExecution", 5},
	{"preCompact", 5},
	{"sessionEnd", 10},
}

// codexHookEvents are the Codex hooks FireGuild records. Codex has no
// session end: a session is summarized once it has been idle for a while.
var codexHookEvents = []struct {
	event, matcher string
	timeout        int
}{
	{"SessionStart", "", 10},
	{"UserPromptSubmit", "", 5},
	{"PostToolUse", "Bash|apply_patch", 5},
	{"PreCompact", "", 5},
}

// ErrNoCommand: hooks need an installed fireguild binary.
var ErrNoCommand = errors.New("hooks run the fireguild binary: run setup with an installed fireguild (not go run)")

// CursorHooks writes FireGuild's hooks into ~/.cursor/hooks.json, Cursor's
// personal hooks file. Other hooks are kept; earlier FireGuild hooks are
// replaced.
func CursorHooks(home string, o Options) (Change, error) {
	if o.Command == "" {
		return Change{}, ErrNoCommand
	}
	o = globalHooks(o)
	path := filepath.Join(home, ".cursor", "hooks.json")
	doc, before, err := readJSON(path)
	if err != nil {
		return Change{}, err
	}
	if _, ok := doc["version"]; !ok {
		doc["version"] = 1
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	ours := map[string]any{}
	for _, he := range cursorHookEvents {
		entry := map[string]any{"command": globalHookCommand(o, "cursor", he.timeout), "timeout": he.timeout}
		var kept []any
		list, _ := hooks[he.event].([]any)
		for _, h := range list {
			if hm, _ := h.(map[string]any); !isOurCommand(hm) {
				kept = append(kept, h)
			}
		}
		hooks[he.event] = append(kept, entry)
		ours[he.event] = []any{entry}
	}
	doc["hooks"] = hooks
	return jsonChange("cursor hooks", path, before, doc, map[string]any{"version": 1, "hooks": ours}, hookNote(o, "Cursor"))
}

// CodexHooks writes FireGuild's hooks into hooks.json in Codex's home
// ($CODEX_HOME, else ~/.codex).
func CodexHooks(codexHome string, o Options) (Change, error) {
	if o.Command == "" {
		return Change{}, ErrNoCommand
	}
	o = globalHooks(o)
	path := filepath.Join(codexHome, "hooks.json")
	doc, before, err := readJSON(path)
	if err != nil {
		return Change{}, err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	ours := map[string]any{}
	for _, he := range codexHookEvents {
		group := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": globalHookCommand(o, "codex", he.timeout), "timeout": he.timeout}}}
		if he.matcher != "" {
			group["matcher"] = he.matcher
		}
		hooks[he.event] = append(withoutOurs(hooks[he.event], "", o.Command), group)
		ours[he.event] = []any{group}
	}
	doc["hooks"] = hooks
	return jsonChange("codex hooks", path, before, doc, map[string]any{"hooks": ours}, hookNote(o, "Codex"))
}

// CodexHome is Codex's config folder: $CODEX_HOME, else ~/.codex.
func CodexHome(home string) string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	return filepath.Join(home, ".codex")
}

// globalHooks: a personal hooks file serves every folder, so the repository
// of the folder setup ran in is not written; a chosen project is.
func globalHooks(o Options) Options {
	if o.TokenEnv == "" {
		o.TokenEnv = DefaultTokenEnv
	}
	o.Repo = ""
	return o
}

func hookNote(o Options, client string) string {
	note := client + " hooks send sessions to FireGuild with the token in $" + o.TokenEnv + "; without it they fail quietly and the agent goes on. " +
		client + " must see the variable: set it where " + client + " starts (your shell profile, or the system environment for the app)"
	if o.Project == "" {
		note += ". The project comes from the git remote of each folder"
	} else {
		note += ". Every session goes to project " + o.Project + ", in any folder"
	}
	return note
}

// globalHookCommand runs `fireguild hook` for client. It gives up a second
// before the client would stop it.
func globalHookCommand(o Options, client string, timeout int) string {
	args := []string{strings.ReplaceAll(o.Command, `\`, "/"), "hook", "-server", strings.TrimSuffix(o.Endpoint, "/mcp"), "-client", client,
		"-timeout", strconv.Itoa(max(timeout-1, 1)) + "s"}
	if o.Project != "" {
		args = append(args, "-project", o.Project)
	}
	if o.TokenEnv != DefaultTokenEnv {
		args = append(args, "-token-env", o.TokenEnv)
	}
	for i, a := range args {
		args[i] = shellArg(a)
	}
	return strings.Join(args, " ")
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellArg quotes an argument only when it needs it: an unquoted program
// path also runs in PowerShell, where a quoted one would not.
func shellArg(s string) string {
	if plainArg.MatchString(s) {
		return s
	}
	return strconv.Quote(s)
}

// isOurCommand reports whether a hook entry runs `fireguild hook`.
func isOurCommand(h map[string]any) bool {
	c, _ := h["command"].(string)
	return strings.Contains(c, " hook -server ") && strings.Contains(c, "fireguild")
}

func readJSON(path string) (map[string]any, []byte, error) {
	before, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	doc := map[string]any{}
	if len(bytes.TrimSpace(before)) > 0 {
		if err := json.Unmarshal(before, &doc); err != nil {
			return nil, nil, fmt.Errorf("%s is not valid JSON; fix it first: %w", path, err)
		}
	}
	return doc, before, nil
}

func jsonChange(client, path string, before []byte, doc, shown map[string]any, note string) (Change, error) {
	after, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Change{}, err
	}
	show, _ := json.MarshalIndent(shown, "", "  ")
	return Change{Client: client, Path: path, Before: before, After: append(after, '\n'), Show: append(show, '\n'), Note: note}, nil
}
