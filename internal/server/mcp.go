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

const instructions = `FireGuild serves your organization's shared skills.
Before starting a task, call skills_search (or skills_list) to find a skill that covers it, then skills_read its SKILL.md and follow it.
When you solve something your team will repeat, propose a skill with skills_propose. Proposals in your own layer (user:<you>) may be published right away; team and org proposals wait for review.`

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
	Layer  string `json:"layer,omitempty" jsonschema:"only skills from this layer: org, team:<slug> or user:<id>"`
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
	Layer  string        `json:"layer" jsonschema:"org, team:<slug> or user:<your id>"`
	Files  []proposeFile `json:"files" jsonschema:"every file of the skill, including SKILL.md with name and description in its frontmatter; replaces the whole skill"`
	Reason string        `json:"reason,omitempty" jsonschema:"why this skill is needed or what changed"`
}

type proposalsIn struct {
	Status string `json:"status,omitempty" jsonschema:"pending, published or rejected; default pending"`
}

type proposalsOut struct {
	Proposals []*proposals.Proposal `json:"proposals"`
}

func (h *Hub) newMCPServer(org *Org, p identity.Principal) *mcp.Server {
	viewer := skills.Viewer{UserID: p.UserID, Teams: p.Teams}
	cat := org.Catalog
	srv := mcp.NewServer(&mcp.Implementation{Name: "fireguild", Version: Version}, &mcp.ServerOptions{Instructions: instructions})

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
		Description: "List the skills that apply to you (your effective set after org, team and personal layers are resolved).",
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

	mcp.AddTool(srv, &mcp.Tool{
		Name: "skills_propose",
		Description: "Propose a new skill or a new version of one. The files replace the whole skill. " +
			"Low-risk changes in your own layer may be published at once; team and org changes, scripts and allowed-tools wait for review.",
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
		reviewer := proposals.Approver{ID: p.UserID, Admin: p.Role == identity.RoleOrgOwner, Owns: p.Owns}
		out := proposalsOut{Proposals: []*proposals.Proposal{}}
		for _, prop := range all {
			if prop.Author == p.UserID || reviewer.CanDecide(prop) {
				out.Proposals = append(out.Proposals, prop)
			}
		}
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
	return srv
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
