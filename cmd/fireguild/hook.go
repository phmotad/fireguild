package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/phmotad/fireguild/internal/setup"
)

// cmdHook is a command hook, for clients without HTTP hooks (Cursor,
// Codex) and events that cannot use them (Claude Code's SessionStart): it
// posts the hook JSON from stdin to the server and prints the answer, which
// the agent adds to its context. Without -project or -repo, the project
// comes from the git remote of the folder the event names (cwd, or
// Cursor's first workspace root), so one global hook serves every
// repository. It adds the branch checked out there (git_branch), which
// links the session to the card the branch is named after. It always exits 0, so a slow or unreachable server never
// blocks the agent; problems go to stderr.
func cmdHook(in io.Reader, out, errOut io.Writer, args []string) error {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	server := fs.String("server", os.Getenv("FIREGUILD_SERVER"), "FireGuild address")
	client := fs.String("client", "claude-code", "agent name")
	project := fs.String("project", "", "project slug")
	repo := fs.String("repo", "", "git remote, when no project is given")
	tokenEnv := fs.String("token-env", setup.DefaultTokenEnv, "environment variable holding the token")
	timeout := fs.Duration("timeout", 8*time.Second, "give up after this long")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(errOut, "fireguild hook:", err)
		return nil
	}
	fail := func(format string, a ...any) error {
		fmt.Fprintf(errOut, "fireguild hook: "+format+"\n", a...)
		return nil
	}
	endpoint, err := setup.Endpoint(*server)
	if err != nil {
		return fail("%v", err)
	}
	token := os.Getenv(*tokenEnv)
	if token == "" {
		return fail("$%s is not set; FireGuild does not record this session", *tokenEnv)
	}
	body, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return fail("%v", err)
	}
	dir := eventDir(body)
	body = withBranch(body, dir)
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, setup.HooksURL(endpoint, *client), bytes.NewReader(body))
	if err != nil {
		return fail("%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if *project == "" && *repo == "" && dir != "" {
		*repo = setup.GitRemote(dir)
	}
	if *project != "" {
		req.Header.Set("Fireguild-Project", *project)
	} else if *repo != "" {
		req.Header.Set("Fireguild-Repo", *repo)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fail("%v", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fail("%s: %s", resp.Status, bytes.TrimSpace(answer))
	}
	out.Write(answer)
	return nil
}

// eventDir is the folder a hook event names: cwd, or Cursor's first
// workspace root.
func eventDir(body []byte) string {
	var ev struct {
		Cwd   string   `json:"cwd"`
		Roots []string `json:"workspace_roots"`
	}
	if json.Unmarshal(body, &ev) != nil {
		return ""
	}
	if ev.Cwd == "" && len(ev.Roots) > 0 {
		return ev.Roots[0]
	}
	return ev.Cwd
}

// withBranch adds the branch checked out in dir to the event, unless the
// event has one already or is not a JSON object.
func withBranch(body []byte, dir string) []byte {
	if dir == "" {
		return body
	}
	var ev map[string]any
	if json.Unmarshal(body, &ev) != nil || ev == nil {
		return body
	}
	if _, ok := ev["git_branch"]; ok {
		return body
	}
	branch := setup.GitBranch(dir)
	if branch == "" {
		return body
	}
	ev["git_branch"] = branch
	out, err := json.Marshal(ev)
	if err != nil {
		return body
	}
	return out
}
