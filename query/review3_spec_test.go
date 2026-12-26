package query_test

import (
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Correcciones del code review de la 011a, ronda 3 (plan 011, §6.13 y §6.14).
// Cada esperado sale del texto de la especificación que cita el comentario.

// leavesReach dice si todas las hojas de la rama llegan al tipo dado.
func leavesReach(f query.Filter, typ string) bool {
	if f.Chain == nil {
		for _, tg := range f.Param.Targets {
			if tg == typ {
				return true
			}
		}
		return false
	}
	for _, t := range f.Chain.Targets {
		if !leavesReach(t.Next, typ) {
			return false
		}
	}
	return len(f.Chain.Targets) > 0
}

// Hallazgo 1. compartmentdefinition.html: la fila nombra una cadena que «refers
// to the patient»; con tres eslabones, una rama que no llega al dueño no es
// parte de la pertenencia y no rechaza la fila (Observation.based-on puede ser
// una DeviceRequest, cuyo `requester` no lleva a un Patient con médico general).
func TestSpecCompartmentThreeLinkRowPrunesBranches(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		row := "based-on.requester.general-practitioner"
		def := guideDef(guideURL, "Practitioner", map[string][]string{"Observation": {row}})
		q, err := query.Parse(defs, nil, "Observation", nil, query.InCompartment(def, "dr"))
		if err != nil {
			t.Fatalf("%s: %v", row, err)
		}
		f := q.Compartment.Filters[0]
		if f.Chain == nil || len(f.Chain.Targets) == 0 || !leavesReach(f, "Practitioner") {
			t.Errorf("the surviving branches do not all reach Practitioner: %+v", f)
		}
		// Una fila donde ninguna rama llega al dueño sigue siendo inválida.
		none := guideDef(guideURL, "Group", map[string][]string{"Observation": {row}})
		_, err = query.Parse(defs, nil, "Observation", nil, query.InCompartment(none, "g"))
		if !errors.Is(err, query.ErrInvalidCompartment) {
			t.Errorf("a row with no branch that reaches the owner: %v", err)
		}
	})
}

// Hallazgo 2. R5 §2.1.3.0.10: `#` es el recurso contenedor. Como último
// eslabón de una fila encadenada, leído desde un contenido, es la identidad del
// contenedor (tipo e id); `#x` es un hermano contenido y no es un recurso del
// servidor, así que nunca es el dueño.
func TestSpecCompartmentContainerRefIsContainerIdentity(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		def := guideDef(guideURL, "RelatedPerson", map[string][]string{"Observation": {"performer:RelatedPerson.patient.link"}})
		obs := patientObs("o", "", "RelatedPerson/r")
		cases := []struct {
			name string
			body string
			want bool
		}{
			{"container ref", `"contained":[{"resourceType":"Patient","id":"p","link":[{"other":{"reference":"#"},"type":"seealso"}]}],"patient":{"reference":"#p"}`, true},
			{"sibling ref", `"contained":[{"resourceType":"Patient","id":"p","link":[{"other":{"reference":"#x"},"type":"seealso"}]},{"resourceType":"Patient","id":"x"}],"patient":{"reference":"#p"}`, false},
		}
		for _, c := range cases {
			w := newWorld(t, envFor(t, v, defs))
			w.add(t, "RelatedPerson", "r", "", res("RelatedPerson", "r", c.body))
			got, err := w.compMatch(t, def, "r", "Observation", "o", obs)
			if err != nil || got != c.want {
				t.Errorf("%s: got %v, %v; want %v", c.name, got, err, c.want)
			}
			// Otro dueño: el contenedor es r, no q.
			got, err = w.compMatch(t, def, "q", "Observation", "o", patientObs("o", "", "RelatedPerson/q"))
			if err != nil || got {
				t.Errorf("%s, another owner: got %v, %v", c.name, got, err)
			}
		}
		// Control: con recursos separados, la misma arista.
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "q", "", res("Patient", "q", `"link":[{"other":{"reference":"RelatedPerson/r"},"type":"seealso"}]`))
		w.add(t, "RelatedPerson", "r", "", res("RelatedPerson", "r", `"patient":{"reference":"Patient/q"}`))
		if got, err := w.compMatch(t, def, "r", "Observation", "o", obs); err != nil || !got {
			t.Errorf("control: got %v, %v", got, err)
		}
	})
}

// Hallazgo 3. Parse se queda con su propia copia de la definición: cambiar el
// mapa de quien llama después de Parse no cambia una consulta ya validada. En
// R4 y R4B, los enlazados se buscan por el param de la fila del propio C (R4
// §5.6.3.3), que Match lee de la definición.
func TestSpecCompartmentDefinitionIsCopiedByParse(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		link := fmt.Sprintf(`"link":[{"other":{"reference":%q},"type":"seealso"}]`, "Patient/id")
		w.add(t, "Patient", "x", "", res("Patient", "x", link))
		def := compartmentDef(t, v, "patient")
		def.Params = maps.Clone(def.Params)
		q := w.e.parseQ(t, "Observation", inComp(def, "id"))
		def.Params["Patient"] = nil
		got, err := w.run(t, w.e.extract(t, "Observation", patientObs("ox", "Patient/x", "")), "Observation", "ox", q)
		if err != nil || !got {
			t.Errorf("mutating the caller's map after Parse changed the result: %v, %v", got, err)
		}
	})
}
