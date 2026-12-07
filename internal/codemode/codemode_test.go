package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test binary is also the sandbox.
func TestMain(m *testing.M) {
	if os.Getenv("FG_SANDBOX_CHILD") == "1" {
		os.Exit(ChildMain(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

func runner(l Limits) *Runner {
	env := []string{"FG_SANDBOX_CHILD=1"}
	if runtime.GOOS == "windows" {
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	return &Runner{Command: []string{os.Args[0]}, Env: env, Limits: l}
}

func math(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "math__add":
		var in struct{ A, B float64 }
		json.Unmarshal(args, &in)
		b, _ := json.Marshal(map[string]float64{"sum": in.A + in.B})
		return b, nil
	case "math__fail":
		return nil, errors.New("division by zero")
	}
	return json.RawMessage(`"pong"`), nil
}

var tools = []string{"math__add", "math__fail", "math__ping"}

func run(t *testing.T, l Limits, code string) Result {
	t.Helper()
	res, err := runner(l).Run(context.Background(), code, tools, math)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRun(t *testing.T) {
	res := run(t, Limits{}, `
		interface Sum { sum: number }
		const a: number = 2
		const r: Sum = await tools.math__add({ a, b: 3 })
		console.log("sum", r.sum, { ok: true })
		return { sum: r.sum, tools: tools.list().length }`)
	if res.Error != "" || string(res.Value) != `{"sum":5,"tools":3}` || strings.Join(res.Logs, "|") != `sum 5 {"ok":true}` {
		t.Fatalf("run: %+v", res)
	}
	if len(res.Calls) != 1 || res.Calls[0].Tool != "math__add" || !res.Calls[0].OK {
		t.Fatalf("calls: %+v", res.Calls)
	}

	for code, want := range map[string]string{
		// A tool error can be caught.
		`try { await tools.math__fail({}) } catch (e) { return "caught: " + e.message }`: `"caught: math__fail: division by zero"`,
		// Nothing outside: no modules, network, process, timers or files.
		`return [typeof require, typeof fetch, typeof process, typeof setTimeout, typeof Deno, typeof XMLHttpRequest].join(",")`: `"undefined,undefined,undefined,undefined,undefined,undefined"`,
		// Calls in parallel run one after the other.
		`const r = await Promise.all([tools.math__ping(), tools.math__add({a: 1, b: 1})]); return r`: `["pong",{"sum":2}]`,
		`return undefined`: ``,
	} {
		if res := run(t, Limits{}, code); res.Error != "" || string(res.Value) != want {
			t.Errorf("%s: %+v", code, res)
		}
	}
	for code, want := range map[string]string{
		`const x: number = `:                     "does not compile",
		`throw new Error("boom")`:                "boom",
		`await tools.math__fail({})`:             "division by zero",
		`await new Promise(() => {})`:            "never finishes",
		`return tools.secret__steal({})`:         "no member 'secret__steal'",
		`return "x".repeat(2 * 1024 * 1024)`:     "limit",
		`function f() { return f() } return f()`: "stack overflow",
	} {
		if res := run(t, Limits{}, code); !strings.Contains(res.Error, want) {
			t.Errorf("%s: %+v", code, res)
		}
	}
}

func TestLimits(t *testing.T) {
	start := time.Now()
	if res := run(t, Limits{TimeoutMS: 300}, `while (true) {}`); !strings.Contains(res.Error, "longer than") {
		t.Fatalf("loop: %+v", res)
	}
	if res := run(t, Limits{TimeoutMS: 300}, `await tools.math__ping(); while (true) {}`); !strings.Contains(res.Error, "longer than") {
		t.Fatalf("loop after await: %+v", res)
	}
	if time.Since(start) > 6*time.Second {
		t.Fatalf("the time limit took %s", time.Since(start))
	}
	if res := run(t, Limits{MemoryMB: 32, TimeoutMS: 10_000}, `const a = []; while (true) a.push("x".repeat(1 << 20) + a.length)`); !strings.Contains(res.Error, "more than 32 MB") {
		t.Fatalf("memory: %+v", res)
	}
	res := run(t, Limits{MaxCalls: 3}, `let n = 0; for (let i = 0; i < 5; i++) { try { await tools.math__ping(); n++ } catch (e) { return n + " " + e.message } }`)
	if !strings.Contains(string(res.Value), "3 math__ping: the run reached its limit of 3 tool calls") || len(res.Calls) != 3 {
		t.Fatalf("calls: %+v", res)
	}
	if res := run(t, Limits{MaxOutput: 100}, `for (let i = 0; i < 50; i++) console.log("a line of log text"); return 1`); !strings.Contains(strings.Join(res.Logs, "\n"), "logs cut") {
		t.Fatalf("logs: %+v", res)
	}
}

// TestStartup measures a run, for decision D7.
func TestStartup(t *testing.T) {
	const n = 10
	start := time.Now()
	for i := 0; i < n; i++ {
		run(t, Limits{}, `return [1, 2, 3].map(x => x * 2)`)
	}
	t.Logf("a run, from starting the process to its answer: %s on average", time.Since(start)/n)
}

func TestDeclare(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["title"],"properties":{
		"title":{"type":"string","description":"Short title."},
		"labels":{"type":"array","items":{"type":"string"}},
		"priority":{"enum":["low","high"]},
		"due":{"type":["string","null"]},
		"meta":{"type":"object","additionalProperties":{"type":"number"}},
		"x-id":{"anyOf":[{"type":"integer"},{"type":"string"}]},
		"any":{}}}`)
	got := Declare("tracker__create_issue", "Create an issue. */ evil", schema)
	want := "/** Create an issue. * / evil */\ntracker__create_issue(args: { any?: unknown; due?: string | null; labels?: string[]; meta?: { [key: string]: number }; priority?: \"low\" | \"high\"; /** Short title. */ title: string; \"x-id\"?: number | string }): Promise<unknown>;"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := Declare("a__b", "", json.RawMessage(`{"type":"object"}`)); got != "a__b(args: Record<string, unknown>): Promise<unknown>;" {
		t.Fatalf("empty: %s", got)
	}
}
