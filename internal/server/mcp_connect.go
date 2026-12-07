package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/identity"
)

const connectorInstructions = `
Tools named <connector>__<tool> come from other systems your organization connected (trackers, monitoring, docs). The hub calls them for you with the credential the organization set up, and records each call.`

// addConnectorTools offers the tools of the connectors granted to the
// principal in this session. Grants and approvals are checked again on
// every call; a tool granted after the session started appears in the next
// one.
func (h *Hub) addConnectorTools(srv *mcp.Server, p identity.Principal) {
	if h.Connect == nil || !p.HasScope(identity.ScopeConnectors) {
		return
	}
	tools, err := h.Connect.Usable(context.Background(), p)
	if err != nil {
		h.Logger.Error("connector tools unavailable", "org", p.Org, "err", err)
		return
	}
	for _, t := range tools {
		tool := &mcp.Tool{Name: t.FullName(), Title: t.Title, Description: t.Description, InputSchema: t.InputSchema}
		if len(t.Annotations) > 0 {
			var a mcp.ToolAnnotations
			if json.Unmarshal(t.Annotations, &a) == nil {
				tool.Annotations = &a
			}
		}
		name := t.FullName()
		srv.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args json.RawMessage
			if req.Params != nil {
				args = req.Params.Arguments
			}
			res, err := h.Connect.Call(ctx, p, name, args, connect.CallInfo{Client: callerClient(req)})
			if errors.Is(err, connect.ErrDenied) {
				return errorResult(fmt.Sprintf("%s is no longer available to you: its connector, approval or your grant changed.", name)), nil
			}
			if err != nil {
				return errorResult(err.Error()), nil
			}
			return res, nil
		})
	}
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
