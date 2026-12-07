package secret

import (
	"errors"
	"strings"
	"testing"
)

func TestBox(t *testing.T) {
	b, err := New("0123456789abcdef-master")
	if err != nil {
		t.Fatal(err)
	}
	s1, err := b.Seal("sk-live-123456", "llm:acme:openai")
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := b.Seal("sk-live-123456", "llm:acme:openai")
	if s1 == s2 || strings.Contains(s1, "sk-live") || !strings.HasPrefix(s1, "v1:") {
		t.Fatalf("sealed values are random and hide the key: %s %s", s1, s2)
	}
	if got, err := b.Open(s1, "llm:acme:openai"); err != nil || got != "sk-live-123456" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := b.Open(s1, "llm:other:openai"); !errors.Is(err, ErrOpen) {
		t.Fatalf("a value moved to another row does not open: %v", err)
	}
	other, _ := New("another-master-key-0000")
	if _, err := other.Open(s1, "llm:acme:openai"); !errors.Is(err, ErrOpen) {
		t.Fatalf("another master key: %v", err)
	}
	if _, err := New("short"); err == nil {
		t.Fatal("short master keys are refused")
	}
	off, _ := New("")
	if off.Enabled() {
		t.Fatal("no key, no box")
	}
	if _, err := off.Seal("x", "y"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("seal without a key: %v", err)
	}
	if Hint("sk-or-v1-abcdef1234") != "…1234" || Hint("short") != "…" {
		t.Fatal("hint")
	}
}
