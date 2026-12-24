package query_test

import (
	"errors"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Correcciones del code review de la 011a, ronda 2 (plan 011, §6.10 y §6.11).
// Cada esperado sale del texto de la especificación que cita el comentario.

// Hallazgo 1. references.html (R4 y R5): «Canonical references may include a
// fragment when the reference is to a contained resource». La cadena directa
// `questionnaire.status` sigue `#q`; la búsqueda inversa por la misma
// referencia tiene que ver la misma arista.
func TestSpecHasContainedCanonicalFragment(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		js := res("QuestionnaireResponse", "r", `"status":"completed","questionnaire":"#q","contained":[{"resourceType":"Questionnaire","id":"q","status":"active"}]`)
		w.want(t, "reverse by fragment", true, "QuestionnaireResponse", "r", js, "questionnaire._has:QuestionnaireResponse:questionnaire:status", "completed")
		w.want(t, "reverse, another status", false, "QuestionnaireResponse", "r", js, "questionnaire._has:QuestionnaireResponse:questionnaire:status", "stopped")
		w.want(t, "forward chain", true, "QuestionnaireResponse", "r", js, "questionnaire.status", "active")
		other := res("QuestionnaireResponse", "r", `"status":"completed","questionnaire":"#zz","contained":[{"resourceType":"Questionnaire","id":"q","status":"active"}]`)
		w.want(t, "another fragment", false, "QuestionnaireResponse", "r", other, "questionnaire._has:QuestionnaireResponse:questionnaire:status", "completed")
	})
}

// reviewDefs agrega a ServiceRequest un parámetro `owner` que es un
// Patient y a DeviceRequest otro `owner` de fecha: la fila de un compartimento
// por `based-on.owner` tiene una rama que puede llegar al paciente y otra que no.
type reviewDefs struct{ searchindex.Definitions }

func (d reviewDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	s := d.Definitions.SearchParameters(rt)
	sp := searchindex.SearchParameter{Code: "owner", Type: "reference", Targets: []string{"Patient"}, Expression: "ServiceRequest.requester"}
	switch rt {
	case "DeviceRequest":
		sp.Type, sp.Expression, sp.Targets = "date", "DeviceRequest.authoredOn", nil
	case "ServiceRequest":
	default:
		return s
	}
	return append(s, sp)
}

// Hallazgo 2. compartmentdefinition.html: la fila nombra un parámetro o una
// cadena que «refers to the patient»; una rama que no puede referirlo no es parte
// de la pertenencia y no puede rechazar la fila por el tipo de su valor (una
// fecha no lee `Patient/p`).
func TestSpecCompartmentPrunesBeforeValues(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		d := reviewDefs{defs}
		for _, row := range []string{"based-on:ServiceRequest.owner", "based-on.owner"} {
			def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {row}})
			q, err := query.Parse(d, nil, "Observation", nil, query.InCompartment(def, "p"))
			if err != nil {
				t.Errorf("%s: %v", row, err)
				continue
			}
			// Solo la rama de ServiceRequest cuenta.
			if q.Compartment == nil || len(q.Compartment.Filters) != 1 || len(q.Compartment.Filters[0].Chain.Targets) != 1 {
				t.Errorf("%s: the pruned branches are %+v", row, q.Compartment)
			}
		}
		// Una fila donde ninguna rama puede llegar sigue siendo inválida.
		def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {"based-on:DeviceRequest.owner"}})
		if _, err := query.Parse(d, nil, "Observation", nil, query.InCompartment(def, "p")); err == nil {
			t.Error("a row with no branch that reaches the patient was accepted")
		}
	})
}

// Hallazgo 4. Cada hoja de la consulta es dueña de sus listas: cambiar
// Param.Targets de una no cambia la de otra, ni la de otro Parse.
func TestSpecParseLeavesOwnTheirSlices(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Observation", nil, "subject:Patient.organization", "Organization/a", "subject:Patient.organization", "Organization/b")
		a, b := q.Filters[0].Chain.Targets[0].Next.Param, q.Filters[1].Chain.Targets[0].Next.Param
		orig := b.Targets[0]
		a.Targets[0] = "Device"
		if b.Targets[0] != orig {
			t.Errorf("changing one leaf changed the other: %s, want %s", b.Targets[0], orig)
		}
		again := e.parseQ(t, "Observation", nil, "subject:Patient.organization", "Organization/a")
		if got := again.Filters[0].Chain.Targets[0].Next.Param.Targets[0]; got != orig {
			t.Errorf("a later Parse sees %s, want %s", got, orig)
		}
	})
}

// Hallazgo 6. Una fila con un modificador vacío (`subject:`) no es el param
// `subject`: resource.param es un nombre de parámetro o una cadena
// (compartmentdefinition.html), y `:` sin tipo no es parte de ninguno.
func TestSpecCompartmentEmptyTrailingModifier(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, row := range []string{"subject:", "based-on:ServiceRequest.subject:"} {
			def := guideDef(guideURL, "Patient", map[string][]string{"Observation": {row}})
			_, err := query.Parse(defs, nil, "Observation", nil, query.InCompartment(def, "p"))
			if !errors.Is(err, query.ErrInvalidCompartment) {
				t.Errorf("row %q: %v, want ErrInvalidCompartment", row, err)
			}
		}
	})
}
