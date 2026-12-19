package searchindex_test

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

// Casos escritos a mano del plan 003 §2.3. Los valores esperados salen de la
// prosa: R4 search.html §3.1.1.4.6 (number) y §3.1.1.4.11 (quantity), R5
// §3.2.1.5.9 y §3.2.1.5.10, la tabla cruzada (R4 §3.1.1.9, R5 §3.2.1.11) y
// datatypes.html (decimal, Quantity, Range, SampledData, Money). No se
// obtienen ejecutando el extractor.

const (
	ucumSystem = "http://unitsofmeasure.org"
	isoSystem  = "urn:iso:std:iso:4217"
)

// Los motivos de las advertencias del plan 003 §2.1.1, copiados a propósito:
// son parte del contrato.
const (
	wantQuantityNoValue   = "quantity without value"
	wantRangeNoBound      = "Range without low or high value"
	wantRangeBoundNoValue = "Range bound without value"
	wantRangeUnits        = "Range bounds with different units"
	wantSampledNoData     = "SampledData without values"
	wantSampledUnreadable = "SampledData with data or factor that is not a decimal"
	wantSampledNoOrigin   = "SampledData origin without value"
)

// dec lee un decimal esperado tal como lo escribe la especificación,
// conservando su escala.
func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// sameDecimal: el mismo valor y la misma escala. 0.010 y 0.01 son distintos
// (datatypes.html, decimal: «the original precision should be preserved»).
func sameDecimal(a, b decimal.Decimal) bool {
	return a.Equal(b) && a.Exponent() == b.Exponent()
}

func paramWarnings(r searchindex.Result, param string) []string {
	var out []string
	for _, w := range r.Warnings {
		if w.Param == param {
			out = append(out, w.Reason)
		}
	}
	sort.Strings(out)
	return out
}

func checkWarnings(t *testing.T, name string, r searchindex.Result, param string, want []string) {
	t.Helper()
	w := slices.Clone(want)
	sort.Strings(w)
	if got := paramWarnings(r, param); !slices.Equal(got, w) {
		t.Errorf("%s: warnings %q, want %q", name, got, w)
	}
}

// unsupportedType: el Extractor reportó en Unsupported el tipo de valor para
// el parámetro.
func unsupportedType(e *searchindex.Extractor, code, valueType string) bool {
	for _, u := range e.Unsupported() {
		if u.Param == code && u.ValueType == valueType {
			return true
		}
	}
	return false
}

// --- number (R4 §3.1.1.4.6, R5 §3.2.1.5.9) -------------------------------

type numberCase struct {
	name     string
	versions string // vacía: todas; si no, las versiones separadas por coma
	res      string
	param    string
	want     []searchindex.Number
	warns    []string
}

func inVersion(list, name string) bool {
	return list == "" || slices.Contains(strings.Split(list, ","), name)
}

// factorOverride: el decimal de ChargeItem, que R5 movió a
// totalPriceComponent.factor.
func factorOverride(v version, value string) string {
	if v.name == "R5" {
		return `{"resourceType":"ChargeItem","status":"billed","code":{"text":"x"},"subject":{"reference":"Patient/1"},"totalPriceComponent":[{"type":"base","factor":` + value + `}]}`
	}
	return `{"resourceType":"ChargeItem","status":"billed","code":{"text":"x"},"subject":{"reference":"Patient/1"},"factorOverride":` + value + `}`
}

func TestNumber(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		decimalCase := func(name, text string) numberCase {
			return numberCase{name: name, res: factorOverride(v, text), param: "factor-override", want: []searchindex.Number{{Value: dec(text)}}}
		}
		cases := []numberCase{
			// «the number 2.0 has an implicit range of 1.95 to 2.05»: la
			// escala es parte del valor.
			decimalCase("decimal with its scale", "2.0"),
			// «100 and 1.00e2 both have the same number of significant
			// digits - three»; 1e2 tiene una.
			decimalCase("decimal without fraction", "100"),
			decimalCase("exponent with three digits", "1.00e2"),
			decimalCase("exponent with one digit", "1e2"),
			decimalCase("negative exponent", "5.40e-3"),
			// «0.010 is regarded as different to 0.01» (datatypes, decimal).
			decimalCase("trailing zero", "0.010"),
			decimalCase("without trailing zero", "0.01"),
			decimalCase("negative", "-1.5"),
			// integer: «searching is based on exact matches» (§3.1.1.4.6).
			{name: "integer", versions: "R4,R4B", param: "variant-start",
				res:  `{"resourceType":"MolecularSequence","coordinateSystem":0,"variant":[{"start":5},{"start":-3}]}`,
				want: []searchindex.Number{{Value: dec("5"), Integer: true}, {Value: dec("-3"), Integer: true}}},
			// unsignedInt deriva de integer (baseDefinition).
			{name: "unsignedInt", versions: "R5", param: "recruitment-actual",
				res:  `{"resourceType":"ResearchStudy","status":"active","recruitment":{"actualNumber":12}}`,
				want: []searchindex.Number{{Value: dec("12"), Integer: true}}},
			// RiskAssessment.prediction.probability[x]: decimal o Range; la
			// tabla cruzada no admite Range en number (la cuenta
			// TestNumberUnsupported).
			{name: "decimal under probability", versions: "R4,R4B", param: "probability",
				res:  `{"resourceType":"RiskAssessment","status":"final","subject":{"reference":"Patient/1"},"prediction":[{"probabilityDecimal":0.25}]}`,
				want: []searchindex.Number{{Value: dec("0.25")}}},
			// Pérdida conocida (plan 003, anexo B): fhirpath lee como ausente
			// un decimal fuera de types.DecimalDigits, y el elemento no llega
			// a la regla; ni número ni advertencia. 1e999 todavía se lee.
			{name: "known loss: decimal beyond fhirpath DecimalDigits", res: factorOverride(v, "1e1000"), param: "factor-override"},
			decimalCase("largest exponent fhirpath reads", "1e999"),
		}
		for _, c := range cases {
			if !inVersion(c.versions, v.name) {
				continue
			}
			r := extract(t, e, c.res)
			got := r.Index.Numbers[c.param]
			if len(got) != len(c.want) {
				t.Errorf("%s: %d numbers %v, want %v (warnings %v)", c.name, len(got), got, c.want, r.Warnings)
				continue
			}
			for i, w := range c.want {
				if !sameDecimal(got[i].Value, w.Value) || got[i].Integer != w.Integer {
					t.Errorf("%s: number %d = %s (exp %d, integer %v), want %s (exp %d, integer %v)", c.name, i,
						got[i].Value, got[i].Value.Exponent(), got[i].Integer, w.Value, w.Value.Exponent(), w.Integer)
				}
			}
			checkWarnings(t, c.name, r, c.param, c.warns)
		}
	})
}

// La tabla cruzada (R4 §3.1.1.9, R5 §3.2.1.11) no admite Range en number, ni
// integer64 (R5: deriva de PrimitiveType y no figura en la tabla).
func TestNumberUnsupported(t *testing.T) {
	param := sp("test-number", "number", "Parameters", "Parameters.parameter.value")
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := extractorWith(t, v, param)
			values := map[string]string{"Range": `"valueRange":{"low":{"value":1},"high":{"value":2}}`}
			if v.name == "R5" {
				values["integer64"] = `"valueInteger64":"9007199254740993"`
			}
			for typ, field := range values {
				r := extract(t, e, `{"resourceType":"Parameters","parameter":[{"name":"x",`+field+`}]}`)
				if n := r.Index.Numbers[param.Code]; len(n) != 0 {
					t.Errorf("%s: indexed %v", typ, n)
				}
				if !unsupportedType(e, param.Code, typ) {
					t.Errorf("%s: not in Unsupported: %v", typ, e.Unsupported())
				}
			}
		})
	}
	// RiskAssessment-probability no filtra el tipo en R4 y R4B y alcanza un
	// Range.
	for _, v := range versions[:2] {
		t.Run(v.name+" probability", func(t *testing.T) {
			e := newExtractor(t, v)
			r := extract(t, e, `{"resourceType":"RiskAssessment","status":"final","subject":{"reference":"Patient/1"},"prediction":[{"probabilityRange":{"low":{"value":0.1},"high":{"value":0.2}}}]}`)
			if n := r.Index.Numbers["probability"]; len(n) != 0 {
				t.Errorf("Range indexed under number: %v", n)
			}
			if !unsupportedType(e, "probability", "Range") {
				t.Errorf("Range not in Unsupported: %v", e.Unsupported())
			}
		})
	}
}

// --- quantity (R4 §3.1.1.4.11, R5 §3.2.1.5.10) ---------------------------

type quantityCase struct {
	name     string
	versions string
	res      string
	param    string
	want     []searchindex.Quantity
	warns    []string
}

func qty(value, comparator, system, code, unit string) searchindex.Quantity {
	return searchindex.Quantity{Value: dec(value), Comparator: comparator, System: system, Code: code, Unit: unit}
}

// rng es un Range esperado; los límites nil quedan abiertos.
func rng(system, code, unit string, low, high *searchindex.Quantity) searchindex.Quantity {
	return searchindex.Quantity{Range: true, System: system, Code: code, Unit: unit, Low: low, High: high}
}

func bound(value, system, code, unit string) *searchindex.Quantity {
	q := qty(value, "", system, code, unit)
	return &q
}

func observation(field, value string) string {
	return `{"resourceType":"Observation","status":"final","code":{"text":"x"},"` + field + `":` + value + `}`
}

func condition(field, value string) string {
	return `{"resourceType":"Condition","subject":{"reference":"Patient/1"},"` + field + `":` + value + `}`
}

// sampledData: en R5 SampledData exige interval e intervalUnit en lugar de
// period (datatypes, SampledData).
func sampledData(v version, rest string) string {
	if v.name == "R5" {
		return `{"interval":1,"intervalUnit":"ms",` + rest + `}`
	}
	return `{"period":1,` + rest + `}`
}

func TestQuantity(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		ageA := func(value string) string {
			return `{"value":` + value + `,"unit":"a","system":"` + ucumSystem + `","code":"a"}`
		}
		cases := []quantityCase{
			{name: "Quantity", param: "value-quantity",
				res:  observation("valueQuantity", `{"value":5.4,"unit":"mg","system":"`+ucumSystem+`","code":"mg"}`),
				want: []searchindex.Quantity{qty("5.4", "", ucumSystem, "mg", "mg")}},
			// «The comparator element can never be ignored» (datatypes,
			// Quantity): se indexa tal como viene.
			{name: "comparator", param: "value-quantity",
				res:  observation("valueQuantity", `{"value":10,"comparator":"<","unit":"mg","system":"`+ucumSystem+`","code":"mg"}`),
				want: []searchindex.Quantity{qty("10", "<", ucumSystem, "mg", "mg")}},
			// R5 agrega ad («sufficient to achieve this total quantity»).
			{name: "comparator ad", versions: "R5", param: "value-quantity",
				res:  observation("valueQuantity", `{"value":10,"comparator":"ad","unit":"mg","system":"`+ucumSystem+`","code":"mg"}`),
				want: []searchindex.Quantity{qty("10", "ad", ucumSystem, "mg", "mg")}},
			{name: "value with exponent keeps its scale", param: "value-quantity",
				res:  observation("valueQuantity", `{"value":5.40e-3,"system":"`+ucumSystem+`","code":"g"}`),
				want: []searchindex.Quantity{qty("5.40e-3", "", ucumSystem, "g", "")}},
			// «5.4||mg [...] either the code (code) or the stated human unit
			// (unit)»: la unidad sola también se indexa.
			{name: "unit only", param: "value-quantity",
				res:  observation("valueQuantity", `{"value":3,"unit":"tablets"}`),
				want: []searchindex.Quantity{qty("3", "", "", "", "tablets")}},
			// Sin value no hay qué comparar; un 0 coincidiría con eq0
			// (DESIGN §7).
			{name: "without value", param: "value-quantity",
				res:   observation("valueQuantity", `{"unit":"mg","system":"`+ucumSystem+`","code":"mg"}`),
				warns: []string{wantQuantityNoValue}},
			// Age deriva de Quantity (baseDefinition).
			{name: "Age", param: "onset-age",
				res:  condition("onsetAge", ageA("42")),
				want: []searchindex.Quantity{qty("42", "", ucumSystem, "a", "a")}},
			// Duration: Encounter.length.
			{name: "Duration", param: "length",
				res:  `{"resourceType":"Encounter","status":"finished","class":{"code":"AMB"},"length":{"value":2,"unit":"h","system":"` + ucumSystem + `","code":"h"}}`,
				want: []searchindex.Quantity{qty("2", "", ucumSystem, "h", "h")}},
			// «If the target value is a Range [...] the target is explicitly
			// a range»; «The low and the high values are inclusive».
			{name: "Range", param: "onset-age",
				res:  condition("onsetRange", `{"low":`+ageA("10")+`,"high":`+ageA("20")+`}`),
				want: []searchindex.Quantity{rng(ucumSystem, "a", "a", bound("10", ucumSystem, "a", "a"), bound("20", ucumSystem, "a", "a"))}},
			// «If the low or high elements are missing, the meaning is that
			// the low or high boundaries are not known»: el límite queda
			// abierto.
			{name: "Range without high", param: "onset-age",
				res:  condition("onsetRange", `{"low":`+ageA("10")+`}`),
				want: []searchindex.Quantity{rng(ucumSystem, "a", "a", bound("10", ucumSystem, "a", "a"), nil)}},
			{name: "Range without low", param: "onset-age",
				res:  condition("onsetRange", `{"high":`+ageA("20")+`}`),
				want: []searchindex.Quantity{rng(ucumSystem, "a", "a", nil, bound("20", ucumSystem, "a", "a"))}},
			{name: "Range bound without value", param: "onset-age",
				res:   condition("onsetRange", `{"low":{"unit":"a","system":"`+ucumSystem+`","code":"a"},"high":`+ageA("20")+`}`),
				want:  []searchindex.Quantity{rng(ucumSystem, "a", "a", nil, bound("20", ucumSystem, "a", "a"))},
				warns: []string{wantRangeBoundNoValue}},
			{name: "Range without values", param: "onset-age",
				res:   condition("onsetRange", `{"high":{"unit":"a","system":"`+ucumSystem+`","code":"a"}}`),
				warns: []string{wantRangeNoBound}},
			// datatypes.html, Range: «the unit and code/system elements of the low or high
			// elements SHALL match». Si no coinciden, cada límite conserva
			// los suyos y el Range no tiene una unidad común.
			{name: "Range bounds with different units", param: "onset-age",
				res:   condition("onsetRange", `{"low":{"value":6,"unit":"mo","system":"`+ucumSystem+`","code":"mo"},"high":`+ageA("2")+`}`),
				want:  []searchindex.Quantity{rng("", "", "", bound("6", ucumSystem, "mo", "mo"), bound("2", ucumSystem, "a", "a"))},
				warns: []string{wantRangeUnits}},
			// SampledData: «just search on the bounds of the values in
			// sampled data» (descripción de Observation-value-quantity, las
			// tres versiones). Cada valor es data × factor + origin
			// (datatypes, SampledData); E, U y L no son valores. 1, 3 y -1
			// dan 12, 16 y 8.
			{name: "SampledData", param: "value-quantity",
				res:  observation("valueSampledData", sampledData(v, `"origin":{"value":10,"unit":"mV","system":"`+ucumSystem+`","code":"mV"},"factor":2,"dimensions":1,"data":"1 E 3 -1 U L"`)),
				want: []searchindex.Quantity{rng(ucumSystem, "mV", "mV", bound("8", ucumSystem, "mV", "mV"), bound("16", ucumSystem, "mV", "mV"))}},
			// factor por defecto 1.
			{name: "SampledData without factor", param: "value-quantity",
				res:  observation("valueSampledData", sampledData(v, `"origin":{"value":0.5,"unit":"mV","system":"`+ucumSystem+`","code":"mV"},"dimensions":2,"data":"1.25 -2"`)),
				want: []searchindex.Quantity{rng(ucumSystem, "mV", "mV", bound("-1.5", ucumSystem, "mV", "mV"), bound("1.75", ucumSystem, "mV", "mV"))}},
			// R5: «decimal values or codes»; codeMap da el significado de
			// los códigos, que no son valores. R4 y R4B solo admiten
			// decimales y E, L o U.
			{name: "SampledData with codes", versions: "R5", param: "value-quantity",
				res:  observation("valueSampledData", sampledData(v, `"origin":{"value":10,"unit":"mV","system":"`+ucumSystem+`","code":"mV"},"factor":2,"dimensions":1,"codeMap":"http://example.org/ConceptMap/artifacts","data":"1 ARTIFACT 3 -1"`)),
				want: []searchindex.Quantity{rng(ucumSystem, "mV", "mV", bound("8", ucumSystem, "mV", "mV"), bound("16", ucumSystem, "mV", "mV"))}},
			{name: "SampledData with a code where only decimals are allowed", versions: "R4,R4B", param: "value-quantity",
				res:   observation("valueSampledData", sampledData(v, `"origin":{"value":10,"unit":"mV","system":"`+ucumSystem+`","code":"mV"},"factor":2,"dimensions":1,"data":"1 ARTIFACT 3 -1"`)),
				warns: []string{wantSampledUnreadable}},
			{name: "SampledData origin without value", param: "value-quantity",
				res:   observation("valueSampledData", sampledData(v, `"origin":{"unit":"mV","system":"`+ucumSystem+`","code":"mV"},"dimensions":1,"data":"1 2"`)),
				warns: []string{wantSampledNoOrigin}},
			// Range.low y high son SimpleQuantity, que prohíbe comparator
			// (sqty-1). El dato es inválido; el límite conserva lo que trae,
			// como cualquier Quantity (nada se descarta en silencio).
			{name: "Range bound with comparator", param: "onset-age",
				res:  condition("onsetRange", `{"low":{"value":10,"comparator":"<","unit":"a","system":"`+ucumSystem+`","code":"a"},"high":`+ageA("20")+`}`),
				want: []searchindex.Quantity{rng(ucumSystem, "a", "a", func() *searchindex.Quantity { q := qty("10", "<", ucumSystem, "a", "a"); return &q }(), bound("20", ucumSystem, "a", "a"))}},
			{name: "SampledData without data", param: "value-quantity",
				res:   observation("valueSampledData", sampledData(v, `"origin":{"value":0,"unit":"mV","system":"`+ucumSystem+`","code":"mV"},"dimensions":1,"data":"E U L"`)),
				warns: []string{wantSampledNoData}},
			// Money: el sistema es el del binding requerido de
			// Money.currency (ValueSet currencies, urn:iso:std:iso:4217 en
			// las tres versiones).
			{name: "Money", param: "totalnet",
				res:  `{"resourceType":"Invoice","status":"issued","totalNet":{"value":100.50,"currency":"USD"}}`,
				want: []searchindex.Quantity{qty("100.50", "", isoSystem, "USD", "")}},
			{name: "Money without currency", param: "totalnet",
				res:  `{"resourceType":"Invoice","status":"issued","totalNet":{"value":5}}`,
				want: []searchindex.Quantity{qty("5", "", "", "", "")}},
		}
		for _, c := range cases {
			if !inVersion(c.versions, v.name) {
				continue
			}
			r := extract(t, e, c.res)
			checkQuantities(t, c.name, r.Index.Quantities[c.param], c.want, r)
			checkWarnings(t, c.name, r, c.param, c.warns)
		}
	})
}

func checkQuantities(t *testing.T, name string, got, want []searchindex.Quantity, r searchindex.Result) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d quantities %v, want %v (warnings %v)", name, len(got), got, want, r.Warnings)
		return
	}
	for i := range want {
		if d := quantityDiff(got[i], want[i]); d != "" {
			t.Errorf("%s: quantity %d: %s", name, i, d)
		}
	}
}

// quantityDiff describe la primera diferencia entre dos cantidades, o "".
func quantityDiff(g, w searchindex.Quantity) string {
	switch {
	case g.Range != w.Range:
		return "Range differs"
	case !w.Range && !sameDecimal(g.Value, w.Value):
		return "value " + g.Value.String() + ", want " + w.Value.String()
	case g.Comparator != w.Comparator:
		return "comparator " + g.Comparator + ", want " + w.Comparator
	case g.System != w.System || g.Code != w.Code || g.Unit != w.Unit:
		return "unit " + g.System + "|" + g.Code + "|" + g.Unit + ", want " + w.System + "|" + w.Code + "|" + w.Unit
	case (g.Canonical == nil) != (w.Canonical == nil):
		return "canonical presence differs"
	// El canónico se compara por valor: su escala es la del redondeo.
	case g.Canonical != nil && (!g.Canonical.Value.Equal(w.Canonical.Value) || g.Canonical.Code != w.Canonical.Code || g.Canonical.Exact != w.Canonical.Exact):
		return "canonical " + g.Canonical.Value.String() + " " + g.Canonical.Code + ", want " + w.Canonical.Value.String() + " " + w.Canonical.Code
	}
	for _, b := range [][2]*searchindex.Quantity{{g.Low, w.Low}, {g.High, w.High}} {
		if (b[0] == nil) != (b[1] == nil) {
			return "bound presence differs"
		}
		if b[0] != nil {
			if d := quantityDiff(*b[0], *b[1]); d != "" {
				return "bound: " + d
			}
		}
	}
	return ""
}

// La tabla cruzada no usa Count, Distance ni Ratio en búsqueda, aunque Count
// y Distance deriven de Quantity: la exclusión precede a la herencia (plan
// 003, C4).
func TestQuantityUnsupported(t *testing.T) {
	param := sp("test-quantity", "quantity", "Parameters", "Parameters.parameter.value")
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := extractorWith(t, v, param)
			for typ, field := range map[string]string{
				"Count":    `"valueCount":{"value":3,"system":"` + ucumSystem + `","code":"1"}`,
				"Distance": `"valueDistance":{"value":3,"system":"` + ucumSystem + `","code":"m"}`,
				"Ratio":    `"valueRatio":{"numerator":{"value":1},"denominator":{"value":2}}`,
			} {
				r := extract(t, e, `{"resourceType":"Parameters","parameter":[{"name":"x",`+field+`}]}`)
				if q := r.Index.Quantities[param.Code]; len(q) != 0 {
					t.Errorf("%s: indexed %v", typ, q)
				}
				if !unsupportedType(e, param.Code, typ) {
					t.Errorf("%s: not in Unsupported: %v", typ, e.Unsupported())
				}
			}
		})
	}
}

// --- forma canónica desde el extractor (D1, plan 003 §2.1) ----------------

func canonicalExtractor(t testing.TB, v version) *searchindex.Extractor {
	t.Helper()
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	c, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, Quantities: c})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func canon(value, code string, exact bool) *searchindex.CanonicalQuantity {
	return &searchindex.CanonicalQuantity{Value: dec(value), Code: code, Exact: exact}
}

func withCanon(q searchindex.Quantity, c *searchindex.CanonicalQuantity) searchindex.Quantity {
	q.Canonical = c
	return q
}

func TestQuantityCanonical(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := canonicalExtractor(t, v)
			ucumQ := func(value, code string) string {
				return `{"value":` + value + `,"system":"` + ucumSystem + `","code":"` + code + `"}`
			}
			// 1 a = 365.25 d = 31 557 600 s (UCUM, unidad a_j).
			yearBound := func(value, seconds string) *searchindex.Quantity {
				b := withCanon(qty(value, "", ucumSystem, "a", ""), canon(seconds, "s", true))
				return &b
			}
			for _, c := range []quantityCase{
				// 1 mg = 10^-3 g.
				{name: "mg", param: "value-quantity", res: observation("valueQuantity", ucumQ("5.4", "mg")),
					want: []searchindex.Quantity{withCanon(qty("5.4", "", ucumSystem, "mg", ""), canon("0.0054", "g", true))}},
				// t(K) = t(°C) + 273.15.
				{name: "Cel", param: "value-quantity", res: observation("valueQuantity", ucumQ("37", "Cel")),
					want: []searchindex.Quantity{withCanon(qty("37", "", ucumSystem, "Cel", ""), canon("310.15", "K", true))}},
				// Escala no racional: sin forma canónica, sin advertencia.
				{name: "pH", param: "value-quantity", res: observation("valueQuantity", ucumQ("7", "[pH]")),
					want: []searchindex.Quantity{qty("7", "", ucumSystem, "[pH]", "")}},
				// Solo con System = UCUM (%ucum, FHIRPath).
				{name: "other system", param: "value-quantity",
					res:  observation("valueQuantity", `{"value":5.4,"system":"http://example.org/units","code":"mg"}`),
					want: []searchindex.Quantity{qty("5.4", "", "http://example.org/units", "mg", "")}},
				{name: "unit only", param: "value-quantity", res: observation("valueQuantity", `{"value":5.4,"unit":"mg"}`),
					want: []searchindex.Quantity{qty("5.4", "", "", "", "mg")}},
				{name: "Money", param: "totalnet", res: `{"resourceType":"Invoice","status":"issued","totalNet":{"value":1,"currency":"USD"}}`,
					want: []searchindex.Quantity{qty("1", "", isoSystem, "USD", "")}},
				// Cada límite de un Range lleva su forma canónica; el Range no.
				{name: "Range", param: "onset-age",
					res:  condition("onsetRange", `{"low":`+ucumQ("10", "a")+`,"high":`+ucumQ("20", "a")+`}`),
					want: []searchindex.Quantity{rng(ucumSystem, "a", "", yearBound("10", "315576000"), yearBound("20", "631152000"))}},
				// C7: fhirpath acota cada decimal a DecimalDigits (1000) cifras
				// a cada lado del punto. Dentro, la conversión es exacta.
				{name: "exponent within fhirpath's bound", param: "value-quantity", res: observation("valueQuantity", ucumQ("1e999", "g")),
					want: []searchindex.Quantity{withCanon(qty("1e999", "", ucumSystem, "g", ""), canon("1e999", "g", true))}},
				// Pérdida conocida (plan 003 §2.1.1): fuera de esa cota fhirpath
				// lee el valor como ausente, y la cantidad queda sin entrada,
				// como una sin value.
				{name: "exponent beyond fhirpath's bound", param: "value-quantity", res: observation("valueQuantity", ucumQ("1e1000", "g")),
					warns: []string{wantQuantityNoValue}},
				{name: "negative exponent beyond fhirpath's bound", param: "value-quantity", res: observation("valueQuantity", ucumQ("1e-1001", "g")),
					warns: []string{wantQuantityNoValue}},
			} {
				r := extract(t, e, c.res)
				checkQuantities(t, c.name, r.Index.Quantities[c.param], c.want, r)
				checkWarnings(t, c.name, r, c.param, c.warns)
			}
		})
	}
}

// --- metamórficos (plan 003 §2.3) ----------------------------------------

func TestQuantityMetamorphic(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, _ *searchindex.Extractor) {
		e := canonicalExtractor(t, v)
		one := func(res string) searchindex.Quantity {
			t.Helper()
			r := extract(t, e, res)
			q := r.Index.Quantities["value-quantity"]
			if len(q) != 1 {
				t.Fatalf("%s: %d quantities %v", res, len(q), q)
			}
			return q[0]
		}
		// 1000 mg y 1 g: el mismo canónico.
		a := one(observation("valueQuantity", `{"value":1000,"system":"`+ucumSystem+`","code":"mg"}`))
		b := one(observation("valueQuantity", `{"value":1,"system":"`+ucumSystem+`","code":"g"}`))
		if a.Canonical == nil || b.Canonical == nil || !a.Canonical.Value.Equal(b.Canonical.Value) || a.Canonical.Code != b.Canonical.Code {
			t.Errorf("1000 mg and 1 g: canonical %v and %v", a.Canonical, b.Canonical)
		}
		// 1.0 y 1.00: el mismo valor, distinta escala.
		c := one(observation("valueQuantity", `{"value":1.0,"system":"`+ucumSystem+`","code":"g"}`))
		d := one(observation("valueQuantity", `{"value":1.00,"system":"`+ucumSystem+`","code":"g"}`))
		if !c.Value.Equal(d.Value) || c.Value.Exponent() == d.Value.Exponent() {
			t.Errorf("1.0 and 1.00: %s (exp %d) and %s (exp %d)", c.Value, c.Value.Exponent(), d.Value, d.Value.Exponent())
		}
		// Las claves reordenadas y una extensión desconocida no cambian nada.
		base := one(observation("valueQuantity", `{"value":5.40,"comparator":"<","unit":"mg","system":"`+ucumSystem+`","code":"mg"}`))
		moved := one(`{"valueQuantity":{"code":"mg","extension":[{"url":"http://example.org/x","valueString":"y"}],"system":"` + ucumSystem + `","unit":"mg","comparator":"<","value":5.40},"code":{"text":"x"},"status":"final","resourceType":"Observation"}`)
		if d := quantityDiff(moved, base); d != "" {
			t.Errorf("reordered keys and an unknown extension: %s", d)
		}
	})
}

// Fuzzing de los valores numéricos del JSON (plan 003, C7): sin pánico, sin
// perder la escala, y sin una conversión desproporcionada.
func FuzzQuantityValue(f *testing.F) {
	for _, s := range []string{"1", "1.0", "1E2", "1e400", "-0", "0.010", "5.40e-3", "1e-1001", "123456789012345678901234567890", `"5"`, "true", "null"} {
		f.Add(s, "mg")
	}
	f.Add("98.6", "[degF]")
	f.Add("7", "[pH]")
	e := canonicalExtractor(f, versions[0])
	f.Fuzz(func(t *testing.T, value, code string) {
		res := observation("valueQuantity", `{"value":`+value+`,"system":"`+ucumSystem+`","code":`+strconv.Quote(code)+`}`)
		r, err := e.Extract("Observation", []byte(res), nil)
		if err != nil {
			return // un texto que no es JSON válido
		}
		q := r.Index.Quantities["value-quantity"]
		if len(q) == 0 {
			if !hasWarning(r, "value-quantity") {
				t.Errorf("%s: no quantity and no warning", res)
			}
			return
		}
		// El espacio alrededor de un número es JSON válido.
		want, err := decimal.NewFromString(strings.Trim(value, " \t\r\n"))
		if err != nil {
			t.Fatalf("%s: indexed %s from a value that is not a decimal", res, q[0].Value)
		}
		if !sameDecimal(q[0].Value, want) {
			t.Errorf("%s: value %s (exp %d), want exp %d", res, q[0].Value, q[0].Value.Exponent(), want.Exponent())
		}
	})
}
