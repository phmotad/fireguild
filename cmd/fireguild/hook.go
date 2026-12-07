package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/phmotad/fireguild/internal/setup"
)

// cmdHook is a command hook for events that cannot use HTTP hooks (Claude
// Code's SessionStart): it posts the hook JSON from stdin to the server and
// prints the answer, which the agent adds to its context. It always exits
// 0, so a slow or unreachable server never blocks the agent; problems go to
// stderr.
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
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, setup.HooksURL(endpoint, *client), bytes.NewReader(body))
	if err != nil {
		return fail("%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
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
