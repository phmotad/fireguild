package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/codemode"
	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/identity"
)

// HeaderProfile chooses the tool profile a session lists up front.
const HeaderProfile = "Fireguild-Profile"

// maxListed: without a profile, a session lists every granted tool up to
// this many; past it, the tools are reached through tools_search.
const maxListed = 40

const connectorInstructions = `
Tools named <connector>__<tool> come from other systems your organization connected (trackers, monitoring, docs). The hub calls them for you with the credential the organization set up, and records each call. Some tools ask the person before each call: approve in the client when asked, or at the link the tool returns, then call again with the same arguments. When a tool you need is not listed, use tools_search, then call it directly or through tools_call.`

// connectorSession is one MCP session's view of the connector tools: the
// ones listed, and those added after a search.
type connectorSession struct {
	h   *Hub
	srv *mcp.Server
	p   identity.Principal

	mu    sync.Mutex
	added map[string]bool
}

// addConnectorTools offers the tools of the connectors granted to the
// principal in this session: those of the profile, or all of them when
// there are few. Grants, approvals and policies are checked again on every
// call; a tool granted after the session started is found by tools_search.
func (h *Hub) addConnectorTools(srv *mcp.Server, p identity.Principal, profile string) {
	if h.Connect == nil || !p.HasScope(identity.ScopeConnectors) {
		return
	}
	ctx := context.Background()
	tools, err := h.Connect.Usable(ctx, p)
	if err != nil {
		h.Logger.Error("connector tools unavailable", "org", p.Org, "err", err)
		return
	}
	cs := &connectorSession{h: h, srv: srv, p: p, added: map[string]bool{}}
	var pick func(connect.Tool) bool
	switch {
	case profile != "":
		pr, err := h.Connect.GetProfile(ctx, p.Org, profile)
		if err != nil {
			h.Logger.Warn("unknown tool profile", "org", p.Org, "profile", profile, "err", err)
		}
		pick = func(t connect.Tool) bool { return pr.Matches(t.FullName()) }
	case len(tools) > maxListed:
		pick = func(connect.Tool) bool { return false }
	default:
		pick = func(connect.Tool) bool { return true }
	}
	hidden := 0
	for _, t := range tools {
		if pick(t) {
			cs.add(t)
		} else {
			hidden++
		}
	}
	if h.Code != nil {
		cs.addCodeRun()
	}
	if hidden == 0 && profile == "" && h.Code == nil {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name: "tools_search",
		Description: "Find tools of your organization's connectors that are not in your list. Describe what you want to do " +
			"(\"create a ticket\", \"read error logs\"). Each tool found is added to your list, with its input schema; call it directly or through tools_call.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in toolSearchIn) (*mcp.CallToolResult, toolSearchOut, error) {
		found, err := h.Connect.Search(ctx, p, in.Query, in.Limit)
		if err != nil {
			return nil, toolSearchOut{}, err
		}
		out := toolSearchOut{Tools: []foundTool{}}
		for _, t := range found {
			cs.add(t)
			f := foundTool{Name: t.FullName(), Title: t.Title, Description: t.Description, InputSchema: t.InputSchema,
				ReadOnly: t.ReadOnly(), AsksApproval: t.Policy == connect.PolicyApprove}
			if h.Code != nil && !f.AsksApproval {
				f.TypeScript = codemode.Declare(f.Name, t.Description, t.InputSchema)
			}
			out.Tools = append(out.Tools, f)
		}
		return nil, out, nil
	})
	if hidden == 0 && profile == "" {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "tools_call",
		Description: "Call a connector tool by name (connector__tool), as found by tools_search, with its arguments. Use it when your client does not refresh its tool list.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in callIn) (*mcp.CallToolResult, any, error) {
		return cs.call(ctx, req, in.Name, in.Arguments), nil, nil
	})
}

type toolSearchIn struct {
	Query string `json:"query" jsonschema:"what you want to do, in a few words"`
	Limit int    `json:"limit,omitempty" jsonschema:"at most this many tools (default 8, up to 20)"`
}

type foundTool struct {
	Name         string `json:"name"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
	InputSchema  any    `json:"input_schema"`
	ReadOnly     bool   `json:"read_only,omitempty"`
	AsksApproval bool   `json:"asks_approval,omitempty"`
	// TypeScript declares the tool as a member of code_run's tools object.
	TypeScript string `json:"typescript,omitempty"`
}

type toolSearchOut struct {
	Tools []foundTool `json:"tools"`
}

type callIn struct {
	Name      string         `json:"name" jsonschema:"the tool, connector__tool"`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"the tool's arguments"`
}

// add lists a connector tool in the session, once.
func (cs *connectorSession) add(t connect.Tool) {
	name := t.FullName()
	cs.mu.Lock()
	if cs.added[name] {
		cs.mu.Unlock()
		return
	}
	cs.added[name] = true
	cs.mu.Unlock()
	tool := &mcp.Tool{Name: name, Title: t.Title, Description: t.Description, InputSchema: t.InputSchema}
	if len(t.Annotations) > 0 {
		var a mcp.ToolAnnotations
		if json.Unmarshal(t.Annotations, &a) == nil {
			tool.Annotations = &a
		}
	}
	cs.srv.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args json.RawMessage
		if req.Params != nil {
			args = req.Params.Arguments
		}
		return cs.call(ctx, req, name, args), nil
	})
}

// call runs a connector tool. For a tool that asks, the person is asked in
// their client when it can; otherwise the hub keeps the call for them to
// approve in the panel.
func (cs *connectorSession) call(ctx context.Context, req *mcp.CallToolRequest, name string, args any) *mcp.CallToolResult {
	raw, ok := args.(json.RawMessage)
	if !ok {
		if m, isMap := args.(map[string]any); isMap && m != nil {
			raw, _ = json.Marshal(m)
		}
	}
	info := connect.CallInfo{Client: callerClient(req)}
	t, err := cs.h.Connect.Lookup(ctx, cs.p, name)
	if err == nil && t.Policy == connect.PolicyApprove && canElicit(req) {
		if answer, ok := ask(ctx, req, name, raw); ok {
			info.Approval = answer
		}
	}
	res, err := cs.h.Connect.Call(ctx, cs.p, name, raw, info)
	switch {
	case errors.Is(err, connect.ErrDenied):
		return errorResult(fmt.Sprintf("%s is not available to you: it does not exist, or its connector, approval or your grant changed.", name))
	case errors.Is(err, connect.ErrDeclined):
		return errorResult("The person declined this call of " + name + ". Do not retry it unless they ask.")
	case err != nil:
		return errorResult(err.Error())
	}
	return res
}

func canElicit(req *mcp.CallToolRequest) bool {
	if req == nil || req.Session == nil {
		return false
	}
	ip := req.Session.InitializeParams()
	return ip != nil && ip.Capabilities != nil && ip.Capabilities.Elicitation != nil
}

// ask asks the person whether the call may run. ok is false when the
// client could not ask: the panel takes over.
func ask(ctx context.Context, req *mcp.CallToolRequest, name string, args json.RawMessage) (answer string, ok bool) {
	shown := string(args)
	if shown == "" || shown == "null" {
		shown = "{}"
	}
	if len(shown) > 2000 {
		shown = shown[:2000] + " …"
	}
	res, err := req.Session.Elicit(ctx, &mcp.ElicitParams{
		Message:         fmt.Sprintf("Your agent wants to call %s with these arguments:\n%s\nAllow this call, once?", name, shown),
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	})
	if err != nil {
		return "", false
	}
	if res.Action == "accept" {
		return "elicitation", true
	}
	return "declined", true
}

func callerClient(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return ""
	}
	if ip := req.Session.InitializeParams(); ip != nil && ip.ClientInfo != nil {
		return ip.ClientInfo.Name
	}
	return ""
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}
