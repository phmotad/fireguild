package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/phmotad/fireguild/internal/setup"
)

func cmdSetup(out io.Writer, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	server := fs.String("server", os.Getenv("FIREGUILD_SERVER"), "FireGuild address, for example https://guild.example.com")
	clients := fs.String("clients", "claude-code,cursor", "comma-separated: "+strings.Join(setup.Clients(), ", "))
	dir := fs.String("dir", ".", "project folder (where .mcp.json and .cursor/ live)")
	project := fs.String("project", "", "send this project instead of detecting it from the git remote")
	profile := fs.String("profile", "", "connector tool profile the sessions list up front (Fireguild-Profile)")
	tokenEnv := fs.String("token-env", "", "environment variable holding a token; empty means sign in with OAuth")
	dryRun := fs.Bool("dry-run", false, "show what would change without writing")
	hooks := fs.Bool("hooks", false, "also install hooks that record sessions, for Claude Code, Cursor and Codex (needs a token in -token-env, default "+setup.DefaultTokenEnv+")")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	if *server == "" {
		return fmt.Errorf("setup needs -server (or FIREGUILD_SERVER)")
	}
	endpoint, err := setup.Endpoint(*server)
	if err != nil {
		return err
	}
	opts := setup.Options{Endpoint: endpoint, Project: *project, Profile: *profile, TokenEnv: *tokenEnv}
	if exe, err := os.Executable(); err == nil && !strings.Contains(exe, "go-build") {
		opts.Command = exe
	}
	if opts.Project == "" {
		opts.Repo = setup.GitRemote(*dir)
	}
	home, _ := os.UserHomeDir()

	var changes []setup.Change
	for _, c := range strings.Split(*clients, ",") {
		var ch setup.Change
		switch strings.TrimSpace(c) {
		case "claude-code":
			ch, err = setup.ClaudeCode(*dir, opts)
		case "cursor":
			ch, err = setup.Cursor(*dir, opts)
		case "codex":
			ch, err = setup.Codex(home, opts)
		case "hermes":
			ch, err = setup.Hermes(setup.HermesHome(home), opts)
		case "":
			continue
		default:
			return fmt.Errorf("unknown client %q (supported: %s)", c, strings.Join(setup.Clients(), ", "))
		}
		if err != nil {
			return err
		}
		changes = append(changes, ch)
		if !*hooks {
			continue
		}
		var hk setup.Change
		switch strings.TrimSpace(c) {
		case "claude-code":
			hk, err = setup.ClaudeCodeHooks(*dir, opts)
		case "cursor":
			hk, err = setup.CursorHooks(home, opts)
		case "codex":
			hk, err = setup.CodexHooks(setup.CodexHome(home), opts)
		default:
			continue
		}
		if errors.Is(err, setup.ErrNoCommand) {
			fmt.Fprintf(out, "%s hooks: skipped: %v\n", strings.TrimSpace(c), err)
			continue
		}
		if err != nil {
			return fmt.Errorf("%s hooks: %w", strings.TrimSpace(c), err)
		}
		changes = append(changes, hk)
	}

	fmt.Fprintf(out, "FireGuild endpoint: %s\n", endpoint)
	switch {
	case opts.Project != "":
		fmt.Fprintf(out, "Project: %s\n", opts.Project)
	case opts.Repo != "":
		fmt.Fprintf(out, "Project: detected by the server from %s\n", opts.Repo)
	default:
		fmt.Fprintln(out, "Project: none (no git remote here; use -project to choose one)")
	}
	for _, ch := range changes {
		verb := "updated"
		if *dryRun {
			verb = "would update"
			fmt.Fprintf(out, "\n--- %s (%s), FireGuild entry:\n%s", ch.Path, ch.Client, ch.Show)
		} else if err := setup.Apply(ch); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %s %s\n", ch.Client, verb, ch.Path)
		if ch.Note != "" {
			fmt.Fprintf(out, "  note: %s\n", ch.Note)
		}
	}
	headless := *hooks || strings.Contains(*clients, "hermes")
	switch {
	case *tokenEnv != "":
		fmt.Fprintf(out, "\nThe configs read the token from $%s; set it in your shell profile, not in a file you commit.\n", *tokenEnv)
	case headless:
		fmt.Fprintf(out, "\nHooks and Hermes read a token from $%s: create one in the panel (Tokens) with memory:write and set it in your environment.\n", setup.DefaultTokenEnv)
		if strings.Contains(*clients, "claude-code") || strings.Contains(*clients, "cursor") {
			fmt.Fprintln(out, "Claude Code and Cursor still sign in with the browser on first use.")
		}
	default:
		fmt.Fprintln(out, "\nOpen your agent: on first use it opens the browser to sign in to FireGuild.")
	}
	return nil
}
