package searchindex

import "strings"

// Las reglas de consulta que la especificación define en prosa y no en
// definiciones (plan 010, ADR-011): excepción a la regla 5 junto a adr001.go,
// con su test (TestFHIRNamesOnlyInADR001 las admite solo aquí).

// versionRules son las reglas de valores que difieren entre versiones
// (ADR-011). Se escogen por la versión de Definitions.FHIRVersion.
type versionRules struct {
	// fractionalSeconds: la gramática de fechas admite fracciones de segundo
	// (R5 §3.2.1.5.8, TU). R4 y R4B no las mencionan (§3.1.1.4.7).
	fractionalSeconds bool
	// exponentShift: con exponente positivo, el rango implícito de un número
	// usa una cifra menos. R4 y R4B (§3.1.1.4.6) dan para 1e2 el rango
	// [95, 105); R5 (§3.2.1.5.9), [50, 150).
	exponentShift bool
	// sortText: `_sort` admite el modificador :text sobre token y reference
	// (R5 §3.2.1.7.1: «MAY include the text modifier»). R4 y R4B no lo dicen
	// (§3.1.1.5.1); plan 011b, D3.
	sortText bool
	// qualifiedContained: una referencia puede nombrar un contenido de otro
	// recurso, `Tipo/id#hijo` y `Tipo/id/_history/v#hijo` (R5 references
	// §2.1.3.0.12: «the reference must include the containing resource. E.g.
	// Observation/123#pat»). R4 y R4B (§2.3.0.8: «References to contained
	// resources are never resolved outside the container resource») no la
	// entienden. Plan 012, D3; ADR-002 y ADR-014.
	qualifiedContained bool
}

// versionRulesByPrefix: por prefijo de FHIRVersion (R4 4.0.x, R4B 4.3.x, R5 5.0.x).
var versionRulesByPrefix = []struct {
	prefix string
	rules  versionRules
}{
	{"4.0.", versionRules{exponentShift: true}},
	{"4.3.", versionRules{exponentShift: true}},
	{"5.0.", versionRules{fractionalSeconds: true, sortText: true, qualifiedContained: true}},
}

// qualifiedContainedFor dice si la versión entiende `Tipo/id#hijo`; una versión
// desconocida no (la lectura de R4).
func qualifiedContainedFor(fhirVersion string) bool {
	r, err := rulesFor(fhirVersion)
	return err == nil && r.qualifiedContained
}

// QualifiedContainedReferences dice si la versión de FHIR entiende una
// referencia a un contenido de otro recurso (`Observation/123#pat`, R5
// references §2.1.3.0.12): el dato que usa ParseReferenceFor, para quien
// consulta (plan 012, D3).
func QualifiedContainedReferences(fhirVersion string) bool { return qualifiedContainedFor(fhirVersion) }

// Prefixes son los prefijos de comparación (search-comparator; R4 §3.1.1.4.5,
// R5 §3.2.1.5.6), en el orden de la especificación.
var Prefixes = []string{"eq", "ne", "gt", "lt", "ge", "le", "sa", "eb", "ap"}

// --- versión de un canonical (plan 011b, D6; ADR-013) ----------------------

// Los códigos de los parámetros de un recurso canónico con que se resuelve
// `url=X|v`: «url» y «version» (R4 references §2.3.0.5: «GET
// fhir/ValueSet?url=…&version=0.8»; R5 §3.2.1.6.1.5). Excepción a la regla 5
// con la ADR-013.
const (
	CanonicalURLCode     = "url"
	CanonicalVersionCode = "version"
)

// CanonicalTypesProvider es la interfaz opcional de Definitions que dice qué
// tipos de recurso son recursos canónicos. R5 los saca de los packages: los
// que implementan CanonicalResource por la extensión
// structuredefinition-implements (definitions.Set los trae embebidos).
type CanonicalTypesProvider interface {
	// CanonicalResourceTypes lista los tipos concretos, ordenados.
	CanonicalResourceTypes() []string
}

// canonicalTypesByPrefix es la lista escrita a mano de references.html §2.3.0.5
// («The following resources have canonical URLs and are allowed to be the
// target of a references to a canonical URLs»), de R4 (4.0.x) y R4B (4.3.x):
// esas versiones no tienen la interfaz CanonicalResource que R5 trae en sus
// packages. Excepción a la regla 5 con la ADR-013;
// TestSpecCanonicalTypesMatchTheSpecText la compara con el texto.
var canonicalTypesByPrefix = []struct {
	prefix string
	types  []string
}{
	{"4.0.", []string{
		"ActivityDefinition", "CapabilityStatement", "ChargeItemDefinition", "CodeSystem",
		"CompartmentDefinition", "ConceptMap", "EffectEvidenceSynthesis", "EventDefinition",
		"Evidence", "EvidenceVariable", "ExampleScenario", "GraphDefinition",
		"ImplementationGuide", "Library", "Measure", "MessageDefinition", "NamingSystem",
		"OperationDefinition", "PlanDefinition", "Questionnaire", "ResearchDefinition",
		"ResearchElementDefinition", "RiskEvidenceSynthesis", "SearchParameter",
		"StructureDefinition", "StructureMap", "TerminologyCapabilities", "TestScript", "ValueSet",
	}},
	{"4.3.", []string{
		"ActivityDefinition", "CapabilityStatement", "ChargeItemDefinition", "Citation",
		"CodeSystem", "CompartmentDefinition", "ConceptMap", "EventDefinition", "Evidence",
		"EvidenceReport", "EvidenceVariable", "ExampleScenario", "GraphDefinition",
		"ImplementationGuide", "Library", "Measure", "MessageDefinition", "NamingSystem",
		"OperationDefinition", "PlanDefinition", "Questionnaire", "ResearchDefinition",
		"ResearchElementDefinition", "SearchParameter", "StructureDefinition", "StructureMap",
		"SubscriptionTopic", "TerminologyCapabilities", "TestScript", "ValueSet",
	}},
}

// CanonicalSpecTypes es la lista de references §2.3.0.5 de la versión, o nil
// si la versión no la tiene (R5: sale de los packages).
func CanonicalSpecTypes(fhirVersion string) []string {
	for _, e := range canonicalTypesByPrefix {
		if strings.HasPrefix(fhirVersion, e.prefix) {
			return append([]string(nil), e.types...)
		}
	}
	return nil
}

// CanonicalResourceTypes dice qué tipos de recurso son canónicos en las
// definiciones: la lista de references en R4 y R4B, y lo que Definitions
// publique (CanonicalTypesProvider) en R5. ok es falso si no se puede saber:
// quien consulta rechaza `url|versión` con ErrUnsupportedParameter, nunca lo
// trata como texto.
func CanonicalResourceTypes(defs Definitions) (types []string, ok bool) {
	if l := CanonicalSpecTypes(defs.FHIRVersion()); l != nil {
		return l, true
	}
	if p, isProvider := defs.(CanonicalTypesProvider); isProvider {
		if l := p.CanonicalResourceTypes(); len(l) > 0 {
			return l, true
		}
	}
	return nil, false
}

// CanonicalVersionCovers dice si la versión pedida cubre la guardada con la
// regla de versión parcial de R5 (references §2.1.3.0.7: «a partial version
// was specified e.g. …|1.2 matches both versions 1.2.1 and 1.2.3-draft»;
// también R4 y R4B §3.1.1.4.13 con :below, «|1 matches 1.0 and 1.1»). Una
// versión de uno o dos segmentos numéricos separados por «.» (1, 1.2) cubre a
// la igual y a las que empiezan con ella seguida de «.»; cualquier otra (1.2.0,
// 2023-Q1) solo a sí misma. Es una interpretación de un ejemplo: la
// especificación no da el algoritmo (ADR-013).
func CanonicalVersionCovers(query, stored string) bool {
	if query == stored {
		return true
	}
	return partialVersion(query) && strings.HasPrefix(stored, query+".")
}

// partialVersion: uno o dos segmentos numéricos (1, 1.2).
func partialVersion(v string) bool {
	segs := strings.Split(v, ".")
	if len(segs) > 2 {
		return false
	}
	for _, s := range segs {
		if s == "" {
			return false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
	}
	return true
}

// SortTextModifier dice si `_sort` admite el modificador :text en la versión
// (R5 §3.2.1.7.1: «The _sort parameter … MAY include the text modifier» sobre
// token y reference; R4 y R4B no lo mencionan, §3.1.1.5.1). Es un dato por
// versión (plan 011b, D3); a qué tipos de parámetro se aplica lo decide quien
// consulta.
func SortTextModifier(fhirVersion string) (bool, error) {
	r, err := rulesFor(fhirVersion)
	if err != nil {
		return false, err
	}
	return r.sortText, nil
}
