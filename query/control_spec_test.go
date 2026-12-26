package query_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Los parámetros de control (plan 011b, D8; ADR-013). R4 §3.1.1.5 y R5 §3.2.1.7:
// «Modifying Search Results» (_count, _summary, _elements, _total…), formato y
// _contained. Los de presentación no cambian qué recursos casan: Parse los
// entrega sin interpretar. _contained y _containedType sí cambian qué se busca
// (R4 §3.1.1.5.5: «false (default) … true … both»; «container (default) …
// contained»): su valor se valida.

func TestSpecControlPresentationParametersAreDelivered(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		in := []query.Param{
			{Key: "_count", Value: "20"}, {Key: "family", Value: "Smith"}, {Key: "_summary", Value: "true"},
			{Key: "_elements", Value: "name,gender"}, {Key: "_total", Value: "accurate"}, {Key: "_format", Value: "json"},
			{Key: "_pretty", Value: "true"}, {Key: "_count", Value: "5"}, {Key: "_maxresults", Value: "100"},
			{Key: "_graph", Value: "g"}, {Key: "_score", Value: "x"}, {Key: "_summary:text", Value: "weird"},
		}
		q, err := query.Parse(defs, nil, "Patient", in)
		if err != nil {
			t.Fatal(err)
		}
		if len(q.Filters) != 1 || q.Filters[0].Code != "family" || len(q.Unknown) != 0 || len(q.Errors) != 0 {
			t.Errorf("only family filters: %+v", q)
		}
		var want []query.Param
		for _, p := range in {
			if p.Key != "family" {
				want = append(want, p)
			}
		}
		// Tal como llegaron, en su orden y sin interpretar (el valor de _elements sigue con su coma).
		if !reflect.DeepEqual(q.Control, want) {
			t.Errorf("Control:\n got %v\nwant %v", q.Control, want)
		}
		if q.Contained != "" || q.ContainedType != "" {
			t.Errorf("contained fields set: %q %q", q.Contained, q.ContainedType)
		}
	})
}

// Un parámetro de control no cambia qué casa: el mismo recurso, con y sin ellos.
func TestSpecControlDoesNotChangeWhatMatches(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		js := `{"resourceType":"Patient","name":[{"family":"Smith"}]}`
		for _, c := range []struct {
			key, value string
		}{{"_count", "1"}, {"_summary", "count"}, {"_elements", "name"}, {"_total", "none"}, {"_format", "xml"}, {"_pretty", "true"}} {
			e.want(t, c.key+" with a match", true, "Patient", js, "family", "Smith", c.key, c.value)
			e.want(t, c.key+" without a match", false, "Patient", js, "family", "Jones", c.key, c.value)
		}
	})
}

// R4 §3.1.1.5.5, R5 §3.2.1.7.8.4: _contained es false, true o both; _containedType,
// container o contained. Cualquier otro valor es un error del parámetro.
func TestSpecContainedParameters(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			key, value string
			mode       query.ContainedMode
			kind       query.ContainedKind
		}{
			{"_contained", "false", query.ContainedFalse, ""}, {"_contained", "true", query.ContainedTrue, ""}, {"_contained", "both", query.ContainedBoth, ""},
			{"_containedType", "container", "", query.ContainedKindContainer}, {"_containedType", "contained", "", query.ContainedKindContained},
		} {
			q, err := parse(t, defs, "Patient", c.key, c.value)
			if err != nil || q.Contained != c.mode || q.ContainedType != c.kind || len(q.Filters) != 0 || len(q.Control) != 0 {
				t.Errorf("%s=%s: %v %q %q", c.key, c.value, err, q.Contained, q.ContainedType)
			}
		}
		// Las dos juntas, con un filtro.
		q, err := parse(t, defs, "Patient", "_contained", "both", "family", "Smith", "_containedType", "contained")
		if err != nil || q.Contained != query.ContainedBoth || q.ContainedType != query.ContainedKindContained || len(q.Filters) != 1 {
			t.Errorf("both: %v %+v", err, q)
		}
		// Sin pedirlo, vacíos: el valor por defecto es false y container.
		q, err = parse(t, defs, "Patient", "family", "Smith")
		if err != nil || q.Contained != "" || q.ContainedType != "" {
			t.Errorf("default: %v %q %q", err, q.Contained, q.ContainedType)
		}
		for _, c := range []struct{ key, value string }{
			{"_contained", ""}, {"_contained", "TRUE"}, {"_contained", "True"}, {"_contained", "yes"}, {"_contained", "1"},
			{"_contained", "true,both"}, {"_contained", "contained"}, {"_contained", " true"}, {"_contained", "both "},
			{"_containedType", ""}, {"_containedType", "Container"}, {"_containedType", "both"}, {"_containedType", "true"},
			{"_containedType", "container,contained"}, {"_containedType", "false"},
		} {
			q, err := parse(t, defs, "Patient", c.key, c.value)
			if !errors.Is(err, query.ErrInvalidValue) || q.Contained != "" || q.ContainedType != "" || len(q.Errors) != 1 {
				t.Errorf("%s=%q: %v, want ErrInvalidValue", c.key, c.value, err)
			}
		}
		// Un modificador no existe en un parámetro de control.
		for _, key := range []string{"_contained:exact", "_contained:missing", "_containedType:not", "_contained:"} {
			if _, err := parse(t, defs, "Patient", key, "true"); !errors.Is(err, query.ErrInvalidModifier) {
				t.Errorf("%s: %v, want ErrInvalidModifier", key, err)
			}
		}
		// Repetido, no hay cuál tomar: la especificación da un solo valor.
		q, err = parse(t, defs, "Patient", "_contained", "true", "_contained", "both")
		if !errors.Is(err, query.ErrInvalidValue) || q.Contained != query.ContainedTrue || len(q.Errors) != 1 || q.Errors[0].Pos != 1 {
			t.Errorf("repeated _contained: %v %q %+v", err, q.Contained, q.Errors)
		}
		q, err = parse(t, defs, "Patient", "_containedType", "container", "_containedType", "contained")
		if !errors.Is(err, query.ErrInvalidValue) || q.ContainedType != query.ContainedKindContainer || len(q.Errors) != 1 {
			t.Errorf("repeated _containedType: %v %q", err, q.ContainedType)
		}
		// Un valor inválido no impide leer el resto.
		q, err = parse(t, defs, "Patient", "_contained", "x", "family", "Smith", "_count", "3")
		if err == nil || len(q.Filters) != 1 || len(q.Control) != 1 || len(q.Errors) != 1 {
			t.Errorf("rest of the query: %v %+v", err, q)
		}
	})
}

// Una consulta con errores no se puede juzgar, con parámetros de control o sin ellos.
func TestSpecControlWithErrorsIsNotMatchable(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q, _ := parse(t, defs, "Patient", "_contained", "bogus")
		if _, err := query.Match(e.extract(t, "Patient", `{"resourceType":"Patient"}`), q); !errors.Is(err, query.ErrInvalidQuery) {
			t.Errorf("%v", err)
		}
	})
}

// Dentro de una cadena, de un _has o de la fila de un compartimento un
// parámetro de control no filtra al destino: ErrInvalidValue, también
// _include y _revinclude (que en la entrada tienen su campo, plan 011b, D1).
func TestSpecControlInsideChainsAndDeferred(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, key := range []string{"subject:Patient._count", "subject:Patient._contained", "_has:Observation:patient:_summary", "subject:Patient._containedType"} {
			rt := "Observation"
			if key[0] == '_' {
				rt = "Patient"
			}
			if _, err := parse(t, defs, rt, key, "true"); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("%s: %v, want ErrInvalidValue", key, err)
			}
		}
		for _, key := range []string{"_include", "_revinclude", "_include:iterate", "_has:Observation:patient:_include"} {
			rt := "Observation"
			if key[0] == '_' && key[:4] == "_has" {
				rt = "Patient"
			}
			if _, err := parse(t, defs, rt, key, "x"); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("%s: %v, want ErrInvalidValue", key, err)
			}
		}
		// _sort ya no es de la fase C (fase B): dentro de una cadena o un _has no filtra al destino.
		if _, err := parse(t, defs, "Observation", "subject:Patient._sort", "x"); !errors.Is(err, query.ErrInvalidValue) {
			t.Errorf("subject:Patient._sort: %v, want ErrInvalidValue", err)
		}
	})
}
