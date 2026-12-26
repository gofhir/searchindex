package definitions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/gofhir/fhirpkg"
)

// Los tipos de recurso canónicos (plan 011b, D6; ADR-013). En R5 salen de los
// packages: la extensión structuredefinition-implements de un
// StructureDefinition declara las interfaces que implementa el tipo
// (CanonicalResource, MetadataResource, que a su vez implementa
// CanonicalResource); un tipo concreto es canónico si, siguiendo esa cadena,
// llega a CanonicalResource. R4 y R4B no traen la extensión: su lista sale de
// references §2.3.0.5 (searchindex.CanonicalSpecTypes), no de estos datos.
// Excepción a la regla 5 con la ADR-013: los dos canonicals.
const (
	// implementsExtension es la extensión que declara qué interfaz implementa
	// un tipo (R5 StructureDefinition).
	implementsExtension = "http://hl7.org/fhir/StructureDefinition/structuredefinition-implements"
	// canonicalResourceInterface es la interfaz de los recursos con url y
	// version propios (R5 canonicalresource.html).
	canonicalResourceInterface = "http://hl7.org/fhir/StructureDefinition/CanonicalResource"
)

// implementsMarker descarta sin leer un StructureDefinition que no declara la
// extensión: leer los cientos de definiciones del núcleo solo para esto
// costaría tiempo en cada FromSet.
var implementsMarker = []byte("structuredefinition-implements")

// structureDoc son los campos de un StructureDefinition que se leen.
type structureDoc struct {
	URL       string `json:"url"`
	Kind      string `json:"kind"`
	Abstract  bool   `json:"abstract"`
	Type      string `json:"type"`
	Extension []struct {
		URL            string `json:"url"`
		ValueUri       string `json:"valueUri"`
		ValueCanonical string `json:"valueCanonical"`
	} `json:"extension"`
}

// canonicalTypesOfSet recorre los StructureDefinition de los packages del Set
// que declaran la extensión (resueltos con el Context, así la precedencia es
// de fhirpkg) y devuelve los tipos de recurso concretos que implementan,
// directa o por una interfaz derivada, CanonicalResource. Ordenados.
func canonicalTypesOfSet(set *fhirpkg.Set, c *fhirpkg.Context) ([]string, error) {
	if set == nil || c == nil {
		return nil, fmt.Errorf("definitions: nil Set or Context")
	}
	seen := map[string]bool{}
	var urls []string
	for _, p := range set.Packages() {
		for _, r := range set.Resources(p.ID) {
			if r.ResourceType == "StructureDefinition" && !seen[r.URL] && bytes.Contains(r.Raw, implementsMarker) {
				seen[r.URL] = true
				urls = append(urls, r.URL)
			}
		}
	}
	sort.Strings(urls)
	docs := make(map[string]structureDoc, len(urls))
	for _, u := range urls {
		res, err := c.Resolve("StructureDefinition", u)
		if err != nil {
			return nil, fmt.Errorf("definitions: StructureDefinition %s: %w", u, err)
		}
		var d structureDoc
		if err := json.Unmarshal(res.Resource.Raw, &d); err != nil {
			return nil, fmt.Errorf("definitions: StructureDefinition %s: %w", u, err)
		}
		docs[d.URL] = d
	}
	implements := func(d structureDoc) []string {
		var out []string
		for _, e := range d.Extension {
			if e.URL != implementsExtension {
				continue
			}
			out = append(out, e.ValueUri+e.ValueCanonical)
		}
		return out
	}
	// reaches sigue la cadena de interfaces, con guarda contra ciclos.
	var reaches func(d structureDoc, visited map[string]bool) bool
	reaches = func(d structureDoc, visited map[string]bool) bool {
		for _, i := range implements(d) {
			if i == canonicalResourceInterface {
				return true
			}
			if visited[i] {
				continue
			}
			visited[i] = true
			if next, ok := docs[i]; ok && reaches(next, visited) {
				return true
			}
		}
		return false
	}
	var types []string
	for _, d := range docs {
		if d.Kind == "resource" && !d.Abstract && d.Type != "" && reaches(d, map[string]bool{}) && !slices.Contains(types, d.Type) {
			types = append(types, d.Type)
		}
	}
	sort.Strings(types)
	return types, nil
}

// CanonicalResourceTypes implementa searchindex.CanonicalTypesProvider: los
// tipos concretos que implementan CanonicalResource según los packages (vacío
// en R4 y R4B, que no traen la extensión).
func (s *Set) CanonicalResourceTypes() []string { return slices.Clone(s.canonicalTypes) }
