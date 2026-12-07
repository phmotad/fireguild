package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/phmotad/fireguild/internal/memory"
)

// The reference set of an org's memory (docs/spec/06-curadoria.md).
func init() {
	commands["eval add"] = func(e *env) error {
		if err := e.need("org", "user", "query", "expect"); err != nil {
			return err
		}
		c, err := e.hub.Memory.AddCase(context.Background(), memory.Case{Org: e.s("org"), UserID: e.s("user"), Project: e.s("project"),
			Query: e.s("query"), Expected: strings.Split(e.s("expect"), ","), Source: memory.CaseManual, CreatedBy: e.actor})
		if err != nil {
			return err
		}
		e.record(c.Org, "memory.eval.case", strconv.FormatInt(c.ID, 10), map[string]any{"query": c.Query, "expected": c.Expected})
		return e.print(c)
	}
	commands["eval list"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		cases, err := e.hub.Memory.Cases(context.Background(), e.s("org"))
		if err != nil {
			return err
		}
		if cases == nil {
			cases = []memory.Case{}
		}
		return e.print(cases)
	}
	commands["eval remove"] = func(e *env) error {
		if err := e.need("org", "id"); err != nil {
			return err
		}
		id, err := strconv.ParseInt(e.s("id"), 10, 64)
		if err != nil {
			return fmt.Errorf("-id is the number of a case")
		}
		if err := e.hub.Memory.RemoveCase(context.Background(), e.s("org"), id); err != nil {
			return err
		}
		e.record(e.s("org"), "memory.eval.remove", e.s("id"), nil)
		return nil
	}
	commands["eval import"] = func(e *env) error {
		if err := e.need("org", "in"); err != nil {
			return err
		}
		raw, err := os.ReadFile(e.s("in"))
		if err != nil {
			return err
		}
		var file struct {
			Cases []struct {
				Query, User, Project string
				Expect               []string
			}
		}
		if err := yaml.Unmarshal(raw, &file); err != nil {
			return fmt.Errorf("%s: %w", e.s("in"), err)
		}
		n := 0
		for i, c := range file.Cases {
			user := c.User
			if user == "" {
				user = e.s("user")
			}
			if user == "" {
				return fmt.Errorf("case %d has no user; give one in the file or with -user", i+1)
			}
			if _, err := e.hub.Memory.AddCase(context.Background(), memory.Case{Org: e.s("org"), UserID: user, Project: c.Project,
				Query: c.Query, Expected: c.Expect, Source: memory.CaseImport, CreatedBy: e.actor}); err != nil {
				return fmt.Errorf("case %d (%q): %w", i+1, c.Query, err)
			}
			n++
		}
		e.record(e.s("org"), "memory.eval.import", e.s("in"), map[string]any{"cases": n})
		fmt.Fprintf(e.out, "imported %d cases\n", n)
		return nil
	}
	commands["eval run"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		org := e.s("org")
		var w *memory.Weights
		if s := e.s("weights"); s != "" {
			parsed, err := parseWeights(s)
			if err != nil {
				return err
			}
			w = &parsed
		}
		ctx := context.Background()
		prev, err := e.hub.Memory.Runs(ctx, org, 1)
		if err != nil {
			return err
		}
		r, err := e.hub.Memory.Evaluate(ctx, org, e.hub.EvalPrincipal(org), memory.EvalOptions{Weights: w, By: e.actor, Save: true})
		if err != nil {
			return err
		}
		e.record(org, "memory.eval.run", strconv.FormatInt(r.ID, 10), map[string]any{"cases": r.Cases, "hit_at_5": r.HitAt5, "mrr": r.MRR})
		printReport(e, r, prev)
		if e.b("strict") && len(prev) > 0 && r.Worse(prev[0]) {
			return fmt.Errorf("retrieval got worse than run %d; keep the change only on purpose", prev[0].ID)
		}
		return nil
	}
}

func printReport(e *env, r memory.Report, prev []memory.Report) {
	if r.Cases == 0 {
		fmt.Fprintf(e.out, "No cases ran (%d skipped). Add some with fireguild eval add or eval import, or give useful feedback with the query.\n", r.Skipped)
		return
	}
	delta := func(now, before float64) string {
		if len(prev) == 0 {
			return ""
		}
		return fmt.Sprintf(" (%+.2f)", now-before)
	}
	var p memory.Report
	if len(prev) > 0 {
		p = prev[0]
	}
	w := r.Setup.Weights
	model := r.Setup.Model
	if model == "" {
		model = "off"
	}
	fmt.Fprintf(e.out, "Run %d: %d cases, %d skipped\n", r.ID, r.Cases, r.Skipped)
	fmt.Fprintf(e.out, "  hit@5        %.2f%s\n", r.HitAt5, delta(r.HitAt5, p.HitAt5))
	fmt.Fprintf(e.out, "  MRR          %.2f%s\n", r.MRR, delta(r.MRR, p.MRR))
	fmt.Fprintf(e.out, "  flagged top  %.2f%s\n", r.FlaggedTop, delta(r.FlaggedTop, p.FlaggedTop))
	fmt.Fprintf(e.out, "  weights text=%g vector=%g graph=%g k=%g, embeddings %s\n", w.Text, w.Vector, w.Graph, w.K, model)
	if len(prev) > 0 {
		fmt.Fprintf(e.out, "  compared with run %d of %s\n", p.ID, p.At.Local().Format("2006-01-02 15:04"))
	}
	for _, m := range r.Misses {
		where := "not in the top 10"
		if m.Rank > 0 {
			where = fmt.Sprintf("rank %d", m.Rank)
		}
		fmt.Fprintf(e.out, "  miss #%d %q (%s): %s\n", m.CaseID, m.Query, m.User, where)
	}
}

// parseWeights reads text=1,vector=1,graph=0.5,k=60; missing keys keep
// the defaults.
func parseWeights(s string) (memory.Weights, error) {
	w := memory.DefaultWeights
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if !ok || err != nil || f < 0 {
			return w, fmt.Errorf("-weights takes text=1,vector=1,graph=0.5,k=60; %q is not one of them", part)
		}
		switch strings.TrimSpace(k) {
		case "text":
			w.Text = f
		case "vector":
			w.Vector = f
		case "graph":
			w.Graph = f
		case "k":
			w.K = f
		default:
			return w, fmt.Errorf("-weights: unknown list %q (text, vector, graph, k)", k)
		}
	}
	return w, nil
}
