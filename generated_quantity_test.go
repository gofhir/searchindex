package searchindex_test

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// El oráculo de number y quantity sobre los generados (plan 003 §2.2,
// criterio 1). Las reglas salen de la prosa y de la tabla cruzada (R4
// search.html §3.1.1.4.6, §3.1.1.4.11 y §3.1.1.9; R5 §3.2.1.5.9, §3.2.1.5.10
// y §3.2.1.11) y de datatypes.html, escritas aquí de nuevo y no copiadas de
// adr001.go: los tipos derivados son listas de la especificación, no
// Model.IsSubtype.

// Los tipos de number: decimal, e integer con sus derivados (positiveInt y
// unsignedInt, datatypes.html). integer64 (R5) no figura en la tabla.
var (
	oracleDecimalTypes = map[string]bool{"decimal": true}
	oracleIntegerTypes = map[string]bool{"integer": true, "positiveInt": true, "unsignedInt": true}
)

// Los perfiles de Quantity que la tabla usa (datatypes.html: Age, Duration,
// SimpleQuantity, MoneyQuantity). Count y Distance también lo son, pero la
// tabla dice «Not used in search».
var oracleQuantityTypes = map[string]bool{"Quantity": true, "Age": true, "Duration": true, "SimpleQuantity": true, "MoneyQuantity": true}

// oracleCurrencySystem: el sistema del ValueSet currencies, el binding
// required de Money.currency en las tres versiones (datatypes.html, Money).
const oracleCurrencySystem = "urn:iso:std:iso:4217"

// exactDecimal: el valor con su escala. decimal.Decimal se serializa sin los
// ceros finales, así que el oráculo no puede comparar con json.Marshal.
func exactDecimal(d decimal.Decimal) string {
	return d.Coefficient().String() + "e" + strconv.Itoa(int(d.Exponent()))
}

type numberKey struct {
	Value   string
	Integer bool
}

type canonicalKey struct {
	Value, Code string
	Exact       bool
}

type quantityKey struct {
	Value, Comparator, System, Code, Unit string
	Canonical                             *canonicalKey
	Range                                 bool
	Low, High                             *quantityKey
}

func keyOfNumber(n searchindex.Number) string {
	return entryKey(numberKey{Value: exactDecimal(n.Value), Integer: n.Integer})
}

func quantityKeyOf(q searchindex.Quantity) quantityKey {
	k := quantityKey{Comparator: q.Comparator, System: q.System, Code: q.Code, Unit: q.Unit, Range: q.Range}
	if !q.Range {
		k.Value = exactDecimal(q.Value)
	} else if p := quantityShapeProblem(&q); p != "" {
		// Un Range con Value o Comparator viola index.go, y no puede
		// coincidir con ningún esperado (plan 004 §7.7, P7-6).
		k.Value = "invalid: " + p
	}
	if q.Canonical != nil {
		k.Canonical = &canonicalKey{Value: q.Canonical.Value.String(), Code: q.Canonical.Code, Exact: q.Canonical.Exact}
	}
	for _, b := range []struct {
		from *searchindex.Quantity
		to   **quantityKey
	}{{q.Low, &k.Low}, {q.High, &k.High}} {
		if b.from != nil {
			bk := quantityKeyOf(*b.from)
			*b.to = &bk
		}
	}
	return k
}

func keyOfQuantity(q searchindex.Quantity) string { return entryKey(quantityKeyOf(q)) }

// oracleDecimal lee un decimal escrito por gen, con su escala.
func oracleDecimal(s string) (decimal.Decimal, error) { return decimal.NewFromString(s) }

// expectedNumber: un resultado primitivo de un parámetro number.
func (lv leaves) expectedNumber(e *expectation, typ, s string) {
	integer := oracleIntegerTypes[typ]
	if !integer && !oracleDecimalTypes[typ] {
		e.unsupported = true // p. ej. integer64 en R5
		return
	}
	d, err := oracleDecimal(s)
	if err != nil {
		e.invalid = "number gen does not write: " + s
		return
	}
	e.entries = append(e.entries, keyOfNumber(searchindex.Number{Value: d, Integer: integer}))
}

// expectedQuantity: un resultado complejo de un parámetro quantity.
func (lv leaves) expectedQuantity(e *expectation, typ, loc string) {
	add := func(q searchindex.Quantity) { e.entries = append(e.entries, keyOfQuantity(q)) }
	switch {
	case oracleQuantityTypes[typ]:
		q, reason := lv.oracleQuantity(e, loc)
		if reason != "" {
			e.reasons = append(e.reasons, reason)
			return
		}
		add(q)
	case typ == "Money":
		value := lv.get(loc + ".value")
		if value == "" {
			e.reasons = append(e.reasons, wantQuantityNoValue)
			return
		}
		d, err := oracleDecimal(value)
		if err != nil {
			e.invalid = "Money value gen does not write: " + value
			return
		}
		q := searchindex.Quantity{Value: d}
		if c := lv.get(loc + ".currency"); c != "" {
			q.Code, q.System = c, oracleCurrencySystem
		}
		add(q)
	case typ == "Range":
		// datatypes.html, Range: límites inclusivos; uno ausente queda abierto;
		// «The unit and code/system elements of the low or high elements SHALL
		// match».
		var bounds [2]*searchindex.Quantity
		var reasons []string
		for i, name := range []string{".low", ".high"} {
			if !lv.hasUnder(loc + name) {
				continue
			}
			q, reason := lv.oracleQuantity(e, loc+name)
			if reason != "" {
				reasons = append(reasons, wantRangeBoundNoValue)
				continue
			}
			bounds[i] = &q
		}
		if bounds[0] == nil && bounds[1] == nil {
			e.reasons = append(e.reasons, wantRangeNoBound)
			return
		}
		e.reasons = append(e.reasons, reasons...)
		r := searchindex.Quantity{Range: true, Low: bounds[0], High: bounds[1]}
		unitOf := func(q *searchindex.Quantity) [3]string { return [3]string{q.System, q.Code, q.Unit} }
		switch {
		case r.Low != nil && r.High != nil && unitOf(r.Low) != unitOf(r.High):
			e.reasons = append(e.reasons, wantRangeUnits)
		case r.Low != nil:
			r.System, r.Code, r.Unit = r.Low.System, r.Low.Code, r.Low.Unit
		default:
			r.System, r.Code, r.Unit = r.High.System, r.High.Code, r.High.Unit
		}
		add(r)
	case typ == "SampledData":
		// datatypes.html, SampledData: cada valor es data × factor + origin;
		// E, L y U no son valores. La descripción de Observation-value-quantity
		// pide los límites de los valores (plan 003, D3).
		origin, reason := lv.oracleQuantity(e, loc+".origin")
		if reason != "" {
			e.reasons = append(e.reasons, wantSampledNoOrigin)
			return
		}
		data := lv.get(loc + ".data")
		if data == "" {
			e.reasons = append(e.reasons, wantSampledNoData)
			return
		}
		factor := decimal.NewFromInt(1)
		if f := lv.get(loc + ".factor"); f != "" {
			var err error
			if factor, err = oracleDecimal(f); err != nil {
				e.invalid = "factor gen does not write: " + f
				return
			}
		}
		var values []decimal.Decimal
		for _, field := range strings.Fields(data) {
			if field == "E" || field == "L" || field == "U" {
				continue
			}
			// Un código no es un valor donde la versión los admite; donde no,
			// el dato no se puede leer.
			d, err := oracleDecimal(field)
			if err != nil && lv.sampledCodes {
				continue
			}
			if err != nil {
				e.reasons = append(e.reasons, wantSampledUnreadable)
				return
			}
			values = append(values, d.Mul(factor).Add(origin.Value))
		}
		if len(values) == 0 {
			e.reasons = append(e.reasons, wantSampledNoData)
			return
		}
		lo, hi := decimal.Min(values[0], values[1:]...), decimal.Max(values[0], values[1:]...)
		unit := func(v decimal.Decimal) *searchindex.Quantity {
			return &searchindex.Quantity{Value: v, System: origin.System, Code: origin.Code, Unit: origin.Unit}
		}
		add(searchindex.Quantity{Range: true, System: origin.System, Code: origin.Code, Unit: origin.Unit, Low: unit(lo), High: unit(hi)})
	default:
		e.unsupported = true // Count, Distance, Ratio y cualquier otro tipo
	}
}

// oracleQuantity lee una Quantity escrita por gen en loc; sin value, el
// motivo de la advertencia.
func (lv leaves) oracleQuantity(e *expectation, loc string) (searchindex.Quantity, string) {
	value := lv.get(loc + ".value")
	if value == "" {
		return searchindex.Quantity{}, wantQuantityNoValue
	}
	d, err := oracleDecimal(value)
	if err != nil {
		e.invalid = fmt.Sprintf("quantity value gen does not write at %s: %s", loc, value)
		return searchindex.Quantity{}, wantQuantityNoValue
	}
	return searchindex.Quantity{
		Value:      d,
		Comparator: lv.get(loc + ".comparator"),
		System:     lv.get(loc + ".system"),
		Code:       lv.get(loc + ".code"),
		Unit:       lv.get(loc + ".unit"),
	}, ""
}
