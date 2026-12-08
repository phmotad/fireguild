package panel

import (
	"errors"
	"strconv"
	"strings"

	"github.com/phmotad/fireguild/internal/llm"
)

// The models page: an organization's providers, the models of each task,
// the policy (budget, local only, embeddings) and this month's use. Owners
// and admins only: keys and spending are theirs to manage.

type taskRow struct {
	llm.Task
	Targets   []llm.Target
	Inherited bool
	// Rows are the form's lines: the targets and empty ones to fill in.
	Rows []llm.Target
}

func (pn *Panel) llmData(q *req) (map[string]any, error) {
	ctx := q.r.Context()
	providers, err := pn.LLM.Providers(ctx, q.org)
	if err != nil {
		return nil, err
	}
	var tasks []taskRow
	for _, t := range llm.Tasks {
		targets, inherited, err := pn.LLM.Route(ctx, q.org, t.Name)
		if err != nil {
			return nil, err
		}
		row := taskRow{Task: t, Targets: targets, Inherited: inherited}
		if !inherited {
			row.Rows = append(row.Rows, targets...)
		}
		// The models chosen, one empty line to add another, at least two.
		want := min(max(len(row.Rows)+1, 2), llm.MaxTargets)
		for len(row.Rows) < want {
			row.Rows = append(row.Rows, llm.Target{})
		}
		tasks = append(tasks, row)
	}
	st, err := pn.LLM.Settings(ctx, q.org)
	if err != nil {
		return nil, err
	}
	usage, err := pn.LLM.Usage(ctx, q.org)
	if err != nil {
		return nil, err
	}
	spent, err := pn.LLM.MonthCost(ctx, q.org)
	if err != nil {
		return nil, err
	}
	var embedders []llm.ProviderInfo
	for _, p := range providers {
		if ps, _ := llm.PresetByName(p.Preset); ps.Embeddings {
			embedders = append(embedders, p)
		}
	}
	return map[string]any{"Presets": llm.Presets, "Providers": providers, "Embedders": embedders, "Tasks": tasks, "Settings": st,
		"Usage": usage, "Spent": spent, "Secrets": pn.LLM.SecretsEnabled(), "DefaultEmbeddings": pn.Memory != nil && pn.Memory.Embeddings()}, nil
}

func (pn *Panel) llmPage(q *req) error {
	if pn.LLM == nil {
		return errors.New("models are not available on this server")
	}
	if !q.admin() {
		return errForbidden
	}
	data, err := pn.llmData(q)
	if err != nil {
		return err
	}
	return q.render("llm", "Models", "llm", data)
}

func (pn *Panel) llmAction(q *req) error {
	if pn.LLM == nil {
		return errors.New("models are not available on this server")
	}
	if !q.admin() {
		return errForbidden
	}
	back := "/panel/o/" + q.org + "/llm"
	ctx := q.r.Context()
	switch q.form("action") {
	case "provider":
		p, err := pn.LLM.SaveProvider(ctx, q.org, llm.ProviderInput{Name: q.form("name"), Preset: q.form("preset"),
			BaseURL: q.form("base_url"), Key: q.r.PostFormValue("key"), Local: q.form("local") == "on"}, q.user.ID)
		if err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("Provider %s saved.", p.Name), "llm.provider.save", p.Name,
			map[string]any{"preset": p.Preset, "base_url": p.BaseURL, "key_changed": strings.TrimSpace(q.r.PostFormValue("key")) != "", "local": p.Local})
	case "remove":
		if err := pn.LLM.RemoveProvider(ctx, q.org, q.form("name")); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("Provider %s removed.", q.form("name")), "llm.provider.remove", q.form("name"), nil)
	case "test":
		data, err := pn.llmData(q)
		if err != nil {
			return err
		}
		models, err := pn.LLM.Test(ctx, q.org, q.form("name"))
		data["Tested"], data["TestModels"] = q.form("name"), models
		if err != nil {
			data["TestError"] = humanError(err)
		}
		return q.render("llm", "Models", "llm", data)
	case "route":
		task := q.form("task")
		var targets []llm.Target
		for i := range llm.MaxTargets {
			n := strconv.Itoa(i)
			prov, model := q.form("provider_"+n), q.form("model_"+n)
			if prov == "" && model == "" {
				continue
			}
			t := llm.Target{Provider: prov, Model: model}
			var err1, err2 error
			if v := q.form("in_" + n); v != "" {
				t.PriceIn, err1 = strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
			}
			if v := q.form("out_" + n); v != "" {
				t.PriceOut, err2 = strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
			}
			if err1 != nil || err2 != nil {
				return q.back(back, errors.New("prices are numbers, in US dollars per million tokens"))
			}
			targets = append(targets, t)
		}
		if q.form("default") == "on" {
			targets = nil
		}
		if err := pn.LLM.SetRoute(ctx, q.org, task, targets); err != nil {
			return q.back(back, err)
		}
		models := make([]string, len(targets))
		for i, t := range targets {
			models[i] = t.Provider + ":" + t.Model
		}
		return q.done(back, q.t("Models of %s saved.", task), "llm.route", task, map[string]any{"models": models})
	case "settings":
		st := llm.Settings{LocalOnly: q.form("local_only") == "on"}
		var err error
		if v := q.form("budget"); v != "" {
			if st.MonthlyBudget, err = strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64); err != nil {
				return q.back(back, errors.New("the budget is an amount in US dollars"))
			}
		}
		if v := q.form("embed"); v != "" {
			st.EmbedProvider, st.EmbedModel = v, q.form("embed_model")
		}
		if v := q.form("dimensions"); v != "" {
			if st.EmbedDimensions, err = strconv.Atoi(v); err != nil {
				return q.back(back, errors.New("dimensions is a whole number"))
			}
		}
		if err := pn.LLM.SaveSettings(ctx, q.org, st); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Policy saved.", "llm.settings", q.org, map[string]any{"monthly_budget": st.MonthlyBudget,
			"local_only": st.LocalOnly, "embed": st.EmbedProvider + ":" + st.EmbedModel})
	}
	return q.back(back, errBadForm)
}
