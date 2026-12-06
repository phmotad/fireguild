// Command fireguild runs the FireGuild server and its admin commands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"syscall"
	"time"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/server"
)

const usage = `FireGuild: one MCP endpoint for your team's skills.

Usage:
  fireguild serve      [-config fireguild.yaml]
  fireguild token new
  fireguild proposals list    [-config f] -org <slug> [-status pending|published|rejected]
  fireguild proposals approve [-config f] -org <slug> -id <id> [-note text]
  fireguild proposals reject  [-config f] -org <slug> -id <id> [-note text]
  fireguild version

The config path can also be set with FIREGUILD_CONFIG.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fireguild:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "token":
		if len(args) < 2 || args[1] != "new" {
			return errors.New("usage: fireguild token new")
		}
		return newToken()
	case "proposals":
		if len(args) < 2 {
			return errors.New("usage: fireguild proposals list|approve|reject ...")
		}
		return proposalsCmd(args[1], args[2:])
	case "version":
		fmt.Println(server.Version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
}

func defaultConfig() string {
	if p := os.Getenv("FIREGUILD_CONFIG"); p != "" {
		return p
	}
	return "fireguild.yaml"
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfig(), "config file")
	fs.Parse(args)

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	hub, err := server.New(cfg, logger)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: hub.Handler(), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("fireguild listening", "addr", cfg.Listen, "orgs", len(cfg.Orgs), "version", server.Version)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

func newToken() error {
	tok, err := identity.NewToken()
	if err != nil {
		return err
	}
	fmt.Printf("token:        %s\ntoken_sha256: %s\n\nGive the token to the member (it is shown only once) and put token_sha256 in the config.\n", tok, identity.HashToken(tok))
	return nil
}

func proposalsCmd(sub string, args []string) error {
	fs := flag.NewFlagSet("proposals "+sub, flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfig(), "config file")
	orgSlug := fs.String("org", "", "organization slug")
	id := fs.String("id", "", "proposal id")
	status := fs.String("status", proposals.StatusPending, "filter for list")
	note := fs.String("note", "", "note recorded with the decision")
	fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	hub, err := server.New(cfg, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if err != nil {
		return err
	}
	org, ok := hub.Orgs[*orgSlug]
	if !ok {
		return fmt.Errorf("unknown org %q (use -org)", *orgSlug)
	}
	who := "cli"
	if u, err := user.Current(); err == nil {
		who = "cli:" + u.Username
	}
	admin := proposals.Approver{ID: who, Admin: true}

	var out any
	switch sub {
	case "list":
		out, err = org.Proposals.List(*status)
	case "approve":
		out, err = org.Proposals.Approve(*id, admin, *note)
	case "reject":
		out, err = org.Proposals.Reject(*id, admin, *note)
	default:
		return fmt.Errorf("unknown proposals command %q", sub)
	}
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
