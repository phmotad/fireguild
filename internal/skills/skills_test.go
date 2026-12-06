package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSkill(t *testing.T, root, layerDir, name, extra string) {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(layerDir), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	md := "---\nname: " + name + "\ndescription: Use when testing " + name + "\n" + extra + "---\n# " + name + "\n\nBody of " + name + ".\n"
	if err := os.WriteFile(filepath.Join(dir, SkillFile), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseSkillMD(t *testing.T) {
	fm, body, err := ParseSkillMD([]byte("---\r\nname: write-card\r\ndescription: Writes cards\r\nowner: ana\r\ncustom: 1\r\n---\r\nHello\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if fm.Name != "write-card" || fm.Owner != "ana" || fm.Extra["custom"] != 1 || body != "Hello\n" {
		t.Fatalf("unexpected parse: %+v %q", fm, body)
	}
	for _, bad := range []string{
		"no frontmatter",
		"---\nname: x\n",
		"---\nname: Bad_Name\ndescription: d\n---\n",
		"---\nname: ok\n---\n",
		"---\nname: ok\ndescription: d\nrisk: extreme\n---\n",
	} {
		if _, _, err := ParseSkillMD([]byte(bad)); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestEffectiveResolution(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "org", "write-card", "")
	writeSkill(t, root, "teams/mobile", "write-card", "")
	writeSkill(t, root, "users/ana", "write-card", "")
	writeSkill(t, root, "org", "review-pr", "required: true\n")
	writeSkill(t, root, "users/ana", "review-pr", "")
	writeSkill(t, root, "teams/web", "web-only", "")
	writeSkill(t, root, "users/bob", "bob-only", "")

	c := NewCatalog("acme", root, time.Minute)
	got := map[string]Resolved{}
	for _, r := range c.Effective(Viewer{UserID: "ana", Teams: []string{"mobile"}}) {
		got[r.Name] = r
	}
	if len(got) != 2 {
		t.Fatalf("want 2 effective skills, got %v", got)
	}
	if l := got["write-card"].Layer.String(); l != "user:ana" {
		t.Errorf("write-card should resolve to user:ana, got %s", l)
	}
	if s := strings.Join(got["write-card"].Shadows, ","); s != "team:mobile,org" {
		t.Errorf("unexpected shadows %q", s)
	}
	if l := got["review-pr"].Layer.String(); l != "org" {
		t.Errorf("required org skill must win, got %s", l)
	}
	if b := strings.Join(got["review-pr"].Blocked, ","); b != "user:ana" {
		t.Errorf("override of required skill should be blocked, got %q", b)
	}

	s, rel, err := c.Lookup(Viewer{UserID: "ana", Teams: []string{"mobile"}}, "skill://acme/user/ana/write-card/SKILL.md")
	if err != nil || rel != "SKILL.md" || s.Layer.Kind != KindUser {
		t.Fatalf("lookup failed: %v", err)
	}
	if _, _, err := c.Lookup(Viewer{UserID: "ana"}, "skill://acme/user/bob/bob-only/SKILL.md"); err == nil {
		t.Error("another user's skill must not be readable")
	}
	if _, _, err := c.Lookup(Viewer{UserID: "ana"}, "skill://acme/org/write-card/../../users/bob/bob-only/SKILL.md"); err == nil {
		t.Error("path traversal must fail")
	}
	b, f, err := s.ReadFile("SKILL.md")
	if err != nil || Digest(b) != f.Digest {
		t.Fatalf("read failed: %v", err)
	}
}

func TestSearch(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "org", "write-card", "tags: [backlog, story]\n")
	writeSkill(t, root, "org", "review-pr", "")
	c := NewCatalog("acme", root, time.Minute)
	hits := c.Search(Viewer{}, "backlog card", 5)
	if len(hits) == 0 || hits[0].Name != "write-card" {
		t.Fatalf("unexpected hits %+v", hits)
	}
}

func TestValidateDraftAndRisk(t *testing.T) {
	md := []byte("---\nname: my-skill\ndescription: Does things\n---\nBody\n")
	d, err := ValidateDraft("my-skill", Layer{Kind: KindUser, Name: "ana"}, map[string][]byte{"SKILL.md": md})
	if err != nil {
		t.Fatal(err)
	}
	if r := Risk(d, false); r != RiskLow {
		t.Errorf("want low risk, got %s", r)
	}
	if r := Risk(d, true); r != RiskHigh {
		t.Errorf("touching a required org name must be high risk, got %s", r)
	}
	d.Files["scripts/run.sh"] = []byte("echo hi")
	if r := Risk(d, false); r != RiskHigh {
		t.Errorf("scripts must be high risk, got %s", r)
	}

	bad := []map[string][]byte{
		{"README.md": []byte("x")},
		{"SKILL.md": md, "../evil": []byte("x")},
		{"SKILL.md": md, ".hidden": []byte("x")},
		{"SKILL.md": md, `dir\file`: []byte("x")},
		{"SKILL.md": []byte("---\nname: other\ndescription: d\n---\n")},
		{"SKILL.md": append(md, []byte("token = ghp_abcdefghijklmnopqrstuvwxyz0123456789")...)},
	}
	for i, files := range bad {
		if _, err := ValidateDraft("my-skill", OrgLayer, files); err == nil {
			t.Errorf("case %d: expected validation error", i)
		}
	}
}

func TestParseLayer(t *testing.T) {
	for _, ok := range []string{"org", "team:mobile", "user:ana.silva"} {
		if l, err := ParseLayer(ok); err != nil || l.String() != ok {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "team:", "user:../x", "group:x", "team:A"} {
		if _, err := ParseLayer(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}
