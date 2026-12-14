package panel

import (
	"fmt"
	"html/template"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // time zones chosen in the profile work without the system's database

	"github.com/phmotad/fireguild/internal/i18n"
)

// labels name the values the panel shows from the database, in English;
// the catalog translates them. A value not listed shows as written, with
// underscores as spaces.
var labels = map[string]map[string]string{
	"role": {"owner": "Owner", "admin": "Admin", "member": "Member", "guest": "Guest", "maintainer": "Maintainer", "reader": "Reader", "contributor": "Contributor", "lead": "Lead"},
	"kind": {"note": "Note", "session": "Session", "pr_summary": "PR summary", "decision": "Decision", "gotcha": "Gotcha", "rule": "Rule", "fact": "Fact",
		"module_note": "Module note", "contradiction": "Contradiction", "merge": "Duplicate", "aged": "Aged", "stale_code": "Stale code", "promote": "Promote",
		"person": "Person", "service": "Service account", "team": "Team", "pr": "Pull request", "tool": "Tool", "prompt": "Prompt", "commit": "Commit",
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
	s := fmt.Sprintf("%.2f", f)
	if c.lang == i18n.Portuguese {
		s = strings.Replace(s, ".", ",", 1)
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
