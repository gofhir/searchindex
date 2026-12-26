package searchindex_test

// Los oráculos de valores de la especificación sobre los ejemplos oficiales
// (plan 004 §8.7, traslado b del P8-3): para date, number, quantity y special,
// cada resultado de la expresión, evaluada con el modelo, tiene que dar
// exactamente las entradas que el oráculo de los generados calcula desde la
// especificación (leaves.expected: R4 search.html §3.1.1.4.5, §3.1.1.4.7,
// §3.1.1.4.11; ADR-008; plan 003; plan 004 D3). Los ejemplos oficiales no
// pasan por gen, así que sus hojas salen de aplanar el JSON del recurso con
// las ubicaciones que da fhirpath (Observation.component[0].valueQuantity).
// Es lo que el diferencial con server comprobaba valor a valor (un nacimiento
// corrido un año, un decimal con otra escala, un Range con otro límite) y
// que el dorado solo congela. Los composites los cubre TestCompositeReach.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/internal/gen"
)

// jsonLeaves aplana un recurso en hojas con la ubicación de fhirpath: la
// clave JSON, y un índice por cada elemento de un arreglo. Ni tipos ni
// bindings: los oráculos de valores leen solo ubicación y texto.
func jsonLeaves(raw []byte) (leaves, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return leaves{}, err
	}
	var nodes []gen.Node
	var walk func(loc string, v any)
	walk = func(loc string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				walk(loc+"."+k, c)
			}
		case []any:
			for i, c := range x {
				walk(loc+"["+strconv.Itoa(i)+"]", c)
			}
		case string:
			nodes = append(nodes, gen.Node{Location: loc, Value: x})
		case json.Number:
			nodes = append(nodes, gen.Node{Location: loc, Value: x.String()})
		case bool:
			nodes = append(nodes, gen.Node{Location: loc, Value: fmt.Sprint(x)})
		}
	}
	rt, _ := root["resourceType"].(string)
	delete(root, "resourceType")
	for k, c := range root {
		walk(rt+"."+k, c)
	}
	// Un orden estable: los oráculos recorren las hojas.
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Location < nodes[j].Location })
	return newLeaves(nodes), nil
}

// valueParam: los tipos de parámetro que recorre este oráculo.
func valueParam(t string) bool {
	switch t {
	case "date", "number", "quantity", "special":
		return true
	}
	return false
}

// valueEntries: las entradas que la especificación da para el resultado val
// de un parámetro, y si el oráculo no lo supo leer (invalid, que se cuenta y
// se muestra, no se adivina).
func valueEntries(lv leaves, sp searchindex.SearchParameter, val types.Value, isResource func(string) bool) (entries []string, invalid string) {
	if sp.Type == "special" {
		// near busca sobre Location.position (descripción de Location-near);
		// los demás special no se indexan (plan 004, D3).
		o, ok := val.(*types.ObjectValue)
		if !ok || o.Location() != "Location.position" {
			return nil, ""
		}
		entries, _ = expectedCoordinates(lv, o.Location())
		return entries, ""
	}
	var x expectation
	if o, ok := val.(*types.ObjectValue); ok {
		x = lv.expected(sp.Type, val, o.Location(), isResource)
	} else {
		// Un primitivo: su tipo es el del modelo, y no hay hoja que lo
		// distinga de otra con el mismo texto.
		x = lv.expected(sp.Type, val, "", isResource)
	}
	return x.entries, x.invalid
}

// valueProblems compara las entradas de un parámetro con las esperadas.
func valueProblems(lv leaves, sp searchindex.SearchParameter, col types.Collection, ix searchindex.Index, isResource func(string) bool) (problems []string, invalid int) {
	var want []string
	for _, val := range col {
		entries, bad := valueEntries(lv, sp, val, isResource)
		if bad != "" {
			invalid++
		}
		want = append(want, entries...)
	}
	extra, missing := multisetDiff(actualEntries(ix, sp.Code), want)
	for _, x := range extra {
		problems = append(problems, "an entry the specification does not give: "+x)
	}
	for _, x := range missing {
		problems = append(problems, "an entry the specification gives and searchindex lacks: "+x)
	}
	return problems, invalid
}

// TestSourceValues: date, number, quantity y special sobre los ejemplos
// oficiales de R4, R4B y R5.
func TestSourceValues(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			cache := fhirpath.NewExpressionCache(512)
			var pairs, entries, invalid, problems int
			for _, ex := range readExamples(t, filepath.Join(dir, examplePackages[v.name])) {
				res, err := e.Extract(ex.resourceType, ex.raw, nil)
				if err != nil {
					t.Errorf("%s: %v", ex.name, err)
					continue
				}
				var lv leaves
				var doc *fhirpath.Document
				for _, sp := range defs.SearchParameters(ex.resourceType) {
					if !valueParam(sp.Type) || sp.Expression == "" {
						continue
					}
					expr, err := cache.Get(sp.Expression)
					if err != nil {
						continue
					}
					if doc == nil {
						if lv, err = jsonLeaves(ex.raw); err != nil {
							t.Fatalf("%s: %v", ex.name, err)
						}
						lv.sampledCodes = v.name == "R5" // «decimal values or codes» (R5, SampledData.data)
						if doc, err = fhirpath.NewDocument(ex.raw); err != nil {
							t.Fatalf("%s: %v", ex.name, err)
						}
					}
					col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(v.model), fhirpath.WithResolver(specResolver{v.model.IsResource}))
					if err != nil {
						if n := valuesOf(res.Index, sp.Code); n > 0 {
							t.Errorf("%s %s: the evaluation fails and the index has %d entries", ex.name, sp.Code, n)
						}
						continue
					}
					pairs++
					ps, bad := valueProblems(lv, sp, col, res.Index, v.model.IsResource)
					invalid += bad
					entries += valuesOf(res.Index, sp.Code)
					for _, p := range ps {
						problems++
						if problems <= 40 {
							t.Errorf("%s %s: %s", ex.name, sp.Code, p)
						}
					}
				}
			}
			t.Logf("%s: %d parameter pairs, %d entries, %d values the oracle does not read, %d problems", v.name, pairs, entries, invalid, problems)
		})
	}
}

// shiftYear: el intervalo corrido un año, para la sonda de corrupción.
func shiftYear(r searchindex.DateRange) searchindex.DateRange {
	r.Start, r.End = r.Start.AddDate(1, 0, 0), r.End.AddDate(1, 0, 0)
	return r
}

// TestSourceValuesRejectCorruption: una entrada de producción corrompida, que
// el diferencial con server dejaba pasar en los ejemplos oficiales (P8-3), la
// rechaza el oráculo; la entrada sin corromper pasa.
func TestSourceValuesRejectCorruption(t *testing.T) {
	utc := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name     string
		sp       searchindex.SearchParameter
		resource string
		corrupt  func(ix *searchindex.Index)
	}{
		{"a birth date shifted by one year", searchindex.SearchParameter{Code: "birthdate", Type: "date", Expression: "Patient.birthDate"},
			`{"resourceType":"Patient","birthDate":"1980-01-01"}`,
			func(ix *searchindex.Index) { ix.Dates["birthdate"][0] = shiftYear(ix.Dates["birthdate"][0]) }},
		{"a date lost", searchindex.SearchParameter{Code: "birthdate", Type: "date", Expression: "Patient.birthDate"},
			`{"resourceType":"Patient","birthDate":"1980-01-01"}`,
			func(ix *searchindex.Index) { ix.Dates["birthdate"] = nil }},
		{"a date repeated", searchindex.SearchParameter{Code: "birthdate", Type: "date", Expression: "Patient.birthDate"},
			`{"resourceType":"Patient","birthDate":"1980-01-01"}`,
			func(ix *searchindex.Index) {
				ix.Dates["birthdate"] = append(ix.Dates["birthdate"], ix.Dates["birthdate"][0])
			}},
		{"a Period with a closed end that is open", searchindex.SearchParameter{Code: "when", Type: "date", Expression: "Encounter.period"},
			`{"resourceType":"Encounter","status":"finished","class":{"code":"x"},"period":{"start":"2020-01-02","end":"2020-01-03"}}`,
			func(ix *searchindex.Index) { ix.Dates["when"][0].OpenEnd = true }},
		{"a Period end that loses its day", searchindex.SearchParameter{Code: "when", Type: "date", Expression: "Encounter.period"},
			`{"resourceType":"Encounter","status":"finished","class":{"code":"x"},"period":{"start":"2020-01-02","end":"2020-01-03"}}`,
			func(ix *searchindex.Index) { ix.Dates["when"][0].End = utc(2020, 1, 3) }},
		{"a date with the wrong precision", searchindex.SearchParameter{Code: "birthdate", Type: "date", Expression: "Patient.birthDate"},
			`{"resourceType":"Patient","birthDate":"1980-05"}`,
			func(ix *searchindex.Index) { ix.Dates["birthdate"][0].Precision = searchindex.PrecisionDay }},
		{"a Timing envelope that drops an event", searchindex.SearchParameter{Code: "when", Type: "date", Expression: "ServiceRequest.occurrence"},
			`{"resourceType":"ServiceRequest","status":"active","intent":"order","subject":{"reference":"Patient/1"},"occurrenceTiming":{"event":["2020-01-02","2020-01-09"]}}`,
			func(ix *searchindex.Index) { ix.Dates["when"][0].End = utc(2020, 1, 3) }},
		{"a decimal with another scale", searchindex.SearchParameter{Code: "num", Type: "number", Expression: "RiskAssessment.prediction.probability"},
			`{"resourceType":"RiskAssessment","status":"final","subject":{"reference":"Patient/1"},"prediction":[{"probabilityDecimal":0.50}]}`,
			func(ix *searchindex.Index) {
				n := ix.Numbers["num"][0]
				n.Value = n.Value.Round(1)
				ix.Numbers["num"][0] = n
			}},
		{"an integer reported as a decimal", searchindex.SearchParameter{Code: "num", Type: "number", Expression: "Patient.multipleBirthInteger"},
			`{"resourceType":"Patient","multipleBirthInteger":2}`,
			func(ix *searchindex.Index) { ix.Numbers["num"][0].Integer = false }},
		{"a quantity with another unit", searchindex.SearchParameter{Code: "q", Type: "quantity", Expression: "Observation.value"},
			`{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueQuantity":{"value":1.5,"unit":"mg","system":"http://unitsofmeasure.org","code":"mg"}}`,
			func(ix *searchindex.Index) { ix.Quantities["q"][0].Code = "g" }},
		{"a quantity that loses its comparator", searchindex.SearchParameter{Code: "q", Type: "quantity", Expression: "Observation.value"},
			`{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueQuantity":{"value":1.5,"comparator":"<","unit":"mg"}}`,
			func(ix *searchindex.Index) { ix.Quantities["q"][0].Comparator = "" }},
		{"a Range with another high bound", searchindex.SearchParameter{Code: "q", Type: "quantity", Expression: "Observation.value"},
			`{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueRange":{"low":{"value":1,"unit":"mg"},"high":{"value":3,"unit":"mg"}}}`,
			func(ix *searchindex.Index) {
				h := *ix.Quantities["q"][0].High
				h.Value = h.Value.Add(h.Value)
				ix.Quantities["q"][0].High = &h
			}},
		{"a position with swapped coordinates", searchindex.SearchParameter{Code: "near", Type: "special", Expression: "Location.position"},
			`{"resourceType":"Location","position":{"longitude":-71.6,"latitude":-33.4}}`,
			func(ix *searchindex.Index) {
				c := ix.Coordinates["near"][0]
				c.Latitude, c.Longitude = c.Longitude, c.Latitude
				ix.Coordinates["near"][0] = c
			}},
	} {
		for _, v := range versions {
			t.Run(v.name+" "+tc.name, func(t *testing.T) {
				defs, err := v.defs()
				if err != nil {
					t.Fatal(err)
				}
				rt := tc.sp.Expression[:strings.Index(tc.sp.Expression, ".")]
				e, err := searchindex.New(searchindex.Config{Definitions: syntheticDefs{Definitions: defs, params: []searchindex.SearchParameter{tc.sp}}, Model: v.model})
				if err != nil {
					t.Fatal(err)
				}
				raw := []byte(tc.resource)
				res, err := e.Extract(rt, raw, nil)
				if err != nil {
					t.Fatal(err)
				}
				doc, err := fhirpath.NewDocument(raw)
				if err != nil {
					t.Fatal(err)
				}
				col, err := doc.EvaluateWithOptions(fhirpath.MustCompile(tc.sp.Expression), fhirpath.WithModel(v.model))
				if err != nil {
					t.Fatal(err)
				}
				lv, err := jsonLeaves(raw)
				if err != nil {
					t.Fatal(err)
				}
				lv.sampledCodes = v.name == "R5"
				if valuesOf(res.Index, tc.sp.Code) != 1 {
					t.Fatalf("invalid witness: %+v", res.Index)
				}
				if p, _ := valueProblems(lv, tc.sp, col, res.Index, v.model.IsResource); len(p) != 0 {
					t.Fatalf("the full index is rejected: %v", p)
				}
				tc.corrupt(&res.Index)
				if p, _ := valueProblems(lv, tc.sp, col, res.Index, v.model.IsResource); len(p) == 0 {
					t.Error("the oracle accepts the corruption")
				}
			})
		}
	}
}
