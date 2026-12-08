package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/phmotad/fireguild/internal/codemode"
	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/identity"
)

// codeRunListed: code_run's description names at most this many tools.
const codeRunListed = 30

type codeOut struct {
	Value      any             `json:"value,omitempty"`
	Logs       []string        `json:"logs,omitempty"`
	Calls      []codemode.Call `json:"calls"`
	Error      string          `json:"error,omitempty"`
	DurationMS int64           `json:"duration_ms"`
	RunID      string          `json:"run_id,omitempty"`
}

// addCodeRun offers code_run: the agent writes TypeScript that calls the
// connector tools in a sandbox, and gets back only what the code returns
// (docs/spec/04, Code Mode).
func (cs *connectorSession) addCodeRun() {
	h, p := cs.h, cs.p
	tools, err := h.Connect.CodeTools(context.Background(), p)
	if err != nil {
		h.Logger.Error("code mode tools unavailable", "org", p.Org, "err", err)
		return
	}
	names := make([]string, 0, len(tools))
	for i, t := range tools {
		if i == codeRunListed {
			names = append(names, fmt.Sprintf("… and %d more (tools_search)", len(tools)-codeRunListed))
			break
		}
		names = append(names, t.FullName())
	}
	lim := h.Code.Limits
	if lim == (codemode.Limits{}) {
		lim = codemode.DefaultLimits
	}
	desc := "Run TypeScript that calls your connector tools, to chain several calls or filter large results before they reach you. " +
		"The code is the body of an async function: `await tools.<connector>__<tool>(args)` returns the tool's result (its structured content, or its text parsed as JSON when it is JSON); " +
		"a tool error throws. `return` a value: it is all you get back, with console.log lines. There is no network, file, timer or module: only `tools`. " +
		"tools_search shows each tool's TypeScript declaration. Tools that ask the person before each call cannot run in code: call them directly. " +
		fmt.Sprintf("Limits: %d s, %d MB, %d tool calls.", lim.Timeout()/time.Second, lim.MemoryMB, lim.MaxCalls)
	if len(names) > 0 {
		desc += " Tools: " + strings.Join(names, ", ") + "."
	}
	schema := json.RawMessage(`{"type":"object","required":["code"],"properties":{"code":{"type":"string","description":"TypeScript or JavaScript: the body of an async function; await tools.<name>(args) and return the result you need"}}}`)
	cs.srv.AddTool(&mcp.Tool{Name: "code_run", Title: "Run code against your tools", Description: desc, InputSchema: schema},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in struct {
				Code string `json:"code"`
			}
			if req.Params != nil && len(req.Params.Arguments) > 0 {
				if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
					return errorResult("code_run takes {\"code\": \"...\"}"), nil
				}
			}
			if strings.TrimSpace(in.Code) == "" {
				return errorResult("code_run needs code"), nil
			}
			return cs.runCode(ctx, req, in.Code), nil
		})
}

func (cs *connectorSession) runCode(ctx context.Context, req *mcp.CallToolRequest, code string) *mcp.CallToolResult {
	h, p := cs.h, cs.p
	tools, err := h.Connect.CodeTools(ctx, p)
	if err != nil {
		return errorResult(err.Error())
	}
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.FullName()
	}
	client := callerClient(req)
	id, err := h.Connect.StartRun(ctx, p, client, code)
	if err != nil {
		h.Logger.Error("code run not recorded", "org", p.Org, "err", err)
		return errorResult("the hub could not start the run")
	}
	start := time.Now()
	res, err := h.Code.Run(ctx, code, names, func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		return callForCode(ctx, h, p, name, args, connect.CallInfo{Client: client, RunID: id})
	})
	if err != nil {
		res.Error = err.Error()
		if !errors.Is(err, codemode.ErrBusy) {
			h.Logger.Error("code run failed", "org", p.Org, "run", id, "err", err)
			res.Error = "the sandbox could not run: " + err.Error()
		}
	}
	if e := h.Connect.FinishRun(ctx, p.Org, id, res.Error, len(res.Calls), time.Since(start)); e != nil {
		h.Logger.Error("code run not recorded", "org", p.Org, "run", id, "err", e)
	}
	out := codeOut{Logs: res.Logs, Calls: res.Calls, Error: res.Error, DurationMS: res.DurationMS, RunID: id}
	if len(res.Value) > 0 {
		json.Unmarshal(res.Value, &out.Value)
	}
	b, _ := json.Marshal(out)
	return &mcp.CallToolResult{IsError: out.Error != "", Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}, StructuredContent: out}
}

// callForCode calls a tool for code and turns its result into the value
// the code gets.
func callForCode(ctx context.Context, h *Hub, p identity.Principal, name string, args json.RawMessage, info connect.CallInfo) (json.RawMessage, error) {
	res, err := h.Connect.Call(ctx, p, name, args, info)
	switch {
	case errors.Is(err, connect.ErrDenied):
		return nil, errors.New("not available to you")
	case err != nil:
		return nil, err
	}
	var texts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			texts = append(texts, t.Text)
		}
	}
	text := strings.Join(texts, "\n")
	if res.IsError {
		if text == "" {
			text = "the tool failed"
		}
		return nil, errors.New(text)
	}
	if res.StructuredContent != nil {
		return json.Marshal(res.StructuredContent)
	}
	if json.Valid([]byte(text)) && strings.TrimSpace(text) != "" {
		return json.RawMessage(text), nil
	}
	return json.Marshal(text)
}
