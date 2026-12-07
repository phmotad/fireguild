package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/phmotad/fireguild/internal/llm"
)

// Language models of an organization (docs/spec/10, D13).
func init() {
	commands["llm presets"] = func(e *env) error { return e.print(llm.Presets) }
	commands["llm providers"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		list, err := e.hub.LLM.Providers(context.Background(), e.s("org"))
		if err != nil {
			return err
		}
		return e.print(list)
	}
	commands["llm add"] = func(e *env) error {
		if err := e.need("org", "name", "preset"); err != nil {
			return err
		}
		key := ""
		if v := e.s("key-env"); v != "" {
			if key = strings.TrimSpace(os.Getenv(v)); key == "" {
				return fmt.Errorf("$%s is empty", v)
			}
		}
		p, err := e.hub.LLM.SaveProvider(context.Background(), e.s("org"), llm.ProviderInput{Name: e.s("name"), Preset: e.s("preset"),
			BaseURL: e.s("base-url"), Key: key, Local: e.b("local")}, e.actor)
		if err != nil {
			return err
		}
		e.record(e.s("org"), "llm.provider.save", p.Name, map[string]any{"preset": p.Preset, "base_url": p.BaseURL, "key_changed": key != "", "local": p.Local})
		return e.print(p)
	}
	commands["llm remove"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		if err := e.hub.LLM.RemoveProvider(context.Background(), e.s("org"), e.s("name")); err != nil {
			return err
		}
		e.record(e.s("org"), "llm.provider.remove", e.s("name"), nil)
		return nil
	}
	commands["llm test"] = func(e *env) error {
		if err := e.need("org", "name"); err != nil {
			return err
		}
		models, err := e.hub.LLM.Test(context.Background(), e.s("org"), e.s("name"))
		if err != nil {
			return err
		}
		fmt.Fprintf(e.out, "%s answers: %d models\n", e.s("name"), len(models))
		for _, m := range models {
			fmt.Fprintln(e.out, "  "+m)
		}
		return nil
	}
	commands["llm route"] = func(e *env) error {
		if err := e.need("org", "task", "models"); err != nil {
			return err
		}
		targets, err := parseTargets(e.s("models"))
		if err != nil {
			return err
		}
		if err := e.hub.LLM.SetRoute(context.Background(), e.s("org"), e.s("task"), targets); err != nil {
			return err
		}
		e.record(e.s("org"), "llm.route", e.s("task"), map[string]any{"models": e.s("models")})
		return nil
	}
	commands["llm routes"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		type row struct {
			Task      string       `json:"task"`
			Inherited bool         `json:"inherited,omitempty"`
			Models    []llm.Target `json:"models"`
		}
		var out []row
		for _, t := range llm.Tasks {
			targets, inherited, err := e.hub.LLM.Route(context.Background(), e.s("org"), t.Name)
			if err != nil {
				return err
			}
			if targets == nil {
				targets = []llm.Target{}
			}
			out = append(out, row{Task: t.Name, Inherited: inherited, Models: targets})
		}
		return e.print(out)
	}
	commands["llm settings"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		ctx := context.Background()
		st, err := e.hub.LLM.Settings(ctx, e.s("org"))
		if err != nil {
			return err
		}
		changed := map[string]bool{}
		e.fs.Visit(func(f *flag.Flag) { changed[f.Name] = true })
		if changed["budget"] {
			if st.MonthlyBudget, err = strconv.ParseFloat(e.s("budget"), 64); err != nil {
				return fmt.Errorf("-budget is an amount in US dollars, like 50")
			}
		}
		if changed["local-only"] {
			st.LocalOnly = e.b("local-only")
		}
		if changed["embed"] {
			st.EmbedProvider, st.EmbedModel = "", ""
			if v := e.s("embed"); v != "" && v != "default" {
				prov, model, ok := strings.Cut(v, ":")
				if !ok {
					return fmt.Errorf("-embed takes provider:model, or default")
				}
				st.EmbedProvider, st.EmbedModel = prov, model
			}
		}
		if changed["dimensions"] {
			if st.EmbedDimensions, err = strconv.Atoi(e.s("dimensions")); err != nil {
				return fmt.Errorf("-dimensions is a number")
			}
		}
		if changed["budget"] || changed["local-only"] || changed["embed"] || changed["dimensions"] {
			if err := e.hub.LLM.SaveSettings(ctx, e.s("org"), st); err != nil {
				return err
			}
			e.record(e.s("org"), "llm.settings", e.s("org"), map[string]any{"monthly_budget": st.MonthlyBudget, "local_only": st.LocalOnly,
				"embed": st.EmbedProvider + ":" + st.EmbedModel})
		}
		return e.print(st)
	}
	commands["llm usage"] = func(e *env) error {
		if err := e.need("org"); err != nil {
			return err
		}
		ctx := context.Background()
		rows, err := e.hub.LLM.Usage(ctx, e.s("org"))
		if err != nil {
			return err
		}
		spent, err := e.hub.LLM.MonthCost(ctx, e.s("org"))
		if err != nil {
			return err
		}
		fmt.Fprintf(e.out, "This month: US$ %.4f\n", spent)
		return e.print(rows)
	}
}

// parseTargets reads provider:model[@in/out],… where in and out are US
// dollars per million tokens; "none" clears the list. A model name may
// hold colons (llama3.1:8b): only the first one splits.
func parseTargets(s string) ([]llm.Target, error) {
	if strings.TrimSpace(s) == "none" {
		return nil, nil
	}
	var out []llm.Target
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		spec, price, hasPrice := strings.Cut(part, "@")
		prov, model, ok := strings.Cut(spec, ":")
		if !ok || prov == "" || model == "" {
			return nil, fmt.Errorf("-models takes provider:model[@in/out], comma-separated; %q is not one", part)
		}
		t := llm.Target{Provider: prov, Model: model}
		if hasPrice {
			in, outp, ok := strings.Cut(price, "/")
			var err1, err2 error
			t.PriceIn, err1 = strconv.ParseFloat(in, 64)
			t.PriceOut, err2 = strconv.ParseFloat(outp, 64)
			if !ok || err1 != nil || err2 != nil {
				return nil, fmt.Errorf("the price of %s is in/out in US dollars per million tokens, like @3/15", model)
			}
		}
		out = append(out, t)
	}
	return out, nil
}
