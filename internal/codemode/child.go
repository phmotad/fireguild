package codemode

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
)

// The protocol between the hub and the sandbox: one JSON object per line.
// The hub sends a request; the sandbox sends calls, the hub answers each;
// the sandbox ends with done.

type request struct {
	Code   string   `json:"code"`
	Tools  []string `json:"tools"`
	Limits Limits   `json:"limits"`
}

type callMsg struct {
	ID   int             `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type answer struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type done struct {
	Value json.RawMessage `json:"value,omitempty"`
	Logs  []string        `json:"logs,omitempty"`
	Error string          `json:"error,omitempty"`
}

type outMsg struct {
	Call *callMsg `json:"call,omitempty"`
	Done *done    `json:"done,omitempty"`
}

// Transform turns the agent's TypeScript or JavaScript into the script the
// sandbox runs: the code is the body of an async function, so it may await
// and return.
func Transform(code string) (string, error) {
	res := api.Transform("async function __fireguild_main() {\n"+code+"\n}", api.TransformOptions{
		Loader: api.LoaderTS, Target: api.ES2017, Sourcefile: "code.ts",
	})
	if len(res.Errors) > 0 {
		var msgs []string
		for _, m := range res.Errors {
			line := ""
			if m.Location != nil {
				line = fmt.Sprintf("line %d: ", m.Location.Line-1)
			}
			msgs = append(msgs, line+m.Text)
		}
		return "", errors.New(strings.Join(msgs, "; "))
	}
	return string(res.Code) + "\n__fireguild_main()", nil
}

// ChildMain runs one request as the sandbox process: no files, no network,
// no environment are offered to the code, only the tools, which it reaches
// through the hub on stdin and stdout. It returns the process's exit code.
func ChildMain(in io.Reader, out io.Writer) int {
	r := bufio.NewReaderSize(in, 64<<10)
	var mu sync.Mutex
	enc := json.NewEncoder(out)
	send := func(m outMsg) {
		mu.Lock()
		defer mu.Unlock()
		enc.Encode(m)
	}
	finish := func(d done) int {
		send(outMsg{Done: &d})
		return 0
	}
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return 2
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return finish(done{Error: "bad request: " + err.Error()})
	}
	req.Limits = req.Limits.withDefaults()
	mem := int64(req.Limits.MemoryMB) << 20
	debug.SetMemoryLimit(mem)
	go watchMemory(mem, func() {
		send(outMsg{Done: &done{Error: fmt.Sprintf("the code used more than %d MB", req.Limits.MemoryMB)}})
		os.Exit(3)
	})
	// A last resort if the engine cannot be interrupted.
	time.AfterFunc(req.Limits.Timeout()+time.Second, func() {
		send(outMsg{Done: &done{Error: fmt.Sprintf("the code ran longer than %s", req.Limits.Timeout())}})
		os.Exit(4)
	})

	js, err := Transform(req.Code)
	if err != nil {
		return finish(done{Error: "the code does not compile: " + err.Error()})
	}
	vm := goja.New()
	vm.SetMaxCallStackSize(1000)
	time.AfterFunc(req.Limits.Timeout(), func() { vm.Interrupt(fmt.Sprintf("the code ran longer than %s", req.Limits.Timeout())) })

	var logs []string
	logged := 0
	console := vm.NewObject()
	for _, level := range []string{"log", "info", "warn", "error", "debug"} {
		prefix := ""
		if level == "warn" || level == "error" {
			prefix = level + ": "
		}
		console.Set(level, func(c goja.FunctionCall) goja.Value {
			parts := make([]string, len(c.Arguments))
			for i, a := range c.Arguments {
				parts[i] = show(vm, a)
			}
			s := prefix + strings.Join(parts, " ")
			if logged+len(s) > req.Limits.MaxOutput {
				if logged <= req.Limits.MaxOutput {
					logs = append(logs, "(logs cut: over the output limit)")
					logged = req.Limits.MaxOutput + 1
				}
				return goja.Undefined()
			}
			logged += len(s)
			logs = append(logs, s)
			return goja.Undefined()
		})
	}
	vm.Set("console", console)

	nextID := 0
	tools := vm.NewObject()
	for _, name := range req.Tools {
		tools.Set(name, func(c goja.FunctionCall) goja.Value {
			args := json.RawMessage("{}")
			if a := c.Argument(0); !goja.IsUndefined(a) && !goja.IsNull(a) {
				b, err := json.Marshal(a.Export())
				if err != nil {
					panic(vm.NewTypeError("the arguments of %s must be JSON: %v", name, err))
				}
				args = b
			}
			nextID++
			send(outMsg{Call: &callMsg{ID: nextID, Name: name, Args: args}})
			raw, err := r.ReadBytes('\n')
			if err != nil {
				panic(vm.NewGoError(errors.New("the hub went away")))
			}
			var a answer
			if err := json.Unmarshal(raw, &a); err != nil || a.ID != nextID {
				panic(vm.NewGoError(errors.New("a bad answer from the hub")))
			}
			if a.Error != "" {
				panic(vm.NewGoError(errors.New(name + ": " + a.Error)))
			}
			var v any
			if len(a.Result) > 0 {
				json.Unmarshal(a.Result, &v)
			}
			return vm.ToValue(v)
		})
	}
	tools.Set("list", func(goja.FunctionCall) goja.Value { return vm.ToValue(req.Tools) })
	vm.Set("tools", tools)

	v, err := vm.RunString(js)
	if err != nil {
		return finish(done{Logs: logs, Error: jsError(err)})
	}
	if p, ok := v.Export().(*goja.Promise); ok {
		switch p.State() {
		case goja.PromiseStateRejected:
			return finish(done{Logs: logs, Error: show(vm, p.Result())})
		case goja.PromiseStatePending:
			return finish(done{Logs: logs, Error: "the code is still waiting on something that never finishes: only tools.* calls can be awaited (there is no setTimeout or fetch)"})
		}
		v = p.Result()
	}
	var value json.RawMessage
	if v != nil && !goja.IsUndefined(v) {
		b, err := json.Marshal(v.Export())
		if err != nil {
			return finish(done{Logs: logs, Error: "the returned value is not JSON: " + err.Error()})
		}
		value = b
	}
	if len(value) > req.Limits.MaxOutput {
		return finish(done{Logs: logs, Error: fmt.Sprintf("the returned value has %d KB, more than the %d KB limit: return less, or a summary", len(value)/1024, req.Limits.MaxOutput/1024)})
	}
	return finish(done{Value: value, Logs: logs})
}

// show writes a value as a log line: strings as they are, the rest as JSON.
func show(vm *goja.Runtime, v goja.Value) string {
	if v == nil || goja.IsUndefined(v) {
		return "undefined"
	}
	if s, ok := v.Export().(string); ok {
		return s
	}
	if o, ok := v.(*goja.Object); ok {
		if msg := o.Get("message"); msg != nil && o.Get("stack") != nil {
			return "Error: " + msg.String()
		}
	}
	b, err := json.Marshal(v.Export())
	if err != nil {
		return v.String()
	}
	return string(b)
}

func jsError(err error) string {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return strings.TrimSpace(ex.Error())
	}
	var in *goja.InterruptedError
	if errors.As(err, &in) {
		return fmt.Sprint(in.Value())
	}
	var so *goja.StackOverflowError
	if errors.As(err, &so) {
		return "stack overflow (recursion too deep):" + err.Error()
	}
	return err.Error()
}

// watchMemory ends the process when the heap grows past the limit.
func watchMemory(limit int64, over func()) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	for range time.Tick(20 * time.Millisecond) {
		metrics.Read(sample)
		if sample[0].Value.Kind() == metrics.KindUint64 && int64(sample[0].Value.Uint64()) > limit {
			over()
			return
		}
	}
}
