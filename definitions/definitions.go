// Package definitions implementa searchindex.Definitions desde los packages
// NPM del núcleo FHIR (R4, R4B, R5), embebidos en forma compacta: los
// SearchParameter y las rutas repetibles de cada recurso. Los datos se
// regeneran con scripts/gendefs.sh.
package definitions

import (
	"compress/gzip"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gofhir/searchindex"
)

//go:embed data/*.json.gz
var data embed.FS

// Set es un conjunto de definiciones de una versión FHIR.
type Set struct {
	version   string
	packages  []string
	all       []searchindex.SearchParameter
	byURL     map[string]searchindex.SearchParameter
	byBase    map[string][]searchindex.SearchParameter
	arrays    map[string]map[string]bool
	bases     map[string]string // tipo → tipo base (StructureDefinition.baseDefinition)
	bindings  map[string]string // ruta → sistema del binding required
	overrides []Override
}

var _ searchindex.Definitions = (*Set)(nil)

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
func Load(r io.Reader) (*Set, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("definitions: %w", err)
	}
	defer gz.Close()
	var d Data
	if err := json.NewDecoder(gz).Decode(&d); err != nil {
		return nil, fmt.Errorf("definitions: %w", err)
	}
	return fromData(&d)
}

func fromData(d *Data) (*Set, error) {
	if len(d.BaseTypes) == 0 {
		return nil, fmt.Errorf("definitions: no base types (StructureDefinition.baseDefinition)")
	}
	s := &Set{
		version:   d.FHIRVersion,
		packages:  d.Packages,
		byURL:     make(map[string]searchindex.SearchParameter, len(d.SearchParameters)),
		byBase:    map[string][]searchindex.SearchParameter{},
		arrays:    make(map[string]map[string]bool, len(d.ArrayPaths)),
		bases:     d.BaseTypes,
		bindings:  d.BindingSystems,
		overrides: d.Overrides,
		all:       d.SearchParameters,
	}
	for _, sp := range d.SearchParameters {
		s.byURL[sp.URL] = sp
		for _, b := range sp.Base {
			s.byBase[b] = append(s.byBase[b], sp)
		}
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

// Overrides lista cada URL de SearchParameter repetida entre los packages y
// qué definición quedó, con el paso de la cascada que decidió (plan 005, §3.4).
// Vacía para los datos embebidos.
func (s *Set) Overrides() []Override { return slices.Clone(s.overrides) }

// FHIRVersion implementa searchindex.Definitions.
func (s *Set) FHIRVersion() string { return s.version }

// Packages lista los packages de los que salen las definiciones.
func (s *Set) Packages() []string { return slices.Clone(s.packages) }

// SearchParameters implementa searchindex.Definitions: los del tipo primero y
// luego los de cada tipo base, siguiendo StructureDefinition.baseDefinition
// (p. ej. Observation → DomainResource → Resource); el primero con un Code gana.
func (s *Set) SearchParameters(resourceType string) []searchindex.SearchParameter {
	chain := s.baseChain(resourceType)
	seen := map[string]bool{}
	var out []searchindex.SearchParameter
	for _, base := range chain {
		for _, sp := range s.byBase[base] {
			if seen[sp.Code] {
				continue
			}
			seen[sp.Code] = true
			out = append(out, sp)
		}
	}
	return out
}

// baseChain devuelve el tipo y sus bases según baseDefinition, en orden.
func (s *Set) baseChain(resourceType string) []string {
	chain := []string{resourceType}
	seen := map[string]bool{resourceType: true}
	for t := resourceType; ; {
		base, ok := s.bases[t]
		if !ok || seen[base] {
			return chain
		}
		chain = append(chain, base)
		seen[base] = true
		t = base
	}
}

// AllSearchParameters implementa searchindex.Definitions, en el orden de
// los packages.
func (s *Set) AllSearchParameters() []searchindex.SearchParameter { return slices.Clone(s.all) }

// SearchParameterByURL implementa searchindex.Definitions. Un canonical con
// |version resuelve solo si la versión coincide con SearchParameter.version
// (references.html#canonical).
func (s *Set) SearchParameterByURL(canonical string) (searchindex.SearchParameter, bool) {
	url, version, versioned := strings.Cut(canonical, "|")
	sp, ok := s.byURL[url]
	if !ok || (versioned && version != sp.Version) {
		return searchindex.SearchParameter{}, false
	}
	return sp, true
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

// Equal informa si dos conjuntos tienen las mismas definiciones: los mismos
// SearchParameter, rutas repetibles, tipos base y sistemas de bindings.
func (s *Set) Equal(o *Set) bool {
	return s.version == o.version &&
		reflect.DeepEqual(s.byURL, o.byURL) &&
		reflect.DeepEqual(s.arrays, o.arrays) &&
		reflect.DeepEqual(s.bases, o.bases) &&
		reflect.DeepEqual(s.bindings, o.bindings)
}
