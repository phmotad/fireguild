package panel

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
)

func (q *req) cardsOn() error {
	if q.pn.Cards == nil {
		return errors.New("cards are not available on this server")
	}
	return nil
}

// cardsProject is the project a cards page shows: the one asked for, or
// the first the person can read.
func (q *req) cardsProject(asked string) string {
	if asked != "" {
		return asked
	}
	if ps := q.projects(); len(ps) > 0 {
		return ps[0]
	}
	return ""
}

func cardsURL(org, project string) string {
	return "/panel/o/" + org + "/cards?project=" + url.QueryEscape(project)
}

func (pn *Panel) cardsPage(q *req) error {
	if err := q.cardsOn(); err != nil {
		return err
	}
	ctx := q.r.Context()
	v := q.r.URL.Query()
	project := q.cardsProject(v.Get("project"))
	data := map[string]any{"Projects": q.projects(), "Project": project}
	if project == "" {
		return q.render("cards", "Cards", "cards", data)
	}
	cols, err := pn.Cards.Columns(ctx, q.p, project)
	if err != nil {
		return err
	}
	key, err := pn.Cards.Key(ctx, q.p, project)
	if err != nil {
		return err
	}
	f := cards.Filter{Project: project, Assignee: v.Get("assignee"), Label: v.Get("label"), Text: v.Get("q"), Archived: v.Get("archived") == "1", Limit: 200}
	list, err := pn.Cards.List(ctx, q.p, f)
	if err != nil {
		return err
	}
	byColumn := map[string][]cards.Card{}
	for _, c := range list {
		byColumn[c.ColumnID] = append(byColumn[c.ColumnID], c)
	}
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	merge, err := pn.Cards.MergeColumn(ctx, q.p, project)
	if err != nil {
		return err
	}
	data["MergeColumn"] = merge
	var lines []string
	for _, c := range cols {
		line := c.Name
		if c.Done {
			line += " *"
		}
		lines = append(lines, line)
	}
	data["Columns"], data["ByColumn"], data["Key"], data["Members"] = cols, byColumn, key, members
	data["Filter"], data["ColumnLines"] = f, strings.Join(lines, "\n")
	data["CanWrite"], data["CanManage"] = cards.CanWrite(q.p, project), cards.CanManage(q.p, project)
	if data["Board"], err = pn.Cards.Board(ctx, q.p, project); err != nil {
		return err
	}
	if v.Get("fragment") == "board" {
		return q.renderPart("board", data)
	}
	return q.render("cards", "Cards · "+project, "cards", data)
}

func (pn *Panel) cardsAction(q *req) error {
	if err := q.cardsOn(); err != nil {
		return err
	}
	ctx := q.r.Context()
	project := q.form("project")
	back := cardsURL(q.org, project)
	switch q.form("action") {
	case "create":
		c, err := pn.Cards.Create(ctx, q.p, "panel", cards.Input{Project: project, Title: q.form("title"), Body: q.form("body"),
			Column: q.form("column"), Assignee: q.form("assignee"), Labels: splitLabels(q.form("labels"))})
		if err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("%s created in %s.", c.Ref, c.Column), "card.create", c.Ref, map[string]any{"project": project})
	case "columns":
		var cols []cards.ColumnInput
		for _, line := range strings.Split(q.form("columns"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			name, done := strings.CutSuffix(line, "*")
			cols = append(cols, cards.ColumnInput{Name: strings.TrimSpace(name), Done: done})
		}
		if err := pn.Cards.SetColumns(ctx, q.p, project, cols); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Columns saved.", "cards.columns", project, map[string]any{"columns": len(cols)})
	case "key":
		key := strings.ToUpper(q.form("key"))
		if err := pn.Cards.SetKey(ctx, q.p, project, key); err != nil {
			return q.back(back, err)
		}
		return q.done(back, q.t("Cards of %s are now named %s-1, %s-2…", project, key, key), "cards.key", project, map[string]any{"key": key})
	case "merge":
		column := q.form("column")
		if err := pn.Cards.SetMergeColumn(ctx, q.p, project, column); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Saved where merged cards go.", "cards.merge_column", project, map[string]any{"column": column})
	}
	return q.back(back, errors.New("unknown action"))
}

// statusOf is the HTTP status of an error, for answers without a page.
func statusOf(err error) int {
	switch {
	case errors.Is(err, identity.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, cards.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, cards.ErrInvalid):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// liveBeat keeps an idle board stream open through proxies.
const liveBeat = 25 * time.Second

// cardsLive streams the changes of a project's board (server-sent
// events): an event "change" each time its cards change. The board then
// fetches itself again.
func (pn *Panel) cardsLive(q *req) error {
	if err := q.cardsOn(); err != nil {
		return err
	}
	project := q.r.URL.Query().Get("project")
	if _, err := pn.Cards.Key(q.r.Context(), q.p, project); err != nil {
		return err
	}
	changes, stop := pn.Cards.Subscribe(q.org, project)
	defer stop()
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(q.w)
	q.w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(q.w, "retry: 5000\n: connected\n\n"); err != nil {
		return nil
	}
	rc.Flush()
	beat := time.NewTicker(liveBeat)
	defer beat.Stop()
	for {
		var msg string
		select {
		case <-q.r.Context().Done():
			return nil
		case <-changes:
			msg = "event: change\ndata: {}\n\n"
		case <-beat.C:
			msg = ": beat\n\n"
		}
		if _, err := io.WriteString(q.w, msg); err != nil {
			return nil
		}
		if err := rc.Flush(); err != nil {
			return nil
		}
	}
}

func splitLabels(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
}

func (pn *Panel) cardPage(q *req) error {
	if err := q.cardsOn(); err != nil {
		return err
	}
	ctx := q.r.Context()
	d, err := pn.Cards.Get(ctx, q.p, q.r.PathValue("ref"), "")
	if errors.Is(err, cards.ErrInvalid) {
		err = cards.ErrNotFound
	}
	if err != nil {
		return err
	}
	cols, err := pn.Cards.Columns(ctx, q.p, d.Project)
	if err != nil {
		return err
	}
	members, err := pn.Store.ListMembers(q.org)
	if err != nil {
		return err
	}
	return q.render("card", d.Ref+" · "+d.Title, "cards", map[string]any{"C": d, "Columns": cols, "Members": members,
		"CanWrite": cards.CanWrite(q.p, d.Project)})
}

func (pn *Panel) cardAction(q *req) error {
	if err := q.cardsOn(); err != nil {
		return err
	}
	ref := q.r.PathValue("ref")
	back := "/panel/o/" + q.org + "/cards/" + url.PathEscape(ref)
	var ch cards.Patch
	switch q.form("action") {
	case "save":
		title, body, column, assignee := q.form("title"), q.r.PostFormValue("body"), q.form("column"), q.form("assignee")
		labels := splitLabels(q.form("labels"))
		ch = cards.Patch{Title: &title, Body: &body, Column: &column, Assignee: &assignee, Labels: &labels}
	case "move":
		column := q.form("column")
		ch.Column = &column
		if _, ok := q.r.PostForm["before"]; ok {
			before := q.form("before")
			ch.Before = &before
		}
	case "archive", "restore":
		archived := q.form("action") == "archive"
		ch.Archived = &archived
	default:
		return q.back(back, errors.New("unknown action"))
	}
	c, err := pn.Cards.Update(q.r.Context(), q.p, "panel", ref, "", ch)
	if q.form("ajax") == "1" {
		// The board's drag and drop: no page, the board refreshes itself.
		if err != nil {
			http.Error(q.w, humanError(err), statusOf(err))
			return nil
		}
		if err := q.record("card.update", c.Ref, map[string]any{"action": "move", "column": c.Column}); err != nil {
			return err
		}
		q.w.WriteHeader(http.StatusNoContent)
		return nil
	}
	if err != nil {
		return q.back(back, err)
	}
	return q.done(back, q.t("%s saved.", c.Ref), "card.update", c.Ref, map[string]any{"action": q.form("action")})
}
