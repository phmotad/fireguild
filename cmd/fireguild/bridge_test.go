package main

import (
	"io"
	"strings"
	"testing"
)

func TestBridgeFlags(t *testing.T) {
	t.Setenv("FIREGUILD_BRIDGE_TOKEN", "")
	t.Setenv("SHORT_TOKEN", "short")
	for args, want := range map[string]string{
		"":                                 "after --",
		"-listen :8790 --":                 "after --",
		"-- server":                        "set $FIREGUILD_BRIDGE_TOKEN",
		"-token-env SHORT_TOKEN -- server": "too short",
		"-insecure-no-token -listen 0.0.0.0:8790 -- server": "loopback",
		"-insecure-no-token -listen :8790 -- server":        "loopback",
	} {
		err := cmdBridge(io.Discard, strings.Fields(args))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", args, err, want)
		}
	}
	if !loopback("127.0.0.1:1") || !loopback("[::1]:1") || !loopback("localhost:1") || loopback("10.0.0.1:1") {
		t.Error("loopback")
	}
}
