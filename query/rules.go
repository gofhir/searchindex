package query

// Las reglas de consulta que la especificación define en prosa (plan 010,
// ADR-010): la tabla de modificadores por tipo de parámetro y versión, y los
// parámetros de control. Excepción a la regla 5 con su ADR; el test
// TestModifierMatrix recorre cada fila.

import (
	"fmt"
	"strings"
)

// state es lo que hace Parse con un modificador (ADR-010).
type state int

const (
	// stateIn: lo resuelve el 010.
	stateIn state = iota
	// stateTerminology: Parse lo acepta y Match pide la interfaz Terminology (D9).
	stateTerminology
	// stateError: el resultado lo define la implementación o la especificación
	// se contradice (ErrUnsupportedModifier).
	stateError
)

// family agrupa las versiones con el mismo texto de la especificación.
type family int

const (
	// familyR4 es R4 (4.0.x) y R4B (4.3.x): R4 search.html §3.1.1.4.
	familyR4 family = iota
	// familyR5 es R5 (5.0.x): R5 search.html §3.2.1.5.
	familyR5
)

func familyOf(fhirVersion string) (family, error) {
	switch {
	case strings.HasPrefix(fhirVersion, "4.0."), strings.HasPrefix(fhirVersion, "4.3."):
		return familyR4, nil
	case strings.HasPrefix(fhirVersion, "5.0."):
		return familyR5, nil
	}
	return 0, fmt.Errorf("query: no modifier table for FHIR version %q", fhirVersion)
}

// Tipos de SearchParameter (search-param-type) que usa la tabla.
const (
	tNumber    = "number"
	tDate      = "date"
	tString    = "string"
	tToken     = "token"
	tReference = "reference"
	tComposite = "composite"
	tQuantity  = "quantity"
	tURI       = "uri"
	tSpecial   = "special"
)

// Modificadores.
const (
	modMissing    = "missing"
	modExact      = "exact"
	modContains   = "contains"
	modText       = "text"
	modTextAdv    = "text-advanced"
	modCodeText   = "code-text"
	modNot        = "not"
	modIn         = "in"
	modNotIn      = "not-in"
	modAbove      = "above"
	modBelow      = "below"
	modOfType     = "of-type"
	modIdentifier = "identifier"
)

// modifierRow es una fila de la ADR-010: un modificador sobre un tipo de
// parámetro en una familia de versiones.
type modifierRow struct {
	Modifier  string
	ParamType string
	Family    family
	State     state
	// Section es la sección de la especificación de la que sale la fila.
	Section string
	// TU marca los modificadores de R5 con estado «trial use».
	TU bool
}

// modifierTable es la tabla completa (ADR-010). El modificador [type] de las
// referencias no está: es el nombre de un tipo de recurso, y se valida con los
// target del parámetro.
var modifierTable = buildTable()

func buildTable() []modifierRow {
	var rows []modifierRow
	add := func(f family, st state, section string, tu bool, types []string, mods ...string) {
		for _, t := range types {
			for _, m := range mods {
				rows = append(rows, modifierRow{Modifier: m, ParamType: t, Family: f, State: st, Section: section, TU: tu})
			}
		}
	}
	one := func(t string) []string { return []string{t} }

	// R4 y R4B (R4 search.html §3.1.1.4).
	add(familyR4, stateIn, "§3.1.1.4.4 y §3.1.1.4.18", false,
		[]string{tNumber, tDate, tString, tToken, tReference, tQuantity, tURI}, modMissing)
	add(familyR4, stateIn, "§3.1.1.4.8", false, one(tString), modExact, modContains)
	add(familyR4, stateError, "§3.1.1.4.8", false, one(tString), modText)
	add(familyR4, stateIn, "§3.1.1.4.10", false, one(tToken), modText, modNot, modOfType)
	add(familyR4, stateTerminology, "§3.1.1.4.10", false, one(tToken), modIn, modNotIn, modAbove, modBelow)
	add(familyR4, stateIn, "§3.1.1.4.12", false, one(tReference), modIdentifier)
	// :above y :below sobre una referencia: un canonical es la versión
	// (§3.1.1.4.13, fase A de la 011b) y lo demás la jerarquía del tipo
	// destino (§3.1.1.4.14, fase C1; ADR-013). Lo decide el valor.
	add(familyR4, stateIn, "§3.1.1.4.14", false, one(tReference), modAbove)
	add(familyR4, stateIn, "§3.1.1.4.13 y §3.1.1.4.14", false, one(tReference), modBelow)
	add(familyR4, stateIn, "§3.1.1.4.9", false, one(tURI), modAbove, modBelow)

	// R5 (R5 search.html §3.2.1.5).
	add(familyR5, stateIn, "§3.2.1.5.5.9", false,
		[]string{tNumber, tDate, tString, tToken, tReference, tQuantity, tURI}, modMissing)
	add(familyR5, stateIn, "§3.2.1.5.5.5 y §3.2.1.5.5.4", false, one(tString), modExact, modContains)
	add(familyR5, stateError, "§3.2.1.5.5.14", false, one(tString), modText)
	add(familyR5, stateIn, "§3.2.1.5.5.13 y §3.2.1.5.5.10", false, one(tToken), modText, modNot)
	add(familyR5, stateIn, "§3.2.1.5.5.12", false, one(tToken), modOfType)
	add(familyR5, stateIn, "§3.2.1.5.5.3", true, []string{tToken, tReference}, modCodeText)
	add(familyR5, stateError, "§3.2.1.5.5.15", true, []string{tToken, tReference}, modTextAdv)
	add(familyR5, stateTerminology, "§3.2.1.5.5.7", false, one(tToken), modIn)
	add(familyR5, stateTerminology, "§3.2.1.5.5.1 y §3.2.1.5.5.2", false, one(tToken), modAbove, modBelow)
	add(familyR5, stateTerminology, "§3.2.1.5.5.11", true, one(tToken), modNotIn)
	// §3.2.1.5.5 lista :not-in para reference, pero §3.2.1.5.5.11 solo lo define
	// para token: contradicción de la especificación (ADR-010).
	add(familyR5, stateError, "§3.2.1.5.5 contra §3.2.1.5.5.11", true, one(tReference), modNotIn)
	add(familyR5, stateIn, "§3.2.1.5.5.6", false, one(tReference), modIdentifier)
	add(familyR5, stateIn, "§3.2.1.5.5.13", true, one(tReference), modText)
	add(familyR5, stateIn, "§3.2.1.5.6.1", false, one(tReference), modAbove)
	add(familyR5, stateIn, "§3.2.1.6.2", false, one(tReference), modBelow)
	add(familyR5, stateIn, "§3.2.1.5.5.1 y §3.2.1.5.5.2", false, one(tURI), modAbove, modBelow)
	add(familyR5, stateIn, "§3.2.1.5.5.4", true, one(tURI), modContains)
	return rows
}

// lookupModifier busca la fila de un modificador para un tipo y una familia.
func lookupModifier(f family, paramType, modifier string) (modifierRow, bool) {
	for _, r := range modifierTable {
		if r.Family == f && r.ParamType == paramType && r.Modifier == modifier {
			return r, true
		}
	}
	return modifierRow{}, false
}

// controlParameters son los parámetros de control de la búsqueda, que no son
// filtros sobre un recurso: los de resultado y paginación (R4 search.html
// §3.1.2 y R5 su capítulo equivalente) y el formato. _has dejó de serlo en la
// 011a: es un filtro (ADR-012). Desde la fase A de la 011b, Parse entrega los
// de presentación en Query.Control, _contained y _containedType en su campo,
// _sort en Query.Sort y _include y _revinclude en Query.Includes (ADR-013).
var controlParameters = map[string]bool{
	"_count": true, "_sort": true, "_include": true, "_revinclude": true,
	"_summary": true, "_elements": true, "_total": true, "_contained": true,
	"_containedType": true, "_format": true, "_pretty": true,
	// R5 search.html «Modifying Search Results».
	"_graph": true, "_maxresults": true, "_score": true,
}

// Los nombres de los parámetros de control que cambian qué se busca
// (_contained, _containedType; R4 §3.1.1.5.5, R5 §3.2.1.7.8.4), excepción a la
// regla 5 con la ADR-013.
const (
	paramContained     = "_contained"
	paramContainedType = "_containedType"
)

// cutKey separa código[:modificador] de la clave de un parámetro.
func cutKey(key string) (code, mod string, hasMod bool) {
	return strings.Cut(key, ":")
}

// Gramática de las cadenas y de _has (R4 §3.1.1.4.15 y §3.1.1.4.16, R5
// §3.2.1.6.5 y §3.2.1.6.6), excepción a la regla 5 con la ADR-012: el
// separador de una cadena, el separador de las partes de un _has y la palabra
// que lo abre.
const (
	chainSeparator = "."
	hasKeyword     = "_has"
	hasSeparator   = ":"
)

// allResourceParameters son los «parameters for all resources» de R4
// search.html §3.1.1.4 (R5 §3.2.1.5) que algunas versiones no traen en su
// catálogo (en R4 _type y _list no tienen SearchParameter). Solo se consultan
// cuando el catálogo no define el código: lo que el package define manda.
var allResourceParameters = map[string]bool{
	"_type": true, "_list": true, "_text": true, "_content": true,
	"_query": true, "_filter": true,
}
