// Package metrics keeps FireGuild's counters, gauges and histograms and
// writes them in the Prometheus text format (docs/spec/10, D18).
//
// Metrics carry no data about people: counts, durations, queues and
// errors, labeled at most by organization.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Registry holds metric families. Default is the hub's.
type Registry struct {
	mu       sync.Mutex
	families []family
	names    map[string]bool
}

// Default is where the hub's packages register their metrics.
var Default = NewRegistry()

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{names: map[string]bool{}} }

type family interface {
	write(w io.Writer)
	describe() (string, []string)
}

// Describe lists each family's name with its label names.
func (r *Registry) Describe() map[string][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][]string{}
	for _, f := range r.families {
		name, labels := f.describe()
		out[name] = append([]string{}, labels...)
	}
	return out
}

func (c *Counter) describe() (string, []string)   { return c.name, c.s.labels }
func (h *Histogram) describe() (string, []string) { return h.name, h.s.labels }
func (g *GaugeFunc) describe() (string, []string) { return g.name, g.labels }

func (r *Registry) add(name string, f family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names[name] {
		panic("metrics: " + name + " registered twice")
	}
	r.names[name] = true
	r.families = append(r.families, f)
}

// Expose writes every family, in registration order.
func (r *Registry) Expose(w io.Writer) {
	r.mu.Lock()
	fs := append([]family(nil), r.families...)
	r.mu.Unlock()
	for _, f := range fs {
		f.write(w)
	}
}

// key joins label values into a map key.
func key(values []string) string { return strings.Join(values, "\xff") }

func header(w io.Writer, name, help, kind string) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, escapeHelp(help), name, kind)
}

func labels(names, values []string, extra ...string) string {
	if len(names) == 0 && len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, n := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(n + `="` + escapeValue(values[i]) + `"`)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		b.WriteString(extra[i] + `="` + escapeValue(extra[i+1]) + `"`)
	}
	b.WriteByte('}')
	return b.String()
}

func escapeHelp(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s)
}

func escapeValue(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`).Replace(s)
}

func number(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// series keeps one value per label combination, sorted when written.
type series[T any] struct {
	mu     sync.Mutex
	labels []string
	by     map[string]*entry[T]
}

type entry[T any] struct {
	values []string
	v      T
}

func (s *series[T]) get(values []string, fresh func() T) *entry[T] {
	if len(values) != len(s.labels) {
		panic(fmt.Sprintf("metrics: %d label values for %d labels", len(values), len(s.labels)))
	}
	k := key(values)
	e, ok := s.by[k]
	if !ok {
		e = &entry[T]{values: append([]string(nil), values...), v: fresh()}
		s.by[k] = e
	}
	return e
}

func (s *series[T]) sorted() []*entry[T] {
	out := make([]*entry[T], 0, len(s.by))
	for _, e := range s.by {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i].values) < key(out[j].values) })
	return out
}

// Counter only goes up.
type Counter struct {
	name, help string
	s          series[float64]
}

// NewCounter registers a counter with the given label names.
func (r *Registry) NewCounter(name, help string, labelNames ...string) *Counter {
	c := &Counter{name: name, help: help, s: series[float64]{labels: labelNames, by: map[string]*entry[float64]{}}}
	r.add(name, c)
	return c
}

// Inc adds one for the label values.
func (c *Counter) Inc(values ...string) { c.Add(1, values...) }

// Add adds v (not negative) for the label values.
func (c *Counter) Add(v float64, values ...string) {
	if v < 0 {
		return
	}
	c.s.mu.Lock()
	c.s.get(values, func() float64 { return 0 }).v += v
	c.s.mu.Unlock()
}

func (c *Counter) write(w io.Writer) {
	header(w, c.name, c.help, "counter")
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	for _, e := range c.s.sorted() {
		fmt.Fprintf(w, "%s%s %s\n", c.name, labels(c.s.labels, e.values), number(e.v))
	}
}

// Histogram counts observations in buckets.
type Histogram struct {
	name, help string
	buckets    []float64
	s          series[*hist]
}

type hist struct {
	counts []uint64
	count  uint64
	sum    float64
}

// DurationBuckets suit request and call times, in seconds.
var DurationBuckets = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30}

// NewHistogram registers a histogram with sorted upper bounds.
func (r *Registry) NewHistogram(name, help string, buckets []float64, labelNames ...string) *Histogram {
	h := &Histogram{name: name, help: help, buckets: buckets, s: series[*hist]{labels: labelNames, by: map[string]*entry[*hist]{}}}
	r.add(name, h)
	return h
}

// Observe records v for the label values.
func (h *Histogram) Observe(v float64, values ...string) {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	e := h.s.get(values, func() *hist { return &hist{counts: make([]uint64, len(h.buckets))} })
	for i, b := range h.buckets {
		if v <= b {
			e.v.counts[i]++
		}
	}
	e.v.count++
	e.v.sum += v
}

func (h *Histogram) write(w io.Writer) {
	header(w, h.name, h.help, "histogram")
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	for _, e := range h.s.sorted() {
		for i, b := range h.buckets {
			fmt.Fprintf(w, "%s_bucket%s %d\n", h.name, labels(h.s.labels, e.values, "le", number(b)), e.v.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket%s %d\n", h.name, labels(h.s.labels, e.values, "le", "+Inf"), e.v.count)
		fmt.Fprintf(w, "%s_sum%s %s\n", h.name, labels(h.s.labels, e.values), number(e.v.sum))
		fmt.Fprintf(w, "%s_count%s %d\n", h.name, labels(h.s.labels, e.values), e.v.count)
	}
}

// Sample is one value of a gauge, with its label values.
type Sample struct {
	Values []string
	Value  float64
}

// GaugeFunc is read when metrics are scraped.
type GaugeFunc struct {
	name, help string
	labels     []string
	read       func() []Sample
}

// NewGaugeFunc registers a gauge whose samples read returns at scrape
// time. read must be quick and safe to call concurrently.
func (r *Registry) NewGaugeFunc(name, help string, labelNames []string, read func() []Sample) *GaugeFunc {
	g := &GaugeFunc{name: name, help: help, labels: labelNames, read: read}
	r.add(name, g)
	return g
}

func (g *GaugeFunc) write(w io.Writer) {
	samples := g.read()
	header(w, g.name, g.help, "gauge")
	sort.Slice(samples, func(i, j int) bool { return key(samples[i].Values) < key(samples[j].Values) })
	for _, s := range samples {
		if len(s.Values) != len(g.labels) {
			continue
		}
		fmt.Fprintf(w, "%s%s %s\n", g.name, labels(g.labels, s.Values), number(s.Value))
	}
}
