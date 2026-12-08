package server

import (
	"crypto/subtle"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/metrics"
	"github.com/phmotad/fireguild/internal/store"
)

// The hub's own metrics (D18). Routes are the mux's patterns, never the
// paths people typed; organizations are the only thing that says whose.
var (
	httpRequests = metrics.Default.NewCounter("fireguild_http_requests_total", "HTTP requests, by route and status class.", "route", "code")
	httpDuration = metrics.Default.NewHistogram("fireguild_http_request_duration_seconds", "How long HTTP requests took, by route.", metrics.DurationBuckets, "route")
	hookEvents   = metrics.Default.NewCounter("fireguild_hook_events_total", "Agent hook events received, by event.", "org", "event")
	started      = time.Now()

	metricsTokenEnv = config.MetricsTokenEnv

	// queues is the store the queue gauges read: the last hub started.
	queues atomic.Pointer[store.Store]
)

func init() {
	metrics.Default.NewGaugeFunc("fireguild_build_info", "The running FireGuild version.", []string{"version"}, func() []metrics.Sample {
		return []metrics.Sample{{Values: []string{Version}, Value: 1}}
	})
	metrics.Default.NewGaugeFunc("fireguild_queue_depth", "What waits in the background queues: git webhook deliveries and memory chunks without an embedding.", []string{"queue", "org", "state"}, func() []metrics.Sample {
		st := queues.Load()
		if st == nil {
			return nil
		}
		qs, err := st.Queues()
		if err != nil {
			return nil
		}
		out := make([]metrics.Sample, len(qs))
		for i, q := range qs {
			out[i] = metrics.Sample{Values: []string{q.Queue, q.Org, q.State}, Value: float64(q.N)}
		}
		return out
	})
	metrics.Default.NewGaugeFunc("process_start_time_seconds", "When the process started, in Unix seconds.", nil, func() []metrics.Sample {
		return []metrics.Sample{{Value: float64(started.Unix())}}
	})
	metrics.Default.NewGaugeFunc("go_goroutines", "Goroutines that exist now.", nil, func() []metrics.Sample {
		return []metrics.Sample{{Value: float64(runtime.NumGoroutine())}}
	})
	metrics.Default.NewGaugeFunc("go_memstats_heap_alloc_bytes", "Bytes of allocated heap objects.", nil, func() []metrics.Sample {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return []metrics.Sample{{Value: float64(m.HeapAlloc)}}
	})
}

// statusWriter remembers the status a handler wrote.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush for the board's stream.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// measured counts every request by the mux pattern that served it.
func measured(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		mux.ServeHTTP(sw, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		code := sw.code
		if code == 0 {
			code = http.StatusOK
		}
		httpRequests.Inc(route, strconv.Itoa(code/100)+"xx")
		httpDuration.Observe(time.Since(start).Seconds(), route)
	})
}

// serveMetrics answers scrapers that send the token.
func (h *Hub) serveMetrics(w http.ResponseWriter, r *http.Request) {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || h.metricsToken == "" || subtle.ConstantTimeCompare([]byte(got), []byte(h.metricsToken)) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
		http.Error(w, "metrics need the token in "+metricsTokenEnv, http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	metrics.Default.Expose(w)
}

// ready answers 200 when the hub can serve: the database answers.
func (h *Hub) ready(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Cache-Control", "no-store")
	if err := h.Store.Ready(r.Context()); err != nil {
		h.Logger.Warn("not ready", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("database unavailable\n"))
		return
	}
	w.Write([]byte("ready\n"))
}
