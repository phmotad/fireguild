package main

import (
	"fmt"
	"io"
	"os"

	"github.com/phmotad/fireguild/internal/i18n"
)

// cliLang is the language of the CLI's help and messages: FIREGUILD_LANG,
// then the locale (LANG and friends), then English. Output scripts read
// (ids, tables, JSON) is the same in every language.
var cliLang = i18n.FromEnv(os.Getenv)

// tr translates a text, formatting it with args when there are any.
func tr(text string, args ...any) string { return i18n.T(cliLang, text, args...) }

// sayf prints a translated format.
func sayf(w io.Writer, format string, args ...any) { fmt.Fprint(w, tr(format, args...)) }

// sayln prints a translated line.
func sayln(w io.Writer, text string) { fmt.Fprintln(w, tr(text)) }

// errorf is fmt.Errorf with a translated format (%w still wraps).
func errorf(format string, args ...any) error { return fmt.Errorf(tr(format), args...) }

// help is the usage text in the CLI's language.
func help() string {
	if cliLang == i18n.Portuguese {
		return usagePT
	}
	return usage
}
