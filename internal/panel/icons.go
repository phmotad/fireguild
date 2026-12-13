package panel

import (
	"html/template"
	"strings"
	"unicode"
)

// icons are FireGuild's own, drawn on a 24 px grid: one stroked path
// each, round caps and joins, in the text color.
var icons = map[string]string{
	"home":         "M4 11l8-7 8 7M6 9.5V20h12V9.5M10 20v-5h4v5",
	"inbox":        "M4 13l2.5-8h11L20 13M4 13v6h16v-6M4 13h4.5l1 2.5h5l1-2.5H20",
	"git":          "M6 3.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5zM6 8.5v7M6 15.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5zM18 8.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM18 8.5c0 4-4 4-11 7.5",
	"user":         "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4.5 20.5c.8-3.6 3.9-6 7.5-6s6.7 2.4 7.5 6",
	"more":         "M5 12h.01M12 12h.01M19 12h.01",
	"sun":          "M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 2.5v2M12 19.5v2M4.6 4.6L6 6M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4L6 18M18 6l1.4-1.4",
	"moon":         "M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z",
	"monitor":      "M3 5h18v11H3zM8 20h8M12 16v4",
	"chevron":      "M9.5 6l6 6-6 6",
	"back":         "M14.5 6l-6 6 6 6",
	"alert":        "M12 3.5l9.5 16.5h-19zM12 10v4.5M12 17.5h.01",
	"clock":        "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 2",
	"copy":         "M9 9h11v11H9zM5 15H4V4h11v1",
	"x":            "M6 6l12 12M18 6L6 18",
	"globe":        "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM3 12h18M12 3c2.5 2.5 3.8 5.5 3.8 9s-1.3 6.5-3.8 9c-2.5-2.5-3.8-5.5-3.8-9S9.5 5.5 12 3z",
	"key":          "M12 11a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM12 11h9M18 11v3.5M15.5 11v2.5",
	"overview":     "M4 4h7v7H4zM13 4h7v4h-7zM13 10h7v10h-7zM4 13h7v7H4z",
	"cards":        "M4 5h4v14H4zM10 5h4v9h-4zM16 5h4v6h-4z",
	"sessions":     "M3 12h4l2-5 4 10 2-5h6",
	"people":       "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM3 20c0-3.3 2.7-6 6-6s6 2.7 6 6M16 4.5a3.5 3.5 0 0 1 0 6.5M18 14.5c1.9.8 3 2.9 3 5.5",
	"catalog":      "M5 4h10a3 3 0 0 1 3 3v13H8a3 3 0 0 1-3-3zM5 17a3 3 0 0 1 3-3h10M9 8h5",
	"proposal":     "M8.5 18a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM20.5 6a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM6 3.5v12M18 8.5c0 5-6 4.5-11 7.5",
	"pull-request": "M8.5 18a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM20.5 18a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0zM6 3.5v12M18 15.5V9a3 3 0 0 0-3-3h-4M13 3.5L10.5 6 13 8.5",
	"memory":       "M12 3l9 5-9 5-9-5zM3 12.5l9 5 9-5M3 17l9 5 9-5",
	"review":       "M12 3l7 3v6c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9V6zM8.5 12l2.5 2.5 4.5-5",
	"curation":     "M4 5h16l-6 7v6l-4 2v-8z",
	"evaluation":   "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 12h.01",
	"projects":     "M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z",
	"teams":        "M12 8a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM5 20a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM19 20a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5zM10.8 7.6l-4.6 8M13.2 7.6l4.6 8M7.5 17.5h9",
	"members":      "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4.5 20.5c.8-3.6 3.9-6 7.5-6s6.7 2.4 7.5 6",
	"tokens":       "M12 11a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM12 11h9M18 11v3.5M15.5 11v2.5",
	"connectors":   "M9 3v4M15 3v4M7 7h10v4a5 5 0 0 1-10 0zM12 16v5",
	"models":       "M7 7h10v10H7zM10 10h4v4h-4zM9.5 3v4M14.5 3v4M9.5 17v4M14.5 17v4M3 9.5h4M3 14.5h4M17 9.5h4M17 14.5h4",
	"webhook":      "M14 4a2 2 0 1 0-4 0 2 2 0 0 0 4 0zM12 6v8.5a4.5 4.5 0 0 1-9 0V12l2.5 2",
	"audit":        "M8 6h12M8 12h12M8 18h7M4 6h.01M4 12h.01M4 18h.01",
	"search":       "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM20 20l-4-4",
	"settings":     "M4 7h10M18 7h2M4 17h4M12 17h8M16 9a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM10 19a2 2 0 1 0 0-4 2 2 0 0 0 0 4z",
	"plus":         "M12 5v14M5 12h14",
	"check":        "M5 12.5l4.5 4.5L19 7.5",
	"switch":       "M8 9l4-4 4 4M8 15l4 4 4-4",
	"signout":      "M14 4h4a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-4M10 16l-4-4 4-4M6 12h10",
	"server":       "M4 5h16v6H4zM4 13h16v6H4zM8 8h.01M8 16h.01",
	"org":          "M4 20V8l8-4 8 4v12M9 20v-5h6v5M4 20h16",
	"terminal":     "M4 5h16v14H4zM8 10l3 2-3 2M13 15h3",
}

// icon draws one of the icons, sized by CSS (class i).
func icon(name string) template.HTML {
	d, ok := icons[name]
	if !ok {
		return ""
	}
	return template.HTML(`<svg class="i" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="` + d + `"/></svg>`)
}

// brandMark is FireGuild's shield with the forge's flame.
const brandMark = template.HTML(`<svg class="mark" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2.5l8 3v6.5c0 5-3.4 8.6-8 10-4.6-1.4-8-5-8-10V5.5z" fill="#E4572E"/><path d="M12 7c.5 2 2.8 3 2.8 5.8A2.8 2.8 0 0 1 12 15.6a2.8 2.8 0 0 1-2.8-2.8c0-1.4.8-2.2 1.4-2.8.2 1 .7 1.5 1.2 1.6C11.4 10 11.2 8.5 12 7z" fill="#FFF4EC"/></svg>`)

// initials are what an avatar shows: the first letters of up to two words.
func initials(s string) string {
	var out []rune
	for _, w := range strings.Fields(strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(s)) {
		r := []rune(w)
		out = append(out, unicode.ToUpper(r[0]))
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

// list5 packs a navlink's arguments: the page data, the path, the nav
// key, the icon, the label and a count (0 for none).
func list5(data any, path, nav, ico, label string, count any) []any {
	n := 0
	switch c := count.(type) {
	case int:
		n = c
	case int64:
		n = int(c)
	}
	var shown any
	if n > 0 {
		shown = n
	}
	return []any{data, path, nav, ico, label, shown}
}
