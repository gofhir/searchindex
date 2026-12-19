package definitions_test

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Plan 009, D4 y criterios 3 y 5: los embebidos salen de un fhirpkg.Context y se
// comparan con el oro guardado ANTES del cambio (testdata/before-009: los Data
// y el comportamiento efectivo de la ADR-009 que daban los embebidos), con la
// lista explícita de diferencias, y con un lector mínimo del snapshot y del
// ValueSet que no usa definitions.

var embedded = map[string]func() (*definitions.Set, error){"r4": definitions.R4, "r4b": definitions.R4B, "r5": definitions.R5}

type goldData struct {
	FHIRVersion      string                        `json:"fhirVersion"`
	Packages         []string                      `json:"packages"`
	SearchParameters []searchindex.SearchParameter `json:"searchParameters"`
	ArrayPaths       map[string][]string           `json:"arrayPaths"`
	BaseTypes        map[string]string             `json:"baseTypes"`
	BindingSystems   map[string]string             `json:"bindingSystems"`
	Experimental     []string                      `json:"experimental"`
	Abstract         []string                      `json:"abstract"`
}

type goldEffective struct {
	Version   string                 `json:"fhirVersion"`
	Params    map[string][]string    `json:"params"`
	Conflicts []searchindex.Conflict `json:"conflicts"`
	All       []string               `json:"all"`
}

func readGold[T any](t *testing.T, name string) T {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "before-009", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.NewDecoder(gz).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Las diferencias de los embebidos antes y después del plan 009, con su causa.
// Todo lo demás es igual.
var (
	// DomainResource/Resource: el snapshot de Resource en R4 y R4B no declara
	// derivation, y el lector de antes lo saltaba; fhirpkg lo toma como el tipo
	// que es (derivation distinto de constraint). Su raíz es 0..*: es la única
	// ruta nueva, y vuelve a R4 y R4B iguales a R5, que sí la tenía.
	newArrayRoots = map[string][]string{"r4": {"Resource"}, "r4b": {"Resource"}, "r5": nil}
	// SearchParameter sin base (SearchParameter-codesystem-extensions-*.json y
	// valueset-extensions-*.json de R4 y R4B): ningún tipo los tiene ni los
	// nombra un composite, así que ya no entran al catálogo, que es un cierre
	// desde los tipos.
	droppedWithoutBase = map[string][]string{
		"r4": {"codesystem-extensions-CodeSystem-author", "codesystem-extensions-CodeSystem-effective", "codesystem-extensions-CodeSystem-end", "codesystem-extensions-CodeSystem-keyword",
			"codesystem-extensions-CodeSystem-workflow", "valueset-extensions-ValueSet-author", "valueset-extensions-ValueSet-effective", "valueset-extensions-ValueSet-end",
			"valueset-extensions-ValueSet-keyword", "valueset-extensions-ValueSet-workflow"},
		"r4b": {"codesystem-extensions-CodeSystem-author", "codesystem-extensions-CodeSystem-effective", "codesystem-extensions-CodeSystem-end", "codesystem-extensions-CodeSystem-keyword",
			"codesystem-extensions-CodeSystem-workflow", "valueset-extensions-ValueSet-author", "valueset-extensions-ValueSet-effective", "valueset-extensions-ValueSet-end",
			"valueset-extensions-ValueSet-keyword", "valueset-extensions-ValueSet-workflow"},
		"r5": nil,
	}
)

func TestEmbeddedAgainstGoldBefore009(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			old := readGold[goldData](t, name+".json.gz")
			eff := readGold[goldEffective](t, name+"-effective.json.gz")
			if set.FHIRVersion() != old.FHIRVersion || set.FHIRVersion() != eff.Version {
				t.Errorf("FHIRVersion %q, before %q", set.FHIRVersion(), old.FHIRVersion)
			}
			// Parámetros por tipo, concreto y abstracto: el mismo conjunto de URL. El
			// orden cambia, y se prueba aparte (TestParamsOrderIsByLevelThenCode).
			for typ, want := range eff.Params {
				var got []string
				for _, sp := range set.SearchParameters(typ) {
					got = append(got, sp.URL)
				}
				if len(got) == 0 && len(want) == 0 {
					continue
				}
				if !sameSet(got, want) {
					t.Errorf("SearchParameters(%s): %d URLs, before %d; only now %v, only before %v", typ, len(got), len(want), minus(got, want), minus(want, got))
				}
			}
			for typ := range embeddedTypes(t, set) {
				if _, ok := eff.Params[typ]; !ok {
					t.Errorf("type %s did not exist before", typ)
				}
			}
			// Conflictos: iguales, uno a uno. En el núcleo no hay un par decidido por
			// el paso del núcleo (core-first): ninguno cambia de regla.
			if got := set.Conflicts(); !reflect.DeepEqual(got, eff.Conflicts) {
				t.Errorf("Conflicts: %d, before %d", len(got), len(eff.Conflicts))
				for i := 0; i < min(len(got), len(eff.Conflicts)); i++ {
					if !reflect.DeepEqual(got[i], eff.Conflicts[i]) {
						t.Fatalf("first difference:\n now    %+v\n before %+v", got[i], eff.Conflicts[i])
					}
				}
			}
			// Catálogo: las mismas definiciones, salvo las que no tienen base.
			byURL := map[string]searchindex.SearchParameter{}
			for _, sp := range set.AllSearchParameters() {
				byURL[sp.URL] = sp
			}
			var dropped []string
			for _, u := range eff.All {
				if _, ok := byURL[u]; !ok {
					dropped = append(dropped, strings.TrimPrefix(u, fhirSP))
				}
			}
			sort.Strings(dropped)
			if !reflect.DeepEqual(dropped, droppedWithoutBase[name]) && !(len(dropped) == 0 && droppedWithoutBase[name] == nil) {
				t.Errorf("definitions dropped from the catalog: %v, want %v", dropped, droppedWithoutBase[name])
			}
			for _, sp := range old.SearchParameters {
				// Comparator y Modifier son nuevos (plan 010, D2): los cubre
				// TestComparatorAndModifier.
				if got, ok := byURL[sp.URL]; ok && !reflect.DeepEqual(withoutPrefixes(got), sp) {
					t.Errorf("%s changed:\n now    %+v\n before %+v", sp.URL, got, sp)
				}
			}
			if len(byURL) != len(old.SearchParameters)-len(droppedWithoutBase[name]) {
				t.Errorf("catalog of %d, want %d", len(byURL), len(old.SearchParameters)-len(droppedWithoutBase[name]))
			}
			// Rutas repetibles: las mismas, raíces incluidas, más la de Resource en R4 y R4B.
			for typ, paths := range old.ArrayPaths {
				for _, p := range paths {
					if !set.IsArrayElement(typ, p) {
						t.Errorf("IsArrayElement(%s, %s) was true before", typ, p)
					}
				}
			}
			n := 0
			d := dataOf(t, set)
			for typ, paths := range d.ArrayPaths {
				for _, p := range paths {
					n++
					if !slices.Contains(old.ArrayPaths[typ], p) && !slices.Contains(newArrayRoots[name], p) {
						t.Errorf("IsArrayElement(%s, %s) is new", typ, p)
					}
				}
			}
			wantN := len(newArrayRoots[name])
			for _, paths := range old.ArrayPaths {
				wantN += len(paths)
			}
			if n != wantN {
				t.Errorf("%d repeating paths, want %d", n, wantN)
			}
			// Bindings: iguales.
			if !reflect.DeepEqual(d.BindingSystems, old.BindingSystems) {
				t.Errorf("BindingSystems: %d, before %d", len(d.BindingSystems), len(old.BindingSystems))
			}
			for p, sys := range old.BindingSystems {
				if got, ok := set.BindingSystem(p); !ok || got != sys {
					t.Errorf("BindingSystem(%s) = %q, %v, before %q", p, got, ok, sys)
				}
			}
			// El package: antes name@version, ahora name#version, el de fhirpkg.
			if got := set.Packages(); len(got) != 1 || strings.Replace(got[0], "#", "@", 1) != old.Packages[0] {
				t.Errorf("Packages %v, before %v", got, old.Packages)
			}
		})
	}
}

func withoutPrefixes(sp searchindex.SearchParameter) searchindex.SearchParameter {
	sp.Comparator, sp.Modifier = nil, nil
	return sp
}

func minus(a, b []string) []string {
	var out []string
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

func sameSet(a, b []string) bool {
	return len(a) == len(b) && len(minus(a, b)) == 0 && len(minus(b, a)) == 0
}

// embeddedTypes son los tipos con parámetros del Set.
func embeddedTypes(t *testing.T, set *definitions.Set) map[string]bool {
	t.Helper()
	d := dataOf(t, set)
	out := map[string]bool{}
	for typ := range d.Params {
		out[typ] = true
	}
	return out
}

// dataOf decodifica los datos embebidos de un Set por su versión.
func dataOf(t *testing.T, set *definitions.Set) *definitions.Data {
	t.Helper()
	name := map[string]string{"4.0.1": "r4", "4.3.0": "r4b", "5.0.0": "r5"}[set.FHIRVersion()]
	f, err := os.Open(filepath.Join("data", name+".json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := definitions.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// El orden de los parámetros de cada tipo es el de Context.SearchParameters (por
// nivel del ganador, del tipo hacia la raíz, y por código dentro del nivel), y
// el único cambio frente a antes (por URL dentro de cada base). Se comprueba
// con la propiedad: los niveles no decrecen y, en un mismo nivel, el código
// crece.
func TestParamsOrderIsByLevelThenCode(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			// El nivel de un parámetro es la posición en la cadena del tipo de su
			// base más cercana; la cadena sale de la herencia del propio Set: un
			// parámetro con base el tipo mismo es el nivel 0.
			for _, typ := range []string{"Patient", "Observation", "Bundle"} {
				sps := set.SearchParameters(typ)
				level := func(sp searchindex.SearchParameter) int {
					switch {
					case slices.Contains(sp.Base, typ):
						return 0
					case slices.Contains(sp.Base, "DomainResource") && typ != "Bundle":
						return 1
					case slices.Contains(sp.Base, "Resource"):
						return 2
					}
					return 0 // un compartido (p. ej. clinical-date: base de varios tipos)
				}
				for i := 1; i < len(sps); i++ {
					a, b := level(sps[i-1]), level(sps[i])
					if a > b {
						t.Fatalf("%s: %s (level %d) before %s (level %d)", typ, sps[i-1].Code, a, sps[i].Code, b)
					}
					if a == b && sps[i-1].Code > sps[i].Code {
						t.Fatalf("%s: %s before %s in the same level", typ, sps[i-1].Code, sps[i].Code)
					}
				}
			}
		})
	}
}

// Los embebidos son lo que genera cmd/gendefs desde sus locks: abrir
// definitions/locks/<v>.lock, armar el Context y FromContext da un Set igual al
// embebido, con la misma huella. Si cambian los packages, el lock o el código
// que lee el Context, hay que correr make gendefs.
func TestEmbeddedMatchesLocks(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			c := openContext(t, name, nil)
			got, err := definitions.FromContext(c)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(set) || got.Fingerprint() != set.Fingerprint() {
				t.Errorf("the embedded %s data is not what gendefs generates from its lock: run make gendefs", name)
			}
			lock, err := fhirpkg.ReadLockFile(lockPath(name))
			if err != nil {
				t.Fatal(err)
			}
			if len(lock.Packages) != 1 || len(lock.Exceptions) != 0 || lock.Packages[0].Name != "hl7.fhir."+name+".core" {
				t.Errorf("the lock of %s must have only the core and no exceptions: %+v", name, lock)
			}
		})
	}
}

// Criterio 5: IsArrayElement y BindingSystem, comparados con un lector mínimo del
// snapshot y del ValueSet que no usa definitions ni fhirpkg: lee los .tgz del
// núcleo, escrito desde la especificación (StructureDefinition.snapshot,
// ElementDefinition.max y binding, y ValueSet.compose.include).
func TestArraysAndBindingsMatchASpecReader(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			tgz := filepath.Join(packagesDir(t), map[string]string{"r4": "hl7.fhir.r4.core-4.0.1.tgz", "r4b": "hl7.fhir.r4b.core-4.3.0.tgz", "r5": "hl7.fhir.r5.core-5.0.0.tgz"}[name])
			type element struct {
				Path    string `json:"path"`
				Max     string `json:"max"`
				Binding struct {
					Strength string `json:"strength"`
					ValueSet string `json:"valueSet"`
				} `json:"binding"`
			}
			arrays := map[string]map[string]bool{}
			required := map[string]string{} // ruta → ValueSet sin |versión
			systems := map[string]string{}  // ValueSet → único sistema
			forEachTgzFile(t, tgz, func(file string, raw []byte) {
				var head struct {
					ResourceType string `json:"resourceType"`
				}
				if json.Unmarshal(raw, &head) != nil {
					return
				}
				switch head.ResourceType {
				case "StructureDefinition":
					var sd struct {
						Kind       string `json:"kind"`
						Derivation string `json:"derivation"`
						Type       string `json:"type"`
						Snapshot   struct {
							Element []element `json:"element"`
						} `json:"snapshot"`
					}
					if err := json.Unmarshal(raw, &sd); err != nil {
						t.Fatal(err)
					}
					// Un tipo base: no un perfil (derivation constraint). La raíz de
					// Resource en R4 y R4B no declara derivation.
					if sd.Derivation == "constraint" || (sd.Kind != "resource" && sd.Kind != "complex-type") {
						return
					}
					for _, el := range sd.Snapshot.Element {
						if sd.Kind == "resource" && el.Max != "" && el.Max != "0" && el.Max != "1" {
							if arrays[sd.Type] == nil {
								arrays[sd.Type] = map[string]bool{}
							}
							arrays[sd.Type][el.Path] = true
						}
						if el.Binding.Strength == "required" && el.Binding.ValueSet != "" {
							required[el.Path], _, _ = strings.Cut(el.Binding.ValueSet, "|")
						}
					}
				case "ValueSet":
					var vs struct {
						URL     string `json:"url"`
						Compose struct {
							Include []struct {
								System   string   `json:"system"`
								ValueSet []string `json:"valueSet"`
							} `json:"include"`
						} `json:"compose"`
					}
					if err := json.Unmarshal(raw, &vs); err != nil {
						t.Fatal(err)
					}
					sys := ""
					for _, inc := range vs.Compose.Include {
						if inc.System == "" || len(inc.ValueSet) > 0 || (sys != "" && inc.System != sys) {
							sys = ""
							break
						}
						sys = inc.System
					}
					systems[vs.URL] = sys
				}
			})
			nArrays := 0
			for typ, paths := range arrays {
				for p := range paths {
					nArrays++
					if !set.IsArrayElement(typ, p) {
						t.Errorf("IsArrayElement(%s, %s) = false, the snapshot says repeating", typ, p)
					}
				}
			}
			if nArrays < 1000 {
				t.Fatalf("the reader found only %d repeating paths", nArrays)
			}
			d := dataOf(t, set)
			got := 0
			for typ, paths := range d.ArrayPaths {
				for _, p := range paths {
					got++
					if !arrays[typ][p] {
						t.Errorf("IsArrayElement(%s, %s) = true, the snapshot does not say repeating", typ, p)
					}
				}
			}
			if got != nArrays {
				t.Errorf("%d repeating paths, the reader found %d", got, nArrays)
			}
			wantBindings := map[string]string{}
			for p, vs := range required {
				if s := systems[vs]; s != "" {
					wantBindings[p] = s
				}
			}
			if len(wantBindings) < 300 {
				t.Fatalf("the reader found only %d bindings", len(wantBindings))
			}
			if !reflect.DeepEqual(d.BindingSystems, wantBindings) {
				t.Errorf("BindingSystems: %d, the reader found %d", len(d.BindingSystems), len(wantBindings))
			}
			for p, s := range wantBindings {
				if got, ok := set.BindingSystem(p); !ok || got != s {
					t.Errorf("BindingSystem(%s) = %q, %v, want %q", p, got, ok, s)
				}
			}
		})
	}
}

// Un ValueSet de un binding required que no se resuelve da ok = false en esa
// ruta, no un error (D6). Con el lock de US Core 6.1.0, la versión 4.0.1 de
// cuatro ValueSet del núcleo la declaran dos definiciones distintas (el núcleo y
// otro package del lock) y ningún paso las separa: el canónico con |versión no
// resuelve. Es lo esperado y queda fijado aquí; el núcleo solo los resuelve.
func TestBindingWithAnUnresolvedValueSetIsNotAnError(t *testing.T) {
	c := openContext(t, "r4-us-core-6.1.0", nil)
	set, err := definitions.FromContext(c)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Model()
	want := map[string]string{
		"MolecularSequence.structureVariant.variantType": "http://loinc.org/vs/LL379-9|4.0.1",
		"Timing.repeat.durationUnit":                     "http://hl7.org/fhir/ValueSet/units-of-time|4.0.1",
		"Timing.repeat.periodUnit":                       "http://hl7.org/fhir/ValueSet/units-of-time|4.0.1",
		"Timing.repeat.when":                             "http://hl7.org/fhir/ValueSet/event-timing|4.0.1",
	}
	got := map[string]string{}
	for _, p := range m.Paths() {
		strength, vs, ok := m.Binding(p)
		if !ok || strength != "required" || vs == "" {
			continue
		}
		if _, err := c.Resolve("ValueSet", vs); err != nil {
			got[p] = vs
			if sys, ok := set.BindingSystem(p); ok {
				t.Errorf("BindingSystem(%s) = %q for an unresolved ValueSet %s", p, sys, vs)
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("required bindings with an unresolved ValueSet:\n got  %v\n want %v", got, want)
	}
}

// El núcleo R5 oficial trae 18 referencias a 11 componentes que no existen
// (p. ej. Observation-code-value-string apunta a Observation-value-string): el
// composite entra al catálogo y el componente no se resuelve (criterio 6). Las 10
// composites ya figuran en el dorado como Unsupported.
func TestR5CompositesWithMissingComponents(t *testing.T) {
	set, err := definitions.R5()
	if err != nil {
		t.Fatal(err)
	}
	tgz := filepath.Join(packagesDir(t), "hl7.fhir.r5.core-5.0.0.tgz")
	urls := map[string]bool{}
	var composites []searchindex.SearchParameter
	forEachTgzFile(t, tgz, func(file string, raw []byte) {
		var sp searchindex.SearchParameter
		var head struct {
			ResourceType string `json:"resourceType"`
		}
		if json.Unmarshal(raw, &head) != nil || head.ResourceType != "SearchParameter" || json.Unmarshal(raw, &sp) != nil {
			return
		}
		urls[sp.URL] = true
		if sp.Type == "composite" {
			composites = append(composites, sp)
		}
	})
	refs, missing := 0, map[string]bool{}
	hosts := map[string]bool{}
	for _, c := range composites {
		for _, comp := range c.Components {
			if !urls[comp.Definition] {
				refs++
				missing[comp.Definition] = true
				hosts[c.URL] = true
				if _, ok := set.SearchParameterByURL(comp.Definition); ok {
					t.Errorf("%s resolves although the package does not have it", comp.Definition)
				}
				if _, ok := set.SearchParameterByURL(c.URL); !ok && len(c.Base) > 0 {
					t.Errorf("composite %s is not in the catalog", c.URL)
				}
			}
		}
	}
	if refs != 18 || len(missing) != 11 || len(hosts) != 10 {
		t.Errorf("%d references to %d missing components in %d composites, want 18, 11 and 10", refs, len(missing), len(hosts))
	}
}

// allPrefixes son los nueve prefijos de search-comparator (R4 search.html
// §3.1.1.4.5, R5 §3.2.1.5.6). Plan 010 §1.3: en los packages núcleo, todo
// parámetro indexable de fecha, número y cantidad los trae todos.
var allPrefixes = []string{"eq", "ne", "gt", "lt", "ge", "le", "sa", "eb", "ap"}

// TestComparatorAndModifier: los embebidos traen comparator y modifier del
// package (plan 010, D2). Con SEARCHINDEX_PACKAGES, además, son idénticos a los
// que lee un lector mínimo del JSON de cada SearchParameter.
func TestComparatorAndModifier(t *testing.T) {
	tgzs := map[string]string{"r4": "hl7.fhir.r4.core-4.0.1.tgz", "r4b": "hl7.fhir.r4b.core-4.3.0.tgz", "r5": "hl7.fhir.r5.core-5.0.0.tgz"}
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			indexable := 0
			for _, sp := range set.AllSearchParameters() {
				switch sp.Type {
				case "date", "number", "quantity":
					if sp.Expression == "" || len(sp.Base) == 0 {
						continue
					}
					indexable++
					got := slices.Clone(sp.Comparator)
					want := slices.Clone(allPrefixes)
					sort.Strings(got)
					sort.Strings(want)
					if !slices.Equal(got, want) {
						t.Errorf("%s: comparator %v, want the nine prefixes", sp.URL, sp.Comparator)
					}
				}
				if len(sp.Modifier) > 0 && !slices.Equal(sp.Modifier, []string{"missing"}) {
					t.Errorf("%s: modifier %v, want only missing", sp.URL, sp.Modifier)
				}
			}
			if indexable < 100 {
				t.Errorf("only %d indexable date, number and quantity parameters", indexable)
			}
			// El catálogo coincide con el package, parámetro por parámetro.
			dir := os.Getenv("SEARCHINDEX_PACKAGES")
			if dir == "" {
				return
			}
			byURL := map[string]searchindex.SearchParameter{}
			for _, sp := range set.AllSearchParameters() {
				byURL[sp.URL] = sp
			}
			checked := 0
			forEachTgzFile(t, filepath.Join(dir, tgzs[name]), func(file string, raw []byte) {
				var sp struct {
					ResourceType string   `json:"resourceType"`
					URL          string   `json:"url"`
					Comparator   []string `json:"comparator"`
					Modifier     []string `json:"modifier"`
				}
				if json.Unmarshal(raw, &sp) != nil || sp.ResourceType != "SearchParameter" {
					return
				}
				got, ok := byURL[sp.URL]
				if !ok {
					return
				}
				checked++
				if !slices.Equal(got.Comparator, sp.Comparator) || !slices.Equal(got.Modifier, sp.Modifier) {
					t.Errorf("%s: comparator %v modifier %v, package has %v and %v", sp.URL, got.Comparator, got.Modifier, sp.Comparator, sp.Modifier)
				}
			})
			if checked != len(byURL) {
				t.Errorf("compared %d of %d definitions", checked, len(byURL))
			}
		})
	}
}
