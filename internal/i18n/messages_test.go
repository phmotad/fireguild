package i18n

import (
	"regexp"
	"testing"
)

func TestMessage(t *testing.T) {
	for in, want := range map[string]string{
		"invalid consolidation: 2026-12-22 has not ended yet":                                                             "consolidação inválida: 2026-12-22 ainda não terminou",
		"invalid: the project has cards: their ids would change":                                                          "inválido: o projeto já tem cards: os códigos deles mudariam",
		"this week was already curated; force runs it again":                                                              "esta semana já passou pela curadoria; marque a opção de rodar de novo para repetir",
		"only the first 3 of 9 batches were read; stopped: the monthly model budget is used up":                           "só os primeiros 3 de 9 lotes foram lidos; parou: o orçamento mensal de modelos acabou",
		"only 5 groups of related items were reviewed; the rest wait for the next run; a group was not reviewed: timeout": "só 5 grupos de itens relacionados foram revisados; os outros esperam a próxima rodada; um grupo não foi revisado: timeout",
		"a text nobody translated; with %d in it":                                                                         "a text nobody translated; with %d in it",
		"100% of it": "100% of it",
		"":           "",
	} {
		if got := Message(Portuguese, in); got != want {
			t.Errorf("Message(%q)\n got %q\nwant %q", in, got, want)
		}
		if got := Message(English, in); got != in {
			t.Errorf("English changed %q to %q", in, got)
		}
	}
}

// Message fills the translation's verbs in order, so both sides need the
// same ones in the same order.
func TestFormatsKeepTheirValues(t *testing.T) {
	verbs := regexp.MustCompile(`%[a-z]`)
	for _, f := range Formats {
		en, pt := verbs.FindAllString(f, -1), verbs.FindAllString(T(Portuguese, f), -1)
		if len(en) != len(pt) {
			t.Errorf("%q has %v, its translation %v", f, en, pt)
			continue
		}
		for i := range en {
			if en[i] != pt[i] {
				t.Errorf("%q has %v, its translation %v", f, en, pt)
				break
			}
		}
	}
}
