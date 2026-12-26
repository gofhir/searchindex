package query_test

import (
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Compartimentos (plan 011a, D7): R4 §3.1.1.2 (`GET [base]/Patient/[id]/[type]`),
// las páginas de cada CompartmentDefinition de R4B y R5 («A resource is in this
// compartment if the nominated search parameter (or chain) refers to the
// patient resource that defines the compartment»), y R4 §5.6.2 (los pacientes
// enlazados). Los param de cada tipo salen de los packages; los casos que usan
// otras filas son CompartmentDefinition de una guía escritas aquí.

const guideURL = "http://example.org/fhir/CompartmentDefinition/guide"

func inComp(def searchindex.CompartmentDefinition, id string) []query.ParseOption {
	return []query.ParseOption{query.InCompartment(def, id)}
}

// patientObs es una Observation con su sujeto y, si se da, su performer.
func patientObs(id, subject, performer string) string {
	body := `"status":"final","code":{"text":"x"}`
	if subject != "" {
		body += fmt.Sprintf(`,"subject":{"reference":%q}`, subject)
	}
	if performer != "" {
		body += fmt.Sprintf(`,"performer":[{"reference":%q}]`, performer)
	}
	return res("Observation", id, body)
}

// compMatch juzga con la identidad del recurso y los recursos del mundo.
func (w *world) compMatch(t *testing.T, def searchindex.CompartmentDefinition, cid, rt, id, js string) (bool, error) {
	t.Helper()
	return w.match(t, rt, id, js, inComp(def, cid), nil)
}

// R4 §5.6.2 y compartmentdefinition-patient: Observation está en el compartimento
// de Patient por `subject` o `performer`; un id repetido en otro tipo no cuenta
// (06 §2.4.3: se compara el tipo y el id).
func TestSpecCompartmentDirectParams(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		def := compartmentDef(t, v, "patient")
		if got := def.Params["Observation"]; len(got) != 2 || got[0] != "subject" || got[1] != "performer" {
			t.Fatalf("the Observation row is %v", got)
		}
		for _, c := range []struct {
			name, js string
			ok       bool
		}{
			{"subject", patientObs("o", "Patient/123", ""), true},
			{"performer", patientObs("o", "Patient/456", "Patient/123"), true},
			{"another patient", patientObs("o", "Patient/456", ""), false},
			{"the same id in another type", patientObs("o", "Group/123", ""), false},
			{"no references", patientObs("o", "", ""), false},
			{"an absolute reference to another server", patientObs("o", "http://other.example/fhir/Patient/123", ""), false},
		} {
			got, err := w.compMatch(t, def, "123", "Observation", "o", c.js)
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
		// La pertenencia es un AND más con los filtros.
		got, err := w.match(t, "Observation", "o", patientObs("o", "Patient/123", ""), inComp(def, "123"), nil, "code:text", "nothing")
		if err != nil || got {
			t.Errorf("compartment AND a failing filter: %v, %v", got, err)
		}
		got, err = w.match(t, "Observation", "o", patientObs("o", "Patient/123", ""), inComp(def, "123"), nil, "status", "final")
		if err != nil || !got {
			t.Errorf("compartment AND a passing filter: %v, %v", got, err)
		}
		// Una referencia absoluta con la base del servidor es local.
		abs := patientObs("o", "http://local.example/fhir/Patient/123", "")
		got, err = w.match(t, "Observation", "o", abs, append(inComp(def, "123"), query.Base("http://local.example/fhir")), nil)
		if err != nil || !got {
			t.Errorf("absolute with its Base: %v, %v", got, err)
		}
	})
}

// `{def}`: «el recurso que define el compartimento» (el valor de los packages;
// no aparece en el texto de la especificación). Está en la fila Patient del
// compartimento Patient en R5 y no en R4 ni R4B, y en la fila Encounter del
// compartimento Encounter en las tres (plan 011, §1.3).
func TestSpecCompartmentSelf(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		patient := compartmentDef(t, v, "patient")
		self, err := w.compMatch(t, patient, "123", "Patient", "123", res("Patient", "123", ""))
		if err != nil || self != isR5(v) {
			t.Errorf("Patient/123 in its own compartment: %v, %v; want %v ({def} only in R5)", self, err, isR5(v))
		}
		other, err := w.compMatch(t, patient, "123", "Patient", "124", res("Patient", "124", ""))
		if err != nil || other {
			t.Errorf("Patient/124 in the compartment of 123: %v, %v", other, err)
		}
		// Un Patient que enlaza al 123 con `link` está en su compartimento en todas las versiones.
		linked, err := w.compMatch(t, patient, "123", "Patient", "124", res("Patient", "124", `"link":[{"other":{"reference":"Patient/123"},"type":"seealso"}]`))
		if err != nil || !linked {
			t.Errorf("Patient/124 linking to 123: %v, %v", linked, err)
		}
		// Encounter: {def} en las tres versiones.
		enc := compartmentDef(t, v, "encounter")
		got, err := w.compMatch(t, enc, "e1", "Encounter", "e1", res("Encounter", "e1", `"status":"finished"`))
		if err != nil || !got {
			t.Errorf("Encounter/e1 in its own compartment: %v, %v", got, err)
		}
		got, err = w.compMatch(t, enc, "e1", "Encounter", "e2", res("Encounter", "e2", `"status":"finished"`))
		if err != nil || got {
			t.Errorf("Encounter/e2 in the compartment of e1: %v, %v", got, err)
		}
		got, err = w.compMatch(t, enc, "e1", "Observation", "o", res("Observation", "o", `"status":"final","code":{"text":"x"},"encounter":{"reference":"Encounter/e1"}`))
		if err != nil || !got {
			t.Errorf("an Observation of the encounter: %v, %v", got, err)
		}
		// Un tipo sin fila (Patient en el compartimento Encounter) no pertenece a él.
		if _, err := query.Parse(defs, nil, "Patient", nil, query.InCompartment(enc, "1")); !errors.Is(err, query.ErrNotInCompartment) {
			t.Errorf("a type without a row: %v", err)
		}
	})
}

// D7: sin Identity un compartimento da ErrNoIdentity, con la identidad que se
// pasa se juzga ese tipo y ese id, no otro: `{def}` compara tipo e id.
func TestSpecCompartmentNeedsIdentity(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		def := compartmentDef(t, v, "patient")
		r := e.extract(t, "Observation", patientObs("o", "Patient/123", ""))
		q := e.parseQ(t, "Observation", inComp(def, "123"))
		if ok, err := query.Match(r, q); ok || !errors.Is(err, query.ErrNoIdentity) {
			t.Errorf("no identity: %v, %v", ok, err)
		}
		if ok, err := query.Match(r, q, query.Identity("Observation", "o")); err != nil || !ok {
			t.Errorf("with identity, direct param: %v, %v", ok, err)
		}
		// Un Group/123 no es el Patient/123 de {def} (R5).
		if isR5(v) {
			g := e.extract(t, "Patient", res("Patient", "123", ""))
			qp := e.parseQ(t, "Patient", inComp(def, "123"))
			if ok, err := query.Match(g, qp, query.Identity("Patient", "999")); err != nil || ok {
				t.Errorf("Patient/999 is not the compartment's resource: %v, %v", ok, err)
			}
			if ok, err := query.Match(g, qp, query.Identity("Patient", "123")); err != nil || !ok {
				t.Errorf("Patient/123 is: %v, %v", ok, err)
			}
		}
	})
}

// D7, validación en Parse: un param que no resuelve, que no es una referencia
// que pueda apuntar al tipo del compartimento, o un id que no es un id de FHIR,
// da ErrInvalidCompartment (nunca se salta en silencio); un tipo sin fila,
// ErrNotInCompartment. Los errores se informan en Query.Errors (Pos -1).
func TestSpecCompartmentValidation(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		bad := func(rt, code string, rows ...string) searchindex.CompartmentDefinition {
			return guideDef(guideURL, "Patient", map[string][]string{rt: rows})
		}
		for _, c := range []struct {
			name, rt string
			def      searchindex.CompartmentDefinition
			id       string
			want     error
		}{
			{"a param that does not exist", "Observation", bad("Observation", "", "nope"), "123", query.ErrInvalidCompartment},
			{"a param that is not a reference", "Observation", bad("Observation", "", "code"), "123", query.ErrInvalidCompartment},
			{"a reference that cannot point at the compartment type", "Encounter", bad("Encounter", "", "part-of"), "123", query.ErrInvalidCompartment},
			{"a chain whose last link cannot point at it", "Observation", bad("Observation", "", "subject:Patient.organization"), "123", query.ErrInvalidCompartment},
			{"a chain that does not resolve", "Observation", bad("Observation", "", "subject:Patient.nope"), "123", query.ErrInvalidCompartment},
			{"one bad param among good ones", "Observation", bad("Observation", "", "subject", "nope"), "123", query.ErrInvalidCompartment},
			{"an id with a comma", "Observation", bad("Observation", "", "subject"), "1,2", query.ErrInvalidCompartment},
			{"an empty id", "Observation", bad("Observation", "", "subject"), "", query.ErrInvalidCompartment},
			{"an id with a pipe", "Observation", bad("Observation", "", "subject"), "a|b", query.ErrInvalidCompartment},
			{"a definition without a url", "Observation", guideDef("", "Patient", map[string][]string{"Observation": {"subject"}}), "123", query.ErrInvalidCompartment},
			{"a type without a row", "Encounter", bad("Observation", "", "subject"), "123", query.ErrNotInCompartment},
			{"an empty row", "Observation", guideDef(guideURL, "Patient", map[string][]string{"Observation": {}}), "123", query.ErrNotInCompartment},
		} {
			q, err := query.Parse(defs, nil, c.rt, nil, query.InCompartment(c.def, c.id))
			if !errors.Is(err, c.want) || len(q.Errors) != 1 || q.Errors[0].Pos != -1 {
				t.Errorf("%s: %v (errors %+v), want %v", c.name, err, q.Errors, c.want)
			}
			if _, mErr := query.Match(searchindex.Result{}, q); !errors.Is(mErr, query.ErrInvalidQuery) {
				t.Errorf("%s: Match of a query with errors: %v", c.name, mErr)
			}
		}
		// Una fila válida con una cadena: Parse la valida como un parámetro, cadena incluida.
		def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {"subject", "performer:RelatedPerson.patient"}})
		q, err := query.Parse(defs, nil, "Observation", nil, query.InCompartment(def, "123"))
		if err != nil || q.Compartment == nil || len(q.Compartment.Filters) != 2 || q.Compartment.Filters[1].Chain == nil {
			t.Errorf("a chained param: %v %+v", err, q.Compartment)
		}
	})
}

// D7: un param con una cadena (`resource.param` admite «chained parameters», R5
// §5.7.4) se sigue como una cadena: el sujeto del performer. Las filas núcleo no
// traen cadenas, así que es una CompartmentDefinition de una guía.
func TestSpecCompartmentChainedParam(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "RelatedPerson", "r1", "", res("RelatedPerson", "r1", `"patient":{"reference":"Patient/123"}`))
		w.add(t, "RelatedPerson", "r2", "", res("RelatedPerson", "r2", `"patient":{"reference":"Patient/999"}`))
		def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {"performer:RelatedPerson.patient"}})
		for _, c := range []struct {
			name, performer string
			ok              bool
		}{
			{"the related person of the patient", "RelatedPerson/r1", true},
			{"the related person of another patient", "RelatedPerson/r2", false},
			{"a related person that does not exist", "RelatedPerson/r9", false},
			{"the patient itself is not a related person", "Patient/123", false},
		} {
			got, err := w.compMatch(t, def, "123", "Observation", "o", patientObs("o", "", c.performer))
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
	})
}

// D7: la pertenencia solo considera versiones actuales (R4 §5.6.3.3: «the
// assignment of resources to compartments is only based on the current version
// of any of the resources involved»). Cada salto de un param encadenado se
// resuelve contra el recurso actual: la versión de la referencia se ignora, y
// no hay fallback ni Note. Un Encounter cambió de paciente.
func TestSpecCompartmentCurrentVersionsOnly(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Encounter", "e1", "1", res("Encounter", "e1", `"status":"finished","subject":{"reference":"Patient/1"}`))
		w.add(t, "Encounter", "e1", "2", res("Encounter", "e1", `"status":"finished","subject":{"reference":"Patient/2"}`))
		def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {"encounter:Encounter.subject"}})
		obs := res("Observation", "o", `"status":"final","code":{"text":"x"},"encounter":{"reference":"Encounter/e1/_history/1"}`)
		got1, err1 := w.compMatch(t, def, "1", "Observation", "o", obs)
		got2, err2 := w.compMatch(t, def, "2", "Observation", "o", obs)
		if err1 != nil || err2 != nil || got1 || !got2 {
			t.Errorf("compartment of 1: %v, %v; of 2: %v, %v; want false and true (the current Encounter)", got1, err1, got2, err2)
		}
		if len(w.notes) != 0 {
			t.Errorf("a compartment emitted notes: %+v", w.notes)
		}
		// Una búsqueda con el mismo recorrido, fuera del compartimento, sí respeta la versión.
		for _, c := range []struct {
			patient string
			ok      bool
		}{{"Patient/1", true}, {"Patient/2", false}} {
			got, err := w.match(t, "Observation", "o", obs, nil, nil, "encounter:Encounter.subject", c.patient)
			if err != nil || got != c.ok {
				t.Errorf("a plain chain, %s: %v, %v; want %v (the referenced version)", c.patient, got, err, c.ok)
			}
		}
		// El recurso juzgado es el que se pasa: con el índice de una versión
		// histórica, se juzga esa (la precondición de Match con un compartimento es
		// que `res` sea la actual; quien llama lo garantiza, ADR-012).
		hist := guideDef(guideURL, "Patient", map[string][]string{"Encounter": {"subject"}})
		old := res("Encounter", "e1", `"status":"finished","subject":{"reference":"Patient/1"}`)
		got, err := w.compMatch(t, hist, "1", "Encounter", "e1", old)
		if err != nil || !got {
			t.Errorf("the received index is what is judged: %v, %v", got, err)
		}
	})
}

// R4 §5.6.2 y R4B: «When a patient is linked to another patient, all the
// records associated with the linked patient are in the compartment associated
// with the target of the link». R5: «the records associated with the linked
// patient resource will not be returned as part of the compartment search».
func TestSpecCompartmentLinkedPatients(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		def := compartmentDef(t, v, "patient")
		link := func(to string) string {
			return fmt.Sprintf(`"link":[{"other":{"reference":%q},"type":"seealso"}]`, to)
		}
		// x enlaza a id; y enlaza a x; z enlaza a y.
		w.add(t, "Patient", "x", "", res("Patient", "x", link("Patient/id")))
		w.add(t, "Patient", "y", "", res("Patient", "y", link("Patient/x")))
		obsX := patientObs("ox", "Patient/x", "")
		obsY := patientObs("oy", "Patient/y", "")
		// Los registros del enlazado x, en el compartimento del destino id (R4 y R4B).
		got, err := w.compMatch(t, def, "id", "Observation", "ox", obsX)
		if err != nil || got != !isR5(v) {
			t.Errorf("records of the linked patient in the target's compartment: %v, %v; want %v", got, err, !isR5(v))
		}
		// Un solo nivel («linked to another patient»): los de y no están en el de id.
		got, err = w.compMatch(t, def, "id", "Observation", "oy", obsY)
		if err != nil || got {
			t.Errorf("two links away: %v, %v; want false (a single level)", got, err)
		}
		// ... pero sí en el de x, que es el destino del enlace de y (R4 y R4B).
		got, err = w.compMatch(t, def, "x", "Observation", "oy", obsY)
		if err != nil || got != !isR5(v) {
			t.Errorf("one link away: %v, %v; want %v", got, err, !isR5(v))
		}
		// Sus propios registros nunca necesitan la regla.
		got, err = w.compMatch(t, def, "x", "Observation", "ox", obsX)
		if err != nil || !got {
			t.Errorf("own records: %v, %v", got, err)
		}
		// El que enlaza en sentido contrario no entra: el destino del enlace no hereda los del enlazado.
		got, err = w.compMatch(t, def, "x", "Observation", "oid", patientObs("oid", "Patient/id", ""))
		if err != nil || got {
			t.Errorf("the target's records in the linked patient's compartment: %v, %v", got, err)
		}
		// Sin Resources, la regla no se puede evaluar (R4 y R4B): error, no un false.
		if !isR5(v) {
			e := envFor(t, v, defs)
			q := e.parseQ(t, "Observation", inComp(def, "id"))
			if ok, err := query.Match(e.extract(t, "Observation", obsX), q, query.Identity("Observation", "ox")); ok || !errors.Is(err, query.ErrNoResources) {
				t.Errorf("linked rule without Resources: %v, %v", ok, err)
			}
			// Y un true directo no la necesita.
			qd := e.parseQ(t, "Observation", inComp(def, "x"))
			if ok, err := query.Match(e.extract(t, "Observation", obsX), qd, query.Identity("Observation", "ox")); !ok || err != nil {
				t.Errorf("a direct true does not need Resources: %v, %v", ok, err)
			}
		}
	})
}

// D7: la regla de los enlazados es propia del compartimento Patient núcleo y va
// por su canonical: ni por su Code ni por la forma de sus filas. Una guía que
// copie las filas del compartimento Patient bajo otra URL no la hereda, ni una
// que ponga `Encounter.part-of` en su propia fila.
func TestSpecCompartmentLinkedRuleFollowsTheCanonical(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		core := compartmentDef(t, v, "patient")
		copyDef := core
		copyDef.URL = guideURL
		copyDef.Params = maps.Clone(core.Params)
		w.add(t, "Patient", "x", "", res("Patient", "x", `"link":[{"other":{"reference":"Patient/id"},"type":"seealso"}]`))
		obsX := patientObs("ox", "Patient/x", "")
		got, err := w.compMatch(t, core, "id", "Observation", "ox", obsX)
		if err != nil || got != !isR5(v) {
			t.Errorf("the core Patient compartment: %v, %v; want %v", got, err, !isR5(v))
		}
		got, err = w.compMatch(t, copyDef, "id", "Observation", "ox", obsX)
		if err != nil || got {
			t.Errorf("the same rows under another URL: %v, %v; want false (the rule goes by the canonical)", got, err)
		}
		// Una guía con `Encounter.part-of` en su propia fila no hereda nada.
		w.add(t, "Encounter", "child", "", res("Encounter", "child", `"status":"finished","partOf":{"reference":"Encounter/parent"}`))
		w.add(t, "Encounter", "grandchild", "", res("Encounter", "grandchild", `"status":"finished","partOf":{"reference":"Encounter/child"}`))
		guide := guideDef(guideURL, "Encounter", map[string][]string{"Encounter": {"part-of"}, "Observation": {"encounter"}})
		got, err = w.compMatch(t, guide, "parent", "Encounter", "child", res("Encounter", "child", `"status":"finished","partOf":{"reference":"Encounter/parent"}`))
		if err != nil || !got {
			t.Errorf("a direct part-of: %v, %v", got, err)
		}
		got, err = w.compMatch(t, guide, "parent", "Observation", "o", res("Observation", "o", `"status":"final","code":{"text":"x"},"encounter":{"reference":"Encounter/child"}`))
		if err != nil || got {
			t.Errorf("the records of a part-of child are not inherited: %v, %v", got, err)
		}
		// Una cadena en la propia fila no se puede usar para los enlazados (solo en R4 y R4B).
		bad := core
		bad.Params = maps.Clone(core.Params)
		bad.Params["Patient"] = []string{"link.organization"}
		_, err = query.Parse(defs, nil, "Observation", nil, query.InCompartment(bad, "id"))
		if isR5(v) && err != nil || !isR5(v) && !errors.Is(err, query.ErrInvalidCompartment) {
			t.Errorf("a chained own row: %v (R5 does not use the own row)", err)
		}
	})
}
