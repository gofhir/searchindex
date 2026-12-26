package searchindex

// Definitions es lo que la librería necesita saber de la versión FHIR y de
// las guías de implementación cargadas. El subpaquete definitions la implementa
// desde un fhirpkg.Context (definitions.FromContext) o los datos embebidos
// (R4, R4B, R5); el núcleo puede aportar otra implementación.
type Definitions interface {
	// FHIRVersion es la versión FHIR de las definiciones (p. ej. "4.0.1").
	FHIRVersion() string
	// SearchParameters del tipo de recurso, incluidos los heredados de
	// DomainResource y Resource, con un solo SearchParameter por Code. Si hay
	// varios para el mismo código, elige con Conflicts; el código sin
	// resolver no está en la lista.
	SearchParameters(resourceType string) []SearchParameter
	// Conflicts lista cada (tipo, código) con más de una definición
	// candidata, ordenado por tipo y código, con su resolución (plan 006,
	// ADR-009). New agrega los no resueltos a Extractor.Unsupported. Está en
	// la interfaz y no es opcional: una implementación que no la tenga
	// perdería en silencio los códigos sin resolver.
	Conflicts() []Conflict
	// AllSearchParameters son todas las definiciones, para revisar los
	// composites al crear el Extractor (plan 004).
	AllSearchParameters() []SearchParameter
	// SearchParameterByURL resuelve un canonical, entre otros los componentes
	// de un composite (SearchParameter.component.definition). Con |version,
	// solo si coincide con la versión de la definición.
	SearchParameterByURL(url string) (SearchParameter, bool)
	// IsArrayElement informa si la ruta (p. ej. "Observation.component") puede
	// repetirse según su ElementDefinition (max distinto de 0 y 1). Solo cubre
	// las rutas del snapshot del recurso, no los elementos internos de sus
	// tipos de datos (HumanName.given).
	IsArrayElement(resourceType, path string) bool
	// BindingSystem es el sistema de códigos del binding required de un
	// elemento (p. ej. "Money.currency"), cuando su ValueSet incluye un solo
	// sistema completo (plan 003, D2).
	BindingSystem(path string) (system string, ok bool)
}

// Reglas con las que se resuelve un Conflict, en su orden de precedencia (ADR-003
// de fhirpkg): la selección del llamador, el no experimental, el más cercano en
// la cadena baseDefinition y el del núcleo. ConflictUnresolved: ninguna decide.
const (
	ConflictSelection    = "selected"
	ConflictExperimental = "not-experimental"
	ConflictClosestBase  = "closest-base"
	ConflictCore         = "core-first"
	ConflictUnresolved   = "unresolved"
)

// Conflict es un (tipo de recurso, código) con más de un SearchParameter
// candidato, por su base o por la cadena baseDefinition.
type Conflict struct {
	ResourceType string
	Code         string
	URLs         []string // todas las candidatas, ordenadas
	Winner       string   // URL elegida; vacía si Rule es ConflictUnresolved
	Rule         string   // ConflictSelection, ConflictExperimental, ConflictClosestBase, ConflictCore o ConflictUnresolved
}

// SearchParameter es la definición de un parámetro de búsqueda, sin depender
// de los tipos de ningún servidor.
type SearchParameter struct {
	URL        string      `json:"url"`
	Version    string      `json:"version,omitempty"` // SearchParameter.version, para canonicals con |version
	Code       string      `json:"code"`
	Type       string      `json:"type"` // string|token|reference|date|number|quantity|uri|special|composite
	Expression string      `json:"expression,omitempty"`
	Base       []string    `json:"base"`
	Targets    []string    `json:"target,omitempty"`
	Components []Component `json:"component,omitempty"`
	// Comparator son los prefijos que el parámetro admite
	// (SearchParameter.comparator: eq, ne, gt, lt, ge, le, sa, eb, ap), tal como
	// los declara el package. Vacío: ninguno (plan 010, D6, ADR-011).
	Comparator []string `json:"comparator,omitempty"`
	// Modifier son los modificadores que declara el parámetro
	// (SearchParameter.modifier). En los packages núcleo solo trae missing.
	Modifier []string `json:"modifier,omitempty"`
}

// Component es un componente de un SearchParameter composite.
type Component struct {
	Definition string `json:"definition"` // canonical del SearchParameter del componente
	Expression string `json:"expression"` // relativa a la expresión del composite
}

// CompartmentDefinition es un compartimento (R4 §3.1.1.2 y compartmentdefinition.html,
// R5 §3.2.1.2.3): el tipo de recurso que lo define y, por cada tipo de recurso,
// los parámetros de búsqueda que lo ponen en el compartimento (plan 011, D7).
// Guarda el canonical con que se resolvió: la regla de los pacientes enlazados
// depende de él, no de su Code ni de sus filas (dos CompartmentDefinition con
// el mismo Code, la núcleo y la de ejemplo, no son el mismo compartimento).
type CompartmentDefinition struct {
	URL string `json:"url"`
	// Code es el tipo de recurso que define el compartimento (CompartmentDefinition.code).
	Code string `json:"code"`
	// Params son, por tipo de recurso, los CompartmentDefinition.resource.param
	// de su fila: un código de parámetro, una cadena (resource.param admite
	// «chained parameters», R5 §5.7.4) o CompartmentSelf. Un tipo sin param no
	// pertenece al compartimento y no tiene entrada.
	Params map[string][]string `json:"params,omitempty"`
}

// Hierarchy es una jerarquía estricta de un tipo de recurso consigo mismo
// (plan 011b, D7; ADR-013): un elemento Reference cuyo tipo lleva la extensión
// structuredefinition-hierarchy con valor true, y que puede apuntar al mismo
// tipo («whether the relationship must be a strict one-way hierarchy»). Sobre
// una referencia que apunta a ese tipo, `:above` y `:below` recorren esta
// relación (R4 §3.1.1.4.14, R5 §3.2.1.6.3).
type Hierarchy struct {
	// ResourceType es el tipo del recurso que lleva el elemento y al que
	// apunta.
	ResourceType string `json:"resourceType"`
	// Path es la ruta del elemento (p. ej. la del padre de un tipo).
	Path string `json:"path"`
	// Param es el código del parámetro de referencia de ResourceType cuya
	// expresión es ese elemento; vacío si el tipo no lo expone, y entonces la
	// relación no se puede recorrer en el índice.
	Param string `json:"param,omitempty"`
}

// HierarchyProvider es la interfaz opcional de Definitions que publica las
// jerarquías estrictas (definitions.Set las trae embebidas). Una Definitions
// que no la implementa no las adivina: `:above` y `:below` sobre una
// referencia dan ErrUnsupportedModifier.
type HierarchyProvider interface {
	// Hierarchies son las jerarquías de un tipo de recurso, ordenadas por ruta;
	// vacío si el tipo no tiene ninguna.
	Hierarchies(resourceType string) []Hierarchy
	// HierarchiesRead dice si las jerarquías se leyeron de los packages. Si es
	// falso, un tipo sin jerarquías puede tenerlas: no se sabe, y quien consulta
	// no concluye que no hay (ErrUnsupportedModifier, no ErrInvalidModifier).
	HierarchiesRead() bool
}

// ResourceTypesProvider es la interfaz opcional de Definitions que lista los
// tipos de recurso concretos (no los abstractos: Resource, DomainResource),
// ordenados. `_include=*` y `_revinclude=*` sin un tipo origen los enumeran,
// cada uno con los parámetros que SearchParameters le da, heredados incluidos.
// Una Definitions que no la implementa no los adivina: esas directivas dan
// ErrUnsupportedParameter.
type ResourceTypesProvider interface {
	ResourceTypes() []string
}
