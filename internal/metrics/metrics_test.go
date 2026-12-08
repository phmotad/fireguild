package metrics

import (
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	r := NewRegistry()
	c := r.NewCounter("calls_total", "Calls.", "org", "status")
	c.Inc("acme", "ok")
	c.Add(2, "acme", "ok")
	c.Inc("beta", `say "hi"`)
	h := r.NewHistogram("call_seconds", "Call time.", []float64{.1, 1}, "org")
	h.Observe(.05, "acme")
	h.Observe(.5, "acme")
	r.NewGaugeFunc("depth", "Queue depth.", []string{"queue"}, func() []Sample {
		return []Sample{{Values: []string{"git"}, Value: 3}, {Values: []string{"wrong", "count"}, Value: 9}}
	})
	var b strings.Builder
	r.Expose(&b)
	want := `# HELP calls_total Calls.
# TYPE calls_total counter
calls_total{org="acme",status="ok"} 3
calls_total{org="beta",status="say \"hi\""} 1
# HELP call_seconds Call time.
# TYPE call_seconds histogram
call_seconds_bucket{org="acme",le="0.1"} 1
call_seconds_bucket{org="acme",le="1"} 2
call_seconds_bucket{org="acme",le="+Inf"} 2
call_seconds_sum{org="acme"} 0.55
call_seconds_count{org="acme"} 2
# HELP depth Queue depth.
# TYPE depth gauge
depth{queue="git"} 3
`
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a name registered twice")
		}
	}()
	r.NewCounter("calls_total", "Again.")
}
