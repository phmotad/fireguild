package panel

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/curate"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
)

// The memory pages: browse and search what the team knows, read an item
// with its history and links, give feedback, curate (maintainers) and,
// for admins, the reference set that measures search.

var memoryKinds = []string{"decision", "gotcha", "rule", "fact", "module_note", "session", "pr_summary", "note"}

// statusViews are the status tabs of the memory page.
var statusViews = map[string][]string{
	"":             {memory.StatusActive, memory.StatusNeedsReview},
	"draft":        {memory.StatusDraft},
	"needs_review": {memory.StatusNeedsReview},
	"archived":     {memory.StatusArchived},
}

func (q *req) memoryOn() error {
	if q.pn.Memory == nil {
		return errors.New("memory is not available on this server")
	}
	return nil
}

func (q *req) projects() []string {
	var out []string
	for slug := range q.p.Projects {
		out = append(out, slug)
	}
	sort.Strings(out)
	return out
}

func (pn *Panel) memoryList(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	v := q.r.URL.Query()
	text, kind, project, view := strings.TrimSpace(v.Get("q")), v.Get("kind"), v.Get("project"), v.Get("status")
	statuses, ok := statusViews[view]
	if !ok {
		view, statuses = "", statusViews[""]
	}
	var kinds []string
	if kind != "" {
		kinds = []string{kind}
	}
	data := map[string]any{"Q": text, "Kind": kind, "Project": project, "Status": view,
		"Kinds": memoryKinds, "Projects": q.projects(), "Searched": text != ""}
	if text != "" {
		hits, err := pn.Memory.Search(q.r.Context(), q.p, memory.Query{Text: text, Kinds: kinds, Project: project, Statuses: statuses, Limit: 30})
		if err != nil {
			return q.back("/panel/o/"+q.org+"/memory", err)
		}
		data["Hits"] = hits
	} else {
		items, err := pn.Memory.List(q.r.Context(), q.p, memory.Filter{Kinds: kinds, Project: project, Statuses: statuses, Limit: 100})
		if err != nil {
			return q.back("/panel/o/"+q.org+"/memory", err)
		}
		data["Items"] = items
	}
	return q.render("memory", "Memory", "memory", data)
}

// reviewQueue lists drafts and flagged items the person curates.
func (q *req) reviewQueue() []memory.Item {
	if q.pn.Memory == nil {
		return nil
	}
	items, err := q.pn.Memory.List(q.r.Context(), q.p, memory.Filter{Statuses: []string{memory.StatusDraft, memory.StatusNeedsReview}, Limit: 200})
	if err != nil {
		return nil
	}
	var out []memory.Item
	for _, it := range items {
		// A private item waits for its owner to share it, not for a curator.
		if memory.CanCurate(q.p, it) && it.Layer != memory.LayerWorking && it.Visibility != memory.VisibilityPrivate {
			out = append(out, it)
		}
	}
	return out
}

func (pn *Panel) memoryReview(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	data := map[string]any{"Rows": q.reviewQueue(), "Mine": q.suggestions(), "Teams": q.p.TeamNames()}
	if pn.Consolidation != nil && q.admin() {
		runs, err := pn.Consolidation.Runs(q.r.Context(), q.org, 7)
		if err != nil {
			return err
		}
		data["Runs"], data["Hour"], data["Yesterday"] = runs, pn.Consolidation.Hour(), pn.Consolidation.Yesterday()
		data["ConsolidationOn"] = true
	}
	if pn.Curation != nil {
		data["Curation"], data["Changed"] = q.curation(), q.curationRows([]string{curate.Applied}, 30)
		data["CurationOn"], data["Schedule"] = true, pn.Curation.Schedule()
		if q.admin() {
			runs, err := pn.Curation.Runs(q.r.Context(), q.org, 6)
			if err != nil {
				return err
			}
			data["CurationRuns"] = runs
		}
	}
	return q.render("memory-review", "Memory review", "memory-review", data)
}

// curationRow is a proposal of the weekly curation with its items.
type curationRow struct {
	curate.Proposal
	Refs      []memory.Item
	DraftItem *memory.Item
	Undo      bool
}

// curation lists the weekly curation's open proposals the person curates.
func (q *req) curation() []curationRow { return q.curationRows([]string{curate.Open}, 100) }

func (q *req) curationRows(statuses []string, limit int) []curationRow {
	if q.pn.Curation == nil || q.pn.Memory == nil {
		return nil
	}
	ctx := q.r.Context()
	props, err := q.pn.Curation.Proposals(ctx, q.org, statuses, limit)
	if err != nil {
		return nil
	}
	var out []curationRow
	for _, p := range props {
		if !q.pn.Curation.Curates(ctx, q.p, p) {
			continue
		}
		row := curationRow{Proposal: p, Undo: p.CanUndo(time.Now())}
		for _, id := range p.Items {
			if d, err := q.pn.Memory.Get(ctx, q.p, id); err == nil {
				row.Refs = append(row.Refs, d.Item)
			}
		}
		if p.Draft != "" {
			if d, err := q.pn.Memory.Get(ctx, q.p, p.Draft); err == nil {
				row.DraftItem = &d.Item
			}
		}
		out = append(out, row)
	}
	return out
}

// suggestions are the person's private drafts: what the daily consolidation
// found in their own notes and sessions, for them to share or discard.
func (q *req) suggestions() []memory.Item {
	if q.pn.Memory == nil {
		return nil
	}
	items, err := q.pn.Memory.List(q.r.Context(), q.p, memory.Filter{Statuses: []string{memory.StatusDraft}, Limit: 200})
	if err != nil {
		return nil
	}
	var out []memory.Item
	for _, it := range items {
		if it.Visibility == memory.VisibilityPrivate && it.Owner == q.user.ID && it.Layer == memory.LayerSemantic {
			out = append(out, it)
		}
	}
	return out
}

// memoryReviewAction runs a consolidation now (admins) or acts on one of
// the person's suggestions.
func (pn *Panel) memoryReviewAction(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	back := "/panel/o/" + q.org + "/memory-review"
	switch q.form("action") {
	case "consolidate":
		if pn.Consolidation == nil || !q.admin() {
			return errForbidden
		}
		day := q.form("day")
		if day == "" {
			day = pn.Consolidation.Yesterday()
		}
		force := q.form("force") == "on"
		if err := q.record("memory.consolidate", day, map[string]any{"force": force}); err != nil {
			return err
		}
		// Model calls can take minutes: the run goes on after the answer.
		run, err := pn.Consolidation.Claim(q.r.Context(), q.org, day, q.user.ID, force)
		if err != nil {
			return q.back(back, err)
		}
		go pn.Consolidation.Finish(context.Background(), run)
		q.flash("ok:Consolidation of " + day + " started. Reload to see the result.")
		http.Redirect(q.w, q.r, back, http.StatusSeeOther)
		return nil
	case "curate":
		if pn.Curation == nil || !q.admin() {
			return errForbidden
		}
		force := q.form("force") == "on"
		if err := q.record("memory.curate", pn.Curation.ThisWeek(), map[string]any{"force": force}); err != nil {
			return err
		}
		run, err := pn.Curation.Claim(q.r.Context(), q.org, q.user.ID, force)
		if err != nil {
			return q.back(back, err)
		}
		go pn.Curation.Finish(context.Background(), run)
		q.flash("ok:Curation of " + run.Week + " started. Reload to see the result.")
		http.Redirect(q.w, q.r, back, http.StatusSeeOther)
		return nil
	case "approve", "dismiss", "undo":
		if pn.Curation == nil {
			return errForbidden
		}
		id, err := strconv.ParseInt(q.form("id"), 10, 64)
		if err != nil {
			return q.back(back, errBadForm)
		}
		act := map[string]func(context.Context, identity.Principal, int64) (curate.Proposal, error){
			"approve": pn.Curation.Approve, "dismiss": pn.Curation.Dismiss, "undo": pn.Curation.Undo}[q.form("action")]
		p, err := act(q.r.Context(), q.p, id)
		if err != nil {
			return q.back(back, err)
		}
		msg := map[string]string{"approve": "Approved.", "dismiss": "Dismissed.", "undo": "Restored."}[q.form("action")]
		return q.done(back, msg, "memory.curation."+q.form("action"), strconv.FormatInt(id, 10), map[string]any{"kind": p.Kind, "items": p.Items})
	}
	return q.back(back, errBadForm)
}

func (pn *Panel) memoryShow(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	d, err := pn.Memory.Get(q.r.Context(), q.p, q.r.PathValue("id"))
	if errors.Is(err, memory.ErrNotFound) {
		fail(q.w, http.StatusNotFound, "Not found", "This item does not exist or you cannot see it.")
		return nil
	}
	if err != nil {
		return err
	}
	return q.render("memory-item", d.Item.Title, "memory", map[string]any{
		"D": d, "CanCurate": memory.CanCurate(q.p, d.Item), "Own": d.Item.CreatedBy == q.user.ID,
		"CanShare": d.Item.Visibility == memory.VisibilityPrivate && d.Item.Owner == q.user.ID && d.Item.Layer != memory.LayerWorking,
		"Teams":    q.p.TeamNames(),
		"Statuses": []string{memory.StatusActive, memory.StatusNeedsReview, memory.StatusArchived},
	})
}

func (pn *Panel) memoryAction(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	id := q.r.PathValue("id")
	back := "/panel/o/" + q.org + "/memory/" + id
	ctx := q.r.Context()
	switch q.form("action") {
	case "feedback":
		signal := q.form("signal")
		it, err := pn.Memory.Feedback(ctx, q.p, id, signal, q.form("comment"), "")
		if err != nil {
			return q.back(back, err)
		}
		if signal == memory.SignalUseful {
			q.flash("ok:Thanks: marked as useful.")
			http.Redirect(q.w, q.r, back, http.StatusSeeOther)
			return nil
		}
		return q.done(back, "Flagged for review.", "memory.flag", id, map[string]any{"signal": signal, "status": it.Status})
	case "share":
		vis, team := memory.VisibilityOrg, ""
		if t := q.form("team"); t != "" {
			vis, team = memory.VisibilityTeam, t
		}
		if _, err := pn.Memory.Share(ctx, q.p, id, vis, team); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Shared: the curators of its scope review it now.", "memory.share", id, map[string]any{"visibility": vis, "team": team})
	case "status":
		status := q.form("status")
		if _, err := pn.Memory.SetStatus(ctx, q.p, id, status, q.form("reason")); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Status changed to "+status+".", "memory.status", id, map[string]any{"status": status, "reason": q.form("reason")})
	}
	return q.back(back, errBadForm)
}

func (pn *Panel) memoryEval(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	if !q.admin() {
		return errForbidden
	}
	ctx := q.r.Context()
	cases, err := pn.Memory.Cases(ctx, q.org)
	if err != nil {
		return err
	}
	runs, err := pn.Memory.Runs(ctx, q.org, 20)
	if err != nil {
		return err
	}
	data := map[string]any{"Cases": cases, "Runs": runs, "Embeddings": pn.Memory.EmbeddingsFor(q.org)}
	if len(runs) > 0 {
		data["Last"] = runs[0]
		if len(runs) > 1 {
			data["Prev"] = runs[1]
			data["Worse"] = runs[0].Worse(runs[1])
		}
	}
	return q.render("memory-eval", "Memory evaluation", "memory-eval", data)
}

func (pn *Panel) memoryEvalAction(q *req) error {
	if err := q.memoryOn(); err != nil {
		return err
	}
	if !q.admin() {
		return errForbidden
	}
	back := "/panel/o/" + q.org + "/memory-eval"
	ctx := q.r.Context()
	switch q.form("action") {
	case "run":
		if pn.EvalPrincipal == nil {
			return q.back(back, errors.New("evaluation is not available on this server"))
		}
		r, err := pn.Memory.Evaluate(ctx, q.org, pn.EvalPrincipal(q.org), memory.EvalOptions{By: q.user.ID, Save: true})
		if err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Run "+strconv.FormatInt(r.ID, 10)+" finished.", "memory.eval.run", strconv.FormatInt(r.ID, 10),
			map[string]any{"cases": r.Cases, "hit_at_5": r.HitAt5, "mrr": r.MRR})
	case "remove":
		id, err := strconv.ParseInt(q.form("id"), 10, 64)
		if err != nil {
			return q.back(back, errBadForm)
		}
		if err := pn.Memory.RemoveCase(ctx, q.org, id); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Case removed.", "memory.eval.remove", q.form("id"), nil)
	}
	return q.back(back, errBadForm)
}
