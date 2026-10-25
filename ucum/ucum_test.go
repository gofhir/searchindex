package ucum_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	gucum "github.com/gofhir/ucum/v4"
	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex/ucum"
)

// Casos y oráculos del plan 003 §2.2, criterio 4. Los valores esperados salen
// de las definiciones de UCUM (ucum-essence.xml, la prosa de las unidades
// especiales) y de la suite de la implementación de referencia
// (UcumFunctionalTests.xml), no de ejecutar el canonicalizador.

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func canonicalizer(t *testing.T) *ucum.Canonicalizer {
	t.Helper()
	c, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ratOf es el valor exacto de un decimal.
func ratOf(d decimal.Decimal) *big.Rat { return d.Rat() }

// roundHalfEven redondea r a n cifras significativas, half-even, de forma
// independiente del canonicalizador: con math/big.
func roundHalfEven(r *big.Rat, n int) decimal.Decimal {
	if r.Sign() == 0 {
		return decimal.Zero
	}
	abs := new(big.Rat).Abs(r)
	// e: el exponente de la primera cifra, 10^e <= abs < 10^(e+1).
	e := 0
	ten := big.NewRat(10, 1)
	for p := big.NewRat(1, 1); ; {
		switch {
		case abs.Cmp(p) < 0:
			p.Quo(p, ten)
			e--
			continue
		case abs.Cmp(new(big.Rat).Mul(p, ten)) >= 0:
			p.Mul(p, ten)
			e++
			continue
		}
		break
	}
	// scaled = abs / 10^(e-n+1), redondeado al entero half-even.
	shift := e - n + 1
	scaled := new(big.Rat).Set(abs)
	pow := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(absInt(shift))), nil))
	if shift > 0 {
		scaled.Quo(scaled, pow)
	} else {
		scaled.Mul(scaled, pow)
	}
	q, rem := new(big.Int).QuoRem(scaled.Num(), scaled.Denom(), new(big.Int))
	twice := new(big.Int).Mul(rem, big.NewInt(2))
	switch c := twice.Cmp(scaled.Denom()); {
	case c > 0, c == 0 && q.Bit(0) == 1:
		q.Add(q, big.NewInt(1))
	}
	if r.Sign() < 0 {
		q.Neg(q)
	}
	return decimal.NewFromBigInt(q, int32(shift))
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

type canonicalCase struct {
	value, code string
	want        *big.Rat // nil: sin forma canónica
	wantCode    string
}

func rat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic(s)
	}
	return r
}

// Los casos de server (internal/terminology/ucum/ucum_test.go), con valores
// exactos, y los de la prosa de UCUM. El código canónico es el de las
// unidades base de UCUM (g, m, s, K...).
func TestCanonical(t *testing.T) {
	c := canonicalizer(t)
	for _, tc := range []canonicalCase{
		// 1 mg = 10^-3 g.
		{"5.4", "mg", rat("0.0054"), "g"},
		{"0.0054", "g", rat("0.0054"), "g"},
		// dL = 10^-1 L, L = dm3 = 10^-3 m3: 1 mg/dL = 10^-3 g / 10^-4 m3 = 10 g.m-3.
		{"0.07", "mg/dL", rat("0.7"), "g.m-3"},
		// Cel: t(K) = t(°C) + 273.15 (UCUM §22, unidades especiales).
		{"37", "Cel", rat("310.15"), "K"},
		// [degF]: t(K) = (t(°F) + 459.67) × 5/9.
		{"98.6", "[degF]", rat("310.15"), "K"},
		{"1", "[degF]", new(big.Rat).Mul(rat("460.67"), big.NewRat(5, 9)), "K"},
		// [in_i] = 2.54 cm, exacto.
		{"1", "[in_i]", rat("0.0254"), "m"},
		// [degRe]: t(K) = t(°Ré) × 5/4 + 273.15.
		{"8", "[degRe]", rat("283.15"), "K"},
		// Escalas no racionales: sin forma canónica. [pH] además invierte
		// el orden (server, TestUCUMService_CanonicalizeQuantity_OrderPreservingUnitsOnly).
		{"7", "[pH]", nil, ""},
		{"3", "dB", nil, ""},
		{"3", "B", nil, ""},
		// Un código que no es UCUM.
		{"1", "not-a-unit", nil, ""},
		// Empates en la cifra 35: half-even sube con la cifra 34 impar y no
		// sube con la par, con los dos signos.
		{"1.0000000000000000000000000000000015", "m", rat("1.0000000000000000000000000000000015"), "m"},
		{"1.0000000000000000000000000000000025", "m", rat("1.0000000000000000000000000000000025"), "m"},
		{"-1.0000000000000000000000000000000015", "m", rat("-1.0000000000000000000000000000000015"), "m"},
	} {
		got, ok := c.Canonical(dec(tc.value), tc.code)
		if tc.want == nil {
			if ok {
				t.Errorf("%s %s: canonical %s %s, want none", tc.value, tc.code, got.Value, got.Code)
			}
			continue
		}
		if !ok {
			t.Errorf("%s %s: no canonical form, want %s %s", tc.value, tc.code, tc.want.RatString(), tc.wantCode)
			continue
		}
		want := roundHalfEven(tc.want, ucum.Digits)
		exact := ratOf(want).Cmp(tc.want) == 0
		if !got.Value.Equal(want) || got.Code != tc.wantCode || got.Exact != exact {
			t.Errorf("%s %s = %s %s exact %v, want %s %s exact %v", tc.value, tc.code, got.Value, got.Code, got.Exact, want, tc.wantCode, exact)
		}
		// Ronda 1, Fable 5: el exacto, sin los ceros del corrimiento a Digits
		// cifras (0.0054 g, no 5400…0e-36).
		if co := got.Value.Coefficient(); got.Exact && co.Sign() != 0 && new(big.Int).Rem(co, big.NewInt(10)).Sign() == 0 {
			t.Errorf("%s %s = %s: coefficient %s with trailing zeros", tc.value, tc.code, got.Value, co)
		}
	}
}

// --- oráculos sobre los archivos de referencia ---------------------------

// ucumDir es el directorio del módulo gofhir/ucum, con ucum-essence.xml y la
// suite de la implementación de referencia.
func ucumDir(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/gofhir/ucum/v4").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	return strings.TrimSpace(string(out))
}

type essence struct {
	Prefixes []struct {
		Code  string `xml:"Code,attr"`
		Value struct {
			Value string `xml:"value,attr"`
		} `xml:"value"`
	} `xml:"prefix"`
	BaseUnits []struct {
		Code string `xml:"Code,attr"`
	} `xml:"base-unit"`
	Units []struct {
		Code      string `xml:"Code,attr"`
		IsMetric  string `xml:"isMetric,attr"`
		IsSpecial string `xml:"isSpecial,attr"`
		IsArb     string `xml:"isArbitrary,attr"`
		Value     struct {
			Unit     string `xml:"Unit,attr"`
			Value    string `xml:"value,attr"`
			Function struct {
				Name string `xml:"name,attr"`
			} `xml:"function"`
		} `xml:"value"`
	} `xml:"unit"`
}

func readEssence(t *testing.T) essence {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ucumDir(t), "internal", "essence", "ucum-essence.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var e essence
	dec := xml.NewDecoder(bytes.NewReader(b))
	// ucum-essence.xml declara encoding="ascii", un subconjunto de UTF-8.
	dec.CharsetReader = func(charset string, r io.Reader) (io.Reader, error) {
		if !strings.EqualFold(charset, "ascii") && !strings.EqualFold(charset, "us-ascii") {
			return nil, fmt.Errorf("unexpected charset %q", charset)
		}
		return r, nil
	}
	if err := dec.Decode(&e); err != nil {
		t.Fatal(err)
	}
	return e
}

// parseFactor lee un valor de ucum-essence.xml («254e-2», «6.02214076»).
func parseFactor(s string) (*big.Rat, bool) {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return nil, false
	}
	return d.Rat(), true
}

// Oráculo 1 (C3): las unidades cuya definición es otra unidad atómica,
// con o sin prefijo y sin operadores, siguiendo la cadena <value> hasta una
// unidad base.
// canon(1 u) = factor × canon(1 definición). Las especiales, las
// arbitrarias y las que se definen con una expresión quedan fuera: las
// prueban la prosa (TestCanonical) y los otros dos oráculos.
func TestCanonicalOfAtomsFollowsEssence(t *testing.T) {
	c := canonicalizer(t)
	e := readEssence(t)
	base := map[string]bool{}
	for _, b := range e.BaseUnits {
		base[b.Code] = true
	}
	def := map[string][2]string{}
	for _, u := range e.Units {
		if u.IsSpecial == "yes" || u.IsArb == "yes" {
			continue
		}
		def[u.Code] = [2]string{u.Value.Unit, u.Value.Value}
	}
	metric := map[string]bool{}
	for _, b := range e.BaseUnits {
		metric[b.Code] = true
	}
	for _, u := range e.Units {
		if u.IsMetric == "yes" {
			metric[u.Code] = true
		}
	}
	prefix := map[string]*big.Rat{}
	for _, p := range e.Prefixes {
		f, ok := parseFactor(p.Value.Value)
		if !ok {
			t.Fatalf("prefix %s: value %q", p.Code, p.Value.Value)
		}
		prefix[p.Code] = f
	}
	// factor: el valor de 1 u en la unidad base a la que llega la cadena. Un
	// código que no es atómico se lee como prefijo más unidad métrica.
	var factor func(code string, depth int) (*big.Rat, string, bool)
	factor = func(code string, depth int) (*big.Rat, string, bool) {
		if base[code] {
			return big.NewRat(1, 1), code, true
		}
		d, ok := def[code]
		if !ok && depth > 0 {
			for p, pf := range prefix {
				if rest, found := strings.CutPrefix(code, p); found && metric[rest] {
					if f, baseCode, ok := factor(rest, depth+1); ok {
						return f.Mul(f, pf), baseCode, true
					}
				}
			}
		}
		if !ok || depth > 20 {
			return nil, "", false
		}
		f, ok := parseFactor(d[1])
		if !ok {
			return nil, "", false
		}
		next, baseCode, ok := factor(d[0], depth+1)
		if !ok {
			return nil, "", false
		}
		return f.Mul(f, next), baseCode, true
	}
	checked := 0
	for code := range def {
		want, baseCode, ok := factor(code, 0)
		if !ok {
			continue
		}
		checked++
		got, ok := c.Canonical(decimal.NewFromInt(1), code)
		if !ok {
			t.Errorf("%s: no canonical form, want %s %s", code, want.RatString(), baseCode)
			continue
		}
		if !got.Value.Equal(roundHalfEven(want, ucum.Digits)) || got.Code != baseCode {
			t.Errorf("%s: canonical %s %s, want %s %s", code, got.Value, got.Code, want.RatString(), baseCode)
		}
	}
	if checked < 10 {
		t.Fatalf("only %d atoms reach a base unit through atoms: the oracle checks too little", checked)
	}
	t.Logf("%d atoms checked against ucum-essence.xml", checked)
}

// Oráculo 2 (C3): multiplicatividad. Un prefijo multiplica por su valor, y
// canon(a/b) = canon(a) / canon(b), con unidades atómicas métricas de la
// esencia. No depende de cómo el canonicalizador interpreta las unidades.
func TestCanonicalIsMultiplicative(t *testing.T) {
	c := canonicalizer(t)
	e := readEssence(t)
	var metric []string
	for _, b := range e.BaseUnits {
		metric = append(metric, b.Code)
	}
	for _, u := range e.Units {
		if u.IsMetric == "yes" && u.IsSpecial != "yes" && u.IsArb != "yes" {
			metric = append(metric, u.Code)
		}
	}
	one := decimal.NewFromInt(1)
	exactValue := func(code string) (*big.Rat, string, bool) {
		q, ok := c.Canonical(one, code)
		if !ok || !q.Exact {
			return nil, "", false
		}
		return q.Value.Rat(), q.Code, true
	}
	checked := 0
	for _, p := range e.Prefixes {
		pf, ok := parseFactor(p.Value.Value)
		if !ok {
			t.Fatalf("prefix %s: value %q", p.Code, p.Value.Value)
		}
		for _, u := range metric {
			a, ac, ok := exactValue(u)
			if !ok {
				continue
			}
			pu, pc, ok := exactValue(p.Code + u)
			if !ok {
				continue
			}
			checked++
			if want := new(big.Rat).Mul(pf, a); pu.Cmp(want) != 0 || pc != ac {
				t.Errorf("%s%s = %s %s, want %s × canon(%s) = %s %s", p.Code, u, pu.RatString(), pc, p.Value.Value, u, want.RatString(), ac)
			}
		}
	}
	for _, pair := range [][2]string{{"g", "L"}, {"mol", "L"}, {"m", "s"}, {"g", "m"}, {"N", "m2"}, {"J", "s"}} {
		a, _, okA := exactValue(pair[0])
		b, _, okB := exactValue(pair[1])
		q, _, okQ := exactValue(pair[0] + "/" + pair[1])
		if !okA || !okB || !okQ {
			t.Errorf("%s/%s: no exact canonical form", pair[0], pair[1])
			continue
		}
		checked++
		if want := new(big.Rat).Quo(a, b); q.Cmp(want) != 0 {
			t.Errorf("%s/%s = %s, want %s", pair[0], pair[1], q.RatString(), want.RatString())
		}
	}
	if checked < 100 {
		t.Fatalf("only %d multiplicative checks", checked)
	}
	t.Logf("%d multiplicative checks", checked)
}

// implicitRange: [v − ½·10^e, v + ½·10^e], la precisión implícita de un
// decimal (search §3.1.1.4.5: «2.0 has an implicit range of 1.95 to 2.05»).
func implicitRange(v decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	half := decimal.New(5, v.Exponent()-1)
	return v.Sub(half), v.Add(half)
}

// Oráculo 3 (C3): las conversiones de UcumFunctionalTests.xml, la suite de
// la implementación de referencia. outcome lleva su propia precisión: la
// forma canónica de value en srcUnit tiene que caer en la imagen canónica
// del rango implícito de outcome en dstUnit.
func TestCanonicalMatchesReferenceConversions(t *testing.T) {
	c := canonicalizer(t)
	b, err := os.ReadFile(filepath.Join(ucumDir(t), "internal", "engine", "testdata", "UcumFunctionalTests.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Conversion struct {
			Cases []struct {
				ID      string `xml:"id,attr"`
				Value   string `xml:"value,attr"`
				Src     string `xml:"srcUnit,attr"`
				Dst     string `xml:"dstUnit,attr"`
				Outcome string `xml:"outcome,attr"`
			} `xml:"case"`
		} `xml:"conversion"`
	}
	if err := xml.Unmarshal(b, &suite); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, k := range suite.Conversion.Cases {
		got, ok := c.Canonical(dec(k.Value), k.Src)
		if !ok {
			// Una escala no racional no tiene forma canónica (plan 003 §2.1).
			if _, okD := c.Canonical(dec(k.Outcome), k.Dst); okD {
				t.Errorf("%s: %s %s has no canonical form, but %s %s does", k.ID, k.Value, k.Src, k.Outcome, k.Dst)
			}
			continue
		}
		lo, hi := implicitRange(dec(k.Outcome))
		clo, chi, code, ok := c.Bounds(lo, hi, k.Dst)
		if !ok {
			t.Errorf("%s: no canonical bounds for %s", k.ID, k.Dst)
			continue
		}
		checked++
		if code != got.Code || got.Value.LessThan(clo) || got.Value.GreaterThan(chi) {
			t.Errorf("%s: %s %s = %s %s, outside [%s, %s] %s from %s %s", k.ID, k.Value, k.Src, got.Value, got.Code, clo, chi, code, k.Outcome, k.Dst)
		}
	}
	if checked < 25 {
		t.Fatalf("only %d of %d reference conversions checked", checked, len(suite.Conversion.Cases))
	}
	t.Logf("%d reference conversions", checked)
}

// Las unidades especiales cuya función no es afín (logaritmos, tangentes,
// raíz cuadrada) no conservan el orden ni las diferencias: sin forma
// canónica (plan 003 §2.1). Afines son solo las de temperatura con offset
// (UCUM §22, tabla de unidades especiales: Cel, degF, degRe), que prueba
// TestCanonical.
func TestNonAffineSpecialUnitsHaveNoCanonical(t *testing.T) {
	c := canonicalizer(t)
	affine := map[string]bool{"Cel": true, "degF": true, "degRe": true}
	checked := 0
	for _, u := range readEssence(t).Units {
		if u.IsSpecial != "yes" {
			continue
		}
		if u.Value.Function.Name == "" {
			t.Fatalf("%s: special unit without a function", u.Code)
		}
		if affine[u.Value.Function.Name] {
			continue
		}
		checked++
		for _, v := range []string{"1", "7.2", "-3"} {
			if q, ok := c.Canonical(dec(v), u.Code); ok {
				t.Errorf("%s %s (%s): canonical %s %s, want none", v, u.Code, u.Value.Function.Name, q.Value, q.Code)
			}
		}
		if u.IsMetric == "yes" {
			if q, ok := c.Canonical(dec("1"), "d"+u.Code); ok {
				t.Errorf("d%s: canonical %s %s, want none", u.Code, q.Value, q.Code)
			}
		}
	}
	if checked < 15 {
		t.Fatalf("only %d non-affine special units", checked)
	}
	t.Logf("%d non-affine special units", checked)
}

// --- ida y vuelta de D1 sobre ucum-common --------------------------------

// ucumCommon lee los códigos del ValueSet ucum-common del package núcleo de
// cada versión.
func ucumCommon(t *testing.T) map[string][]string {
	t.Helper()
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "hl7.fhir.r*.core-*.tgz"))
	if len(files) < 3 {
		t.Fatalf("core packages not found in %s", dir)
	}
	out := map[string][]string{}
	for _, f := range files {
		codes := readValueSetCodes(t, f, "package/ValueSet-ucum-common.json")
		if len(codes) == 0 {
			t.Fatalf("%s: no ucum-common codes", f)
		}
		out[filepath.Base(f)] = codes
	}
	return out
}

func readValueSetCodes(t *testing.T, file, name string) []string {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name != name {
			continue
		}
		var vs struct {
			Compose struct {
				Include []struct {
					Concept []struct {
						Code string `json:"code"`
					} `json:"concept"`
				} `json:"include"`
			} `json:"compose"`
		}
		if err := json.NewDecoder(tr).Decode(&vs); err != nil {
			t.Fatal(err)
		}
		var codes []string
		for _, inc := range vs.Compose.Include {
			for _, c := range inc.Concept {
				codes = append(codes, c.Code)
			}
		}
		return codes
	}
}

// D1 (plan 003 §4): la cantidad indexada cumple su propio eq. La imagen
// canónica del rango implícito del valor, con Bounds, contiene el centro
// canónico redondeado, y conserva el orden.
func TestCanonicalRoundTrip(t *testing.T) {
	c := canonicalizer(t)
	for pkg, codes := range ucumCommon(t) {
		canonical, inexact, none := 0, 0, 0
		for _, code := range codes {
			for _, v := range []string{"1", "7", "0.07", "98.6"} {
				q, ok := c.Canonical(dec(v), code)
				if !ok {
					none++
					continue
				}
				canonical++
				if !q.Exact {
					inexact++
				}
				lo, hi := implicitRange(dec(v))
				clo, chi, ccode, ok := c.Bounds(lo, hi, code)
				if !ok || ccode != q.Code {
					t.Errorf("%s: %s %s: Bounds ok=%v code %q, canonical code %q", pkg, v, code, ok, ccode, q.Code)
					continue
				}
				if !clo.LessThan(chi) {
					t.Errorf("%s: %s %s: bounds [%s, %s] lose the order", pkg, v, code, clo, chi)
				}
				if q.Value.LessThan(clo) || q.Value.GreaterThan(chi) {
					t.Errorf("%s: %s %s: canonical %s outside its own bounds [%s, %s]", pkg, v, code, q.Value, clo, chi)
				}
			}
		}
		if none > 4*20 {
			t.Errorf("%s: %d values without a canonical form", pkg, none)
		}
		t.Logf("%s: %d codes, %d canonical values (%d rounded), %d without canonical form", pkg, len(codes), canonical, inexact, none)
	}
}

// Bounds: el rango convertido contiene al exacto (lo <= exacto <= hi), cada
// límite tiene a lo más Digits cifras y es el exacto cuando este cabe. Un
// rango invertido o sin forma canónica no tiene límites. [ft_us] = 1200/3937 m
// (ucum-essence.xml), sin expansión decimal finita.
func TestBounds(t *testing.T) {
	c := canonicalizer(t)
	ftUS := big.NewRat(1200, 3937)
	for _, tc := range []struct {
		lo, hi, code   string
		wantLo, wantHi *big.Rat // nil: sin límites
		wantCode       string
	}{
		{"1", "1", "[ft_us]", ftUS, ftUS, "m"},
		{"-1", "2", "[ft_us]", new(big.Rat).Neg(ftUS), new(big.Rat).Mul(ftUS, big.NewRat(2, 1)), "m"},
		{"-10", "20", "Cel", rat("263.15"), rat("293.15"), "K"},
		{"5", "10", "mg", rat("0.005"), rat("0.01"), "g"},
		{"1.0000000000000000000000000000000015", "1.0000000000000000000000000000000015", "m", rat("1.0000000000000000000000000000000015"), rat("1.0000000000000000000000000000000015"), "m"},
		{"2", "1", "m", nil, nil, ""},
		{"1", "2", "[pH]", nil, nil, ""},
		{"1", "2", "not-a-unit", nil, nil, ""},
	} {
		lo, hi, code, ok := c.Bounds(dec(tc.lo), dec(tc.hi), tc.code)
		name := tc.lo + ".." + tc.hi + " " + tc.code
		if tc.wantLo == nil {
			if ok {
				t.Errorf("%s: bounds %s..%s %s, want none", name, lo, hi, code)
			}
			continue
		}
		if !ok || code != tc.wantCode {
			t.Errorf("%s: ok %v code %q, want %q", name, ok, code, tc.wantCode)
			continue
		}
		for _, b := range []struct {
			got   decimal.Decimal
			exact *big.Rat
			sign  int // el límite respecto del exacto: -1 lo, +1 hi
		}{{lo, tc.wantLo, -1}, {hi, tc.wantHi, 1}} {
			cmp := ratOf(b.got).Cmp(b.exact)
			if cmp == -b.sign {
				t.Errorf("%s: bound %s on the wrong side of %s", name, b.got, b.exact.RatString())
			}
			if digits := len(strings.TrimRight(new(big.Int).Abs(b.got.Coefficient()).String(), "0")); digits > ucum.Digits {
				t.Errorf("%s: bound %s has %d digits", name, b.got, digits)
			}
			if want := roundHalfEven(b.exact, ucum.Digits); ratOf(want).Cmp(b.exact) == 0 && cmp != 0 {
				t.Errorf("%s: bound %s, want the exact %s", name, b.got, want)
			}
		}
	}
}

// dims son los exponentes de las unidades base de UCUM.
type dims map[string]int

func (d dims) add(o dims, sign int) {
	for k, v := range o {
		if d[k] += sign * v; d[k] == 0 {
			delete(d, k)
		}
	}
}

// key es una clave de las dimensiones, independiente del orden.
func (d dims) key() string {
	parts := make([]string, 0, len(d))
	for k, v := range d {
		parts = append(parts, k+"^"+strconv.Itoa(v))
	}
	slices.Sort(parts)
	return strings.Join(parts, ".")
}

func (d dims) equal(o dims) bool {
	if len(d) != len(o) {
		return false
	}
	for k, v := range d {
		if o[k] != v {
			return false
		}
	}
	return true
}

// essenceTerms lee expresiones UCUM con las definiciones de la esencia, de
// forma independiente del canonicalizador: término con «.» y «/», paréntesis,
// factores enteros, exponentes, anotaciones y prefijos de unidades métricas
// (UCUM §2-§9). baseOnly acepta solo unidades base, para leer el código
// canónico.
type essenceTerms struct {
	base   map[string]bool
	def    map[string][2]string // código → (expresión, valor), sin especiales ni arbitrarias
	metric map[string]bool
	prefix map[string]*big.Rat
}

func (p essenceTerms) term(s string, baseOnly bool, depth int) (*big.Rat, dims, bool) {
	f, d := big.NewRat(1, 1), dims{}
	if depth > 30 {
		return nil, nil, false
	}
	sign, i := 1, 0
	if strings.HasPrefix(s, "/") {
		sign, i = -1, 1
	}
	for i <= len(s) {
		// Un componente: hasta «.» o «/» fuera de paréntesis, corchetes y
		// llaves.
		j, nest := i, 0
		for ; j < len(s); j++ {
			switch c := s[j]; {
			case c == '(' || c == '[' || c == '{':
				nest++
			case c == ')' || c == ']' || c == '}':
				nest--
			case nest == 0 && (c == '.' || c == '/'):
				goto done
			}
		}
	done:
		cf, cd, ok := p.component(s[i:j], baseOnly, depth)
		if !ok {
			return nil, nil, false
		}
		if sign > 0 {
			f.Mul(f, cf)
		} else {
			f.Quo(f, cf)
		}
		d.add(cd, sign)
		if j >= len(s) {
			break
		}
		sign = 1
		if s[j] == '/' {
			sign = -1
		}
		i = j + 1
	}
	return f, d, true
}

func (p essenceTerms) component(s string, baseOnly bool, depth int) (*big.Rat, dims, bool) {
	// Un componente vacío («g..m», «m.») no es UCUM; uno que es solo una
	// anotación vale 1 (ronda 2 del review del 003, Codex).
	if s == "" {
		return nil, nil, false
	}
	// Una anotación no tiene dimensión. Va una sola vez, al final del
	// componente o sola (UCUM §2.6); «g{a}1» y «g{a}{b}» no son UCUM (ronda 3
	// del review del 003, Codex).
	if i := strings.Index(s, "{"); i >= 0 {
		if !strings.HasSuffix(s, "}") || strings.Count(s, "{") != 1 || strings.Count(s, "}") != 1 {
			return nil, nil, false
		}
		s = s[:i]
		if s == "" {
			return big.NewRat(1, 1), dims{}, true
		}
	}
	switch {
	case strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"):
		return p.term(s[1:len(s)-1], baseOnly, depth+1)
	case strings.Trim(s, "0123456789") == "":
		n, ok := new(big.Rat).SetString(s)
		return n, dims{}, ok
	}
	if f, d, ok := p.atom(s, baseOnly, depth); ok {
		return f, d, true
	}
	// Exponente al final: «m2», «s-2», «10*-3».
	k := len(s)
	for k > 0 && s[k-1] >= '0' && s[k-1] <= '9' {
		k--
	}
	if k > 0 && (s[k-1] == '-' || s[k-1] == '+') {
		k--
	}
	if k == 0 || k == len(s) {
		return nil, nil, false
	}
	exp, err := strconv.Atoi(s[k:])
	if err != nil {
		return nil, nil, false
	}
	f, d, ok := p.atom(s[:k], baseOnly, depth)
	if !ok {
		return nil, nil, false
	}
	out, dd := big.NewRat(1, 1), dims{}
	for range absInt(exp) {
		out.Mul(out, f)
		dd.add(d, 1)
	}
	if exp < 0 {
		out.Inv(out)
		for k := range dd {
			dd[k] = -dd[k]
		}
	}
	return out, dd, true
}

func (p essenceTerms) atom(code string, baseOnly bool, depth int) (*big.Rat, dims, bool) {
	if p.base[code] {
		return big.NewRat(1, 1), dims{code: 1}, true
	}
	if baseOnly {
		return nil, nil, false
	}
	if d, ok := p.def[code]; ok {
		v, ok := parseFactor(d[1])
		if !ok {
			return nil, nil, false
		}
		f, dd, ok := p.term(d[0], false, depth+1)
		if !ok {
			return nil, nil, false
		}
		return f.Mul(f, v), dd, true
	}
	for pre, pf := range p.prefix {
		if rest, found := strings.CutPrefix(code, pre); found && p.metric[rest] {
			if f, dd, ok := p.atom(rest, false, depth+1); ok {
				return f.Mul(f, pf), dd, true
			}
		}
	}
	return nil, nil, false
}

// Oráculo 1b (ronda 1 del review del 003, Codex 4): cada unidad no especial
// ni arbitraria de la esencia, con su definición leída como expresión. El
// valor canónico de 1 u es el producto de los factores de la cadena, y el
// código canónico, leído solo con unidades base, tiene las mismas
// dimensiones y ningún factor. La sintaxis del código la valida gofhir/ucum
// (Validate): el lector propio da el factor y las dimensiones, que es lo que
// tiene que ser independiente; su gramática no es la de UCUM completa
// (decisión del usuario del 25-10-2026, tras la ronda 3 del review).
func TestCanonicalOfDefinitionsFollowsEssence(t *testing.T) {
	c := canonicalizer(t)
	e := readEssence(t)
	p := essenceTerms{base: map[string]bool{}, def: map[string][2]string{}, metric: map[string]bool{}, prefix: map[string]*big.Rat{}}
	for _, b := range e.BaseUnits {
		p.base[b.Code], p.metric[b.Code] = true, true
	}
	excluded := map[string]bool{}
	for _, u := range e.Units {
		if u.IsMetric == "yes" {
			p.metric[u.Code] = true
		}
		if u.IsSpecial == "yes" || u.IsArb == "yes" {
			excluded[u.Code] = true
			continue
		}
		p.def[u.Code] = [2]string{u.Value.Unit, u.Value.Value}
	}
	for _, pr := range e.Prefixes {
		f, ok := parseFactor(pr.Value.Value)
		if !ok {
			t.Fatalf("prefix %s: value %q", pr.Code, pr.Value.Value)
		}
		p.prefix[pr.Code] = f
	}
	syntax, err := gucum.New()
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	// Ronda 2 del review (Fable): las unidades conmensurables comparten la
	// misma cadena canónica, o la búsqueda no las cruza (kPa y [psi]).
	byDims := map[string]string{}
	for code := range p.def {
		want, wantDims, ok := p.term(code, false, 0)
		if !ok {
			continue // usa una especial o una arbitraria
		}
		checked++
		got, ok := c.Canonical(decimal.NewFromInt(1), code)
		if !ok {
			t.Errorf("%s: no canonical form, want %s %v", code, want.RatString(), wantDims)
			continue
		}
		if err := syntax.Validate(got.Code); err != nil {
			t.Errorf("%s: canonical code %q is not UCUM: %v", code, got.Code, err)
		}
		gotF, gotDims, ok := p.term(got.Code, true, 0)
		if !ok || gotF.Cmp(big.NewRat(1, 1)) != 0 || !gotDims.equal(wantDims) {
			t.Errorf("%s: canonical code %q (%v), want only base units %v", code, got.Code, gotDims, wantDims)
		}
		if !got.Value.Equal(roundHalfEven(want, ucum.Digits)) {
			t.Errorf("%s: canonical %s, want %s", code, got.Value, want.RatString())
		}
		if prev, seen := byDims[wantDims.key()]; seen && prev != got.Code {
			t.Errorf("%s: canonical code %q, another unit of the same dimensions has %q", code, got.Code, prev)
		}
		byDims[wantDims.key()] = got.Code
		// Ronda 4 del review (Fable): el código canónico es su propio
		// canónico. Una dimensión con una sola definición no tiene con qué
		// cruzarse en byDims, y «K1» o un orden distinto pasarían.
		if again, ok := c.Canonical(decimal.NewFromInt(1), got.Code); !ok || again.Code != got.Code || !again.Value.Equal(decimal.NewFromInt(1)) {
			t.Errorf("%s: canonical code %q is not its own canonical form (%q %s)", code, got.Code, again.Code, again.Value)
		}
	}
	if checked < len(p.def)*3/4 {
		t.Fatalf("only %d of %d definitions read: the oracle checks too little", checked, len(p.def))
	}
	t.Logf("%d of %d definitions checked against ucum-essence.xml (%d special or arbitrary excluded)", checked, len(p.def), len(excluded))
}

// El canonicalizador se declara seguro para uso concurrente: lo comparte
// cada Extract. go test -race lo verifica (ronda 1 del review del 003).
func TestCanonicalizerIsConcurrent(t *testing.T) {
	c := canonicalizer(t)
	codes := []string{"mg", "mg/dL", "Cel", "[degF]", "[ft_us]", "mmol/L", "[pH]", "kPa"}
	want := make([]ucumResult, len(codes))
	for i, code := range codes {
		want[i] = canonicalOf(c, code)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				for i, code := range codes {
					if got := canonicalOf(c, code); got != want[i] {
						errs <- fmt.Sprintf("%s: %v, want %v", code, got, want[i])
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

type ucumResult struct {
	value, code string
	ok          bool
}

func canonicalOf(c *ucum.Canonicalizer, code string) ucumResult {
	q, ok := c.Canonical(dec("1.5"), code)
	return ucumResult{q.Value.String(), q.Code, ok}
}
