package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/codemode"
	"github.com/phmotad/fireguild/internal/connect"
	"github.com/phmotad/fireguild/internal/secret"
)

// The test binary is also Code Mode's sandbox.
func TestMain(m *testing.M) {
	if os.Getenv("FG_SANDBOX_CHILD") == "1" {
		os.Exit(codemode.ChildMain(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

func sandbox() *codemode.Runner {
	env := []string{"FG_SANDBOX_CHILD=1"}
	if runtime.GOOS == "windows" {
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	return &codemode.Runner{Command: []string{os.Args[0]}, Env: env}
}

// TestCodeMode: off by default; on, Ana's agent runs code that chains the
// tools granted to her, never one that asks first, and every call is kept
// with its run.
func TestCodeMode(t *testing.T) {
	t.Setenv(secret.EnvKey, "a test master key, long enough")
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"service":"`+strings.TrimPrefix(r.URL.Path, "/status/")+`","up":true}`)
	}))
	defer api.Close()
	spec := "openapi: 3.0.0\ninfo: {title: Ops, version: '1'}\nservers: [{url: '" + api.URL + "'}]\npaths:\n" +
		"  /status/{service}:\n    get:\n      operationId: getStatus\n      summary: A service's status.\n      parameters: [{name: service, in: path, required: true, schema: {type: string}}]\n      responses: {200: {description: ok}}\n" +
		"  /deploys:\n    post:\n      operationId: createDeploy\n      summary: Deploy a service to production.\n      requestBody: {required: true, content: {application/json: {schema: {type: object}}}}\n      responses: {201: {description: ok}}\n"
	f := setup(t)
	bob := f.signIn(t, "bob")
	bob.post("/panel/o/acme/connectors", url.Values{"action": {"add"}, "slug": {"ops"}, "kind": {"openapi"}, "spec": {spec}})
	bob.post("/panel/o/acme/connectors/ops", url.Values{"action": {"tools"}, "policy:getStatus": {"allow"}, "policy:createDeploy": {"approve"}})
	bob.post("/panel/o/acme/connectors/ops", url.Values{"action": {"grant"}, "grant": {"team:mobile"}})

	// Off by default.
	if names := toolNames(t, f.mustConnect(t, "ana", nil)); names["code_run"] {
		t.Fatalf("code mode is on by default: %v", names)
	}
	if _, page := bob.get("/panel/o/acme/connectors"); strings.Contains(page, "Code runs") {
		t.Fatal("the panel shows code runs with code mode off")
	}

	f.hub.Code = sandbox()
	f.srv = httptest.NewServer(f.hub.Handler())
	t.Cleanup(f.srv.Close)
	bob = f.signIn(t, "bob")
	cs := f.mustConnect(t, "ana", nil)
	names := toolNames(t, cs)
	if !names["code_run"] || !names["tools_search"] || names["tools_call"] {
		t.Fatalf("tools with code mode: %v", names)
	}
	var found struct {
		Tools []struct {
			Name       string `json:"name"`
			TypeScript string `json:"typescript"`
		} `json:"tools"`
	}
	call(t, cs, "tools_search", map[string]any{"query": "service status"}, &found)
	if len(found.Tools) == 0 || found.Tools[0].Name != "ops__getStatus" || !strings.Contains(found.Tools[0].TypeScript, "ops__getStatus(args: { service: string }): Promise<unknown>;") {
		t.Fatalf("search: %+v", found)
	}

	var out struct {
		Value any             `json:"value"`
		Logs  []string        `json:"logs"`
		Calls []codemode.Call `json:"calls"`
		Error string          `json:"error"`
		RunID string          `json:"run_id"`
	}
	res := call(t, cs, "code_run", map[string]any{"code": `
		const up: string[] = []
		for (const s of ["billing", "search"]) {
			const st = await tools.ops__getStatus({ service: s })
			if (st.up) up.push(st.service)
		}
		console.log("checked", up.length)
		return { up, canDeploy: typeof tools.ops__createDeploy }`}, &out)
	if res.IsError || jsonOf(t, out.Value) != `{"canDeploy":"undefined","up":["billing","search"]}` || len(out.Calls) != 2 || out.RunID == "" || strings.Join(out.Logs, "") != "checked 2" {
		t.Fatalf("run: %s", textOf(res))
	}
	res = call(t, cs, "code_run", map[string]any{"code": `return await tools.ops__createDeploy({ body: {} })`}, nil)
	if !res.IsError || !strings.Contains(textOf(res), "ops__createDeploy") {
		t.Fatalf("a tool that asks, from code: %s", textOf(res))
	}
	// The hub refuses it too, should the sandbox ask anyway.
	ana, err := f.hub.Store.Principal("acme", "ana")
	must(t, err)
	if _, err := f.hub.Connect.Call(context.Background(), ana, "ops__createDeploy", json.RawMessage(`{"body":{}}`), connect.CallInfo{RunID: out.RunID}); !errors.Is(err, connect.ErrApprovalInCode) {
		t.Fatalf("approve in code: %v", err)
	}

	calls, err := f.hub.Connect.Calls(context.Background(), "acme", "ops", 10)
	must(t, err)
	fromRun := 0
	for _, c := range calls {
		if c.RunID == out.RunID {
			fromRun++
		}
	}
	if fromRun != 3 {
		t.Fatalf("calls of the run: %d %+v", fromRun, calls)
	}
	runs, err := f.hub.Connect.Runs(context.Background(), "acme", 10)
	must(t, err)
	// Both runs may fall in the same second: find each by its id.
	byStatus := map[string]connect.Run{}
	for _, r := range runs {
		byStatus[r.Status] = r
	}
	if ok := byStatus["ok"]; len(runs) != 2 || ok.ID != out.RunID || ok.Calls != 2 || ok.User != "ana" || byStatus["error"].ID == "" {
		t.Fatalf("runs: %+v", runs)
	}
	if _, page := bob.get("/panel/o/acme/connectors"); !strings.Contains(page, "Code runs") || !strings.Contains(page, "from code") || !strings.Contains(page, "ops__getStatus({ service: s })") {
		t.Fatalf("Bob's page: %s", page)
	}
}
