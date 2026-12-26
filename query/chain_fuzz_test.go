package query_test

import (
	"errors"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// checkFilterShape: un filtro tiene exactamente una de las formas (Values o
// Missing, Chain o Has), y las de adentro también (plan 011a, D1).
func checkFilterShape(t *testing.T, f query.Filter) {
	t.Helper()
	forms := 0
	if f.Chain != nil {
		forms++
		if len(f.Chain.Targets) == 0 {
			t.Fatalf("a chain without targets: %+v", f)
		}
		for _, c := range f.Chain.Targets {
			checkFilterShape(t, c.Next)
		}
	}
	if f.Has != nil {
		forms++
		checkFilterShape(t, f.Has.Next)
	}
	if f.Missing != nil || len(f.Values) > 0 {
		forms++
	}
	if forms != 1 {
		t.Fatalf("a filter with %d forms: %+v", forms, f)
	}
}

// FuzzParseChains (plan 011a, criterio 5): la gramática recursiva de cadenas y
// _has. Ninguna entrada produce un pánico, cada clave termina en un solo lugar
// y todo filtro tiene una sola forma.
func FuzzParseChains(f *testing.F) {
	sets := map[string]searchindex.Definitions{}
	for name, load := range map[string]func() (*definitions.Set, error){"R4": definitions.R4, "R4B": definitions.R4B, "R5": definitions.R5} {
		d, err := load()
		if err != nil {
			f.Fatal(err)
		}
		sets[name] = d
	}
	for _, s := range [][3]string{
		{"subject:Patient.name", "x", "Observation"}, {"subject.name", "x", "Observation"}, {"general-practitioner.name", "x", "Patient"},
		{"subject:Patient.general-practitioner:Organization.name", "x", "Observation"}, {"subject._has:Group:member:_id", "102", "Observation"},
		{"_has:Observation:patient:code", "1234-5", "Patient"}, {"_has:Observation:patient:_has:AuditEvent:entity:agent", "x", "Patient"},
		{"subject:Patient.gender:not", "male", "Observation"}, {"subject:Patient.birthdate:missing", "true", "Observation"},
		{"_has::::", "x", "Patient"}, {"..", "x", "Patient"}, {"a.b.c.d.e", "x", "Patient"}, {"_has:Observation:patient:subject.name", "x", "Patient"},
		{"patient._has:Group:member:_id", "1", "Encounter"}, {"_has", "x", "Patient"}, {"subject:.name", "x", "Observation"},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, key, value, rt string) {
		for name, defs := range sets {
			params := []query.Param{{Key: key, Value: value}, {Key: "subject." + key, Value: value}, {Key: "_has:Observation:patient:" + key, Value: value}}
			q, err := query.Parse(defs, nil, rt, params, query.Location(time.UTC), query.Now(time.Unix(0, 0)))
			seen := map[int]int{}
			for _, x := range q.Filters {
				seen[x.Pos]++
				checkFilterShape(t, x)
			}
			for _, x := range q.Unknown {
				seen[x.Pos]++
			}
			for _, x := range q.Errors {
				seen[x.Pos]++
			}
			if len(seen)+controlCount(q) != len(params) {
				t.Fatalf("%s: %d of %d keys accounted for", name, len(seen), len(params))
			}
			for pos, n := range seen {
				if n != 1 {
					t.Fatalf("%s: key %d in %d places", name, pos, n)
				}
			}
			if (err == nil) != (len(q.Errors) == 0) {
				t.Fatalf("%s: err %v with %d key errors", name, err, len(q.Errors))
			}
		}
	})
}

// FuzzMatchChains (plan 011a, criterio 5): Match con un MemoryResources chico.
// Nunca un pánico, y un error envuelve uno de los tipados.
func FuzzMatchChains(f *testing.F) {
	for _, s := range [][3]string{
		{"subject:Patient.name", "peter", "0"}, {"subject.name", "pa", "0"}, {"subject:Patient.gender:not", "male", "1"},
		{"subject:Patient.birthdate:missing", "true", "0"}, {"_has:Observation:subject:code", "c0", "2"}, {"medication.ingredient-code", "abc", "3"},
		{"subject._has:Group:member:_id", "g1", "0"}, {"_has:Observation:subject:_has:AuditEvent:entity:agent", "Practitioner/me", "2"},
		{"performer.name", "x,y", "1"}, {"subject.address-state", "CA", "0"},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, key, value, which string) {
		for _, v := range vers {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := envFor(t, v, defs)
			w, obs := metaWorld(t, e)
			type input struct{ rt, id, js string }
			inputs := []input{
				{"Observation", obs[0].id, obs[0].js}, {"Observation", obs[3].id, obs[3].js}, {"Patient", "p1", res("Patient", "p1", "")},
				{"MedicationRequest", "r1", medReq(v, "r1", medication(v, "m1", "abc"))},
			}
			idx := 0
			if len(which) > 0 {
				idx = int(which[0]) % len(inputs)
			}
			in := inputs[idx]
			q, err := query.Parse(defs, e.x.Unsupported(), in.rt, []query.Param{{Key: key, Value: value}}, query.Location(time.UTC), query.Now(time.Unix(0, 0)))
			if err != nil {
				continue
			}
			for _, withIdentity := range []bool{true, false} {
				opts := []query.MatchOption{query.WithResources(w.mem)}
				if withIdentity {
					opts = append(opts, query.Identity(in.rt, in.id))
				}
				_, err := query.Match(e.extract(t, in.rt, in.js), q, opts...)
				if err != nil && !errors.Is(err, query.ErrIndeterminate) && !errors.Is(err, query.ErrNoTerminology) && !errors.Is(err, query.ErrInvalidQuery) &&
					!errors.Is(err, query.ErrNoResources) && !errors.Is(err, query.ErrNoIdentity) {
					t.Fatalf("%s %s %q=%q: error %v does not wrap a typed error", v.name, in.rt, key, value, err)
				}
			}
		}
	})
}
