package query_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Recursos contenidos (plan 011a, D5b y D6): R4 §3.1.1.5.5 «A chained condition
// will be evaluated inside contained resources» y R5 §3.2.1.7.8.4 «chained
// parameters will be evaluated inside contained resources». Desde un contenido,
// `#` es el contenedor y `#x` un hermano (R5 §2.1.3.0.10, References).

// medReq arma una MedicationRequest cuyo medication es el contenido #m1; R5 lo
// declara como CodeableReference y R4 y R4B como medicationReference.
func medReq(v ver, id string, contained ...string) string {
	med := `"medicationReference":{"reference":"#m1"}`
	if isR5(v) {
		med = `"medication":{"reference":{"reference":"#m1"}}`
	}
	body := `"status":"active","intent":"order",` + med
	if len(contained) > 0 {
		body += `,"contained":[`
		for i, c := range contained {
			if i > 0 {
				body += ","
			}
			body += c
		}
		body += `]`
	}
	return res("MedicationRequest", id, body)
}

// medication arma el Medication contenido con un ingrediente (R4: item[x]; R5:
// item es un CodeableReference).
func medication(v ver, id, code string) string {
	coding := fmt.Sprintf(`{"coding":[{"system":"http://example.org/ingredient","code":%q}]}`, code)
	item := `"itemCodeableConcept":` + coding
	if isR5(v) {
		item = `"item":{"concept":` + coding + `}`
	}
	return fmt.Sprintf(`{"resourceType":"Medication","id":%q,"ingredient":[{%s}]}`, id, item)
}

// El ejemplo de la especificación, en las dos versiones:
// `MedicationRequest?medication.ingredient-code=abc` devuelve la
// MedicationRequest cuyo Medication contenido tiene ese ingrediente. Dos
// contenedores repiten el id #m1 y solo uno tiene el ingrediente: cada
// referencia se resuelve en su contenedor. El contenido mismo no es resultado.
func TestSpecContainedChain(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		withAbc := medReq(v, "r1", medication(v, "m1", "abc"))
		withXyz := medReq(v, "r2", medication(v, "m1", "xyz"))
		dangling := medReq(v, "r3") // #m1 sin contenido
		for _, c := range []struct {
			name, js string
			ok       bool
		}{{"the ingredient is abc", withAbc, true}, {"another container, the same #m1, another ingredient", withXyz, false}, {"dangling #m1", dangling, false}} {
			// Sin WithResources: un recorrido solo por contenidos no necesita Resources.
			got, err := e.match(t, "MedicationRequest", c.js, "medication.ingredient-code", "abc")
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
		// Con :Type y un OR en el último eslabón.
		for _, key := range []string{"medication:Medication.ingredient-code", "medication.ingredient-code"} {
			if got, err := e.match(t, "MedicationRequest", withAbc, key, "zzz,abc"); err != nil || !got {
				t.Errorf("%s with OR: %v, %v", key, got, err)
			}
		}
		// No hay Resources y el índice se sigue juzgando: nunca se llamó a Get.
		w := newWorld(t, e)
		if got, err := w.match(t, "MedicationRequest", "r1", withAbc, nil, nil, "medication.ingredient-code", "abc"); err != nil || !got {
			t.Errorf("with Resources: %v, %v", got, err)
		}
		if gets, refs := w.spy.calls(); gets != 0 || refs != 0 {
			t.Errorf("a path through contained resources called Resources %d/%d times", gets, refs)
		}
	})
}

// D5b: «desde un contenido, `#` es el contenedor y `#x` un hermano». Un
// RelatedPerson contenedor con un Patient contenido #p que apunta de vuelta con
// `#` (link.other) y a un Organization hermano #org.
func TestSpecContainedSiblingAndContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		related := func(id, orgName string) string {
			return res("RelatedPerson", id, `"patient":{"reference":"#p"},"name":[{"family":"Rel"}],"contained":[`+
				`{"resourceType":"Patient","id":"p","managingOrganization":{"reference":"#org"},"link":[{"other":{"reference":"#"},"type":"seealso"}]},`+
				fmt.Sprintf(`{"resourceType":"Organization","id":"org","name":%q}]`, orgName))
		}
		a, b := related("r1", "Sibling"), related("r2", "Other")
		for _, c := range []struct {
			name, js, key, value string
			ok                   bool
		}{
			{"a sibling of the contained", a, "patient.organization.name", "Sibling", true},
			{"a sibling in another container", b, "patient.organization.name", "Sibling", false},
			{"the other container's own sibling", b, "patient.organization.name", "Other", true},
			{"the container from a contained (#)", a, "patient.link:RelatedPerson.name", "Rel", true},
			{"the container, another name", a, "patient.link:RelatedPerson.name", "Zed", false},
			{"the container, untyped", a, "patient.link.name", "Rel", true},
		} {
			got, err := e.match(t, "RelatedPerson", c.js, c.key, c.value)
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
	})
}

// D5b, índices viejos: un Result guardado antes del 011 no trae Contained ni
// ContainedIndexed. Sin ContainedIndexed, `#id` es indeterminado y nunca un
// false (un Result sin contenidos indexados no prueba que no los haya); con
// ContainedIndexed y sin ese id, una referencia colgante (false).
func TestSpecContainedOldIndex(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		r := e.extract(t, "MedicationRequest", medReq(v, "r1", medication(v, "m1", "abc")))
		if !r.ContainedIndexed || len(r.Contained) != 1 {
			t.Fatalf("the new Result: indexed %v, %d contained", r.ContainedIndexed, len(r.Contained))
		}
		q := e.parseQ(t, "MedicationRequest", nil, "medication.ingredient-code", "abc")
		old := r
		old.Contained, old.ContainedIndexed = nil, false
		if ok, err := query.Match(old, q); ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("an old index: %v, %v; want ErrIndeterminate", ok, err)
		}
		// Un Result viejo sin referencias a contenidos no se ve afectado.
		plain := e.extract(t, "MedicationRequest", res("MedicationRequest", "r9", `"status":"active","intent":"order"`))
		plain.Contained, plain.ContainedIndexed = nil, false
		if ok, err := query.Match(plain, q); ok || err != nil {
			t.Errorf("an old index without contained references: %v, %v", ok, err)
		}
		// Indexado y sin ese id: colgante.
		fresh := r
		fresh.Contained = nil
		if ok, err := query.Match(fresh, q); ok || err != nil {
			t.Errorf("indexed, no such contained: %v, %v", ok, err)
		}
		// Un true seguro gana al indeterminado: otro camino por un servidor.
		w := newWorld(t, e)
		w.add(t, "Medication", "mx", "", medication(v, "mx", "abc"))
		two := medReq(v, "r5", medication(v, "m1", "abc"))
		if ok, err := w.match(t, "MedicationRequest", "r5", two, nil, nil, "medication.ingredient-code", "abc"); err != nil || !ok {
			t.Errorf("sanity: %v, %v", ok, err)
		}
	})
}

// D6: un _has sobre un destino contenido no llama a Referencing: un contenido no
// tiene identidad en el servidor, y `Patient/p` sería otro recurso. Solo cuentan
// las referencias dentro del mismo contenedor (el contenedor y sus hermanos).
func TestSpecContainedHas(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		// Un Group del servidor que referencia a un Patient/p suelto: no es el #p contenido.
		w.add(t, "Group", "102", "", res("Group", "102", `"type":"person","actual":true,"member":[{"entity":{"reference":"Patient/p"}}]`))
		w.add(t, "Patient", "p", "", res("Patient", "p", ""))
		group := func(id string) string {
			return fmt.Sprintf(`{"resourceType":"Group","id":%q,"type":"person","actual":true,"member":[{"entity":{"reference":"#p"}}]}`, id)
		}
		enc := func(id string, contained ...string) string {
			body := `"status":"finished","subject":{"reference":"#p"},"contained":[{"resourceType":"Patient","id":"p"}`
			for _, c := range contained {
				body += "," + c
			}
			return res("Encounter", id, body+`]`)
		}
		const key = "subject._has:Group:member:_id"
		// La forma mixta de R5 (y las demás versiones: Encounter.subject apunta a Group y a Patient).
		for _, c := range []struct {
			name, js, value string
			ok              bool
		}{
			{"the loose Group/102 references Patient/p, not #p", enc("e1"), "102", false},
			{"a sibling Group #g references #p", enc("e2", group("g")), "g", true},
			{"a sibling Group, another id", enc("e3", group("g")), "other", false},
		} {
			got, err := w.match(t, "Encounter", c.js[len(`{"resourceType":"Encounter","id":"`):len(`{"resourceType":"Encounter","id":"`)+2], c.js, nil, nil, key, c.value)
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
		if _, refs := w.spy.calls(); refs != 0 {
			t.Errorf("Referencing was called %d times for a contained target", refs)
		}
		// Sin Resources ni Identity el camino por contenidos tampoco los necesita.
		r := e.extract(t, "Encounter", enc("e2", group("g")))
		if ok, err := query.Match(r, e.parseQ(t, "Encounter", nil, key, "g")); err != nil || !ok {
			t.Errorf("without Resources or Identity: %v, %v", ok, err)
		}
	})
}

// Un destino del servidor tiene sus propios contenidos: se resuelven en él, no en
// el recurso de afuera.
func TestSpecContainedOfAServerTarget(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "Patient", "1", "", res("Patient", "1", `"managingOrganization":{"reference":"#org"},"contained":[{"resourceType":"Organization","id":"org","name":"Inner"}]`))
		obs := res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"Patient/1"},"contained":[{"resourceType":"Organization","id":"org","name":"Outer"}]`)
		w.want(t, "the target's own #org", true, "Observation", "o", obs, "subject:Patient.organization.name", "inner")
		w.want(t, "not the outer #org", false, "Observation", "o", obs, "subject:Patient.organization.name", "outer")
	})
}
