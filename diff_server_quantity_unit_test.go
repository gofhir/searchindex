package searchindex_test

// Casos a mano de compareNumbers y compareQuantities (plan 003): por clase,
// uno positivo y al menos uno negativo. Los valores de server salen de su
// código en 35459972 (extractor.go:1158-1210): float64 del value, o 0 sin él;
// system, code y unit; nada del comparador, de currency, de un Range ni de
// un SampledData. Los de searchindex, de la ADR-001 y de datatypes.html.

import (
	"slices"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

func oq(value, system, code, unit, normalized, canonical string) oldQuantity {
	return oldQuantity{Param: "x", Value: value, System: system, Code: code, Unit: unit, ValueNormalized: normalized, CodeCanonical: canonical}
}

func TestDiffQuantityClasses(t *testing.T) {
	canon, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	plain := searchindex.SearchParameter{Code: "x", Type: "quantity", Expression: "Encounter.length"}
	perElement := searchindex.SearchParameter{Code: "x", Type: "quantity", Expression: "Observation.component.where(code.exists()).value"}
	union := searchindex.SearchParameter{Code: "x", Type: "quantity", Expression: "(Observation.value as Quantity) | (Observation.component.value as Quantity)"}
	const mg = `{"value":5.4,"system":"http://unitsofmeasure.org","code":"mg"}`
	mgQ := func(c *searchindex.CanonicalQuantity) searchindex.Quantity {
		return searchindex.Quantity{Value: dec("5.4"), System: ucumSystem, Code: "mg", Canonical: c}
	}
	mgCanon := &searchindex.CanonicalQuantity{Value: dec("0.0054"), Code: "g", Exact: true}
	oldMg := oq("5.4", ucumSystem, "mg", "", "0.0054", "g")
	a := func(v string) *searchindex.Quantity { q := searchindex.Quantity{Value: dec(v), Unit: "a"}; return &q }
	for _, tc := range []struct {
		name    string
		sp      searchindex.SearchParameter
		raw     []string
		types   []string // el tipo que da el modelo a cada valor de raw
		old     []oldQuantity
		got     []searchindex.Quantity
		classes []string // nil: el caso no se explica
	}{
		{"equal with the same canonical form", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg}, []searchindex.Quantity{mgQ(mgCanon)}, []string{}},
		{"value differs", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg}, []searchindex.Quantity{{Value: dec("5.5"), System: ucumSystem, Code: "mg", Canonical: mgCanon}}, nil},
		{"server value differs", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oq("5.5", ucumSystem, "mg", "", "0.0055", "g")}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"scale differs from raw", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg}, []searchindex.Quantity{{Value: dec("5.40"), System: ucumSystem, Code: "mg", Canonical: mgCanon}}, nil},

		// La forma canónica.
		{"drift within the tolerance", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oq("5.4", ucumSystem, "mg", "", "0.005400000000000001", "g")}, []searchindex.Quantity{mgQ(mgCanon)}, []string{classQtyDrift}},
		{"drift beyond the tolerance", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oq("5.4", ucumSystem, "mg", "", "0.00541", "g")}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"another canonical code", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oq("5.4", ucumSystem, "mg", "", "0.0054", "kg")}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"only searchindex canonicalizes", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oq("5.4", ucumSystem, "mg", "", "5.4", "")}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"no rational conversion", plain, []string{`{"value":3,"system":"http://unitsofmeasure.org","code":"dB"}`}, []string{"Quantity"},
			[]oldQuantity{oq("3", ucumSystem, "dB", "", "1.99526231496888", "1")}, []searchindex.Quantity{{Value: dec("3"), System: ucumSystem, Code: "dB"}}, []string{classQtyNoRational}},
		// Ronda 1, Codex 3: el canónico de server se recalcula con su
		// conversión por float64; uno inventado no se explica.
		{"no rational conversion with a fabricated server form", plain, []string{`{"value":3,"system":"http://unitsofmeasure.org","code":"dB"}`}, []string{"Quantity"},
			[]oldQuantity{oq("3", ucumSystem, "dB", "", "999999999", "kg")}, []searchindex.Quantity{{Value: dec("3"), System: ucumSystem, Code: "dB"}}, nil},
		// Ronda 1, Fable 2: sin forma canónica en searchindex para una unidad
		// racional (mg/dL) no es la clase, aunque el canonicalizador falle.
		{"no canonical form for a rational unit", plain, []string{`{"value":5,"system":"http://unitsofmeasure.org","code":"mg/dL"}`}, []string{"Quantity"},
			[]oldQuantity{oq("5", ucumSystem, "mg/dL", "", "50", "g.m-3")}, []searchindex.Quantity{{Value: dec("5"), System: ucumSystem, Code: "mg/dL"}}, nil},
		{"no rational conversion outside UCUM", plain, []string{`{"value":3,"system":"http://example.org","code":"dB"}`}, []string{"Quantity"},
			[]oldQuantity{oq("3", "http://example.org", "dB", "", "1.99526231496888", "1")}, []searchindex.Quantity{{Value: dec("3"), System: "http://example.org", Code: "dB"}}, nil},

		// El valor y sus campos.
		{"without value", plain, []string{`{"unit":"mg"}`}, []string{"Quantity"}, []oldQuantity{oq("0", "", "", "mg", "0", "")}, nil, []string{classQtyNoValue}},
		{"without value but indexed", plain, []string{`{"unit":"mg"}`}, []string{"Quantity"}, []oldQuantity{oq("0", "", "", "mg", "0", "")}, []searchindex.Quantity{{Value: dec("0"), Unit: "mg"}}, nil},
		{"comparator", plain, []string{`{"value":10,"comparator":"<","unit":"mg"}`}, []string{"Quantity"}, []oldQuantity{oq("10", "", "", "mg", "10", "")}, []searchindex.Quantity{{Value: dec("10"), Comparator: "<", Unit: "mg"}}, []string{classQtyComparator}},
		{"comparator lost", plain, []string{`{"value":10,"comparator":"<","unit":"mg"}`}, []string{"Quantity"}, []oldQuantity{oq("10", "", "", "mg", "10", "")}, []searchindex.Quantity{{Value: dec("10"), Unit: "mg"}}, nil},
		{"Money", plain, []string{`{"value":1.5,"currency":"USD"}`}, []string{"Money"}, []oldQuantity{oq("1.5", "", "", "", "1.5", "")}, []searchindex.Quantity{{Value: dec("1.5"), System: oracleCurrencySystem, Code: "USD"}}, []string{classQtyMoney}},
		{"Money without its system", plain, []string{`{"value":1.5,"currency":"USD"}`}, []string{"Money"}, []oldQuantity{oq("1.5", "", "", "", "1.5", "")}, []searchindex.Quantity{{Value: dec("1.5"), Code: "USD"}}, nil},
		{"Count not used", plain, []string{`{"value":3,"code":"1"}`}, []string{"Count"}, []oldQuantity{oq("3", "", "1", "", "3", "")}, nil, []string{classQtyNotUsed}},
		{"Count indexed", plain, []string{`{"value":3,"code":"1"}`}, []string{"Count"}, []oldQuantity{oq("3", "", "1", "", "3", "")}, []searchindex.Quantity{{Value: dec("3"), Code: "1"}}, nil},
		{"Count claimed for a Quantity", plain, []string{`{"value":3,"code":"1"}`}, []string{"Quantity"}, []oldQuantity{oq("3", "", "1", "", "3", "")}, nil, nil},

		// Range y SampledData.
		{"Range", plain, []string{`{"low":{"value":1,"unit":"a"},"high":{"value":2,"unit":"a"}}`}, []string{"Range"}, []oldQuantity{oq("0", "", "", "", "0", "")},
			[]searchindex.Quantity{{Range: true, Unit: "a", Low: a("1"), High: a("2")}}, []string{classQtyRange}},
		{"Range as two points", plain, []string{`{"low":{"value":1,"unit":"a"},"high":{"value":2,"unit":"a"}}`}, []string{"Range"}, []oldQuantity{oq("0", "", "", "", "0", "")},
			[]searchindex.Quantity{*a("1"), *a("2")}, nil},
		{"Range with different units", plain, []string{`{"low":{"value":1,"unit":"mo"},"high":{"value":2,"unit":"a"}}`}, []string{"Range"}, []oldQuantity{oq("0", "", "", "", "0", "")},
			[]searchindex.Quantity{{Range: true, Low: &searchindex.Quantity{Value: dec("1"), Unit: "mo"}, High: a("2")}}, []string{classQtyRange, classQtyUnits}},
		{"SampledData", plain, []string{`{"origin":{"value":10,"unit":"mV"},"factor":2,"data":"1 E 3"}`}, []string{"SampledData"}, []oldQuantity{oq("0", "", "", "", "0", "")},
			[]searchindex.Quantity{{Range: true, Unit: "mV", Low: &searchindex.Quantity{Value: dec("12"), Unit: "mV"}, High: &searchindex.Quantity{Value: dec("16"), Unit: "mV"}}}, []string{classQtySampled}},
		{"SampledData without factor", plain, []string{`{"origin":{"value":10,"unit":"mV"},"factor":2,"data":"1 E 3"}`}, []string{"SampledData"}, []oldQuantity{oq("0", "", "", "", "0", "")},
			[]searchindex.Quantity{{Range: true, Unit: "mV", Low: &searchindex.Quantity{Value: dec("11"), Unit: "mV"}, High: &searchindex.Quantity{Value: dec("13"), Unit: "mV"}}}, nil},

		// La evaluación de server.
		{"per-element loss", perElement, []string{mg}, []string{"Quantity"}, nil, []searchindex.Quantity{mgQ(mgCanon)}, []string{classNumPerElement}},
		{"per-element loss without the trigger", plain, []string{mg}, []string{"Quantity"}, nil, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"union repeat", union, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg, oldMg}, []searchindex.Quantity{mgQ(mgCanon)}, []string{classNumUnionRep}},
		{"no rational conversion claimed for a rational unit", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg}, []searchindex.Quantity{mgQ(nil)}, nil},
		{"union repeat of a value raw does not have", union, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg, oq("7", "", "", "", "7", "")}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"repeat without a union", perElement, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg, oldMg}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
		{"value raw does not have", plain, []string{mg}, []string{"Quantity"}, []oldQuantity{oldMg, oq("7", "", "", "", "7", "")}, []searchindex.Quantity{mgQ(mgCanon)}, nil},
	} {
		typed := map[string][]string{}
		for i, r := range tc.raw {
			typed[r] = append(typed[r], tc.types[i])
		}
		d := diffOf(func(c cmpCtx) { compareQuantities(c, canon, typed, tc.old, tc.got) }, tc.sp, tc.raw...)
		checkDiffClasses(t, tc.name, d, tc.classes)
	}
}

func TestDiffNumberClasses(t *testing.T) {
	plain := searchindex.SearchParameter{Code: "x", Type: "number", Expression: "RiskAssessment.prediction.probability"}
	for _, tc := range []struct {
		name    string
		raw     []string
		types   []string
		old     []oldNumber
		got     []searchindex.Number
		classes []string
	}{
		{"decimal", []string{`"0.25"`}, []string{"decimal"}, []oldNumber{{"x", "0.25"}}, []searchindex.Number{{Value: dec("0.25")}}, []string{}},
		{"integer", []string{`"3"`}, []string{"unsignedInt"}, []oldNumber{{"x", "3"}}, []searchindex.Number{{Value: dec("3"), Integer: true}}, []string{}},
		{"integer not marked", []string{`"3"`}, []string{"unsignedInt"}, []oldNumber{{"x", "3"}}, []searchindex.Number{{Value: dec("3")}}, nil},
		{"scale lost", []string{`"0.250"`}, []string{"decimal"}, []oldNumber{{"x", "0.25"}}, []searchindex.Number{{Value: dec("0.25")}}, nil},
		// integer64 de R5: server no lee el string JSON y searchindex lo
		// reporta en Unsupported.
		{"integer64", []string{`"9007199254740993"`}, []string{"integer64"}, nil, nil, []string{}},
		{"integer64 indexed", []string{`"9007199254740993"`}, []string{"integer64"}, nil, []searchindex.Number{{Value: dec("9007199254740993"), Integer: true}}, nil},
		{"Range under number", []string{`{"low":{"value":0.1}}`}, []string{"Range"}, nil, nil, []string{}},
	} {
		typed := map[string][]string{}
		for i, r := range tc.raw {
			v, _ := readJSON(r)
			key := r
			if s, ok := v.(string); ok {
				key = s
			}
			typed[key] = append(typed[key], tc.types[i])
		}
		d := diffOf(func(c cmpCtx) { compareNumbers(c, typed, tc.old, tc.got) }, plain, tc.raw...)
		checkDiffClasses(t, tc.name, d, tc.classes)
	}
}

// checkDiffClasses: nil exige una diferencia sin explicar; si no, las clases
// exactas, con las de una misma diferencia juntas (dateClasses).
func checkDiffClasses(t *testing.T, name string, d *diffCount, classes []string) {
	t.Helper()
	if (classes == nil) != (len(d.unexplained) > 0) {
		t.Errorf("%s: classes %v, unexplained %v", name, d.classes, d.unexplained)
		return
	}
	if classes == nil {
		return
	}
	var got []string
	for class, n := range d.classes {
		for range n {
			got = append(got, class)
		}
	}
	want := slices.Clone(classes)
	if len(want) > 1 {
		want = []string{dateClasses(want...)}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("%s: classes %v, want %v", name, got, want)
	}
}

// SampledData.data con un código (R5, «decimal values or codes»): el código
// no es un valor. Donde la versión no los admite, el dato no se lee y
// searchindex no indexa nada.
func TestDiffSampledDataCodes(t *testing.T) {
	canon, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	sp := searchindex.SearchParameter{Code: "x", Type: "quantity", Expression: "Observation.value"}
	raw := `{"origin":{"value":10,"unit":"mV"},"factor":2,"data":"1 ARTIFACT 3"}`
	mv := func(v string) *searchindex.Quantity { return &searchindex.Quantity{Value: dec(v), Unit: "mV"} }
	bounds := []searchindex.Quantity{{Range: true, Unit: "mV", Low: mv("12"), High: mv("16")}}
	old := []oldQuantity{oq("0", "", "", "", "0", "")}
	for _, tc := range []struct {
		name    string
		codes   bool
		got     []searchindex.Quantity
		classes []string
	}{
		{"codes allowed", true, bounds, []string{classQtySampled}},
		{"codes allowed, data dropped", true, nil, nil},
		{"only decimals", false, nil, []string{classQtySampled}},
		{"only decimals, data read", false, bounds, nil},
	} {
		d := newDiffCount()
		c := cmpCtx{d: d, where: "x", sp: sp, raw: rawEval{Count: 1, Values: []string{raw}}, sampledCodes: tc.codes}
		compareQuantities(c, canon, map[string][]string{raw: {"SampledData"}}, old, tc.got)
		checkDiffClasses(t, tc.name, d, tc.classes)
	}
}

// Ronda 1 del review del 003 (Codex 3, Fable 2): la clase de unidad sin
// conversión racional se prueba con gofhir/ucum, no con el canonicalizador de
// searchindex, y con el canónico de server recalculado.
func TestDiffNoRationalProof(t *testing.T) {
	ucumQ := func(v, code string) searchindex.Quantity {
		return searchindex.Quantity{Value: dec(v), System: ucumSystem, Code: code}
	}
	for _, tc := range []struct {
		name string
		old  oldQuantity
		q    searchindex.Quantity
		want string
	}{
		{"dB", oq("3", ucumSystem, "dB", "", "1.99526231496888", "1"), ucumQ("3", "dB"), classQtyNoRational},
		{"rational unit", oq("5", ucumSystem, "mg/dL", "", "50", "g.m-3"), ucumQ("5", "mg/dL"), "?"},
		{"fabricated server form", oq("3", ucumSystem, "dB", "", "999999999", "kg"), ucumQ("3", "dB"), "?"},
		{"server form of another value", oq("3", ucumSystem, "dB", "", "1.99526231496888", "1"), ucumQ("4", "dB"), "?"},
		{"outside UCUM", oq("3", "http://example.org", "dB", "", "1.99526231496888", "1"), searchindex.Quantity{Value: dec("3"), System: "http://example.org", Code: "dB"}, "?"},
	} {
		if got := canonicalClass(tc.old, tc.q); got != tc.want {
			t.Errorf("%s: class %q, want %q", tc.name, got, tc.want)
		}
	}
}
