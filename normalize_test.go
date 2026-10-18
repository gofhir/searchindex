package searchindex

import (
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// R4 search.html §3.1.1.4.8: la búsqueda string es «insensitive to casing and
// included combining characters, like accents or other diacritical marks».
// Plan 001 §2.3: la puntuación se conserva y los espacios se colapsan.
func TestNormalizeString(t *testing.T) {
	cases := map[string]string{
		"Núñez":           "nunez",
		"GARCÍA":          "garcia",
		"Müller":          "muller",
		"François":        "francois",
		"  Ana   María  ": "ana maria",
		"Ana\tMaría\n":    "ana maria",
		"O'Brien":         "o'brien", // la puntuación se conserva (decisión del plan 001)
		"Dr. José":        "dr. jose",
		"ß":               "ß", // sin case folding (decisión del plan 001)
		"":                "",
		"ĀĒĪŌŪ":           "aeiou",
		"Ελληνικά":        "ελληνικα",
	}
	for in, want := range cases {
		if got := NormalizeString(in); got != want {
			t.Errorf("NormalizeString(%q) = %q, se esperaba %q", in, got, want)
		}
	}
}

// FuzzNormalizeString: idempotente y sin marcas combinantes en la salida
// (plan 001 §4).
func FuzzNormalizeString(f *testing.F) {
	for _, s := range []string{"Núñez", "가", "क्षि", "é", "  a  b ", "ẞ", "⃝"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := NormalizeString(s)
		if again := NormalizeString(out); again != out {
			t.Fatalf("no idempotente: %q → %q → %q", s, out, again)
		}
		for _, r := range norm.NFD.String(out) {
			if unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me) {
				t.Fatalf("marca combinante %U en la salida de %q: %q", r, s, out)
			}
		}
	})
}
