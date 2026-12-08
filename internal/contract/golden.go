package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Frozen compares a contract with testdata/contract/<name>, or writes it
// when update is set (go test ./... -run Contract -update). check gets
// the frozen version and lists what breaks it.
//
// Rewrite a file only for a compatible change, or for a breaking one in a
// major release (docs/versioning.md).
func Frozen[T any](t testing.TB, update bool, name string, now T, check func(prev T) []string) {
	t.Helper()
	path := filepath.Join("testdata", "contract", name)
	if update {
		b, err := json.MarshalIndent(now, "", "  ")
		if err == nil {
			err = os.MkdirAll(filepath.Dir(path), 0o755)
		}
		if err == nil {
			err = os.WriteFile(path, append(b, '\n'), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: write it with go test -run Contract -update", err)
	}
	var prev T
	if err := json.Unmarshal(b, &prev); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if breaks := check(prev); len(breaks) > 0 {
		t.Fatalf("incompatible with the 1.x contract (docs/versioning.md):\n  %s", strings.Join(breaks, "\n  "))
	}
}

// Removed is a check for a list of names: none may go away.
func Removed(what string, now []string) func(prev []string) []string {
	return func(prev []string) []string {
		var out []string
		for _, n := range Missing(prev, now) {
			out = append(out, what+" "+n+" was removed")
		}
		return out
	}
}
