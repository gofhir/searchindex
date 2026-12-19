// Package escape implementa las reglas de escape que FHIR define para los
// valores de los parámetros de búsqueda y la división de valores que tiene que
// respetarlas.
//
// Origen: tomado de gofhir/server (internal/search/escape, congelado; misma
// licencia MIT y mismo autor), con sus tests y su fuzzing. Se descartaron
// TypeSplitsAgain, UnescapeUnlessSplitAgain, UnescapeAtLeaf y EscapeForLeaf: eran
// la regla de quién desescapa entre el parser y los backends de almacenamiento
// de server, con nombres de tipos de parámetro escritos en el código. Aquí
// ese orden lo fija query.Parse con los tipos que lee de Definitions (plan 010,
// D1).
//
// R4 search.html §3.1.1.7 y R5 §3.2.1.7 (Escaping Search Parameters) dan a
// `$`, `,` y `|` un significado estructural dentro de un valor y hacen de `\`
// el escape de los tres y de sí mismo:
//
//	code=a,b    dos valores, OR
//	code=a\,b   un valor, el literal «a,b»
//
// La especificación declara ilegal cualquier otro uso de `\` («The parameter
// value xx\xx is illegal»): una barra suelta es un error del cliente, no un
// literal.
//
// Este escape está en otro nivel que el porcentaje de la URL: el porcentaje se
// decodifica antes, y a este paquete llega el valor ya decodificado, con sus
// barras.
//
// # Contrato
//
// Cada uno de los tres pasos ocurre una vez y en este orden:
//
//  1. Validar el valor crudo antes de dividirlo. Un escape ilegal es un error,
//     no un valor que no casa con nada.
//  2. Dividir respetando los escapes y conservándolos: un valor de token se
//     corta por `,` primero y por `|` después, y los escapes tienen que
//     sobrevivir al primer corte.
//  3. Desescapar en la hoja, justo antes de comparar el texto.
//
// Desescapar antes rompe el paso 2 (`a\|b` llegaría como `a|b` y se cortaría
// en un sistema y un código que nunca existieron); desescapar dos veces es
// igual de incorrecto (`a\\,b` es el literal `a\,b`, y una segunda pasada lo
// volvería `a,b`). SplitPipe junta los pasos 2 y 3 porque nada divide más un
// sistema o un código. Las divisiones que no son hojas (SplitOR,
// SplitComponents, CutPipe, SplitPipeRaw) conservan los escapes y lo dicen en
// su nombre.
package escape

import (
	"fmt"
	"strings"
)

// escapable son los caracteres que `\` puede preceder: los tres estructurales
// y ella misma.
const escapable = `$,|\`

// Validate informa si s usa solo las secuencias de escape que define FHIR.
//
// Falla con una barra antes de cualquier otro carácter y con una barra al
// final, que la especificación llama ilegales. Se llama con el valor crudo,
// antes de dividirlo.
func Validate(s string) error {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		if i+1 >= len(s) {
			return fmt.Errorf("value ends with a lone %q: only %s may be escaped", `\`, quoteEscapable())
		}
		if !strings.ContainsRune(escapable, rune(s[i+1])) {
			return fmt.Errorf("illegal escape sequence %q: only %s may be escaped", s[i:i+2], quoteEscapable())
		}
		i++ // consume el carácter escapado: `\\,` no es `\` y luego `\,`
	}
	return nil
}

// quoteEscapable escribe el conjunto escapable para un mensaje de error.
func quoteEscapable() string {
	parts := make([]string, 0, len(escapable))
	for _, ch := range escapable {
		parts = append(parts, fmt.Sprintf("%q", string(ch)))
	}
	return strings.Join(parts, ", ")
}

// Unescape resuelve las secuencias de escape de s: `\,` pasa a `,` y `\\` a
// `\`.
//
// Se llama en la hoja, sobre un valor que no se vuelve a dividir. Es total a
// propósito: una secuencia ilegal que pasó sin Validate conserva sus dos
// caracteres, sin pánico ni pérdida de datos.
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		if !strings.ContainsRune(escapable, rune(s[i+1])) {
			// Ilegal según la especificación: Validate la rechaza. Aquí se
			// conserva tal cual, para que un camino que no validó dé «no
			// casa» y no un valor cambiado en silencio.
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i+1])
		i++
	}
	return b.String()
}

// Escape es la inversa de Unescape: escapa lo que se leería como separador,
// de modo que Unescape(Escape(s)) == s.
func Escape(s string) string {
	if !strings.ContainsAny(s, escapable) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		if strings.ContainsRune(escapable, rune(s[i])) {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// JoinToken escapa cada parte y las une con `|`: compone un `system|code` o un
// `number|system|code` desde datos propios. Es exacta, porque ninguna `|`
// tiene que adivinarse como separador.
func JoinToken(parts ...string) string {
	escaped := make([]string, len(parts))
	for i, p := range parts {
		escaped[i] = Escape(p)
	}
	return strings.Join(escaped, "|")
}

// EscapeKeepingPipes escapa un valor compuesto de datos propios y conserva las
// `|` como separadores. Toda `|` se toma por separador, así que es exacta solo
// si una `|` literal está, a lo más, en la última parte (SplitPipe corta un
// número acotado de veces y deja el resto entero). Donde las partes siguen
// separadas, JoinToken.
func EscapeKeepingPipes(value string) string {
	if !strings.ContainsAny(value, escapable) {
		return value
	}
	parts := strings.Split(value, "|")
	for i, p := range parts {
		parts[i] = Escape(p)
	}
	return strings.Join(parts, "|")
}

// SplitOR divide s por las comas sin escapar, el separador OR entre los
// valores de un parámetro. Conserva los escapes: quien interpreta el tipo del
// parámetro divide después por `|` o `$`. Siempre devuelve al menos una parte;
// un valor vacío da [""] como strings.Split.
func SplitOR(s string) []string {
	return splitUnescaped(s, ',', -1)
}

// SplitComponents divide s por los `$` sin escapar, el separador entre los
// componentes de un composite. Conserva los escapes: cada componente es un
// valor con tipo que se divide más.
func SplitComponents(s string) []string {
	return splitUnescaped(s, '$', -1)
}

// SplitPipe divide s por las `|` sin escapar en a lo más n partes (n < 0 sin
// límite) y desescapa cada una. Es la división de hoja de los tipos que llevan
// `|` dentro de un valor (token `system|code`, quantity
// `value|system|code`).
func SplitPipe(s string, n int) []string {
	parts := splitUnescaped(s, '|', n)
	for i, p := range parts {
		parts[i] = Unescape(p)
	}
	return parts
}

// SplitPipeRaw es SplitPipe sin desescapar.
func SplitPipeRaw(s string, n int) []string {
	return splitUnescaped(s, '|', n)
}

// CutPipe corta s en la primera `|` sin escapar, conservando los escapes de las
// dos mitades. Es como strings.Cut.
func CutPipe(s string) (before, after string, found bool) {
	if i := indexUnescaped(s, '|'); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
}

// HasPipe informa si s tiene una `|` sin escapar, es decir, si está en la forma
// `system|code` y no es un código con una `|` literal.
func HasPipe(s string) bool {
	return indexUnescaped(s, '|') >= 0
}

// indexUnescaped devuelve el índice del primer sep sin escapar, o -1.
func indexUnescaped(s string, sep byte) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++ // salta lo que escapa, sea separador o no
		case sep:
			return i
		}
	}
	return -1
}

// splitUnescaped divide s por sep sin escapar en a lo más n partes (n < 0 sin
// límite), sin tocar las secuencias de escape.
func splitUnescaped(s string, sep byte, n int) []string {
	if n == 0 {
		return nil
	}
	// Camino rápido: sin barras, la biblioteca estándar es exacta.
	if !strings.Contains(s, `\`) {
		return strings.SplitN(s, string(sep), n)
	}
	parts := make([]string, 0, 4)
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case sep:
			if n > 0 && len(parts) == n-1 {
				// La última parte permitida toma el resto, separadores incluidos.
				return append(parts, s[start:])
			}
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}
