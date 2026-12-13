package panel

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phmotad/fireguild/internal/i18n"
	"github.com/phmotad/fireguild/internal/memory"
	"github.com/phmotad/fireguild/internal/store"
)

// zones are the time zones the profile offers; the person's own choice
// is added when it is not among them.
var zones = []string{
	"America/Sao_Paulo", "America/Manaus", "America/Fortaleza", "America/Recife", "America/Bahia", "America/Cuiaba", "America/Porto_Velho", "America/Rio_Branco", "America/Noronha",
	"America/Argentina/Buenos_Aires", "America/Santiago", "America/Bogota", "America/Lima", "America/Mexico_City",
	"America/New_York", "America/Chicago", "America/Denver", "America/Los_Angeles", "America/Toronto",
	"Europe/Lisbon", "Europe/London", "Europe/Madrid", "Europe/Paris", "Europe/Berlin", "Europe/Warsaw", "Europe/Kyiv",
	"Africa/Lagos", "Africa/Johannesburg", "Asia/Dubai", "Asia/Kolkata", "Asia/Singapore", "Asia/Shanghai", "Asia/Tokyo",
	"Australia/Sydney", "Pacific/Auckland", "UTC",
}

// profile shows the person's own preferences and account.
func (pn *Panel) profile(q *req) error {
	list := zones
	if z := q.prefs.TimeZone; z != "" && !slices.Contains(list, z) {
		list = append([]string{z}, list...)
	}
	return q.render("profile", "Profile and preferences", "me", map[string]any{
		"Prefs": q.prefs, "Langs": i18n.Langs, "LangNames": i18n.Names, "Zones": list,
		"ServerZone": serverZone(), "Browser": i18n.Pick(q.r),
	})
}

// profileSave stores the person's preferences.
func (pn *Panel) profileSave(q *req) error {
	p := store.Prefs{Theme: q.form("theme"), Density: q.form("density"), Lang: q.form("lang"), TimeZone: q.form("tz")}
	if p.Theme == "system" {
		p.Theme = ""
	}
	if p.Density == "comfortable" {
		p.Density = ""
	}
	if err := p.Check(i18n.Supported); err != nil {
		return q.back("/panel/me", err)
	}
	if err := pn.Store.SetPrefs(q.user.ID, p); err != nil {
		return err
	}
	if p.Lang != "" {
		q.lang = p.Lang // the confirmation in the language just chosen
	}
	q.flash("ok:" + q.t("Preferences saved."))
	http.Redirect(q.w, q.r, "/panel/me", http.StatusSeeOther)
	return nil
}

// profileTheme switches between the light and dark themes from any page.
func (pn *Panel) profileTheme(q *req) error {
	p := q.prefs
	p.Theme = q.form("theme")
	if err := p.Check(i18n.Supported); err != nil {
		return q.back("/panel/me", err)
	}
	if err := pn.Store.SetPrefs(q.user.ID, p); err != nil {
		return err
	}
	next := q.form("next")
	if !strings.HasPrefix(next, "/panel/") || strings.Contains(next, "//") || strings.ContainsAny(next, "\\\r\n") {
		next = "/panel/"
	}
	http.Redirect(q.w, q.r, next, http.StatusSeeOther)
	return nil
}

// inboxRow is one thing waiting for the person in the review inbox.
type inboxRow struct {
	Type  string // skill, memory, suggestion, curation
	Title string
	Sub   string
	Risk  string
	Who   string
	When  time.Time
	Link  string
	Late  bool
}

// reviewInbox gathers everything that waits for the person: skill
// proposals, memory to review, their own suggestions and curation.
func (pn *Panel) reviewInbox(q *req) error {
	base := "/panel/o/" + q.org
	var rows []inboxRow
	for _, p := range q.reviewable() {
		rows = append(rows, inboxRow{Type: "skill", Title: p.Skill, Sub: p.Layer, Risk: p.Risk, Who: p.Author, When: p.CreatedAt, Link: base + "/proposals/" + p.ID})
	}
	for _, it := range q.reviewQueue() {
		rows = append(rows, memoryRow("memory", it, base))
	}
	for _, it := range q.suggestions() {
		rows = append(rows, memoryRow("suggestion", it, base))
	}
	for _, v := range q.curation() {
		rows = append(rows, inboxRow{Type: "curation", Title: q.t(labelText("kind", v.Kind)), Sub: v.Project, Risk: v.Risk,
			When: v.CreatedAt, Link: base + "/curation#p" + strconv.FormatInt(v.ID, 10), Late: v.Late})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].When.After(rows[j].When) })
	tab := q.r.URL.Query().Get("type")
	counts := map[string]int{}
	var shown []inboxRow
	for _, r := range rows {
		counts[r.Type]++
		if tab == "" || tab == r.Type {
			shown = append(shown, r)
		}
	}
	return q.render("review", "Review inbox", "review", map[string]any{
		"Rows": shown, "All": len(rows), "Counts": counts, "Tab": tab,
		"MemoryOn": pn.Memory != nil, "CurationOn": pn.Curation != nil,
	})
}

func memoryRow(typ string, it memory.Item, base string) inboxRow {
	return inboxRow{Type: typ, Title: it.Title, Sub: it.Kind, Who: it.CreatedBy, When: it.CreatedAt, Link: base + "/memory/" + it.ID}
}

// serverZone names the server's time zone, or its offset when the system
// gives no name.
func serverZone() string {
	if z := time.Local.String(); z != "Local" && z != "" {
		return z
	}
	return time.Now().Format("UTC-07:00")
}
