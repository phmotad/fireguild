package panel

import (
	"strings"
	"testing"
)

func TestMarkdownIsSafe(t *testing.T) {
	out := string(markdown("# Title\n\n- [ ] item **um**\n\n<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n" +
		"[click](javascript:alert(1)) [ok](https://example.com) ![i](data:text/html;base64,PHNjcmlwdD4=)\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"))
	for _, bad := range []string{"<script", "onerror", "javascript:", "data:text/html"} {
		if strings.Contains(out, bad) {
			t.Errorf("rendered markdown keeps %q:\n%s", bad, out)
		}
	}
	for _, good := range []string{"<h1", "<strong>um</strong>", `type="checkbox"`, `href="https://example.com"`, `rel="noopener noreferrer nofollow"`, "<table>"} {
		if !strings.Contains(out, good) {
			t.Errorf("rendered markdown lacks %q:\n%s", good, out)
		}
	}
}
