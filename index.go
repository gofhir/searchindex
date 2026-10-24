package searchindex

import "time"

// Result es lo que Extract obtiene de un recurso.
type Result struct {
	Index Index
	// Warnings son problemas del dato de este recurso: errores de evaluación y
	// valores que no produjeron ninguna entrada. Nada se descarta en silencio.
	Warnings []Warning
}

// Warning describe un valor que no se pudo indexar en este recurso.
type Warning struct {
	Param      string // Code del SearchParameter
	Expression string
	Reason     string
	// Value es el valor que no produjo entradas, en JSON, cuando lo hay.
	Value string
}

// Index son los valores de búsqueda por Code de SearchParameter. Los campos de
// números, cantidades, coordenadas y composites se agregan en sus incrementos
// (docs/plans).
type Index struct {
	Tokens     map[string][]Token
	Strings    map[string][]String
	URIs       map[string][]string
	References map[string][]Reference
	Dates      map[string][]DateRange
}

// Token es un valor de un SearchParameter token (R4 search.html §3.1.1.4.10).
type Token struct {
	System  string
	Code    string
	Display string
	// Text alimenta :text: CodeableConcept.text o Identifier.type.text.
	Text string
	// Types son los Identifier.type.coding, para :of-type.
	Types []TokenType
	// Kind es el tipo FHIR del valor (Coding, Identifier, code, boolean,
	// string, id...): la consulta lo necesita, p. ej. para rechazar | en
	// ContactPoint. Los tipos de sistema de FHIRPath se canonizan a su
	// primitivo FHIR (System.String → string, System.Boolean → boolean).
	// Viene del modelo de cada versión, así que puede diferir entre versiones
	// para el mismo elemento: Resource.id es string en R4 e id en R4B y R5.
	// La consulta debe tratar id y string igual donde la especificación lo
	// pide (p. ej. sin | en _id).
	Kind string
}

// TokenType es un Identifier.type.coding.
type TokenType struct {
	System string
	Code   string
}

// String es un valor de un SearchParameter string (R4 search.html §3.1.1.4.8).
type String struct {
	Exact      string // el texto original, para :exact
	Normalized string // NormalizeString(Exact)
}

// DateRange es un valor de un SearchParameter date (R4 search.html §3.1.1.4.7):
// el intervalo semiabierto [Start, End) que cubre el valor según su precisión
// (plan 002, ADR-008). Los límites están en UTC y Start < End.
//
// Un Period sin start o sin end deja ese límite abierto: OpenStart u OpenEnd en
// true y el campo en su valor cero. No hay fechas centinela. Se consulta la
// bandera, no IsZero: el año 0001 cerrado empieza en el valor cero de time.Time.
type DateRange struct {
	Start, End         time.Time
	OpenStart, OpenEnd bool
	// Precision es la del valor primitivo. En Period y Timing es PrecisionNone,
	// porque sus límites vienen de valores con precisiones distintas.
	Precision Precision
}

// Precision es la precisión con que se escribió una fecha.
type Precision int

const (
	PrecisionNone Precision = iota // Period y Timing
	PrecisionYear
	PrecisionMonth
	PrecisionDay
	// PrecisionHour y PrecisionMinute vienen de formas que FHIR no admite
	// (10:30 sin segundos): se indexan y llevan advertencia (DESIGN §7).
	PrecisionHour
	PrecisionMinute
	PrecisionSecond
	PrecisionMillisecond
)

var precisionNames = [...]string{"none", "year", "month", "day", "hour", "minute", "second", "millisecond"}

func (p Precision) String() string {
	if p < 0 || int(p) >= len(precisionNames) {
		return "invalid"
	}
	return precisionNames[p]
}

// MarshalText escribe el nombre de la precisión, para el dorado.
func (p Precision) MarshalText() ([]byte, error) { return []byte(p.String()), nil }

// ReferenceKind es la clase de una referencia (Reference.Kind).
type ReferenceKind string

const (
	KindRelative  ReferenceKind = "relative"  // Patient/1
	KindAbsolute  ReferenceKind = "absolute"  // http://server/fhir/Patient/1 o una URL opaca
	KindContained ReferenceKind = "contained" // #p1
	KindURN       ReferenceKind = "urn"       // urn:uuid:..., urn:oid:...
	KindCanonical ReferenceKind = "canonical" // url|version
	KindLogical   ReferenceKind = "logical"   // solo Reference.identifier
	KindResource  ReferenceKind = "resource"  // un elemento de tipo Resource (Bundle.entry.resource)
	KindUnknown   ReferenceKind = "unknown"   // texto que no es una referencia literal válida
)

// Reference es un valor de un SearchParameter reference (R4 search.html
// §3.1.1.4.12).
type Reference struct {
	Kind             ReferenceKind
	Type             string
	ID               string
	Version          string // Patient/1/_history/2 → 2; canonical|2.0 → 2.0
	URL              string // el texto original (sin |versión en un canonical)
	IdentifierSystem string // Reference.identifier, para :identifier
	IdentifierValue  string
}

// Unsupported es un par SearchParameter–tipo de valor que la librería no sabe
// indexar: un problema de la definición, no del dato. Se registra una vez por
// Extractor.
type Unsupported struct {
	Param      string // Code
	URL        string // URL del SearchParameter
	ParamType  string // token, string...
	ValueType  string // tipo FHIR del valor; vacío si el problema no es de un valor
	Expression string
	Reason     string
}
