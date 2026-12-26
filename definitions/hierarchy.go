package definitions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/gofhir/fhirpkg"

	"github.com/gofhir/searchindex"
)

// Las jerarquías estrictas de un tipo consigo mismo (plan 011b, D7; ADR-013).
// Salen de los packages: un elemento del snapshot de un recurso cuyo tipo
// Reference lleva la extensión structuredefinition-hierarchy con valor true y
// que apunta al propio tipo (R4 §3.1.1.4.14 y references §2.3.0.9, R5
// §3.2.1.6.3 y references §2.1.3.0.9). Excepción a la regla 5 con la ADR-013:
// el canonical de la extensión.
const hierarchyExtension = "http://hl7.org/fhir/StructureDefinition/structuredefinition-hierarchy"

// hierarchyMarker descarta sin leer un StructureDefinition que no menciona la
// extensión (como implementsMarker).
var hierarchyMarker = []byte("structuredefinition-hierarchy")

// specializationDerivation: solo las definiciones base de un tipo, no sus
// perfiles (que repiten el snapshot).
const specializationDerivation = "specialization"

// hierarchyDoc son los campos de un StructureDefinition que se leen.
type hierarchyDoc struct {
	URL        string `json:"url"`
	Kind       string `json:"kind"`
	Type       string `json:"type"`
	Derivation string `json:"derivation"`
	Snapshot   struct {
		Element []struct {
			Path string `json:"path"`
			Type []struct {
				Code          string   `json:"code"`
				TargetProfile []string `json:"targetProfile"`
				Extension     []struct {
					URL          string `json:"url"`
					ValueBoolean *bool  `json:"valueBoolean"`
				} `json:"extension"`
			} `json:"type"`
		} `json:"element"`
	} `json:"snapshot"`
}

// hierarchiesOfSet lee las jerarquías de los StructureDefinition de recurso del
// Set. param es el código del parámetro de referencia del tipo cuya expresión
// es el elemento. Ordenadas por tipo y ruta.
func hierarchiesOfSet(set *fhirpkg.Set, c *fhirpkg.Context, d *Data) ([]searchindex.Hierarchy, error) {
	if set == nil || c == nil {
		return nil, fmt.Errorf("definitions: nil Set or Context")
	}
	seen := map[string]bool{}
	var urls []string
	for _, p := range set.Packages() {
		for _, r := range set.Resources(p.ID) {
			if r.ResourceType == "StructureDefinition" && !seen[r.URL] && bytes.Contains(r.Raw, hierarchyMarker) {
				seen[r.URL] = true
				urls = append(urls, r.URL)
			}
		}
	}
	sort.Strings(urls)
	byURL := make(map[string]searchindex.SearchParameter, len(d.SearchParameters))
	for _, sp := range d.SearchParameters {
		byURL[sp.URL] = sp
	}
	var out []searchindex.Hierarchy
	for _, u := range urls {
		res, err := c.Resolve("StructureDefinition", u)
		if err != nil {
			return nil, fmt.Errorf("definitions: StructureDefinition %s: %w", u, err)
		}
		var sd hierarchyDoc
		if err := json.Unmarshal(res.Resource.Raw, &sd); err != nil {
			return nil, fmt.Errorf("definitions: StructureDefinition %s: %w", u, err)
		}
		if sd.Kind != "resource" || sd.Derivation != specializationDerivation || sd.Type == "" {
			continue
		}
		for _, e := range sd.Snapshot.Element {
			for _, t := range e.Type {
				if t.Code != "Reference" || !slices.Contains(t.TargetProfile, sd.URL) {
					continue
				}
				strict := false
				for _, x := range t.Extension {
					if x.URL == hierarchyExtension && x.ValueBoolean != nil && *x.ValueBoolean {
						strict = true
					}
				}
				if !strict {
					continue
				}
				h := searchindex.Hierarchy{ResourceType: sd.Type, Path: e.Path}
				for _, pu := range d.Params[sd.Type] {
					sp := byURL[pu]
					if sp.Type == "reference" && expressionHasPath(sp.Expression, e.Path) {
						h.Param = sp.Code
						break
					}
				}
				if !slices.Contains(out, h) {
					out = append(out, h)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ResourceType != out[j].ResourceType {
			return out[i].ResourceType < out[j].ResourceType
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// expressionHasPath dice si alguna de las alternativas de la expresión (unidas
// con «|») es exactamente la ruta del elemento.
func expressionHasPath(expr, path string) bool {
	for _, alt := range strings.Split(expr, "|") {
		if strings.TrimSpace(alt) == path {
			return true
		}
	}
	return false
}

// Hierarchies implementa searchindex.HierarchyProvider: las jerarquías del tipo
// según los packages (vacío si el tipo no tiene ninguna, o si no se leyeron:
// ver HierarchiesRead).
func (s *Set) Hierarchies(resourceType string) []searchindex.Hierarchy {
	return slices.Clone(s.hierarchies[resourceType])
}

// HierarchiesRead implementa searchindex.HierarchyProvider: verdadero si las
// jerarquías se leyeron de los StructureDefinition de los packages (los datos
// embebidos, FromSet, DataFromSet). FromContext no puede leerlas: un Context no
// lista los StructureDefinition, solo los resuelve por canonical (la fhirpkg
// fijada no da el Set); con él es falso, y `:above` y `:below` sobre una
// referencia dan ErrUnsupportedModifier, no «no es una jerarquía».
func (s *Set) HierarchiesRead() bool { return s.hierarchiesRead }
