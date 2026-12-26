package searchindex

import (
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

// Result es lo que Extract obtiene de un recurso.
type Result struct {
	Index Index
	// Warnings son problemas del dato de este recurso: errores de evaluación y
	// valores que no produjeron ninguna entrada. Nada se descarta en silencio.
	Warnings []Warning
	// Contained son los recursos contenidos (DomainResource.contained) indexados
	// con los parámetros de su propio tipo, por su id local (el de `#id`). No
	// están en Index: un contenido no es un resultado de búsqueda (R4
	// §3.1.1.5.5), solo se sigue desde una cadena (plan 011, D5b).
	Contained map[string]ContainedResource
	// ContainedIndexed dice que Extract buscó los contenidos de este recurso. Un
	// Result guardado antes del 011 no lo tiene: sin él, Contained vacío no
	// prueba que el recurso no tenga contenidos y una referencia `#id` es
	// indeterminada, no falsa.
	ContainedIndexed bool
	// ContainedAt son los contenidos sin id, por su posición (desde 0) en el
	// arreglo `contained` del recurso (plan 011b, D8): el ejemplo oficial trae un
	// recurso contenido sin id que referencia `#`, y también es buscable
	// (_contained). Es un espacio de claves aparte de Contained: ningún `#x` lo
	// resuelve, porque un contenido sin id no se puede referir.
	ContainedAt map[int]ContainedResource
	// ContainedByPosition dice que Extract también indexó los contenidos sin id
	// (ContainedAt). Un Result de la 011a no lo tiene: sin él, la ausencia de un
	// contenido en ContainedAt no prueba que no exista, y MatchContained es
	// indeterminado (ErrIndeterminate), no un falso negativo, hasta reextraer.
	ContainedByPosition bool
}

// ContainedResource es un recurso contenido, indexado como cualquier otro
// recurso de su tipo (plan 011, D5b).
type ContainedResource struct {
	// Type es el tipo de recurso del contenido (resourceType).
	Type     string
	Index    Index
	Warnings []Warning
}

// Warning describe un valor que no se pudo indexar en este recurso.
type Warning struct {
	Param      string // Code del SearchParameter
	Expression string
	Reason     string
	// Value es el valor que no produjo entradas, en JSON, cuando lo hay.
	Value string
	// Kind es la clase de la advertencia (plan 010, D2). Quien consulta decide
	// por Kind, no por el texto de Reason.
	Kind WarningKind
}

// Index son los valores de búsqueda por Code de SearchParameter.
type Index struct {
	Tokens      map[string][]Token
	Strings     map[string][]String
	URIs        map[string][]string
	References  map[string][]Reference
	Dates       map[string][]DateRange
	Numbers     map[string][]Number
	Quantities  map[string][]Quantity
	Composites  map[string][]Composite
	Coordinates map[string][]Coordinates
}

// Token es un valor de un SearchParameter token (R4 search.html §3.1.1.4.10).
type Token struct {
	System  string
	Code    string
	Display string
	// Text alimenta :text: CodeableConcept.text o Identifier.type.text.
	Text string
	// AssignerDisplay es Identifier.assigner.display, que :text de R5 también
	// busca (§3.2.1.5.5.13; plan 010, D2).
	AssignerDisplay string `json:",omitempty"`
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

// Number es un valor de un SearchParameter number (R4 search.html §3.1.1.4.6,
// R5 §3.2.1.5.9; plan 003).
type Number struct {
	// Value conserva la escala del texto: 2.0 y 2.00 tienen el mismo valor y
	// distinta precisión implícita (§3.1.1.4.6: «2.0 has an implicit range of
	// 1.95 to 2.05»).
	Value decimal.Decimal
	// Integer indica que el elemento es integer o un derivado: la búsqueda
	// compara exacto, sin precisión implícita.
	Integer bool
}

// Quantity es un valor de un SearchParameter quantity (R4 search.html
// §3.1.1.4.11, R5 §3.2.1.5.10; plan 003).
//
// Un Range, o los límites de un SampledData, es una sola entrada con Range en
// true: Low y High son sus límites inclusivos, sin precisión implícita, y nil
// es un límite abierto. Value y Comparator quedan vacíos; System, Code y Unit
// son los de los límites cuando coinciden.
type Quantity struct {
	Value      decimal.Decimal // con la escala del texto
	Comparator string          // tal como viene: «can never be ignored»
	System     string
	Code       string
	Unit       string
	// Canonical es la forma canónica UCUM, si hay Config.Quantities y el
	// valor la tiene.
	Canonical *CanonicalQuantity
	Range     bool
	Low, High *Quantity
}

// CanonicalQuantity es una cantidad en las unidades base de UCUM (plan 003,
// D1).
type CanonicalQuantity struct {
	// Value es el centro, redondeado half-even a las cifras significativas
	// del canonicalizador.
	Value decimal.Decimal
	Code  string
	Exact bool // Value es exacto, sin redondeo
}

// Composite es un valor de un SearchParameter composite (R4 search.html
// §3.1.1.4.17, R5 §3.2.1.5.16; plan 004): los valores de sus componentes en un
// mismo elemento de la expresión del composite.
//
// Components sigue el orden de SearchParameter.component, que es el de los
// valores unidos con $ en la búsqueda. Cada componente guarda la lista de sus
// valores en ese elemento (un CodeableConcept con dos codings da dos), sin
// producto cartesiano: la búsqueda pide que un valor de cada componente
// coincida. Ningún componente queda vacío; un elemento sin valor en alguno no
// tiene entrada.
type Composite struct {
	Components [][]Value
}

// Value es un valor de un componente de un composite: exactamente un campo no
// es nil, el del tipo del SearchParameter del componente.
type Value struct {
	Token     *Token
	String    *String
	URI       *string
	Reference *Reference
	Date      *DateRange
	Number    *Number
	Quantity  *Quantity
}

// Coordinates es un valor del SearchParameter special near (plan 004, ADR-001):
// la posición WGS84 de Location.position, con la escala del texto.
type Coordinates struct {
	Latitude  decimal.Decimal
	Longitude decimal.Decimal
}

// Precision es la precisión con que se escribió una fecha.
type Precision int

const (
	PrecisionNone Precision = iota // Period y Timing
	PrecisionYear
	PrecisionMonth
	PrecisionDay
	// PrecisionHour y PrecisionMinute vienen de formas que FHIR no admite
	// (10:30 sin segundos): se indexan y llevan advertencia (DESIGN §7). En
	// DateValue.Range son capacidad aritmética (ADR-008), no formas válidas.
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

// UnmarshalText lee el nombre que escribe MarshalText: sin ella, un Result con
// fechas serializado a JSON no se podía leer de vuelta.
func (p *Precision) UnmarshalText(b []byte) error {
	for i, n := range precisionNames {
		if string(b) == n {
			*p = Precision(i)
			return nil
		}
	}
	return fmt.Errorf("searchindex: invalid granularity name %q", b)
}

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
	KindDisplay   ReferenceKind = "display"   // solo Reference.display: ni id ni URL, solo texto para :text (plan 010, D2)
)

// Reference es un valor de un SearchParameter reference (R4 search.html
// §3.1.1.4.12).
type Reference struct {
	Kind    ReferenceKind
	Type    string
	ID      string
	Version string // Patient/1/_history/2 → 2; canonical|2.0 → 2.0
	URL     string // el texto original (sin |versión ni #fragmento en un canonical)
	// Fragment es el fragmento de un canonical, sin el «#»: `url|1.0#vs1` es
	// URL url, Version 1.0 y Fragment vs1 (references.html, «Canonical
	// Reference and Fragments»; plan 011b, D6). Antes de la 011b el fragmento
	// quedaba dentro de URL o de Version: CanonicalParts lee las dos formas. En una
	// referencia relativa o absoluta de R5 (`Observation/123#pat`) es el hijo
	// contenido en el recurso que nombran Type e ID, y URL es el texto entero
	// (plan 012, D3).
	Fragment string `json:",omitempty"`
	// TargetType es Reference.type de una referencia a un contenido de otro
	// recurso (`Observation/123#pat`, solo R5): el tipo del hijo, que Type (el
	// del contenedor) no da. Vacío si el recurso no lo trae o la referencia no
	// tiene fragmento (plan 012, D3).
	TargetType       string `json:",omitempty"`
	IdentifierSystem string // Reference.identifier, para :identifier
	IdentifierValue  string
	// Display es Reference.display, que :text de R5 busca (§3.2.1.5.5.13;
	// plan 010, D2).
	Display string `json:",omitempty"`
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
	// ResourceTypes y URLs solo los llevan los códigos con definiciones en
	// conflicto sin resolver (plan 006): los tipos afectados y todas las
	// candidatas, ordenados. En esas entradas URL queda vacío.
	ResourceTypes []string `json:"ResourceTypes,omitempty"`
	URLs          []string `json:"URLs,omitempty"`
}
