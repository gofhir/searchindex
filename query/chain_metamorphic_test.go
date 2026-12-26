package query_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
)

// Metamórficos de la 011a (plan criterio 3): relaciones entre consultas que
// valen sin saber el resultado de ninguna.
//
//   - `?a&b ⊆ ?a`;
//   - `ref.p=v` sin tipo es la unión de `ref:T.p=v` sobre cada destino T que
//     define p (D-3.3);
//   - reordenar los parámetros no cambia nada;
//   - partir un OR en dos consultas y unir los resultados, salvo con :not, cuya
//     lectura con OR cambia por versión (D7 del 010).

// metaWorld es un servidor chico con pacientes, un Location y observaciones con
// sujetos de varios tipos, referencias que faltan y un enlace.
func metaWorld(t testing.TB, e *env) (*world, []struct{ id, js string }) {
	w := newWorld(t, e)
	people := map[string]string{
		"p1": `"name":[{"family":"Peter"}],"gender":"male","birthDate":"2000-01-01","address":[{"state":"CA"}]`,
		"p2": `"name":[{"family":"Paul"}],"gender":"female","birthDate":"1990-06-15"`,
		"p3": `"name":[{"family":"Pat"}],"gender":"other"`,
	}
	for id, body := range people {
		w.add(t, "Patient", id, "", res("Patient", id, body))
	}
	w.add(t, "Location", "l1", "", res("Location", "l1", `"name":"Peter's clinic","address":{"state":"CA"}`))
	w.add(t, "Group", "g1", "", res("Group", "g1", `"type":"person","actual":true,"member":[{"entity":{"reference":"Patient/p1"}}]`))
	var obs []struct{ id, js string }
	subjects := []string{"Patient/p1", "Patient/p2", "Patient/p3", "Location/l1", "Group/g1", "Patient/nobody", "http://other.example/Patient/p1", ""}
	for i, s := range subjects {
		id := fmt.Sprintf("o%d", i)
		body := `"status":"final","code":{"coding":[{"system":"http://loinc.org","code":"c` + fmt.Sprint(i%3) + `"}]}`
		if s != "" {
			body += `,"subject":{"reference":"` + s + `"}`
		}
		if i%2 == 0 {
			body += `,"performer":[{"reference":"Patient/p2"}]`
		}
		js := res("Observation", id, body)
		w.add(t, "Observation", id, "", js)
		obs = append(obs, struct{ id, js string }{id, js})
	}
	return w, obs
}

// chainQueries son las consultas del mundo: una cadena sobre cada tipo de
// último eslabón, con modificadores, :missing, OR, y un _has.
var chainQueries = [][]string{
	{"subject.name", "peter"}, {"subject.name", "pau,pat"}, {"subject:Patient.name", "pa"}, {"subject:Location.name", "peter"},
	{"subject.birthdate", "ge1995-01-01"}, {"subject:Patient.birthdate:missing", "true"}, {"subject:Patient.birthdate:missing", "false"},
	{"subject:Patient.gender:not", "male"}, {"subject:Patient.gender", "male,female"}, {"subject.address-state", "CA"},
	{"performer:Patient.name", "paul"}, {"performer.name", "paul"}, {"subject:Patient.address-state:missing", "true"},
	{"code", "c1"}, {"code", "c0,c2"}, {"status", "final"},
}

func runQuery(t testing.TB, w *world, id, js string, kv []string) (bool, error) {
	return w.match(t, "Observation", id, js, nil, nil, kv...)
}

func TestChainMetamorphicSubset(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, obs := metaWorld(t, envFor(t, v, defs))
		checked := 0
		for _, o := range obs {
			for _, a := range chainQueries {
				for _, b := range chainQueries {
					both, errBoth := runQuery(t, w, o.id, o.js, slices.Concat(a, b))
					onlyA, errA := runQuery(t, w, o.id, o.js, a)
					if errBoth != nil || errA != nil {
						t.Fatalf("%s %v %v: %v %v", o.id, a, b, errBoth, errA)
					}
					checked++
					if both && !onlyA {
						t.Errorf("%s: %v & %v matches but %v alone does not", o.id, a, b, a)
					}
				}
			}
		}
		if checked < 1000 {
			t.Errorf("only %d cases", checked)
		}
	})
}

// D-3.3: sin tipo es la unión de los tipos que definen el código.
func TestChainMetamorphicUntypedIsUnionOfTyped(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, obs := metaWorld(t, envFor(t, v, defs))
		subject, _ := lookupParam(defs, "Observation", "subject")
		checked := 0
		for _, tail := range [][]string{{"name", "peter"}, {"name", "pa"}, {"address-state", "CA"}, {"birthdate", "ge1995-01-01"}, {"name:exact", "Peter"}, {"gender", "male"}} {
			// Los tipos destino que definen el código, leídos de las definiciones.
			var typed []string
			for _, target := range subject.Targets {
				code, _, _ := strings.Cut(tail[0], ":")
				if _, ok := lookupParam(defs, target, code); ok {
					typed = append(typed, target)
				}
			}
			if len(typed) == 0 {
				continue
			}
			for _, o := range obs {
				untyped, err := runQuery(t, w, o.id, o.js, []string{"subject." + tail[0], tail[1]})
				if err != nil {
					t.Fatalf("%s untyped %v: %v", o.id, tail, err)
				}
				union := false
				for _, target := range typed {
					ok, err := runQuery(t, w, o.id, o.js, []string{"subject:" + target + "." + tail[0], tail[1]})
					if err != nil {
						t.Fatalf("%s typed %s %v: %v", o.id, target, tail, err)
					}
					union = union || ok
				}
				checked++
				if untyped != union {
					t.Errorf("%s subject.%s=%s: untyped %v, union of %v = %v", o.id, tail[0], tail[1], untyped, typed, union)
				}
			}
		}
		if checked < 30 {
			t.Errorf("only %d cases", checked)
		}
	})
}

func TestChainMetamorphicOrderAndOR(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, obs := metaWorld(t, envFor(t, v, defs))
		checked := 0
		for _, o := range obs {
			for i, a := range chainQueries {
				b := chainQueries[(i+5)%len(chainQueries)]
				ab, err1 := runQuery(t, w, o.id, o.js, slices.Concat(a, b))
				ba, err2 := runQuery(t, w, o.id, o.js, slices.Concat(b, a))
				if err1 != nil || err2 != nil || ab != ba {
					t.Errorf("%s: %v & %v is %v/%v, reversed %v/%v", o.id, a, b, ab, err1, ba, err2)
				}
				checked++
			}
			// Partir un OR en dos y unir (los :not no: la lectura con OR cambia por versión).
			for _, q := range [][3]string{{"subject.name", "peter", "pau"}, {"subject:Patient.gender", "male", "female"}, {"subject.address-state", "CA", "MN"}, {"code", "c0", "c1"}} {
				whole, err := runQuery(t, w, o.id, o.js, []string{q[0], q[1] + "," + q[2]})
				one, err1 := runQuery(t, w, o.id, o.js, []string{q[0], q[1]})
				two, err2 := runQuery(t, w, o.id, o.js, []string{q[0], q[2]})
				if err != nil || err1 != nil || err2 != nil || whole != (one || two) {
					t.Errorf("%s %s=%s,%s: %v, split %v|%v", o.id, q[0], q[1], q[2], whole, one, two)
				}
				checked++
			}
		}
		if checked < 100 {
			t.Errorf("only %d cases", checked)
		}
	})
}

// Los mismos para _has: reordenar y partir el OR de lo que sigue.
func TestChainMetamorphicHas(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, _ := metaWorld(t, envFor(t, v, defs))
		checked := 0
		for _, id := range []string{"p1", "p2", "p3", "none"} {
			js := res("Patient", id, "")
			run := func(kv ...string) bool {
				ok, err := w.match(t, "Patient", id, js, nil, nil, kv...)
				if err != nil {
					t.Fatalf("%s %v: %v", id, kv, err)
				}
				return ok
			}
			a := []string{"_has:Observation:subject:code", "c0"}
			b := []string{"_has:Observation:performer:code", "c0"}
			if run(slices.Concat(a, b)...) != run(slices.Concat(b, a)...) {
				t.Errorf("%s: _has order", id)
			}
			if run(slices.Concat(a, b)...) && !run(a...) {
				t.Errorf("%s: the AND is not a subset", id)
			}
			if run("_has:Observation:subject:code", "c0,c1") != (run("_has:Observation:subject:code", "c0") || run("_has:Observation:subject:code", "c1")) {
				t.Errorf("%s: _has OR split", id)
			}
			checked += 3
		}
		if checked == 0 {
			t.Fatal("no cases")
		}
	})
}
