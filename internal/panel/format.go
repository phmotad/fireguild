package panel

import (
	"fmt"
	"html/template"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // time zones chosen in the profile work without the system's database

	"github.com/phmotad/fireguild/internal/cards"
	"github.com/phmotad/fireguild/internal/i18n"
)

// labels name the values the panel shows from the database, in English;
// the catalog translates them. A value not listed shows as written, with
// underscores as spaces.
var labels = map[string]map[string]string{
	"role": {"owner": "Owner", "admin": "Admin", "member": "Member", "guest": "Guest", "maintainer": "Maintainer", "reader": "Reader", "contributor": "Contributor", "lead": "Lead"},
	"kind": {"note": "Note", "session": "Session", "pr_summary": "PR summary", "decision": "Decision", "gotcha": "Gotcha", "rule": "Rule", "fact": "Fact",
		"module_note": "Module note", "contradiction": "Contradiction", "merge": "Duplicate", "aged": "Aged", "stale_code": "Stale code", "promote": "Promote",
		"person": "Person", "service": "Service account", "team": "Team", "pr": "Pull request", "start": "Start", "end": "End", "compact": "Context compacted", "tool": "Tool", "prompt": "Prompt", "commit": "Commit",
		"user": "Person", "org": "Organization", "project": "Project"},
	"layer": {"org": "Organization", "team": "Team", "project": "Project", "user": "Personal", "working": "Working", "episodic": "Episodic", "semantic": "Semantic"},
	"status": {"active": "Active", "draft": "Draft", "needs_review": "Needs review", "archived": "Archived", "pending": "Pending", "published": "Published",
		"rejected": "Rejected", "declined": "Declined", "approved": "Approved", "dismissed": "Dismissed", "done": "Done", "failed": "Failed", "ignored": "Ignored",
		"running": "Running", "skipped": "Skipped", "ok": "OK", "denied": "Denied", "needs_approval": "Needs approval", "no_account": "No account",
		"tool_error": "Tool error", "open": "Open", "superseded": "Superseded", "applied": "Applied", "undone": "Undone"},
	"risk":       {"low": "Low", "medium": "Medium", "high": "High"},
	"activity":   {"created": "Created", "moved": "Moved", "archived": "Card archived", "restored": "Card restored", "assigned": "Assigned", "unassigned": "Unassigned", "edited": "Edited", "labeled": "Labels changed", "linked": "Link added", "session": "Agent session"},
	"provider":   {"github": "GitHub", "gitlab": "GitLab", "azure": "Azure DevOps"},
	"state":      {"open": "Open", "closed": "Closed", "merged": "Merged", "new": "New", "changed": "Changed", "unchanged": "Unchanged", "unavailable": "Unavailable", "draft": "Draft"},
	"mode":       {"full": "Full", "summary": "Summary", "private": "Private"},
	"visibility": {"internal": "Internal", "private": "Private", "org": "Organization", "team": "Team"},
}

// labelText is a value's English label.
// labelIn is labelText in lang. A scoped layer ("project:site") keeps its
// name and translates its kind.
func labelIn(lang, group, value string) string {
	if group == "layer" {
		if kind, name, ok := strings.Cut(value, ":"); ok {
			if l, found := labels["layer"][kind]; found {
				return i18n.T(lang, l) + " · " + name
			}
		}
	}
	return i18n.T(lang, labelText(group, value))
}

func labelText(group, value string) string {
	if group == "layer" {
		if kind, name, ok := strings.Cut(value, ":"); ok {
			if l, found := labels["layer"][kind]; found {
				return l + " · " + name
			}
		}
	}
	if l, ok := labels[group][value]; ok {
		return l
	}
	return strings.ReplaceAll(value, "_", " ")
}

var (
	monthsPT   = [...]string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}
	weekdaysPT = [...]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
)

// clock formats times for one language and time zone.
type clock struct {
	lang string
	loc  *time.Location
	now  func() time.Time
}

func (c clock) date(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	t = t.In(c.loc)
	if c.lang == i18n.Portuguese {
		return fmt.Sprintf("%d %s %d, %s", t.Day(), monthsPT[t.Month()-1], t.Year(), t.Format("15:04"))
	}
	return t.Format("2 Jan 2006, 15:04")
}

func (c clock) day(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	t = t.In(c.loc)
	if c.lang == i18n.Portuguese {
		return fmt.Sprintf("%s, %d %s %d", weekdaysPT[t.Weekday()], t.Day(), monthsPT[t.Month()-1], t.Year())
	}
	return t.Format("Mon, 2 Jan 2006")
}

// ago says how long ago t was, for recent times; older ones get a date.
func (c clock) ago(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := c.now().Sub(t)
	pt := c.lang == i18n.Portuguese
	switch {
	case d < time.Minute:
		if pt {
			return "agora"
		}
		return "just now"
	case d < time.Hour:
		if pt {
			return fmt.Sprintf("há %d min", int(d.Minutes()))
		}
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		if pt {
			return fmt.Sprintf("há %d h", int(d.Hours()))
		}
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		n := int(d.Hours() / 24)
		switch {
		case pt && n == 1:
			return "ontem"
		case pt:
			return fmt.Sprintf("há %d dias", n)
		case n == 1:
			return "yesterday"
		}
		return fmt.Sprintf("%d days ago", n)
	}
	return c.date(t)
}

// money formats an amount in dollars with the language's separators.
func (c clock) money(f float64) string {
	format := "%.2f"
	if f > 0 && f < 0.005 {
		format = "%.4f" // a call to a small model costs a fraction of a cent
	}
	return c.decimal(fmt.Sprintf(format, f))
}

// decimal puts the language's separator in a formatted number.
func (c clock) decimal(s string) string {
	if c.lang == i18n.Portuguese {
		return strings.Replace(s, ".", ",", 1)
	}
	return s
}

// localFuncs are the functions that depend on the person's language and
// time zone.
func localFuncs(lang string, loc *time.Location) template.FuncMap {
	c := clock{lang: lang, loc: loc, now: time.Now}
	return template.FuncMap{
		"date":       c.date,
		"day":        c.day,
		"ago":        c.ago,
		"money":      c.money,
		"label":      func(group, value string) string { return labelIn(lang, group, value) },
		"cardDetail": func(action, detail string) string { return cardDetail(lang, action, detail) },
		"num":        func(f float64) string { return c.decimal(fmt.Sprintf("%.2f", f)) },
		"delta":      func(a, b float64) string { return c.decimal(fmt.Sprintf("%+.2f", a-b)) },
		"msg":        func(text string) string { return i18n.Message(lang, text) },
		"ranks":      func(m map[string]int) string { return ranks(lang, m) },
		"count": func(n int, one, many string) string {
			return plural(n, i18n.T(lang, one), i18n.T(lang, many))
		},
		"workSummary":  func(w cards.Work) string { return workSummary(lang, w) },
		"sessionTitle": func(title string) string { return sessionTitle(lang, title) },
	}
}

// localPages caches the page templates for each language and time zone.
var localPages sync.Map // "lang|zone" → *template.Template

// pagesFor returns the templates for a language and time zone ("" is the
// server's zone).
func pagesFor(lang, zone string) *template.Template {
	base := pages[lang]
	if base == nil {
		lang, base = i18n.English, pages[i18n.English]
	}
	key := lang + "|" + zone
	if t, ok := localPages.Load(key); ok {
		return t.(*template.Template)
	}
	loc := time.Local
	if zone != "" {
		if l, err := time.LoadLocation(zone); err == nil {
			loc = l
		}
	}
	t := template.Must(base.Clone()).Funcs(localFuncs(lang, loc))
	actual, _ := localPages.LoadOrStore(key, t)
	return actual.(*template.Template)
}

// editedParts names what an edit changed, as the cards package records it.
var editedParts = map[string]string{"title": "title", "body": "details", "title and body": "title and details"}

// cardDetail translates the column names in a card's activity: "in To do"
// when it was created, "To do → Done" when it moved.
func cardDetail(lang, action, detail string) string {
	switch action {
	case "created":
		if col, ok := strings.CutPrefix(detail, "in "); ok {
			return i18n.T(lang, "in %s", i18n.T(lang, col))
		}
	case "edited":
		if what, ok := editedParts[detail]; ok {
			return i18n.T(lang, what)
		}
	case "moved":
		if from, to, ok := strings.Cut(detail, " → "); ok {
			return i18n.T(lang, from) + " → " + i18n.T(lang, to)
		}
	}
	return detail
}

// workSummary says in a few words what someone did to a card, in lang.
func workSummary(lang string, w cards.Work) string {
	var parts []string
	for _, a := range w.Did {
		s := labelIn(lang, "activity", a.Action)
		if a.Detail != "" && a.Action != "session" {
			s += " " + cardDetail(lang, a.Action, a.Detail)
		}
		if a.Client != "" && a.Client != "panel" && a.Client != "cli" {
			s += " (via " + a.Client + ")"
		}
		if !contains(parts, s) {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "; ")
}

// sessionTitle translates the title a session's link gets on a card:
// "claude-code on feat/x".
func sessionTitle(lang, title string) string {
	if client, branch, ok := strings.Cut(title, " on "); ok {
		return i18n.T(lang, "%s on %s", client, branch)
	}
	return title
}

// ranks says how a search found an item: its place in each list.
func ranks(lang string, m map[string]int) string {
	var parts []string
	for _, l := range rankLists {
		if r, ok := m[l]; ok {
			parts = append(parts, fmt.Sprintf("%s #%d", i18n.T(lang, l), r))
		}
	}
	return strings.Join(parts, " · ")
}

var rankLists = []string{"text", "vector", "graph"}
