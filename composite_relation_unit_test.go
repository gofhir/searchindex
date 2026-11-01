package searchindex_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
)

// Casos a mano de la relación de composición (plan 004 §7.4): las sondas de
// la ronda 3 y los campos que la proyección a server no ve. La relación
// compara con igualdad exacta de cada Value, así que cualquier cambio de un
// campo la rompe (R5 §3.2.1.5.16: la tupla es la de los componentes del
// elemento, leídos con el tipo de su definition).
func TestCompositionRelation(t *testing.T) {
	r4, r5 := versions[0], versions[2]
	defs4, err := r4.defs()
	if err != nil {
		t.Fatal(err)
	}
	defs5, err := r5.defs()
	if err != nil {
		t.Fatal(err)
	}
	e4, e5 := newExtractor(t, r4), newExtractor(t, r5)
	c4, c5 := newComposition(defs4, r4.model, nil), newComposition(defs5, r5.model, nil)
	cvq := spByCode(t, defs4, "Observation", "code-value-quantity")
	ccvq := spByCode(t, defs4, "Observation", "component-code-value-quantity")
	date5 := spByCode(t, defs5, "Observation", "code-value-date")
	specVersion := spByCode(t, defs5, "Device", "specification-version")
	withDisplay := `{"resourceType":"Observation","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"A","display":"d"}],"text":"t"},"valueQuantity":{"value":120,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}}`
	device := `{"resourceType":"Device","conformsTo":[{"specification":{"coding":[{"system":"http://loinc.org","code":"A"}]},"version":"1.0"}]}`
	// date.html (Period): un Period solo con end es abierto al comienzo
	// (R3-4, la falsa alarma del lector directo).
	endOnly := `{"resourceType":"Observation","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"A"}]},"valuePeriod":{"end":"2020-05-01"}}`
	dateTime := `{"resourceType":"Observation","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"A"}]},"valueDateTime":"2020-05-01"}`
	gap := obsWith(`,"component":[` + bpComponent("A", "1") + `,{"code":{"coding":[{"system":"http://loinc.org","code":"B"}]},"valueString":"x"},` + bpComponent("C", "3") + `]`)
	first := func(ix *searchindex.Index, code string) []searchindex.Value {
		return ix.Composites[code][0].Components[0]
	}
	for _, tc := range []struct {
		name    string
		e       *searchindex.Extractor
		c       *composition
		sp      searchindex.SearchParameter
		res     string
		corrupt func(*searchindex.Index, string)
		problem bool
	}{
		{"the same tuples", e4, c4, ccvq, gap, nil, false},
		{"a Period with only end", e5, c5, date5, endOnly, nil, false},
		{"a text and a display", e4, c4, cvq, withDisplay, nil, false},
		// R3-1: el componente version de Device no está en el parámetro
		// simple de su definition, y su tupla vaciada pasaba.
		{"an emptied component that its definition does not read", e5, c5, specVersion, device,
			func(ix *searchindex.Index, code string) { ix.Composites[code][0].Components[1] = nil }, true},
		// R3-2: un Text inventado junto a un Display.
		{"an invented text next to a display", e4, c4, cvq, withDisplay,
			func(ix *searchindex.Index, code string) {
				for _, v := range first(ix, code) {
					if v.Token.Display != "" {
						v.Token.Text = "invented"
					}
				}
			}, true},
		{"a changed display", e4, c4, cvq, withDisplay,
			func(ix *searchindex.Index, code string) {
				for _, v := range first(ix, code) {
					if v.Token.Display != "" {
						v.Token.Display = "changed"
					}
				}
			}, true},
		{"a changed end of a date range", e5, c5, date5, dateTime,
			func(ix *searchindex.Index, code string) {
				d := ix.Composites[code][0].Components[1][0].Date
				d.End = d.End.AddDate(0, 0, 1)
			}, true},
		// La relación es un multiconjunto: una tupla repetida sobra aunque
		// exista, y una que falta de dos iguales también.
		{"a repeated tuple", e4, c4, ccvq, gap,
			func(ix *searchindex.Index, code string) {
				ix.Composites[code] = append(ix.Composites[code], ix.Composites[code][0])
			}, true},
		{"a range with a value", e4, c4, ccvq, gap,
			func(ix *searchindex.Index, code string) {
				q := ix.Composites[code][0].Components[1][0].Quantity
				*q = searchindex.Quantity{Range: true, Value: q.Value, System: q.System, Code: q.Code}
			}, true},
		{"a value with two variants", e4, c4, cvq, withDisplay,
			func(ix *searchindex.Index, code string) {
				vs := first(ix, code)
				s := searchindex.String{Exact: "x"}
				vs[0].String = &s
			}, true},
		{"tuples of two elements swapped component", e4, c4, ccvq, gap,
			func(ix *searchindex.Index, code string) {
				cs := ix.Composites[code]
				cs[0].Components[1], cs[1].Components[1] = cs[1].Components[1], cs[0].Components[1]
			}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix := extract(t, tc.e, tc.res).Index
			if len(ix.Composites[tc.sp.Code]) == 0 {
				t.Fatal("the resource gives no tuple")
			}
			if tc.corrupt != nil {
				tc.corrupt(&ix, tc.sp.Code)
			}
			comps := make([]searchindex.SearchParameter, len(tc.sp.Components))
			for i, c := range tc.sp.Components {
				comps[i] = spByURL(t, tc.c.defs, c.Definition)
			}
			rt := tc.res[strings.Index(tc.res, `"resourceType":"`)+16:]
			values, err := tc.c.elementValues(rt[:strings.Index(rt, `"`)], []byte(tc.res), tc.sp, comps)
			if err != nil {
				t.Fatal(err)
			}
			problems := checkComposition(values, ix.Composites[tc.sp.Code])
			if got := len(problems) > 0; got != tc.problem {
				t.Errorf("problems %q, want problems: %v", problems, tc.problem)
			}
		})
	}
}

// La relación no puede quedar vacía en silencio: un componente cuya expresión
// sintética no compila o no evalúa es un error (plan 004 §7.7, P7-1).
func TestCompositionRelationFailsLoudly(t *testing.T) {
	r4 := versions[0]
	defs, err := r4.defs()
	if err != nil {
		t.Fatal(err)
	}
	sp := spByCode(t, defs, "Observation", "code-value-quantity")
	comps := []searchindex.SearchParameter{spByURL(t, defs, sp.Components[0].Definition), spByURL(t, defs, sp.Components[1].Definition)}
	sp.Components = append([]searchindex.Component(nil), sp.Components...)
	sp.Components[1].Expression = "value.as(("
	res := obsCodes([]string{"A"}, `,"valueQuantity":{"value":120}`)
	if _, err := newComposition(defs, r4.model, nil).elementValues("Observation", []byte(res), sp, comps); err == nil {
		t.Error("a synthetic expression that does not compile gave no error")
	}
	// single() sobre dos codings es un error de evaluación (FHIRPath N1
	// §5.3.4), que el parámetro sintético deja en una advertencia.
	sp.Components[1].Expression = sp.Components[0].Expression + ".coding.single()"
	comps[1] = comps[0]
	res = obsCodes([]string{"A", "B"}, "")
	if _, err := newComposition(defs, r4.model, nil).elementValues("Observation", []byte(res), sp, comps); err == nil {
		t.Error("a synthetic expression that does not evaluate gave no error")
	}
}

// Un elemento cuyo tipo el modelo no resuelve no forma tupla y queda
// advertido (plan 004 §7.7, P7-7): ningún ejemplo lo ejercita.
func TestCompositeUnresolvedElement(t *testing.T) {
	v := versions[0]
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	v.model = unresolvedElementModel{v.model, v.model.(fhirpath.ElementOrder)}
	e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model})
	if err != nil {
		t.Fatal(err)
	}
	sp := spByCode(t, defs, "Observation", "component-code-value-quantity")
	r := extract(t, e, obsWith(`,"component":[`+bpComponent("A", "120")+`]`))
	if n := len(r.Index.Composites[sp.Code]); n != 0 {
		t.Errorf("%d tuples from an unresolved element", n)
	}
	warned := false
	for _, w := range r.Warnings {
		warned = warned || (w.Param == sp.Code && strings.Contains(w.Reason, "did not resolve"))
	}
	if !warned {
		t.Errorf("no warning for the unresolved element: %v", r.Warnings)
	}
}

// unresolvedElementModel no da el tipo de Observation.component: fhirpath lo
// infiere de la forma, y un BackboneElement queda Object.
type unresolvedElementModel struct {
	fhirpath.Model
	fhirpath.ElementOrder
}

func (m unresolvedElementModel) TypeOf(path string) string {
	if path == "Observation.component" {
		return ""
	}
	return m.Model.TypeOf(path)
}

func spByURL(t testing.TB, defs searchindex.Definitions, url string) searchindex.SearchParameter {
	t.Helper()
	sp, ok := defs.SearchParameterByURL(url)
	if !ok {
		t.Fatalf("%s does not resolve", url)
	}
	return sp
}

// BenchmarkCompositionRelation: el costo de la relación con 1, 10, 100 y 1000
// elementos (plan 004 §7.7, P7-8). Cada parámetro sintético reevalúa la
// expresión del composite, así que el trabajo crece con n²; la cota aceptada
// queda en el plan con la medición.
func BenchmarkCompositionRelation(b *testing.B) {
	v := versions[0]
	defs, err := v.defs()
	if err != nil {
		b.Fatal(err)
	}
	sp := spByCode(b, defs, "Observation", "component-code-value-quantity")
	comps := []searchindex.SearchParameter{spByURL(b, defs, sp.Components[0].Definition), spByURL(b, defs, sp.Components[1].Definition)}
	for _, n := range []int{1, 10, 100, 1000} {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = bpComponent("A", fmt.Sprint(i))
		}
		res := []byte(obsWith(`,"component":[` + strings.Join(parts, ",") + `]`))
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			c := newComposition(defs, v.model, nil)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.elementValues("Observation", res, sp, comps); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// spByCode: el SearchParameter de un recurso por su código.
func spByCode(t testing.TB, defs searchindex.Definitions, rt, code string) searchindex.SearchParameter {
	t.Helper()
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Code == code {
			return sp
		}
	}
	t.Fatalf("%s: no SearchParameter %s", rt, code)
	return searchindex.SearchParameter{}
}

// obsCodes: una Observation con los códigos LOINC dados y el resto en extra.
func obsCodes(codes []string, extra string) string {
	var cs []string
	for _, c := range codes {
		cs = append(cs, `{"system":"http://loinc.org","code":"`+c+`"}`)
	}
	return `{"resourceType":"Observation","status":"final","code":{"coding":[` + strings.Join(cs, ",") + `]}` + extra + `}`
}
