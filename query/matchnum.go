package query

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"

	"github.com/gofhir/fhirpath/types"
	"github.com/gofhir/searchindex"
)

// La aritmética de los prefijos de number, date y quantity sobre intervalos
// (R4 §3.1.1.4.5, R5 §3.2.1.5.6: la interpretación «cuando se aplica a
// rangos»; ADR-011). S es el intervalo del valor de la consulta y T el de la
// entrada del índice.

// --- date --------------------------------------------------------------------

// date aplica el prefijo de una consulta de fecha a un intervalo [Start, End)
// de la entrada. Un extremo abierto (Period sin start o sin end) es «menor que
// cualquier fecha» o «mayor que cualquier fecha» (R4 §3.1.1.4.7).
func date(prefix string, t searchindex.DateRange, q *DateValue) bool {
	if q == nil {
		return false
	}
	s := q.Range
	eq := !t.OpenStart && !t.OpenEnd && !t.Start.Before(s.Start) && !t.End.After(s.End)
	gt := t.OpenEnd || t.End.After(s.End)
	lt := t.OpenStart || t.Start.Before(s.Start)
	switch prefix {
	case "", "eq":
		return eq
	case "ne":
		return !eq
	case "gt":
		return gt
	case "lt":
		return lt
	case "ge":
		return gt || eq
	case "le":
		return lt || eq
	case "sa":
		// El rango de S no solapa con T y T está por encima: T empieza donde S termina o después.
		return !t.OpenStart && !t.Start.Before(s.End)
	case "eb":
		return !t.OpenEnd && !t.End.After(s.Start)
	case "ap":
		// «the range of the search value overlaps with the range of the target»,
		// con el rango de ap de Parse.
		a := q.Approx
		return (t.OpenStart || t.Start.Before(a.End)) && (t.OpenEnd || a.Start.Before(t.End))
	}
	return false
}

// --- number y quantity -----------------------------------------------------------

// endpoint es un extremo de un intervalo numérico.
type endpoint struct {
	v      decimal.Decimal
	inf    bool // sin cota: -inf en lo, +inf en hi
	closed bool
}

// interval es un intervalo numérico, abierto o cerrado en cada extremo.
type interval struct{ lo, hi endpoint }

func pointInterval(v decimal.Decimal) interval {
	return interval{endpoint{v: v, closed: true}, endpoint{v: v, closed: true}}
}

// numQuery son los números de una consulta: el valor exacto, su rango
// implícito [lo, hi) y el rango de ap.
type numQuery struct{ s, lo, hi, aLo, aHi decimal.Decimal }

// numQueryOf une el número leído con el rango de ap que Parse calculó.
func numQueryOf(n searchindex.NumberValue, approx *NumberValue) numQuery {
	return numQuery{s: n.Value, lo: n.Low, hi: n.High, aLo: approx.ApproxLow, aHi: approx.ApproxHigh}
}

// numMatch aplica el prefijo a un intervalo T de la entrada: un punto para un
// decimal o un integer (la precisión implícita es del valor de la consulta,
// R4 §3.1.1.4.6: «[parameter]=100 ... values in the range [99.5 ... 100.5)»),
// o los límites de un Range o de un comparator. En los prefijos de comparación
// el valor de la consulta es un punto, sin su precisión implícita (§3.1.1.4.6:
// «they are treated as if they have arbitrarily high precision»).
func numMatch(prefix string, q numQuery, t interval) bool {
	hiVsS := t.hi.v.Cmp(q.s)
	loVsS := t.lo.v.Cmp(q.s)
	eq := within(q, t)
	switch prefix {
	case "", "eq":
		return eq
	case "ne":
		return !eq
	case "gt":
		return t.hi.inf || hiVsS > 0
	case "ge":
		// R4 §3.1.1.4.5 / R5 §3.2.1.5.6: «the range above the search value
		// intersects ... or the range of the search value fully contains the
		// range of the target value». Como en gt, el rango de arriba excluye el
		// valor mismo: `<=5` no casa con ge5. El rango de la consulta es el
		// punto (§3.1.1.4.6: la precisión implícita se ignora).
		return t.hi.inf || hiVsS > 0 || isPoint(t, q.s)
	case "lt":
		return t.lo.inf || loVsS < 0
	case "le":
		// Simétrico de ge: `>=5` no casa con le5.
		return t.lo.inf || loVsS < 0 || isPoint(t, q.s)
	case "sa":
		return !t.lo.inf && (loVsS > 0 || (loVsS == 0 && !t.lo.closed))
	case "eb":
		return !t.hi.inf && (hiVsS < 0 || (hiVsS == 0 && !t.hi.closed))
	case "ap":
		// «the range of the search value overlaps with the range of the target
		// value» (R4 §3.1.1.4.5): el rango de ap es cerrado ([v − |v|/10,
		// v + |v|/10], ADR-011), así que un extremo abierto de T que toca su
		// borde no solapa (`<9` contra [9, 11]).
		return (t.lo.inf || overlapsBelow(t.lo, q.aHi)) && (t.hi.inf || overlapsAbove(t.hi, q.aLo))
	}
	return false
}

// overlapsBelow: el extremo inferior de T queda en el rango cerrado o antes
// de su borde superior hi; un extremo abierto que coincide con hi no lo toca.
func overlapsBelow(lo endpoint, hi decimal.Decimal) bool {
	c := lo.v.Cmp(hi)
	return c < 0 || (c == 0 && lo.closed)
}

// overlapsAbove: lo mismo para el extremo superior de T y el borde inferior.
func overlapsAbove(hi endpoint, lo decimal.Decimal) bool {
	c := hi.v.Cmp(lo)
	return c > 0 || (c == 0 && hi.closed)
}

// within: el rango de la consulta [lo, hi) contiene por completo a T (R4
// §3.1.1.4.5, eq). Un T sin cota nunca cabe.
func within(q numQuery, t interval) bool {
	if t.lo.inf || t.hi.inf || t.lo.v.Cmp(q.lo) < 0 {
		return false
	}
	c := t.hi.v.Cmp(q.hi)
	return c < 0 || (c == 0 && !t.hi.closed)
}

// isPoint: T es exactamente el punto s, el rango de una consulta de ge o le
// que contiene por completo a T.
func isPoint(t interval, s decimal.Decimal) bool {
	return !t.lo.inf && !t.hi.inf && t.lo.closed && t.hi.closed && t.lo.v.Cmp(s) == 0 && t.hi.v.Cmp(s) == 0
}

// number casa una entrada de number: el valor guardado es un punto y el rango
// de la consulta decide. Con un integer, y una consulta sin exponente ni
// decimales distintos de cero, eso es una comparación exacta (R4 §3.1.1.4.6:
// «the significance issues cancel out and searching is based on exact
// matches»), sin regla aparte.
func number(prefix string, e searchindex.Number, q *NumberValue) bool {
	if q == nil {
		return false
	}
	return numMatch(prefix, numQueryOf(q.NumberValue, q), pointInterval(e.Value))
}

// unitMatches: la consulta de cantidad sin código casa con cualquier unidad;
// number|system|code pide los dos; number||code, el código o la unidad dicha
// (R4 §3.1.1.4.11).
func unitMatches(q *QuantityValue, e searchindex.Quantity) bool {
	switch {
	case !q.HasCode:
		return true
	case q.HasSystem:
		return e.System == q.System && e.Code == q.Code
	}
	return e.Code == q.Code || e.Unit == q.Code
}

// quantity casa una entrada de quantity: un valor con su comparator, un Range,
// o un Range de SampledData. La unidad se compara tal como el índice la guarda;
// con WithQuantities también por su forma canónica.
func (m *matcher) quantity(prefix string, e searchindex.Quantity, q *QuantityValue) (bool, error) {
	if q == nil {
		return false, nil
	}
	nq := numQueryOf(q.Number, &q.Approx)
	if e.Range && e.System == "" && e.Code == "" && e.Unit == "" {
		// Los dos límites con unidades distintas (la advertencia note de Range):
		// cada límite tiene que casar con la suya.
		for _, b := range []*searchindex.Quantity{e.Low, e.High} {
			if b != nil && !unitMatches(q, *b) {
				return false, nil
			}
		}
	} else if !unitMatches(q, e) {
		return m.canonicalQuantity(prefix, e, q)
	}
	t, err := quantityInterval(e, false)
	if err != nil {
		return false, err
	}
	return numMatch(prefix, nq, t), nil
}

// quantityInterval da el intervalo de una entrada de cantidad. Un valor con
// comparator es el intervalo que ese comparator dice (comparatorShape); un
// Range, sus límites inclusivos, y un límite ausente queda abierto. Con
// canonical, los valores son los de la forma canónica.
func quantityInterval(e searchindex.Quantity, canonical bool) (interval, error) {
	value := func(q *searchindex.Quantity) (decimal.Decimal, bool) {
		if canonical {
			if q.Canonical == nil {
				return decimal.Zero, false
			}
			return q.Canonical.Value, true
		}
		return q.Value, true
	}
	t := interval{lo: endpoint{inf: true}, hi: endpoint{inf: true}}
	if e.Range {
		for _, b := range []struct {
			q   *searchindex.Quantity
			dst *endpoint
		}{{e.Low, &t.lo}, {e.High, &t.hi}} {
			if b.q == nil {
				continue
			}
			v, ok := value(b.q)
			if !ok {
				return t, errNoCanonical
			}
			*b.dst = endpoint{v: v, closed: true}
		}
		return t, nil
	}
	v, ok := value(&e)
	if !ok {
		return t, errNoCanonical
	}
	if e.Comparator == "" {
		return pointInterval(v), nil
	}
	shape, known := comparatorShape[e.Comparator]
	if !known {
		return t, fmt.Errorf("%w: quantity comparator %q", ErrIndeterminate, e.Comparator)
	}
	if !shape.loInf {
		t.lo = endpoint{v: v, closed: shape.closed}
	}
	if !shape.hiInf {
		t.hi = endpoint{v: v, closed: shape.closed}
	}
	return t, nil
}

// errNoCanonical: la entrada no tiene forma canónica; no es un error de la
// consulta, solo que por esa vía no casa.
var errNoCanonical = errors.New("no canonical form")

// canonicalQuantity compara en la forma canónica de UCUM: convierte los
// números de la consulta con el canonicalizador y los compara con los de la
// entrada, que el índice ya guarda convertidos. Sin WithQuantities, o si algo
// no tiene forma canónica, no casa.
func (m *matcher) canonicalQuantity(prefix string, e searchindex.Quantity, q *QuantityValue) (bool, error) {
	// Solo con el sistema de UCUM, la misma regla con que Extract guarda la
	// forma canónica (un sistema ajeno no se convierte). `number||code` no
	// dice el sistema: la especificación lo deja abierto a cualquiera (R4
	// §3.1.1.4.11, R5 §3.2.1.5.10), así que convertirlo como UCUM ensancharía
	// la consulta a unidades que el usuario no pidió; lo más estrecho es lo
	// seguro, y `||code` casa solo por el código o la unidad tal cual.
	if m.cfg.canon == nil || !q.HasCode || !q.HasSystem || q.System != types.UCUMSystem {
		return false, nil
	}
	conv := func(v decimal.Decimal) (decimal.Decimal, string, bool) {
		c, ok := m.cfg.canon.Canonical(v, q.Code)
		return c.Value, c.Code, ok
	}
	var nq numQuery
	var code string
	type slot struct {
		dst *decimal.Decimal
		src decimal.Decimal
	}
	numbers := []slot{{&nq.s, q.Number.Value}, {&nq.lo, q.Number.Low}, {&nq.hi, q.Number.High}}
	if prefix == "ap" {
		// El rango de ap solo existe con ese prefijo.
		numbers = append(numbers, slot{&nq.aLo, q.Approx.ApproxLow}, slot{&nq.aHi, q.Approx.ApproxHigh})
	}
	for _, p := range numbers {
		v, c, ok := conv(p.src)
		if !ok {
			return false, nil
		}
		*p.dst, code = v, c
	}
	// Las unidades canónicas de la entrada y de la consulta tienen que ser las mismas.
	for _, b := range []*searchindex.Quantity{&e, e.Low, e.High} {
		if b == nil || (b == &e && e.Range) {
			continue
		}
		if b.Canonical == nil || b.Canonical.Code != code {
			return false, nil
		}
	}
	t, err := quantityInterval(e, true)
	if errors.Is(err, errNoCanonical) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return numMatch(prefix, nq, t), nil
}
