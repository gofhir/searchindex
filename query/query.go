// Package query es el modelo de consulta de searchindex (plan 010, D-3.1):
// Parse lee los parámetros de una búsqueda sobre un recurso y los deja como
// filtros ya tipados, con los intervalos de fecha calculados. No sabe nada del
// almacenamiento. Los valores salen del parser de searchindex, que usa la misma
// aritmética que Extract (plan 010, D1).
package query

import (
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// Param es un parámetro de la URL ya decodificado del porcentaje, en el orden
// en que llegó. Un parámetro repetido son dos Param (AND).
type Param struct {
	Key   string // código[:modificador]
	Value string
}

// Errores de Parse, distinguibles con errors.Is.
var (
	// ErrInvalidValue: un valor mal formado (envuelve searchindex.ErrInvalidValue).
	ErrInvalidValue = searchindex.ErrInvalidValue
	// ErrInvalidModifier: el modificador no existe o no lo admite el tipo en
	// esa versión (ADR-010).
	ErrInvalidModifier = errors.New("query: modifier not allowed for this parameter type in this FHIR version")
	// ErrUnsupportedModifier: la especificación deja el resultado a la
	// implementación o se contradice (ADR-010, estado «error»).
	ErrUnsupportedModifier = errors.New("query: modifier not supported")
	// ErrInvalidPrefix: el prefijo no existe o el parámetro no lo declara en su
	// comparator (ADR-011).
	ErrInvalidPrefix = errors.New("query: prefix not allowed for this parameter")
	// ErrInvalidMissing: :missing con un valor distinto de true o false.
	ErrInvalidMissing = errors.New("query: :missing takes true or false")
	// ErrUnsupportedParameter: el parámetro no tiene expression, el extractor
	// lo dejó en Unsupported, o es de un tipo que el 010 no consulta (special).
	ErrUnsupportedParameter = errors.New("query: parameter is not supported")
	// ErrNotInThisIncrement: cadenas, _has, parámetros de control y lo que
	// necesita otros recursos van al plan 011 (ADR-010).
	ErrNotInThisIncrement = errors.New("query: not supported in this increment (plan 011)")
	// ErrAmbiguous: el código tiene definiciones en conflicto sin resolver
	// (Definitions.Conflicts, ConflictUnresolved).
	ErrAmbiguous = errors.New("query: search parameter code is ambiguous")
)

// KeyError es el error de un parámetro de la entrada.
type KeyError struct {
	Pos int // posición en params
	Key string
	Err error
}

func (e KeyError) Error() string {
	return fmt.Sprintf("query: parameter %d (%s): %v", e.Pos, e.Key, e.Err)
}
func (e KeyError) Unwrap() error { return e.Err }

// Unknown es un parámetro cuyo código no existe para el tipo de recurso: se
// conserva tal como vino, para que el núcleo informe lo ignorado.
type Unknown struct {
	Pos      int
	Key      string
	Code     string
	Modifier string
	Value    string
}

// Query es el resultado de Parse. Cada parámetro de la entrada termina en
// exactamente uno de Filters, Unknown o Errors (plan 010, D4).
type Query struct {
	ResourceType string
	FHIRVersion  string
	// Filters se combinan con AND.
	Filters []Filter
	Unknown []Unknown
	Errors  []KeyError
	// Base son las URL base del servidor (opción Base), sin barra final.
	Base []string
}

// Filter es un parámetro de la búsqueda: sus Values se combinan con OR.
type Filter struct {
	Pos  int
	Key  string
	Code string
	// Param es la definición del parámetro.
	Param searchindex.SearchParameter
	// Modifier es el modificador tal como se escribió: un nombre de la
	// ADR-010 o, en una referencia, un tipo de recurso (TypeModifier).
	Modifier     string
	TypeModifier bool
	// Missing es el valor de :missing; con él, Values está vacío.
	Missing *bool
	Values  []Value
}

// StringValue es un valor de string, de texto de token o de referencia.
type StringValue struct {
	Text       string // el texto desescapado, para :exact
	Normalized string // searchindex.NormalizeString(Text)
}

// DateValue es un valor de fecha con sus intervalos calculados en Parse.
type DateValue struct {
	Value searchindex.DateValue
	// Range es el intervalo [Start, End) del valor (ADR-008).
	Range searchindex.DateRange
	// Approx es el intervalo de ap: solo con el prefijo ap (ADR-011).
	Approx searchindex.DateRange
}

// NumberValue es un número con su rango implícito y el de ap.
type NumberValue struct {
	searchindex.NumberValue
	// ApproxLow y ApproxHigh son el rango de ap; solo con el prefijo ap.
	ApproxLow, ApproxHigh decimal.Decimal
}

// QuantityValue es una cantidad con su número tratado como NumberValue.
type QuantityValue struct {
	searchindex.QuantityValue
	Approx NumberValue
}

// Value es un valor del OR de un filtro: exactamente un campo de tipo, el del
// parámetro (o del modificador), y el prefijo si lo trae.
type Value struct {
	// Prefix es el prefijo explícito; vacío es la igualdad implícita (eq).
	Prefix string

	Token     *searchindex.TokenValue
	OfType    *searchindex.OfTypeValue
	String    *StringValue
	URI       *string
	Reference *searchindex.ReferenceValue
	Date      *DateValue
	Number    *NumberValue
	Quantity  *QuantityValue
	// Components son los valores de un composite, uno por componente.
	Components []Value
}

// ParseOption configura Parse.
type ParseOption func(*parseConfig)

type parseConfig struct {
	loc    *time.Location
	now    time.Time
	hasNow bool
	base   []string
}

// Location es la zona del tenant, en que se leen las fechas sin zona (ADR-008).
// Sin ella, UTC.
func Location(loc *time.Location) ParseOption { return func(c *parseConfig) { c.loc = loc } }

// Now es el instante de referencia de ap sobre fechas (ADR-011). Sin él,
// time.Now() en la llamada.
func Now(t time.Time) ParseOption { return func(c *parseConfig) { c.now, c.hasNow = t, true } }

// Base son las URL base del servidor, para la equivalencia entre referencias
// relativas y absolutas (R4 §3.1.1.4.12, R5 §3.2.1.5.11); Match las usa.
func Base(urls ...string) ParseOption {
	return func(c *parseConfig) { c.base = append(c.base, urls...) }
}
