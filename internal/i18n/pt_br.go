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
// comments.
//
//go:embed catalog/pt-BR.txt
var ptBR string

var portuguese = parseCatalog(ptBR)

const arrow = " ⇒ "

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
		if tr == "=" {
			tr = en
		}
		m[en] = tr
	}
	return m
}
