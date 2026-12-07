package main

import (
	"context"
	"fmt"

	"github.com/phmotad/fireguild/internal/curate"
)

// The weekly curation: stale code, unused knowledge, rules to promote,
// merges and contradictions (docs/spec/06-curadoria.md, level 3).
func init() {
	commands["curate run"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		week := e.hub.Curation.ThisWeek()
		e.record(e.s("org"), "memory.curate", week, map[string]any{"force": e.b("force")})
		run, err := e.hub.Curation.RunWeek(context.Background(), e.s("org"), e.actor, e.b("force"))
		if err != nil {
			return err
		}
		fmt.Fprintf(e.out, "%s %s: %s, %d items checked, %d proposals, %d changes applied, US$ %.4f\n",
			run.Org, run.Week, run.Status, run.Checked, run.Proposals, run.Applied, run.Cost)
		if run.Note != "" {
			fmt.Fprintln(e.out, run.Note)
		}
		return nil
	}
	commands["curate runs"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		runs, err := e.hub.Curation.Runs(context.Background(), e.s("org"), 30)
		if err != nil {
			return err
		}
		return e.print(runs)
	}
	commands["curate proposals"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		ps, err := e.hub.Curation.Proposals(context.Background(), e.s("org"), []string{curate.Open}, 200)
		if err != nil {
			return err
		}
		return e.print(ps)
	}
}
