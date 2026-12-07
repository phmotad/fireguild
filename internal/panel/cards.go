package panel

import (
	"errors"
	"net/url"
	"strings"

	"github.com/phmotad/fireguild/internal/cards"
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
		return q.done(back, c.Ref+" created in "+c.Column+".", "card.create", c.Ref, map[string]any{"project": project})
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
		return q.done(back, "Cards of "+project+" are now named "+key+"-1, "+key+"-2…", "cards.key", project, map[string]any{"key": key})
	case "merge":
		column := q.form("column")
		if err := pn.Cards.SetMergeColumn(ctx, q.p, project, column); err != nil {
			return q.back(back, err)
		}
		return q.done(back, "Saved where merged cards go.", "cards.merge_column", project, map[string]any{"column": column})
	}
	return q.back(back, errors.New("unknown action"))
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
	case "archive", "restore":
		archived := q.form("action") == "archive"
		ch.Archived = &archived
	default:
		return q.back(back, errors.New("unknown action"))
	}
	c, err := pn.Cards.Update(q.r.Context(), q.p, "panel", ref, "", ch)
	if err != nil {
		return q.back(back, err)
	}
	return q.done(back, c.Ref+" saved.", "card.update", c.Ref, map[string]any{"action": q.form("action")})
}
