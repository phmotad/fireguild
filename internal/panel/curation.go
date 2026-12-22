package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/curate"
	"github.com/phmotad/fireguild/internal/i18n"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/llm"
)

// curation lists the weekly curation's open proposals the person curates.
func (q *req) curation() []curate.View {
	if q.pn.Curation == nil || q.pn.Memory == nil {
		return nil
	}
	views, err := q.pn.Curation.Views(q.r.Context(), q.p, curate.Filter{Statuses: []string{curate.Open}})
	if err != nil {
		return nil
	}
	return views
}

func (q *req) curationOn() error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	if q.pn.Curation == nil {
		return errors.New("the weekly curation is not available on this server")
	}
	return nil
}

var curationStatuses = map[string][]string{
	"":          {curate.Open},
	"applied":   {curate.Applied},
	"dismissed": {curate.Dismissed},
	"undone":    {curate.Undone},
	"all":       nil,
}

// weekCost is one week of model spending, by the job that spent it.
type weekCost struct {
	Week                                             string
	Consolidation, Curation, Summaries, Other, Total float64
}

func weekCosts(rows []llm.WeekCost) []weekCost {
	var out []weekCost
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].Week != r.Week {
			out = append(out, weekCost{Week: r.Week})
		}
		w := &out[len(out)-1]
		switch r.Task {
		case "extract":
			w.Consolidation += r.Cost
		case "contradictions":
			w.Curation += r.Cost
		case "summarize":
			w.Summaries += r.Cost
		default:
			w.Other += r.Cost
		}
		w.Total += r.Cost
	}
	return out
}

func (pn *Panel) curationPage(q *req) error {
	if err := q.curationOn(); err != nil {
		return err
	}
	ctx := q.r.Context()
	v := q.r.URL.Query()
	status := v.Get("status")
	statuses, ok := curationStatuses[status]
	if !ok {
		status, statuses = "", curationStatuses[""]
	}
	f := curate.Filter{Statuses: statuses, Kind: v.Get("kind"), Risk: v.Get("risk"), Project: v.Get("project")}
	views, err := pn.Curation.Views(ctx, q.p, f)
	if err != nil {
		return err
	}
	var projects []string
	late, batch := 0, 0
	for _, x := range views {
		if x.Project != "" && !slices.Contains(projects, x.Project) {
			projects = append(projects, x.Project)
		}
		if x.Late {
			late++
		}
		if x.Batch {
			batch++
		}
	}
	slices.Sort(projects)
	data := map[string]any{"Views": views, "Status": status, "Kind": f.Kind, "Risk": f.Risk, "Project": f.Project, "Projects": projects,
		"Late": late, "Batch": batch, "Schedule": q.schedule(), "Week": pn.Curation.ThisWeek(),
		"Kinds":     []string{curate.KindMerge, curate.KindContradiction, curate.KindStaleCode, curate.KindAged, curate.KindPromote},
		"StaleDays": int(curate.StaleAfter.Hours() / 24)}
	if q.admin() {
		runs, err := pn.Curation.Runs(ctx, q.org, 8)
		if err != nil {
			return err
		}
		m, err := pn.Memory.CurationMetrics(ctx, q.org)
		if err != nil {
			return err
		}
		open, lateAll, err := pn.Curation.Stats(ctx, q.org)
		if err != nil {
			return err
		}
		data["Runs"], data["M"], data["Open"], data["LateAll"] = runs, m, open, lateAll
		data["ReviewWait"] = wait(q.lang, m.ReviewAge)
		if pn.LLM != nil {
			costs, err := pn.LLM.WeeklyCost(ctx, q.org, 8, pn.Memory.Location())
			if err != nil {
				return err
			}
			data["Costs"] = weekCosts(costs)
		}
	}
	return q.render("curation", "Curation", "curation", data)
}

func (pn *Panel) curationAction(q *req) error {
	if err := q.curationOn(); err != nil {
		return err
	}
	back := "/panel/o/" + q.org + "/curation"
	if v := q.r.URL.RawQuery; v != "" {
		back += "?" + v
	}
	ctx := q.r.Context()
	act := q.form("act")
	switch act {
	case "curate":
		if !q.admin() {
			return errForbidden
		}
		force := q.form("force") == "on"
		if err := q.record("memory.curate", pn.Curation.ThisWeek(), map[string]any{"force": force}); err != nil {
			return err
		}
		// Model calls can take minutes: the run goes on after the answer.
		run, err := pn.Curation.Claim(ctx, q.org, q.user.ID, force)
		if err != nil {
			return q.back(back, err)
		}
		go pn.Curation.Finish(context.Background(), run)
		q.flash("ok:" + q.t("Curation of %s started. Reload to see the result.", run.Week))
		http.Redirect(q.w, q.r, back, http.StatusSeeOther)
		return nil
	case "approve-selected", "dismiss-selected":
		var ids []int64
		for _, s := range q.r.PostForm["id"] {
			if id, err := strconv.ParseInt(s, 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return q.back(back, errors.New("select at least one proposal"))
		}
		var res []curate.Result
		verb := "Approved"
		if act == "approve-selected" {
			res = pn.Curation.ApproveMany(ctx, q.p, ids)
		} else {
			res, verb = pn.Curation.DismissMany(ctx, q.p, ids), "Dismissed"
		}
		var done []int64
		var failed []string
		for _, r := range res {
			if r.Err != nil {
				failed = append(failed, fmt.Sprintf("#%d: %s", r.ID, i18n.Message(q.lang, r.Err.Error())))
			} else {
				done = append(done, r.ID)
			}
		}
		if len(done) > 0 {
			if err := q.record("memory.curation."+strings.TrimSuffix(act, "-selected"), fmt.Sprint(done), map[string]any{"proposals": done}); err != nil {
				return err
			}
		}
		msg := "ok:" + q.t("%s %d proposal(s).", q.t(verb), len(done))
		if len(failed) > 0 {
			msg = "err:" + q.t("%s %d; %d not: %s", q.t(verb), len(done), len(failed), strings.Join(failed, "; "))
		}
		q.flash(msg)
		http.Redirect(q.w, q.r, back, http.StatusSeeOther)
		return nil
	}
	verb, idText, ok := strings.Cut(act, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil {
		return q.back(back, errBadForm)
	}
	do := map[string]func(context.Context, identity.Principal, int64) (curate.Proposal, error){
		"approve": pn.Curation.Approve, "dismiss": pn.Curation.Dismiss, "undo": pn.Curation.Undo}[verb]
	if do == nil {
		return q.back(back, errBadForm)
	}
	p, err := do(ctx, q.p, id)
	if err != nil {
		return q.back(back, err)
	}
	msg := q.t(map[string]string{"approve": "Approved.", "dismiss": "Dismissed.", "undo": "Restored."}[verb])
	return q.done(back, msg, "memory.curation."+verb, strconv.FormatInt(id, 10), map[string]any{"kind": p.Kind, "items": p.Items})
}

// wait says how long items have waited, in days.
func wait(lang string, d time.Duration) string {
	switch days := d.Hours() / 24; {
	case days < 1:
		return i18n.T(lang, "less than a day")
	case days < 1.5:
		return i18n.T(lang, "1 day")
	default:
		return i18n.T(lang, "%.0f days", days)
	}
}

// weekdays name the days of the week in English; the catalog translates them.
var weekdays = [...]string{"Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"}

// schedule says when the weekly curation runs, in the person's language.
func (q *req) schedule() string {
	day, hour, on := q.pn.Curation.When()
	if !on {
		return ""
	}
	return q.t("%s after %d:00", q.t(weekdays[day]), hour)
}
