package i18n

import (
	_ "embed"
	"strings"
)

// The pt-BR catalog lives in catalog/pt-BR.txt, one entry per line:
//
//	English text ⇒ texto em português
//
// "⇒ =" keeps the English text: names, commands, examples and enum
// values that must match the CLI and the docs. Lines starting with # are
// comments. A text with line breaks writes them as \n.
//
//go:embed catalog/pt-BR.txt
var ptBR string

var portuguese = parseCatalog(ptBR)

const arrow = " ⇒ "

var unescape = strings.NewReplacer(`\n`, "\n")

func parseCatalog(src string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		en, tr, ok := strings.Cut(line, arrow)
		if !ok {
			continue
		}
		en = unescape.Replace(en)
		if tr == "=" {
			tr = en
		} else {
			tr = unescape.Replace(tr)
		}
		m[en] = tr
	}
	return m
}
