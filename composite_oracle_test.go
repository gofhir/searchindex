package searchindex_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex/internal/gen"
)

// brokenChoiceModel pierde la navegación de Observation.component.value[x]:
// un defecto que producción y oráculo comparten, porque los dos seleccionan
// con fhirpath y el modelo (sonda del review, plan 004 §6.1, R1-4).
type brokenChoiceModel struct {
	fhirpath.Model
	fhirpath.ElementOrder
}

func (m brokenChoiceModel) TypeOf(path string) string {
	if path == "Observation.component.valueQuantity" || path == "Observation.component.value" {
		return "string"
	}
	return m.Model.TypeOf(path)
}

func (m brokenChoiceModel) ChoiceTypes(path string) []string {
	if path == "Observation.component.value" {
		return nil
	}
	return m.Model.ChoiceTypes(path)
}

// TestLocationsUnder: un valor del componente cuenta solo si gen lo puso
// bajo su elemento; el mismo texto en el elemento vecino no basta.
func TestLocationsUnder(t *testing.T) {
	lv := newLeaves([]gen.Node{
		{Location: "Observation.component[1].valueString", Type: "string", Value: "x"},
		{Location: "Observation.component[0].valueInteger", Type: "integer", Value: "1"},
		{Location: "Observation.component[0].code.text", Type: "string", Value: "1"},
	})
	if got := lv.locationsUnder(types.NewString("x"), "Observation.component[0]"); len(got) != 0 {
		t.Errorf("a sibling's leaf counted: %v", got)
	}
	if got := lv.locationsUnder(types.NewString("x"), "Observation.component[1]"); !slices.Equal(got, []string{"Observation.component[1].valueString"}) {
		t.Errorf("own leaf: %v", got)
	}
	// Un objeto cuenta por su ubicación: el valueQuantity del elemento vecino
	// no está bajo component[0] (Fable, ronda 2: O2).
	doc := fhirpath.MustNewDocument([]byte(obsWith(`,"component":[` + bpComponent("A", "1") + `,` + bpComponent("B", "2") + `]`)))
	qs, err := doc.Evaluate("Observation.component[1].value")
	if err != nil || len(qs) != 1 {
		t.Fatalf("component[1].value: %v %v", qs, err)
	}
	withQuantity := newLeaves([]gen.Node{{Location: "Observation.component[1].valueQuantity.value", Type: "decimal", Value: "2"}})
	if got := withQuantity.locationsUnder(qs[0], "Observation.component[0]"); len(got) != 0 {
		t.Errorf("a sibling's object counted: %v", got)
	}
	if got := withQuantity.locationsUnder(qs[0], "Observation.component[1]"); len(got) != 1 {
		t.Errorf("own object: %v", got)
	}
	// El tipo de fhirpath elige entre hojas con el mismo texto.
	if got := lv.locationsUnder(types.NewString("1"), "Observation.component[0]"); !slices.Equal(got, []string{"Observation.component[0].code.text"}) {
		t.Errorf("typed leaf: %v", got)
	}
}

// missingElementModel pierde Observation.component entero, en los dos lados
// (sonda de la ronda 2 del review, plan 004 §6.4, R2-3).
type missingElementModel struct {
	fhirpath.Model
	fhirpath.ElementOrder
}

func (m missingElementModel) TypeOf(path string) string {
	if path == "Observation.component" {
		return ""
	}
	return m.Model.TypeOf(path)
}

func (m missingElementModel) ChoiceTypes(path string) []string {
	if path == "Observation.component" {
		return []string{"Quantity"}
	}
	return m.Model.ChoiceTypes(path)
}

// TestCompositeOracleSeesMissingElement: si fhirpath no selecciona un
// elemento que gen escribió en el camino del composite, el oráculo no da por
// buena la falta de su tupla.
func TestCompositeOracleSeesMissingElement(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			sp := spByCode(t, defs, "Observation", "component-code-value-quantity")
			raw := obsWith(`,"component":[` + bpComponent("8480-6", "120") + `]`)
			lv := newLeaves([]gen.Node{
				{Location: "Observation.component[0].code.coding[0].system", Type: "uri", Value: loinc},
				{Location: "Observation.component[0].code.coding[0].code", Type: "code", Value: "8480-6"},
				{Location: "Observation.component[0].valueQuantity.value", Type: "decimal", Value: "120"},
			})
			run := oracleRun{defs: defs, v: v, cache: fhirpath.NewExpressionCache(64)}
			run.v.model = missingElementModel{v.model, v.model.(fhirpath.ElementOrder)}
			x, ok := run.expectedComposite(lv, fhirpath.MustNewDocument([]byte(raw)), sp)
			if !ok || !strings.Contains(x.invalid, "did not select the element") {
				t.Errorf("missing element not seen: %+v", x)
			}
		})
	}
}

// TestCompositeOracleSeesSharedNavigation: con la navegación rota en los dos
// lados, el oráculo no da la tupla vacía por buena; las hojas de gen bajo el
// elemento lo delatan (plan 004 §6.2, decisión del usuario sobre R1-4).
func TestCompositeOracleSeesSharedNavigation(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			sp := spByCode(t, defs, "Observation", "component-code-value-quantity")
			raw := obsWith(`,"component":[` + bpComponent("8480-6", "120") + `]`)
			lv := newLeaves([]gen.Node{
				{Location: "Observation.component[0].code.coding[0].system", Type: "uri", Value: loinc},
				{Location: "Observation.component[0].code.coding[0].code", Type: "code", Value: "8480-6"},
				{Location: "Observation.component[0].valueQuantity.value", Type: "decimal", Value: "120"},
				{Location: "Observation.component[0].valueQuantity.system", Type: "uri", Value: ucumSystem},
				{Location: "Observation.component[0].valueQuantity.code", Type: "code", Value: "mm[Hg]"},
			})
			run := oracleRun{defs: defs, v: v, cache: fhirpath.NewExpressionCache(64)}
			x, ok := run.expectedComposite(lv, fhirpath.MustNewDocument([]byte(raw)), sp)
			if !ok || x.invalid != "" || len(x.entries) != 1 {
				t.Fatalf("baseline: %+v", x)
			}
			run.v.model = brokenChoiceModel{v.model, v.model.(fhirpath.ElementOrder)}
			x, ok = run.expectedComposite(lv, fhirpath.MustNewDocument([]byte(raw)), sp)
			if !ok || !strings.Contains(x.invalid, "gen's leaf Observation.component[0].valueQuantity") {
				t.Errorf("shared navigation defect not seen: %+v", x)
			}
		})
	}
}

// TestCompositeOracleUnionDedup: la unión de FHIRPath elimina los duplicados
// con = (N1 §6.5.1), así que de dos components iguales queda uno (R3-3, la
// sonda de Codex). El oráculo exige exactamente uno por clase de igualdad: ni
// la unión que no deduplica ni la que deduplica de más pasan (plan 004 §7.7,
// P7-3).
func TestCompositeOracleUnionDedup(t *testing.T) {
	component := func(loc, value string) []gen.Node {
		return []gen.Node{{Location: loc + ".code.coding[0].system", Type: "uri", Value: loinc}, {Location: loc + ".code.coding[0].code", Type: "code", Value: "A"},
			{Location: loc + ".valueQuantity.value", Type: "decimal", Value: value}, {Location: loc + ".valueQuantity.system", Type: "uri", Value: ucumSystem},
			{Location: loc + ".valueQuantity.code", Type: "code", Value: "mm[Hg]"}}
	}
	root := []gen.Node{{Location: "Observation.code.coding[0].system", Type: "uri", Value: loinc}, {Location: "Observation.code.coding[0].code", Type: "code", Value: "85354-9"}}
	twins := newLeaves(slices.Concat(root, component("Observation.component[0]", "120"), component("Observation.component[1]", "120")))
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			sp := spByCode(t, defs, "Observation", "combo-code-value-quantity")
			raw := obsWith(`,"component":[` + bpComponent("A", "120") + `,` + bpComponent("A", "120") + `]`)
			run := oracleRun{defs: defs, v: v, cache: fhirpath.NewExpressionCache(64)}
			if x, ok := run.expectedComposite(twins, fhirpath.MustNewDocument([]byte(raw)), sp); !ok || x.invalid != "" {
				t.Errorf("a union of equal components rejected: %+v", x)
			}
		})
	}
	const union, path = "Observation | Observation.component", "Observation.component"
	c0, c1 := "Observation.component[0]", "Observation.component[1]"
	// 120 y 120.0 son iguales por valor (§6.1.1), y 121 no.
	decimals := newLeaves(slices.Concat(root, component(c0, "120"), component(c1, "120.0")))
	distinct := newLeaves(slices.Concat(root, component(c0, "120"), component(c1, "121")))
	for _, tc := range []struct {
		name     string
		lv       leaves
		expr     string
		selected []string
		problem  bool
	}{
		{"one of two equal elements", twins, union, []string{"Observation", c1}, false},
		{"a union that does not deduplicate", twins, union, []string{"Observation", c0, c1}, true},
		{"a union that deduplicates too much", twins, union, []string{"Observation"}, true},
		{"equal by decimal value", decimals, union, []string{"Observation", c0}, false},
		{"distinct elements deduplicated", distinct, union, []string{"Observation", c0}, true},
		{"distinct elements kept", distinct, union, []string{"Observation", c0, c1}, false},
		{"no union keeps equal elements", twins, path, []string{c0, c1}, false},
		{"no union loses an equal element", twins, path, []string{c0}, true},
		{"an element gen did not write", twins, path, []string{c0, c1, "Observation.component[2]"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := [][]componentPath{componentPaths("code"), componentPaths("value.as(Quantity)")}
			if got := tc.lv.missedElements(tc.expr, tc.selected, paths) != ""; got != tc.problem {
				t.Errorf("problem %v, want %v", got, tc.problem)
			}
		})
	}
}
