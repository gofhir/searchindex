// Package ucum da la forma canónica UCUM de una cantidad para
// searchindex.Config.Quantities (plan 003, D1).
//
// La conversión es exacta (ExactService.CanonicalRat de gofhir/ucum): el
// resultado se redondea una sola vez, al final. No usa CanonicalKey, que
// convierte por float64 aunque reciba el valor exacto (gofhir/ucum#54). Una
// unidad sin conversión racional, como [pH] o las logarítmicas, no tiene
// forma canónica: no conserva ni el orden ni las diferencias.
package ucum

import (
	"math/big"

	ucum "github.com/gofhir/ucum/v4"
	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// Digits son las cifras significativas de la forma canónica: las de un
// decimal128 de IEEE 754, que un almacenamiento numérico guarda sin pérdida.
// Un valor que necesita más se redondea half-even y queda con Exact en false.
const Digits = 34

// Canonicalizer implementa searchindex.QuantityCanonicalizer. Es seguro para
// uso concurrente.
type Canonicalizer struct {
	svc ucum.ExactService
}

var _ searchindex.QuantityCanonicalizer = (*Canonicalizer)(nil)

// New carga las definiciones UCUM embebidas en gofhir/ucum.
func New() (*Canonicalizer, error) {
	svc, err := ucum.NewExact()
	if err != nil {
		return nil, err
	}
	return &Canonicalizer{svc: svc}, nil
}

// Canonical es la forma canónica de value en la unidad code: el valor exacto
// en las unidades base de UCUM, redondeado half-even a Digits cifras. ok es
// false si code no es UCUM o no tiene conversión racional.
func (c *Canonicalizer) Canonical(value decimal.Decimal, code string) (searchindex.CanonicalQuantity, bool) {
	p, ok := c.exact(value, code)
	if !ok {
		return searchindex.CanonicalQuantity{}, false
	}
	v, exact := round(p.Value, halfEven)
	return searchindex.CanonicalQuantity{Value: v, Code: p.Code, Exact: exact}, true
}

// Bounds convierte los límites de un rango a la unidad canónica, para que la
// búsqueda compare con la forma canónica que guarda Canonical: lo se redondea
// hacia abajo y hi hacia arriba, así el rango convertido contiene al exacto.
// ok es false si code no tiene forma canónica.
func (c *Canonicalizer) Bounds(lo, hi decimal.Decimal, code string) (clo, chi decimal.Decimal, canonicalCode string, ok bool) {
	plo, ok := c.exact(lo, code)
	if !ok {
		return decimal.Decimal{}, decimal.Decimal{}, "", false
	}
	phi, ok := c.exact(hi, code)
	if !ok || phi.Code != plo.Code {
		return decimal.Decimal{}, decimal.Decimal{}, "", false
	}
	// Las conversiones de UCUM con forma racional son afines con factor
	// positivo: conservan el orden. Un rango invertido no es un rango.
	if plo.Value.Cmp(phi.Value) > 0 {
		return decimal.Decimal{}, decimal.Decimal{}, "", false
	}
	clo, _ = round(plo.Value, floor)
	chi, _ = round(phi.Value, ceiling)
	return clo, chi, plo.Code, true
}

func (c *Canonicalizer) exact(value decimal.Decimal, code string) (ucum.RatPair, bool) {
	if code == "" {
		return ucum.RatPair{}, false
	}
	p, err := c.svc.CanonicalRat(value.Rat(), code)
	if err != nil || p.Value == nil {
		// ErrNotRational y un código que no es UCUM, por igual: sin forma
		// canónica.
		return ucum.RatPair{}, false
	}
	return p, true
}

type mode int

const (
	halfEven mode = iota
	floor
	ceiling
)

var ten = big.NewInt(10)

// round lleva r a Digits cifras significativas con el modo dado, y dice si el
// resultado es exacto.
func round(r *big.Rat, m mode) (decimal.Decimal, bool) {
	if r.Sign() == 0 {
		return decimal.Zero, true
	}
	// e es el exponente de la primera cifra: 10^e <= |r| < 10^(e+1). La
	// diferencia de dígitos entre numerador y denominador lo acota con un
	// error de uno.
	num := new(big.Int).Abs(r.Num())
	den := r.Denom()
	e := len(num.String()) - len(den.String())
	if cmpPow(num, den, e) < 0 {
		e--
	}
	// q = r / 10^(e-Digits+1), un entero de Digits cifras más la fracción.
	shift := e - Digits + 1
	n := new(big.Int).Set(r.Num())
	d := new(big.Int).Set(den)
	if shift > 0 {
		d.Mul(d, new(big.Int).Exp(ten, big.NewInt(int64(shift)), nil))
	} else {
		n.Mul(n, new(big.Int).Exp(ten, big.NewInt(int64(-shift)), nil))
	}
	q, rem := new(big.Int).QuoRem(n, d, new(big.Int))
	if rem.Sign() == 0 {
		// Exacto: sin los ceros que agrega el corrimiento a Digits cifras
		// (0.0054 g, no 5400…0e-36). La forma canónica no tiene escala propia.
		for {
			next, digit := new(big.Int).QuoRem(q, ten, new(big.Int))
			if digit.Sign() != 0 {
				break
			}
			q = next
			shift++
		}
		return decimal.NewFromBigInt(q, int32(shift)), true
	}
	// QuoRem trunca hacia cero: q y rem tienen el signo de r.
	negative := r.Sign() < 0
	up := false // alejarse de cero
	switch m {
	case halfEven:
		twice := new(big.Int).Abs(rem)
		twice.Lsh(twice, 1)
		c := twice.Cmp(d)
		up = c > 0 || (c == 0 && q.Bit(0) == 1)
	case floor:
		up = negative
	case ceiling:
		up = !negative
	}
	if up {
		if negative {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	return decimal.NewFromBigInt(q, int32(shift)), false
}

// cmpPow compara num/den con 10^e.
func cmpPow(num, den *big.Int, e int) int {
	p := new(big.Int).Exp(ten, big.NewInt(int64(abs(e))), nil)
	if e >= 0 {
		return num.Cmp(new(big.Int).Mul(den, p))
	}
	return new(big.Int).Mul(num, p).Cmp(den)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
