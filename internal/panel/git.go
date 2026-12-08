package panel

import (
	"errors"
	"strconv"

	"github.com/phmotad/fireguild/internal/gitevents"
)

// The git page: the organization's webhooks (one per provider) and the
// merges they delivered. Owners and admins only: a webhook writes memory
// in every linked project.

type gitHookRow struct {
	Provider string
	Setup    string
	URL      string
	Hook     *gitevents.Hook
}

func (pn *Panel) gitData(q *req) (map[string]any, error) {
	ctx := q.r.Context()
	hooks, err := pn.Git.Hooks(ctx, q.org)
	if err != nil {
		return nil, err
	}
	byProvider := map[string]*gitevents.Hook{}
	for i := range hooks {
		byProvider[hooks[i].Provider] = &hooks[i]
	}
	var rows []gitHookRow
	for _, p := range gitevents.Providers {
		rows = append(rows, gitHookRow{Provider: p, Setup: gitevents.Setup[p], URL: pn.PublicURL + "/webhooks/" + q.org + "/" + p, Hook: byProvider[p]})
	}
	deliveries, err := pn.Git.Deliveries(ctx, q.org, 50)
	if err != nil {
		return nil, err
	}
	return map[string]any{"Hooks": rows, "Deliveries": deliveries, "Secrets": pn.LLM == nil || pn.LLM.SecretsEnabled()}, nil
}

func (pn *Panel) gitPage(q *req) error {
	if pn.Git == nil {
		return errors.New("git webhooks are not available on this server")
	}
	if !q.admin() {
		return errForbidden
	}
	data, err := pn.gitData(q)
	if err != nil {
		return err
	}
	return q.render("git", "Git webhooks", "git", data)
}

func (pn *Panel) gitAction(q *req) error {
	if pn.Git == nil {
		return errors.New("git webhooks are not available on this server")
	}
	if !q.admin() {
		return errForbidden
	}
	back := "/panel/o/" + q.org + "/git"
	ctx := q.r.Context()
	provider := q.form("provider")
	switch q.form("action") {
	case "enable":
		sec, err := pn.Git.Enable(ctx, q.org, provider, q.user.ID)
		if err != nil {
			return q.back(back, err)
		}
		if err := q.record("git.hook.secret", provider, nil); err != nil {
			return err
		}
		// The secret is shown on this page once, never again.
		data, err := pn.gitData(q)
		if err != nil {
			return err
		}
		data["NewSecret"], data["NewSecretFor"] = sec, provider
		return q.render("git", "Git webhooks", "git", data)
	case "token":
		token := q.r.PostFormValue("token")
		if err := pn.Git.SetToken(ctx, q.org, provider, token, q.user.ID); err != nil {
			return q.back(back, err)
		}
		msg := q.t("API token of %s saved.", provider)
		if token == "" {
			msg = q.t("API token of %s removed.", provider)
		}
		return q.done(back, msg, "git.hook.token", provider, map[string]any{"set": token != ""})
	case "disable":
		if err := pn.Git.Disable(ctx, q.org, provider); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("Webhook of %s removed.", provider), "git.hook.remove", provider, nil)
	case "retry":
		id, err := strconv.ParseInt(q.form("id"), 10, 64)
		if err != nil {
			return q.back(back, errBadForm)
		}
		if err := pn.Git.Retry(ctx, q.org, id); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Delivery queued again.", "git.delivery.retry", q.form("id"), nil)
	}
	return q.back(back, errBadForm)
}
