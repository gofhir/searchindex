package searchindex_test

// El diferencial de number y quantity con el Extractor de server (plan 003
// §2.1, criterio 3). Como en las fechas (plan 002b), cada diferencia se
// explica con un valor de raw: la evaluación de la expresión con el
// fhirpath de server, sin modelo. El tipo de cada valor sale de evaluar la
// misma expresión con el modelo de la versión y emparejar por el JSON del
// elemento (prueba por valor, lección de la ronda 2 del 002b). Con el valor y
// su tipo se recalculan los dos lados: extractNumber y extractQuantity de
// server (internal/storage/index/extractor.go:1158-1210) y las reglas de la
// ADR-001.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"
	gucum "github.com/gofhir/ucum/v4"
	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

type oldNumber struct{ Param, Value string }

type oldQuantity struct {
	Param, Value, System, Code, Unit, ValueNormalized, CodeCanonical string
}

const (
	classQtyNoValue    = "server bug: server indexes a quantity without value as 0; searchindex indexes nothing and warns (DESIGN §7)"
	classQtyComparator = "server bug: server drops the comparator, which «can never be ignored» (datatypes.html, Quantity)"
	classQtyRange      = "server bug: server indexes a Range as a quantity of value 0; searchindex indexes its bounds (§3.1.1.4.11)"
	classQtySampled    = "server bug: server indexes a SampledData as a quantity of value 0; searchindex indexes the bounds of its data (plan 003, D3)"
	classQtyMoney      = "server bug: server drops Money.currency; searchindex indexes it with the system of its required binding (plan 003, D2)"
	classQtyNotUsed    = "deliberate: the cross-map does not use Count, Distance or Ratio in search; server indexes them (§3.1.1.9)"
	classQtyDrift      = "deliberate: server converts to the canonical form through float64; searchindex converts exactly (plan 003, D1)"
	classQtyNoRational = "deliberate: server canonicalizes with float64 a unit without a rational conversion; searchindex has no canonical form (plan 003 §2.1)"
	classQtyUnits      = "deliberate: a Range with bounds in different units has no common unit in searchindex (datatypes.html, Range)"
	classNumPerElement = "server bug: fhirpath yields number or quantity values (raw) and the Extractor per-element evaluation loses them"
	classNumUnionRep   = "server bug: per-element evaluation repeats a number or quantity value the FHIRPath union yields once (raw)"
)

// driftTolerance: la deriva relativa que se acepta entre el canónico de
// server (float64) y el exacto. Unas pocas operaciones en float64 pierden del
// orden de 1e-15; 1e-12 deja margen sin tapar un error de factor.
const driftTolerance = 1e-12

// ucumRef: los servicios de gofhir/ucum, sin el canonicalizador de
// searchindex. El exacto prueba que una unidad no tiene conversión racional;
// el de float64 es el que usa UCUMService de server (internal/terminology/ucum,
// con v4.2.0; el módulo usa v4.3.0, que conserva la misma API).
var ucumRef = sync.OnceValues(func() (struct {
	exact gucum.ExactService
	float gucum.Service
}, error) {
	var r struct {
		exact gucum.ExactService
		float gucum.Service
	}
	var err error
	if r.exact, err = gucum.NewExact(); err != nil {
		return r, err
	}
	r.float, err = gucum.New()
	return r, err
})

// noRationalProof: la clase classQtyNoRational exige las dos lecturas por
// valor. gofhir/ucum no tiene conversión racional para el código
// (ErrNotRational), y el canónico de server es el que da su conversión por
// float64 sobre ese valor.
func noRationalProof(o oldQuantity, q searchindex.Quantity) bool {
	ref, err := ucumRef()
	if err != nil || q.System != ucumSystemURL || q.Code == "" {
		return false
	}
	if _, err := ref.exact.CanonicalRat(q.Value.Rat(), q.Code); !errors.Is(err, gucum.ErrNotRational) {
		return false
	}
	f, _ := q.Value.Float64()
	p, err := ref.float.Canonical(f, q.Code)
	return err == nil && p.Code == o.CodeCanonical && strconv.FormatFloat(p.Value, 'g', -1, 64) == o.ValueNormalized
}

// typedRaw: los tipos que da el modelo a cada valor de la expresión, por su
// texto (el JSON del elemento, o el texto del primitivo).
func typedRaw(model fhirpath.Model, res []byte, expr string) map[string][]string {
	out := map[string][]string{}
	if expr == "" {
		return out
	}
	doc, err := fhirpath.NewDocument(res)
	if err != nil {
		return out
	}
	col, err := doc.EvaluateWithOptions(fhirpath.MustCompile(expr), fhirpath.WithModel(model))
	if err != nil {
		return out
	}
	for _, v := range col {
		key := v.String()
		if o, ok := v.(*types.ObjectValue); ok {
			key = string(o.Data())
		}
		out[key] = append(out[key], v.Type())
	}
	return out
}

// numNode es un valor de raw con su tipo y lo que cada lado indexa de él.
type numNode struct {
	typ       string
	server    []string // claves de server: 0 o 1
	ours      []string // claves de searchindex: 0 o 1
	classes   []string // por qué difieren
	undecided string   // el valor no se pudo leer: la diferencia no se explica
}

func serverNumberKey(value string) string { return "n|" + value }

func serverQuantityKey(q oldQuantity) string {
	return strings.Join([]string{q.Value, q.System, q.Code, q.Unit}, "|")
}

func float(d decimal.Decimal) string {
	f, _ := d.Float64()
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func readJSON(text string) (any, error) {
	d := json.NewDecoder(bytes.NewReader([]byte(text)))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

// rawNumNodes: los valores de raw del parámetro, cada uno con su tipo.
func rawNumNodes(c cmpCtx, typed map[string][]string, canon *ucum.Canonicalizer) []numNode {
	var out []numNode
	for _, text := range c.raw.Values {
		v, err := readJSON(text)
		if err != nil {
			out = append(out, numNode{undecided: "unreadable raw value " + text})
			continue
		}
		key := text
		if s, ok := v.(string); ok {
			key = s
		}
		var typ string
		if ts := typed[key]; len(ts) > 0 {
			typ, typed[key] = ts[0], ts[1:]
		}
		switch c.sp.Type {
		case "number":
			out = append(out, numberNode(typ, v))
		case "quantity":
			obj, ok := v.(map[string]any)
			if !ok {
				out = append(out, numNode{typ: typ}) // ningún lado indexa un primitivo
				continue
			}
			out = append(out, quantityNode(typ, obj, canon, c.sampledCodes))
		}
	}
	return out
}

// numberNode: extractNumber de server lee Integer y Decimal (sin modelo, un
// número JSON); searchindex, decimal, integer y sus derivados.
func numberNode(typ string, v any) numNode {
	n := numNode{typ: typ}
	s, ok := v.(string)
	if !ok {
		return n // un objeto: una primitiva sin valor, o un Range
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return n
	}
	// raw escribe cada primitivo como texto. integer64 (R5) se representa en
	// JSON como string (datatypes.html, integer64), que server, sin modelo,
	// lee como String y no indexa.
	if typ != "integer64" {
		n.server = []string{serverNumberKey(float(d))}
	}
	integer := oracleIntegerTypes[typ]
	if integer || oracleDecimalTypes[typ] {
		n.ours = []string{keyOfNumber(searchindex.Number{Value: d, Integer: integer})}
	}
	return n
}

func jsonDecimal(obj map[string]any, field string) (decimal.Decimal, bool) {
	num, ok := obj[field].(json.Number)
	if !ok {
		return decimal.Decimal{}, false
	}
	d, err := decimal.NewFromString(num.String())
	return d, err == nil
}

func jsonString(obj map[string]any, field string) string {
	s, _ := obj[field].(string)
	return s
}

// quantityNode: extractQuantity de server (value, o 0 sin él; system, code y
// unit, sin el comparador) y la regla quantity de searchindex.
func quantityNode(typ string, obj map[string]any, canon *ucum.Canonicalizer, sampledCodes bool) numNode {
	n := numNode{typ: typ}
	value, hasValue := jsonDecimal(obj, "value")
	sv := "0"
	if hasValue {
		sv = float(value)
	}
	n.server = []string{serverQuantityKey(oldQuantity{Value: sv, System: jsonString(obj, "system"), Code: jsonString(obj, "code"), Unit: jsonString(obj, "unit")})}
	point := func(o map[string]any) (*searchindex.Quantity, bool) {
		d, ok := jsonDecimal(o, "value")
		if !ok {
			return nil, false
		}
		q := searchindex.Quantity{Value: d, Comparator: jsonString(o, "comparator"), System: jsonString(o, "system"), Code: jsonString(o, "code"), Unit: jsonString(o, "unit")}
		if q.System == ucumSystemURL && q.Code != "" {
			if cq, ok := canon.Canonical(q.Value, q.Code); ok {
				q.Canonical = &cq
			}
		}
		return &q, true
	}
	switch {
	case typ == "Count" || typ == "Distance" || typ == "Ratio":
		n.classes = append(n.classes, classQtyNotUsed)
	case oracleQuantityTypes[typ]:
		q, ok := point(obj)
		if !ok {
			n.classes = append(n.classes, classQtyNoValue)
			break
		}
		n.ours = []string{keyOfQuantity(*q)}
		if q.Comparator != "" {
			n.classes = append(n.classes, classQtyComparator)
		}
	case typ == "Money":
		if !hasValue {
			n.classes = append(n.classes, classQtyNoValue)
			break
		}
		q := searchindex.Quantity{Value: value}
		if cur := jsonString(obj, "currency"); cur != "" {
			q.Code, q.System = cur, oracleCurrencySystem
			n.classes = append(n.classes, classQtyMoney)
		}
		n.ours = []string{keyOfQuantity(q)}
	case typ == "Range":
		n.classes = append(n.classes, classQtyRange)
		var bounds [2]*searchindex.Quantity
		for i, name := range []string{"low", "high"} {
			if b, ok := obj[name].(map[string]any); ok {
				bounds[i], _ = point(b)
			}
		}
		if bounds[0] == nil && bounds[1] == nil {
			break
		}
		r := searchindex.Quantity{Range: true, Low: bounds[0], High: bounds[1]}
		unit := func(q *searchindex.Quantity) [3]string { return [3]string{q.System, q.Code, q.Unit} }
		switch {
		case r.Low != nil && r.High != nil && unit(r.Low) != unit(r.High):
			n.classes = append(n.classes, classQtyUnits)
		case r.Low != nil:
			r.System, r.Code, r.Unit = r.Low.System, r.Low.Code, r.Low.Unit
		default:
			r.System, r.Code, r.Unit = r.High.System, r.High.Code, r.High.Unit
		}
		n.ours = []string{keyOfQuantity(r)}
	case typ == "SampledData":
		n.classes = append(n.classes, classQtySampled)
		origin, _ := obj["origin"].(map[string]any)
		base, ok := point(origin)
		data := jsonString(obj, "data")
		if !ok || data == "" {
			break
		}
		factor := decimal.NewFromInt(1)
		if f, ok := jsonDecimal(obj, "factor"); ok {
			factor = f
		}
		var values []decimal.Decimal
		for _, field := range strings.Fields(data) {
			if field == "E" || field == "L" || field == "U" {
				continue
			}
			d, err := decimal.NewFromString(field)
			if err != nil && sampledCodes {
				continue // un código no es un valor
			}
			if err != nil {
				values = nil
				break
			}
			values = append(values, d.Mul(factor).Add(base.Value))
		}
		if len(values) == 0 {
			break
		}
		bound := func(v decimal.Decimal) *searchindex.Quantity {
			q := searchindex.Quantity{Value: v, System: base.System, Code: base.Code, Unit: base.Unit}
			if q.System == ucumSystemURL && q.Code != "" {
				if cq, ok := canon.Canonical(q.Value, q.Code); ok {
					q.Canonical = &cq
				}
			}
			return &q
		}
		lo, hi := decimal.Min(values[0], values[1:]...), decimal.Max(values[0], values[1:]...)
		n.ours = []string{keyOfQuantity(searchindex.Quantity{Range: true, System: base.System, Code: base.Code, Unit: base.Unit, Low: bound(lo), High: bound(hi)})}
	default:
		n.undecided = "quantity of type " + typ
	}
	return n
}

// canonicalClass compara la forma canónica de server con la de searchindex
// para un valor que ambos indexan igual. "" es igual; "?" no se explica.
func canonicalClass(o oldQuantity, q searchindex.Quantity) string {
	switch {
	case o.CodeCanonical == "" && q.Canonical == nil:
		return ""
	case o.CodeCanonical != "" && q.Canonical == nil:
		if noRationalProof(o, q) {
			return classQtyNoRational
		}
		return "?"
	case o.CodeCanonical == "" || o.CodeCanonical != q.Canonical.Code:
		return "?"
	}
	got, err := strconv.ParseFloat(o.ValueNormalized, 64)
	if err != nil {
		return "?"
	}
	want := q.Canonical.Value.InexactFloat64()
	if got == want {
		return ""
	}
	if math.Abs(got-want) <= driftTolerance*math.Abs(want) {
		return classQtyDrift
	}
	return "?"
}

func compareNumeric(c cmpCtx, canon *ucum.Canonicalizer, typed map[string][]string, olds []string, oldQ []oldQuantity, news []string, newQ []searchindex.Quantity) {
	if len(olds) == 0 && len(news) == 0 {
		return
	}
	// Con otra expresión en server (raw es su evaluación), los valores no se
	// comparan.
	if c.sp.Expression == "" || (c.raw.Expression != "" && c.raw.Expression != c.sp.Expression) {
		for range len(olds) + len(news) {
			c.d.add(classDateDefinition, "")
		}
		return
	}
	nodes := rawNumNodes(c, typed, canon)
	byKey := map[string]int{} // claves de server de los valores de raw
	for _, n := range nodes {
		if n.undecided != "" {
			c.d.add("", fmt.Sprintf("%s: %s", c.where, n.undecided))
			return
		}
		for _, k := range n.server {
			byKey[k]++
		}
	}
	// La unión de FHIRPath da cada valor una vez (§6.5); la evaluación por
	// elemento de server puede repetirlo.
	if strings.Contains(c.sp.Expression, " | ") && perElementTrigger(c.sp.Expression) {
		seen := map[string]int{}
		for i := 0; i < len(olds); {
			seen[olds[i]]++
			if byKey[olds[i]] > 0 && seen[olds[i]] > byKey[olds[i]] {
				c.d.add(classNumUnionRep, "")
				olds = slices.Delete(olds, i, i+1)
				if oldQ != nil {
					oldQ = slices.Delete(oldQ, i, i+1)
				}
				continue
			}
			i++
		}
	}
	take := func(list []string, k string) ([]string, int) {
		i := slices.Index(list, k)
		if i < 0 {
			return list, -1
		}
		return slices.Delete(list, i, i+1), i
	}
	for _, n := range nodes {
		classes := slices.Clone(n.classes)
		lost := false
		var o *oldQuantity
		for _, k := range n.server {
			var i int
			olds, i = take(olds, k)
			switch {
			case i < 0 && perElementTrigger(c.sp.Expression):
				lost = true
			case i < 0:
				c.d.add("", fmt.Sprintf("%s: server does not index the raw value %s", c.where, k))
				return
			case oldQ != nil:
				// Una copia: slices.Delete corre los elementos y pone en cero
				// la cola.
				x := oldQ[i]
				o = &x
				oldQ = slices.Delete(oldQ, i, i+1)
			}
		}
		var q *searchindex.Quantity
		for _, k := range n.ours {
			var i int
			news, i = take(news, k)
			if i < 0 {
				c.d.add("", fmt.Sprintf("%s: searchindex does not index the raw value %s as %s", c.where, k, n.typ))
				return
			}
			if newQ != nil {
				x := newQ[i]
				q = &x
				newQ = slices.Delete(newQ, i, i+1)
			}
		}
		if lost {
			classes = append(classes, classNumPerElement)
		}
		if o != nil && q != nil && !q.Range {
			if o.CodeCanonical != "" && q.Canonical != nil {
				c.d.canonicals++
			}
			switch cl := canonicalClass(*o, *q); cl {
			case "":
			case "?":
				c.d.add("", fmt.Sprintf("%s: canonical forms differ without proof: server %s %s, searchindex %+v", c.where, o.ValueNormalized, o.CodeCanonical, q.Canonical))
				return
			default:
				classes = append(classes, cl)
			}
		}
		if len(classes) > 0 {
			c.d.add(dateClasses(classes...), "")
		}
	}
	if len(olds) > 0 || len(news) > 0 {
		c.d.add("", fmt.Sprintf("%s: values without proof in raw: server %v, searchindex %v", c.where, olds, news))
	}
}

// compareNumbers y compareQuantities ordenan los dos lados en claves y los
// comparan valor a valor de raw.
func compareNumbers(c cmpCtx, typed map[string][]string, old []oldNumber, got []searchindex.Number) {
	var olds, news []string
	for _, o := range old {
		olds = append(olds, serverNumberKey(o.Value))
	}
	for _, n := range got {
		news = append(news, keyOfNumber(n))
	}
	compareNumeric(c, nil, typed, olds, nil, news, nil)
}

func compareQuantities(c cmpCtx, canon *ucum.Canonicalizer, typed map[string][]string, old []oldQuantity, got []searchindex.Quantity) {
	var olds, news []string
	for _, o := range old {
		olds = append(olds, serverQuantityKey(o))
	}
	for _, q := range got {
		news = append(news, keyOfQuantity(q))
	}
	compareNumeric(c, canon, typed, olds, slices.Clone(old), news, slices.Clone(got))
}
