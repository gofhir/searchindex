package searchindex

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NormalizeString es la forma de comparación de una búsqueda string: R4
// search.html §3.1.1.4.8 la pide «insensitive to casing and included
// combining characters, like accents or other diacritical marks».
//
// Descompone en NFD, quita las marcas combinantes (Mn, Mc, Me), pasa a
// minúsculas y colapsa los espacios. La puntuación se conserva y no se hace
// case folding (ß sigue siendo ß): decisiones del plan 001, revisables cuando
// escritura y búsqueda cambien juntas.
//
// El query builder tiene que normalizar el valor buscado con esta misma
// función, o las búsquedas no coinciden.
//
// La normalización Unicode solo está definida sobre texto válido y FHIR exige
// UTF-8 (R4 json.html), así que las secuencias inválidas pasan primero a
// U+FFFD; sin eso NFD deja sin descomponer el carácter siguiente y la función
// no es idempotente (caso encontrado por FuzzNormalizeString).
func NormalizeString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range norm.NFD.String(strings.ToValidUTF8(s, "�")) {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me):
			continue
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
