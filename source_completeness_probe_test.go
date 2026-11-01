package searchindex_test

// Las sondas del plan 004 §8.6 (P8-1, P8-2 y R9-1, R9-2) como tests
// permanentes: cada corrupción del índice, que el diferencial con server
// dejaba pasar, tiene que hacer fallar el oráculo de completitud
// (source_completeness_test.go), y el índice sin corromper tiene que pasar.
// Las sondas vienen de /private/tmp/…/plan8_probe_test.go y
// review9_probe_test.go (Codex), adaptadas al oráculo.

import (
	"slices"
	"testing"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
)

// probeCase corre Extract sobre un recurso con un SearchParameter sintético y
// arma el caso del oráculo con los índices de producción.
func probeCase(t *testing.T, v version, sp searchindex.SearchParameter, resource string) srcCase {
	t.Helper()
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: syntheticDefs{Definitions: defs, params: []searchindex.SearchParameter{sp}}, Model: v.model})
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(resource)
	res, err := e.Extract("Patient", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := fhirpath.NewDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	results, err := evalSources(v.model, doc, fhirpath.MustCompile(sp.Expression))
	if err != nil {
		t.Fatal(err)
	}
	unsupported := unsupportedOf(e, sp.URL)
	return srcCase{sp: sp, model: v.model, results: results, index: res.Index, warnings: res.Warnings,
		reported: func(typ string) bool { return unsupported[typ] }}
}

// TestSourceCompletenessRejectsCorruption: el índice de producción pasa; cada
// corrupción falla. Los esperados salen de la especificación (§3.1.1.4.8 y
// §3.1.1.4.10), no de la salida.
func TestSourceCompletenessRejectsCorruption(t *testing.T) {
	given := searchindex.SearchParameter{URL: "urn:probe:given", Code: "given", Type: "string", Expression: "Patient.name.given"}
	mixed := searchindex.SearchParameter{URL: "urn:probe:mixed", Code: "mixed", Type: "token", Expression: "Patient.name.given | Patient.multipleBirthInteger"}
	for _, tc := range []struct {
		name     string
		sp       searchindex.SearchParameter
		resource string
		corrupt  func(c *srcCase)
	}{
		{"Normalized that is not the normalization of Exact", given, `{"resourceType":"Patient","name":[{"given":["Álvaro"]}]}`,
			func(c *srcCase) {
				c.index.Strings["given"] = []searchindex.String{{Exact: "Álvaro", Normalized: "wrong"}}
			}},
		{"a row without a source", given, `{"resourceType":"Patient","name":[{"given":["Álvaro"]}]}`,
			func(c *srcCase) {
				c.index.Strings["given"] = append(slices.Clone(c.index.Strings["given"]), searchindex.String{Exact: "invented", Normalized: "invented"})
			}},
		{"a source repeated as two rows", given, `{"resourceType":"Patient","name":[{"given":["Álvaro"]}]}`,
			func(c *srcCase) {
				c.index.Strings["given"] = slices.Repeat(c.index.Strings["given"], 2)
			}},
		{"a warning with the value of a valid string", given, `{"resourceType":"Patient","name":[{"given":["Álvaro"]}]}`,
			func(c *srcCase) {
				c.index.Strings["given"] = nil
				c.warnings = []searchindex.Warning{{Param: "given", Value: "Álvaro", Reason: "a value of type string produced no entries"}}
			}},
		{"a spurious Unsupported(string)", given, `{"resourceType":"Patient","name":[{"given":["Álvaro"]}]}`,
			func(c *srcCase) {
				c.index.Strings["given"] = nil
				c.reported = func(typ string) bool { return typ == "string" }
			}},
		{"alpha and a quoted alpha, both deleted", mixed, `{"resourceType":"Patient","name":[{"given":["alpha","\"alpha\""]}]}`,
			func(c *srcCase) { c.index.Tokens["mixed"] = nil }},
		{"alpha and a quoted alpha, one deleted", mixed, `{"resourceType":"Patient","name":[{"given":["alpha","\"alpha\""]}]}`,
			func(c *srcCase) { c.index.Tokens["mixed"] = c.index.Tokens["mixed"][:1] }},
		{"the string 1 deleted next to the integer 1 in Unsupported", mixed, `{"resourceType":"Patient","name":[{"given":["1"]}],"multipleBirthInteger":1}`,
			func(c *srcCase) {
				c.index.Tokens["mixed"] = nil
				c.reported = func(typ string) bool { return typ == "integer" }
			}},
		{"the integer neither reported nor warned", mixed, `{"resourceType":"Patient","name":[{"given":["1"]}],"multipleBirthInteger":1}`,
			func(c *srcCase) { c.reported = func(string) bool { return false } }},
		{"a token for the integer", mixed, `{"resourceType":"Patient","name":[{"given":["1"]}],"multipleBirthInteger":1}`,
			func(c *srcCase) {
				c.index.Tokens["mixed"] = append(slices.Clone(c.index.Tokens["mixed"]), searchindex.Token{Code: "1", Kind: "integer"})
			}},
	} {
		for _, v := range versions {
			t.Run(v.name+" "+tc.name, func(t *testing.T) {
				c := probeCase(t, v, tc.sp, tc.resource)
				if len(c.index.Tokens[tc.sp.Code])+len(c.index.Strings[tc.sp.Code]) == 0 {
					t.Fatal("invalid witness: the resource gives no values")
				}
				if p := completenessProblems(c); len(p) != 0 {
					t.Fatalf("the full index is rejected: %v", p)
				}
				tc.corrupt(&c)
				if p := completenessProblems(c); len(p) == 0 {
					t.Error("the oracle accepts the corruption")
				}
			})
		}
	}
}

// TestSourceCompletenessWarnsOnlyInvalidSources: una advertencia excusa solo
// una fuente que la gramática de referencias da por inválida (P8-2).
func TestSourceCompletenessWarnsOnlyInvalidSources(t *testing.T) {
	sp := searchindex.SearchParameter{URL: "urn:probe:ref", Code: "ref", Type: "reference", Expression: "Patient.generalPractitioner"}
	for _, tc := range []struct {
		literal string
		excused bool
	}{
		{"Practitioner/1", false},
		{"http://example.org/fhir/Practitioner/1", false},
		{"not a reference?x", true},
	} {
		for _, v := range versions {
			t.Run(v.name+" "+tc.literal, func(t *testing.T) {
				c := probeCase(t, v, sp, `{"resourceType":"Patient","generalPractitioner":[{"reference":"`+tc.literal+`"}]}`)
				if p := completenessProblems(c); len(p) != 0 {
					t.Fatalf("the full index is rejected: %v", p)
				}
				c.index.References = nil
				c.warnings = []searchindex.Warning{{Param: "ref", Value: c.results[0].text, Reason: "a value of type Reference produced no entries"}}
				if p := completenessProblems(c); (len(p) == 0) != tc.excused {
					t.Errorf("a warning with the value of %q: excused %v, want %v (%v)", tc.literal, len(p) == 0, tc.excused, p)
				}
			})
		}
	}
}

// TestSourceCompletenessUnpairedAugments: el emparejamiento es bipartito. a1
// admite b1 y b2, y a2 solo b1: una asignación golosa deja a2 sin pareja.
func TestSourceCompletenessUnpairedAugments(t *testing.T) {
	ok := map[[2]int]bool{{1, 1}: true, {1, 2}: true, {2, 1}: true}
	as, bs := []int{1, 2}, []int{1, 2}
	if got := unpaired(as, bs, func(a, b int) bool { return ok[[2]int{a, b}] }); len(got) != 0 {
		t.Errorf("a perfect matching exists, unpaired %v", got)
	}
	if got := unpaired([]int{1, 2, 3}, bs, func(a, b int) bool { return ok[[2]int{a, b}] }); len(got) != 1 {
		t.Errorf("three sources for two values leave one unpaired, got %v", got)
	}
}

// TestSourceCompletenessRequiredSources: las fuentes que la especificación
// indexa, y que el oráculo exige aunque el valor parezca no tener clave
// (§3.1.1.4.10 y §3.1.1.4.12): el Identifier solo con type.text, y el
// elemento de tipo Resource.
func TestSourceCompletenessRequiredSources(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sp       searchindex.SearchParameter
		resource string
		rt       string
	}{
		{"Identifier with only type.text", searchindex.SearchParameter{URL: "urn:probe:id", Code: "id", Type: "token", Expression: "Patient.identifier"},
			`{"resourceType":"Patient","identifier":[{"type":{"text":"passport"}}]}`, "Patient"},
		{"an element of type Resource", searchindex.SearchParameter{URL: "urn:probe:res", Code: "res", Type: "reference", Expression: "Bundle.entry.resource"},
			`{"resourceType":"Bundle","type":"collection","entry":[{"resource":{"resourceType":"Patient","id":"p1"}}]}`, "Bundle"},
	} {
		for _, v := range versions {
			t.Run(v.name+" "+tc.name, func(t *testing.T) {
				defs, err := v.defs()
				if err != nil {
					t.Fatal(err)
				}
				e, err := searchindex.New(searchindex.Config{Definitions: syntheticDefs{Definitions: defs, params: []searchindex.SearchParameter{tc.sp}}, Model: v.model})
				if err != nil {
					t.Fatal(err)
				}
				raw := []byte(tc.resource)
				res, err := e.Extract(tc.rt, raw, nil)
				if err != nil {
					t.Fatal(err)
				}
				doc, err := fhirpath.NewDocument(raw)
				if err != nil {
					t.Fatal(err)
				}
				results, err := evalSources(v.model, doc, fhirpath.MustCompile(tc.sp.Expression))
				if err != nil {
					t.Fatal(err)
				}
				c := srcCase{sp: tc.sp, model: v.model, results: results, index: res.Index, warnings: res.Warnings}
				if len(c.index.Tokens[tc.sp.Code])+len(c.index.References[tc.sp.Code]) != 1 {
					t.Fatalf("invalid witness: %+v", c.index)
				}
				if p := completenessProblems(c); len(p) != 0 {
					t.Fatalf("the full index is rejected: %v", p)
				}
				c.index = searchindex.Index{}
				if p := completenessProblems(c); len(p) == 0 {
					t.Error("the oracle does not require the source")
				}
			})
		}
	}
}
