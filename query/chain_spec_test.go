package query_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Las cadenas (plan 011a, criterio 1). Cada caso cita la sección de la
// especificación de la que sale su esperado, en R4 y R4B (R4 search.html
// §3.1.1.4.15) y en R5 (§3.2.1.6.5); ninguno sale de correr Match.

const (
	joe  = `"name":[{"given":["Joe"],"family":"Doe"}],"address":[{"state":"CA"}]`
	jane = `"name":[{"given":["Jane"],"family":"Roe"}],"address":[{"state":"MN"}]`
)

func gps(refs ...string) string {
	var parts []string
	for _, r := range refs {
		parts = append(parts, fmt.Sprintf(`{"reference":%q}`, r))
	}
	return `"generalPractitioner":[` + strings.Join(parts, ",") + `]`
}

// R4 §3.1.1.4.15, R5 §3.2.1.6.5: «chained parameters are applied independently
// to the target resource»; `Patient?general-practitioner.name=Joe&general-practitioner.address-state=MN`
// «may return Patients cared for by Joe from CA and Jane from MN».
func TestSpecChainJoeAndJane(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Practitioner", "joe", "", res("Practitioner", "joe", joe))
		w.add(t, "Practitioner", "jane", "", res("Practitioner", "jane", jane))
		both := res("Patient", "p1", gps("Practitioner/joe", "Practitioner/jane"))
		onlyJoe := res("Patient", "p2", gps("Practitioner/joe"))
		w.want(t, "Joe", true, "Patient", "p1", both, "general-practitioner.name", "Joe")
		w.want(t, "Jane from MN", true, "Patient", "p1", both, "general-practitioner.address-state", "MN")
		w.want(t, "independent: Joe and MN", true, "Patient", "p1", both,
			"general-practitioner.name", "Joe", "general-practitioner.address-state", "MN")
		w.want(t, "independent: Jane and CA", true, "Patient", "p1", both,
			"general-practitioner.name", "Jane", "general-practitioner.address-state", "CA")
		w.want(t, "only Joe, MN", false, "Patient", "p2", onlyJoe,
			"general-practitioner.name", "Joe", "general-practitioner.address-state", "MN")
		w.want(t, "nobody called Zed", false, "Patient", "p1", both, "general-practitioner.name", "Zed")
		w.want(t, "OR inside the last link", true, "Patient", "p2", onlyJoe, "general-practitioner.name", "Zed,Joe")
		w.want(t, "no references at all", false, "Patient", "p3", res("Patient", "p3", ""), "general-practitioner.name", "Joe")
	})
}

// R4 §3.1.1.4.15: ante varios destinos «it's necessary to limit the search to a
// particular type» (`subject:Patient.name=peter`); la decisión del usuario
// (D-3.3) es buscar sin tipo en todos los destinos que tienen el parámetro.
func TestSpecChainSeveralTargets(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "p1", "", res("Patient", "p1", `"name":[{"family":"Peter"}],"birthDate":"2000-01-01"`))
		w.add(t, "Location", "l1", "", res("Location", "l1", `"name":"Peter's clinic"`))
		onPatient := res("Observation", "o1", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/p1"}`)
		onLocation := res("Observation", "o2", `"status":"final","code":{"text":"x"},"subject":{"reference":"Location/l1"}`)
		// Patient y Location definen `name`: sin tipo se busca en los dos.
		w.want(t, "untyped, a Patient", true, "Observation", "o1", onPatient, "subject.name", "peter")
		w.want(t, "untyped, a Location", true, "Observation", "o2", onLocation, "subject.name", "peter")
		w.want(t, "typed Patient, a Patient", true, "Observation", "o1", onPatient, "subject:Patient.name", "peter")
		w.want(t, "typed Patient, a Location", false, "Observation", "o2", onLocation, "subject:Patient.name", "peter")
		w.want(t, "typed Location, a Location", true, "Observation", "o2", onLocation, "subject:Location.name", "peter")
		// Solo Patient define `birthdate`: es el único destino, también sin tipo.
		w.want(t, "only one target defines it", true, "Observation", "o1", onPatient, "subject.birthdate", "2000-01-01")
		w.want(t, "only one target defines it, other type", false, "Observation", "o2", onLocation, "subject.birthdate", "2000-01-01")
	})
}

// D2 y D-3.3: si ningún destino define el código siguiente, es un error del
// parámetro: no va a Unknown (Match ignora lo desconocido y la cadena
// desaparecería sin aviso). Un :Type que no es destino de la referencia es un
// modificador inválido.
func TestSpecChainErrors(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			name, key string
			want      error
		}{
			{"no target defines the next code", "subject.nonexistent", query.ErrInvalidValue},
			{"the typed target does not define it", "subject:Patient.nonexistent", query.ErrInvalidValue},
			{"a type that is not a target", "subject:Encounter.status", query.ErrInvalidModifier},
			{"an intermediate modifier that is not a type", "subject:missing.name", query.ErrInvalidModifier},
			{"another modifier on an intermediate link", "subject:exact.name", query.ErrInvalidModifier},
			{"a token parameter cannot be chained", "code.text", query.ErrInvalidValue},
			{"an empty tail", "subject.", query.ErrInvalidValue},
			{"an empty head", ".name", query.ErrInvalidValue},
			{"a modifier the last link does not admit", "subject:Patient.gender:exact", query.ErrInvalidModifier},
			{"an error in the tail", "subject:Patient.birthdate:missing", query.ErrInvalidMissing},
		} {
			q, err := parse(t, defs, "Observation", c.key, "x")
			if !errors.Is(err, c.want) || len(q.Filters) != 0 || len(q.Unknown) != 0 || len(q.Errors) != 1 {
				t.Errorf("%s (%s): %v; filters %d unknown %d errors %d, want %v", c.name, c.key, err, len(q.Filters), len(q.Unknown), len(q.Errors), c.want)
			}
		}
		// Un primer eslabón desconocido sigue la regla de las claves desconocidas (D4 del 010).
		q, err := parse(t, defs, "Observation", "nonexistent.name", "x")
		if err != nil || len(q.Unknown) != 1 || q.Unknown[0].Code != "nonexistent" || q.Unknown[0].Key != "nonexistent.name" {
			t.Errorf("unknown head: %v %+v", err, q.Unknown)
		}
	})
}

// D2: una referencia sin `target` no se puede encadenar (ErrUnsupportedParameter).
// En R4 son 3 parámetros, en R4B 18 y en R5 1 (plan 011, §1.3); se leen de las
// definiciones, no de una lista escrita en el test.
func TestSpecChainReferenceWithoutTarget(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		wantCount := map[string]int{"R4": 3, "R4B": 18, "R5": 1}[v.name]
		found := 0
		seen := map[string]bool{}
		for _, sp := range defs.AllSearchParameters() {
			if sp.Type != "reference" || len(sp.Targets) != 0 || sp.Expression == "" {
				continue
			}
			found++
			for _, base := range sp.Base {
				key := base + "/" + sp.Code
				if seen[key] || len(defs.SearchParameters(base)) == 0 {
					continue
				}
				seen[key] = true
				got, ok := lookupParam(defs, base, sp.Code)
				if !ok || got.URL != sp.URL {
					continue // perdió un conflicto: ese tipo usa otra definición
				}
				_, err := parse(t, defs, base, sp.Code+".name", "x")
				if !errors.Is(err, query.ErrUnsupportedParameter) {
					t.Errorf("%s.%s without target: %v, want ErrUnsupportedParameter", base, sp.Code, err)
				}
			}
		}
		if found == 0 && wantCount != 0 {
			t.Errorf("no reference without target found, the plan measured %d", wantCount)
		}
	})
}

func lookupParam(defs searchindex.Definitions, rt, code string) (searchindex.SearchParameter, bool) {
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Code == code {
			return sp, true
		}
	}
	return searchindex.SearchParameter{}, false
}

// R4 §3.1.1.4.15: la cadena sigue «a logical path through a graph of related
// resources, separated by `.`» y se aplica en cada eslabón al tipo que se dice.
// 06 §2.4.2 (defecto del legacy): los ids se repiten entre tipos, y cada eslabón
// compara el tipo y el id: Organization/1 no es Practitioner/1.
func TestSpecChainThreeLevelsRepeatedIDs(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "1", "", res("Patient", "1", gps("Organization/1")))
		w.add(t, "Organization", "1", "", res("Organization", "1", `"name":"Hospital"`))
		w.add(t, "Practitioner", "1", "", res("Practitioner", "1", joe))
		obs := res("Observation", "o1", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/1"}`)
		const gp = "subject:Patient.general-practitioner"
		w.want(t, "typed three levels", true, "Observation", "o1", obs, gp+":Organization.name", "Hospital")
		w.want(t, "same id, another type", false, "Observation", "o1", obs, gp+":Practitioner.name", "Joe")
		w.want(t, "untyped last link", true, "Observation", "o1", obs, gp+".name", "Hospital")
		w.want(t, "untyped last link, the other type's name", false, "Observation", "o1", obs, gp+".name", "Joe")
		// Parse: un solo parámetro con un destino aunque tenga tres niveles.
		q, err := parse(t, defs, "Observation", gp+".name", "Hospital")
		f := mustOne(t, q, err)
		if f.Chain == nil || f.Code != "subject" || len(f.Chain.Targets) != 1 || f.Chain.Targets[0].ResourceType != "Patient" {
			t.Fatalf("first link: %+v", f)
		}
		mid := f.Chain.Targets[0].Next
		if mid.Chain == nil || mid.Code != "general-practitioner" || !slices.Equal(targetTypes(mid), []string{"Organization", "Practitioner"}) &&
			!slices.Equal(targetTypes(mid), []string{"Organization", "Practitioner", "PractitionerRole"}) {
			t.Errorf("second link: %+v targets %v", mid.Code, targetTypes(mid))
		}
	})
}

// 06 §2.5 (se conserva): el modificador vale lo mismo dentro de una cadena que
// fuera: `subject:Patient.gender:not=male` es «tiene un sujeto cuyo género no es
// male». R4 §3.1.1.4.10 y R5 §3.2.1.5.5.10 (:not), R4 §3.1.1.4.18 (:missing).
func TestSpecChainModifierInsideTheChain(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "m", "", res("Patient", "m", `"gender":"male","birthDate":"1990-05-05"`))
		w.add(t, "Patient", "f", "", res("Patient", "f", `"gender":"female"`))
		on := func(id string) string {
			return res("Observation", "o-"+id, fmt.Sprintf(`"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/%s"}`, id))
		}
		none := res("Observation", "o-none", `"status":"final","code":{"text":"x"}`)
		w.want(t, ":not, the subject is male", false, "Observation", "o-m", on("m"), "subject:Patient.gender:not", "male")
		w.want(t, ":not, the subject is female", true, "Observation", "o-f", on("f"), "subject:Patient.gender:not", "male")
		w.want(t, ":not, no subject at all", false, "Observation", "o-none", none, "subject:Patient.gender:not", "male")
		// Fuera de la cadena, :not también casa con quien no tiene valor: dentro, el
		// destino tiene que existir. El esperado de un :not fuera de la cadena es el
		// del 010 (R4 §3.1.1.4.10: «return all resources that do not have a matching item»).
		w.want(t, ":exact inside the chain", true, "Observation", "o-m", on("m"), "subject:Patient.gender", "male")
		// :missing en el destino (R4 §3.1.1.4.18).
		w.want(t, "missing=true, the target has no birthDate", true, "Observation", "o-f", on("f"), "subject:Patient.birthdate:missing", "true")
		w.want(t, "missing=true, the target has it", false, "Observation", "o-m", on("m"), "subject:Patient.birthdate:missing", "true")
		w.want(t, "missing=false, the target has it", true, "Observation", "o-m", on("m"), "subject:Patient.birthdate:missing", "false")
		w.want(t, "missing=false, the target does not", false, "Observation", "o-f", on("f"), "subject:Patient.birthdate:missing", "false")
		// Una referencia colgante no tiene destino: ni true ni false certifican nada del destino.
		dangling := res("Observation", "o-d", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/nobody"}`)
		w.want(t, "missing=true, dangling reference", false, "Observation", "o-d", dangling, "subject:Patient.birthdate:missing", "true")
		w.want(t, "missing=false, dangling reference", false, "Observation", "o-d", dangling, "subject:Patient.birthdate:missing", "false")
		w.want(t, "no subject, missing=true", false, "Observation", "o-none", none, "subject:Patient.birthdate:missing", "true")
	})
}

// R4 §3.1.1.4.12 (referencias) y 06 §2.5: lo que una cadena no puede seguir no
// casa. Una referencia absoluta es de este servidor solo si su base es una de
// Base (R5 §3.2.1.5.11); sin ella, es externa.
func TestSpecChainUnfollowableReferences(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "p1", "", res("Patient", "p1", `"name":[{"family":"Peter"}]`))
		obs := func(subject string) string {
			return res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":`+subject)
		}
		cases := []struct {
			name, subject string
			ok            bool
		}{
			{"relative", `{"reference":"Patient/p1"}`, true},
			{"absolute, another server", `{"reference":"http://other.example/fhir/Patient/p1"}`, false},
			{"logical", `{"identifier":{"system":"urn:mrn","value":"1"}}`, false},
			{"dangling", `{"reference":"Patient/nobody"}`, false},
			{"urn", `{"reference":"urn:uuid:7d8f0d0e-6c2f-4a8b-9a5e-111111111111"}`, false},
			{"display only", `{"display":"Peter"}`, false},
		}
		for _, c := range cases {
			w.want(t, c.name, c.ok, "Observation", "o", obs(c.subject), "subject:Patient.name", "peter")
		}
		// Con la base de este servidor, la absoluta es local.
		abs := obs(`{"reference":"http://local.example/fhir/Patient/p1"}`)
		got, err := w.match(t, "Observation", "o", abs, []query.ParseOption{query.Base("http://local.example/fhir/")}, nil, "subject:Patient.name", "peter")
		if err != nil || !got {
			t.Errorf("absolute with its Base: %v, %v", got, err)
		}
		got, err = w.match(t, "Observation", "o", abs, []query.ParseOption{query.Base("http://another.example/fhir")}, nil, "subject:Patient.name", "peter")
		if err != nil || got {
			t.Errorf("absolute with another Base: %v, %v", got, err)
		}
	})
}

// R5 §2.1.3.0.12 (References): «To reference a contained resource in a different
// entry … the reference must include the containing resource. E.g.
// Observation/123#pat». R4 y R4B (§2.3.0.8: «References to contained resources
// are never resolved outside the container resource») no tienen esa forma y no se
// sigue, sin leer Resources. Plan 012, D3 (fase 2): en R5 sí se sigue al hijo del
// contenedor (antes de esa fase tampoco; ver TestSpecFragmentChain).
func TestSpecChainReferenceToAnotherResourcesContained(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		// Observation/123 tiene un Patient contenido #pat que se llama Peter.
		w.add(t, "Observation", "123", "", res("Observation", "123", `"status":"final","code":{"text":"x"},"contained":[{"resourceType":"Patient","id":"pat","name":[{"family":"Peter"}]}]`))
		other := res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"Observation/123#pat"}`)
		w.want(t, "Type/id#x is followed only in R5", isR5(v), "Observation", "o", other, "subject:Patient.name", "peter")
		gets, refs := w.spy.calls()
		if wantGets := map[bool]int{true: 1, false: 0}[isR5(v)]; gets != wantGets || refs != 0 {
			t.Errorf("Resources was called %d/%d times, want %d/0", gets, refs, wantGets)
		}
	})
}

// R4 §3.1.1.4.13 y R5 §3.2.1.6.2: «the criteria should ideally be evaluated
// against the version referenced … Where a search does not act on the
// referenced version, search results SHOULD contain a OperationOutcome with a
// warning». Con la versión pedida se juzga esa; sin ella, la actual y un Note.
func TestSpecChainVersionedReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "1", "1", res("Patient", "1", `"name":[{"family":"Old"}]`))
		w.add(t, "Patient", "1", "2", res("Patient", "1", `"name":[{"family":"New"}]`))
		obs := func(ref string) string {
			return res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"`+ref+`"}`)
		}
		w.want(t, "version 1, the old name", true, "Observation", "o", obs("Patient/1/_history/1"), "subject:Patient.name", "old")
		w.want(t, "version 1, the current name", false, "Observation", "o", obs("Patient/1/_history/1"), "subject:Patient.name", "new")
		w.want(t, "version 2, the current name", true, "Observation", "o", obs("Patient/1/_history/2"), "subject:Patient.name", "new")
		w.want(t, "unversioned, the current name", true, "Observation", "o", obs("Patient/1"), "subject:Patient.name", "new")
		w.want(t, "unversioned, the old name", false, "Observation", "o", obs("Patient/1"), "subject:Patient.name", "old")
		if len(w.notes) != 0 {
			t.Fatalf("notes for references that were followed as written: %+v", w.notes)
		}
		// Una versión que Resources no tiene: se juzga la actual y se avisa.
		w.want(t, "missing version, the current name", true, "Observation", "o", obs("Patient/1/_history/9"), "subject:Patient.name", "new")
		w.want(t, "missing version, the old name", false, "Observation", "o", obs("Patient/1/_history/9"), "subject:Patient.name", "old")
		want := query.Note{Kind: query.NoteVersionFallback, Key: "subject:Patient.name", Type: "Patient", ID: "1", Version: "9"}
		if len(w.notes) != 2 || w.notes[0] != want || w.notes[1] != want {
			t.Errorf("notes %+v, want two %+v", w.notes, want)
		}
	})
}

// D5, completitud: una advertencia incomplete en la referencia, o un destino
// indeterminado, hace al filtro indeterminado; «un true seguro gana: el OR ya es
// verdadero». Las advertencias se escriben a mano: es el dato de entrada.
func TestSpecChainCompleteness(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "Patient", "p1", "", res("Patient", "p1", `"name":[{"family":"Peter"}]`))
		w.add(t, "Patient", "p2", "", res("Patient", "p2", `"name":[{"family":"Paul"}]`))
		incomplete := func(r searchindex.Result, code string) searchindex.Result {
			r.Warnings = append(slices.Clone(r.Warnings), searchindex.Warning{Param: code, Reason: "x", Kind: searchindex.WarningIncomplete})
			return r
		}
		two := res("Observation", "o", `"status":"final","code":{"text":"x"},"focus":[{"reference":"Patient/p1"},{"reference":"Patient/p2"}]`)
		one := res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/p2"}`)
		run := func(r searchindex.Result, key, value string) (bool, error) {
			q := e.parseQ(t, "Observation", nil, key, value)
			return w.run(t, r, "Observation", "o", q)
		}
		// La referencia es incompleta: sin un true seguro, indeterminado.
		r := incomplete(e.extract(t, "Observation", one), "subject")
		if ok, err := run(r, "subject:Patient.name", "peter"); ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("incomplete reference, no match: %v, %v", ok, err)
		}
		// ... pero un true seguro gana.
		if ok, err := run(r, "subject:Patient.name", "paul"); !ok || err != nil {
			t.Errorf("incomplete reference, a sure true: %v, %v", ok, err)
		}
		// Un destino indeterminado: el de p1 tiene su nombre incompleto.
		w.mem.Add(query.Identified{Type: "Patient", ID: "p1", Result: incomplete(e.extract(t, "Patient", res("Patient", "p1", `"name":[{"family":"Peter"}]`)), "name")})
		both := e.extract(t, "Observation", res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/p1"},"performer":[{"reference":"Patient/p2"}]`))
		if ok, err := run(both, "subject:Patient.name", "zed"); ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("incomplete target, no match: %v, %v", ok, err)
		}
		_ = two
		// Una referencia completa a un destino completo es un false certero.
		if ok, err := run(e.extract(t, "Observation", one), "subject:Patient.name", "zed"); ok || err != nil {
			t.Errorf("complete, no match: %v, %v", ok, err)
		}
	})
}

// El destino de la cadena entra por Resources.Get: un error de Resources no es
// un false.
type failingResources struct{ err error }

func (f failingResources) Get(context.Context, string, string, string) (query.Found, error) {
	return query.Found{}, f.err
}
func (f failingResources) Referencing(context.Context, string, string, string, string, []string) (query.Referrers, error) {
	return query.Referrers{}, f.err
}

// D4: sin WithResources, un recorrido que sale del recurso es ErrNoResources, no
// un false; uno que no sale de él (sin referencias, o con referencias que no se
// siguen) no lo necesita. Un error de Resources se devuelve tal cual.
func TestSpecChainNeedsResources(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		local := e.extract(t, "Observation", res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/p1"}`))
		q := e.parseQ(t, "Observation", nil, "subject:Patient.name", "peter")
		if ok, err := query.Match(local, q); ok || !errors.Is(err, query.ErrNoResources) {
			t.Errorf("local reference without Resources: %v, %v", ok, err)
		}
		for name, js := range map[string]string{
			"no reference": res("Observation", "o", `"status":"final","code":{"text":"x"}`),
			"external":     res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"http://other.example/Patient/p1"}`),
			"logical":      res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"identifier":{"value":"1"}}`),
		} {
			if ok, err := query.Match(e.extract(t, "Observation", js), q); ok || err != nil {
				t.Errorf("%s without Resources: %v, %v", name, ok, err)
			}
		}
		boom := errors.New("storage is down")
		if ok, err := query.Match(local, q, query.WithResources(failingResources{boom})); ok || !errors.Is(err, boom) {
			t.Errorf("failing Resources: %v, %v", ok, err)
		}
	})
}

// D1 y D4 del 010: una cadena es un solo parámetro con un solo destino (un
// Filter), aunque tenga varios tipos y niveles, y cada clave repetida es otro
// parámetro con su propia disposición.
func TestSpecChainKeyDestinations(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		kv := []string{
			"subject.name", "a",
			"subject:Patient.general-practitioner.name", "b",
			"subject.name", "c", // repetida: otro filtro (AND)
			"subject.nonexistent", "x", // error
			"nonexistent.name", "x", // unknown
			"subject:Encounter.status", "x", // error
			"code", "1234-5",
		}
		q, err := parse(t, defs, "Observation", kv...)
		if err == nil {
			t.Fatal("no error")
		}
		seen := map[int]string{}
		for _, f := range q.Filters {
			seen[f.Pos] += "f"
		}
		for _, u := range q.Unknown {
			seen[u.Pos] += "u"
		}
		for _, k := range q.Errors {
			seen[k.Pos] += "e"
		}
		if len(seen)+controlCount(q) != len(kv)/2 {
			t.Fatalf("%d of %d keys accounted for: %v", len(seen)+controlCount(q), len(kv)/2, seen)
		}
		for pos, s := range seen {
			if len(s) != 1 {
				t.Errorf("key %d in several places: %s", pos, s)
			}
		}
		if len(q.Filters) != 4 || len(q.Unknown) != 1 || len(q.Errors) != 2 {
			t.Errorf("filters %d unknown %d errors %d", len(q.Filters), len(q.Unknown), len(q.Errors))
		}
		for _, f := range q.Filters[:3] {
			if f.Chain == nil || f.Has != nil || len(f.Values) != 0 || f.Missing != nil {
				t.Errorf("a chain filter must carry only Chain: %+v", f)
			}
		}
	})
}

// R4 §3.1.1.4.15, plan 011 D2: SearchParameter.chain solo existe en el ejemplo
// `example-reference` de los packages (name e identifier) y es una declaración
// de lo que un sistema soporta («Systems are not required to list all the chain
// names they support»), no una regla de validez: un código fuera de la lista
// sigue siendo una cadena válida.
func TestSpecChainDeclarationDoesNotRestrict(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		// example-reference: base Condition, code subject, target Organization.
		var ex *searchindex.SearchParameter
		for _, sp := range defs.AllSearchParameters() {
			if sp.URL == "http://hl7.org/fhir/SearchParameter/example-reference" {
				sp := sp
				ex = &sp
			}
		}
		if ex == nil {
			t.Fatal("the catalog has no example-reference")
		}
		got, ok := lookupParam(defs, "Condition", "subject")
		if !ok {
			t.Fatal("Condition has no subject")
		}
		// Si Condition.subject es el del ejemplo (declara chain name e identifier),
		// `partof` no está en su lista y la cadena igual se acepta; si es otro (el
		// real, con otros destinos), se comprueba con un código que define su destino.
		code := "name"
		switch {
		case got.URL == ex.URL:
			code = "partof"
		case slices.Contains(got.Targets, "Patient"):
			code = "birthdate"
		}
		if _, err := parse(t, defs, "Condition", "subject."+code, "x"); err != nil && !errors.Is(err, query.ErrInvalidValue) {
			t.Errorf("subject.%s: %v", code, err)
		}
		if got.URL == ex.URL {
			q, err := parse(t, defs, "Condition", "subject.partof", "x")
			f := mustOne(t, q, err)
			if f.Chain == nil || !slices.Equal(targetTypes(f), []string{"Organization"}) {
				t.Errorf("subject.partof: %+v", f)
			}
		}
	})
}

// R4 §3.1.1.4.15: cada filtro de la cadena se evalúa contra el destino: el
// modificador de su último eslabón se aplica dentro, a cada destino, no al
// resultado de la cadena. Con dos destinos, uno que tiene el valor y otro que no,
// `:not` casa por el que no lo tiene (si se aplicara afuera, «ningún destino lo
// tiene», no casaría).
func TestSpecChainNotAppliesInsideTheChain(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "m", "", res("Patient", "m", `"gender":"male"`))
		w.add(t, "Patient", "f", "", res("Patient", "f", `"gender":"female"`))
		both := res("Observation", "o", `"status":"final","code":{"text":"x"},"performer":[{"reference":"Patient/m"},{"reference":"Patient/f"}]`)
		onlyMale := res("Observation", "o2", `"status":"final","code":{"text":"x"},"performer":[{"reference":"Patient/m"}]`)
		w.want(t, "one performer is not male", true, "Observation", "o", both, "performer:Patient.gender:not", "male")
		w.want(t, "the only performer is male", false, "Observation", "o2", onlyMale, "performer:Patient.gender:not", "male")
		w.want(t, "one performer is male", true, "Observation", "o", both, "performer:Patient.gender", "male")
	})
}
