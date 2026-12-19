package searchindex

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
}

// versionRulesByPrefix: por prefijo de FHIRVersion (R4 4.0.x, R4B 4.3.x, R5 5.0.x).
var versionRulesByPrefix = []struct {
	prefix string
	rules  versionRules
}{
	{"4.0.", versionRules{exponentShift: true}},
	{"4.3.", versionRules{exponentShift: true}},
	{"5.0.", versionRules{fractionalSeconds: true}},
}

// Prefixes son los prefijos de comparación (search-comparator; R4 §3.1.1.4.5,
// R5 §3.2.1.5.6), en el orden de la especificación.
var Prefixes = []string{"eq", "ne", "gt", "lt", "ge", "le", "sa", "eb", "ap"}
