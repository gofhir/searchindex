// Package definitions implementa searchindex.Definitions. Los datos salen de
// un fhirpkg.Context (FromContext): la precedencia entre los SearchParameter
// es de fhirpkg y aquí solo se traduce. R4, R4B y R5 vienen embebidos en forma
// compacta, ya decididos, con los SearchParameter, las rutas repetibles y los
// bindings de cada versión; se regeneran con scripts/gendefs.sh.
package definitions

import (
	"embed"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/gofhir/searchindex"
)

//go:embed data/*.json.gz
var data embed.FS

// Set es un conjunto de definiciones de una versión FHIR.
type Set struct {
	version     string
	packages    []string
	fingerprint string
	all         []searchindex.SearchParameter
	byURL       map[string]searchindex.SearchParameter
	params      map[string][]searchindex.SearchParameter
	conflicts   []searchindex.Conflict
	arrays      map[string]map[string]bool
	bindings    map[string]string // ruta → sistema del binding required
	// compartments: las CompartmentDefinition por canonical (plan 011, D8).
	compartments map[string]searchindex.CompartmentDefinition
	// canonicalTypes: los tipos que implementan CanonicalResource (plan 011b, D6).
	canonicalTypes []string
	// hierarchies: las jerarquías estrictas por tipo (plan 011b, D7).
	hierarchies map[string][]searchindex.Hierarchy
	// hierarchiesRead: las jerarquías se leyeron de los packages (Data.HierarchiesRead).
	hierarchiesRead bool
	// resourceTypes: los tipos de recurso concretos, ordenados (Data.ResourceTypes).
	resourceTypes []string
}

var (
	_ searchindex.Definitions            = (*Set)(nil)
	_ searchindex.CanonicalTypesProvider = (*Set)(nil)
	_ searchindex.HierarchyProvider      = (*Set)(nil)
	_ searchindex.ResourceTypesProvider  = (*Set)(nil)
)

var (
	r4, r4b, r5             *Set
	r4Err, r4bErr, r5Err    error
	r4Once, r4bOnce, r5Once sync.Once
)

// R4 devuelve las definiciones de hl7.fhir.r4.core 4.0.1.
func R4() (*Set, error) {
	r4Once.Do(func() { r4, r4Err = loadEmbedded("data/r4.json.gz") })
	return r4, r4Err
}

// R4B devuelve las definiciones de hl7.fhir.r4b.core 4.3.0.
func R4B() (*Set, error) {
	r4bOnce.Do(func() { r4b, r4bErr = loadEmbedded("data/r4b.json.gz") })
	return r4b, r4bErr
}

// R5 devuelve las definiciones de hl7.fhir.r5.core 5.0.0.
func R5() (*Set, error) {
	r5Once.Do(func() { r5, r5Err = loadEmbedded("data/r5.json.gz") })
	return r5, r5Err
}

func loadEmbedded(name string) (*Set, error) {
	f, err := data.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Load(f)
}

// Load lee definiciones en el formato que genera cmd/gendefs (JSON con gzip).
// Verifica el formato y la huella (Data.Fingerprint). No decide nada: toma los
// parámetros de cada tipo y los conflictos tal como vienen.
func Load(r io.Reader) (*Set, error) {
	d, err := Decode(r)
	if err != nil {
		return nil, err
	}
	return fromData(d)
}

// fromData solo lee: arma los índices del Set desde un Data ya decidido, sin
// aplicar ninguna precedencia ni reordenar. Un Data incoherente (una URL de
// Params o de un conflicto fuera del catálogo, una URL repetida) es un error.
func fromData(d *Data) (*Set, error) {
	s := &Set{
		version:     d.FHIRVersion,
		packages:    slices.Clone(d.Packages),
		fingerprint: d.Fingerprint,
		all:         slices.Clone(d.SearchParameters),
		byURL:       make(map[string]searchindex.SearchParameter, len(d.SearchParameters)),
		params:      make(map[string][]searchindex.SearchParameter, len(d.Params)),
		arrays:      make(map[string]map[string]bool, len(d.ArrayPaths)),
		bindings:    maps.Clone(d.BindingSystems),

		compartments: make(map[string]searchindex.CompartmentDefinition, len(d.Compartments)),

		canonicalTypes: slices.Clone(d.CanonicalTypes),
	}
	sort.Strings(s.canonicalTypes)
	s.hierarchiesRead = d.HierarchiesRead
	s.resourceTypes = slices.Clone(d.ResourceTypes)
	sort.Strings(s.resourceTypes)
	s.hierarchies = map[string][]searchindex.Hierarchy{}
	for _, h := range d.Hierarchies {
		s.hierarchies[h.ResourceType] = append(s.hierarchies[h.ResourceType], h)
	}
	for _, c := range d.Compartments {
		if _, dup := s.compartments[c.URL]; dup {
			return nil, fmt.Errorf("definitions: CompartmentDefinition %s twice", c.URL)
		}
		s.compartments[c.URL] = cloneCompartment(c)
	}
	for _, sp := range d.SearchParameters {
		if _, dup := s.byURL[sp.URL]; dup {
			return nil, fmt.Errorf("definitions: SearchParameter %s twice in the catalog", sp.URL)
		}
		s.byURL[sp.URL] = sp
	}
	for t, urls := range d.Params {
		params := make([]searchindex.SearchParameter, len(urls))
		for i, u := range urls {
			sp, ok := s.byURL[u]
			if !ok {
				return nil, fmt.Errorf("definitions: %s: SearchParameter %s is not in the catalog", t, u)
			}
			params[i] = sp
		}
		s.params[t] = params
	}
	for _, c := range d.Conflicts {
		if c.Winner != "" {
			if _, ok := s.byURL[c.Winner]; !ok {
				return nil, fmt.Errorf("definitions: conflict (%s, %s): winner %s is not in the catalog", c.ResourceType, c.Code, c.Winner)
			}
		}
		c.URLs = slices.Clone(c.URLs)
		s.conflicts = append(s.conflicts, c)
	}
	for t, paths := range d.ArrayPaths {
		m := make(map[string]bool, len(paths))
		for _, p := range paths {
			m[p] = true
		}
		s.arrays[t] = m
	}
	return s, nil
}

// Fingerprint es la huella del contenido del Set (Data.Fingerprint): dos
// conjuntos con la misma huella indexan igual. Quien guarda un índice la
// registra para detectar un catálogo distinto al leerlo.
func (s *Set) Fingerprint() string { return s.fingerprint }

// FHIRVersion implementa searchindex.Definitions.
func (s *Set) FHIRVersion() string { return s.version }

// Packages lista los packages de los que salen las definiciones.
func (s *Set) Packages() []string { return slices.Clone(s.packages) }

// SearchParameters implementa searchindex.Definitions: los del tipo y los de
// sus bases por baseDefinition (p. ej. Observation → DomainResource →
// Resource), con un solo SearchParameter por Code, tal como los decidió
// fhirpkg (ver Conflicts); el código sin resolver no está en la lista. Los
// perdedores siguen en AllSearchParameters y en SearchParameterByURL. Un tipo
// desconocido da nil.
func (s *Set) SearchParameters(resourceType string) []searchindex.SearchParameter {
	return cloneAll(s.params[resourceType])
}

// cloneSP copia en profundidad un SearchParameter: quien consulta no debe poder
// cambiar el catálogo que representa la huella (plan 009, D4).
func cloneSP(sp searchindex.SearchParameter) searchindex.SearchParameter {
	sp.Base = slices.Clone(sp.Base)
	sp.Targets = slices.Clone(sp.Targets)
	sp.Components = slices.Clone(sp.Components)
	sp.Comparator = slices.Clone(sp.Comparator)
	sp.Modifier = slices.Clone(sp.Modifier)
	return sp
}

func cloneAll(in []searchindex.SearchParameter) []searchindex.SearchParameter {
	if in == nil {
		return nil
	}
	out := make([]searchindex.SearchParameter, len(in))
	for i, sp := range in {
		out[i] = cloneSP(sp)
	}
	return out
}

// AllSearchParameters implementa searchindex.Definitions, en el orden de
// los packages. Incluye a los perdedores de un conflicto: los composites
// resuelven sus componentes por URL (p. ej. Observation-code-value-quantity usa
// clinical-code), aunque ese SearchParameter no esté en SearchParameters(tipo).
func (s *Set) AllSearchParameters() []searchindex.SearchParameter { return cloneAll(s.all) }

// SearchParameterByURL implementa searchindex.Definitions. Un canonical con
// |version resuelve solo si la versión coincide con SearchParameter.version
// (references.html#canonical).
func (s *Set) SearchParameterByURL(canonical string) (searchindex.SearchParameter, bool) {
	url, version, versioned := strings.Cut(canonical, "|")
	sp, ok := s.byURL[url]
	if !ok || (versioned && version != sp.Version) {
		return searchindex.SearchParameter{}, false
	}
	return cloneSP(sp), true
}

// IsArrayElement implementa searchindex.Definitions.
func (s *Set) IsArrayElement(resourceType, path string) bool {
	return s.arrays[resourceType][path]
}

// BindingSystem implementa searchindex.Definitions.
func (s *Set) BindingSystem(path string) (string, bool) {
	system, ok := s.bindings[path]
	return system, ok
}

// Equal informa si dos conjuntos tienen las mismas definiciones y se comportan
// igual: la versión, los parámetros de cada tipo, los conflictos, el catálogo,
// las rutas repetibles, los sistemas de bindings, las CompartmentDefinition, los tipos canónicos, las jerarquías (y si se leyeron), los tipos de recurso y los packages.
func (s *Set) Equal(o *Set) bool {
	return s.version == o.version &&
		slices.Equal(s.packages, o.packages) &&
		reflect.DeepEqual(s.params, o.params) &&
		reflect.DeepEqual(s.conflicts, o.conflicts) &&
		reflect.DeepEqual(s.all, o.all) &&
		reflect.DeepEqual(s.byURL, o.byURL) &&
		reflect.DeepEqual(s.arrays, o.arrays) &&
		reflect.DeepEqual(s.bindings, o.bindings) &&
		reflect.DeepEqual(s.compartments, o.compartments) &&
		slices.Equal(s.canonicalTypes, o.canonicalTypes) &&
		reflect.DeepEqual(s.hierarchies, o.hierarchies) &&
		s.hierarchiesRead == o.hierarchiesRead &&
		slices.Equal(s.resourceTypes, o.resourceTypes)
}

// ResourceTypes implementa searchindex.ResourceTypesProvider: los tipos de
// recurso concretos, ordenados.
func (s *Set) ResourceTypes() []string { return slices.Clone(s.resourceTypes) }

// Conflicts implementa searchindex.Definitions: cada (tipo concreto, código)
// con más de una candidata, o bloqueado por un canónico sin resolver, ordenado
// por tipo y código.
func (s *Set) Conflicts() []searchindex.Conflict {
	out := make([]searchindex.Conflict, len(s.conflicts))
	for i, c := range s.conflicts {
		c.URLs = slices.Clone(c.URLs)
		out[i] = c
	}
	return out
}
