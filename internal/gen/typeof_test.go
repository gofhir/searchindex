package gen

import (
	"slices"
	"testing"
)

// TestTypeOf: el tipo de cada ubicación sale de las StructureDefinition de
// las tres versiones (casos a mano; los tipos son los de las páginas de cada
// recurso, iguales en R4, R4B y R5 salvo donde se indica).
func TestTypeOf(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		g := loadGen(t, dir, p)
		obs := map[string]any{"resourceType": "Observation",
			"code":          map[string]any{"coding": []any{map[string]any{"code": "x"}}},
			"valueQuantity": map[string]any{"value": 1},
			"component":     []any{map[string]any{"code": map[string]any{}}},
			"contained":     []any{map[string]any{"resourceType": "Patient", "contact": []any{map[string]any{"telecom": []any{map[string]any{}}}}}},
		}
		cm := map[string]any{"resourceType": "ConceptMap", "group": []any{map[string]any{"element": []any{map[string]any{"code": "a"}}}}}
		q := map[string]any{"resourceType": "Questionnaire", "item": []any{map[string]any{"item": []any{map[string]any{}}}}}
		cases := []struct {
			res  map[string]any
			loc  string
			want string
		}{
			{obs, "Observation.code", "CodeableConcept"},
			{obs, "Observation.code.coding[0]", "Coding"},
			{obs, "Observation.code.coding[0].code", "code"},
			{obs, "Observation.valueQuantity", "Quantity"},
			{obs, "Observation.component[0]", "BackboneElement"},
			{obs, "Observation.component[0].code", "CodeableConcept"},
			{obs, "Observation.contained[0].contact[0].telecom[0]", "ContactPoint"},
			{obs, "Observation.contained", "Resource"},
			{obs, "Observation.contained[0]", "Patient"},
			{cm, "ConceptMap.group[0].element[0]", "BackboneElement"},
			{cm, "ConceptMap.group[0].element[0].code", "code"},
			{q, "Questionnaire.item[0].item[0]", "BackboneElement"}, // contentReference
			{obs, "Observation.nothing", ""},
			{obs, "Patient.code", ""},
		}
		for _, c := range cases {
			if got := g.TypeOf(c.res, c.loc); got != c.want {
				t.Errorf("%s: TypeOf(%s) = %q, want %q", p.FHIRVersion, c.loc, got, c.want)
			}
		}
	}
}

// TestTypeOfMatchesGeneratedLeaves: en todas las instancias de las tres
// versiones, el tipo que TypeOf resuelve para cada hoja es el Type con que el
// constructor la escribió. Son dos caminos independientes: el constructor
// elige el tipo al llenar y TypeOf lo relee de la instancia ya escrita.
func TestTypeOfMatchesGeneratedLeaves(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			leaves, bad := 0, 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					for _, n := range in.Nodes {
						leaves++
						if got := g.TypeOf(in.Resource, n.Location); got != n.Type {
							bad++
							if bad <= 10 {
								t.Errorf("%s: TypeOf(%s) = %q, the builder wrote %q", in.Name, n.Location, got, n.Type)
							}
						}
					}
				}
			}
			if leaves == 0 {
				t.Fatal("no leaves")
			}
			t.Logf("%d leaves, %d with another type", leaves, bad)
		})
	}
}

// TestElementTypes: los tipos declarados de una ruta, leídos a mano de las
// StructureDefinition de cada versión (plan 002, ronda 1 del review).
func TestElementTypes(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		g := loadGen(t, dir, p)
		for _, c := range []struct {
			path string
			want []string
		}{
			{"Patient.birthDate", []string{"date"}},
			// Un [x] se nombra sin sufijo, como en FHIRPath.
			{"Observation.effective", []string{"dateTime", "Period", "Timing", "instant"}},
			{"Composition.event.period", []string{"Period"}},
			// Un tipo complejo cambia de StructureDefinition.
			{"Observation.code.coding", []string{"Coding"}},
			// contentReference: Questionnaire.item.item es otro item.
			{"Questionnaire.item.item.linkId", []string{"string"}},
			{"Questionnaire.item.item", []string{"BackboneElement"}},
			{"Observation.nothing", nil},
			{"Nothing.at.all", nil},
			// Un [x] en medio de la ruta necesita un filtro de tipo.
			{"Observation.value.unit", nil},
		} {
			if got := g.ElementTypes(c.path); !slices.Equal(got, c.want) {
				t.Errorf("%s: ElementTypes(%s) = %v, want %v", p.Core, c.path, got, c.want)
			}
		}
	}
}
