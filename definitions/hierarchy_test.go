package definitions_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// Las jerarquías estrictas y los tipos concretos de los datos embebidos (plan
// 011b, D2 y D7; hallazgos 1 y 7 de la ronda 1 del code review). Necesitan los
// packages (make check-packages).

// specReader lee del núcleo, sin definitions ni fhirpkg, los tipos de recurso
// concretos (StructureDefinition de kind resource, derivation specialization y
// abstract false) y los elementos Reference del tipo hacia sí mismo cuya
// extensión structuredefinition-hierarchy vale true (R4 §3.1.1.4.14, R5
// §3.2.1.6.3: «whether the relationship must be a strict one-way hierarchy»).
func specReader(t *testing.T, name string) (types []string, hierarchies []string) {
	t.Helper()
	const ext = "http://hl7.org/fhir/StructureDefinition/structuredefinition-hierarchy"
	forEachTgzFile(t, filepath.Join(packagesDir(t), coreTgz[name]), func(_ string, raw []byte) {
		var sd struct {
			ResourceType string `json:"resourceType"`
			URL          string `json:"url"`
			Kind         string `json:"kind"`
			Type         string `json:"type"`
			Derivation   string `json:"derivation"`
			Abstract     bool   `json:"abstract"`
			Snapshot     struct {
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
		if json.Unmarshal(raw, &sd) != nil || sd.ResourceType != "StructureDefinition" || sd.Kind != "resource" || sd.Derivation != "specialization" {
			return
		}
		if !sd.Abstract {
			types = append(types, sd.Type)
		}
		for _, e := range sd.Snapshot.Element {
			for _, ty := range e.Type {
				if ty.Code != "Reference" || !slices.Contains(ty.TargetProfile, sd.URL) {
					continue
				}
				for _, x := range ty.Extension {
					if x.URL == ext && x.ValueBoolean != nil && *x.ValueBoolean {
						hierarchies = append(hierarchies, sd.Type+" "+e.Path)
					}
				}
			}
		}
	})
	sort.Strings(types)
	sort.Strings(hierarchies)
	return slices.Compact(types), slices.Compact(hierarchies)
}

// Los tipos concretos y las jerarquías de los datos embebidos son los del
// núcleo, leídos aparte; con FromSet (el camino de gendefs) dan lo mismo.
func TestEmbeddedHierarchiesAndResourceTypesMatchASpecReader(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			wantTypes, wantHier := specReader(t, name)
			if len(wantTypes) < 140 || len(wantHier) < 3 {
				t.Fatalf("the reader found %d types and %d hierarchies", len(wantTypes), len(wantHier))
			}
			if got := set.ResourceTypes(); !slices.Equal(got, wantTypes) {
				t.Errorf("resource types: %d, want %d", len(got), len(wantTypes))
			}
			for _, abstract := range []string{"Resource", "DomainResource"} {
				if slices.Contains(set.ResourceTypes(), abstract) {
					t.Errorf("%s is abstract", abstract)
				}
			}
			if !set.HierarchiesRead() {
				t.Error("the embedded data read the hierarchies")
			}
			var got []string
			for _, ty := range set.ResourceTypes() {
				for _, h := range set.Hierarchies(ty) {
					got = append(got, h.ResourceType+" "+h.Path)
				}
			}
			sort.Strings(got)
			if !slices.Equal(got, wantHier) {
				t.Errorf("hierarchies %v, want %v", got, wantHier)
			}
			fset, c := openSet(t, name)
			viaSet, err := definitions.FromSet(fset, c)
			if err != nil {
				t.Fatal(err)
			}
			if !viaSet.Equal(set) {
				t.Error("FromSet differs from the embedded data")
			}
		})
	}
}

// FromContext no puede leer las jerarquías (un Context no lista los
// StructureDefinition): lo dice con HierarchiesRead y `:below` sobre una
// referencia da ErrUnsupportedModifier, no «no es una jerarquía»
// (ErrInvalidModifier), que es lo que decía con el mismo código que los datos
// embebidos. Con los embebidos y con FromSet funciona. El TestEmbeddedMatchesLocks
// no lo vio porque compara los embebidos con FromSet, no con FromContext.
func TestFromContextDoesNotClaimThereAreNoHierarchies(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			fset, c := openSet(t, name)
			fromContext, err := definitions.FromContext(c)
			if err != nil {
				t.Fatal(err)
			}
			fromSet, err := definitions.FromSet(fset, c)
			if err != nil {
				t.Fatal(err)
			}
			emb, err := load()
			if err != nil {
				t.Fatal(err)
			}
			if fromContext.HierarchiesRead() || !fromSet.HierarchiesRead() || !emb.HierarchiesRead() {
				t.Fatalf("HierarchiesRead: FromContext %v, FromSet %v, embedded %v", fromContext.HierarchiesRead(), fromSet.HierarchiesRead(), emb.HierarchiesRead())
			}
			if fromContext.Equal(emb) {
				t.Error("FromContext and the embedded data are not the same: it lacks the hierarchies")
			}
			parse := func(defs searchindex.Definitions) error {
				_, err := query.Parse(defs, nil, "Procedure", []query.Param{{Key: "location:below", Value: "Location/1"}})
				return err
			}
			if err := parse(fromContext); !errors.Is(err, query.ErrUnsupportedModifier) {
				t.Errorf("FromContext: %v, want ErrUnsupportedModifier", err)
			}
			for what, defs := range map[string]searchindex.Definitions{"FromSet": fromSet, "embedded": emb} {
				if err := parse(defs); err != nil {
					t.Errorf("%s: %v", what, err)
				}
			}
			// Los tipos concretos sí los da el Context.
			if !slices.Equal(fromContext.ResourceTypes(), emb.ResourceTypes()) {
				t.Error("FromContext lists other resource types than the embedded data")
			}
		})
	}
}
