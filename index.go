package searchindex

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
// fechas, números, cantidades, coordenadas y composites se agregan en sus
// incrementos (docs/plans).
type Index struct {
	Tokens     map[string][]Token
	Strings    map[string][]String
	URIs       map[string][]string
	References map[string][]Reference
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
