package main

import (
	"flag"
	"io"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/contract"
	"github.com/phmotad/fireguild/internal/i18n"
)

var update = flag.Bool("update", false, "rewrite the frozen contracts in testdata")

// topLevel are the commands with no subcommand (sandbox is the hub's,
// not people's).
var topLevel = []string{"serve", "version", "init", "setup", "bridge", "hook", "backup", "export", "restore", "migrate"}

// The CLI's commands and flags are API: scripts call them.
func TestContractCLI(t *testing.T) {
	var names []string
	for _, c := range topLevel {
		args := []string{c, "-h"}
		if c == "bridge" {
			args = append(args, "--", "x")
		}
		err := run(args, io.Discard)
		if err != nil && (strings.Contains(err.Error(), "needs a subcommand") || strings.Contains(err.Error(), "unknown command")) {
			t.Errorf("%s: %v", c, err)
			continue
		}
		names = append(names, c)
	}
	for k := range commands {
		names = append(names, k)
	}
	sort.Strings(names)
	contract.Frozen(t, *update, "commands.json", names, contract.Removed("command", names))

	// Flags: each command with its own, and those of every admin command.
	flags := map[string][]string{}
	list := func(fs *flag.FlagSet) []string {
		var out []string
		fs.VisitAll(func(f *flag.Flag) { out = append(out, f.Name) })
		return out
	}
	for name, fs := range flagSets {
		flags[name] = list(fs)
	}
	flags["*"] = list(newEnv(io.Discard, "").fs)
	contract.Frozen(t, *update, "flags.json", flags, func(prev map[string][]string) []string {
		var out []string
		for cmd, fl := range prev {
			for _, n := range contract.Missing(fl, flags[cmd]) {
				out = append(out, "flag -"+n+" of "+cmd+" was removed")
			}
		}
		sort.Strings(out)
		return out
	})
}

// The tests read the CLI's messages in English, whatever the locale.
func TestMain(m *testing.M) {
	cliLang = i18n.English
	os.Exit(m.Run())
}
