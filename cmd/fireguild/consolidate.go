package main

import (
	"context"
	"fmt"
)

// The daily consolidation: drafts of knowledge from each day's notes,
// sessions and merged pull requests (docs/spec/05-memoria.md).
func init() {
	commands["consolidate run"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		day := e.s("day")
		if day == "" {
			day = e.hub.Consolidation.Yesterday()
		}
		e.record(e.s("org"), "memory.consolidate", day, map[string]any{"force": e.b("force")})
		run, err := e.hub.Consolidation.RunDay(context.Background(), e.s("org"), day, e.actor, e.b("force"))
		if err != nil {
			return err
		}
		fmt.Fprintf(e.out, "%s %s: %s, %d items read in %d batches, %d proposals, US$ %.4f\n",
			run.Org, run.Day, run.Status, run.Sources, run.Batches, run.Proposals, run.Cost)
		if run.Note != "" {
			fmt.Fprintln(e.out, run.Note)
		}
		return nil
	}
	commands["consolidate runs"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		runs, err := e.hub.Consolidation.Runs(context.Background(), e.s("org"), 30)
		if err != nil {
			return err
		}
		return e.print(runs)
	}
}
