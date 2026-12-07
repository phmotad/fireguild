package server

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/identity"
)

const cardsInstructions = `
Cards: each project keeps its own cards (ids like APP-12) in columns. Before starting a task, find its card with cards_list or create one with card_create; move it with card_update as the work goes (In progress, Review) and name the branch and the pull request after it (feat/APP-12-short-name): they link to the card, the session on that branch too, and the card moves to done when the pull request merges.`

type cardsListIn struct {
	Project  string `json:"project,omitempty" jsonschema:"project slug; default the session's project; all for every project you can read"`
	Column   string `json:"column,omitempty" jsonschema:"only this column (name or id)"`
	Assignee string `json:"assignee,omitempty" jsonschema:"a member, me, or none"`
	Label    string `json:"label,omitempty"`
	Text     string `json:"text,omitempty" jsonschema:"words in the title or body"`
	Open     bool   `json:"open,omitempty" jsonschema:"leave out the cards in done columns"`
	Archived bool   `json:"archived,omitempty" jsonschema:"list the archived cards instead"`
	Limit    int    `json:"limit,omitempty" jsonschema:"at most this many (default 50, up to 200)"`
}

type cardsListOut struct {
	Cards []cards.Card `json:"cards"`
	// Columns are the project's columns, when one project is listed.
	Columns []cards.Column `json:"columns,omitempty"`
}

type cardRefIn struct {
	Ref string `json:"ref" jsonschema:"the card, like APP-12 (or #12 in the session's project)"`
}

type cardCreateIn struct {
	Project  string   `json:"project,omitempty" jsonschema:"project slug; default the session's project"`
	Title    string   `json:"title" jsonschema:"what is to be done, in a line"`
	Body     string   `json:"body,omitempty" jsonschema:"details and acceptance criteria, markdown"`
	Column   string   `json:"column,omitempty" jsonschema:"column name or id; default the first column"`
	Assignee string   `json:"assignee,omitempty" jsonschema:"a member, or me"`
	Labels   []string `json:"labels,omitempty"`
}

type cardUpdateIn struct {
	Ref      string    `json:"ref" jsonschema:"the card, like APP-12"`
	Title    *string   `json:"title,omitempty"`
	Body     *string   `json:"body,omitempty" jsonschema:"the whole new body"`
	Column   *string   `json:"column,omitempty" jsonschema:"move to this column (name or id)"`
	Assignee *string   `json:"assignee,omitempty" jsonschema:"a member, me, or empty to unassign"`
	Labels   *[]string `json:"labels,omitempty" jsonschema:"the whole new list"`
	Archived *bool     `json:"archived,omitempty"`
}

func cardError(err error) error {
	if errors.Is(err, cards.ErrNotFound) {
		return errors.New("no such card or project, or you cannot see it")
	}
	return err
}

// addCardTools offers the cards of the principal's projects.
func (h *Hub) addCardTools(srv *mcp.Server, org *Org, p identity.Principal) {
	if h.Cards == nil {
		return
	}
	svc := h.Cards
	project := func(in string) string {
		if in == "" {
			return p.Project
		}
		return in
	}
	if p.HasScope(identity.ScopeCardsRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "cards_list",
			Description: "List the cards of a project (default the session's project), with its columns. Filter by column, assignee (me), label or text; open leaves out finished cards.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in cardsListIn) (*mcp.CallToolResult, cardsListOut, error) {
			f := cards.Filter{Project: project(in.Project), Column: in.Column, Assignee: in.Assignee, Label: in.Label, Text: in.Text,
				Open: in.Open, Archived: in.Archived, Limit: in.Limit}
			if in.Project == "all" {
				f.Project = ""
			} else if f.Project == "" {
				return nil, cardsListOut{}, errors.New("which project? the session has none: pass project, or all")
			}
			list, err := svc.List(ctx, p, f)
			if err != nil {
				return nil, cardsListOut{}, cardError(err)
			}
			for i := range list {
				if len(list[i].Body) > 300 {
					list[i].Body = list[i].Body[:300] + "… (card_get for all of it)"
				}
			}
			out := cardsListOut{Cards: list}
			if f.Project != "" {
				if out.Columns, err = svc.Columns(ctx, p, f.Project); err != nil {
					return nil, cardsListOut{}, cardError(err)
				}
			}
			return nil, out, nil
		})
		mcp.AddTool(srv, &mcp.Tool{
			Name:        "card_get",
			Description: "Read a card (APP-12) whole: its branches, pull requests and agent sessions, and what happened to it.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in cardRefIn) (*mcp.CallToolResult, cards.Detail, error) {
			d, err := svc.Get(ctx, p, in.Ref, p.Project)
			return nil, d, cardError(err)
		})
	}
	if !p.HasScope(identity.ScopeCardsWrite) {
		return
	}
	record := func(action string, c cards.Card, detail map[string]any) {
		h.Audit.Record(audit.Event{Org: org.Slug, Actor: p.UserID, Action: action, Target: c.Ref, Detail: detail})
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "card_create",
		Description: "Create a card in a project (default the session's project). Write the title as the outcome wanted and the acceptance criteria in the body.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in cardCreateIn) (*mcp.CallToolResult, cards.Card, error) {
		c, err := svc.Create(ctx, p, callerClient(req), cards.Input{Project: project(in.Project), Title: in.Title, Body: in.Body,
			Column: in.Column, Assignee: in.Assignee, Labels: in.Labels})
		if err != nil {
			return nil, cards.Card{}, cardError(err)
		}
		record("card.create", c, map[string]any{"project": c.Project, "column": c.Column})
		return nil, c, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "card_update",
		Description: "Change a card: move it to another column, assign it, edit its title or body, set its labels, or archive it. Only the fields given change.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in cardUpdateIn) (*mcp.CallToolResult, cards.Card, error) {
		c, err := svc.Update(ctx, p, callerClient(req), in.Ref, p.Project, cards.Patch{Title: in.Title, Body: in.Body, Column: in.Column,
			Assignee: in.Assignee, Labels: in.Labels, Archived: in.Archived})
		if err != nil {
			return nil, cards.Card{}, cardError(err)
		}
		var changed []string
		for name, set := range map[string]bool{"title": in.Title != nil, "body": in.Body != nil, "column": in.Column != nil,
			"assignee": in.Assignee != nil, "labels": in.Labels != nil, "archived": in.Archived != nil} {
			if set {
				changed = append(changed, name)
			}
		}
		record("card.update", c, map[string]any{"fields": strings.Join(changed, ","), "column": c.Column})
		return nil, c, nil
	})
}
