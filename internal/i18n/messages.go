package i18n

import (
	"regexp"
	"strings"
	"sync"
)

// Formats are the messages other packages build with values in them and the
// web pages show as they come: errors, notes of a run, reasons of a
// proposal. The catalog has each one as written here. In the translation
// the values must keep the order of the English text.
//
// A last value after ": " is a message of its own and is translated too.
var Formats = []string{
	// cards
	"invalid: %s",
	"another project uses the key %s",
	"card %s is not in that column",
	"two columns are called %s",
	"column %s has %d cards (archived included): move them first",
	"a board has 1 to %d columns",
	"a card title has 1 to %d characters",
	"a card body has at most %d characters",
	"a card has at most %d labels",
	"%s is not a member of the organization",
	// consolidation and curation
	"invalid consolidation: %s",
	"%s has not ended yet",
	"only the first %d of %d batches were read",
	"%d batches failed: %s",
	"only %d groups of related items were reviewed; the rest wait for the next run",
	"a group was not reviewed: %s",
	"this proposal was already decided: %s",
	"only automatic archives of the last %d days can be undone",
	"Approving activates the merged page; the %d items it replaces are archived as superseded.",
	"Approving activates the rule; the decision it comes from stays.",
	"Approving activates the rule; the gotcha it comes from stays.",
	"Approving activates the rule; the fact it comes from stays.",
	"Archived automatically; undo restores it for %d days.",
	"%s changed by %d lines in merged pull requests since this was written",
	"%s changed by %d lines in merged pull requests since this was written (latest: %s)",
	"%s was removed or renamed since this was written",
	"%s was removed or renamed since this was written (latest: %s)",
	"archive this decision: %s",
	"archive this rule: %s",
	"archived: %s",
	"not retrieved, used or changed in %d days, and confidence %s",
	"make it a rule: %s",
	"this decision came up in %d sessions, pull requests or days of notes",
	"this gotcha came up in %d sessions, pull requests or days of notes",
	"this fact came up in %d sessions, pull requests or days of notes",
	"merge %d items: %s",
	// connectors
	"invalid connector: %s",
	// people and access
	"%s already exists",
	"user %s is disabled",
	"org %s needs at least one owner",
	"%s has no access to project %s",
}

// Messages are the fixed texts other packages give the pages the same way.
var Messages = []string{
	"the project has cards: their ids would change",
	"a card key is 2 to 10 letters and digits, starting with a letter (APP)",
	"a column name has 1 to 40 characters",
	"day must be YYYY-MM-DD",
	"this day was already consolidated; force runs it again",
	"nothing was written that day",
	"no model for the extract task (panel: Models)",
	"stopped: the monthly model budget is used up",
	"this week was already curated; force runs it again",
	"this proposal was already decided",
	"high-risk proposals are approved one at a time",
	"no model for the contradictions task (panel: Models): merges and contradictions were not checked",
	"Approving archives the item. It can be restored from its page.",
	"Moved to needs_review: check it against the code, then approve or fix it from its page.",
	"Both moved to needs_review and linked as contradicting: fix or archive the wrong one from its page.",
	"only owners and admins can hold the admin scope",
	"a connector name is 2 to 30 lowercase letters, digits and single dashes, like linear or sentry",
	"the address must be an http(s) URL of the MCP server, like https://mcp.linear.app/mcp",
	"an organization credential needs the secret (token or key)",
	"give the credential again to send it to another address or header",
	"this call is not waiting for you: it was decided, expired or is someone else's",
}

type format struct {
	text string
	re   *regexp.Regexp
	// tail: the last value is a message of its own.
	tail bool
}

var verb = regexp.MustCompile(`%[sd]`)

var formats = sync.OnceValue(func() []format {
	out := make([]format, 0, len(Formats))
	for _, f := range Formats {
		var b strings.Builder
		b.WriteString(`(?s)^`)
		at := 0
		for _, m := range verb.FindAllStringIndex(f, -1) {
			b.WriteString(regexp.QuoteMeta(f[at:m[0]]))
			if f[m[0]:m[1]] == "%d" {
				b.WriteString(`(-?\d+)`)
			} else {
				b.WriteString(`(.+?)`)
			}
			at = m[1]
		}
		b.WriteString(regexp.QuoteMeta(f[at:]) + `$`)
		out = append(out, format{text: f, re: regexp.MustCompile(b.String()), tail: strings.HasSuffix(f, ": %s")})
	}
	return out
})

// Message translates a finished message from another package, whose values
// are already in it: "2026-12-22 has not ended yet". A message in neither
// the catalog nor Formats stays in English.
func Message(lang, text string) string {
	if lang == English || text == "" || Has(lang, text) {
		return T(lang, text)
	}
	for _, f := range formats() {
		m := f.re.FindStringSubmatch(text)
		if m == nil || !Has(lang, f.text) {
			continue
		}
		values := m[1:]
		if f.tail {
			values[len(values)-1] = Message(lang, values[len(values)-1])
		}
		i := 0
		return verb.ReplaceAllStringFunc(T(lang, f.text), func(string) string {
			i++
			if i > len(values) {
				return ""
			}
			return values[i-1]
		})
	}
	// The notes of a run are joined with "; ", which a note can also have
	// inside: take the first piece that is a message.
	for at := 0; ; {
		i := strings.Index(text[at:], "; ")
		if i < 0 {
			return text
		}
		at += i
		if left := Message(lang, text[:at]); left != text[:at] {
			return left + "; " + Message(lang, text[at+2:])
		}
		at += 2
	}
}
