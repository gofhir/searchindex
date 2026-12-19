package searchindex_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
)

// TestWarningKinds (plan 010, D2): toda razón de advertencia tiene clase. Se
// recorren las constantes reason* de adr001.go por el AST, y cada una tiene que
// dar una clase al construir una advertencia con ese texto.
func TestWarningKinds(t *testing.T) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "adr001.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var reasons []string
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range vs.Names {
			if !strings.HasPrefix(name.Name, "reason") || i >= len(vs.Values) {
				continue
			}
			if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, _ := strconv.Unquote(lit.Value)
				reasons = append(reasons, s)
			}
		}
		return true
	})
	if len(reasons) < 15 {
		t.Fatalf("found only %d reason constants: the walk is not looking where it should", len(reasons))
	}
	for _, r := range reasons {
		switch k := searchindex.KindOfReason(r); k {
		case searchindex.WarningNoValue, searchindex.WarningIncomplete, searchindex.WarningNote:
		default:
			t.Errorf("reason %q has no class (%q)", r, k)
		}
	}
	// Los motivos con una parte variable.
	// La clase esperada sale del plan 010, D2: un valor que no se pudo leer es
	// incompleto (Match no puede decidir), una ausencia conocida es no-value y
	// lo que no cambia el resultado es note.
	for r, want := range map[string]searchindex.WarningKind{
		"evaluation error: boom":                                       searchindex.WarningIncomplete,
		"the model did not resolve the value type (Object)":            searchindex.WarningIncomplete,
		"a value of type Coding produced no entries":                   searchindex.WarningNoValue,
		"not a valid literal reference: x":                             searchindex.WarningNote,
		"composite component 2: evaluation error: boom":                searchindex.WarningIncomplete,
		"composite component 1: a value of type X produced no entries": searchindex.WarningNoValue,
		"composite component 3: value type X not supported for token":  searchindex.WarningNote,
	} {
		if k := searchindex.KindOfReason(r); k != want {
			t.Errorf("reason %q: class %q, want %q", r, k, want)
		}
	}
	if k := searchindex.KindOfReason("some unknown reason"); k != "" {
		t.Errorf("an unknown reason got the class %q", k)
	}
}

// TestWarningKindsByCase: la clase de cada advertencia en datos reales, con el
// esperado de la definición de D2 y no del texto de Reason: no-value es una
// ausencia conocida (un elemento solo con extensiones, data-absent-reason),
// incomplete es un valor perdido, note es informativa (conserva el intervalo).
func TestWarningKindsByCase(t *testing.T) {
	cases := []struct {
		name, resource, param string
		want                  searchindex.WarningKind
	}{
		{"extension-only date (data-absent-reason)", `{"resourceType":"Patient","_birthDate":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]}}`, "birthdate", searchindex.WarningNoValue},
		{"unreadable date", `{"resourceType":"Patient","birthDate":"2020-13-45"}`, "birthdate", searchindex.WarningIncomplete},
		{"date with time and no zone keeps its interval", `{"resourceType":"Patient","deceasedDateTime":"2020-01-15T10:00:00"}`, "death-date", searchindex.WarningNote},
		{"Period without bounds", `{"resourceType":"Account","status":"active","servicePeriod":{}}`, "period", searchindex.WarningNoValue},
		{"Period that ends before it starts", `{"resourceType":"Account","status":"active","servicePeriod":{"start":"2020-02-01","end":"2020-01-01"}}`, "period", searchindex.WarningIncomplete},
		{"Timing with an unreadable event", `{"resourceType":"ServiceRequest","status":"active","intent":"order","subject":{"reference":"Patient/1"},"occurrenceTiming":{"event":["2020-01-15","bad"]}}`, "occurrence", searchindex.WarningIncomplete},
		{"quantity without value", `{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueQuantity":{"unit":"mg"}}`, "value-quantity", searchindex.WarningNoValue},
		{"Range without a bound that has a value", `{"resourceType":"Condition","subject":{"reference":"Patient/1"},"onsetRange":{"low":{"unit":"a"}}}`, "onset-age", searchindex.WarningNoValue},
		{"Range with bounds of different units", `{"resourceType":"Condition","subject":{"reference":"Patient/1"},"onsetRange":{"low":{"value":1,"unit":"a","system":"http://unitsofmeasure.org","code":"a"},"high":{"value":2,"unit":"mo","system":"http://unitsofmeasure.org","code":"mo"}}}`, "onset-age", searchindex.WarningNote},
		{"SampledData with only codes", `{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueSampledData":{"origin":{"value":0,"unit":"mV","system":"http://unitsofmeasure.org","code":"mV"},"period":1,"dimensions":1,"data":"E U L"}}`, "value-quantity", searchindex.WarningNoValue},
		{"SampledData that is not decimal", `{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueSampledData":{"origin":{"value":0,"unit":"mV","system":"http://unitsofmeasure.org","code":"mV"},"period":1,"dimensions":1,"data":"1 zz"}}`, "value-quantity", searchindex.WarningIncomplete},
		{"conditional reference is kept and noted", `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":{"reference":"Patient?identifier=s|v"}}`, "subject", searchindex.WarningNote},
		{"element that is present and empty", `{"resourceType":"Patient","identifier":[{"assigner":{"reference":"Organization/o2"}}]}`, "identifier", searchindex.WarningNoValue},
	}
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		for _, c := range cases {
			// R5 define codeMap en SampledData: un código no es un valor.
			if v.name == "R5" && c.name == "SampledData that is not decimal" {
				continue
			}
			r := extract(t, e, c.resource)
			var got []searchindex.WarningKind
			for _, w := range r.Warnings {
				if w.Param == c.param {
					got = append(got, w.Kind)
				}
			}
			ok := len(got) > 0
			for _, k := range got {
				if k != c.want {
					ok = false
				}
			}
			if !ok {
				t.Errorf("%s: kinds %v, want only %q (%+v)", c.name, got, c.want, r.Warnings)
			}
		}
	})
}
