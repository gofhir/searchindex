package query_test

import (
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// TestModifierMatrix (plan 010, criterio 1): cada fila de la ADR-010, en cada
// versión, hace lo que dice su estado. wantRows se escribió desde las tablas de
// la especificación, no desde la tabla del código: una fila que falta o que
// sobra en el código hace fallar el test.
//
// R4 y R4B: R4 search.html §3.1.1.4.4 y las secciones por tipo §3.1.1.4.8 a
// §3.1.1.4.14. R5: §3.2.1.5.5, tabla y subsecciones .1 a .16.
var wantRows = []string{
	// missing, en todos los tipos menos composite (R4 §3.1.1.4.4; R5 §3.2.1.5.5.9).
	"R4 missing number in", "R4 missing date in", "R4 missing string in", "R4 missing token in", "R4 missing reference in", "R4 missing quantity in", "R4 missing uri in",
	"R5 missing number in", "R5 missing date in", "R5 missing string in", "R5 missing token in", "R5 missing reference in", "R5 missing quantity in", "R5 missing uri in",
	// string
	"R4 exact string in", "R4 contains string in", "R4 text string error",
	"R5 exact string in", "R5 contains string in", "R5 text string error",
	// token
	"R4 text token in", "R4 not token in", "R4 of-type token in", "R4 in token terminology", "R4 not-in token terminology", "R4 above token terminology", "R4 below token terminology",
	"R5 text token in", "R5 not token in", "R5 of-type token in", "R5 in token terminology", "R5 not-in token terminology", "R5 above token terminology", "R5 below token terminology",
	"R5 code-text token in", "R5 text-advanced token error",
	// reference
	"R4 identifier reference in", "R4 above reference in", "R4 below reference in",
	"R5 identifier reference in", "R5 above reference in", "R5 below reference in",
	"R5 text reference in", "R5 code-text reference in", "R5 text-advanced reference error", "R5 not-in reference error",
	// uri
	"R4 above uri in", "R4 below uri in", "R5 above uri in", "R5 below uri in", "R5 contains uri in",
}

func TestModifierMatrixIsComplete(t *testing.T) {
	var got []string
	for _, r := range query.Rows() {
		got = append(got, fmt.Sprintf("%s %s %s %s", r.Family, r.Modifier, r.ParamType, r.State))
		if r.Section == "" {
			t.Errorf("row %v has no section", r)
		}
	}
	sort.Strings(got)
	want := append([]string(nil), wantRows...)
	sort.Strings(want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the table differs from the specification.\n only in code: %v\n only in spec: %v", minus(got, want), minus(want, got))
	}
	// Los TU de R5 (§3.2.1.5.5): code-text, text-advanced, not-in, uri :contains y :text de reference.
	tu := map[string]bool{}
	for _, r := range query.Rows() {
		if r.TU {
			tu[r.Family+" "+r.Modifier+" "+r.ParamType] = true
		}
	}
	for _, k := range []string{"R5 code-text token", "R5 code-text reference", "R5 text-advanced token", "R5 not-in token", "R5 contains uri", "R5 text reference"} {
		if !tu[k] {
			t.Errorf("%s is not marked TU", k)
		}
	}
	for k := range tu {
		if k[:2] == "R4" {
			t.Errorf("%s: R4 has no TU rows", k)
		}
	}
}

func minus(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	var out []string
	for _, x := range a {
		if !in[x] {
			out = append(out, x)
		}
	}
	return out
}

// sample es un parámetro real de cada tipo y un valor válido para cada
// modificador.
var sample = map[string]struct{ rt, code string }{
	"number": {"RiskAssessment", "probability"}, "date": {"Patient", "birthdate"}, "string": {"Patient", "family"},
	"token": {"Observation", "code"}, "reference": {"Observation", "subject"}, "quantity": {"Observation", "value-quantity"},
	"uri": {"ValueSet", "url"},
}

var valueFor = map[string]string{
	"missing": "true", "exact": "x", "contains": "x", "text": "x", "code-text": "x", "text-advanced": "x", "not": "a|b",
	"in": "http://example.org/ValueSet/v", "not-in": "http://example.org/ValueSet/v", "above": "a|b", "below": "a|b",
	"of-type": "s|c|v", "identifier": "s|v",
}

func TestModifierMatrix(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, r := range query.Rows() {
			if r.Family != v.family {
				continue
			}
			s := sample[r.ParamType]
			val := valueFor[r.Modifier]
			switch {
			case r.ParamType == "uri" && (r.Modifier == "above" || r.Modifier == "below"):
				val = "http://example.org/x"
			case r.ParamType == "reference" && r.Modifier == "below":
				val = "http://example.org/Questionnaire/q"
			case r.ParamType == "reference" && r.Modifier == "above":
				// La jerarquía es del tipo destino (plan 011b, D7): Procedure.location
				// apunta a un tipo con jerarquía en las tres versiones.
				s, val = struct{ rt, code string }{"Procedure", "location"}, "123"
			}
			_, err := parse(t, defs, s.rt, s.code+":"+r.Modifier, val)
			switch r.State {
			case "in", "terminology":
				// En los dos casos Parse acepta: la terminología es de Match.
				if err != nil {
					t.Errorf("%s %s %s: %v", r.Family, r.Modifier, r.ParamType, err)
				}
				if r.Modifier == "above" && r.ParamType == "reference" {
					continue // la jerarquía la prueban TestSpecHierarchy*
				}
				matchRow(t, envFor(t, v, defs), r)
			case "error":
				if !errors.Is(err, query.ErrUnsupportedModifier) {
					t.Errorf("%s %s %s: %v, want ErrUnsupportedModifier", r.Family, r.Modifier, r.ParamType, err)
				}
			}
		}
		// Lo que no está en la tabla es ErrInvalidModifier: el universo de
		// modificadores contra todos los tipos de la versión.
		listed := map[string]bool{}
		for _, r := range query.Rows() {
			if r.Family == v.family {
				listed[r.Modifier+" "+r.ParamType] = true
			}
		}
		for mod := range valueFor {
			for typ, s := range sample {
				if listed[mod+" "+typ] {
					continue
				}
				if _, err := parse(t, defs, s.rt, s.code+":"+mod, valueFor[mod]); !errors.Is(err, query.ErrInvalidModifier) {
					t.Errorf("%s :%s on %s: %v, want ErrInvalidModifier", v.name, mod, typ, err)
				}
			}
		}
	})
}

func TestControlParametersAreNotFilters(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for code := range query.ControlParameters {
			val := "x"
			switch code {
			case "_contained":
				val = "both"
			case "_containedType":
				val = "contained"
			case "_sort":
				val = "family"
			}
			q, err := parse(t, defs, "Patient", code, val)
			if code == "_include" || code == "_revinclude" {
				// Tienen su propio campo (plan 011b, D1): una directiva mal escrita es un error.
				if !errors.Is(err, query.ErrInvalidValue) {
					t.Errorf("%s=x: %v, want ErrInvalidValue", code, err)
				}
				continue
			}
			if err != nil || len(q.Filters) != 0 || len(q.Unknown) != 0 || controlCount(q) != 1 {
				t.Errorf("%s: %v, %+v: a control parameter is neither a filter nor an error (011b, D8)", code, err, q)
			}
		}
	})
}

// R5 search.html «Modifying Search Results»: _graph, _maxresults y _score son
// parámetros de control (como _count).
func TestControlParametersR5Results(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if v.family != "R5" {
			return
		}
		for _, code := range []string{"_graph", "_maxresults", "_score"} {
			q, err := parse(t, defs, "Patient", code, "x")
			if err != nil || len(q.Control) != 1 || q.Control[0].Key != code {
				t.Errorf("%s: %v, %+v", code, err, q.Control)
			}
		}
	})
}

// R4 search.html §3.1.1.4 «Parameters for all resources»: _type y _list no
// tienen SearchParameter en R4, y sin definición dan ErrUnsupportedParameter,
// no Unknown. En R4B _type es un token del catálogo: se sigue el catálogo.
func TestAllResourceParametersWithoutDefinition(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		switch v.name {
		case "R4":
			for _, code := range []string{"_type", "_list", "_text", "_content", "_query", "_filter"} {
				if _, err := parse(t, defs, "Patient", code, "x"); !errors.Is(err, query.ErrUnsupportedParameter) {
					t.Errorf("%s: %v", code, err)
				}
			}
		case "R4B", "R5":
			// Un conflicto sin resolver gana al respaldo de «sin definición» (D4).
			if _, err := parse(t, defs, "Patient", "_filter", "name eq Smith"); !errors.Is(err, query.ErrAmbiguous) {
				t.Errorf("_filter: want ErrAmbiguous, got %v", err)
			}
		}
		if v.name == "R4B" {
			q, _ := parse(t, defs, "Patient", "_type", "Observation")
			if len(q.Unknown) != 0 {
				t.Errorf("_type fell to Unknown in R4B: %+v", q.Unknown)
			}
		}
	})
}
