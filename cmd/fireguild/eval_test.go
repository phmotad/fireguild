package main

import (
	"testing"

	"github.com/phmotad/fireguild/internal/memory"
)

func TestParseWeights(t *testing.T) {
	w, err := parseWeights("text=2, graph=0")
	if err != nil || w != (memory.Weights{Text: 2, Vector: 1, Graph: 0, K: 60}) {
		t.Fatalf("%+v %v", w, err)
	}
	for _, bad := range []string{"text", "text=-1", "words=1", "k=x"} {
		if _, err := parseWeights(bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}

func TestParseTargets(t *testing.T) {
	got, err := parseTargets("ollama:llama3.1:8b, openrouter:anthropic/claude-x@3/15")
	if err != nil || len(got) != 2 || got[0].Model != "llama3.1:8b" || got[1].Provider != "openrouter" || got[1].PriceOut != 15 {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := parseTargets("none"); err != nil || got != nil {
		t.Fatal("none clears")
	}
	for _, bad := range []string{"justamodel", "p:m@3", "p:m@x/1"} {
		if _, err := parseTargets(bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}
