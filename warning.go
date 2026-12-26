package searchindex

import (
	"fmt"
	"strings"
)

// WarningKind es la clase de una Warning (plan 010, D2). Quien consulta el
// índice decide por la clase y nunca por el texto de Reason: el texto es para
// personas y puede cambiar.
type WarningKind string

const (
	// WarningNoValue: un elemento presente sin valor, por ejemplo con solo
	// extensiones (data-absent-reason). Es una ausencia conocida: el parámetro
	// no tiene entradas y no hay nada que se haya perdido.
	WarningNoValue WarningKind = "no-value"
	// WarningIncomplete: un error de evaluación, o un valor que no se pudo
	// leer y se perdió, también cuando la entrada se armó con el resto (la
	// envolvente de un Timing sin un event ilegible). El índice de ese
	// parámetro puede estar incompleto.
	WarningIncomplete WarningKind = "incomplete"
	// WarningNote: el valor está completo y la advertencia es informativa
	// (reasonInvalidForm y reasonNoZone conservan el intervalo).
	WarningNote WarningKind = "note"
)

// Motivos de las advertencias que no son de un tipo de parámetro. Los de
// fechas y cantidades están en adr001.go.
const (
	reasonEvaluationPrefix = "evaluation error: "
	reasonUnresolvedPrefix = "the model did not resolve the value type ("
	reasonNoEntriesSuffix  = " produced no entries"
	reasonNotLiteralPrefix = "not a valid literal reference: "
	reasonCompositePrefix  = "composite component "
	// reasonFragmentTarget: resolve() recibió una referencia a un contenido de otro
	// recurso (`Tipo/id#hijo`); el resolvedor solo ve el texto y el tipo del hijo no
	// sale de él (plan 012, D3). Un filtro `resolve() is X` no lo puede decidir.
	reasonFragmentTarget = "reference to a contained resource of another resource: its type is not known from the text, so a type filter cannot decide it"
)

// reasonKinds es la clase de cada motivo fijo. TestWarningKinds comprueba que
// toda constante reason* de adr001.go está aquí.
var reasonKinds = map[string]WarningKind{
	// fechas (ADR-008)
	reasonUnparseable:   WarningIncomplete, // el valor se perdió
	reasonInvalidForm:   WarningNote,       // conserva el intervalo
	reasonNoZone:        WarningNote,       // conserva el intervalo
	reasonNoLocalTime:   WarningIncomplete,
	reasonNoLocalDay:    WarningIncomplete,
	reasonZoneData:      WarningIncomplete,
	reasonPeriodNoBound: WarningNoValue, // un Period sin start ni end no trae valor
	reasonPeriodInverse: WarningIncomplete,
	reasonTimingNoBound: WarningNoValue, // un Timing sin límites absolutos
	// cantidades (plan 003)
	reasonQuantityNoValue:   WarningNoValue,
	reasonQuantityNotNumber: WarningIncomplete,
	reasonRangeNoBound:      WarningNoValue,
	reasonRangeBoundNoValue: WarningNoValue,
	reasonRangeUnits:        WarningNote, // la entrada conserva los dos límites completos
	reasonSampledNoData:     WarningNoValue,
	reasonSampledUnreadable: WarningIncomplete,
	reasonSampledNoOrigin:   WarningNoValue,
	// special near (plan 004)
	reasonPositionIncomplete: WarningIncomplete,
	reasonFragmentTarget:     WarningIncomplete, // el filtro de tipo pudo perder la entrada
	reasonPositionOutOfRange: WarningNoValue,    // fuera de WGS84: no casa, no hay nada perdido (plan 011b, D5)
}

// kindOfReason clasifica un motivo. Los motivos con una parte variable (el
// texto del error, el tipo del valor) se reconocen por su forma. Un motivo sin
// clase da "": TestWarningKinds y el dorado lo detectan.
func kindOfReason(reason string) WarningKind {
	if k, ok := reasonKinds[reason]; ok {
		return k
	}
	switch {
	case strings.HasPrefix(reason, reasonEvaluationPrefix), strings.HasPrefix(reason, reasonUnresolvedPrefix):
		return WarningIncomplete
	case strings.HasPrefix(reason, reasonNotLiteralPrefix):
		return WarningNote
	case strings.HasPrefix(reason, reasonCompositePrefix):
		switch {
		case strings.Contains(reason, ": evaluation error: "):
			return WarningIncomplete
		case strings.HasSuffix(reason, reasonNoEntriesSuffix):
			return WarningNoValue
		case strings.Contains(reason, ": value type "):
			return WarningNote
		}
	case strings.HasPrefix(reason, "a value of type ") && strings.HasSuffix(reason, reasonNoEntriesSuffix):
		return WarningNoValue
	}
	return ""
}

func newWarning(param, expression, reason, value string) Warning {
	return Warning{Param: param, Expression: expression, Reason: reason, Value: value, Kind: kindOfReason(reason)}
}

func reasonUnresolved(valueType string) string { return reasonUnresolvedPrefix + valueType + ")" }

func reasonNoEntries(valueType string) string {
	return "a value of type " + valueType + reasonNoEntriesSuffix
}

func reasonCompositeNoEntries(component int, valueType string) string {
	return fmt.Sprintf("%s%d: a value of type %s%s", reasonCompositePrefix, component, valueType, reasonNoEntriesSuffix)
}

// KindOfReason es la clase que recibe una advertencia con ese motivo; vacía si
// el motivo no tiene clase. Es el punto de entrada de TestWarningKinds.
func KindOfReason(reason string) WarningKind { return kindOfReason(reason) }
