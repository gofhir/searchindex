package gen

// Tests de C6 del plan 001d (§2.2): un include que pide un system entero
// (con system y sin concept, filter, valueSet ni version) selecciona todos
// sus códigos (R4 y R4B valueset.html §4.9.5, R5 §4.9.6: «If there are no
// codes or filters, then all codes defined by the code system are
// included»). Si ese CodeSystem no está cargado, gen toma los códigos que los
// ValueSet cargados enumeran para el system sin versión, en orden de URL de
// ValueSet y de código; sin candidatos, la expansión queda sin resolver.

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// testWholeSystem: la regla del include que el test reconoce, escrita aparte.
func testWholeSystem(r testRule) bool {
	return r.System != "" && len(r.Concept) == 0 && len(r.Filter) == 0 && len(r.ValueSet) == 0 && r.Version == ""
}

// TestWholeSystemOfUnloadedCodeSystem: para cada include de system entero
// sin CodeSystem cargado, gen da exactamente los códigos enumerados para ese
// system, sin versión, por los ValueSet que ganan, en el orden de la regla.
// Los candidatos los calcula el test leyendo los packages.
func TestWholeSystemOfUnloadedCodeSystem(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			loaded := map[string]bool{}
			winner := map[string]*testCompose{} // el último package gana
			for _, f := range append([]string{p.Core}, p.Terminology...) {
				_, res := readPackage(t, filepath.Join(dir, f))
				for _, r := range res {
					switch r.ResourceType {
					case resourceCodeSystem:
						loaded[r.URL] = true
					case resourceValueSet:
						winner[r.URL] = r.compose
					}
				}
			}
			type pair struct{ vs, code string }
			enumerated := map[string][]pair{}
			for url, c := range winner {
				for _, inc := range c.Compose.Include {
					if inc.System == "" || inc.Version != "" || len(inc.Concept) == 0 {
						continue
					}
					for _, cc := range inc.Concept {
						enumerated[inc.System] = append(enumerated[inc.System], pair{url, cc.Code})
					}
				}
			}
			want := map[string][]string{}
			for system, ps := range enumerated {
				sort.Slice(ps, func(i, j int) bool {
					if ps[i].vs != ps[j].vs {
						return ps[i].vs < ps[j].vs
					}
					return ps[i].code < ps[j].code
				})
				seen := map[string]bool{}
				for _, x := range ps {
					if !seen[x.code] {
						seen[x.code] = true
						want[system] = append(want[system], x.code)
					}
				}
			}
			resolved, unresolved := 0, 0
			for url, c := range winner {
				for i, inc := range c.Compose.Include {
					if !testWholeSystem(inc) || loaded[inc.System] {
						continue
					}
					var got []string
					for _, x := range g.expandInclude(url, i) {
						if x.system != inc.System {
							t.Fatalf("%s include[%d]: code %s#%s from another system", url, i, x.system, x.code)
						}
						got = append(got, x.code)
					}
					if strings.Join(got, " ") != strings.Join(want[inc.System], " ") {
						t.Errorf("%s include[%d] (%s): %d codes, want the %d enumerated ones in order", url, i, inc.System, len(got), len(want[inc.System]))
					}
					if len(got) > 0 {
						resolved++
					} else {
						unresolved++
					}
				}
			}
			if resolved == 0 || unresolved == 0 {
				t.Errorf("%d whole-system includes resolved, %d unresolved: both must be exercised", resolved, unresolved)
			}
			t.Logf("%d whole-system includes of unloaded code systems resolved, %d unresolved", resolved, unresolved)
		})
	}
}

// TestLanguageAndMimeTypeFromEnumeratedCodes: casos del plan. all-languages
// y mimetypes son includes de system entero de urn:ietf:bcp:47 y
// urn:ietf:bcp:13, que ningún package define como CodeSystem; en R5,
// Resource.language tiene binding required a all-languages.
func TestLanguageAndMimeTypeFromEnumeratedCodes(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			for vs, system := range map[string]string{
				"http://hl7.org/fhir/ValueSet/all-languages": "urn:ietf:bcp:47",
				"http://hl7.org/fhir/ValueSet/mimetypes":     "urn:ietf:bcp:13",
			} {
				got := g.expandAll(vs)
				if len(got) == 0 {
					t.Errorf("%s does not expand", vs)
				}
				for _, c := range got {
					if c.system != system {
						t.Errorf("%s: %s#%s, want system %s", vs, c.system, c.code, system)
					}
				}
			}
		})
	}
	p := readGenPackages(t)[2]
	g := loadGen(t, dir, p)
	langs := map[string]bool{}
	for _, c := range g.expandAll("http://hl7.org/fhir/ValueSet/all-languages") {
		langs[c.code] = true
	}
	ins, err := g.Instances("Basic", Hints{})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, in := range ins {
		for _, n := range in.Nodes {
			if n.Location == "Basic.language" {
				found++
				if !n.FromBinding || !langs[n.Value] {
					t.Errorf("%s: Basic.language = %q, want a code of all-languages", in.Name, n.Value)
				}
			}
		}
	}
	if found == 0 {
		t.Error("no instance of Basic writes Basic.language")
	}
}

// TestNotWholeSystem: casos negativos con definiciones en memoria. Un
// include con system y valueSet, version o filter no pide el system entero,
// y un exclude del system quita sus códigos de los candidatos.
func TestNotWholeSystem(t *testing.T) {
	const x = "http://example.org/unloaded"
	enum := &valueSet{URL: "http://example.org/vs/enum", Compose: &compose{Include: []composeRule{{System: x, Concept: []composeConcept{{Code: "b"}, {Code: "a"}}}}}}
	other := &valueSet{URL: "http://example.org/vs/other", Compose: &compose{Include: []composeRule{{System: "http://example.org/other", Concept: []composeConcept{{Code: "a"}}}}}}
	g := &Generator{valueSets: map[string][]*valueSet{enum.URL: {enum}, other.URL: {other}}, codeSystems: map[string][]*codeSystem{}}
	g.enumerate()
	cases := []struct {
		name string
		rule composeRule
		want string
	}{
		{"whole system", composeRule{System: x}, "a b"},
		{"with valueSet", composeRule{System: x, ValueSet: []string{other.URL}}, ""},
		{"with version", composeRule{System: x, Version: "1"}, ""},
		{"with filter", composeRule{System: x, Filter: []json.RawMessage{json.RawMessage(`{"property":"concept","op":"is-a","value":"a"}`)}}, ""},
	}
	for _, c := range cases {
		codes, _ := g.rule(c.rule, map[string]bool{})
		var got []string
		for _, cc := range codes {
			got = append(got, cc.code)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, want %q", c.name, strings.Join(got, " "), c.want)
		}
	}
	excl := &valueSet{URL: "http://example.org/vs/excl", Compose: &compose{Include: []composeRule{{System: x}}, Exclude: []composeRule{{System: x, Concept: []composeConcept{{Code: "a"}}}}}}
	g.valueSets[excl.URL] = []*valueSet{excl}
	var got []string
	for _, c := range g.expandAll(excl.URL) {
		got = append(got, c.code)
	}
	if strings.Join(got, " ") != "b" {
		t.Errorf("whole system with an exclude of a: %q, want %q", strings.Join(got, " "), "b")
	}
}
