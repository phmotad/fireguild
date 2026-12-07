package main

import (
	"context"
	"strings"

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
)

// Cards of the projects (docs/spec/07, D8). The CLI acts as -user, with
// that person's project roles.
func init() {
	as := func(e *env) (identity.Principal, error) {
		if err := e.need("org", "user"); err != nil {
			return identity.Principal{}, err
		}
		return e.st.Principal(e.s("org"), e.s("user"))
	}
	labels := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	commands["cards list"] = func(e *env) error {
		p, err := as(e)
		if err != nil {
			return err
		}
		list, err := e.hub.Cards.List(context.Background(), p, cards.Filter{Project: e.s("project"), Column: e.s("column"),
			Assignee: e.s("assignee"), Label: e.s("labels"), Text: e.s("text"), Open: e.b("open"), Limit: 200})
		if err != nil {
			return err
		}
		return e.print(list)
	}
	commands["cards show"] = func(e *env) error {
		p, err := as(e)
		if err != nil {
			return err
		}
		if err := e.need("card"); err != nil {
			return err
		}
		d, err := e.hub.Cards.Get(context.Background(), p, e.s("card"), e.s("project"))
		if err != nil {
			return err
		}
		return e.print(d)
	}
	commands["cards add"] = func(e *env) error {
		p, err := as(e)
		if err != nil {
			return err
		}
		if err := e.need("project", "title"); err != nil {
			return err
		}
		c, err := e.hub.Cards.Create(context.Background(), p, "cli", cards.Input{Project: e.s("project"), Title: e.s("title"), Body: e.s("body"),
			Column: e.s("column"), Assignee: e.s("assignee"), Labels: labels(e.s("labels"))})
		if err != nil {
			return err
		}
		e.record(p.Org, "card.create", c.Ref, map[string]any{"project": c.Project, "as": p.UserID})
		return e.print(c)
	}
	commands["cards update"] = func(e *env) error {
		p, err := as(e)
		if err != nil {
			return err
		}
		if err := e.need("card"); err != nil {
			return err
		}
		var ch cards.Patch
		opt := func(name string) *string {
			if v, ok := e.given(name); ok {
				return &v
			}
			return nil
		}
		ch.Title, ch.Body, ch.Column, ch.Assignee = opt("title"), opt("body"), opt("column"), opt("assignee")
		if v, ok := e.given("labels"); ok {
			l := labels(v)
			ch.Labels = &l
		}
		if e.b("archive") {
			t := true
			ch.Archived = &t
		}
		c, err := e.hub.Cards.Update(context.Background(), p, "cli", e.s("card"), e.s("project"), ch)
		if err != nil {
			return err
		}
		e.record(p.Org, "card.update", c.Ref, map[string]any{"as": p.UserID})
		return e.print(c)
	}
	commands["cards columns"] = func(e *env) error {
		p, err := as(e)
		if err != nil {
			return err
		}
		if err := e.need("project"); err != nil {
			return err
		}
		ctx := context.Background()
		if v := e.s("columns"); v != "" {
			var cols []cards.ColumnInput
			for _, n := range strings.Split(v, ",") {
				name, done := strings.CutSuffix(strings.TrimSpace(n), "*")
				cols = append(cols, cards.ColumnInput{Name: strings.TrimSpace(name), Done: done})
			}
			if err := e.hub.Cards.SetColumns(ctx, p, e.s("project"), cols); err != nil {
				return err
			}
			e.record(p.Org, "cards.columns", e.s("project"), map[string]any{"columns": v, "as": p.UserID})
		}
		if k := e.s("key"); k != "" {
			if err := e.hub.Cards.SetKey(ctx, p, e.s("project"), k); err != nil {
				return err
			}
			e.record(p.Org, "cards.key", e.s("project"), map[string]any{"key": k, "as": p.UserID})
		}
		cols, err := e.hub.Cards.Columns(ctx, p, e.s("project"))
		if err != nil {
			return err
		}
		return e.print(cols)
	}
}
