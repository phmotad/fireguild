package panel

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

// md renders the markdown that people and agents write (card details,
// memory, skills) for the panel. The text comes from agents, so it is
// rendered safe: raw HTML is dropped, and links and images with a
// dangerous scheme (javascript:, data: and the like) lose their address.
var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(html.WithHardWraps()),
)

// markdown is the "markdown" template func.
func markdown(src string) template.HTML {
	var b bytes.Buffer
	if err := md.Convert([]byte(src), &b); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>")
	}
	out := b.String()
	// Links leave the panel in a new tab and tell nothing about it.
	out = strings.ReplaceAll(out, "<a href=", `<a rel="noopener noreferrer nofollow" target="_blank" href=`)
	return template.HTML(`<div class="md">` + out + `</div>`)
}
