package query_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// _has (plan 011a, criterio 1): R4 search.html §3.1.1.4.16 y R5 §3.2.1.6.6.

func obsOf(id, patientRef, code string) string {
	return res("Observation", id, fmt.Sprintf(`"status":"final","code":{"coding":[{"system":"http://loinc.org","code":%q}]},"subject":{"reference":%q}`, code, patientRef))
}

// R4 §3.1.1.4.16: `Patient?_has:Observation:patient:code=1234-5` «Search for
// any patient that has an observation with the code 1234-5». «Admite OR»
// (`code=123,456`) y varios `_has`: «each _has parameter is processed
// independently of other _has parameters».
func TestSpecHasBasics(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		p1 := res("Patient", "p1", "")
		w.add(t, "Patient", "p1", "", p1)
		w.add(t, "Patient", "p2", "", res("Patient", "p2", ""))
		w.add(t, "Observation", "o1", "", obsOf("o1", "Patient/p1", "1234-5"))
		w.add(t, "Observation", "o2", "", obsOf("o2", "Patient/p1", "456"))
		w.add(t, "Observation", "o3", "", obsOf("o3", "Patient/p2", "999"))
		w.want(t, "has the observation", true, "Patient", "p1", p1, "_has:Observation:patient:code", "1234-5")
		w.want(t, "the observation is another patient's", false, "Patient", "p2", res("Patient", "p2", ""), "_has:Observation:patient:code", "1234-5")
		w.want(t, "no observation with that code", false, "Patient", "p1", p1, "_has:Observation:patient:code", "nope")
		w.want(t, "OR, the second value", true, "Patient", "p1", p1, "_has:Observation:patient:code", "123,456")
		w.want(t, "OR, none", false, "Patient", "p1", p1, "_has:Observation:patient:code", "123,789")
		// Dos _has son independientes: cada uno puede cumplirlo una observación distinta.
		w.want(t, "two _has met by different observations", true, "Patient", "p1", p1,
			"_has:Observation:patient:code", "1234-5", "_has:Observation:patient:code", "456")
		w.want(t, "two _has, the second is not met", false, "Patient", "p1", p1,
			"_has:Observation:patient:code", "1234-5", "_has:Observation:patient:code", "999")
		// El mismo recurso con `:` en el valor del token no cambia la gramática.
		w.want(t, "token with a system", true, "Patient", "p1", p1, "_has:Observation:patient:code", "http://loinc.org|1234-5")
		// Un modificador del último eslabón vale como fuera.
		w.want(t, "modifier :not inside", true, "Patient", "p1", p1, "_has:Observation:patient:code:not", "1234-5")
	})
}

// R4 §3.1.1.4.16: el parámetro del `_has` es el que referencia al recurso, no
// cualquiera. Un recurso puede apuntar a otro por dos parámetros distintos.
func TestSpecHasUsesTheNamedParameter(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		p1, p2 := res("Patient", "p1", ""), res("Patient", "p2", "")
		w.add(t, "Patient", "p1", "", p1)
		w.add(t, "Patient", "p2", "", p2)
		// subject → p2 y performer → p1.
		w.add(t, "Observation", "o", "", res("Observation", "o", `"status":"final","code":{"coding":[{"code":"c"}]},"subject":{"reference":"Patient/p2"},"performer":[{"reference":"Patient/p1"}]`))
		w.want(t, "performer reaches p1", true, "Patient", "p1", p1, "_has:Observation:performer:code", "c")
		w.want(t, "subject does not reach p1", false, "Patient", "p1", p1, "_has:Observation:subject:code", "c")
		w.want(t, "subject reaches p2", true, "Patient", "p2", p2, "_has:Observation:subject:code", "c")
		w.want(t, "performer does not reach p2", false, "Patient", "p2", p2, "_has:Observation:performer:code", "c")
	})
}

// R4 §3.1.1.4.16: `Patient?_has:Observation:patient:_has:AuditEvent:entity:user=MyUserId`
// se anida. `AuditEvent.user` no existe en ninguna versión: se usa `agent`, que
// sí. Cada nivel juzga a sus referentes con su identidad, no con la del recurso
// de afuera.
func TestSpecHasNested(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		p1 := res("Patient", "p1", "")
		w.add(t, "Patient", "p1", "", p1)
		w.add(t, "Observation", "o1", "", obsOf("o1", "Patient/p1", "c"))
		audit := func(id, entity, who string) string {
			return res("AuditEvent", id, fmt.Sprintf(`"agent":[{"who":{"reference":%q},"requestor":true}],"entity":[{"what":{"reference":%q}}]`, who, entity))
		}
		const key = "_has:Observation:patient:_has:AuditEvent:entity:agent"
		w.add(t, "AuditEvent", "a1", "", audit("a1", "Observation/o1", "Practitioner/me"))
		w.want(t, "two levels", true, "Patient", "p1", p1, key, "Practitioner/me")
		w.want(t, "the agent is somebody else", false, "Patient", "p1", p1, key, "Practitioner/you")
		// Un AuditEvent que apunta al Patient de afuera, no a la Observation:
		// no cumple el nivel interior.
		w2 := newWorld(t, envFor(t, v, defs))
		w2.add(t, "Patient", "p1", "", p1)
		w2.add(t, "Observation", "o1", "", obsOf("o1", "Patient/p1", "c"))
		w2.add(t, "AuditEvent", "a2", "", audit("a2", "Patient/p1", "Practitioner/me"))
		w2.want(t, "the audit event points at the outer patient", false, "Patient", "p1", p1, key, "Practitioner/me")
		// Una Observation de otro paciente, con su AuditEvent: tampoco.
		w3 := newWorld(t, envFor(t, v, defs))
		w3.add(t, "Patient", "p1", "", p1)
		w3.add(t, "Observation", "o9", "", obsOf("o9", "Patient/p9", "c"))
		w3.add(t, "AuditEvent", "a3", "", audit("a3", "Observation/o9", "Practitioner/me"))
		w3.want(t, "the observation is another patient's", false, "Patient", "p1", p1, key, "Practitioner/me")
	})
}

// R5 §3.2.1.6.6: la forma mixta `patient._has:Group:member:_id=102`. Los destinos
// de la cadena no se eligen por el código siguiente (`_has` no es un código: en
// R4 no tiene SearchParameter): son los destinos de la referencia que el
// parámetro del `_has` puede referenciar (la referencia inversa). `_id` lo
// definen todos los tipos; si se eligiera por el código, Location (destino de
// Observation.subject que Group.member no referencia en R4 ni R4B) entraría.
func TestSpecHasMixedForm(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "subject._has:Group:member:_id", "102")
		f := mustOne(t, q, err)
		got := targetTypes(f)
		// Targets de Observation.subject ∩ Targets de Group.member, leídos de
		// las definiciones.
		subject, _ := lookupParam(defs, "Observation", "subject")
		member, _ := lookupParam(defs, "Group", "member")
		var want []string
		for _, t := range subject.Targets {
			if slices.Contains(member.Targets, t) {
				want = append(want, t)
			}
		}
		slices.Sort(want)
		if !slices.Equal(got, want) || len(got) == 0 {
			t.Errorf("targets %v, want the reverse-reference intersection %v", got, want)
		}
		// A mano, de la especificación: Group.member nunca referencia un Location en
		// R4 y R4B (R4 Group.member: Practitioner, Group, Device, Medication,
		// Patient, Substance, PractitionerRole; R4B suma RelatedPerson).
		if !isR5(v) && slices.Contains(got, "Location") {
			t.Errorf("Location is not a Group.member target in %s: %v", v.name, got)
		}
		// Match: la Observation con sujeto Patient/1, y un Group 102 con ese miembro.
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "1", "", res("Patient", "1", ""))
		w.add(t, "Group", "102", "", res("Group", "102", `"type":"person","actual":true,"member":[{"entity":{"reference":"Patient/1"}}]`))
		w.add(t, "Group", "103", "", res("Group", "103", `"type":"person","actual":true,"member":[{"entity":{"reference":"Patient/2"}}]`))
		obs := res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/1"}`)
		w.want(t, "member of group 102", true, "Observation", "o", obs, "subject._has:Group:member:_id", "102")
		w.want(t, "not a member of group 103", false, "Observation", "o", obs, "subject._has:Group:member:_id", "103")
	})
}

// D3: `Type` tiene que tener SearchParameter, y `param` tiene que ser una
// referencia de `Type` cuyos destinos incluyan el tipo consultado; si no,
// ErrInvalidValue con la causa. `_has` va antes que la búsqueda del código: en R4
// no tiene SearchParameter, en R4B tiene uno string sin expresión y en R5 uno
// special sin expresión, y la gramática no cambia.
func TestSpecHasValidation(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			name, key string
			want      error
		}{
			{"unknown resource type", "_has:Nope:patient:code", query.ErrInvalidValue},
			{"the parameter does not exist", "_has:Observation:nope:code", query.ErrInvalidValue},
			{"the parameter is not a reference", "_has:Observation:code:code", query.ErrInvalidValue},
			{"the reference cannot point at the queried type", "_has:Observation:specimen:code", query.ErrInvalidValue},
			{"the inner parameter does not exist", "_has:Observation:patient:nope", query.ErrInvalidValue},
			{"missing parts", "_has:Observation:patient", query.ErrInvalidValue},
			{"missing everything", "_has", query.ErrInvalidValue},
			{"an empty part", "_has::patient:code", query.ErrInvalidValue},
			{"a control parameter inside", "_has:Observation:patient:_sort", query.ErrInvalidValue},
			{"an include inside", "_has:Observation:patient:_include", query.ErrInvalidValue},
			{"a bad value inside (an unknown prefix)", "_has:Observation:patient:date", query.ErrInvalidPrefix},
		} {
			q, err := parse(t, defs, "Patient", c.key, "zz")
			if !errors.Is(err, c.want) || len(q.Filters) != 0 || len(q.Unknown) != 0 || len(q.Errors) != 1 {
				t.Errorf("%s (%s): %v; filters %d unknown %d errors %d, want %v", c.name, c.key, err, len(q.Filters), len(q.Unknown), len(q.Errors), c.want)
			}
		}
		q, err := parse(t, defs, "Patient", "_has:Observation:patient:code", "1234-5")
		f := mustOne(t, q, err)
		if f.Has == nil || f.Chain != nil || f.Code != "_has" || f.Has.ResourceType != "Observation" || f.Has.Param.Code != "patient" || f.Has.Next.Code != "code" {
			t.Errorf("filter: %+v", f)
		}
		if _, err := parse(t, defs, "Patient", "_has:Observation:patient:_has:AuditEvent:entity:agent", "x"); err != nil {
			t.Errorf("nested: %v", err)
		}
		// Un _has anidado se valida contra su recurso: AuditEvent.patient no apunta a Observation.
		if _, err := parse(t, defs, "Patient", "_has:Observation:patient:_has:Observation:patient:code", "x"); !errors.Is(err, query.ErrInvalidValue) {
			t.Errorf("a nested _has that cannot reference: %v", err)
		}
	})
}

// D4: un _has necesita la identidad del recurso juzgado y los otros recursos;
// sin ellos, ErrNoIdentity y ErrNoResources, nunca un false.
func TestSpecHasNeedsIdentityAndResources(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		r := e.extract(t, "Patient", res("Patient", "p1", ""))
		q := e.parseQ(t, "Patient", nil, "_has:Observation:patient:code", "c")
		if ok, err := query.Match(r, q, query.WithResources(query.NewMemoryResources())); ok || !errors.Is(err, query.ErrNoIdentity) {
			t.Errorf("no identity: %v, %v", ok, err)
		}
		if ok, err := query.Match(r, q, query.Identity("Patient", "p1")); ok || !errors.Is(err, query.ErrNoResources) {
			t.Errorf("no resources: %v, %v", ok, err)
		}
		// La identidad tiene que ser del tipo de la consulta.
		if ok, err := query.Match(r, q, query.Identity("Group", "p1"), query.WithResources(query.NewMemoryResources())); ok || !errors.Is(err, query.ErrInvalidQuery) {
			t.Errorf("identity of another type: %v, %v", ok, err)
		}
		// Un filtro falso gana a la identidad que falta: el AND ya es falso.
		q2 := e.parseQ(t, "Patient", nil, "_has:Observation:patient:code", "c", "gender", "male")
		r2 := e.extract(t, "Patient", res("Patient", "p1", `"gender":"female"`))
		if ok, err := query.Match(r2, q2); ok || err != nil {
			t.Errorf("a false filter and a missing identity: %v, %v", ok, err)
		}
		// Un error de la entrada no tiene identidad: la identidad no se deduce del índice.
		if ok, err := query.Match(r, e.parseQ(t, "Patient", nil, "_id", "p1")); !ok || err != nil {
			t.Errorf("a simple filter does not need the identity: %v, %v", ok, err)
		}
	})
}

// D6, completitud: un candidato indeterminado, o Referrers.Incomplete, hacen al
// _has indeterminado si ninguno da verdadero; un true seguro gana.
func TestSpecHasCompleteness(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		p1 := res("Patient", "p1", "")
		w.add(t, "Patient", "p1", "", p1)
		w.add(t, "Observation", "o1", "", obsOf("o1", "Patient/p1", "yes"))
		r := e.extract(t, "Patient", p1)
		match := func(res query.Resources, value string) (bool, error) {
			q := e.parseQ(t, "Patient", nil, "_has:Observation:patient:code", value)
			return query.Match(r, q, query.Identity("Patient", "p1"), query.WithResources(res))
		}
		if ok, err := match(w.mem, "no"); ok || err != nil {
			t.Errorf("complete: %v, %v", ok, err)
		}
		inc := incompleteResources{w.mem}
		if ok, err := match(inc, "no"); ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("Referrers.Incomplete, no match: %v, %v", ok, err)
		}
		if ok, err := match(inc, "yes"); !ok || err != nil {
			t.Errorf("Referrers.Incomplete, a sure true: %v, %v", ok, err)
		}
		// Un candidato con el código incompleto.
		bad := e.extract(t, "Observation", obsOf("o2", "Patient/p1", "other"))
		bad.Warnings = append(bad.Warnings, searchindex.Warning{Param: "code", Reason: "x", Kind: searchindex.WarningIncomplete})
		w.mem.Add(query.Identified{Type: "Observation", ID: "o2", Result: bad})
		if ok, err := match(w.mem, "no"); ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("an indeterminate candidate: %v, %v", ok, err)
		}
		if ok, err := match(w.mem, "yes"); !ok || err != nil {
			t.Errorf("an indeterminate candidate and a sure true: %v, %v", ok, err)
		}
	})
}

// R4 §3.1.1.4.12 y R5 §3.2.1.5.11: una absoluta es de este servidor solo si su
// base es una de Base, y es la misma en la dirección inversa: una misma
// repositorio con dos configuraciones de Base da respuestas distintas.
func TestSpecHasUsesTheBase(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		p1 := res("Patient", "p1", "")
		w.add(t, "Patient", "p1", "", p1)
		w.add(t, "Observation", "o1", "", obsOf("o1", "http://local.example/fhir/Patient/p1", "c"))
		w.add(t, "Observation", "o2", "", obsOf("o2", "Patient/p1", "r"))
		for _, c := range []struct {
			name string
			base []query.ParseOption
			code string
			ok   bool
		}{
			{"the absolute, with its base", []query.ParseOption{query.Base("http://local.example/fhir")}, "c", true},
			{"the absolute, with another base", []query.ParseOption{query.Base("http://another.example/fhir")}, "c", false},
			{"the absolute, without a base", nil, "c", false},
			{"the relative, always", nil, "r", true},
			{"the relative, with a base", []query.ParseOption{query.Base("http://another.example/fhir")}, "r", true},
		} {
			got, err := w.match(t, "Patient", "p1", p1, c.base, nil, "_has:Observation:patient:code", c.code)
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
	})
}
