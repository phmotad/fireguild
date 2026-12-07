// Package redact masks secrets and configurable personal data in text
// before it is stored (docs/spec/08-seguranca-e-privacidade.md).
//
// Detection is by known key formats, credentials in URLs and assignments,
// and a high-entropy fallback. Commit SHAs and other hex digests are kept:
// memory links to them.
package redact

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// Options turns on the personal-data detectors. Secrets are always masked.
type Options struct {
	Emails bool `yaml:"emails"`
	CPF    bool `yaml:"cpf"`
	Phones bool `yaml:"phones"`
}

// Default masks CPFs (a national id) and leaves e-mails and phone numbers,
// which teams often write about on purpose.
var Default = Options{CPF: true}

// Finding counts what one detector masked.
type Finding struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// Result is the masked text and what was found.
type Result struct {
	Text     string
	Findings []Finding
	// Masked is how many characters of the input were masked.
	Masked int
}

type rule struct {
	kind string
	re   *regexp.Regexp
	// group is the submatch to mask (0 = whole match).
	group int
}

var secretRules = []rule{
	{"private-key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`), 0},
	{"fireguild-token", regexp.MustCompile(`\bfg_[A-Za-z0-9_-]{30,}`), 0},
	{"aws-access-key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), 0},
	{"github-token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})`), 0},
	{"gitlab-token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`), 0},
	{"api-key", regexp.MustCompile(`\bsk-(?:proj-|ant-|svcacct-)?[A-Za-z0-9_-]{20,}`), 0},
	{"slack-token", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`), 0},
	{"google-api-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`), 0},
	{"stripe-key", regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[0-9A-Za-z]{16,}`), 0},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0},
	{"bearer-token", regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/-]{16,}=*)`), 1},
	{"url-password", regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^\s:/@]+:([^\s@/]+)@`), 1},
	{"assigned-secret", regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|senha|secret|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|client[_-]?secret|token|auth[_-]?token)\b["']?\s*[:=]\s*["']?([^\s"',;]{6,})`), 1},
}

var (
	emailRule = rule{"email", regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`), 0}
	cpfRule   = rule{"cpf", regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b|\b\d{11}\b`), 0}
	phoneRule = rule{"phone", regexp.MustCompile(`(?:\+\d{1,3}[\s.-]?)?\(?\d{2,3}\)?[\s.-]?\d{4,5}[\s.-]?\d{4}\b`), 0}
	// tokenish finds long runs that may be random keys; entropy decides.
	tokenish = regexp.MustCompile(`[A-Za-z0-9+/_=-]{32,}`)
)

// Text masks secrets, and the personal data opts selects, in s.
func Text(s string, opts Options) Result {
	type span struct {
		start, end int
		kind       string
	}
	var spans []span
	add := func(r rule) {
		for _, m := range r.re.FindAllStringSubmatchIndex(s, -1) {
			start, end := m[2*r.group], m[2*r.group+1]
			if start < 0 {
				continue
			}
			if r.kind == "cpf" && !validCPF(s[start:end]) {
				continue
			}
			spans = append(spans, span{start, end, r.kind})
		}
	}
	for _, r := range secretRules {
		add(r)
	}
	for _, m := range tokenish.FindAllStringIndex(s, -1) {
		if randomLooking(s[m[0]:m[1]]) {
			spans = append(spans, span{m[0], m[1], "high-entropy"})
		}
	}
	if opts.Emails {
		add(emailRule)
	}
	if opts.CPF {
		add(cpfRule)
	}
	if opts.Phones {
		add(phoneRule)
	}
	if len(spans) == 0 {
		return Result{Text: s}
	}
	// Earlier and longer spans win; overlapping ones are dropped.
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end > spans[j].end
	})
	var b strings.Builder
	counts := map[string]int{}
	res := Result{}
	pos := 0
	for _, sp := range spans {
		if sp.start < pos {
			continue
		}
		b.WriteString(s[pos:sp.start])
		b.WriteString("[redacted:" + sp.kind + "]")
		counts[sp.kind]++
		res.Masked += sp.end - sp.start
		pos = sp.end
	}
	b.WriteString(s[pos:])
	res.Text = b.String()
	for k, n := range counts {
		res.Findings = append(res.Findings, Finding{k, n})
	}
	sort.Slice(res.Findings, func(i, j int) bool { return res.Findings[i].Kind < res.Findings[j].Kind })
	return res
}

// randomLooking reports whether s looks like a random key rather than a
// word, path or hex digest (commit SHAs, checksums).
func randomLooking(s string) bool {
	var lower, upper, digit bool
	hex := true
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= '0' && c <= '9':
			digit = true
		}
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			hex = false
		}
	}
	if hex || !(lower && upper && digit) {
		return false
	}
	return entropy(s) >= 4.3
}

func entropy(s string) float64 {
	freq := map[rune]float64{}
	n := 0.0
	for _, c := range s {
		freq[c]++
		n++
	}
	h := 0.0
	for _, f := range freq {
		p := f / n
		h -= p * math.Log2(p)
	}
	return h
}

// validCPF checks the two verification digits, so ordinary 11-digit
// numbers are not taken for CPFs.
func validCPF(s string) bool {
	var d []int
	for _, c := range s {
		if c >= '0' && c <= '9' {
			d = append(d, int(c-'0'))
		}
	}
	if len(d) != 11 {
		return false
	}
	same := true
	for _, x := range d[1:] {
		if x != d[0] {
			same = false
		}
	}
	if same {
		return false
	}
	for _, n := range []int{9, 10} {
		sum := 0
		for i := 0; i < n; i++ {
			sum += d[i] * (n + 1 - i)
		}
		check := sum * 10 % 11
		if check == 10 {
			check = 0
		}
		if check != d[n] {
			return false
		}
	}
	return true
}
