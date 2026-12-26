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
	// ErrInvalidCompartment: InCompartment no se puede aplicar: un param de la
	// fila del tipo no resuelve, no puede apuntar al tipo del compartimento,
	// o el id no es un id de FHIR (ADR-012, D7).
	ErrInvalidCompartment = errors.New("query: invalid compartment")
	// ErrNotInCompartment: el tipo consultado no tiene param en el
	// compartimento: ningún recurso suyo pertenece a él (ADR-012, D7).
	ErrNotInCompartment = errors.New("query: the resource type is not in the compartment")
	// ErrAmbiguous: el código tiene definiciones en conflicto sin resolver
	// (Definitions.Conflicts, ConflictUnresolved).
	ErrAmbiguous = errors.New("query: search parameter code is ambiguous")
)

// compartmentKey es la clave de un KeyError de InCompartment, que no viene de
// ningún parámetro de la entrada (Pos -1).
const compartmentKey = "(compartment)"

// KeyError es el error de un parámetro de la entrada. Pos -1 es el de
// InCompartment.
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
	// Compartment es la restricción de InCompartment (plan 011a, D7): un AND
	// más con los Filters. Nil si no se pidió.
	Compartment *Compartment
	// Control son los parámetros de presentación o de página (_count,
	// _summary, _elements, _total, _format, _pretty, _maxresults, _score,
	// _graph), tal como llegaron: no cambian qué recursos casan y los
	// interpreta el servidor (plan 011b, D8). Cada parámetro de la entrada
	// termina en Filters, Unknown, Errors, Control, o es _sort, _contained o
	// _containedType.
	Control []Param
	// Sort es _sort (R4 §3.1.1.5.1, R5 §3.2.1.7.1) en su orden de prioridad:
	// las claves de los parámetros _sort en el orden de aparición (repetirlo concatena);
	// una clave desconocida va a Unknown con la posición del parámetro (plan
	// 011b, D3).
	Sort []SortKey
	// Includes son los _include y _revinclude en el orden de la entrada (plan
	// 011b, D1): Include los evalúa sobre una página de coincidencias.
	Includes []IncludeSpec
	// Contained es _contained (R4 §3.1.1.5.5, R5 §3.2.1.7.8.4): false, true o
	// both. Vacío es que no se pidió, y vale false. Cambia qué se busca:
	// con true o both también se buscan los recursos contenidos.
	Contained ContainedMode
	// ContainedType es _containedType: devolver el contenedor o el contenido.
	// No cambia qué casa; es del servidor. Vacío es que no se pidió, y vale
	// container.
	ContainedType ContainedKind
}

// ContainedMode es el valor de _contained.
type ContainedMode string

// Los valores de _contained (R4 §3.1.1.5.5: «false (default) … true … both»).
const (
	ContainedFalse ContainedMode = "false"
	ContainedTrue  ContainedMode = "true"
	ContainedBoth  ContainedMode = "both"
)

// ContainedKind es el valor de _containedType.
type ContainedKind string

// Los valores de _containedType (R4 §3.1.1.5.5: «container (default) …
// contained»).
const (
	ContainedKindContainer ContainedKind = "container"
	ContainedKindContained ContainedKind = "contained"
)

// Compartment es la pertenencia de un recurso al compartimento de C/id
// (R4 §3.1.1.2, R5 §3.2.1.2.3): alguno de los param de la fila de su tipo
// referencia a C/id, o la fila trae {def} y el recurso es C/id (ADR-012, D7).
type Compartment struct {
	// Def es la CompartmentDefinition con que se pidió, con su canonical.
	Def searchindex.CompartmentDefinition
	// ID es el id del recurso que define el compartimento: C/ID, con C = Def.Code.
	ID string
	// Self: la fila del tipo consultado trae {def}.
	Self bool
	// Filters son los param de la fila, cada uno leído como un parámetro de
	// referencia con el valor C/ID (una cadena si el param lo es). Se
	// combinan con OR.
	Filters []Filter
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
	// Chain y Has son los otros dos contenidos de un filtro (plan 011a, D1):
	// una cadena (Param es la referencia) y un _has (Code es "_has"). Son
	// excluyentes entre sí y con Values y Missing.
	Chain *Chain
	Has   *Has
	// VersionParam es el parámetro con que se juzga la parte `|versión` de un
	// `url=X|v` sobre un recurso canónico (el parámetro de la versión de
	// negocio): `url=X|v` es `url=X` AND ese parámetro con la regla de versión
	// (plan 011b, D6). Nil si ningún valor trae versión.
	VersionParam *searchindex.SearchParameter
	// Hierarchy son las jerarquías de los tipos destino de una referencia con
	// :above o :below (plan 011b, D7): el recorrido es sobre ellas. Vacío si
	// el parámetro no tiene ninguna o el valor es un canonical.
	Hierarchy []searchindex.Hierarchy
}

// Chain es una cadena `ref[:Type].resto`: el parámetro es una referencia y la
// condición se aplica a su destino (R4 §3.1.1.4.15, R5 §3.2.1.6.5).
type Chain struct {
	// Targets son los tipos destino que definen lo que sigue (D-3.3): uno solo
	// con :Type; sin él, cada destino de la referencia que define el código
	// siguiente. Nunca está vacío.
	Targets []ChainTarget
}

// ChainTarget es la condición de una cadena sobre un tipo destino.
type ChainTarget struct {
	ResourceType string
	// Next es la condición sobre ese tipo: un filtro simple, otra cadena o un _has.
	Next Filter
}

// Has es un `_has:Type:param:resto` (R4 §3.1.1.4.16, R5 §3.2.1.6.6): los
// recursos de ResourceType cuyo Param referencia al recurso consultado y
// cumplen Next.
type Has struct {
	ResourceType string
	// Param es la referencia de ResourceType que apunta al tipo consultado.
	Param searchindex.SearchParameter
	Next  Filter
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
	// Near es el valor de `near` (special, plan 011b, D5).
	Near *NearValue
	// CanonicalVersion es la versión de un `url=X|v` sobre un recurso
	// canónico; URI es X (plan 011b, D6).
	CanonicalVersion *string
}

// ParseOption configura Parse.
type ParseOption func(*parseConfig)

type parseConfig struct {
	compartment *compartmentRequest
	loc         *time.Location
	now         time.Time
	hasNow      bool
	base        []string
	// nearDefault es la distancia de WithNearDefault, en metros.
	nearDefault    float64
	hasNearDefault bool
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
