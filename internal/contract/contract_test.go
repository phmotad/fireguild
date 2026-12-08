package contract

import (
	"encoding/json"
	"strings"
	"testing"
)

func schema(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBreaks(t *testing.T) {
	base := `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"string"}}}}`
	for _, c := range []struct {
		name, next string
		in         bool
		want       string
	}{
		{"same", base, true, ""},
		{"optional field added", `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b","c"]},"tags":{"type":"array","items":{"type":"string"}},"new":{"type":"string"}}}`, true, ""},
		{"field removed", `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"string"}}}}`, true, `"limit" was removed`},
		{"required added", `{"type":"object","required":["q","limit"],"properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"string"}}}}`, true, `new required field "limit"`},
		{"type changed", `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"limit":{"type":"string"},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"string"}}}}`, true, "type changed"},
		{"enum narrowed", `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a"]},"tags":{"type":"array","items":{"type":"string"}}}}`, true, "no longer accepted"},
		{"item type changed", `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"integer"}}}}`, true, "tags[]: type changed"},
		{"output loses a required field", `{"type":"object","properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b"]},"tags":{"type":"array","items":{"type":"string"}}}}`, false, `"q" is no longer always returned`},
		{"output returns a new value", `{"type":"object","required":["q"],"properties":{"q":{"type":"string"},"limit":{"type":"integer"},"mode":{"type":"string","enum":["a","b","c"]},"tags":{"type":"array","items":{"type":"string"}}}}`, false, "new value c"},
	} {
		got := strings.Join(Breaks("tool", schema(t, base), schema(t, c.next), c.in), "\n")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// A boolean schema (true: any value) is a field like any other.
	anyField := `{"type":"object","properties":{"x":true}}`
	if got := Breaks("tool", schema(t, anyField), schema(t, anyField), false); len(got) != 0 {
		t.Errorf("boolean schema: %v", got)
	}
	if got := Breaks("tool", schema(t, anyField), schema(t, `{"type":"object","properties":{}}`), false); len(got) != 1 {
		t.Errorf("boolean schema removed: %v", got)
	}
	if got := Missing([]string{"a", "b"}, []string{"b", "c"}); len(got) != 1 || got[0] != "a" {
		t.Errorf("missing: %v", got)
	}
}
