package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"path"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/audit"
	"github.com/phmotad/fireguild/internal/identity"
	"github.com/phmotad/fireguild/internal/proposals"
	"github.com/phmotad/fireguild/internal/skills"
)

const instructions = `FireGuild serves your organization's shared skills and team memory.
Before starting a task, call skills_search (or skills_list) to find a skill that covers it, then skills_read its SKILL.md and follow it.
When you solve something your team will repeat, propose a skill with skills_propose (and skills_remove for one that is no longer right). Proposals in your own layer (user:<you>) may be published right away; team, project and org proposals wait for review.
Call whoami to see your role, teams and the session's project, and projects_list for the projects you can work on.`

// SkillSummary describes a skill in a viewer's effective set.
type SkillSummary struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Layer       string   `json:"layer"`
	URI         string   `json:"uri" jsonschema:"skill:// URI of SKILL.md; pass it to skills_read"`
	Digest      string   `json:"digest"`
	Required    bool     `json:"required,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Files       int      `json:"files"`
	Shadows     []string `json:"shadows,omitempty" jsonschema:"less specific layers this skill overrides"`
	Blocked     []string `json:"blocked,omitempty" jsonschema:"more specific overrides ignored because this skill is required"`
}

type listIn struct {
	Layer  string `json:"layer,omitempty" jsonschema:"only skills from this layer: org, team:<slug>, project:<slug> or user:<id>"`
	Filter string `json:"filter,omitempty" jsonschema:"only skills whose name or description contains this text"`
}

type listOut struct {
	Skills []SkillSummary `json:"skills"`
}

type searchIn struct {
	Query string `json:"query" jsonschema:"what the task is about"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum results, default 5"`
}

type searchHit struct {
	SkillSummary
	Score float64 `json:"score"`
}

type searchOut struct {
	Results []searchHit `json:"results"`
}

type readIn struct {
	URI string `json:"uri" jsonschema:"skill:// URI from skills_list, skills_search or a manifest"`
}

type readOut struct {
	URI      string        `json:"uri"`
	MIMEType string        `json:"mimeType"`
	Digest   string        `json:"digest"`
	Size     int64         `json:"size"`
	Text     string        `json:"text,omitempty"`
	Base64   string        `json:"base64,omitempty" jsonschema:"file content for binary files"`
	Manifest []manifestRow `json:"manifest,omitempty" jsonschema:"all files of the skill, returned with SKILL.md"`
}

type manifestRow struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type proposeFile struct {
	Path    string `json:"path" jsonschema:"path relative to the skill directory, for example SKILL.md or references/guide.md"`
	Content string `json:"content" jsonschema:"UTF-8 file content"`
}

type proposeIn struct {
	Name   string        `json:"name" jsonschema:"skill name: lowercase letters, digits and hyphens; must match the frontmatter name"`
	Layer  string        `json:"layer" jsonschema:"org, team:<slug>, project:<slug> or user:<your id>"`
	Files  []proposeFile `json:"files" jsonschema:"every file of the skill, including SKILL.md with name and description in its frontmatter; replaces the whole skill"`
	Reason string        `json:"reason,omitempty" jsonschema:"why this skill is needed or what changed"`
}

type removeIn struct {
	Name   string `json:"name" jsonschema:"name of the published skill to remove"`
	Layer  string `json:"layer" jsonschema:"the layer it is in: org, team:<slug>, project:<slug> or user:<your id>"`
	Reason string `json:"reason,omitempty" jsonschema:"why the skill is no longer needed"`
}

type proposalsIn struct {
	Status string `json:"status,omitempty" jsonschema:"pending, published or rejected; default pending"`
}

type proposalsOut struct {
	Proposals []*proposals.Proposal `json:"proposals"`
}

type reviewIn struct {
	ID       string `json:"id" jsonschema:"proposal id"`
	Decision string `json:"decision" jsonschema:"approve or reject"`
	Note     string `json:"note,omitempty" jsonschema:"why; recorded with the decision"`
}

type emptyIn struct{}

type projectOut struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Role        string   `json:"role" jsonschema:"your role: reader, contributor or maintainer"`
	Visibility  string   `json:"visibility"`
	Repos       []string `json:"repos"`
	Current     bool     `json:"current,omitempty" jsonschema:"this is the session's project"`
}

type projectsOut struct {
	Projects []projectOut `json:"projects"`
}

// newMCPServer builds the MCP server for one session. Tools are registered
// according to the token's scopes, so a read-only token never sees propose
// or review tools.
func (h *Hub) newMCPServer(org *Org, p identity.Principal, profile string) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "fireguild", Version: Version}, &mcp.ServerOptions{Instructions: instructions + memoryInstructions + cardsInstructions + connectorInstructions})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "whoami",
		Description: "Show who you are in this organization: role, teams, project roles, token scopes and the session's project.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, *mcp.CallToolRequest, emptyIn) (*mcp.CallToolResult, identity.Principal, error) {
		return nil, p, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name: "projects_list",
		Description: "List the projects you can work on, with your role and their repositories. " +
			"To work in one, connect with the Fireguild-Project header (fireguild setup writes it from the git remote).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, *mcp.CallToolRequest, emptyIn) (*mcp.CallToolResult, projectsOut, error) {
		all, err := h.Store.ListProjects(org.Slug)
		if err != nil {
			return nil, projectsOut{}, err
		}
		out := projectsOut{Projects: []projectOut{}}
		for _, pr := range all {
			role := p.ProjectRole(pr.Slug)
			if role == "" {
				continue
			}
			out.Projects = append(out.Projects, projectOut{Slug: pr.Slug, Name: pr.Name, Description: pr.Description,
				Role: role, Visibility: pr.Visibility, Repos: pr.Repos, Current: pr.Slug == p.Project})
		}
		return nil, out, nil
	})

	if p.HasScope(identity.ScopeSkillsRead) {
		h.addReadTools(srv, org, p)
	}
	if p.HasScope(identity.ScopeSkillsPropose) {
		addProposeTool(srv, org, p)
	}
	h.addMemoryTools(srv, org, p)
	h.addCardTools(srv, org, p)
	h.addConnectorTools(srv, p, profile)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "skills_proposals",
		Description: "List your proposals and the ones you are allowed to review.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in proposalsIn) (*mcp.CallToolResult, proposalsOut, error) {
		status := in.Status
		if status == "" {
			status = proposals.StatusPending
		}
		all, err := org.Proposals.List(status)
		if err != nil {
			return nil, proposalsOut{}, err
		}
		out := proposalsOut{Proposals: []*proposals.Proposal{}}
		for _, prop := range all {
			if prop.Author == p.UserID || proposals.CanDecide(p, prop) {
				out.Proposals = append(out.Proposals, prop)
			}
		}
		return nil, out, nil
	})

	if p.HasScope(identity.ScopeSkillsReview) {
		mcp.AddTool(srv, &mcp.Tool{
			Name: "skills_review",
			Description: "Approve or reject a pending skill proposal you are allowed to review, your own included. " +
				"Approving publishes the skill to everyone in its layer.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, in reviewIn) (*mcp.CallToolResult, *proposals.Proposal, error) {
			switch in.Decision {
			case "approve":
				prop, err := org.Proposals.Approve(in.ID, p, in.Note)
				return nil, prop, err
			case "reject":
				prop, err := org.Proposals.Reject(in.ID, p, in.Note)
				return nil, prop, err
			}
			return nil, nil, fmt.Errorf("decision must be approve or reject")
		})
	}
	return srv
}

func (h *Hub) addReadTools(srv *mcp.Server, org *Org, p identity.Principal) {
	viewer := p.Viewer()
	cat := org.Catalog
	summarize := func(r skills.Resolved) SkillSummary {
		md, _ := r.File(skills.SkillFile)
		return SkillSummary{
			Name: r.Name, Description: r.Front.Description, Layer: r.Layer.String(),
			URI: cat.URI(r.Skill, skills.SkillFile), Digest: md.Digest,
			Required: r.Front.Required, Owner: r.Front.Owner, Tags: r.Front.Tags,
			Files: len(r.Files), Shadows: r.Shadows, Blocked: r.Blocked,
		}
	}

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "skills_list",
		Description: "List the skills that apply to you (your effective set after org, team, project and personal layers are resolved).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, listOut, error) {
		out := listOut{Skills: []SkillSummary{}}
		filter := strings.ToLower(in.Filter)
		for _, r := range cat.Effective(viewer) {
			if in.Layer != "" && r.Layer.String() != in.Layer {
				continue
			}
			if filter != "" && !strings.Contains(strings.ToLower(r.Name+" "+r.Front.Description), filter) {
				continue
			}
			out.Skills = append(out.Skills, summarize(r))
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "skills_search",
		Description: "Find the skills most relevant to a task (BM25 over name, description, tags and body).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, searchOut, error) {
		limit := in.Limit
		if limit <= 0 || limit > 50 {
			limit = 5
		}
		out := searchOut{Results: []searchHit{}}
		for _, hit := range cat.Search(viewer, in.Query, limit) {
			out.Results = append(out.Results, searchHit{SkillSummary: summarize(hit.Resolved), Score: hit.Score})
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "skills_read",
		Description: "Read a skill file by its skill:// URI. Reading SKILL.md also returns the manifest of the skill's other files.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, readOut, error) {
		s, rel, err := cat.Lookup(viewer, in.URI)
		if err != nil {
			return nil, readOut{}, err
		}
		b, f, err := s.ReadFile(rel)
		if err != nil {
			return nil, readOut{}, err
		}
		out := readOut{URI: in.URI, MIMEType: mimeOf(rel), Digest: f.Digest, Size: f.Size}
		if skills.IsText(b) {
			out.Text = string(b)
		} else {
			out.Base64 = base64.StdEncoding.EncodeToString(b)
		}
		if rel == skills.SkillFile {
			for _, mf := range s.Files {
				out.Manifest = append(out.Manifest, manifestRow{URI: cat.URI(s, mf.Path), Digest: mf.Digest, Size: mf.Size})
			}
		}
		h.Audit.Record(audit.Event{Org: org.Slug, Actor: p.UserID, Action: "skill.read", Target: in.URI})
		return nil, out, nil
	})

	// Effective skill files are also exposed as MCP resources, so clients
	// that browse resources (and the Skills extension, which builds on them)
	// see the same set. The list is taken when the session starts; reads are live.
	for _, r := range cat.Effective(viewer) {
		for _, f := range r.Files {
			uri := cat.URI(r.Skill, f.Path)
			srv.AddResource(&mcp.Resource{
				URI: uri, Name: r.Name + "/" + f.Path, MIMEType: mimeOf(f.Path), Size: f.Size,
				Description: r.Front.Description,
				Meta:        mcp.Meta{"fireguild/digest": f.Digest, "fireguild/layer": r.Layer.String()},
			}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				s, rel, err := cat.Lookup(viewer, req.Params.URI)
				if err != nil {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				b, _, err := s.ReadFile(rel)
				if err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						return nil, mcp.ResourceNotFoundError(req.Params.URI)
					}
					return nil, err
				}
				c := &mcp.ResourceContents{URI: req.Params.URI, MIMEType: mimeOf(rel)}
				if skills.IsText(b) {
					c.Text = string(b)
				} else {
					c.Blob = b
				}
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{c}}, nil
			})
		}
	}
}

func addProposeTool(srv *mcp.Server, org *Org, p identity.Principal) {
	mcp.AddTool(srv, &mcp.Tool{
		Name: "skills_propose",
		Description: "Propose a new skill or a new version of one. The files replace the whole skill. " +
			"Low-risk changes in your own layer may be published at once; team, project and org changes, scripts and allowed-tools wait for review.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in proposeIn) (*mcp.CallToolResult, *proposals.Proposal, error) {
		files := map[string][]byte{}
		for _, f := range in.Files {
			if _, dup := files[f.Path]; dup {
				return nil, nil, fmt.Errorf("file %s is listed twice", f.Path)
			}
			files[f.Path] = []byte(f.Content)
		}
		prop, err := org.Proposals.Propose(p, in.Layer, in.Name, files, in.Reason)
		if err != nil {
			return nil, nil, err
		}
		return nil, prop, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "skills_remove",
		Description: "Propose removing a published skill from a layer. It is reviewed like skills_propose: " +
			"a skill in your own layer may go at once; team, project and org skills wait for review. The result is the proposal, with remove set.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in removeIn) (*mcp.CallToolResult, *proposals.Proposal, error) {
		prop, err := org.Proposals.ProposeRemoval(p, in.Layer, in.Name, in.Reason)
		if err != nil {
			return nil, nil, err
		}
		return nil, prop, nil
	})
}

func mimeOf(rel string) string {
	switch ext := strings.ToLower(path.Ext(rel)); ext {
	case ".md", ".markdown":
		return "text/markdown"
	case "":
		return "text/plain"
	default:
		if t := mime.TypeByExtension(ext); t != "" {
			return t
		}
		return "application/octet-stream"
	}
}
