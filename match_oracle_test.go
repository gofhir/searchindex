package searchindex_test

// Oráculo de Match independiente del índice (plan 010, criterio 3, hallazgo 9).
//
// El esperado nunca sale de Extract ni de Match: el oráculo lee el JSON del
// recurso con los oráculos de fuente del repo (source_rules_test.go,
// source_completeness_test.go y los de valores de generated_test.go), escribe
// consultas desde esos valores, y calcula con la regla de la especificación
// (R4 §3.1.1.4, R5 §3.2.1.5; ADR-010 y ADR-011) si cada una tiene que casar.
// Después compara con query.Match(Extract(recurso), query.Parse(consulta)).
//
//   - Un valor que el oráculo ve y el índice no tiene hace fallar (la consulta
//     positiva no casa); un valor que el índice tiene de más también (un
//     negativo certificado casa).
//   - Los negativos certificados son consultas que el oráculo da por vacías:
//     otro código, otro sistema, otro id, una fecha fuera del intervalo, un
//     número fuera del rango implícito…
//   - Lo que la especificación o el plan dejan indefinido da un esperado
//     «desconocido» (triUnknown): esa consulta se cuenta aparte y no se
//     compara. Ninguna divergencia se omite en silencio: o es un fallo o está
//     en oracleAllowlist con su motivo.
//   - ErrIndeterminate es aceptable solo si el recurso tiene una advertencia
//     de clase incomplete para el parámetro; se cuenta aparte.
//
// Necesita los packages (make check-packages); sin SEARCHINDEX_PACKAGES se
// omite. Synthea no está en este repo: la población son los ejemplos oficiales
// y los generados.

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/big"
	"math/rand"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// --- esperado de tres valores ------------------------------------------------

type tri int8

const (
	triUnknown tri = iota // la especificación o el plan no lo deciden: no se compara
	triNo
	triYes
)

func triOf(b bool) tri {
	if b {
		return triYes
	}
	return triNo
}

func (a tri) or(b tri) tri {
	switch {
	case a == triYes || b == triYes:
		return triYes
	case a == triNo && b == triNo:
		return triNo
	}
	return triUnknown
}

func (a tri) and(b tri) tri {
	switch {
	case a == triNo || b == triNo:
		return triNo
	case a == triYes && b == triYes:
		return triYes
	}
	return triUnknown
}

func (a tri) not() tri {
	switch a {
	case triYes:
		return triNo
	case triNo:
		return triYes
	}
	return triUnknown
}

func anyOf[T any](xs []T, f func(T) tri) tri {
	out := triNo
	for _, x := range xs {
		out = out.or(f(x))
	}
	return out
}

// --- los valores que el oráculo lee del JSON ------------------------------------

type oTok struct {
	sys, code, display, text, assigner string
	prim                               bool // sin sistema ni forma con «|»: un primitivo (code, boolean, string…) o un ContactPoint, no un Coding o un Identifier
	str                                bool // el tipo del valor es exactamente string: «not case sensitive» (R4 §3.1.1.4.10)
}

type oDate struct {
	start, end         time.Time
	openStart, openEnd bool
}

type oQty struct {
	v               decimal.Decimal
	comp            string
	sys, code, unit string
	rng             bool
	low, high       *oQty
}

type oVal struct {
	tok  *oTok
	str  *string
	uri  *string
	ref  *searchindex.Reference
	date *oDate
	num  *decimal.Decimal
	qty  *oQty
}

type oParam struct {
	sp        searchindex.SearchParameter
	vals      []oVal
	comps     [][][]oVal // composite: entrada, componente, valores
	compTypes []string
}

func (p oParam) empty() bool { return len(p.vals) == 0 && len(p.comps) == 0 }

// --- lectura ----------------------------------------------------------------

// oracleInput es un recurso de la población: sus bytes y sus hojas.
type oracleInput struct {
	name, rt string
	raw      []byte
	// leaves da las hojas: con tipos en un generado, solo por ubicación en un ejemplo.
	leaves func() leaves
}

// oracleResource es un recurso ya abierto para el oráculo.
type oracleResource struct {
	in  oracleInput
	doc *fhirpath.Document
	lv  *leaves
}

func (r *oracleResource) leaves() leaves {
	if r.lv == nil {
		l := r.in.leaves()
		r.lv = &l
	}
	return *r.lv
}

type oracleReader struct {
	v     version
	defs  searchindex.Definitions
	cache *fhirpath.ExpressionCache
	run   oracleRun
}

// read lee los valores de un parámetro desde el JSON. skip no vacío: el
// oráculo no puede leer el parámetro en este recurso (se cuenta y se muestra).
func (r *oracleReader) read(res *oracleResource, sp searchindex.SearchParameter, warns []searchindex.Warning) (oParam, string) {
	p := oParam{sp: sp}
	expr, err := r.cache.Get(sp.Expression)
	if err != nil {
		return p, "the expression does not compile"
	}
	switch sp.Type {
	case "token", "string", "uri", "reference":
		return r.readSources(res, p, expr, warns)
	case "date", "number", "quantity":
		col, err := res.doc.EvaluateWithOptions(expr, fhirpath.WithModel(r.v.model), fhirpath.WithResolver(specResolver{r.v.model.IsResource}))
		if err != nil {
			return p, "the evaluation fails"
		}
		lv := res.leaves()
		for _, val := range col {
			entries, bad := valueEntries(lv, sp, val, r.v.model.IsResource)
			if bad != "" {
				return p, "the oracle does not read a value: " + bad
			}
			for _, k := range entries {
				v, err := decodeEntry(sp.Type, k)
				if err != nil {
					return p, err.Error()
				}
				p.vals = append(p.vals, v)
			}
		}
	case "composite":
		x, ok := r.run.expectedComposite(res.leaves(), res.doc, sp)
		if !ok {
			return p, "a component has no rule"
		}
		if x.invalid != "" {
			return p, "the composite oracle does not read it: " + x.invalid
		}
		for _, c := range sp.Components {
			csp, _ := r.defs.SearchParameterByURL(c.Definition)
			p.compTypes = append(p.compTypes, csp.Type)
		}
		for _, k := range x.entries {
			var comps [][]string
			if err := json.Unmarshal([]byte(k), &comps); err != nil || len(comps) != len(p.compTypes) {
				return p, "composite entry not readable"
			}
			entry := make([][]oVal, len(comps))
			for i, vals := range comps {
				for _, vk := range vals {
					v, err := decodeEntry(p.compTypes[i], vk)
					if err != nil {
						return p, err.Error()
					}
					entry[i] = append(entry[i], v)
				}
			}
			p.comps = append(p.comps, entry)
		}
	}
	return p, ""
}

// readSources lee token, string, uri y reference como TestSourceCompleteness:
// cada fuente que la especificación indexa da un valor.
func (r *oracleReader) readSources(res *oracleResource, p oParam, expr *fhirpath.Expression, warns []searchindex.Warning) (oParam, string) {
	sp := p.sp
	results, err := evalSources(r.v.model, res.doc, expr)
	if err != nil {
		return p, "the evaluation fails"
	}
	jsons := make([]string, len(results))
	for i, x := range results {
		jsons[i] = x.json
	}
	var nodes []rawNode
	if sp.Type == "string" {
		nodes = stringNodes(jsons)
	} else {
		nodes = rawNodes(jsons, r.v.model.IsResource)
	}
	warned := func(i int) bool {
		return slices.ContainsFunc(warns, func(w searchindex.Warning) bool { return w.Value == results[i].text })
	}
	c := srcCase{sp: sp, model: r.v.model}
	for _, n := range nodes {
		x := results[n.result]
		if x.valueless || !indexableFor(r.v.model, sp.Type, x.typ) {
			continue
		}
		n.typ = x.typ
		n.canonical = isCanonicalType(r.v.model, x.typ)
		required := false
		switch sp.Type {
		case "token":
			required = tokenRequired(n)
		case "string":
			required = true
		case "uri":
			required = primRequired(n)
		case "reference":
			required = refRequired(n)
		}
		if !required || (invalidSource(c, n) && warned(n.result)) {
			continue
		}
		switch sp.Type {
		case "token":
			t := oracleToken(n)
			p.vals = append(p.vals, oVal{tok: &t})
		case "string":
			s := *n.prim
			p.vals = append(p.vals, oVal{str: &s})
		case "uri":
			s := *n.prim
			p.vals = append(p.vals, oVal{uri: &s})
		case "reference":
			for _, ref := range refCandidates(n) {
				ref := ref
				p.vals = append(p.vals, oVal{ref: &ref})
			}
		}
	}
	return p, ""
}

// oracleToken: los campos de un token desde su fuente, como tokenMatches los
// exige (source_rules_test.go).
func oracleToken(n rawNode) oTok {
	if n.prim != nil {
		return oTok{code: *n.prim, prim: true, str: fhirTypeName(n.typ) == "string"}
	}
	if fhirTypeName(n.typ) == "ContactPoint" {
		// Sin sistema, y la forma con «|» no se permite (R4 §3.1.1.4.10: «For token
		// parameters on elements of type ContactPoint, uri, or boolean, the
		// presence of the pipe symbol SHALL NOT be used»): como un primitivo.
		return oTok{code: str(n.obj, "value"), prim: true}
	}
	code := str(n.obj, "code")
	if code == "" {
		code = str(n.obj, "value")
	}
	return oTok{sys: str(n.obj, "system"), code: code, display: str(n.obj, "display"), text: tokenText(n), assigner: assignerDisplay(n.obj)}
}

// decodeEntry lee la clave de una entrada esperada (entryKey, keyOfNumber,
// keyOfQuantity) como valor del oráculo.
func decodeEntry(typ, key string) (oVal, error) {
	bad := func(err error) (oVal, error) { return oVal{}, fmt.Errorf("entry %s not readable: %v", key, err) }
	switch typ {
	case "token":
		var t searchindex.Token
		if err := json.Unmarshal([]byte(key), &t); err != nil {
			return bad(err)
		}
		o := oTok{sys: t.System, code: t.Code, display: t.Display, text: t.Text, assigner: t.AssignerDisplay}
		return oVal{tok: &o}, nil
	case "string":
		var s searchindex.String
		if err := json.Unmarshal([]byte(key), &s); err != nil {
			return bad(err)
		}
		return oVal{str: &s.Exact}, nil
	case "uri":
		var s string
		if err := json.Unmarshal([]byte(key), &s); err != nil {
			return bad(err)
		}
		return oVal{uri: &s}, nil
	case "reference":
		var r searchindex.Reference
		if err := json.Unmarshal([]byte(key), &r); err != nil {
			return bad(err)
		}
		return oVal{ref: &r}, nil
	case "date":
		var d struct {
			Start, End         time.Time
			OpenStart, OpenEnd bool
		}
		if err := json.Unmarshal([]byte(key), &d); err != nil {
			return bad(err)
		}
		return oVal{date: &oDate{d.Start, d.End, d.OpenStart, d.OpenEnd}}, nil
	case "number":
		var k numberKey
		if err := json.Unmarshal([]byte(key), &k); err != nil {
			return bad(err)
		}
		d, err := decodeDecimal(k.Value)
		if err != nil {
			return bad(err)
		}
		return oVal{num: &d}, nil
	case "quantity":
		var k quantityKey
		if err := json.Unmarshal([]byte(key), &k); err != nil {
			return bad(err)
		}
		q, err := decodeQuantity(k)
		if err != nil {
			return bad(err)
		}
		return oVal{qty: q}, nil
	}
	return oVal{}, fmt.Errorf("type %s has no entries", typ)
}

// decodeDecimal lee exactDecimal: coeficiente, «e» y exponente.
func decodeDecimal(s string) (decimal.Decimal, error) {
	c, e, ok := strings.Cut(s, "e")
	if !ok {
		return decimal.Decimal{}, fmt.Errorf("not an exact decimal: %q", s)
	}
	coef, ok := new(big.Int).SetString(c, 10)
	exp, err := strconv.Atoi(e)
	if !ok || err != nil {
		return decimal.Decimal{}, fmt.Errorf("not an exact decimal: %q", s)
	}
	return decimal.NewFromBigInt(coef, int32(exp)), nil
}

func decodeQuantity(k quantityKey) (*oQty, error) {
	q := &oQty{comp: k.Comparator, sys: k.System, code: k.Code, unit: k.Unit, rng: k.Range}
	if !k.Range {
		v, err := decodeDecimal(k.Value)
		if err != nil {
			return nil, err
		}
		q.v = v
	}
	for _, b := range []struct {
		from *quantityKey
		to   **oQty
	}{{k.Low, &q.low}, {k.High, &q.high}} {
		if b.from != nil {
			bq, err := decodeQuantity(*b.from)
			if err != nil {
				return nil, err
			}
			*b.to = bq
		}
	}
	return q, nil
}

// --- las reglas de la especificación sobre los valores del oráculo ------------

// qTok es el valor de una consulta de token (R4 §3.1.1.4.10).
type qTok struct {
	sys     string
	hasSys  bool
	code    string
	hasCode bool
}

// matchToken: code, system|code, system| y |code. En un primitivo (un
// elemento code, boolean…) un sistema en la consulta es la pérdida conocida
// D12 (TestCodeImplicitSystemKnownLoss): la especificación le da el sistema
// del value set y el índice no lo guarda, así que el oráculo no lo juzga.
func matchToken(e oTok, q qTok) tri {
	if e.prim && q.hasSys {
		if !q.hasCode || e.code == q.code {
			return triUnknown
		}
		return triNo
	}
	// «If the underlying data type is string then the search is not case
	// sensitive» (R4 §3.1.1.4.10, R5 §3.2.1.5.13); solo string, no code ni id.
	same := func(a, b string) bool {
		if e.str {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	switch {
	case !q.hasSys:
		return triOf(same(e.code, q.code))
	case q.sys == "":
		return triOf(e.sys == "" && same(e.code, q.code))
	case !q.hasCode:
		return triOf(e.sys == q.sys)
	}
	return triOf(e.sys == q.sys && same(e.code, q.code))
}

// matchTokenText: «:text» busca por el comienzo del texto, sin mayúsculas ni
// acentos, en el display y en el text; R5 también en assigner.display
// (§3.2.1.5.5.13).
func matchTokenText(version string, e oTok, q string) bool {
	nq := oracleNormalize(q)
	if nq == "" {
		return false
	}
	texts := []string{e.text, e.display}
	if version == "R5" {
		texts = append(texts, e.assigner)
	}
	for _, t := range texts {
		if t != "" && strings.HasPrefix(oracleNormalize(t), nq) {
			return true
		}
	}
	return false
}

// matchString: el valor por defecto es «starts with», sin mayúsculas ni
// acentos; :exact, igualdad exacta; :contains, contiene (R4 §3.1.1.4.8).
func matchString(mod, exact, q string) bool {
	switch mod {
	case "exact":
		return exact == q
	}
	nq := oracleNormalize(q)
	if nq == "" {
		return false
	}
	if mod == "contains" {
		return strings.Contains(oracleNormalize(exact), nq)
	}
	return strings.HasPrefix(oracleNormalize(exact), nq)
}

// qRef es el valor de una consulta de referencia.
type qRef struct {
	// local: Type/id, id o :Type con id (una referencia relativa a este servidor).
	local        bool
	typ, id, ver string
	typeMod      string
	// relative: la consulta es de la forma Type/id, la única de la que R5
	// §3.2.1.5.11 dice que casa también con las versiones.
	relative bool
	// literal: una URL absoluta, una URN o un canonical, con su versión y su
	// fragmento (plan 011b, D6).
	url, version, fragment string
}

// matchRef: R4 §3.1.1.4.12, R5 §3.2.1.5.11. Sin la opción Base, una
// referencia relativa y una absoluta no se pueden equiparar (plan 010, D8):
// donde la equivalencia sería posible, el oráculo no la juzga.
func matchRef(version string, e searchindex.Reference, q qRef) tri {
	isLocal := e.Kind == searchindex.KindRelative || e.Kind == searchindex.KindResource
	if q.local {
		if !isLocal || e.ID == "" {
			if e.Kind == searchindex.KindAbsolute && e.ID == q.id && (q.typ == "" || e.Type == q.typ) {
				return triUnknown // podría ser la misma, según la base del servidor
			}
			return triNo
		}
		if e.ID != q.id || (q.typ != "" && e.Type != q.typ) || (q.typeMod != "" && e.Type != q.typeMod) {
			return triNo
		}
		switch {
		case q.ver != "":
			return triOf(e.Version == q.ver)
		case e.Version == "":
			return triYes
		case version == "R5" && q.relative:
			return triYes // R5 §3.2.1.5.11
		}
		return triUnknown
	}
	if isLocal {
		if q.version == "" && e.ID != "" && strings.HasSuffix(q.url, "/"+e.Type+"/"+e.ID) {
			return triUnknown // la URL absoluta de un recurso de este servidor
		}
		return triNo
	}
	switch e.Kind {
	case searchindex.KindAbsolute, searchindex.KindURN, searchindex.KindCanonical:
		return triOf(e.URL == q.url && e.Version == q.version && e.Fragment == q.fragment)
	}
	return triNo
}

func fixedDecimal(s string) decimal.Decimal {
	d, err := decimal.NewFromString(s)
	if err != nil {
		panic(err)
	}
	return d
}

// matchNumber: el valor guardado es un punto (plan 010, D1 y ADR-011); eq es
// que caiga en el rango implícito de la consulta, [v − 5·10^(e−1), v +
// 5·10^(e−1)), con e la escala del texto (R4 §3.1.1.4.6); los prefijos de
// comparación usan el valor exacto.
func matchNumber(prefix string, pt decimal.Decimal, text string) bool {
	s := fixedDecimal(text)
	half := decimal.New(5, s.Exponent()-1)
	eq := pt.GreaterThanOrEqual(s.Sub(half)) && pt.LessThan(s.Add(half))
	switch prefix {
	case "", "eq":
		return eq
	case "ne":
		return !eq
	case "gt", "sa":
		return pt.GreaterThan(s)
	case "lt", "eb":
		return pt.LessThan(s)
	case "ge":
		return pt.GreaterThanOrEqual(s)
	case "le":
		return pt.LessThanOrEqual(s)
	}
	panic("prefix not handled: " + prefix)
}

// qQty es el valor de una consulta de cantidad: número, y sistema y código.
type qQty struct {
	number    string
	hasUnit   bool
	sys, code string
	hasSys    bool
}

// matchQuantity: solo las cantidades sin comparator ni Range; las demás las
// decide el plan (ADR-011) y el oráculo no las juzga.
func matchQuantity(prefix string, e oQty, q qQty) tri {
	if e.comp != "" || e.rng {
		return triUnknown
	}
	switch {
	case !q.hasUnit:
	case q.hasSys:
		if e.sys != q.sys || e.code != q.code {
			return triNo
		}
	case e.code != q.code && e.unit != q.code:
		return triNo
	}
	return triOf(matchNumber(prefix, e.v, q.number))
}

// Los extremos que un Period abierto no tiene: en el oráculo son fechas
// lejanas (la regla de la especificación es «menor que cualquier fecha»).
var (
	farPast   = time.Date(-4000, 1, 1, 0, 0, 0, 0, time.UTC)
	farFuture = time.Date(9000, 1, 1, 0, 0, 0, 0, time.UTC)
)

// matchDate: la aritmética de intervalos de R4 §3.1.1.4.5 (ADR-011), con S el
// valor de la consulta y T la entrada.
func matchDate(prefix string, e oDate, s searchindex.DateRange) bool {
	start, end := e.start, e.end
	if e.openStart {
		start = farPast
	}
	if e.openEnd {
		end = farFuture
	}
	eq := !start.Before(s.Start) && !end.After(s.End) && !e.openStart && !e.openEnd
	switch prefix {
	case "", "eq":
		return eq
	case "ne":
		return !eq
	case "gt":
		return end.After(s.End)
	case "lt":
		return start.Before(s.Start)
	case "ge":
		return end.After(s.End) || eq
	case "le":
		return start.Before(s.Start) || eq
	case "sa":
		return !start.Before(s.End)
	case "eb":
		return !end.After(s.Start)
	}
	panic("prefix not handled: " + prefix)
}

// qSem es el valor de una consulta con su significado, el que el oráculo le
// dio al escribirla.
type qSem struct {
	typ    string
	prefix string
	tok    qTok
	str    string
	uri    string
	ref    qRef
	date   searchindex.DateRange
	num    string // el texto del número
	qty    qQty
}

// matchVal aplica la regla por defecto del tipo (sin modificador) a un valor.
func matchVal(version string, e oVal, q qSem) tri {
	switch q.typ {
	case "token":
		if e.tok == nil {
			return triNo
		}
		return matchToken(*e.tok, q.tok)
	case "string":
		if e.str == nil {
			return triNo
		}
		return triOf(matchString("", *e.str, q.str))
	case "uri":
		if e.uri == nil {
			return triNo
		}
		return triOf(*e.uri == q.uri)
	case "reference":
		if e.ref == nil {
			return triNo
		}
		return matchRef(version, *e.ref, q.ref)
	case "date":
		if e.date == nil {
			return triNo
		}
		return triOf(matchDate(q.prefix, *e.date, q.date))
	case "number":
		if e.num == nil {
			return triNo
		}
		return triOf(matchNumber(q.prefix, *e.num, q.num))
	case "quantity":
		if e.qty == nil {
			return triNo
		}
		return matchQuantity(q.prefix, *e.qty, q.qty)
	}
	return triUnknown
}

// --- consultas generadas ------------------------------------------------------

type genQuery struct {
	typ, mod, form, prefix string
	params                 []query.Param
	exp                    tri
	codes                  []string
}

type queryGen struct {
	version string
	rng     *rand.Rand
	p       oParam
	defs    searchindex.Definitions
}

var comparisonPrefixes = []string{"eq", "ne", "gt", "lt", "ge", "le", "sa", "eb"}

// allowedPrefixes: "" (la igualdad implícita) y los prefijos que el parámetro
// declara en su comparator.
func (g *queryGen) allowedPrefixes() []string {
	out := []string{""}
	for _, p := range comparisonPrefixes {
		if slices.Contains(g.p.sp.Comparator, p) {
			out = append(out, p)
		}
	}
	return out
}

// pick elige hasta n elementos distintos, en un orden determinista.
func pickN[T any](g *queryGen, xs []T, n int) []T {
	idx := g.rng.Perm(len(xs))
	if len(idx) > n {
		idx = idx[:n]
	}
	out := make([]T, len(idx))
	for i, j := range idx {
		out[i] = xs[j]
	}
	return out
}

// escQ escapa un valor de consulta (R4 §3.1.1.7): «\», «,», «$» y «|».
func escQ(s string) string {
	return strings.NewReplacer(`\`, `\\`, `,`, `\,`, `$`, `\$`, `|`, `\|`).Replace(s)
}

func (g *queryGen) add(out *[]genQuery, mod, form, prefix, text string, exp tri) {
	*out = append(*out, genQuery{typ: g.p.sp.Type, mod: mod, form: form, prefix: prefix,
		params: []query.Param{{Key: g.p.sp.Code + mod, Value: text}}, exp: exp, codes: []string{g.p.sp.Code}})
}

// gen escribe las consultas de un parámetro.
func (g *queryGen) gen() []genQuery {
	var out []genQuery
	// :missing, para todos los tipos (R4 §3.1.1.4.14): casa si el parámetro no
	// tiene valor.
	if slices.Contains(missingTypes, g.p.sp.Type) {
		g.add(&out, ":missing", "true", "", "true", triOf(g.p.empty()))
		g.add(&out, ":missing", "false", "", "false", triOf(!g.p.empty()))
	}
	switch g.p.sp.Type {
	case "token":
		g.token(&out)
	case "string":
		g.str(&out)
	case "uri":
		g.uri(&out)
	case "reference":
		g.reference(&out)
	case "date":
		g.date(&out)
	case "number":
		g.number(&out)
	case "quantity":
		g.quantity(&out)
	case "composite":
		g.composite(&out)
	}
	return out
}

// missingTypes: los tipos con :missing (ADR-010: un composite no lo admite).
var missingTypes = []string{"token", "string", "uri", "reference", "date", "number", "quantity"}

// oracleTypes: los tipos de parámetro que recorre el oráculo.
var oracleTypes = []string{"token", "string", "uri", "reference", "date", "number", "quantity", "composite"}

func (g *queryGen) token(out *[]genQuery) {
	anyTok := func(q qTok) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return matchToken(*e.tok, q) })
	}
	for _, e := range pickN(g, g.p.vals, 3) {
		t := *e.tok
		if t.code != "" {
			q := qTok{code: t.code, hasCode: true}
			g.add(out, "", "code", "", escQ(t.code), anyTok(q))
			g.add(out, ":not", "code", "", escQ(t.code), anyTok(q).not())
			if t.str {
				// Un string no distingue mayúsculas: la variante en otra caja es
				// positiva (cuando la caja cambia) y la oráculo la certifica.
				if v := swapCase(t.code); v != t.code {
					g.add(out, "", "string-case-variant", "", escQ(v), anyTok(qTok{code: v, hasCode: true}))
				}
			}
			absent := qTok{code: t.code + "~x", hasCode: true}
			g.add(out, "", "code-absent", "", escQ(absent.code), anyTok(absent))
			if t.display != "" && t.display != t.code {
				// El texto del display no es un código (certificado salvo que
				// otro valor tenga ese código).
				d := qTok{code: t.display, hasCode: true}
				g.add(out, "", "display-as-code", "", escQ(t.display), anyTok(d))
			}
			if !t.prim {
				if t.sys != "" {
					sc := qTok{sys: t.sys, hasSys: true, code: t.code, hasCode: true}
					g.add(out, "", "system|code", "", escQ(t.sys)+"|"+escQ(t.code), anyTok(sc))
					g.add(out, ":not", "system|code", "", escQ(t.sys)+"|"+escQ(t.code), anyTok(sc).not())
					s := qTok{sys: t.sys, hasSys: true}
					g.add(out, "", "system|", "", escQ(t.sys)+"|", anyTok(s))
					o := qTok{sys: t.sys + "/other", hasSys: true, code: t.code, hasCode: true}
					g.add(out, "", "other-system|code", "", escQ(o.sys)+"|"+escQ(t.code), anyTok(o))
				} else {
					nc := qTok{sys: "", hasSys: true, code: t.code, hasCode: true}
					g.add(out, "", "|code", "", "|"+escQ(t.code), anyTok(nc))
				}
			}
		}
		// :text (R4 §3.1.1.4.10): el comienzo del texto.
		texts := []string{t.text, t.display}
		if g.version == "R5" {
			texts = append(texts, t.assigner)
		}
		for _, tx := range texts {
			if tx == "" {
				continue
			}
			prefix := string([]rune(tx)[:min(3, utf8.RuneCountInString(tx))])
			if oracleNormalize(prefix) == "" {
				continue
			}
			text := func(q string) tri {
				return anyOf(g.p.vals, func(e oVal) tri { return triOf(matchTokenText(g.version, *e.tok, q)) })
			}
			g.add(out, ":text", "text-prefix", "", escQ(prefix), text(prefix))
			g.add(out, ":text", "text-absent", "", escQ(prefix+"~zz"), text(prefix+"~zz"))
		}
	}
}

func (g *queryGen) str(out *[]genQuery) {
	anyStr := func(mod, q string) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return triOf(matchString(mod, *e.str, q)) })
	}
	for _, e := range pickN(g, g.p.vals, 3) {
		s := *e.str
		runes := []rune(s)
		if len(runes) == 0 {
			continue
		}
		n := 1 + g.rng.Intn(len(runes))
		prefix := string(runes[:n])
		if oracleNormalize(prefix) != "" {
			g.add(out, "", "prefix", "", escQ(prefix), anyStr("", prefix))
			g.add(out, "", "absent", "", escQ(s+"~zz"), anyStr("", s+"~zz"))
		}
		g.add(out, ":exact", "exact", "", escQ(s), anyStr("exact", s))
		if lower := strings.ToLower(s); lower != s {
			g.add(out, ":exact", "case-changed", "", escQ(lower), anyStr("exact", lower))
		}
		g.add(out, ":exact", "prefix", "", escQ(prefix), anyStr("exact", prefix))
		a := g.rng.Intn(len(runes))
		b := a + 1 + g.rng.Intn(len(runes)-a)
		if mid := string(runes[a:b]); oracleNormalize(mid) != "" {
			g.add(out, ":contains", "substring", "", escQ(mid), anyStr("contains", mid))
		}
		g.add(out, ":contains", "absent", "", escQ(s+"~zz"), anyStr("contains", s+"~zz"))
	}
}

func (g *queryGen) uri(out *[]genQuery) {
	anyURI := func(q string) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return triOf(*e.uri == q) })
	}
	for _, e := range pickN(g, g.p.vals, 2) {
		u := *e.uri
		if u == "" {
			continue
		}
		g.add(out, "", "exact", "", escQ(u), anyURI(u))
		g.add(out, "", "absent", "", escQ(u+"x"), anyURI(u+"x"))
		if sw := swapCase(u); sw != u {
			// R4 §3.1.1.4.9: la comparación de un uri es exacta, y distingue mayúsculas.
			g.add(out, "", "case-changed", "", escQ(sw), anyURI(sw))
		}
		if len(u) > 1 {
			g.add(out, "", "prefix-only", "", escQ(u[:len(u)-1]), anyURI(u[:len(u)-1]))
		}
	}
}

func swapCase(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		return r
	}, s)
}

func (g *queryGen) reference(out *[]genQuery) {
	anyRef := func(q qRef) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return matchRef(g.version, *e.ref, q) })
	}
	targets := g.p.sp.Targets
	for _, e := range pickN(g, g.p.vals, 3) {
		r := *e.ref
		switch {
		case (r.Kind == searchindex.KindRelative || r.Kind == searchindex.KindResource) && r.ID != "" && r.Type != "":
			q := qRef{local: true, typ: r.Type, id: r.ID, relative: true}
			g.add(out, "", "Type/id", "", r.Type+"/"+r.ID, anyRef(q))
			if r.Version != "" {
				v := qRef{local: true, typ: r.Type, id: r.ID, ver: r.Version, relative: true}
				g.add(out, "", "Type/id/_history/version", "", r.Type+"/"+r.ID+"/_history/"+r.Version, anyRef(v))
			}
			bare := qRef{local: true, id: r.ID}
			g.add(out, "", "id", "", r.ID, anyRef(bare))
			absent := qRef{local: true, typ: r.Type, id: "x" + r.ID, relative: true}
			g.add(out, "", "other-id", "", r.Type+"/x"+r.ID, anyRef(absent))
			other := "Observation"
			if r.Type == other {
				other = "Patient"
			}
			otherType := qRef{local: true, typ: other, id: r.ID, relative: true}
			g.add(out, "", "other-type", "", other+"/"+r.ID, anyRef(otherType))
			if slices.Contains(targets, r.Type) {
				tm := qRef{local: true, typeMod: r.Type, id: r.ID}
				g.add(out, ":"+r.Type, ":Type=id", "", r.ID, anyRef(tm))
			}
		case r.Kind == searchindex.KindAbsolute || r.Kind == searchindex.KindURN || r.Kind == searchindex.KindCanonical:
			q := qRef{url: r.URL, version: r.Version, fragment: r.Fragment}
			text := escQ(r.URL)
			if r.Kind == searchindex.KindCanonical && r.Version != "" {
				text += "|" + escQ(r.Version)
			}
			if r.Fragment != "" {
				text += "#" + r.Fragment
			}
			g.add(out, "", "url", "", text, anyRef(q))
			if r.URL == "" {
				// Un canonical que es solo un fragmento (`#x`): no tiene otra URL ni otra versión.
				break
			}
			if r.Kind == searchindex.KindCanonical && r.Version != "" {
				// Otra versión del mismo canonical (R4 §3.1.1.4.13: url|version).
				ov := qRef{url: r.URL, version: r.Version + "x", fragment: r.Fragment}
				ovText := escQ(r.URL) + "|" + escQ(ov.version)
				if r.Fragment != "" {
					ovText += "#" + r.Fragment
				}
				g.add(out, "", "other-version", "", ovText, anyRef(ov))
			}
			o := qRef{url: r.URL + "x", version: r.Version, fragment: r.Fragment}
			otext := escQ(r.URL + "x")
			if r.Kind == searchindex.KindCanonical && r.Version != "" {
				otext += "|" + escQ(r.Version)
			}
			if r.Fragment != "" {
				otext += "#" + r.Fragment
			}
			g.add(out, "", "other-url", "", otext, anyRef(o))
		}
		if r.IdentifierSystem != "" || r.IdentifierValue != "" {
			anyID := func(q qTok) tri {
				return anyOf(g.p.vals, func(e oVal) tri {
					if e.ref.IdentifierSystem == "" && e.ref.IdentifierValue == "" {
						return triNo
					}
					return matchToken(oTok{sys: e.ref.IdentifierSystem, code: e.ref.IdentifierValue}, q)
				})
			}
			if r.IdentifierValue != "" {
				q := qTok{code: r.IdentifierValue, hasCode: true}
				g.add(out, ":identifier", "value", "", escQ(r.IdentifierValue), anyID(q))
				if r.IdentifierSystem != "" {
					sq := qTok{sys: r.IdentifierSystem, hasSys: true, code: r.IdentifierValue, hasCode: true}
					g.add(out, ":identifier", "system|value", "", escQ(r.IdentifierSystem)+"|"+escQ(r.IdentifierValue), anyID(sq))
				}
				a := qTok{code: r.IdentifierValue + "x", hasCode: true}
				g.add(out, ":identifier", "value-absent", "", escQ(a.code), anyID(a))
			}
		}
		// :text sobre una referencia es de R5 (ADR-010; §3.2.1.5.12).
		if r.Display != "" && g.version == "R5" {
			prefix := string([]rune(r.Display)[:min(3, utf8.RuneCountInString(r.Display))])
			if oracleNormalize(prefix) != "" {
				disp := func(q string) tri {
					nq := oracleNormalize(q)
					return anyOf(g.p.vals, func(e oVal) tri {
						return triOf(e.ref.Display != "" && strings.HasPrefix(oracleNormalize(e.ref.Display), nq))
					})
				}
				g.add(out, ":text", "display-prefix", "", escQ(prefix), disp(prefix))
				g.add(out, ":text", "display-absent", "", escQ(prefix+"~zz"), disp(prefix+"~zz"))
			}
		}
	}
}

// dateText escribe el instante con la precisión que se pide (R4 §3.1.1.4.7:
// año, mes, día o segundo con zona).
func dateText(t time.Time, precision string) string {
	t = t.UTC()
	switch precision {
	case "year":
		return fmt.Sprintf("%04d", t.Year())
	case "month":
		return fmt.Sprintf("%04d-%02d", t.Year(), int(t.Month()))
	case "day":
		return fmt.Sprintf("%04d-%02d-%02d", t.Year(), int(t.Month()), t.Day())
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02dZ", t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second())
}

func (g *queryGen) date(out *[]genQuery) {
	prefixes := g.allowedPrefixes()
	anyDate := func(prefix string, s searchindex.DateRange) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return triOf(matchDate(prefix, *e.date, s)) })
	}
	for _, e := range pickN(g, g.p.vals, 2) {
		d := *e.date
		base := d.start
		if d.openStart {
			base = d.end
		}
		if base.Year() < 1000 || base.Year() > 8000 {
			continue
		}
		type variant struct {
			form string
			t    time.Time
		}
		vs := []variant{{"same", base}, {"day-before", base.AddDate(0, 0, -1)}, {"day-after", base.AddDate(0, 0, 1)}, {"years-later", base.AddDate(30, 0, 0)}}
		for i := 0; i < 6; i++ {
			v := vs[g.rng.Intn(len(vs))]
			precision := []string{"year", "month", "day", "second"}[g.rng.Intn(4)]
			prefix := prefixes[g.rng.Intn(len(prefixes))]
			text := dateText(v.t, precision)
			s, err := oracleDate(text)
			if err != nil {
				continue
			}
			g.add(out, "", precision+"/"+v.form, prefix, prefix+text, anyDate(prefix, s))
		}
	}
}

// decText escribe un decimal con su escala.
func decText(d decimal.Decimal) string {
	if e := d.Exponent(); e < 0 {
		return d.StringFixed(-e)
	}
	return d.String()
}

func (g *queryGen) number(out *[]genQuery) {
	prefixes := g.allowedPrefixes()
	anyNum := func(prefix, text string) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return triOf(matchNumber(prefix, *e.num, text)) })
	}
	for _, e := range pickN(g, g.p.vals, 2) {
		d := *e.num
		texts := map[string]string{"exact": decText(d), "plus-one-unit": decText(d.Add(decimal.New(1, d.Exponent())))}
		if d.Exponent() < 0 {
			// Una escala menos: el rango implícito de la consulta es más ancho que el valor.
			texts["rounded"] = decText(d.Round(-d.Exponent() - 1))
			texts["truncated"] = decText(d.Truncate(-d.Exponent() - 1))
		}
		forms := make([]string, 0, len(texts))
		for f := range texts {
			forms = append(forms, f)
		}
		sort.Strings(forms)
		for _, f := range forms {
			for i := 0; i < 2; i++ {
				prefix := prefixes[g.rng.Intn(len(prefixes))]
				g.add(out, "", f, prefix, prefix+texts[f], anyNum(prefix, texts[f]))
			}
		}
	}
}

func (g *queryGen) quantity(out *[]genQuery) {
	prefixes := g.allowedPrefixes()
	anyQty := func(prefix string, q qQty) tri {
		return anyOf(g.p.vals, func(e oVal) tri { return matchQuantity(prefix, *e.qty, q) })
	}
	var plain []oVal
	for _, e := range g.p.vals {
		if e.qty.comp == "" && !e.qty.rng {
			plain = append(plain, e)
		}
	}
	for _, e := range pickN(g, plain, 3) {
		q := *e.qty
		num := decText(q.v)
		nums := map[string]string{"": num, "-one-unit": decText(q.v.Add(decimal.New(1, q.v.Exponent())))}
		for suffix, text := range nums {
			prefix := prefixes[g.rng.Intn(len(prefixes))]
			g.add(out, "", "number"+suffix, prefix, prefix+text, anyQty(prefix, qQty{number: text}))
			if q.sys != "" && q.code != "" {
				u := qQty{number: text, hasUnit: true, hasSys: true, sys: q.sys, code: q.code}
				g.add(out, "", "number|system|code"+suffix, prefix, prefix+text+"|"+escQ(q.sys)+"|"+escQ(q.code), anyQty(prefix, u))
				if suffix == "" {
					o := qQty{number: text, hasUnit: true, hasSys: true, sys: q.sys + "/other", code: q.code}
					g.add(out, "", "other-system|code", "", text+"|"+escQ(o.sys)+"|"+escQ(q.code), anyQty("", o))
				}
			}
			if code := firstNonEmpty(q.code, q.unit); code != "" {
				u := qQty{number: text, hasUnit: true, code: code}
				g.add(out, "", "number||code"+suffix, prefix, prefix+text+"||"+escQ(code), anyQty(prefix, u))
				if suffix == "" {
					o := qQty{number: text, hasUnit: true, code: code + "x"}
					g.add(out, "", "number||other-code", "", text+"||"+escQ(code+"x"), anyQty("", o))
				}
			}
		}
	}
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// compSem escribe el valor de un componente con la regla por defecto de su
// tipo, o dice que no se puede escribir.
func (g *queryGen) compSem(typ string, v oVal) (text string, q qSem, ok bool) {
	q.typ = typ
	switch typ {
	case "token":
		if v.tok.code == "" {
			return "", q, false
		}
		if v.tok.sys != "" && !v.tok.prim {
			q.tok = qTok{sys: v.tok.sys, hasSys: true, code: v.tok.code, hasCode: true}
			return escQ(v.tok.sys) + "|" + escQ(v.tok.code), q, true
		}
		q.tok = qTok{code: v.tok.code, hasCode: true}
		return escQ(v.tok.code), q, true
	case "string":
		if oracleNormalize(*v.str) == "" {
			return "", q, false
		}
		q.str = *v.str
		return escQ(*v.str), q, true
	case "uri":
		if *v.uri == "" {
			return "", q, false
		}
		q.uri = *v.uri
		return escQ(*v.uri), q, true
	case "date":
		if v.date.openStart || v.date.openEnd || v.date.start.Year() < 1000 || v.date.start.Year() > 8000 {
			return "", q, false
		}
		text = dateText(v.date.start, "day")
		r, err := oracleDate(text)
		if err != nil {
			return "", q, false
		}
		q.date = r
		return text, q, true
	case "number":
		q.num = decText(*v.num)
		return q.num, q, true
	case "quantity":
		if v.qty.comp != "" || v.qty.rng {
			return "", q, false
		}
		q.num = decText(v.qty.v)
		q.qty = qQty{number: q.num}
		text = q.num
		if v.qty.sys != "" && v.qty.code != "" {
			q.qty.hasUnit, q.qty.hasSys, q.qty.sys, q.qty.code = true, true, v.qty.sys, v.qty.code
			text += "|" + escQ(v.qty.sys) + "|" + escQ(v.qty.code)
		}
		return text, q, true
	}
	return "", q, false
}

// compMatches: todos los componentes casan, en la misma entrada (R4
// §3.1.1.4.17).
func (g *queryGen) compMatches(qs []qSem) tri {
	return anyOf(g.p.comps, func(entry [][]oVal) tri {
		all := triYes
		for i, vals := range entry {
			all = all.and(anyOf(vals, func(v oVal) tri { return matchVal(g.version, v, qs[i]) }))
		}
		return all
	})
}

func (g *queryGen) composite(out *[]genQuery) {
	n := len(g.p.compTypes)
	for _, entry := range pickN(g, g.p.comps, 3) {
		texts := make([]string, n)
		qs := make([]qSem, n)
		ok := true
		for i := 0; i < n && ok; i++ {
			v := entry[i][g.rng.Intn(len(entry[i]))]
			texts[i], qs[i], ok = g.compSem(g.p.compTypes[i], v)
		}
		if !ok {
			continue
		}
		g.add(out, "", "all-components", "", strings.Join(texts, "$"), g.compMatches(qs))
		// Los componentes de entradas distintas (R4 §3.1.1.4.17: la misma
		// entrada): se toma un componente de otra entrada.
		if len(g.p.comps) > 1 && n > 1 {
			other := g.p.comps[g.rng.Intn(len(g.p.comps))]
			j := g.rng.Intn(n)
			v := other[j][g.rng.Intn(len(other[j]))]
			if t, q, ok := g.compSem(g.p.compTypes[j], v); ok {
				mixed := slices.Clone(texts)
				mq := slices.Clone(qs)
				mixed[j], mq[j] = t, q
				g.add(out, "", "mixed-entries", "", strings.Join(mixed, "$"), g.compMatches(mq))
			}
		}
	}
}

// --- la corrida -----------------------------------------------------------------

// oracleAllowlist son las divergencias conocidas, cada una con la sección de
// la especificación o el test que la documenta. Una divergencia que no figura
// aquí es un fallo del test.
var oracleAllowlist = []struct {
	version, typ, form, reason string
}{}

func allowlisted(version string, q genQuery) string {
	for _, a := range oracleAllowlist {
		if (a.version == "" || a.version == version) && (a.typ == "" || a.typ == q.typ) && (a.form == "" || a.form == q.form) {
			return a.reason
		}
	}
	return ""
}

// oracleCoverage cuenta lo que el oráculo comprobó.
type oracleCoverage struct {
	pairs, skipped int
	skipReasons    map[string]int
	byType         map[string]*typeCount
	forms          map[string]int // tipo|modificador|forma|prefijo
	allowed        map[string]int
}

type typeCount struct{ yes, no, unknown, indeterminate, mismatch int }

func newOracleCoverage() *oracleCoverage {
	return &oracleCoverage{skipReasons: map[string]int{}, byType: map[string]*typeCount{}, forms: map[string]int{}, allowed: map[string]int{}}
}

func (c *oracleCoverage) count(typ string) *typeCount {
	if c.byType[typ] == nil {
		c.byType[typ] = &typeCount{}
	}
	return c.byType[typ]
}

func (c *oracleCoverage) merge(o *oracleCoverage) {
	c.pairs += o.pairs
	c.skipped += o.skipped
	for k, v := range o.skipReasons {
		c.skipReasons[k] += v
	}
	for k, v := range o.forms {
		c.forms[k] += v
	}
	for k, v := range o.allowed {
		c.allowed[k] += v
	}
	for k, v := range o.byType {
		t := c.count(k)
		t.yes += v.yes
		t.no += v.no
		t.unknown += v.unknown
		t.indeterminate += v.indeterminate
		t.mismatch += v.mismatch
	}
}

type oracleChecker struct {
	t       *testing.T
	v       version
	defs    searchindex.Definitions
	x       *searchindex.Extractor
	cov     *oracleCoverage
	fails   int
	context string
}

func (c *oracleChecker) incomplete(res searchindex.Result, codes []string) bool {
	for _, w := range res.Warnings {
		if slices.Contains(codes, w.Param) && w.Kind != searchindex.WarningNoValue && w.Kind != searchindex.WarningNote {
			return true
		}
	}
	return false
}

func (c *oracleChecker) fail(format string, args ...any) {
	c.fails++
	if c.fails <= 40 {
		c.t.Errorf(c.context+": "+format, args...)
	}
}

func (c *oracleChecker) check(res searchindex.Result, rt string, q genQuery) {
	tc := c.cov.count(q.typ)
	pq, err := query.Parse(c.defs, c.x.Unsupported(), rt, q.params, query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)))
	if err != nil {
		tc.mismatch++
		c.fail("%s %v does not parse: %v", rt, q.params, err)
		return
	}
	got, err := query.Match(res, pq)
	if errors.Is(err, query.ErrIndeterminate) {
		if !c.incomplete(res, q.codes) {
			tc.mismatch++
			c.fail("%s %v is indeterminate and no parameter has an incomplete warning: %v", rt, q.params, err)
			return
		}
		tc.indeterminate++
		return
	}
	if err != nil {
		tc.mismatch++
		c.fail("%s %v: %v", rt, q.params, err)
		return
	}
	if q.exp == triUnknown {
		tc.unknown++
		return
	}
	if got != (q.exp == triYes) {
		if reason := allowlisted(c.v.name, q); reason != "" {
			c.cov.allowed[q.typ+"|"+q.form+": "+reason]++
			return
		}
		tc.mismatch++
		c.fail("%s %v: Match = %v, the oracle says %v", rt, q.params, got, q.exp == triYes)
		return
	}
	if q.exp == triYes {
		tc.yes++
	} else {
		tc.no++
	}
	c.cov.forms[q.typ+"|"+q.mod+"|"+q.form+"|"+q.prefix]++
}

func seedOf(parts ...string) int64 {
	h := fnv.New64a()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return int64(h.Sum64() >> 1)
}

// runResource genera y comprueba las consultas de un recurso.
func runResource(c *oracleChecker, rd *oracleReader, in oracleInput) {
	res, err := c.x.Extract(in.rt, in.raw, nil)
	if err != nil {
		c.fail("%s: %v", in.name, err)
		return
	}
	doc, err := fhirpath.NewDocument(in.raw)
	if err != nil {
		c.fail("%s: %v", in.name, err)
		return
	}
	or := &oracleResource{in: in, doc: doc}
	c.context = in.name
	var all []genQuery
	for _, sp := range c.defs.SearchParameters(in.rt) {
		if sp.Expression == "" || !slices.Contains(oracleTypes, sp.Type) {
			continue
		}
		warns := filter(res.Warnings, func(w searchindex.Warning) bool { return w.Param == sp.Code })
		p, skip := rd.read(or, sp, warns)
		c.cov.pairs++
		if skip != "" {
			c.cov.skipped++
			c.cov.skipReasons[sp.Type+": "+skip]++
			continue
		}
		g := &queryGen{version: c.v.name, p: p, defs: c.defs, rng: rand.New(rand.NewSource(seedOf(c.v.name, in.rt, in.name, sp.Code)))}
		qs := g.gen()
		all = append(all, qs...)
		// El OR de dos valores del mismo parámetro y modificador.
		var singles []genQuery
		for _, q := range qs {
			if q.mod == "" && len(q.params) == 1 && q.form != "true" && q.form != "false" {
				singles = append(singles, q)
			}
		}
		if len(singles) >= 2 {
			a, b := singles[0], singles[len(singles)-1]
			all = append(all, genQuery{typ: a.typ, form: "or:" + a.form + "," + b.form, exp: a.exp.or(b.exp), codes: a.codes,
				params: []query.Param{{Key: a.params[0].Key, Value: a.params[0].Value + "," + b.params[0].Value}}})
		}
	}
	rng := rand.New(rand.NewSource(seedOf(c.v.name, in.rt, in.name, "and")))
	for _, q := range all {
		c.check(res, in.rt, q)
	}
	// El AND de dos parámetros distintos.
	for i := 0; i < 3 && len(all) > 1; i++ {
		a, b := all[rng.Intn(len(all))], all[rng.Intn(len(all))]
		if a.codes[0] == b.codes[0] {
			continue
		}
		c.check(res, in.rt, genQuery{typ: "and", form: a.typ + "+" + b.typ, exp: a.exp.and(b.exp),
			params: append(slices.Clone(a.params), b.params...), codes: append(slices.Clone(a.codes), b.codes...)})
	}
}

// matchOracleResources son las poblaciones que recorre el oráculo.
func matchOracleSources(t *testing.T, dir string, v version) []struct {
	name string
	load func() []oracleInput
} {
	return []struct {
		name string
		load func() []oracleInput
	}{
		{"examples", func() []oracleInput {
			var out []oracleInput
			for _, ex := range readExamples(t, dir+"/"+examplePackages[v.name]) {
				ex := ex
				out = append(out, oracleInput{name: ex.name, rt: ex.resourceType, raw: ex.raw, leaves: func() leaves {
					lv, err := jsonLeaves(ex.raw)
					if err != nil {
						t.Fatal(err)
					}
					lv.sampledCodes = v.name == "R5" // «decimal values or codes» (R5, SampledData.data)
					return lv
				}})
			}
			return out
		}},
		{"generated", func() []oracleInput {
			var out []oracleInput
			for _, gi := range generatedInstances(t, dir, v) {
				gi := gi
				out = append(out, oracleInput{name: gi.Name, rt: gi.resourceType, raw: gi.JSON(), leaves: func() leaves {
					lv := newLeaves(gi.Nodes)
					lv.sampledCodes = v.name == "R5"
					lv.typeOf = gi.typeOf
					return lv
				}})
			}
			return out
		}},
	}
}

// memoDefs guarda los SearchParameter de cada tipo de recurso: la lectura
// devuelve copias, y Parse la pide en cada consulta.
type memoDefs struct {
	searchindex.Definitions
	byType map[string][]searchindex.SearchParameter
}

func (d *memoDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	if sps, ok := d.byType[rt]; ok {
		return sps
	}
	sps := d.Definitions.SearchParameters(rt)
	d.byType[rt] = sps
	return sps
}

// Los proveedores opcionales de Definitions (tipos canónicos, tipos de recurso y
// jerarquías) pasan por el envoltorio: sin ellos `url|versión`, `_include=*` y
// `:below` no ven lo que los datos embebidos publican.
func (d *memoDefs) CanonicalResourceTypes() []string {
	return d.Definitions.(searchindex.CanonicalTypesProvider).CanonicalResourceTypes()
}

func (d *memoDefs) ResourceTypes() []string {
	return d.Definitions.(searchindex.ResourceTypesProvider).ResourceTypes()
}

func (d *memoDefs) Hierarchies(rt string) []searchindex.Hierarchy {
	return d.Definitions.(searchindex.HierarchyProvider).Hierarchies(rt)
}

func (d *memoDefs) HierarchiesRead() bool {
	return d.Definitions.(searchindex.HierarchyProvider).HierarchiesRead()
}

func TestMatchOracle(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			set, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			defs := &memoDefs{Definitions: set, byType: map[string][]searchindex.SearchParameter{}}
			x := newExtractor(t, v)
			cache := fhirpath.NewExpressionCache(4096)
			rd := &oracleReader{v: v, defs: defs, cache: cache,
				run: oracleRun{defs: defs, v: v, res: testResolver{isResource: v.model.IsResource}, cache: cache, skipLeafControls: true}}
			total := newOracleCoverage()
			for _, src := range matchOracleSources(t, dir, v) {
				cov := newOracleCoverage()
				inputs := src.load()
				c := &oracleChecker{t: t, v: v, defs: defs, x: x, cov: cov}
				start := time.Now()
				for _, in := range inputs {
					runResource(c, rd, in)
				}
				t.Logf("%s %s: %d resources, %d parameter pairs (%d unreadable by the oracle), %s", v.name, src.name, len(inputs), cov.pairs, cov.skipped, time.Since(start).Round(time.Millisecond))
				total.merge(cov)
				inputs = nil
				runtime.GC()
			}
			reportOracleCoverage(t, v.name, total)
			// El piso: cientos de casos por tipo y versión, con positivos y
			// negativos certificados (plan 010, criterio 3).
			for _, typ := range oracleTypes {
				tc := total.count(typ)
				if tc.yes < 100 || tc.no < 100 {
					t.Errorf("%s %s: %d certified positives and %d certified negatives; the oracle needs at least 100 of each", v.name, typ, tc.yes, tc.no)
				}
			}
		})
	}
}

// reportOracleCoverage informa la cobertura por tipo, modificador, forma del
// valor y prefijo.
func reportOracleCoverage(t *testing.T, version string, c *oracleCoverage) {
	t.Helper()
	typs := make([]string, 0, len(c.byType))
	for k := range c.byType {
		typs = append(typs, k)
	}
	sort.Strings(typs)
	var b strings.Builder
	fmt.Fprintf(&b, "%s coverage (certified positives, certified negatives, not judged by the oracle, indeterminate, mismatches):\n", version)
	for _, k := range typs {
		tc := c.byType[k]
		fmt.Fprintf(&b, "  %-10s %6d %6d %6d %6d %6d\n", k, tc.yes, tc.no, tc.unknown, tc.indeterminate, tc.mismatch)
	}
	mods := map[string]int{}
	prefixes := map[string]int{}
	forms := map[string]int{}
	for k, n := range c.forms {
		p := strings.Split(k, "|")
		mods[p[0]+" "+p[1]] += n
		forms[p[0]+" "+p[2]] += n
		if p[3] != "" {
			prefixes[p[0]+" "+p[3]] += n
		}
	}
	for _, m := range []struct {
		title string
		m     map[string]int
	}{{"modifiers", mods}, {"value forms", forms}, {"prefixes", prefixes}} {
		keys := make([]string, 0, len(m.m))
		for k := range m.m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, " %s:", m.title)
		for _, k := range keys {
			fmt.Fprintf(&b, " [%s]=%d", k, m.m[k])
		}
		b.WriteString("\n")
	}
	if len(c.allowed) > 0 {
		fmt.Fprintf(&b, " allowlisted divergences: %v\n", c.allowed)
	}
	reasons := make([]string, 0, len(c.skipReasons))
	for k := range c.skipReasons {
		reasons = append(reasons, k)
	}
	sort.Strings(reasons)
	fmt.Fprintf(&b, " pairs the oracle could not read:")
	for _, k := range reasons {
		fmt.Fprintf(&b, " [%s]=%d", k, c.skipReasons[k])
	}
	t.Log(b.String())
}
