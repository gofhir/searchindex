package searchindex

// Definitions es lo que la librería necesita saber de la versión FHIR y de
// las guías de implementación cargadas. El subpaquete definitions la implementa
// desde packages FHIR (R4, R4B, R5, embebidos, o LoadPackages en tiempo de
// ejecución); el núcleo puede aportar otra implementación.
type Definitions interface {
	// FHIRVersion es la versión FHIR de las definiciones (p. ej. "4.0.1").
	FHIRVersion() string
	// SearchParameters del tipo de recurso, incluidos los heredados de
	// DomainResource y Resource, deduplicados por Code (el del tipo gana).
	SearchParameters(resourceType string) []SearchParameter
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
}

// Component es un componente de un SearchParameter composite.
type Component struct {
	Definition string `json:"definition"` // canonical del SearchParameter del componente
	Expression string `json:"expression"` // relativa a la expresión del composite
}
