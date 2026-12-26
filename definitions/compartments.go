package definitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
)

// Las CompartmentDefinition (plan 011, D7 y D8). Quien llama las pide por su
// canonical: el código no las identifica (la núcleo y la de ejemplo de cada
// versión tienen el code Device).

// compartmentDoc son los campos de una CompartmentDefinition que se leen.
type compartmentDoc struct {
	URL      string `json:"url"`
	Code     string `json:"code"`
	Resource []struct {
		Code  string   `json:"code"`
		Param []string `json:"param"`
	} `json:"resource"`
}

// parseCompartment lee una CompartmentDefinition. Un tipo sin param no tiene
// entrada: no pertenece al compartimento.
func parseCompartment(raw []byte) (searchindex.CompartmentDefinition, error) {
	var d compartmentDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return searchindex.CompartmentDefinition{}, fmt.Errorf("definitions: CompartmentDefinition: %w", err)
	}
	if d.URL == "" || d.Code == "" {
		return searchindex.CompartmentDefinition{}, errors.New("definitions: CompartmentDefinition without url or code")
	}
	c := searchindex.CompartmentDefinition{URL: d.URL, Code: d.Code}
	for _, r := range d.Resource {
		if len(r.Param) == 0 {
			continue
		}
		if c.Params == nil {
			c.Params = map[string][]string{}
		}
		c.Params[r.Code] = append(c.Params[r.Code], r.Param...)
	}
	return c, nil
}

func cloneCompartment(c searchindex.CompartmentDefinition) searchindex.CompartmentDefinition {
	if c.Params == nil {
		return c
	}
	p := make(map[string][]string, len(c.Params))
	for t, v := range c.Params {
		p[t] = slices.Clone(v)
	}
	c.Params = p
	return c
}

// CompartmentFromContext resuelve una CompartmentDefinition por su canonical
// con Context.Resolve (plan 011, D7). Un canonical que no resuelve devuelve el
// error de fhirpkg (ErrNotFound o ErrUnresolved, distinguibles con errors.Is).
func CompartmentFromContext(c *fhirpkg.Context, canonical string) (searchindex.CompartmentDefinition, error) {
	if c == nil {
		return searchindex.CompartmentDefinition{}, errors.New("definitions: nil Context")
	}
	res, err := c.Resolve(searchindex.CompartmentDefinitionType, canonical)
	if err != nil {
		return searchindex.CompartmentDefinition{}, err
	}
	return parseCompartment(res.Resource.Raw)
}

// compartmentsOfSet resuelve cada CompartmentDefinition de los packages del
// Set con el Context (la precedencia es de fhirpkg), ordenadas por URL. Una
// que no resuelve a una sola definición es un error: los datos embebidos no
// pueden callarla.
func compartmentsOfSet(set *fhirpkg.Set, c *fhirpkg.Context) ([]searchindex.CompartmentDefinition, error) {
	if set == nil || c == nil {
		return nil, errors.New("definitions: nil Set or Context")
	}
	seen := map[string]bool{}
	var urls []string
	for _, p := range set.Packages() {
		for _, r := range set.Resources(p.ID) {
			if r.ResourceType == searchindex.CompartmentDefinitionType && !seen[r.URL] {
				seen[r.URL] = true
				urls = append(urls, r.URL)
			}
		}
	}
	sort.Strings(urls)
	out := make([]searchindex.CompartmentDefinition, 0, len(urls))
	for _, u := range urls {
		cd, err := CompartmentFromContext(c, u)
		if err != nil {
			return nil, fmt.Errorf("definitions: CompartmentDefinition %s: %w", u, err)
		}
		out = append(out, cd)
	}
	return out, nil
}

// DataFromSet arma el Data de un Context junto con las CompartmentDefinition de
// los packages de su Set: el camino de cmd/gendefs (plan 011, D8). El Context
// no lista los recursos de un tipo, solo los resuelve por canonical, por eso
// hace falta el Set. DataFromContext(c) no las trae.
func DataFromSet(set *fhirpkg.Set, c *fhirpkg.Context) (*Data, error) {
	d, err := DataFromContext(c)
	if err != nil {
		return nil, err
	}
	d.Compartments, err = compartmentsOfSet(set, c)
	if err != nil {
		return nil, err
	}
	d.CanonicalTypes, err = canonicalTypesOfSet(set, c)
	if err != nil {
		return nil, err
	}
	d.Hierarchies, err = hierarchiesOfSet(set, c, d)
	if err != nil {
		return nil, err
	}
	d.HierarchiesRead = true
	fp, err := d.ComputeFingerprint()
	if err != nil {
		return nil, err
	}
	d.Fingerprint = fp
	return d, nil
}

// FromSet es FromContext más las CompartmentDefinition de los packages del
// Set: FromSet(set, c) y Load(Encode(DataFromSet(set, c))) dan conjuntos
// iguales (Set.Equal), y es lo que se compara con los datos embebidos.
func FromSet(set *fhirpkg.Set, c *fhirpkg.Context) (*Set, error) {
	d, err := DataFromSet(set, c)
	if err != nil {
		return nil, err
	}
	return fromData(d)
}

// Compartment devuelve la CompartmentDefinition con ese canonical entre las
// del conjunto (las embebidas la traen; las de FromContext, no: ahí se usa
// CompartmentFromContext).
func (s *Set) Compartment(canonical string) (searchindex.CompartmentDefinition, bool) {
	c, ok := s.compartments[canonical]
	if !ok {
		return searchindex.CompartmentDefinition{}, false
	}
	return cloneCompartment(c), true
}

// Compartments lista las CompartmentDefinition del conjunto, ordenadas por URL.
func (s *Set) Compartments() []searchindex.CompartmentDefinition {
	out := make([]searchindex.CompartmentDefinition, 0, len(s.compartments))
	for _, c := range s.compartments {
		out = append(out, cloneCompartment(c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}
