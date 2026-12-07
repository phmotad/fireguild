package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/skills"
)

const memoryInstructions = `
Team memory: at the start of a session call session_context for the rules, your recent working notes and what the team knows about the project.
Before deciding something non-trivial, memory_search for earlier decisions and gotchas; cite the ids you rely on and mark them with memory_feedback (useful, or wrong/outdated with a reason).
As you work, append short progress notes with working_note_append. When the team should remember something (a decision and why, a gotcha, a rule, a fact), record it with memory_record and give evidence: commit, PR, card, files, URL or a justification.`

type contextIn struct {
	Project string `json:"project,omitempty" jsonschema:"project slug; default the session's project"`
	Budget  int    `json:"budget,omitempty" jsonschema:"approximate size in tokens, default 2000"`
}

type requiredSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URI         string `json:"uri"`
}

type contextOut struct {
	memory.Pack
	RequiredSkills []requiredSkill `json:"required_skills" jsonschema:"skills everyone must follow; read them with skills_read"`
	Markdown       string          `json:"markdown" jsonschema:"the same pack as text"`
}

type memSearchIn struct {
	Query    string   `json:"query" jsonschema:"what you are looking for: words, names, card ids, error messages or a question"`
	Kinds    []string `json:"kinds,omitempty" jsonschema:"only these kinds: decision, gotcha, rule, fact, module_note, session, pr_summary, note"`
	Project  string   `json:"project,omitempty" jsonschema:"only this project; default all you can see"`
	Since    string   `json:"since,omitempty" jsonschema:"only items changed since this date (YYYY-MM-DD)"`
	Drafts   bool     `json:"drafts,omitempty" jsonschema:"also return drafts, which are not reviewed yet"`
	Limit    int      `json:"limit,omitempty" jsonschema:"maximum results, default 10, at most 50"`
	Personal bool     `json:"working_notes,omitempty" jsonschema:"search your working notes only"`
}

type memSearchOut struct {
	Results []memory.Hit `json:"results"`
}

type memReadIn struct {
	ID string `json:"id" jsonschema:"memory item id (mem_...)"`
}

type memRecordIn struct {
	Kind       string   `json:"kind" jsonschema:"decision, gotcha, rule, fact or module_note"`
	Title      string   `json:"title" jsonschema:"one line that says the point"`
	Body       string   `json:"body" jsonschema:"markdown: what, why and when it applies; one idea per item"`
	Project    string   `json:"project,omitempty" jsonschema:"project slug; default the session's project; use org for the whole organization"`
	Team       string   `json:"team,omitempty" jsonschema:"team slug, to share with that team only"`
	Private    bool     `json:"private,omitempty" jsonschema:"keep it to yourself"`
	CommitSHA  string   `json:"commit_sha,omitempty"`
	PRURL      string   `json:"pr_url,omitempty"`
	CardID     string   `json:"card_id,omitempty"`
	SourceURL  string   `json:"source_url,omitempty"`
	Files      []string `json:"files,omitempty" jsonschema:"repository paths the item is about"`
	Evidence   string   `json:"evidence,omitempty" jsonschema:"why this is true, when there is no commit, PR, card or URL to point at"`
	Confidence float64  `json:"confidence,omitempty" jsonschema:"0 to 1, default 0.5"`
	Supersedes string   `json:"supersedes,omitempty" jsonschema:"id of an item this one replaces; it is archived"`
}

type memUpdateIn struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Reason string `json:"reason" jsonschema:"what changed and why; kept in the history"`
}

type memFeedbackIn struct {
	ID      string `json:"id"`
	Signal  string `json:"signal" jsonschema:"useful, wrong or outdated"`
	Comment string `json:"comment,omitempty" jsonschema:"required for wrong and outdated: what is wrong, and what is right if you know"`
	Query   string `json:"query,omitempty" jsonschema:"the question you were answering, which helps measure search"`
}

type memCurateIn struct {
	ID     string `json:"id"`
	Status string `json:"status" jsonschema:"active (approve a draft or a reviewed item), needs_review or archived"`
	Reason string `json:"reason"`
}

type noteAppendIn struct {
	Text    string `json:"text" jsonschema:"a short entry: what you did, found or will do next"`
	Project string `json:"project,omitempty" jsonschema:"default the session's project"`
}

type noteReadIn struct {
	Project string `json:"project,omitempty" jsonschema:"default the session's project; all for every project"`
	Days    int    `json:"days,omitempty" jsonschema:"how many days back, default 2"`
}

type notesOut struct {
	Notes []memory.Item `json:"notes"`
}

// memError turns service errors into messages an agent can act on.
func memError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, memory.ErrNotFound):
		return errors.New("no such memory item, or you cannot see it")
	}
	return err
}

func (h *Hub) addMemoryTools(srv *mcp.Server, org *Org, p identity.Principal) {
	mem := h.Memory
	record := func(action, target string, detail map[string]any) {
		h.Audit.Record(audit.Event{Org: org.Slug, Actor: p.UserID, Action: action, Target: target, Detail: detail})
	}
	project := func(in string) string {
		if in == "" {
			return p.Project
		}
		if in == "org" {
			return ""
		}
		return in
	}

	if p.HasScope(identity.ScopeMemoryRead) {
		mcp.AddTool(srv, &mcp.Tool{
			Name: "session_context",
			Description: "Call at the start of a session. Returns the rules and required skills to follow, your working notes of the last 48 hours " +
				"and the project's most useful decisions, gotchas and facts, within a token budget. Each item has an id to cite.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in contextIn) (*mcp.CallToolResult, contextOut, error) {
			pack, err := mem.Context(ctx, p, in.Project, in.Budget)
			if err != nil {
				return nil, contextOut{}, memError(err)
			}
			out := contextOut{Pack: pack, RequiredSkills: []requiredSkill{}}
			if p.HasScope(identity.ScopeSkillsRead) {
				v := p.Viewer()
				if in.Project != "" {
					v.Project = in.Project
				}
				for _, r := range org.Catalog.Effective(v) {
					if r.Front.Required {
						out.RequiredSkills = append(out.RequiredSkills, requiredSkill{r.Name, r.Front.Description, org.Catalog.URI(r.Skill, skills.SkillFile)})
					}
				}
			}
			var b strings.Builder
			if len(out.RequiredSkills) > 0 {
				b.WriteString("## Required skills\n\n")
				for _, r := range out.RequiredSkills {
					fmt.Fprintf(&b, "- %s: %s (%s)\n", r.Name, r.Description, r.URI)
				}
				b.WriteString("\n")
			}
			b.WriteString(pack.Markdown())
			out.Markdown = b.String()
			return nil, out, nil
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name: "memory_search",
			Description: "Search the team memory (decisions, gotchas, rules, facts, module notes, sessions, PR summaries) by words and by meaning. " +
				"Results you cannot see never appear. Items flagged as needing review carry a warning.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in memSearchIn) (*mcp.CallToolResult, memSearchOut, error) {
			q := memory.Query{Text: in.Query, Kinds: in.Kinds, Project: in.Project, Limit: in.Limit}
			if in.Since != "" {
				t, err := time.Parse("2006-01-02", in.Since)
				if err != nil {
					return nil, memSearchOut{}, errors.New("since must be a date like 2026-12-01")
				}
				q.Since = t
			}
			if in.Drafts {
				q.Statuses = []string{memory.StatusActive, memory.StatusNeedsReview, memory.StatusDraft}
			}
			if in.Personal {
				q.Layer = memory.LayerWorking
			}
			hits, err := mem.Search(ctx, p, q)
			if err != nil {
				return nil, memSearchOut{}, memError(err)
			}
			if hits == nil {
				hits = []memory.Hit{}
			}
			return nil, memSearchOut{Results: hits}, nil
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "memory_read",
			Description: "Read a memory item in full, with its provenance, version history and links.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in memReadIn) (*mcp.CallToolResult, memory.Detail, error) {
			d, err := mem.Get(ctx, p, in.ID)
			return nil, d, memError(err)
		})

		mcp.AddTool(srv, &mcp.Tool{
			Name:        "working_note_read",
			Description: "Read your working notes: one per day and project, private to you.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in noteReadIn) (*mcp.CallToolResult, notesOut, error) {
			pr := project(in.Project)
			if in.Project == "all" {
				pr = ""
			}
			days := in.Days
			if days <= 0 {
				days = 2
			}
			notes, err := mem.WorkingNotes(ctx, p, pr, days)
			if err != nil {
				return nil, notesOut{}, memError(err)
			}
			if notes == nil {
				notes = []memory.Item{}
			}
			return nil, notesOut{Notes: notes}, nil
		})
	}

	if !p.HasScope(identity.ScopeMemoryWrite) {
		return
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "working_note_append",
		Description: "Add a short entry to today's working note (private to you): progress, findings, next steps. " +
			"Use it often; what matters is later consolidated into team memory.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in noteAppendIn) (*mcp.CallToolResult, memory.Result, error) {
		res, err := mem.AppendWorking(ctx, p, project(in.Project), in.Text)
		return nil, res, memError(err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "memory_record",
		Description: "Record something the team should remember: a decision (and why), a gotcha, a rule, a fact or a note about a module. " +
			"Give evidence (commit, PR, card, files, URL or a justification): without it the item stays a draft that search does not return. " +
			"Secrets are masked; duplicates are folded into the existing item.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in memRecordIn) (*mcp.CallToolResult, memory.Result, error) {
		client, session := callerOf(req)
		vis := ""
		if in.Private {
			vis = memory.VisibilityPrivate
		}
		res, err := mem.Record(ctx, p, memory.Input{
			Kind: in.Kind, Project: project(in.Project), Team: in.Team, Visibility: vis, Title: in.Title, Body: in.Body, Confidence: in.Confidence,
			Provenance: memory.Provenance{Client: client, SessionID: session, CommitSHA: in.CommitSHA, PRURL: in.PRURL, CardID: in.CardID,
				SourceURL: in.SourceURL, Files: in.Files, Evidence: in.Evidence},
		})
		if err != nil {
			return nil, res, memError(err)
		}
		if in.Supersedes != "" && res.Outcome != memory.Duplicate {
			if err := mem.Link(ctx, p, res.Item.ID, "supersedes", memory.NodeMemory, in.Supersedes); err != nil {
				res.Notes = append(res.Notes, "recorded, but could not supersede "+in.Supersedes+": "+memError(err).Error())
			}
		}
		record("memory.record", res.Item.ID, map[string]any{"kind": in.Kind, "outcome": res.Outcome, "status": res.Item.Status, "project": res.Item.Project})
		return nil, res, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "memory_update",
		Description: "Rewrite a memory item you wrote (or curate): the old text stays in its history.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in memUpdateIn) (*mcp.CallToolResult, memory.Result, error) {
		res, err := mem.Update(ctx, p, in.ID, in.Title, in.Body, in.Reason)
		if err == nil {
			record("memory.update", in.ID, map[string]any{"version": res.Item.Version, "reason": in.Reason})
		}
		return nil, res, memError(err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "memory_feedback",
		Description: "Say whether a memory item helped: useful counts towards its ranking; wrong or outdated (with a comment) " +
			"sends it to review. Give feedback on the items you cite.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in memFeedbackIn) (*mcp.CallToolResult, memory.Item, error) {
		it, err := mem.Feedback(ctx, p, in.ID, in.Signal, in.Comment, in.Query)
		if err == nil && in.Signal != memory.SignalUseful {
			record("memory.flag", in.ID, map[string]any{"signal": in.Signal})
		}
		return nil, it, memError(err)
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "memory_curate",
		Description: "For maintainers of the item's project or team and org admins: approve a draft (active), send an item to review, " +
			"or archive it. Authors may archive their own items.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in memCurateIn) (*mcp.CallToolResult, memory.Item, error) {
		it, err := mem.SetStatus(ctx, p, in.ID, in.Status, in.Reason)
		if err == nil {
			record("memory.status", in.ID, map[string]any{"status": in.Status, "reason": in.Reason})
		}
		return nil, it, memError(err)
	})
}

// callerOf names the client and the MCP session of a call, for provenance.
func callerOf(req *mcp.CallToolRequest) (client, session string) {
	if req == nil {
		return "", ""
	}
	if ci := req.ClientInfo(); ci != nil {
		client = strings.TrimSpace(ci.Name + " " + ci.Version)
	}
	if req.Session != nil {
		session = req.Session.ID()
	}
	return client, session
}
