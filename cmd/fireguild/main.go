// Command fireguild runs the FireGuild server and administers it.
//
// Administration runs on the server host, against the same data directory
// (for example with docker compose exec). It acts as the instance itself,
// so every change is recorded in the audit log as cli:<os user>.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/backup"
	"github.com/phmotad/fireguild/internal/codemode"
	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/datarights"
	"github.com/phmotad/fireguild/internal/forge"
	"github.com/phmotad/fireguild/internal/gitrepo"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/secret"
	"github.com/phmotad/fireguild/internal/server"
	"github.com/phmotad/fireguild/internal/store"
)

const usage = `FireGuild: one MCP endpoint for your team's skills.

Server
  fireguild serve
  fireguild init      -user <id> [-name n] [-email e]          first superadmin
  fireguild version

Developer machine
  fireguild setup -server https://guild.example.com [-clients claude-code,cursor,codex]
                  [-dir .] [-project p] [-profile dev] [-token-env FIREGUILD_TOKEN] [-dry-run]
      Adds FireGuild to your agents. Without -token-env the agent signs in
      in the browser (OAuth) on first use. Tokens are never written to files.

Local MCP servers (beside the hub, usually in their own container)
  fireguild bridge [-listen 127.0.0.1:8790] [-token-env FIREGUILD_BRIDGE_TOKEN] [-dir d]
                   -- <command> [args...]
      Runs a stdio MCP server and serves its tools at http://<listen>/mcp. Register
      that address as an MCP connector with the token as the organization
      credential. The server gets the bridge's environment without FIREGUILD_*
      variables; it restarts on the next call when it exits.
      -insecure-no-token accepts requests without the token, on loopback only.

Accounts (instance)
  fireguild users add      -user <id> [-name n] [-email e] [-superadmin]
  fireguild users invite   -user <id> [-ttl 7d]                 link to set the password
  fireguild users list
  fireguild users disable  -user <id>                          revokes all tokens
  fireguild users enable   -user <id>
  fireguild users superadmin -user <id> [-off]
  fireguild users erase    -user <id> -confirm <id>
      At the person's request (LGPD, GDPR), for good: their account, tokens,
      raw sessions, working notes, session summaries, private memory,
      credentials and personal skills go; the team's work stays under a
      random pseudonym. Recorded in the audit log.
  fireguild secrets rekey
      With the hub stopped, seals every stored secret again with a new
      FIREGUILD_SECRET_KEY, opening it with FIREGUILD_SECRET_KEY_PREVIOUS.

Organizations
  fireguild orgs add       -org <slug> -owner <user> [-name n] [-auto-publish=false]
  fireguild orgs list
  fireguild orgs set       -org <slug> -auto-publish=<bool>
  fireguild members set    -org o -user u -role owner|admin|member|guest
  fireguild members remove -org o -user u
  fireguild members list   -org o
  fireguild service-accounts add -org o -user <id> [-name n] [-role member]

Teams
  fireguild teams add      -org o -team t [-name n]
  fireguild teams list     -org o
  fireguild teams member   -org o -team t -user u [-role member|maintainer]
  fireguild teams unmember -org o -team t -user u

Projects
  fireguild projects add    -org o -project p [-name n] [-description d]
                            [-visibility internal|private] [-default-role reader|contributor|maintainer]
                            [-repo url]...
  fireguild projects list   -org o
  fireguild projects show   -org o -project p
  fireguild projects set    -org o -project p -visibility v -default-role r
  fireguild projects repo   -org o -project p -add url | -remove url
  fireguild projects grant  -org o -project p -subject user:<id>|team:<slug> -role r
  fireguild projects revoke -org o -project p -subject user:<id>|team:<slug>

Tokens
  fireguild tokens new    -org o -user u [-name n] [-scopes skills:read,skills:propose]
                          [-project p] [-ttl 90d]
  fireguild tokens list   -org o [-user u]
  fireguild tokens revoke -id <token id>

Skill proposals
  fireguild proposals list    -org o [-status pending|published|rejected]
  fireguild proposals approve -org o -id <id> [-note text]
  fireguild proposals reject  -org o -id <id> [-note text]
  fireguild proposals sync    -org o                 pull main and settle pull requests now

Skills remote (GitHub, GitLab, Azure Repos; set under remotes: in the config)
  fireguild remote attach -org o [-adopt]
      Connects the org's skills repository to its remote. -adopt takes the
      remote's main when histories diverged, keeping the local one in a branch.

Memory reference set (hit@5 and MRR of memory search)
  fireguild eval add    -org o -user u -query "question" -expect mem_a,mem_b [-project p]
  fireguild eval import -org o -in cases.yaml [-user u]   cases: [{query, expect, user, project}]
  fireguild eval list   -org o
  fireguild eval remove -org o -id <case>
  fireguild eval run    -org o [-weights text=1,vector=1,graph=0.5,k=60] [-strict]
      Searches each question as the person who asked it and compares with
      the last run. -strict fails when hit@5 or MRR got worse. Useful
      feedback given with a query adds cases on its own.

Language models (per organization; owners and admins also use the panel)
  fireguild llm presets                       openai, anthropic, gemini, openrouter, ollama, custom
  fireguild llm add      -org o -name n -preset p [-base-url u] [-key-env VAR] [-local]
      The key is read from $VAR (never a flag) and sealed with
      FIREGUILD_SECRET_KEY before it is stored.
  fireguild llm providers -org o
  fireguild llm test     -org o -name n         lists the provider's models
  fireguild llm remove   -org o -name n
  fireguild llm route    -org o -task summarize|extract|contradictions
                         -models provider:model[@in/out],...   first choice first; none clears
  fireguild llm routes   -org o
  fireguild llm settings -org o [-budget 50] [-local-only=true] [-embed provider:model|default] [-dimensions n]
  fireguild llm usage    -org o                 this month's calls, tokens and cost

Connectors (other MCP servers and HTTP APIs whose tools the hub offers; owners and admins also use the panel)
  fireguild connectors add     -org o -name n -url https://mcp.example.com/mcp [-title t]
                               [-kind mcp|openapi] [-spec openapi.yaml] [-base-url https://api.example.com/v1]
                               [-auth none|org|user|user_key] [-key-env VAR] [-header Authorization]
                               [-client-id id [-client-secret-env VAR]]
      org: one credential of the organization, read from $VAR (never a flag),
        sealed with FIREGUILD_SECRET_KEY and sent in the header (a bare token
        in Authorization becomes "Bearer <token>"). The default with -key-env.
      user: each person signs in to the server with OAuth in the panel
        (Connectors). -client-id registers FireGuild by hand where the server
        registers no clients on its own (redirect URL: <public_url>/panel/connectors/callback).
      user_key: each person gives their own key in the panel, sent in -header.
      openapi: an HTTP API; -url is its OpenAPI 3 document (or -spec, a local
        file, uploaded). Each operation becomes a tool. Calls go to -base-url,
        by default the document's first server, and never to one the document
        names later. Credentials: none, org or user_key.
      Adding reads the tools, except on MCP servers where each person brings a credential.
  fireguild connectors list    -org o
  fireguild connectors sync    -org o -name n [-user u]   reads the tools again (as u, who connected, for user and user_key)
  fireguild connectors accounts -org o -name n            who connected their own account
  fireguild connectors tools   -org o -name n
  fireguild connectors enable  -org o -name n -tools a,b|all|none
      Only enabled tools are offered. New tools come disabled, and a tool whose
      description or schema changed is held until enabled again.
  fireguild connectors policy  -org o -name n -tools a,b -policy allow|approve|off
      approve: each call waits for the person's OK, asked in their client when it
      can, else in the panel (Connectors). Tools that may write start as approve.
  fireguild connectors profiles -org o
  fireguild connectors profile -org o -profile dev -tools tracker__*,docs__search|none
      The tools a session with the Fireguild-Profile header (fireguild setup
      -profile) lists up front; the rest are found with tools_search. none removes it.
  fireguild connectors grant   -org o -name n -subject project:p|team:t|user:u
  fireguild connectors revoke  -org o -name n -subject project:p|team:t|user:u
  fireguild connectors grants  -org o -name n
  fireguild connectors off|on  -org o -name n
  fireguild connectors remove  -org o -name n
  fireguild connectors calls   -org o [-name n] [-limit 50]   who called what, when, with what result

Daily consolidation (a model proposes knowledge from each day's notes, sessions and PRs)
  fireguild consolidate run  -org o [-day YYYY-MM-DD] [-force]   yesterday by default; -force runs a day again
  fireguild consolidate runs -org o

Weekly curation (stale code, unused knowledge, rules to promote, merges and contradictions)
  fireguild curate run       -org o [-force]   this week's run; -force runs it again
  fireguild curate runs      -org o
  fireguild curate proposals -org o            open proposals (decide them in the panel: Memory → Curation)

Git webhooks (merged pull requests become pr_summary memory)
  fireguild webhooks enable     -org o -provider github|gitlab|azure   prints the address and a new secret
  fireguild webhooks token      -org o -provider p [-key-env VAR]      API token to list changed files; no VAR removes it
  fireguild webhooks list       -org o
  fireguild webhooks deliveries -org o                                 latest merges received
  fireguild webhooks retry      -org o -id n                           a failed or ignored delivery
  fireguild webhooks disable    -org o -provider p

Cards (each project's own; ids like APP-12). Commands act as -user, with their project roles.
  fireguild cards list    -org o -user u [-project p] [-column c] [-assignee me|none|u] [-labels l] [-text t] [-open]
  fireguild cards show    -org o -user u -card APP-12
  fireguild cards add     -org o -user u -project p -title t [-body b] [-column c] [-assignee me|u] [-labels a,b]
  fireguild cards update  -org o -user u -card APP-12 [-title t] [-body b] [-column c] [-assignee u|""] [-labels a,b] [-archive]
  fireguild cards columns -org o -user u -project p [-columns "Backlog,To do,Doing,Done*"] [-key APP]
      * marks a column where work is done. A column keeps its cards while its name stays;
      one that goes away must be empty. The key changes only while the project has no cards.

Export (everything an organization has, to leave or to keep)
  fireguild export -org o [-out file.tar.gz]
      Tables as JSON lines, memory as markdown, the audit events, the skills
      repository as a git bundle and the proposals. Never credentials,
      tokens, or memory private to one person.

Upgrading
  fireguild migrate -check                  what this build would change in the database
  fireguild migrate [-skip-backup]          back up, check the backup restores, then migrate
      fireguild serve does the same when it starts (also -skip-backup). One
      server per database: a second one on the same database refuses to start.

Backup
  fireguild backup  [-out file.tar.gz]      database, skills repositories, proposals, audit
  fireguild restore -in file.tar.gz [-force]  into data_dir and an empty database_url (server stopped)

Every command takes -config (default fireguild.yaml or $FIREGUILD_CONFIG).
Scopes: skills:read, skills:propose, skills:review, memory:read, memory:write, connectors:use, cards:read, cards:write, admin.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "fireguild:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		return serve(rest)
	case "version":
		fmt.Fprintln(out, server.Version)
		return nil
	case "init":
		return admin(out, "init", rest, cmdInit)
	case "setup":
		return cmdSetup(out, rest)
	case "bridge":
		return cmdBridge(out, rest)
	case "sandbox":
		// Started by the hub for Code Mode; not for people.
		os.Exit(codemode.ChildMain(os.Stdin, os.Stdout))
	case "hook":
		return cmdHook(os.Stdin, out, os.Stderr, rest)
	case "backup":
		return admin(out, "backup", rest, cmdBackup)
	case "export":
		return admin(out, "export", rest, cmdExport)
	case "restore":
		return cmdRestore(out, rest)
	case "migrate":
		return cmdMigrate(out, rest)
	}
	if len(rest) == 0 {
		return fmt.Errorf("%s needs a subcommand; see fireguild help", cmd)
	}
	key := cmd + " " + rest[0]
	h, ok := commands[key]
	if !ok {
		return fmt.Errorf("unknown command %q; see fireguild help", key)
	}
	return admin(out, key, rest[1:], h)
}

func defaultConfig() string {
	if p := os.Getenv("FIREGUILD_CONFIG"); p != "" {
		return p
	}
	return "fireguild.yaml"
}

func serve(args []string) error {
	fs := newFlags("serve")
	fs.SetOutput(os.Stderr)
	cfgPath := fs.String("config", defaultConfig(), "config file")
	skipBackup := fs.Bool("skip-backup", false, "migrate without the backup taken before (for those who back up another way)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	lock, err := store.LockInstance(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := backupBeforeMigrate(cfg, *skipBackup, func(msg string, args ...any) { logger.Info(msg, args...) }); err != nil {
		return err
	}
	hub, err := server.New(cfg, logger)
	if err != nil {
		return err
	}
	defer hub.Close()
	orgs, err := hub.Store.ListOrgs()
	if err != nil {
		return err
	}
	if len(orgs) == 0 {
		logger.Warn("no organizations yet: run fireguild init, then fireguild orgs add")
	}
	if !hub.Memory.Embeddings() {
		logger.Info("memory embeddings are off: search uses text and links only (set memory.embeddings.model)")
	}
	hub.StartBackground()
	srv := &http.Server{Addr: cfg.Listen, Handler: hub.Handler(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("fireguild listening", "addr", cfg.Listen, "orgs", len(orgs), "version", server.Version)

	select {
	case err := <-errc:
		return err
	case err := <-lock.Lost():
		logger.Error("stopping: this server lost its database to another", "err", err)
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

// env is what an admin command works with.
type env struct {
	out   io.Writer
	hub   *server.Hub
	st    *store.Store
	actor string
	fs    *flag.FlagSet
	str   map[string]*string
	bools map[string]*bool
	multi map[string]*multiFlag
	cmd   string
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func (e *env) s(name string) string { return strings.TrimSpace(*e.str[name]) }
func (e *env) b(name string) bool   { return *e.bools[name] }

// given returns a string flag's value and whether it was on the command
// line, so an empty value can clear a field.
func (e *env) given(name string) (string, bool) {
	set := false
	e.fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return e.s(name), set
}

// need returns an error naming the missing required flags.
func (e *env) need(names ...string) error {
	var missing []string
	for _, n := range names {
		if e.s(n) == "" {
			missing = append(missing, "-"+n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s needs %s", e.cmd, strings.Join(missing, ", "))
	}
	return nil
}

func (e *env) print(v any) error {
	enc := json.NewEncoder(e.out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (e *env) record(org, action, target string, detail map[string]any) {
	_ = e.hub.Audit.Record(audit.Event{Org: org, Actor: e.actor, Action: action, Target: target, Detail: detail})
}

type handler func(*env) error

var stringFlags = []string{"config", "user", "name", "email", "org", "owner", "role", "team", "project",
	"description", "visibility", "default-role", "add", "remove", "subject", "scopes", "ttl", "id", "status", "note", "out",
	"query", "expect", "in", "weights",
	"preset", "base-url", "key-env", "task", "models", "budget", "embed", "dimensions", "provider", "day",
	"url", "title", "header", "tools", "limit", "auth", "client-id", "client-secret-env", "kind", "spec", "policy", "profile",
	"card", "column", "assignee", "labels", "body", "text", "key", "columns", "confirm"}

// newEnv declares the flags every admin command shares. They are API
// (docs/versioning.md): cmd/fireguild/testdata/contract/flags.json.
func newEnv(out io.Writer, cmd string) *env {
	e := &env{out: out, cmd: cmd, str: map[string]*string{}, bools: map[string]*bool{}, multi: map[string]*multiFlag{}}
	e.fs = flag.NewFlagSet(cmd, flag.ContinueOnError)
	for _, n := range stringFlags {
		e.str[n] = e.fs.String(n, "", "")
	}
	*e.str["config"] = defaultConfig()
	*e.str["status"] = proposals.StatusPending
	*e.str["role"] = ""
	e.bools["superadmin"] = e.fs.Bool("superadmin", false, "")
	e.bools["off"] = e.fs.Bool("off", false, "")
	e.bools["auto-publish"] = e.fs.Bool("auto-publish", true, "")
	e.bools["adopt"] = e.fs.Bool("adopt", false, "")
	e.bools["open"] = e.fs.Bool("open", false, "")
	e.bools["archive"] = e.fs.Bool("archive", false, "")
	e.bools["strict"] = e.fs.Bool("strict", false, "")
	e.bools["local"] = e.fs.Bool("local", false, "")
	e.bools["local-only"] = e.fs.Bool("local-only", false, "")
	e.bools["force"] = e.fs.Bool("force", false, "")
	e.multi["repo"] = &multiFlag{}
	e.fs.Var(e.multi["repo"], "repo", "")
	return e
}

func admin(out io.Writer, cmd string, args []string, h handler) error {
	e := newEnv(out, cmd)
	e.fs.SetOutput(io.Discard)
	if err := e.fs.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", cmd, err)
	}
	if e.fs.NArg() > 0 {
		return fmt.Errorf("%s: unexpected argument %q (flags start with -)", cmd, e.fs.Arg(0))
	}
	cfg, err := config.Load(e.s("config"))
	if err != nil {
		return err
	}
	hub, err := server.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		return err
	}
	defer hub.Close()
	e.hub, e.st = hub, hub.Store
	e.actor = "cli"
	if u, err := user.Current(); err == nil {
		name := u.Username
		if i := strings.LastIndexAny(name, `\/`); i >= 0 {
			name = name[i+1:] // drop the Windows domain or machine name
		}
		e.actor = "cli:" + name
	}
	return h(e)
}

func cmdInit(e *env) error {
	if err := e.need("user"); err != nil {
		return err
	}
	users, err := e.st.ListUsers()
	if err != nil {
		return err
	}
	for _, u := range users {
		if u.Superadmin {
			return fmt.Errorf("already initialized: %s is superadmin (use fireguild users superadmin to add more)", u.ID)
		}
	}
	u, err := e.st.CreateUser(store.User{ID: e.s("user"), Name: e.s("name"), Email: e.s("email"), Superadmin: true})
	if err != nil {
		return err
	}
	e.record("", "instance.init", u.ID, nil)
	fmt.Fprintf(e.out, "Superadmin %s created.\nNext: fireguild orgs add -org <slug> -owner %s\n", u.ID, u.ID)
	return nil
}

var commands = map[string]handler{
	"users add": func(e *env) error {
		if err := e.need("user"); err != nil {
			return err
		}
		u, err := e.st.CreateUser(store.User{ID: e.s("user"), Name: e.s("name"), Email: e.s("email"), Superadmin: e.b("superadmin")})
		if err != nil {
			return err
		}
		e.record("", "user.create", u.ID, map[string]any{"superadmin": u.Superadmin})
		return e.print(u)
	},
	"users invite": func(e *env) error {
		if err := e.need("user"); err != nil {
			return err
		}
		ttl, err := parseTTL(e.s("ttl"))
		if err != nil {
			return err
		}
		if ttl == 0 {
			ttl = 7 * 24 * time.Hour
		}
		code, err := e.st.CreateInvite(e.s("user"), ttl)
		if err != nil {
			return err
		}
		e.record("", "user.invite", e.s("user"), map[string]any{"ttl": ttl.String()})
		fmt.Fprintf(e.out, "Send this link to %s through a private channel. It sets their password, works once and expires in %s:\n\n  %s/invite/%s\n",
			e.s("user"), humanTTL(ttl), e.hub.Config.PublicURL, code)
		return nil
	},
	"users list": func(e *env) error {
		users, err := e.st.ListUsers()
		if err != nil {
			return err
		}
		return e.print(users)
	},
	"users disable": func(e *env) error {
		if err := e.need("user"); err != nil {
			return err
		}
		if err := e.st.SetUserDisabled(e.s("user"), true); err != nil {
			return err
		}
		e.record("", "user.disable", e.s("user"), nil)
		fmt.Fprintf(e.out, "%s disabled; all of their tokens are revoked.\n", e.s("user"))
		return nil
	},
	"secrets rekey": func(e *env) error {
		prev, err := secret.New(os.Getenv(secret.EnvPrevious))
		if err != nil {
			return fmt.Errorf("set %s to the key in use until now: %w", secret.EnvPrevious, err)
		}
		next, err := secret.FromEnv()
		if err != nil {
			return fmt.Errorf("set %s to the new key: %w", secret.EnvKey, err)
		}
		if os.Getenv(secret.EnvPrevious) == os.Getenv(secret.EnvKey) {
			return fmt.Errorf("%s and %s are the same key", secret.EnvPrevious, secret.EnvKey)
		}
		lock, err := store.LockInstance(e.hub.Config.DatabaseURL)
		if errors.Is(err, store.ErrInstanceRunning) {
			return errors.New("the hub is running on this database: stop it, run this again, then start it with the new key")
		}
		if err != nil {
			return err
		}
		defer lock.Close()
		rep, err := e.st.Rekey(prev, next)
		if err != nil {
			return fmt.Errorf("nothing was changed: %w", err)
		}
		total := 0
		for _, n := range rep.Resealed {
			total += n
		}
		e.record("", "secrets.rekey", "", map[string]any{"resealed": total, "already": rep.Already})
		fmt.Fprintf(e.out, "%d secrets sealed with the new key (%d already were). Start the hub with the new %s and remove %s.\n", total, rep.Already, secret.EnvKey, secret.EnvPrevious)
		return nil
	},
	"users erase": func(e *env) error {
		if err := e.need("user"); err != nil {
			return err
		}
		user := e.s("user")
		rep, err := datarights.Erase(context.Background(), e.hub.Config, e.st, user, e.s("confirm"))
		if errors.Is(err, datarights.ErrConfirm) {
			return fmt.Errorf("erasing %s cannot be undone: run it again with -confirm %s", user, user)
		}
		if err != nil {
			return err
		}
		detail := map[string]any{"pseudonym": rep.Pseudonym, "deleted": rep.Deleted, "pseudonymized": rep.Renamed}
		e.record("", "user.erase", user, detail)
		for _, o := range rep.Orgs {
			e.record(o, "user.erase", user, map[string]any{"pseudonym": rep.Pseudonym})
		}
		fmt.Fprintf(e.out, "%s is erased. Their work kept by the team now says %s.\n", user, rep.Pseudonym)
		for _, w := range rep.Warnings {
			fmt.Fprintln(e.out, "warning:", w)
		}
		return e.print(rep)
	},
	"users enable": func(e *env) error {
		if err := e.need("user"); err != nil {
			return err
		}
		if err := e.st.SetUserDisabled(e.s("user"), false); err != nil {
			return err
		}
		e.record("", "user.enable", e.s("user"), nil)
		fmt.Fprintf(e.out, "%s enabled. Revoked tokens stay revoked: issue new ones.\n", e.s("user"))
		return nil
	},
	"users superadmin": func(e *env) error {
		if err := e.need("user"); err != nil {
			return err
		}
		if err := e.st.SetSuperadmin(e.s("user"), !e.b("off")); err != nil {
			return err
		}
		e.record("", "user.superadmin", e.s("user"), map[string]any{"on": !e.b("off")})
		return nil
	},

	"orgs add": func(e *env) error {
		if err := e.need("org", "owner"); err != nil {
			return err
		}
		o, err := e.st.CreateOrg(store.Org{Slug: e.s("org"), Name: e.s("name"), AutoPublishLow: e.b("auto-publish")}, e.s("owner"))
		if err != nil {
			return err
		}
		if _, err := e.hub.Org(o.Slug); err != nil {
			return err
		}
		e.record(o.Slug, "org.create", o.Slug, map[string]any{"owner": e.s("owner")})
		return e.print(o)
	},
	"orgs list": func(e *env) error {
		orgs, err := e.st.ListOrgs()
		if err != nil {
			return err
		}
		return e.print(orgs)
	},
	"orgs set": func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		if err := e.st.SetAutoPublish(e.s("org"), e.b("auto-publish")); err != nil {
			return err
		}
		e.record(e.s("org"), "org.policy", e.s("org"), map[string]any{"auto_publish_low_risk": e.b("auto-publish")})
		return nil
	},

	"members set": func(e *env) error {
		if err := e.need("org", "user", "role"); err != nil {
			return err
		}
		if err := e.st.SetMember(e.s("org"), e.s("user"), e.s("role")); err != nil {
			return err
		}
		e.record(e.s("org"), "member.set", e.s("user"), map[string]any{"role": e.s("role")})
		return nil
	},
	"members remove": func(e *env) error {
		if err := e.need("org", "user"); err != nil {
			return err
		}
		if err := e.st.RemoveMember(e.s("org"), e.s("user")); err != nil {
			return err
		}
		e.record(e.s("org"), "member.remove", e.s("user"), nil)
		return nil
	},
	"members list": func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		m, err := e.st.ListMembers(e.s("org"))
		if err != nil {
			return err
		}
		return e.print(m)
	},
	"service-accounts add": func(e *env) error {
		if err := e.need("org", "user"); err != nil {
			return err
		}
		role := e.s("role")
		if role == "" {
			role = identity.RoleMember
		}
		if _, err := e.st.CreateUser(store.User{ID: e.s("user"), Name: e.s("name"), Kind: identity.KindService}); err != nil {
			return err
		}
		if err := e.st.SetMember(e.s("org"), e.s("user"), role); err != nil {
			return err
		}
		e.record(e.s("org"), "service_account.create", e.s("user"), map[string]any{"role": role})
		fmt.Fprintf(e.out, "Service account %s created with role %s. Issue its token with fireguild tokens new.\n", e.s("user"), role)
		return nil
	},

	"teams add": func(e *env) error {
		if err := e.need("org", "team"); err != nil {
			return err
		}
		if err := e.st.CreateTeam(e.s("org"), e.s("team"), e.s("name")); err != nil {
			return err
		}
		e.record(e.s("org"), "team.create", e.s("team"), nil)
		return nil
	},
	"teams list": func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		t, err := e.st.ListTeams(e.s("org"))
		if err != nil {
			return err
		}
		return e.print(t)
	},
	"teams member": func(e *env) error {
		if err := e.need("org", "team", "user"); err != nil {
			return err
		}
		role := e.s("role")
		if role == "" {
			role = identity.TeamMember
		}
		if err := e.st.SetTeamMember(e.s("org"), e.s("team"), e.s("user"), role); err != nil {
			return err
		}
		e.record(e.s("org"), "team.member.set", e.s("team")+"/"+e.s("user"), map[string]any{"role": role})
		return nil
	},
	"teams unmember": func(e *env) error {
		if err := e.need("org", "team", "user"); err != nil {
			return err
		}
		if err := e.st.RemoveTeamMember(e.s("org"), e.s("team"), e.s("user")); err != nil {
			return err
		}
		e.record(e.s("org"), "team.member.remove", e.s("team")+"/"+e.s("user"), nil)
		return nil
	},

	"projects add": func(e *env) error {
		if err := e.need("org", "project"); err != nil {
			return err
		}
		p, err := e.st.CreateProject(store.Project{Org: e.s("org"), Slug: e.s("project"), Name: e.s("name"),
			Description: e.s("description"), Visibility: e.s("visibility"), DefaultRole: e.s("default-role"), Repos: *e.multi["repo"]})
		if err != nil {
			return err
		}
		e.record(p.Org, "project.create", p.Slug, map[string]any{"visibility": p.Visibility, "repos": p.Repos})
		return e.print(p)
	},
	"projects list": func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		p, err := e.st.ListProjects(e.s("org"))
		if err != nil {
			return err
		}
		return e.print(p)
	},
	"projects show": func(e *env) error {
		if err := e.need("org", "project"); err != nil {
			return err
		}
		p, err := e.st.GetProject(e.s("org"), e.s("project"))
		if err != nil {
			return err
		}
		return e.print(p)
	},
	"projects set": func(e *env) error {
		if err := e.need("org", "project", "visibility", "default-role"); err != nil {
			return err
		}
		if err := e.st.UpdateProject(e.s("org"), e.s("project"), e.s("visibility"), e.s("default-role")); err != nil {
			return err
		}
		e.record(e.s("org"), "project.update", e.s("project"), map[string]any{"visibility": e.s("visibility"), "default_role": e.s("default-role")})
		return nil
	},
	"projects repo": func(e *env) error {
		if err := e.need("org", "project"); err != nil {
			return err
		}
		switch {
		case e.s("add") != "" && e.s("remove") == "":
			if err := e.st.AddRepo(e.s("org"), e.s("project"), e.s("add")); err != nil {
				return err
			}
			e.record(e.s("org"), "project.repo.add", e.s("project"), map[string]any{"repo": store.NormalizeRepo(e.s("add"))})
		case e.s("remove") != "" && e.s("add") == "":
			if err := e.st.RemoveRepo(e.s("org"), e.s("project"), e.s("remove")); err != nil {
				return err
			}
			e.record(e.s("org"), "project.repo.remove", e.s("project"), map[string]any{"repo": store.NormalizeRepo(e.s("remove"))})
		default:
			return errors.New("projects repo needs either -add or -remove")
		}
		return nil
	},
	"projects grant": func(e *env) error {
		if err := e.need("org", "project", "subject", "role"); err != nil {
			return err
		}
		if err := e.st.Grant(e.s("org"), e.s("project"), e.s("subject"), e.s("role")); err != nil {
			return err
		}
		e.record(e.s("org"), "project.grant", e.s("project"), map[string]any{"subject": e.s("subject"), "role": e.s("role")})
		return nil
	},
	"projects revoke": func(e *env) error {
		if err := e.need("org", "project", "subject"); err != nil {
			return err
		}
		if err := e.st.Revoke(e.s("org"), e.s("project"), e.s("subject")); err != nil {
			return err
		}
		e.record(e.s("org"), "project.revoke", e.s("project"), map[string]any{"subject": e.s("subject")})
		return nil
	},

	"tokens new": func(e *env) error {
		if err := e.need("org", "user"); err != nil {
			return err
		}
		var scopes []string
		for _, sc := range strings.Split(e.s("scopes"), ",") {
			if sc = strings.TrimSpace(sc); sc != "" {
				scopes = append(scopes, sc)
			}
		}
		ttl, err := parseTTL(e.s("ttl"))
		if err != nil {
			return err
		}
		plain, tok, err := e.st.CreateToken(store.TokenRequest{Org: e.s("org"), UserID: e.s("user"), Name: e.s("name"),
			Scopes: scopes, Project: e.s("project"), TTL: ttl})
		if err != nil {
			return err
		}
		e.record(tok.Org, "token.create", tok.ID, map[string]any{"user": tok.UserID, "scopes": tok.Scopes, "project": tok.Project})
		fmt.Fprintf(e.out, "token: %s\n\nIt is shown only once. Send it to %s through a private channel.\n\n", plain, tok.UserID)
		return e.print(tok)
	},
	"tokens list": func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		t, err := e.st.ListTokens(e.s("org"), e.s("user"))
		if err != nil {
			return err
		}
		return e.print(t)
	},
	"tokens revoke": func(e *env) error {
		if err := e.need("id"); err != nil {
			return err
		}
		if err := e.st.RevokeToken(e.s("id")); err != nil {
			return err
		}
		e.record("", "token.revoke", e.s("id"), nil)
		return nil
	},

	"proposals list": func(e *env) error {
		org, err := e.org()
		if err != nil {
			return err
		}
		p, err := org.Proposals.List(e.s("status"))
		if err != nil {
			return err
		}
		if p == nil {
			p = []*proposals.Proposal{}
		}
		return e.print(p)
	},
	"proposals approve": func(e *env) error { return e.decide(true) },
	"proposals sync": func(e *env) error {
		org, err := e.org()
		if err != nil {
			return err
		}
		if org.Proposals.Forge == nil {
			return fmt.Errorf("org %s has no remote (see remotes: in the config)", org.Slug)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		settled, err := org.Proposals.Sync(ctx)
		if err != nil {
			return err
		}
		if settled == nil {
			settled = []*proposals.Proposal{}
		}
		return e.print(settled)
	},
	"remote attach": func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		slug := e.s("org")
		rc, ok := e.hub.Config.Remotes[slug]
		if !ok {
			return fmt.Errorf("no remote for org %s: add it under remotes: in %s", slug, e.s("config"))
		}
		if _, err := e.st.GetOrg(slug); err != nil {
			return err
		}
		f, err := forge.New(rc, os.Getenv(rc.TokenEnv), nil)
		if err != nil {
			return err
		}
		repo, err := gitrepo.Open(e.hub.Config.SkillsRepo(slug))
		if err != nil {
			return err
		}
		repo.SetAuth(f.GitAuth())
		msg, err := repo.Attach(rc.URL, *e.bools["adopt"])
		if err != nil {
			return err
		}
		e.record(slug, "org.remote.attach", rc.URL, map[string]any{"result": msg, "adopt": *e.bools["adopt"]})
		fmt.Fprintf(e.out, "%s: %s\n", rc.URL, msg)
		return nil
	},
	"proposals reject": func(e *env) error { return e.decide(false) },
}

func (e *env) org() (*server.Org, error) {
	if err := e.need("org"); err != nil {
		return nil, err
	}
	return e.hub.Org(e.s("org"))
}

func (e *env) decide(approve bool) error {
	org, err := e.org()
	if err != nil {
		return err
	}
	if err := e.need("id"); err != nil {
		return err
	}
	sys := proposals.System{ID: e.actor}
	var p *proposals.Proposal
	if approve {
		p, err = org.Proposals.Approve(e.s("id"), sys, e.s("note"))
	} else {
		p, err = org.Proposals.Reject(e.s("id"), sys, e.s("note"))
	}
	if err != nil {
		return err
	}
	return e.print(p)
}

func humanTTL(d time.Duration) string {
	if day := 24 * time.Hour; d%day == 0 {
		if d == day {
			return "1 day"
		}
		return fmt.Sprintf("%d days", d/day)
	}
	return d.String()
}

// parseTTL accepts Go durations plus a "d" suffix for days ("90d").
func parseTTL(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		if _, err := fmt.Sscanf(days, "%d", &n); err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid ttl %q", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid ttl %q (use 90d, 12h, ...)", s)
	}
	return d, nil
}

func cmdBackup(e *env) error {
	out := e.s("out")
	if out == "" {
		out = "fireguild-backup-" + time.Now().UTC().Format("20060102-150405") + ".tar.gz"
	}
	if abs, err := filepath.Abs(out); err == nil {
		if data, err := filepath.Abs(e.hub.Config.DataDir); err == nil && strings.HasPrefix(abs, data+string(filepath.Separator)) &&
			!strings.HasPrefix(abs, filepath.Join(data, "backups")+string(filepath.Separator)) {
			return fmt.Errorf("write the backup outside the data directory (or in %s)", filepath.Join(data, "backups"))
		}
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return err
	}
	tmp := out + ".partial"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	m, err := backup.Create(e.hub.Config, e.st, server.Version, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, out); err != nil {
		return err
	}
	e.record("", "instance.backup", out, map[string]any{"orgs": m.Orgs, "files": m.Files})
	fmt.Fprintf(e.out, "Backup written to %s: %d files, organizations %s, schema %d.\nIt holds password and token hashes: keep it private.\n",
		out, m.Files, strings.Join(m.Orgs, ", "), m.Schema)
	return nil
}

func cmdExport(e *env) error {
	if err := e.need("org"); err != nil {
		return err
	}
	org := e.s("org")
	out := e.s("out")
	if out == "" {
		out = "fireguild-export-" + org + "-" + time.Now().UTC().Format("20060102-150405") + ".tar.gz"
	}
	tmp := out + ".partial"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	m, err := datarights.Export(context.Background(), e.hub.Config, e.st, e.hub.Audit, org, server.Version, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, out); err != nil {
		return err
	}
	rows := 0
	for _, n := range m.Tables {
		rows += n
	}
	e.record(org, "org.export", out, map[string]any{"rows": rows, "memory": m.Memory, "audit": m.Audit})
	fmt.Fprintf(e.out, "Export of %s written to %s: %d rows in %d tables, %d memory items, %d audit events.\nIt holds the organization's personal data: keep it private.\n",
		org, out, rows, len(m.Tables), m.Memory, m.Audit)
	return nil
}

// backupBeforeMigrate backs up and checks the instance when this build
// would migrate its database (docs/self-host.md, Atualizando).
func backupBeforeMigrate(cfg *config.Config, skip bool, say func(msg string, args ...any)) error {
	if skip {
		if _, pending, err := store.Pending(cfg.DatabaseURL); err == nil && len(pending) > 0 {
			say("migrating without a backup first (-skip-backup)", "migrations", len(pending))
		}
		return nil
	}
	up, err := backup.BeforeMigrate(cfg, server.Version)
	if err != nil {
		return fmt.Errorf("%w\nNothing was migrated. Fix it, or start with -skip-backup if you back up another way", err)
	}
	if up == nil {
		return nil
	}
	say("backed up before migrating", "path", up.Path, "from_schema", up.From, "to_schema", up.To, "restored_and_migrated_a_copy", up.Restored)
	if up.Note != "" {
		say(up.Note)
	}
	return nil
}

func cmdMigrate(out io.Writer, args []string) error {
	fs := newFlags("migrate")
	cfgPath := fs.String("config", defaultConfig(), "")
	check := fs.Bool("check", false, "")
	skipBackup := fs.Bool("skip-backup", false, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	current, pending, err := store.Pending(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	if *check {
		if len(pending) == 0 {
			fmt.Fprintf(out, "The database is at schema %d, as this build: nothing to migrate.\n", current)
			return nil
		}
		if current == 0 {
			fmt.Fprintf(out, "The database is new: the server creates schema %d when it starts.\n", store.LatestSchema())
			return nil
		}
		fmt.Fprintf(out, "The database is at schema %d; this build migrates it to %d:\n", current, store.LatestSchema())
		for _, m := range pending {
			fmt.Fprintf(out, "  %d:\n", m.Number)
			for _, c := range m.Changes {
				fmt.Fprintf(out, "    %s\n", c)
			}
		}
		fmt.Fprintln(out, "Row-level security is then applied again to every table with an org column.")
		fmt.Fprintln(out, "Before migrating, fireguild serve or fireguild migrate backs up into data_dir/backups and checks the backup restores.")
		return nil
	}
	lock, err := store.LockInstance(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("%w (the server migrates on its own when it starts)", err)
	}
	defer lock.Close()
	if err := backupBeforeMigrate(cfg, *skipBackup, func(msg string, args ...any) {
		fmt.Fprintln(out, append([]any{msg}, args...)...)
	}); err != nil {
		return err
	}
	st, err := store.Open(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	fmt.Fprintf(out, "The database is at schema %d.\n", store.LatestSchema())
	return nil
}

func cmdRestore(out io.Writer, args []string) error {
	fs := newFlags("restore")
	cfgPath := fs.String("config", defaultConfig(), "")
	in := fs.String("in", "", "")
	force := fs.Bool("force", false, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if *in == "" {
		return fmt.Errorf("restore needs -in <backup.tar.gz>")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	f, err := os.Open(*in)
	if err != nil {
		return err
	}
	defer f.Close()
	m, moved, err := backup.Restore(f, cfg.DataDir, cfg.DatabaseURL, *force)
	if err != nil {
		return err
	}
	if moved != "" {
		fmt.Fprintf(out, "The previous data directory was kept at %s.\n", moved)
	}
	fmt.Fprintf(out, "Restored the backup of %s (FireGuild %s) into %s: %d files, organizations %s.\nStart the server with fireguild serve.\n",
		m.CreatedAt.Format(time.RFC3339), m.Version, cfg.DataDir, m.Files, strings.Join(m.Orgs, ", "))
	return nil
}

// flagSets holds the last flag set of each command that has its own, for
// the contract test (docs/versioning.md: flags are API).
var flagSets = map[string]*flag.FlagSet{}

func newFlags(cmd string) *flag.FlagSet {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	flagSets[cmd] = fs
	return fs
}
