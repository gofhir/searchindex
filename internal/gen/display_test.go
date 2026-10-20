package gen

// Tests de C5 del plan 001d: el display de un código sale de concept.display
// en el CodeSystem que resuelve C4 (codesystem.html, CodeSystem.concept.display;
// datatypes.html, Coding.display: «A representation of the meaning of the
// code in the system»). Sin display en el concepto, no se escribe. Los
// valores esperados se leen de los packages en el test.

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// testDisplays aplana CodeSystem.concept en código → display.
func testDisplays(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	type c struct {
		Code    string `json:"code"`
		Display string `json:"display"`
		Concept []c    `json:"concept"`
	}
	var cs struct {
		Concept []c `json:"concept"`
	}
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	seen := map[string]bool{}
	var walk func([]c)
	walk = func(cs []c) {
		for _, x := range cs {
			if seen[x.Code] {
				// csd-1: un código repetido no tiene un display definido.
				out[x.Code] = ""
			} else {
				out[x.Code] = x.Display
			}
			seen[x.Code] = true
			walk(x.Concept)
		}
	}
	walk(cs.Concept)
	return out
}

// TestRepeatedCodeHasNoDisplay: un CodeSystem que define un código más de una
// vez viola csd-1 («Within a code system definition, all the codes SHALL be
// unique», StructureDefinition CodeSystem en R4, R4B y R5). gen no elige
// uno de sus displays. Los repetidos se buscan en los packages, sin gen; el
// core de R4B tiene uno (therapy-relationship-type#indicated-only-before),
// así que el test no puede pasar sin casos.
func TestRepeatedCodeHasNoDisplay(t *testing.T) {
	dir := packagesDir(t)
	found := 0
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			for _, f := range append([]string{p.Core}, p.Terminology...) {
				packageEntries(t, filepath.Join(dir, f), "CodeSystem-", func(raw []byte) {
					var cs struct{ URL, Version string }
					if err := json.Unmarshal(raw, &cs); err != nil {
						t.Fatal(err)
					}
					for _, code := range repeatedCodes(t, raw) {
						if winner, _ := g.codeSystemAt(cs.URL, cs.Version); winner == nil || winner.Version != cs.Version {
							continue
						}
						found++
						if d, _ := g.display(cs.URL, cs.Version, code); d != "" {
							t.Errorf("%s|%s#%s is defined more than once, but gen writes display %q", cs.URL, cs.Version, code, d)
						}
					}
				})
			}
		})
	}
	if found == 0 {
		t.Error("no repeated code found: the R4B core repeats therapy-relationship-type#indicated-only-before")
	}
}

// repeatedCodes: los códigos que el CodeSystem define más de una vez, en
// cualquier nivel de la jerarquía.
func repeatedCodes(t *testing.T, raw []byte) []string {
	t.Helper()
	type c struct {
		Code    string `json:"code"`
		Concept []c    `json:"concept"`
	}
	var cs struct {
		Concept []c `json:"concept"`
	}
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	var walk func([]c)
	walk = func(cs []c) {
		for _, x := range cs {
			count[x.Code]++
			walk(x.Concept)
		}
	}
	walk(cs.Concept)
	var out []string
	for code, n := range count {
		if n > 1 {
			out = append(out, code)
		}
	}
	sort.Strings(out)
	return out
}

// TestDisplayFromConcept: casos escritos leyendo los packages. DL y gender
// vienen de hl7.terminology 7.4.0, que pisa la definición del core; TID es
// un código igual a su display; ERR es un concepto sin display.
func TestDisplayFromConcept(t *testing.T) {
	dir := packagesDir(t)
	cases := []struct {
		system, code, display string
	}{
		{"http://terminology.hl7.org/CodeSystem/v2-0203", "DL", "Driver's license number"},
		{"http://terminology.hl7.org/CodeSystem/usage-context-type", "gender", "Gender"},
		{"http://terminology.hl7.org/CodeSystem/v3-GTSAbbreviation", "TID", "TID"},
		{"http://terminology.hl7.org/CodeSystem/v3-AcknowledgementDetailType", "ERR", ""},
	}
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			for _, c := range cases {
				got, of := g.display(c.system, "", c.code)
				if got != c.display {
					t.Errorf("%s#%s: display %q, want %q", c.system, c.code, got, c.display)
				}
				if c.display != "" && !strings.HasPrefix(of, c.system+canonicalSep) {
					t.Errorf("%s#%s: display of %q, want the CodeSystem %s", c.system, c.code, of, c.system)
				}
			}
		})
	}
}

// TestDisplayNodesMatchTheirConcept: en todas las instancias, cada display
// con DisplayOf es el concept.display de ese CodeSystem y versión, leído del
// package por el test; y un coding con un código del binding va sin display
// solo si ninguna versión cargada de su system le da uno.
func TestDisplayNodesMatchTheirConcept(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			displays := map[string]map[string]string{} // url|versión → código → display
			for _, f := range append([]string{p.Core}, p.Terminology...) {
				_, res := readPackage(t, filepath.Join(dir, f))
				for _, r := range res {
					if r.displays != nil {
						displays[r.URL+canonicalSep+r.Version] = r.displays
					}
				}
			}
			checked, absent := 0, 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					at := map[string]Node{}
					for _, n := range in.Nodes {
						at[n.Location] = n
					}
					for _, n := range in.Nodes {
						if n.DisplayOf != "" {
							code, ok := at[strings.TrimSuffix(n.Location, keyDisplay)+keyCode]
							want, known := displays[n.DisplayOf][code.Value]
							if !ok || !known || want != n.Value {
								t.Fatalf("%s %s: display %q of %s, want %q (code %q)", in.Name, n.Location, n.Value, n.DisplayOf, want, code.Value)
							}
							checked++
							continue
						}
						if !n.FromBinding || n.Type != typeCode || !strings.HasSuffix(n.Location, "."+keyCode) {
							continue
						}
						base := strings.TrimSuffix(n.Location, keyCode)
						sys, ok := at[base+keySystem]
						if !ok {
							continue // un code suelto, sin Coding
						}
						d, hasDisplay := at[base+keyDisplay]
						if hasDisplay && d.DisplayOf == "" {
							t.Fatalf("%s %s: the display of a bound code does not say where it comes from", in.Name, d.Location)
						}
						if !hasDisplay {
							// Sin display: ninguna versión cargada del system lo tiene.
							for key, ds := range displays {
								if strings.HasPrefix(key, sys.Value+canonicalSep) && ds[n.Value] != "" {
									t.Fatalf("%s %s: no display, but %s has %q", in.Name, n.Location, key, ds[n.Value])
								}
							}
							absent++
						}
					}
				}
			}
			if checked == 0 || absent == 0 {
				t.Errorf("%d displays checked, %d bound codes without display: both kinds must be exercised", checked, absent)
			}
			t.Logf("%d displays checked against their concept; %d bound codes without display", checked, absent)
		})
	}
}
