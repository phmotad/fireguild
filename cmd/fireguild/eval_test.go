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
