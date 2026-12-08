// Package codemode runs code an agent writes against the tools granted to
// it (docs/spec/04, Code Mode). The code runs in a separate process, the
// hub's own binary started as "fireguild sandbox": a JavaScript engine
// written in Go (goja) that offers the code no files, network, environment
// or clock-driven callbacks. Its only way out is a call to a tool, which
// goes back to the hub and through the same grants, policy and record as
// any call (decision D7, docs/spec/10).
package codemode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/phmotad/fireguild/internal/metrics"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Limits bound one run.
type Limits struct {
	TimeoutMS int `json:"timeout_ms" yaml:"timeout_ms"`
	MemoryMB  int `json:"memory_mb" yaml:"memory_mb"`
	MaxCalls  int `json:"max_calls" yaml:"max_calls"`
	MaxOutput int `json:"max_output" yaml:"max_output"` // bytes of value and logs
}

// Default limits (docs/spec/04).
var DefaultLimits = Limits{TimeoutMS: 30_000, MemoryMB: 128, MaxCalls: 100, MaxOutput: 1 << 20}

func (l Limits) withDefaults() Limits {
	if l.TimeoutMS <= 0 {
		l.TimeoutMS = DefaultLimits.TimeoutMS
	}
	if l.MemoryMB <= 0 {
		l.MemoryMB = DefaultLimits.MemoryMB
	}
	if l.MaxCalls <= 0 {
		l.MaxCalls = DefaultLimits.MaxCalls
	}
	if l.MaxOutput <= 0 {
		l.MaxOutput = DefaultLimits.MaxOutput
	}
	return l
}

// Timeout is the run's time limit.
func (l Limits) Timeout() time.Duration { return time.Duration(l.TimeoutMS) * time.Millisecond }

// MaxCode bounds the code of one run.
const MaxCode = 64 << 10

// Runner starts sandbox processes.
type Runner struct {
	// Command starts the sandbox; empty is this binary with "sandbox".
	Command []string
	// Env is the sandbox's environment; nil gives it an empty one.
	Env    []string
	Limits Limits
	// MaxRuns bounds the runs at once; 0 is 8.
	MaxRuns int

	once sync.Once
	sem  chan struct{}
}

// CallFunc calls a tool for the code. A tool error is an error whose text
// the code sees; the result is what the code gets back.
type CallFunc func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error)

// Call is one tool call a run made.
type Call struct {
	Tool       string `json:"tool"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// Result is what a run gives back.
type Result struct {
	Value      json.RawMessage `json:"value,omitempty"`
	Logs       []string        `json:"logs,omitempty"`
	Calls      []Call          `json:"calls"`
	Error      string          `json:"error,omitempty"`
	DurationMS int64           `json:"duration_ms"`
}

// ErrBusy: too many runs at once.
var ErrBusy = errors.New("too many code runs at once; try again shortly")

// Run runs code with the named tools. The sandbox is treated as untrusted:
// the hub checks every call's tool and counts them itself.
func (rn *Runner) Run(ctx context.Context, code string, tools []string, call CallFunc) (Result, error) {
	start := time.Now()
	res, err := rn.run(ctx, code, tools, call)
	result := "ok"
	switch {
	case errors.Is(err, ErrBusy):
		result = "busy"
	case err != nil:
		result = "failed"
	case res.Error != "":
		result = "error"
	}
	runs.Inc(result)
	if result != "busy" {
		runDuration.Observe(time.Since(start).Seconds())
	}
	return res, err
}

// Code Mode metrics (D18): results are ok, error (the code threw or hit a
// limit), failed (the sandbox did not run) and busy.
var (
	runs        = metrics.Default.NewCounter("fireguild_code_runs_total", "Code Mode runs, by result.", "result")
	runDuration = metrics.Default.NewHistogram("fireguild_code_run_duration_seconds", "How long Code Mode runs took.", metrics.DurationBuckets)
)

func (rn *Runner) run(ctx context.Context, code string, tools []string, call CallFunc) (Result, error) {
	start := time.Now()
	lim := rn.Limits.withDefaults()
	res := Result{Calls: []Call{}}
	if len(code) > MaxCode {
		res.Error = fmt.Sprintf("the code has more than %d KB", MaxCode>>10)
		return res, nil
	}
	rn.once.Do(func() {
		n := rn.MaxRuns
		if n <= 0 {
			n = 8
		}
		rn.sem = make(chan struct{}, n)
	})
	select {
	case rn.sem <- struct{}{}:
		defer func() { <-rn.sem }()
	default:
		return res, ErrBusy
	}
	command := rn.Command
	if len(command) == 0 {
		exe, err := os.Executable()
		if err != nil {
			return res, err
		}
		command = []string{exe, "sandbox"}
	}
	dir, err := os.MkdirTemp("", "fireguild-sandbox-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout()+3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Env = rn.Env
	if cmd.Env == nil {
		cmd.Env = []string{}
		if runtime.GOOS == "windows" {
			cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
		}
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitWriter{w: &stderr, n: 16 << 10}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return res, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return res, err
	}
	if err := cmd.Start(); err != nil {
		return res, fmt.Errorf("starting the sandbox: %w", err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	enc := json.NewEncoder(stdin)
	if err := enc.Encode(request{Code: code, Tools: tools, Limits: lim}); err != nil {
		return res, fmt.Errorf("talking to the sandbox: %w", err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 2*lim.MaxOutput+(256<<10))
	for sc.Scan() {
		var m outMsg
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			res.Error = "the sandbox sent something unexpected"
			break
		}
		if m.Done != nil {
			res.Value, res.Logs, res.Error = m.Done.Value, m.Done.Logs, m.Done.Error
			res.DurationMS = time.Since(start).Milliseconds()
			return res, nil
		}
		if m.Call == nil {
			continue
		}
		a := answer{ID: m.Call.ID}
		switch {
		case len(res.Calls) >= lim.MaxCalls:
			a.Error = fmt.Sprintf("the run reached its limit of %d tool calls", lim.MaxCalls)
		case !slices.Contains(tools, m.Call.Name):
			a.Error = "this tool is not available in code"
		default:
			t0 := time.Now()
			out, err := call(ctx, m.Call.Name, m.Call.Args)
			c := Call{Tool: m.Call.Name, OK: err == nil, DurationMS: time.Since(t0).Milliseconds()}
			if err != nil {
				a.Error, c.Error = err.Error(), truncate(err.Error(), 300)
			} else {
				a.Result = out
			}
			res.Calls = append(res.Calls, c)
		}
		if err := enc.Encode(a); err != nil {
			break
		}
	}
	res.DurationMS = time.Since(start).Milliseconds()
	switch {
	case ctx.Err() != nil:
		res.Error = fmt.Sprintf("the code ran longer than %s", lim.Timeout())
	case res.Error == "":
		res.Error = "the sandbox stopped without an answer"
		if s := strings.TrimSpace(stderr.String()); s != "" {
			res.Error += ": " + truncate(s, 500)
		}
	}
	return res, nil
}

type limitWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if room := l.n - l.w.Len(); room > 0 {
		if len(p) > room {
			l.w.Write(p[:room])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
