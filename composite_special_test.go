package searchindex_test

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/ucum"
)

// Casos escritos a mano del plan 004 §2.4. Los valores esperados salen de la
// prosa: R4 search.html §3.1.1.4.17 y R5 §3.2.1.5.16 (composite: tuplas de un
// mismo elemento, unidas con $ en el orden de SearchParameter.component), R4
// §3.1.1.4.21 y R5 §3.2.1.5.15 (special), la descripción de Location-near y
// los defectos de las definiciones medidos en los packages (plan 004 §1.5).
// No se obtienen ejecutando el extractor.

// Los motivos de las advertencias del plan 004 §2.2, copiados a propósito:
// son parte del contrato.
const (
	wantPositionIncomplete = "position without latitude or longitude"
	loinc                  = "http://loinc.org"
)

func wantComponentType(i int, valueType, paramType string) string {
	return fmt.Sprintf("composite component %d: value type %s not supported for %s", i, valueType, paramType)
}

// valueKey resume un valor de un componente para compararlo: token
// system|code (o text: si no tiene código), quantity «valor código», number y
// string su texto, reference Tipo/id, date su intervalo. Falla si el valor no
// tiene exactamente un campo.
func valueKey(t *testing.T, v searchindex.Value) string {
	t.Helper()
	var keys []string
	if v.Token != nil {
		if v.Token.Code == "" {
			keys = append(keys, "text:"+v.Token.Text)
		} else {
			keys = append(keys, v.Token.System+"|"+v.Token.Code)
		}
	}
	if v.String != nil {
		keys = append(keys, "string:"+v.String.Exact)
	}
	if v.URI != nil {
		keys = append(keys, "uri:"+*v.URI)
	}
	if v.Reference != nil {
		keys = append(keys, "ref:"+v.Reference.Type+"/"+v.Reference.ID)
	}
	if v.Date != nil {
		keys = append(keys, "date:"+v.Date.Start.Format("2006-01-02T15:04:05Z07:00")+"/"+v.Date.End.Format("2006-01-02T15:04:05Z07:00"))
	}
	if v.Number != nil {
		keys = append(keys, "number:"+v.Number.Value.String())
	}
	if v.Quantity != nil {
		q := v.Quantity
		if q.Range {
			keys = append(keys, "range:"+boundKey(q.Low)+".."+boundKey(q.High))
		} else {
			keys = append(keys, "qty:"+q.Comparator+q.Value.String()+" "+q.Code)
		}
	}
	if len(keys) != 1 {
		t.Fatalf("composite value with %d fields set: %+v", len(keys), v)
	}
	return keys[0]
}

func boundKey(q *searchindex.Quantity) string {
	if q == nil {
		return "open"
	}
	return q.Value.String() + " " + q.Code
}

// compositeKeys resume las entradas de un composite: una por elemento, con los
// valores de cada componente ordenados y los componentes unidos con $, como
// en la búsqueda. Se ordenan las entradas, que no tienen orden propio; los
// duplicados se conservan (multiconjunto, plan 004 §3, 8).
func compositeKeys(t *testing.T, cs []searchindex.Composite) []string {
	t.Helper()
	var out []string
	for _, c := range cs {
		parts := make([]string, len(c.Components))
		for i, vals := range c.Components {
			if len(vals) == 0 {
				t.Fatalf("composite with empty component %d: %+v", i+1, c)
			}
			ks := make([]string, len(vals))
			for j, v := range vals {
				ks[j] = valueKey(t, v)
			}
			sort.Strings(ks)
			parts[i] = strings.Join(ks, ",")
		}
		out = append(out, strings.Join(parts, "$"))
	}
	sort.Strings(out)
	return out
}

type compositeCase struct {
	name     string
	versions string // vacía: todas
	res      string
	param    string
	want     []string // compositeKeys
	warns    []string
}

func runCompositeCases(t *testing.T, v version, e *searchindex.Extractor, cases []compositeCase) {
	t.Helper()
	for _, c := range cases {
		if !inVersion(c.versions, v.name) {
			continue
		}
		r := extract(t, e, c.res)
		got := compositeKeys(t, r.Index.Composites[c.param])
		want := slices.Clone(c.want)
		sort.Strings(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %s = %q, want %q", c.name, c.param, got, want)
		}
		checkWarnings(t, c.name, r, c.param, c.warns)
	}
}

func obsWith(extra string) string {
	return `{"resourceType":"Observation","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"85354-9"}]}` + extra + `}`
}

func bpComponent(code, value string) string {
	return `{"code":{"coding":[{"system":"http://loinc.org","code":"` + code + `"}]},"valueQuantity":{"value":` + value + `,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}}`
}

func TestComposite(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		valueType := map[string]string{"R4": "code", "R4B": "code", "R5": "CodeableConcept"}[v.name]
		cases := []compositeCase{
			// R5 §3.2.1.5.16: una tupla por elemento. El bug de server (plan
			// 004 §1.1) estaba en el caso de un solo componente.
			{name: "one component", param: "component-code-value-quantity",
				res:  obsWith(`,"component":[` + bpComponent("8480-6", "120") + `]`),
				want: []string{"http://loinc.org|8480-6$qty:120 mm[Hg]"}},
			// «an Observation with multiple component repetitions may match
			// because one repetition has a desired code and a different
			// repetition matches a value filter» con la intersección; el
			// composite no: 8480-6 con 80 no es una tupla.
			{name: "two components do not cross", param: "component-code-value-quantity",
				res:  obsWith(`,"component":[` + bpComponent("8480-6", "120") + `,` + bpComponent("8462-4", "80") + `]`),
				want: []string{"http://loinc.org|8462-4$qty:80 mm[Hg]", "http://loinc.org|8480-6$qty:120 mm[Hg]"}},
			// Un CodeableConcept con dos codings da dos tokens en el mismo
			// componente (lista, sin producto cartesiano).
			{name: "two codings in one component", param: "component-code-value-quantity",
				res:  obsWith(`,"component":[{"code":{"coding":[{"system":"http://loinc.org","code":"8480-6"},{"system":"http://snomed.info/sct","code":"271649006"}]},"valueQuantity":{"value":120,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}}]`),
				want: []string{"http://loinc.org|8480-6,http://snomed.info/sct|271649006$qty:120 mm[Hg]"}},
			// Un componente vacío: el elemento no tiene tupla, sin advertencia
			// (valueString no es una Quantity).
			{name: "empty component", param: "component-code-value-quantity",
				res:  obsWith(`,"component":[{"code":{"coding":[{"system":"http://loinc.org","code":"8480-6"}]},"valueString":"high"},` + bpComponent("8462-4", "80") + `]`),
				want: []string{"http://loinc.org|8462-4$qty:80 mm[Hg]"}},
			// La advertencia de la regla del componente se mantiene, con el
			// Code del composite (plan 003: «quantity without value»).
			{name: "component rule warning", param: "component-code-value-quantity",
				res:   obsWith(`,"component":[{"code":{"coding":[{"system":"http://loinc.org","code":"8480-6"}]},"valueQuantity":{"code":"mm[Hg]"}}]`),
				warns: []string{wantQuantityNoValue}},
			// Duplicados: dos elementos iguales dan dos entradas.
			{name: "duplicates kept", param: "component-code-value-quantity",
				res:  obsWith(`,"component":[` + bpComponent("8480-6", "120") + `,` + bpComponent("8480-6", "120") + `]`),
				want: []string{"http://loinc.org|8480-6$qty:120 mm[Hg]", "http://loinc.org|8480-6$qty:120 mm[Hg]"}},
			// La raíz es el recurso entero: el código y el valor de la
			// Observation, no los de sus componentes.
			{name: "resource root", param: "code-value-quantity",
				res:  obsWith(`,"valueQuantity":{"value":5.4,"system":"http://unitsofmeasure.org","code":"mmol/L"},"component":[` + bpComponent("8480-6", "120") + `]`),
				want: []string{"http://loinc.org|85354-9$qty:5.4 mmol/L"}},
			{name: "resource root without value", param: "code-value-quantity",
				res: obsWith(`,"component":[` + bpComponent("8480-6", "120") + `]`)},
			// Un contained no es parte de la raíz del recurso que lo contiene.
			{name: "contained not seen", param: "code-value-quantity",
				res: obsWith(`,"contained":[{"resourceType":"Observation","id":"c1","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"2823-3"}]},"valueQuantity":{"value":5.4,"code":"mmol/L"}}]`)},
			// Unión de raíces: la Observation y cada componente son elementos
			// distintos, y sus valores no se cruzan.
			{name: "union root", param: "combo-code-value-quantity",
				res:  obsWith(`,"valueQuantity":{"value":5.4,"system":"http://unitsofmeasure.org","code":"mmol/L"},"component":[` + bpComponent("8480-6", "120") + `]`),
				want: []string{"http://loinc.org|85354-9$qty:5.4 mmol/L", "http://loinc.org|8480-6$qty:120 mm[Hg]"}},
			// Unión en el componente: value.as(Quantity) | value.as(Range).
			{name: "union component with a Range", param: "context-type-quantity",
				res:  `{"resourceType":"ActivityDefinition","status":"active","useContext":[{"code":{"system":"http://terminology.hl7.org/CodeSystem/usage-context-type","code":"age"},"valueRange":{"low":{"value":18,"system":"http://unitsofmeasure.org","code":"a"},"high":{"value":65,"system":"http://unitsofmeasure.org","code":"a"}}},{"code":{"system":"http://terminology.hl7.org/CodeSystem/usage-context-type","code":"focus"},"valueCodeableConcept":{"text":"x"}}]}`,
				want: []string{"http://terminology.hl7.org/CodeSystem/usage-context-type|age$range:18 a..65 a"}},
			// Plan 004 §1.5.2: las definiciones de relationship están
			// intercambiadas en las tres versiones; cada valor se advierte con
			// el índice de su componente y no hay tupla. No se corrige.
			{name: "known loss: DocumentReference-relationship", param: "relationship",
				res:   `{"resourceType":"DocumentReference","status":"current","content":[{"attachment":{"url":"http://example.org/a"}}],"relatesTo":[{"code":` + map[string]string{"R4": `"replaces"`, "R4B": `"replaces"`, "R5": `{"coding":[{"system":"http://hl7.org/fhir/document-relationship-type","code":"replaces"}]}`}[v.name] + `,"target":{"reference":"DocumentReference/2"}}]}`,
				warns: []string{wantComponentType(1, valueType, "reference"), wantComponentType(2, "Reference", "token")}},
		}
		runCompositeCases(t, v, e, cases)
	})
}

func TestCompositeVersionSpecific(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		group := func(value string) string {
			return `{"resourceType":"Group","type":"person","actual":true,"characteristic":[{"code":{"coding":[{"system":"http://example.org","code":"c1"}]},` + value + `,"exclude":false}]}`
		}
		cases := []compositeCase{
			// %resource en un componente (R4 y R4B): sigue siendo el recurso,
			// no el elemento (plan 004 §1.5.6). Tres componentes.
			{name: "%resource and three components", versions: "R4,R4B", param: "chromosome-variant-coordinate",
				res:  `{"resourceType":"MolecularSequence","coordinateSystem":0,"referenceSeq":{"chromosome":{"coding":[{"system":"http://terminology.hl7.org/CodeSystem/chromosome-human","code":"1"}]}},"variant":[{"start":12,"end":13},{"start":40,"end":41}]}`,
				want: []string{"http://terminology.hl7.org/CodeSystem/chromosome-human|1$number:12$number:13", "http://terminology.hl7.org/CodeSystem/chromosome-human|1$number:40$number:41"}},
			// R4: el componente value no filtra por tipo (plan 004 §1.5.3). Un
			// valor de tipo incompatible no forma tupla y se advierte; uno
			// compatible sí (§3, 11).
			{name: "Group R4 with a Quantity", versions: "R4", param: "characteristic-value",
				res:   group(`"valueQuantity":{"value":3}`),
				warns: []string{wantComponentType(2, "Quantity", "token")}},
			{name: "Group with a CodeableConcept", param: "characteristic-value",
				res:  group(`"valueCodeableConcept":{"coding":[{"system":"http://example.org","code":"v1"}]}`),
				want: []string{"http://example.org|c1$http://example.org|v1"}},
			// R4B y R5 filtran por tipo: la Quantity no llega al componente.
			{name: "Group R4B/R5 with a Quantity", versions: "R4B,R5", param: "characteristic-value",
				res: group(`"valueQuantity":{"value":3}`)},
			// Plan 004 §1.5.9: as(DateTime) no da nada sobre un dateTime; R5
			// usa ofType(dateTime). Pérdida conocida por decisión de fhirpath,
			// que sigue a fhirpath.js y al validador de HL7: as() de un primitivo
			// FHIR por un tipo System responde como is() en todas las versiones
			// (gofhir/fhirpath#241, cerrado sin cambio, y #259).
			{name: "known loss: code-value-date R4/R4B", versions: "R4,R4B", param: "code-value-date",
				res: obsWith(`,"valueDateTime":"2020-01-01"`)},
			{name: "code-value-date R5", versions: "R5", param: "code-value-date",
				res:  obsWith(`,"valueDateTime":"2020-01-01T10:00:00Z"`),
				want: []string{"http://loinc.org|85354-9$date:2020-01-01T10:00:00Z/2020-01-01T10:00:01Z"}},
			// Plan 004 §1.5.8: la raíz Device no tiene specification ni version
			// en R5. Pérdida conocida, sin advertencia.
			{name: "known loss: Device-code-value-concept", versions: "R5", param: "code-value-concept",
				res: `{"resourceType":"Device","conformsTo":[{"specification":{"coding":[{"system":"http://example.org","code":"s1"}]},"version":"1.0"}]}`},
		}
		runCompositeCases(t, v, e, cases)
	})
}

// Plan 004 §2.1 (D1 y §3, 12): un componente cuya definición no resuelve, o de
// tipo special, deja el composite entero en Unsupported desde New, antes de
// extraer.
func TestCompositeUnsupportedAtNew(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		want := map[string][]string{
			// Plan 004 §1.5.1 y §1.5.5.
			"R5": {"code-value-string", "location-period", "progress-status-state-actual", "progress-status-state-period", "progress-status-state-period-actual",
				"scope-artifact-conformance", "scope-artifact-phase", "section-code-text", "specification-version", "strength-concentration-ratio", "strength-presentation-ratio"},
		}[v.name]
		got := map[string]searchindex.Unsupported{}
		for _, u := range e.Unsupported() {
			if u.ParamType == "composite" {
				got[u.Param] = u
			}
		}
		for _, code := range want {
			u, ok := got[code]
			if !ok {
				t.Errorf("%s: composite %s is not in Unsupported after New", v.name, code)
				continue
			}
			if u.ValueType != "" || !strings.Contains(u.Reason, "http://hl7.org/fhir/SearchParameter/") {
				t.Errorf("%s: %s: %+v, want the component URL in the reason and no value type", v.name, code, u)
			}
		}
		// Los conjuntos son iguales: un composite de más en Unsupported también
		// falla (plan 004 §6.1, R1-7).
		for code := range got {
			if !slices.Contains(want, code) {
				t.Errorf("%s: composite %s is in Unsupported and not expected", v.name, code)
			}
		}
	})
}

// canonicalDefs cambia la definition de un componente de
// component-code-value-quantity por un canonical con |version (plan 004 §3, 2).
type canonicalDefs struct {
	*definitions.Set
	suffix string
}

func (d canonicalDefs) patch(sp searchindex.SearchParameter) searchindex.SearchParameter {
	if sp.Code == "component-code-value-quantity" {
		sp.Components = slices.Clone(sp.Components)
		sp.Components[1].Definition += d.suffix
	}
	return sp
}

func (d canonicalDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range d.Set.SearchParameters(rt) {
		out = append(out, d.patch(sp))
	}
	return out
}

func (d canonicalDefs) AllSearchParameters() []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range d.Set.AllSearchParameters() {
		out = append(out, d.patch(sp))
	}
	return out
}

func TestCompositeCanonicalVersion(t *testing.T) {
	for _, v := range versions {
		set, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		res := obsWith(`,"component":[` + bpComponent("8480-6", "120") + `]`)
		for _, c := range []struct {
			suffix string
			ok     bool
		}{{"|" + set.FHIRVersion(), true}, {"|1.0.0", false}} {
			e, err := searchindex.New(searchindex.Config{Definitions: canonicalDefs{set, c.suffix}, Model: v.model})
			if err != nil {
				t.Fatal(err)
			}
			got := compositeKeys(t, extract(t, e, res).Index.Composites["component-code-value-quantity"])
			unsupported := false
			for _, u := range e.Unsupported() {
				unsupported = unsupported || u.Param == "component-code-value-quantity"
			}
			if c.ok && (len(got) != 1 || unsupported) {
				t.Errorf("%s %s: %q, unsupported %v; want one entry", v.name, c.suffix, got, unsupported)
			}
			if !c.ok && (len(got) != 0 || !unsupported) {
				t.Errorf("%s %s: %q, unsupported %v; want Unsupported and no entries", v.name, c.suffix, got, unsupported)
			}
		}
	}
}

// Config.MaxCollectionSize: una expresión que lo supera deja el parámetro sin
// valores en ese recurso, con advertencia; en el límite, se indexa. Un error
// en un componente deja el composite sin entradas, no a medias (plan 004 §3,
// 6). Los composites son sintéticos porque fhirpath v1.16.6 aplica el límite
// en funciones (where, select) y no en la navegación (gofhir/fhirpath#242):
// ver el caso de pérdida conocida al final.
func TestCompositeCollectionLimit(t *testing.T) {
	const limit = 3
	const (
		componentCode  = "http://hl7.org/fhir/SearchParameter/Observation-component-code"
		componentValue = "http://hl7.org/fhir/SearchParameter/Observation-component-value-quantity"
	)
	composite := func(code, expr, codeExpr string) searchindex.SearchParameter {
		c := sp(code, "composite", "Observation", expr)
		c.Components = []searchindex.Component{{Definition: componentCode, Expression: codeExpr}, {Definition: componentValue, Expression: "value.ofType(Quantity)"}}
		return c
	}
	for _, v := range versions {
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		w := withParams{Set: defs, extra: map[string][]searchindex.SearchParameter{"Observation": {
			composite("t-where", "Observation.component.where(true)", "code"),
			composite("t-component-where", "Observation.component", "code.coding.where(true)"),
		}}}
		e, err := searchindex.New(searchindex.Config{Definitions: w, Model: v.model, MaxCollectionSize: limit})
		if err != nil {
			t.Fatal(err)
		}
		components := func(n int) string {
			comps := make([]string, n)
			for i := range comps {
				comps[i] = bpComponent(fmt.Sprint("1000-", i), "1")
			}
			return obsWith(`,"component":[` + strings.Join(comps, ",") + `]`)
		}
		for _, n := range []int{limit - 1, limit, limit + 1} {
			r := extract(t, e, components(n))
			got := len(r.Index.Composites["t-where"])
			warned := hasWarning(r, "t-where")
			if n <= limit && (got != n || warned) {
				t.Errorf("%s: %d components: %d entries, warned %v; want %d and no warning", v.name, n, got, warned, n)
			}
			if n > limit && (got != 0 || !warned) {
				t.Errorf("%s: %d components: %d entries, warned %v; want none and a warning", v.name, n, got, warned)
			}
		}
		// El tercer elemento tiene más codings que el límite: los anteriores,
		// que estaban bien, tampoco quedan. La advertencia del segundo, una
		// Quantity sin value, sí queda (plan 004 §6.1, R1-6).
		noValue := `{"code":{"coding":[{"system":"http://loinc.org","code":"8462-4"}]},"valueQuantity":{"system":"http://unitsofmeasure.org","code":"mm[Hg]"}}`
		many := `{"code":{"coding":[{"system":"http://loinc.org","code":"1"},{"system":"http://loinc.org","code":"2"},{"system":"http://loinc.org","code":"3"},{"system":"http://loinc.org","code":"4"}]},"valueQuantity":{"value":1}}`
		r := extract(t, e, obsWith(`,"component":[`+bpComponent("8480-6", "120")+`,`+noValue+`,`+many+`]`))
		if got := r.Index.Composites["t-component-where"]; len(got) != 0 {
			t.Errorf("%s: component over the limit: %d entries, want none", v.name, len(got))
		}
		if w := paramWarnings(r, "t-component-where"); len(w) != 2 || !slices.Contains(w, "quantity without value") || !slices.ContainsFunc(w, func(s string) bool { return strings.HasPrefix(s, "composite component 1: evaluation error: ") }) {
			t.Errorf("%s: component over the limit: warnings %q, want the value warning and the evaluation error", v.name, w)
		}
		// Pérdida conocida (plan 004 §3, 6): la navegación Observation.component
		// no aplica el límite en fhirpath v1.16.6 (gofhir/fhirpath#242); el
		// composite real se indexa entero y sin advertencia.
		r = extract(t, e, components(limit+1))
		if got := len(r.Index.Composites["component-code-value-quantity"]); got != limit+1 || hasWarning(r, "component-code-value-quantity") {
			t.Errorf("%s: known loss changed: navigation over the limit gave %d entries, warned %v", v.name, got, hasWarning(r, "component-code-value-quantity"))
		}
	}
}

// --- special (R4 §3.1.1.4.21, R5 §3.2.1.5.15) ------------------------------

// near: «[latitude]|[longitude]|... (using the WGS84 datum)» sobre
// Location.position, cuyos latitude y longitude son decimal 1..1 (plan 004
// §1.5.7). La escala del texto se conserva.
func TestNear(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		location := func(position string) string {
			return `{"resourceType":"Location","name":"x","position":` + position + `}`
		}
		for _, c := range []struct {
			name, position string
			want           [][2]string
			warns          []string
		}{
			{"decimals with scale", `{"latitude":-33.4500,"longitude":-70.6667}`, [][2]string{{"-33.4500", "-70.6667"}}, nil},
			{"integers", `{"latitude":0,"longitude":-70,"altitude":500}`, [][2]string{{"0", "-70"}}, nil},
			{"without longitude", `{"latitude":-33.45}`, nil, []string{wantPositionIncomplete}},
			{"only altitude", `{"altitude":500}`, nil, []string{wantPositionIncomplete}},
		} {
			r := extract(t, e, location(c.position))
			got := r.Index.Coordinates["near"]
			if len(got) != len(c.want) {
				t.Errorf("%s: near = %+v, want %v", c.name, got, c.want)
				continue
			}
			for i, w := range c.want {
				if !sameDecimal(got[i].Latitude, dec(w[0])) || !sameDecimal(got[i].Longitude, dec(w[1])) {
					t.Errorf("%s: near = %s, %s; want %s, %s", c.name, got[i].Latitude, got[i].Longitude, w[0], w[1])
				}
			}
			checkWarnings(t, c.name, r, "near", c.warns)
		}
	})
}

// D3 (plan 004 §4): contains y section-text de R5 quedan en Unsupported, con
// el tipo de su valor.
func TestSpecialNotImplemented(t *testing.T) {
	defs, err := definitions.R5()
	if err != nil {
		t.Fatal(err)
	}
	v := versions[2]
	e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model})
	if err != nil {
		t.Fatal(err)
	}
	r := extract(t, e, `{"resourceType":"Composition","status":"final","type":{"text":"x"},"date":"2020-01-01","author":[{"display":"a"}],"title":"t","section":[{"text":{"status":"generated","div":"<div xmlns=\"http://www.w3.org/1999/xhtml\">s</div>"}}]}`)
	if len(r.Index.Strings["section-text"]) != 0 || len(r.Index.Tokens["section-text"]) != 0 {
		t.Errorf("section-text indexed: %+v", r.Index)
	}
	if !unsupportedType(e, "section-text", "Narrative") {
		t.Errorf("section-text with a Narrative is not in Unsupported: %+v", e.Unsupported())
	}
}

// R4 trae un solo _filter (filter); R4B y R5 traen dos (Resource-filter y
// filter), sin expresión y del mismo nivel: ninguna regla de la ADR-009 las
// decide y el código queda sin resolver, no se elige una por orden de URL
// (plan 006; el conflicto está en definitions/conflicts_core_test.go y en
// conflicts_test.go).
func TestFilterOnlyWhenNotInConflict(t *testing.T) {
	for _, v := range versions {
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, sp := range defs.SearchParameters("Patient") {
			if sp.Code == "_filter" {
				n++
			}
		}
		if want := map[string]int{"R4": 1, "R4B": 0, "R5": 0}[v.name]; n != want {
			t.Errorf("%s: Patient has %d _filter parameters, want %d", v.name, n, want)
		}
	}
}

// TestCompositeCallOptions: un componente se lee con la regla de su tipo
// (plan 004 §2.1), con las mismas opciones de la llamada que el parámetro
// simple de su definition: la zona de Extract para una fecha sin hora
// (ADR-008) y el canonicalizador para una cantidad UCUM (plan 003). El valor
// esperado es el del parámetro simple del mismo recurso.
func TestCompositeCallOptions(t *testing.T) {
	zone, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	canon, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, Quantities: canon})
			if err != nil {
				t.Fatal(err)
			}
			res := obsWith(`,"component":[{"code":{"coding":[{"system":"http://loinc.org","code":"8480-6"}]},"valueQuantity":{"value":120,"system":"http://unitsofmeasure.org","code":"mg"}}]`)
			r, err := e.Extract("Observation", []byte(res), zone)
			if err != nil {
				t.Fatal(err)
			}
			cs, qs := r.Index.Composites["component-code-value-quantity"], r.Index.Quantities["component-value-quantity"]
			if len(cs) != 1 || len(qs) != 1 || qs[0].Canonical == nil {
				t.Fatalf("composites %+v, simple quantities %+v: want one each, with a canonical form", cs, qs)
			}
			if got := cs[0].Components[1][0].Quantity; got == nil || !reflect.DeepEqual(*got, qs[0]) {
				t.Errorf("component quantity %+v, want the simple parameter's %+v", got, qs[0])
			}
			// code-value-date solo da valores en R5 (plan 004 §1.5.9).
			if v.name != "R5" {
				return
			}
			res = strings.Replace(obsWith(""), `"status"`, `"valueDateTime":"2016-12-30","status"`, 1)
			local, err := e.Extract("Observation", []byte(res), zone)
			if err != nil {
				t.Fatal(err)
			}
			utc, err := e.Extract("Observation", []byte(res), nil)
			if err != nil {
				t.Fatal(err)
			}
			cl, ds := local.Index.Composites["code-value-date"], local.Index.Dates["value-date"]
			if len(cl) != 1 || len(ds) != 1 {
				t.Fatalf("composites %+v, simple dates %+v: want one each", cl, ds)
			}
			got := cl[0].Components[1][0].Date
			if got == nil || !reflect.DeepEqual(*got, ds[0]) {
				t.Errorf("component date %+v, want the simple parameter's %+v", got, ds[0])
			}
			if cu := utc.Index.Composites["code-value-date"]; len(cu) == 1 && reflect.DeepEqual(cu[0], cl[0]) {
				t.Error("the call zone does not change a date without time: the case proves nothing")
			}
		})
	}
}
