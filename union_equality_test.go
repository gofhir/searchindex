package searchindex_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/shopspring/decimal"
)

// La igualdad con que la unión de FHIRPath elimina duplicados (plan 004 §7.3
// C y §7.7, P7-4). FHIRPath N1 §6.5.1 (union): «eliminating any duplicate
// values using = (Equals)»; §6.1.1 (=): un tipo complejo es igual si cada
// propiedad hija lo es, recursivamente, y los primitivos se comparan con su
// tipo. Solo true deduplica: false y vacío no. La tabla trabaja sobre las
// hojas de un elemento, por ubicación relativa: el orden de las claves no
// cuenta, el de los arreglos sí (va en el índice de la ubicación), y las
// extensiones de un primitivo son hojas como las demás.

// typedLeaf es una hoja con su tipo FHIR.
type typedLeaf struct{ typ, value string }

// decimalTypes se comparan por valor: «1.0 = 1.00» (§6.1.1, Decimal: los
// ceros finales no cuentan).
var decimalTypes = map[string]bool{"decimal": true, "integer": true, "positiveInt": true, "unsignedInt": true, "integer64": true}

var dateTimeForm = regexp.MustCompile(`^(\d{4}(?:-\d{2}(?:-\d{2})?)?)(?:T(\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?)(Z|[+-]\d{2}:\d{2})?)?$`)

// leafEqual: N1 §6.1.1 para un primitivo FHIR.
func leafEqual(a, b typedLeaf) bool {
	switch {
	case decimalTypes[a.typ] && decimalTypes[b.typ]:
		da, err1 := decimal.NewFromString(a.value)
		db, err2 := decimal.NewFromString(b.value)
		return err1 == nil && err2 == nil && da.Equal(db)
	case unionDateTypes[a.typ] && unionDateTypes[b.typ]:
		return dateTimeEqual(a.value, b.value)
	case a.typ == "time" && b.typ == "time":
		return dateTimeEqual("0001-01-01T"+a.value, "0001-01-01T"+b.value)
	}
	return a.value == b.value
}

var unionDateTypes = map[string]bool{"date": true, "dateTime": true, "instant": true}

// dateTimeEqual: §6.1.1, Date/DateTime/Time. Con precisiones distintas el
// resultado es vacío (no deduplica); segundos y milisegundos son una sola
// precisión; con zona en los dos, se comparan los instantes; con zona en uno
// solo, vacío.
func dateTimeEqual(a, b string) bool {
	ma, mb := dateTimeForm.FindStringSubmatch(a), dateTimeForm.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return a == b
	}
	precision := func(m []string) string {
		p := fmt.Sprint(len(m[1]))
		if m[2] != "" {
			p += "T" + fmt.Sprint(min(len(m[2]), 8))
		}
		return p
	}
	if precision(ma) != precision(mb) || (ma[3] == "") != (mb[3] == "") {
		return false
	}
	if ma[2] == "" {
		return ma[1] == mb[1]
	}
	parse := func(m []string) (time.Time, error) {
		zone := m[3]
		if zone == "" {
			zone = "Z"
		}
		return time.Parse(time.RFC3339Nano, m[1]+"T"+m[2]+zone)
	}
	ta, err1 := parse(ma)
	tb, err2 := parse(mb)
	return err1 == nil && err2 == nil && ta.Equal(tb)
}

// elementsEqual: dos elementos son iguales si tienen las mismas hojas y cada
// par es igual.
func elementsEqual(a, b map[string]typedLeaf) bool {
	if len(a) != len(b) {
		return false
	}
	for rel, la := range a {
		lb, ok := b[rel]
		if !ok || !leafEqual(la, lb) {
			return false
		}
	}
	return true
}

// subtree: las hojas de gen bajo una ubicación, por ubicación relativa.
func (lv leaves) subtree(loc string) map[string]typedLeaf {
	out := map[string]typedLeaf{}
	for _, n := range lv.nodes {
		if n.Location != loc && under(n.Location, loc) {
			out[strings.TrimPrefix(n.Location, loc)] = typedLeaf{n.Type, n.Value}
		}
	}
	return out
}

// unionLosses son los pares en que fhirpath no sigue la tabla de §6.1.1, con
// su motivo. El test falla si alguno deja de diferir, para retirarlo.
var unionLosses = func() map[string]string {
	// fhirpath v1.16.6 compara los hijos de un objeto como texto, no con =
	// de su tipo: los primitivos sueltos sí dan true (plan 004, anexo C;
	// gofhir/fhirpath#240).
	const objectEquality = "fhirpath v1.16.6: object equality compares children as text, not with = (gofhir/fhirpath#240)"
	return map[string]string{
		"same instant, other offset": objectEquality,
		"Z and +00:00":               objectEquality,
		"seconds and milliseconds":   objectEquality,
	}
}()

// TestUnionEquality compara la unión de fhirpath con la tabla, en los dos
// sentidos, sobre dos components que difieren en una sola cosa (plan 004
// §7.7, P7-4). Una diferencia es un defecto de fhirpath o de la tabla: se
// verifica contra N1 y, si es de fhirpath, va a unionLosses con su issue.
func TestUnionEquality(t *testing.T) {
	code := `"code":{"coding":[{"system":"http://loinc.org","code":"A"}]}`
	codeLeaves := map[string]typedLeaf{".code.coding[0].system": {"uri", "http://loinc.org"}, ".code.coding[0].code": {"code", "A"}}
	with := func(extra map[string]typedLeaf) map[string]typedLeaf {
		out := map[string]typedLeaf{}
		for k, v := range codeLeaves {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	qty := func(v, unit string) (string, map[string]typedLeaf) {
		return `{` + code + `,"valueQuantity":{"value":` + v + `,"system":"http://unitsofmeasure.org","code":"` + unit + `"}}`,
			with(map[string]typedLeaf{".valueQuantity.value": {"decimal", v}, ".valueQuantity.system": {"uri", "http://unitsofmeasure.org"}, ".valueQuantity.code": {"code", unit}})
	}
	dt := func(v string) (string, map[string]typedLeaf) {
		return `{` + code + `,"valueDateTime":"` + v + `"}`, with(map[string]typedLeaf{".valueDateTime": {"dateTime", v}})
	}
	str := func(raw, decoded string) (string, map[string]typedLeaf) {
		return `{` + code + `,"valueString":"` + raw + `"}`, with(map[string]typedLeaf{".valueString": {"string", decoded}})
	}
	type side struct {
		json   string
		leaves map[string]typedLeaf
	}
	s := func(j string, l map[string]typedLeaf) side { return side{j, l} }
	reordered := `{"valueString":"x",` + code + `}`
	extended := `{` + code + `,"valueString":"x","_valueString":{"extension":[{"url":"http://example.org/x","valueBoolean":true}]}}`
	extendedLeaves := with(map[string]typedLeaf{".valueString": {"string", "x"}, "._valueString.extension[0].url": {"uri", "http://example.org/x"}, "._valueString.extension[0].valueBoolean": {"boolean", "true"}})
	twoCodings := func(a, b string) (string, map[string]typedLeaf) {
		return `{"code":{"coding":[{"system":"http://loinc.org","code":"` + a + `"},{"system":"http://loinc.org","code":"` + b + `"}]}}`,
			map[string]typedLeaf{".code.coding[0].system": {"uri", "http://loinc.org"}, ".code.coding[0].code": {"code", a}, ".code.coding[1].system": {"uri", "http://loinc.org"}, ".code.coding[1].code": {"code", b}}
	}
	_, xLeaves := str("x", "x")
	for _, tc := range []struct {
		name string
		a, b side
	}{
		{"identical", s(qty("120", "mm[Hg]")), s(qty("120", "mm[Hg]"))},
		{"decimal trailing zeros", s(qty("1.0", "m")), s(qty("1.00", "m"))},
		{"another decimal", s(qty("1.0", "m")), s(qty("1.1", "m"))},
		{"units not converted", s(qty("1", "m")), s(qty("100", "cm"))},
		{"escaped string", s(str(`é`, "é")), s(str("é", "é"))},
		{"string case", s(str("a", "a")), s(str("A", "A"))},
		{"key order", s(str("x", "x")), s(reordered, xLeaves)},
		{"a primitive extension", s(str("x", "x")), s(extended, extendedLeaves)},
		{"coding order", s(twoCodings("A", "B")), s(twoCodings("B", "A"))},
		{"same instant, other offset", s(dt("2020-01-01T10:00:00Z")), s(dt("2020-01-01T12:00:00+02:00"))},
		{"Z and +00:00", s(dt("2020-01-01T10:00:00Z")), s(dt("2020-01-01T10:00:00+00:00"))},
		{"seconds and milliseconds", s(dt("2020-01-01T10:00:00Z")), s(dt("2020-01-01T10:00:00.000Z"))},
		{"date and dateTime", s(dt("2020-01-01")), s(dt("2020-01-01T00:00:00Z"))},
		{"another instant", s(dt("2020-01-01T10:00:00Z")), s(dt("2020-01-01T10:00:01Z"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, v := range versions {
				res := obsWith(`,"component":[` + tc.a.json + `,` + tc.b.json + `]`)
				col, err := fhirpath.MustNewDocument([]byte(res)).EvaluateWithOptions(fhirpath.MustCompile("Observation.component | Observation.component"), fhirpath.WithModel(v.model))
				if err != nil {
					t.Fatal(err)
				}
				want := 2
				if elementsEqual(tc.a.leaves, tc.b.leaves) {
					want = 1
				}
				loss, known := unionLosses[tc.name]
				switch {
				case len(col) != want && !known:
					t.Errorf("%s: fhirpath's union keeps %d elements, the N1 §6.1.1 table %d", v.name, len(col), want)
				case len(col) == want && known:
					t.Errorf("%s: fhirpath now follows the table; remove the known loss (%s)", v.name, loss)
				}
			}
		})
	}
}
