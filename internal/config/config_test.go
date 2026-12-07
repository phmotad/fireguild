package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExample keeps examples/fireguild.yaml loadable, with every commented
// option turned on.
func TestExample(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "examples", "fireguild.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(write(t, string(b))); err != nil {
		t.Fatalf("example as shipped: %v", err)
	}
	var memory []string
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		// The commented sections, each from its key to the next blank line.
		if strings.HasPrefix(line, "# memory:") || strings.HasPrefix(line, "# llm:") {
			in = true
		} else if !strings.HasPrefix(line, "#") {
			in = false
		}
		if in {
			memory = append(memory, strings.TrimPrefix(strings.TrimPrefix(line, "#"), " "))
		}
	}
	c, err := Load(write(t, strings.Join(memory, "\n")))
	if err != nil {
		t.Fatalf("memory section: %v", err)
	}
	m := c.Memory
	if m.Embeddings.Model != "text-embedding-3-small" || m.NearDuplicate != 0.92 || m.Timezone != "America/Sao_Paulo" ||
		m.Redact == nil || !m.Redact.CPF || m.Weights == nil || m.Weights.Graph != 0.5 || m.ConsolidationHour == nil || *m.ConsolidationHour != 3 || m.CurationWeekday != "monday" {
		t.Fatalf("parsed %+v", m)
	}
	l := c.LLM
	if len(l.Providers) != 3 || l.Providers[1].Preset != "anthropic" || len(l.Tasks["summarize"]) != 2 || l.Tasks["extract"][0].PriceOut != 5 {
		t.Fatalf("llm section: %+v", l)
	}
}

func write(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), "fireguild.yaml")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
