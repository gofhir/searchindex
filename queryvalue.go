package searchindex

// El parser de los valores de una consulta (plan 010, D1): el texto que llega
// en la URL, con la misma aritmética que Extract. Cada función recibe un valor
// ya separado del OR (la coma) y sin el prefijo, y desescapa en la hoja con
// query/escape (R4 search.html §3.1.1.7, R5 §3.2.1.7). Los nombres de
// parámetros y de modificadores no están aquí: son de query.Parse y su ADR-010.
//
// Las reglas que cambian con la versión son un dato (versionRules, ADR-011),
// no una rama del código.

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/gofhir/fhirpath/types"
	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex/query/escape"
)

// ErrInvalidValue envuelve a todo error de un valor de consulta mal formado.
var ErrInvalidValue = errors.New("searchindex: invalid search value")

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidValue, fmt.Sprintf(format, args...))
}

// ErrUnknownVersion: la versión de las definiciones no tiene reglas de consulta.
var ErrUnknownVersion = errors.New("searchindex: no search rules for this FHIR version")

func rulesFor(fhirVersion string) (versionRules, error) {
	for _, r := range versionRulesByPrefix {
		if strings.HasPrefix(fhirVersion, r.prefix) {
			return r.rules, nil
		}
	}
	return versionRules{}, fmt.Errorf("%w: %q", ErrUnknownVersion, fhirVersion)
}

// SplitPrefix separa el prefijo de un valor de number, date o quantity. Un
// valor que empieza con una letra tiene que empezar con dos minúsculas: son el
// prefijo, que no se valida aquí (es de quien conoce el comparator del
// parámetro). Sin letra inicial no hay prefijo.
func SplitPrefix(s string) (prefix, rest string, err error) {
	if s == "" || !unicode.IsLetter(rune(s[0])) {
		return "", s, nil
	}
	if len(s) < 2 || s[0] < 'a' || s[0] > 'z' || s[1] < 'a' || s[1] > 'z' {
		return "", "", invalidf("%q does not start with a prefix or a value", s)
	}
	return s[:2], s[2:], nil
}

// --- date ------------------------------------------------------------------

// ParseDateValue lee la gramática de fecha de una consulta (R4 §3.1.1.4.7, R5
// §3.2.1.5.8): yyyy[-mm[-dd[Thh:mm[:ss[.f+]][Z|(+|-)hh:mm]]]]. «Any degree of
// precision can be provided, but it SHALL be populated from the left» y «the
// minutes SHALL be present if an hour is present». La zona es opcional. Solo
// R5 admite la fracción, que se trunca al milisegundo (ADR-008). El valor se
// valida con DateValue.Range; aquí solo la forma.
func ParseDateValue(s, fhirVersion string) (DateValue, error) {
	rules, err := rulesFor(fhirVersion)
	if err != nil {
		return DateValue{}, err
	}
	s = escape.Unescape(s)
	bad := func() (DateValue, error) { return DateValue{}, invalidf("%q is not a date", s) }
	var v DateValue
	rest := s
	num := func(n int) (int, bool) {
		if len(rest) < n {
			return 0, false
		}
		x := 0
		for i := 0; i < n; i++ {
			if rest[i] < '0' || rest[i] > '9' {
				return 0, false
			}
			x = x*10 + int(rest[i]-'0')
		}
		rest = rest[n:]
		return x, true
	}
	eat := func(c byte) bool {
		if rest != "" && rest[0] == c {
			rest = rest[1:]
			return true
		}
		return false
	}
	var ok bool
	if v.Year, ok = num(4); !ok {
		return bad()
	}
	v.Precision = PrecisionYear
	if eat('-') {
		if v.Month, ok = num(2); !ok {
			return bad()
		}
		v.Precision = PrecisionMonth
		if eat('-') {
			if v.Day, ok = num(2); !ok {
				return bad()
			}
			v.Precision = PrecisionDay
			if eat('T') {
				if v.Hour, ok = num(2); !ok || !eat(':') {
					return bad()
				}
				if v.Minute, ok = num(2); !ok {
					return bad()
				}
				v.Precision = PrecisionMinute
				if eat(':') {
					if v.Second, ok = num(2); !ok {
						return bad()
					}
					v.Precision = PrecisionSecond
					if eat('.') {
						if !rules.fractionalSeconds {
							return DateValue{}, invalidf("%q: fractional seconds are not part of the date grammar in this FHIR version", s)
						}
						digits := 0
						for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
							digits++
						}
						if digits == 0 {
							return bad()
						}
						frac := (rest[:digits] + "000")[:3]
						v.Millisecond = int(frac[0]-'0')*100 + int(frac[1]-'0')*10 + int(frac[2]-'0')
						v.Precision = PrecisionMillisecond
						rest = rest[digits:]
					}
				}
				switch {
				case eat('Z'):
					v.HasZone = true
				case rest != "" && (rest[0] == '+' || rest[0] == '-'):
					sign := 1
					if rest[0] == '-' {
						sign = -1
					}
					rest = rest[1:]
					h, ok1 := num(2)
					if !ok1 || !eat(':') {
						return bad()
					}
					m, ok2 := num(2)
					if !ok2 {
						return bad()
					}
					// Gramática de dateTime: horas 00-13 con minutos 00-59, o 14:00.
					if m > 59 || h > 14 || (h == 14 && m != 0) {
						return bad()
					}
					v.HasZone = true
					v.OffsetMinutes = sign * (h*60 + m)
				}
			}
		}
	}
	if rest != "" {
		return bad()
	}
	if err := v.validate(); err != nil {
		return DateValue{}, fmt.Errorf("%w: %q: %v", ErrInvalidValue, s, err)
	}
	return v, nil
}

// --- number ----------------------------------------------------------------

// NumberValue es un número de una consulta con su rango implícito (R4
// §3.1.1.4.6, R5 §3.2.1.5.9): «Searching on decimals involves an implicit
// range» y su ancho sale de las cifras escritas.
type NumberValue struct {
	// Value conserva la escala del texto, como Number.Value.
	Value decimal.Decimal
	// Low y High son el rango implícito [Low, High).
	Low, High decimal.Decimal
}

// ParseNumberValue lee un número de consulta: la gramática de decimal
// (-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?). El rango implícito es
// ±0,5 unidades de su última cifra; con un exponente positivo, R4 y R4B usan
// una cifra menos (1e2 es [95, 105), §3.1.1.4.6) y R5, la misma regla que una
// escala negativa (1e2 es [50, 150), §3.2.1.5.9; ADR-011). Con la misma cota de
// tamaño que Extract (types.InDecimalRange).
func ParseNumberValue(s, fhirVersion string) (NumberValue, error) {
	rules, err := rulesFor(fhirVersion)
	if err != nil {
		return NumberValue{}, err
	}
	s = escape.Unescape(s)
	if !decimalGrammar(s) {
		return NumberValue{}, invalidf("%q is not a number", s)
	}
	d, err := decimal.NewFromString(s)
	if err != nil || !types.InDecimalRange(d) {
		return NumberValue{}, invalidf("%q is not a number in range", s)
	}
	exp := d.Exponent() // la escala del texto: 1e2 → 2, 1.50 → -2
	if rules.exponentShift && exp > 0 {
		exp--
	}
	half := decimal.New(5, int32(exp)-1) // 0,5 · 10^exp
	return NumberValue{Value: d, Low: d.Sub(half), High: d.Add(half)}, nil
}

// decimalGrammar: -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)? (datatypes.html,
// decimal).
func decimalGrammar(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	digits := func() int {
		n := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			n++
		}
		return n
	}
	start := i
	n := digits()
	if n == 0 || (n > 1 && s[start] == '0') {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		if digits() == 0 {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if digits() == 0 {
			return false
		}
	}
	return i == len(s)
}

// Approx es el rango de «ap» sobre un número: el 10 % del valor a cada lado
// (R4 §3.1.1.4.5: «the recommended value for the approximation is 10% of the
// stated value»; ADR-011).
func (n NumberValue) Approx() (low, high decimal.Decimal) {
	// Shift es exacto; Div redondea a DivisionPrecision y perdería 1e-17.
	delta := n.Value.Abs().Shift(-1)
	return n.Value.Sub(delta), n.Value.Add(delta)
}

// --- quantity --------------------------------------------------------------

// QuantityValue es una cantidad de consulta: number, number|system|code o
// number||code (R4 §3.1.1.4.11, R5 §3.2.1.5.10).
type QuantityValue struct {
	Number NumberValue
	System string
	Code   string
	// HasSystem y HasCode: la consulta restringe el sistema o el código. Sin
	// ninguno, casa con cualquier unidad.
	HasSystem, HasCode bool
}

// ParseQuantityValue lee una cantidad sin su prefijo.
func ParseQuantityValue(s, fhirVersion string) (QuantityValue, error) {
	parts := escape.SplitPipeRaw(s, -1)
	switch len(parts) {
	case 1:
	case 3:
		if parts[2] == "" {
			return QuantityValue{}, invalidf("%q: a quantity with a system needs a code", s)
		}
	default:
		return QuantityValue{}, invalidf("%q is not number, number|system|code or number||code", s)
	}
	n, err := ParseNumberValue(parts[0], fhirVersion)
	if err != nil {
		return QuantityValue{}, err
	}
	q := QuantityValue{Number: n}
	if len(parts) == 3 {
		q.System, q.Code = escape.Unescape(parts[1]), escape.Unescape(parts[2])
		q.HasSystem, q.HasCode = q.System != "", true
	}
	return q, nil
}

// --- token -----------------------------------------------------------------

// TokenValue es un valor de token: code, sys|code, |code o sys| (R4
// §3.1.1.4.10, R5 §3.2.1.5.11).
type TokenValue struct {
	System string
	Code   string
	// HasSystem: la consulta restringe el sistema; con System vacío es «|code»,
	// un código sin sistema. HasCode es falso en «sys|».
	HasSystem bool
	HasCode   bool
}

// ParseTokenValue lee un valor de token. «|» solo no restringe nada y es un
// error (06 §2.2: ensanchamiento silencioso del legacy).
func ParseTokenValue(s string) (TokenValue, error) {
	parts := escape.SplitPipe(s, 3)
	switch len(parts) {
	case 1:
		if parts[0] == "" {
			return TokenValue{}, invalidf("empty token value")
		}
		return TokenValue{Code: parts[0], HasCode: true}, nil
	case 2:
		if parts[0] == "" && parts[1] == "" {
			return TokenValue{}, invalidf("%q restricts neither the system nor the code", s)
		}
		return TokenValue{System: parts[0], Code: parts[1], HasSystem: true, HasCode: parts[1] != ""}, nil
	}
	return TokenValue{}, invalidf("%q has more than one system separator", s)
}

// OfTypeValue es el valor de :of-type: system|code|value (R4 §3.1.1.4.10, R5
// §3.2.1.5.5.12). Los tres campos son obligatorios.
type OfTypeValue struct{ System, Code, Value string }

// ParseOfTypeValue lee system|code|value. Un mal formado es un error (06
// §2.2).
func ParseOfTypeValue(s string) (OfTypeValue, error) {
	parts := escape.SplitPipe(s, -1)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return OfTypeValue{}, invalidf("%q is not system|code|value with all three parts", s)
	}
	return OfTypeValue{System: parts[0], Code: parts[1], Value: parts[2]}, nil
}

// --- reference -------------------------------------------------------------

// ReferenceValue es un valor de referencia de una consulta (R4 §3.1.1.4.12,
// R5 §3.2.1.5.12): [id], [type]/[id], una URL absoluta, y url|version de un
// canonical.
type ReferenceValue struct {
	// Reference es la lectura con ParseReference; para un id solo, Kind es
	// KindRelative con Type vacío y IDOnly en true.
	Reference Reference
	IDOnly    bool
}

// ParseReferenceValue lee un valor de referencia. Una forma que
// ParseReference no reconoce es un error: no se ensancha a otra cosa.
func ParseReferenceValue(s string, isResource func(string) bool) (ReferenceValue, error) {
	return parseReferenceValue(s, isResource, false)
}

// ParseReferenceValueFor es ParseReferenceValue con las reglas de la versión de
// FHIR (ParseReferenceFor): en R5 `Tipo/id#hijo` es un contenido de otro
// recurso (plan 012, D3). Una URL absoluta con fragmento se lee, como siempre,
// como un canonical con fragmento: que sea de este servidor lo decide la base.
func ParseReferenceValueFor(s string, isResource func(string) bool, fhirVersion string) (ReferenceValue, error) {
	return parseReferenceValue(s, isResource, qualifiedContainedFor(fhirVersion))
}

func parseReferenceValue(s string, isResource func(string) bool, qualified bool) (ReferenceValue, error) {
	if parts := escape.SplitPipe(s, 3); len(parts) > 1 {
		// url|version de un canonical (R4 §3.1.1.4.13, R5 §3.2.1.6.2). La URL se
		// valida con las mismas reglas que la forma sin versión.
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return ReferenceValue{}, invalidf("%q is not url|version", s)
		}
		if !validCanonicalURL(parts[0]) {
			return ReferenceValue{}, invalidf("%q: the url of url|version is not an absolute URL or a URN", s)
		}
		// El fragmento va en su campo, como lo escribe Extract (plan 011b, D6).
		url, version, fragment := splitCanonical(parts[0], parts[1], true)
		if url == "" || version == "" {
			return ReferenceValue{}, invalidf("%q is not url|version", s)
		}
		return ReferenceValue{Reference: Reference{Kind: KindCanonical, URL: url, Version: version, Fragment: fragment}}, nil
	}
	text := escape.Unescape(s)
	if validID(text) {
		return ReferenceValue{Reference: Reference{Kind: KindRelative, ID: text, URL: text}, IDOnly: true}, nil
	}
	// Una URL absoluta con fragmento sigue siendo, como valor, un canonical con
	// fragmento (abajo): si es de este servidor lo decide quien consulta, con la
	// base (Parse, plan 012, D3). Solo `Tipo/id#hijo` es una referencia calificada.
	r := parseReference(text, isResource, qualified && !strings.Contains(text, "://"))
	if r.Kind == KindUnknown && isURLWithQueryOrFragment(text) {
		// Una URL absoluta con consulta o fragmento no es una referencia
		// literal, pero sí un valor válido de un canonical: «Like other URIs,
		// elements of type canonical may also have #fragment references»
		// (datatypes.html, canonical), y Extract lo guarda así (Kind canonical,
		// la URL tal cual). Casa por la URL exacta, sin versión (ADR-011,
		// enmienda de la ronda 1 de la 010b).
		url, fragment := cutFragment(text)
		return ReferenceValue{Reference: Reference{Kind: KindCanonical, URL: url, Fragment: fragment}}, nil
	}
	if r.Kind == KindUnknown {
		return ReferenceValue{}, invalidf("%q is not an id, Type/id or an absolute URL", text)
	}
	if r.Kind == KindAbsolute && strings.Contains(text, "://") && !validAbsoluteURL(text) {
		return ReferenceValue{}, invalidf("%q is not a well-formed absolute URL (scheme and host are required)", text)
	}
	return ReferenceValue{Reference: r}, nil
}

// isURLWithQueryOrFragment: una URL absoluta bien formada que lleva `?` o `#`
// después de su host. Un `#id` solo (un contenido) y una ruta relativa con
// fragmento no lo son.
func isURLWithQueryOrFragment(s string) bool {
	return validAbsoluteURL(s) && strings.ContainsAny(s, "?#")
}

// validAbsoluteURL: esquema de RFC 3986 §3.1, «://» y una autoridad con host
// no vacío (§3.2: sin userinfo@ ni :puerto). Se escribió a mano porque
// `net/url` acepta `1://` y las rutas sin autoridad.
func validAbsoluteURL(s string) bool {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || !validURLScheme(scheme) {
		return false
	}
	// La autoridad llega hasta el primer «/», «?» o «#».
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	host := rest
	if strings.HasPrefix(rest, "[") { // IP literal: [::1]:80
		if end := strings.Index(rest, "]"); end > 0 {
			host = rest[:end+1]
		}
	} else if i := strings.LastIndex(rest, ":"); i >= 0 {
		host = rest[:i]
	}
	return host != "" && host != "[]"
}

// validCanonicalURL: la URL de un url|version es una URL absoluta bien formada
// o una URN, las dos formas que un canonical toma en la consulta.
func validCanonicalURL(u string) bool {
	if strings.Contains(u, "://") {
		return validAbsoluteURL(u)
	}
	return strings.HasPrefix(u, "urn:") && len(u) > len("urn:")
}

// validURLScheme: ALPHA *( ALPHA / DIGIT / "+" / "-" / "." ) (RFC 3986 §3.1).
func validURLScheme(s string) bool {
	for i, c := range s {
		alpha := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !alpha && (i == 0 || !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return false
		}
	}
	return s != ""
}

// --- uri -------------------------------------------------------------------

// ParseURIValue lee un valor de uri: coincidencia exacta (R4 §3.1.1.4.9), que
// distingue mayúsculas y acentos. Se desescapa y no se divide por `|`.
func ParseURIValue(s string) (string, error) {
	u := escape.Unescape(s)
	if u == "" {
		return "", invalidf("empty uri value")
	}
	return u, nil
}
