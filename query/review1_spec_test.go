package query_test

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Correcciones del code review de la 011a, ronda 1 (plan 011, §6.7 y §6.8). Cada
// esperado sale del texto de la especificación que cita el comentario, no de
// correr Match.

// reaches dice si un parámetro de referencia de un tipo puede apuntar a target.
func reaches(defs searchindex.Definitions, rt, code, target string) bool {
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Code == code {
			return slices.Contains(sp.Targets, target)
		}
	}
	return false
}

// Hallazgo 1. compartmentdefinition.html: «A resource is in this compartment if
// the nominated search parameter (or chain) refers to the patient resource that
// defines the compartment». Una cadena sin tipo sigue varios destinos; solo
// cuentan las ramas cuya referencia final puede apuntar al paciente. Un
// DeviceRequest cuyo requester (que no puede ser un Patient) es Patient/123 no
// habilita la rama de ServiceRequest.
func TestSpecCompartmentChainedBranches(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		if !reaches(defs, "ServiceRequest", "requester", "Patient") {
			t.Skipf("%s: ServiceRequest.requester does not reference Patient", v.name)
		}
		devReaches := reaches(defs, "DeviceRequest", "requester", "Patient")
		w.add(t, "ServiceRequest", "sr", "", res("ServiceRequest", "sr", `"status":"active","intent":"order","subject":{"reference":"Patient/x"},"requester":{"reference":"Patient/123"}`))
		w.add(t, "DeviceRequest", "dr", "", res("DeviceRequest", "dr", `"status":"active","intent":"order","requester":{"reference":"Patient/123"}`))
		def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {"based-on.requester"}})
		obs := func(basedOn string) string {
			return res("Observation", "o", `"status":"final","code":{"text":"x"},"basedOn":[{"reference":"`+basedOn+`"}]`)
		}
		q, err := query.Parse(defs, nil, "Observation", nil, query.InCompartment(def, "123"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range q.Compartment.Filters {
			for _, ty := range targetTypes(f) {
				if !reaches(defs, ty, "requester", "Patient") {
					t.Errorf("the branch %s cannot reference Patient and is in the compartment", ty)
				}
			}
		}
		for _, c := range []struct {
			name, ref string
			ok        bool
		}{
			{"a branch that reaches the patient", "ServiceRequest/sr", true},
			{"a branch that cannot reach the patient", "DeviceRequest/dr", devReaches},
		} {
			got, err := w.compMatch(t, def, "123", "Observation", "o", obs(c.ref))
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
	})
}

// Hallazgo 1. `resource.param` es «Search Parameter Name, or chained
// parameters» (compartmentdefinition.html): una fila con un modificador en su
// último eslabón no es válida (`subject:text`, `subject:Patient`).
func TestSpecCompartmentRowWithModifier(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, row := range []string{"subject:text", "subject:Patient", "subject:missing", "subject:identifier"} {
			def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {row}})
			q, err := query.Parse(defs, nil, "Observation", nil, query.InCompartment(def, "123"))
			if !errors.Is(err, query.ErrInvalidCompartment) {
				t.Errorf("%s: %v (compartment %+v), want ErrInvalidCompartment", row, err, q.Compartment)
			}
		}
	})
}

// Hallazgo 2. R4 §5.6.3.3: «the assignment of resources to compartments is only
// based on the current version of any of the resources involved». Una
// referencia versionada a Patient/p es del compartimento de Patient/p: se compara
// tipo e id, en todas las versiones (en R4 y R4B una búsqueda sin versión no
// casa con una referencia versionada, pero la pertenencia no es esa búsqueda).
func TestSpecCompartmentVersionedReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		def := compartmentDef(t, v, "patient")
		for _, c := range []struct {
			name, subject string
			ok            bool
		}{
			{"versioned", "Patient/p/_history/1", true},
			{"versioned, another number", "Patient/p/_history/7", true},
			{"another patient, versioned", "Patient/q/_history/1", false},
			{"another type, versioned", "Group/p/_history/1", false},
		} {
			got, err := w.compMatch(t, def, "p", "Observation", "o", patientObs("o", c.subject, ""))
			if err != nil || got != c.ok {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.ok)
			}
		}
	})
}

// Hallazgo 3. «The outcome of a compartment search is the same as the equivalent
// normal search … Whether the patient doesn't exist, or the user has no access
// to the patient, both these searches return an empty bundle» (R4 §5.6.3.3, R5
// §5.7.4.4). Match solo mira las referencias: que el dueño exista y sea
// accesible lo comprueba el núcleo antes de juzgar. Fija lo que hace Match, que
// el núcleo no debe dar por hecho.
func TestSpecCompartmentOwnerIsNotChecked(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		def := compartmentDef(t, v, "patient")
		// Patient/333 no está en el mundo.
		got, err := w.compMatch(t, def, "333", "Condition", "c", res("Condition", "c", `"subject":{"reference":"Patient/333"}`))
		if err != nil || !got {
			t.Errorf("an absent owner: %v, %v; Match judges the references, the core checks the owner", got, err)
		}
		if gets, _ := w.spy.calls(); gets != 0 {
			t.Errorf("Match looked the owner up (%d Get calls)", gets)
		}
	})
}

// Hallazgo 4. R5 §5.7.4.3: «A compartment implicitly always includes the
// resource that is a 'root' of the compartment». El compartimento Device de R5
// no tiene fila para Device; el recurso Device/d es de su propio compartimento
// aunque no la tenga. R4 y R4B no tienen ese texto: ahí manda la fila.
func TestSpecCompartmentImplicitRootR5(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		def := compartmentDef(t, v, "device")
		hasRow := len(def.Params["Device"]) > 0
		q, err := query.Parse(defs, nil, "Device", nil, query.InCompartment(def, "d"))
		if !isR5(v) && !hasRow {
			if !errors.Is(err, query.ErrNotInCompartment) {
				t.Errorf("%s: a root without a row: %v, want ErrNotInCompartment", v.name, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			id string
			ok bool
		}{{"d", true}, {"other", false}} {
			got, err := w.run(t, e.extract(t, "Device", res("Device", c.id, "")), "Device", c.id, q)
			if err != nil || got != c.ok {
				t.Errorf("Device/%s in Device/d: %v, %v; want %v", c.id, got, err, c.ok)
			}
		}
	})
}

// Hallazgo 5. R5 §2.1.3.0.10 (references.html): una referencia `#x` dentro de un
// recurso contenido nombra a otro contenido del mismo contenedor. El contenido
// se indexa con ellos (`#`, el contenedor, se prueba en la extracción:
// TestExtractContainedSiblings).
func TestSpecContainedSiblings(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		// Un hermano: Encounter.subject es `#p`, y `encounter.patient` lo filtra por tipo.
		sib := res("Observation", "o", `"status":"final","code":{"text":"x"},"encounter":{"reference":"#e"},"contained":[{"resourceType":"Patient","id":"p","active":true},{"resourceType":"Encounter","id":"e","status":"finished","subject":{"reference":"#p"}}]`)
		w.want(t, "a sibling by type", true, "Observation", "o", sib, "encounter.patient.active", "true")
		w.want(t, "a sibling by type, not active", false, "Observation", "o", sib, "encounter.patient.active", "false")
		// Un id que no está entre los contenidos no se resuelve: sin destino.
		dangling := res("Observation", "o", `"status":"final","code":{"text":"x"},"encounter":{"reference":"#e"},"contained":[{"resourceType":"Encounter","id":"e","status":"finished","subject":{"reference":"#nope"}}]`)
		w.want(t, "a dangling sibling", false, "Observation", "o", dangling, "encounter.patient.active", "true")
	})
}

// Hallazgo 6. references.html (R4 y R5): «Canonical references may include a
// fragment when the reference is to a contained resource». Un `#q` canonical se
// sigue como un contenido; con un índice anterior al 011 (sin ContainedIndexed)
// no se sabe, y es ErrIndeterminate, nunca un false. Un canonical por URL hacia
// un recurso del servidor no se sigue (ADR-012): la cadena no lo encuentra.
func TestSpecContainedCanonicalFragment(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		js := res("QuestionnaireResponse", "r", `"status":"completed","questionnaire":"#q","contained":[{"resourceType":"Questionnaire","id":"q","status":"active"}]`)
		w.want(t, "fresh, active", true, "QuestionnaireResponse", "r", js, "questionnaire.status", "active")
		w.want(t, "fresh, retired", false, "QuestionnaireResponse", "r", js, "questionnaire.status", "retired")
		q := e.parseQ(t, "QuestionnaireResponse", nil, "questionnaire.status", "active")
		r := e.extract(t, "QuestionnaireResponse", js)
		r.Contained, r.ContainedIndexed = nil, false
		if got, err := query.Match(r, q); !errors.Is(err, query.ErrIndeterminate) || got {
			t.Errorf("an index without contained resources: %v, %v; want false and ErrIndeterminate", got, err)
		}
		// Por URL: aunque el recurso exista en el servidor, no se sigue.
		w.add(t, "Questionnaire", "q", "", res("Questionnaire", "q", `"status":"active","url":"http://example.org/Questionnaire/q"`))
		byURL := res("QuestionnaireResponse", "r", `"status":"completed","questionnaire":"http://example.org/Questionnaire/q"`)
		w.want(t, "a canonical by URL is not followed", false, "QuestionnaireResponse", "r", byURL, "questionnaire.status", "active")
	})
}

// Hallazgo 7. json.html: una clave del JSON puede ir con un escape («cont\u0061ined»
// es `contained`). El atajo de bytes no la ve; el contenedor no puede quedar
// marcado como indexado sin sus contenidos.
func TestSpecContainedEscapedKey(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		js := res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"#p"},"cont\u0061ined":[{"resourceType":"Patient","id":"p","active":true}]`)
		w.want(t, "an escaped key", true, "Observation", "o", js, "subject:Patient.active", "true")
	})
}

// Hallazgo 8. Un recurso contenido que se refiere a sí mismo (Patient.link.other
// = `#p`) es un referente de sí mismo: `_has` sobre el contenido lo cuenta
// como candidato (references.html: `#id` nombra al contenido).
func TestSpecHasContainedSelfReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		js := res("Observation", "o", `"status":"final","code":{"text":"x"},"subject":{"reference":"#p"},"contained":[{"resourceType":"Patient","id":"p","active":true,"link":[{"other":{"reference":"#p"},"type":"seealso"}]}]`)
		w.want(t, "itself", true, "Observation", "o", js, "subject:Patient._has:Patient:link:active", "true")
		w.want(t, "itself, not active", false, "Observation", "o", js, "subject:Patient._has:Patient:link:active", "false")
	})
}

// Hallazgo 9. Una identidad sin tipo o sin id no es una identidad (un recurso
// del servidor es `Type/id`, R4 http.html): un _has, un compartimento o un
// `{def}` dan ErrNoIdentity.
func TestSpecIdentityNeedsTypeAndID(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		has := e.parseQ(t, "Patient", nil, "_has:Observation:subject:status", "final")
		comp := e.parseQ(t, "Patient", inComp(compartmentDef(t, v, "patient"), "p"))
		for _, c := range []struct{ name, rt, id string }{
			{"empty id", "Patient", ""},
			{"empty type", "", "p"},
			{"both empty", "", ""},
		} {
			for name, q := range map[string]query.Query{"_has": has, "compartment": comp} {
				r := e.extract(t, "Patient", res("Patient", "p", ""))
				got, err := query.Match(r, q, query.Identity(c.rt, c.id), query.WithResources(w.spy))
				if !errors.Is(err, query.ErrNoIdentity) {
					t.Errorf("%s with %s: %v, %v; want ErrNoIdentity", name, c.name, got, err)
				}
			}
		}
	})
}

// Hallazgo 13. `subject:.active` no tiene tipo tras los dos puntos: R4
// §3.1.1.4.15 («[parameter]:[type].[chained parameter]») exige un tipo.
func TestSpecChainEmptyTypeModifier(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, key := range []string{"subject:.active", "subject:.subject:.active"} {
			q, err := query.Parse(defs, nil, "Observation", []query.Param{{Key: key, Value: "true"}})
			if !errors.Is(err, query.ErrInvalidModifier) {
				t.Errorf("%s: %v (filters %d), want ErrInvalidModifier", key, err, len(q.Filters))
			}
		}
	})
}

// countingDefs cuenta cuántas veces se piden los parámetros de cada tipo.
type countingDefs struct {
	searchindex.Definitions
	mu    *sync.Mutex
	calls map[string]int
}

func (d countingDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	d.mu.Lock()
	d.calls[rt]++
	d.mu.Unlock()
	return d.Definitions.SearchParameters(rt)
}

// Hallazgo 12. Las Definitions copian los parámetros de un tipo en cada llamada;
// una cadena con muchos destinos pedía los de cada tipo una vez por eslabón.
// Parse los lee una vez por tipo (BenchmarkParseChainWide mide el costo).
func TestParseReadsEachTypeOnce(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		cd := countingDefs{Definitions: defs, mu: &sync.Mutex{}, calls: map[string]int{}}
		_, err := query.Parse(cd, nil, "Observation", []query.Param{
			{Key: "subject.organization.name", Value: "x"},
			{Key: "subject:Patient._has:Observation:subject:status", Value: "final"},
			{Key: "performer.organization.name", Value: "x"},
		})
		if err != nil {
			t.Fatal(err)
		}
		for rt, n := range cd.calls {
			if n != 1 {
				t.Errorf("%s: SearchParameters called %d times in one Parse", rt, n)
			}
		}
	})
}
