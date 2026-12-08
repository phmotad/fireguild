package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/store/pgtest"
)

func TestExportAndEraseCommands(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "fireguild.yaml")
	data := filepath.ToSlash(filepath.Join(dir, "data"))
	if err := os.WriteFile(cfg, []byte("data_dir: "+data+"\ndatabase_url: "+pgtest.URL(t)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(append(args, "-config", cfg), &out)
		return out.String(), err
	}
	for _, args := range [][]string{
		{"init", "-user", "root"},
		{"users", "add", "-user", "ana"},
		{"orgs", "add", "-org", "acme", "-owner", "root"},
		{"members", "set", "-org", "acme", "-user", "ana", "-role", "member"},
	} {
		if out, err := cli(args...); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	archive := filepath.Join(dir, "acme.tar.gz")
	out, err := cli("export", "-org", "acme", "-out", archive)
	if err != nil || !strings.Contains(out, "keep it private") {
		t.Fatalf("export: %v %s", err, out)
	}
	if fi, err := os.Stat(archive); err != nil || fi.Size() == 0 {
		t.Fatalf("archive: %v", err)
	}
	if _, err := cli("users", "erase", "-user", "ana"); err == nil || !strings.Contains(err.Error(), "-confirm ana") {
		t.Fatalf("erase asks for the confirmation: %v", err)
	}
	out, err = cli("users", "erase", "-user", "ana", "-confirm", "ana")
	if err != nil || !strings.Contains(out, "erased-") {
		t.Fatalf("erase: %v %s", err, out)
	}
	audit, err := os.ReadFile(filepath.Join(data, "audit.log"))
	if err != nil || !strings.Contains(string(audit), `"action":"user.erase"`) || !strings.Contains(string(audit), `"action":"org.export"`) {
		t.Fatalf("both are audited: %v", err)
	}
}
