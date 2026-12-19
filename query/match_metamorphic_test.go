package query_test

import (
	"fmt"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Metamórficos de Match (plan 010, criterio 5), sobre un corpus de recursos
// escritos a mano y consultas de todos los tipos. No dependen del valor
// esperado de un caso: relacionan los resultados de varias consultas entre sí.

var metaPatients = []string{
	patient(`"gender":"male","birthDate":"2015-08-12","name":[{"family":"Smith","given":["Eve"]}],"identifier":[{"system":"http://a","value":"1"}]`),
	patient(`"gender":"female","birthDate":"2016-02-03","name":[{"family":"Perez","given":["Evelyn"]}],"identifier":[{"system":"http://b","value":"2"}]`),
	patient(`"gender":"other","birthDate":"2020-05","name":[{"family":"Jones"}]`),
	patient(`"active":true`),
	patient(`"gender":"male","birthDate":"2013-01-14","managingOrganization":{"reference":"Organization/9"}`),
}

// Cada elemento es el conjunto de parámetros de una consulta.
var metaQueries = [][]string{
	{"gender", "male"}, {"gender", "female"}, {"gender", "male,female"}, {"gender:not", "male"}, {"gender:missing", "true"}, {"gender:missing", "false"},
	{"birthdate", "2015"}, {"birthdate", "ge2015-08-12"}, {"birthdate", "lt2016"}, {"birthdate", "sa2015-08-12"}, {"birthdate", "eb2020"}, {"birthdate", "ap2015-08-12"},
	{"birthdate", "ne2015-08-12"}, {"birthdate:missing", "true"}, {"family", "smith"}, {"family:exact", "Smith"}, {"family:contains", "ones"}, {"given", "eve"},
	{"identifier", "http://a|1"}, {"identifier", "1"}, {"identifier", "|1"}, {"identifier", "http://b|"}, {"organization", "Organization/9"}, {"organization", "9"}, {"organization:Organization", "9"},
}

func metaMatch(t *testing.T, e *env, rt, res string, kv []string, opts ...query.ParseOption) (bool, error) {
	t.Helper()
	return e.matchWith(t, e.extract(t, rt, res), rt, opts, nil, kv...)
}

// R4 §3.1.1.4 y R5 §3.2.1.5: «repeat the parameter» es AND y la coma es OR.
func TestMatchMetamorphicAND(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, res := range metaPatients {
			for i, q := range metaQueries {
				base, err := metaMatch(t, e, "Patient", res, q)
				if err != nil {
					t.Fatal(err)
				}
				for j, f := range metaQueries {
					both, err := metaMatch(t, e, "Patient", res, append(append([]string(nil), q...), f...))
					if err != nil {
						t.Fatal(err)
					}
					if both && !base {
						t.Errorf("q AND f is not a subset of q: %v AND %v on %.60s", q, f, res)
					}
					// El orden de los parámetros no cambia el resultado.
					swapped, err := metaMatch(t, e, "Patient", res, append(append([]string(nil), f...), q...))
					if err != nil || swapped != both {
						t.Errorf("order of %v and %v (%d,%d): %v, %v vs %v", q, f, i, j, swapped, err, both)
					}
				}
			}
		}
	})
}

// El OR partido en dos consultas y unido da lo mismo, salvo :not (D7: R4 niega el conjunto).
func TestMatchMetamorphicOR(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		type pair struct{ key, a, b string }
		pairs := []pair{
			{"gender", "male", "female"}, {"gender", "other", "unknown"}, {"birthdate", "2015", "2016"}, {"birthdate", "lt2014", "gt2016-02-03"},
			{"birthdate", "ap2015-08-12", "sa2020"}, {"family", "smith", "perez"}, {"family:contains", "ones", "mi"}, {"identifier", "http://a|1", "http://b|2"},
			{"organization", "9", "Organization/10"}, {"family:exact", "Smith", "smith"},
		}
		for _, res := range metaPatients {
			for _, p := range pairs {
				or, err := metaMatch(t, e, "Patient", res, []string{p.key, p.a + "," + p.b})
				if err != nil {
					t.Fatal(err)
				}
				a, _ := metaMatch(t, e, "Patient", res, []string{p.key, p.a})
				b, _ := metaMatch(t, e, "Patient", res, []string{p.key, p.b})
				if or != (a || b) {
					t.Errorf("%s=%s,%s on %.60s: %v, but the parts give %v and %v", p.key, p.a, p.b, res, or, a, b)
				}
			}
			// :not con OR: R4 es «ninguno» (la negación del OR positivo) y R5 la unión de las negaciones.
			or, _ := metaMatch(t, e, "Patient", res, []string{"gender:not", "male,female"})
			pos, _ := metaMatch(t, e, "Patient", res, []string{"gender", "male,female"})
			na, _ := metaMatch(t, e, "Patient", res, []string{"gender:not", "male"})
			nb, _ := metaMatch(t, e, "Patient", res, []string{"gender:not", "female"})
			if v.family == "R4" && or != !pos {
				t.Errorf("R4 :not with an OR is the complement of the OR: %v vs %v on %.60s", or, pos, res)
			}
			if v.family == "R5" && or != (na || nb) {
				t.Errorf("R5 :not with an OR is the union of the negations: %v vs %v, %v on %.60s", or, na, nb, res)
			}
		}
	})
}

// :not=v es el complemento de =v cuando el parámetro tiene a lo más una entrada y ninguna advertencia (R4
// §3.1.1.4.10: «Reverse the code matching»).
func TestMatchMetamorphicNot(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, res := range metaPatients {
			r := e.extract(t, "Patient", res)
			if len(r.Index.Tokens["gender"]) > 1 || len(r.Warnings) > 0 {
				continue
			}
			for _, val := range []string{"male", "female", "other", "unknown"} {
				pos, _ := e.matchWith(t, r, "Patient", nil, nil, "gender", val)
				neg, _ := e.matchWith(t, r, "Patient", nil, nil, "gender:not", val)
				if pos == neg {
					t.Errorf("gender=%s and gender:not=%s agree (%v) on %.60s", val, val, pos, res)
				}
			}
		}
	})
}

// :missing=true es el complemento de :missing=false cuando no hay advertencias incomplete.
func TestMatchMetamorphicMissing(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, res := range metaPatients {
			r := e.extract(t, "Patient", res)
			for _, code := range []string{"gender", "birthdate", "family", "identifier", "organization"} {
				a, errA := e.matchWith(t, r, "Patient", nil, nil, code+":missing", "true")
				b, errB := e.matchWith(t, r, "Patient", nil, nil, code+":missing", "false")
				if errA != nil || errB != nil || a == b {
					t.Errorf("%s:missing true=%v false=%v (%v, %v) on %.60s", code, a, b, errA, errB, res)
				}
			}
		}
	})
}

// R4 y R4B comparten el texto de la especificación: la misma consulta sobre el mismo recurso da lo mismo.
func TestMatchMetamorphicR4AndR4BAgree(t *testing.T) {
	var r4e, r4be *env
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		switch v.name {
		case "R4":
			r4e = envFor(t, v, defs)
		case "R4B":
			r4be = envFor(t, v, defs)
		}
	})
	if r4e == nil || r4be == nil {
		t.Fatal("missing environments")
	}
	for _, res := range metaPatients {
		for _, q := range metaQueries {
			a, errA := metaMatch(t, r4e, "Patient", res, q)
			b, errB := metaMatch(t, r4be, "Patient", res, q)
			if a != b || fmt.Sprint(errA) != fmt.Sprint(errB) {
				t.Errorf("%v on %.60s: R4 %v, %v; R4B %v, %v", q, res, a, errA, b, errB)
			}
		}
	}
}
