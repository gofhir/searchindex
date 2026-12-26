package searchindex_test

// Oráculo de _sort independiente del índice (plan 011b, §4, fase B).
//
// El esperado nunca sale de Extract ni de SortKeys: el oráculo lee el JSON del
// recurso con los oráculos de fuente del repo (oracleReader, como
// match_oracle_test.go y chain_oracle_test.go), calcula con la regla de la
// especificación (R4 §3.1.1.5.1, R5 §3.2.1.7.1; plan 011b, D4) la clave de
// cada recurso y ordena la población. Después compara con el orden de
// query.CompareSorted sobre query.SortKeys(Extract(...)):
//
//   - un parámetro (token, string, uri, reference, date, number, quantity), en
//     las dos direcciones, y con :text en R5 donde la versión lo admite;
//   - claves en orden de prioridad (parejas escogidas al azar con semilla, y
//     siempre `_id,-_lastUpdated`, que tiene empates);
//   - la ausencia al final en las dos direcciones, el mínimo en ascendente y el
//     máximo en descendente, y el desempate por identidad;
//   - metamórficos: la población en otro orden da el mismo orden, e invertir las
//     direcciones invierte el orden de lo presente en las claves escalares de un
//     valor y distintas (con [1,100] y 2, o 2024 y 2024-06, el primero gana en las
//     dos direcciones: esos casos no entran; plan §4, hallazgo 7).
//
// Los recursos que tienen una advertencia incomplete en el parámetro no entran en
// su grupo (se ordenan con lo que hay y dan un Note: lo cubre el test a mano).
// Necesita los packages (make check-packages); sin SEARCHINDEX_PACKAGES se omite.

import (
	"cmp"
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// sortTypes son los tipos de parámetro que ordena el oráculo.
var sortTypes = []string{"token", "string", "uri", "reference", "date", "number", "quantity"}

// sCol es una columna esperada: texto, decimal o instante, con ±∞ como valor propio.
type sCol struct {
	kind byte // 's', 'n', 't'
	s    string
	d    decimal.Decimal
	t    time.Time
	inf  int
}

func cmpCol(a, b sCol) int {
	if a.inf != b.inf {
		return cmp.Compare(a.inf, b.inf)
	}
	if a.inf != 0 {
		return 0
	}
	switch a.kind {
	case 's':
		return strings.Compare(a.s, b.s)
	case 'n':
		return a.d.Cmp(b.d)
	}
	return a.t.Compare(b.t)
}

func cmpCols(a, b []sCol) int {
	for i := range a {
		if c := cmpCol(a[i], b[i]); c != 0 {
			return c
		}
	}
	return 0
}

// sExp es la clave esperada de un recurso para una dirección.
type sExp struct {
	missing bool
	cols    []sCol
}

// sortItem es un recurso en un grupo (tipo, parámetro, :text).
type sortItem struct {
	name  string
	nvals int
	exp   [2]sExp      // [0] ascendente, [1] descendente
	act   [2]query.Key // lo que publica SortKeys, ascendente y descendente
	// scalar: la clave de un solo valor de forma que invertir la dirección invierte el orden.
	scalar    bool
	scalarKey []sCol
}

type sortGroup struct {
	rt, code string
	typ      string
	text     bool
	items    []*sortItem
}

func (g *sortGroup) label() string {
	s := g.rt + "." + g.code
	if g.text {
		s += ":text"
	}
	return s
}

// expectedCandidates: los candidatos de cada valor, leídos de la fuente con la regla de la
// especificación. desc elige el extremo del intervalo (End en descendente).
func expectedCandidates(sp searchindex.SearchParameter, p oParam, text, desc bool) [][]sCol {
	st := func(s string) sCol { return sCol{kind: 's', s: s} }
	var out [][]sCol
	for _, v := range p.vals {
		switch sp.Type {
		case "token":
			if v.tok == nil {
				continue
			}
			if text {
				// R5 §3.2.1.7.1: «the text or display portions of the element values».
				t := v.tok.display
				if t == "" {
					t = v.tok.text
				}
				if t != "" {
					out = append(out, []sCol{st(searchindex.NormalizeString(t))})
				}
			} else if v.tok.sys != "" || v.tok.code != "" {
				out = append(out, []sCol{st(v.tok.sys), st(v.tok.code)})
			}
		case "string":
			if v.str != nil {
				out = append(out, []sCol{st(searchindex.NormalizeString(*v.str))})
			}
		case "uri":
			if v.uri != nil {
				out = append(out, []sCol{st(*v.uri)})
			}
		case "reference":
			if v.ref == nil {
				continue
			}
			r := *v.ref
			switch {
			case text:
				if r.Display != "" {
					out = append(out, []sCol{st(searchindex.NormalizeString(r.Display))})
				}
			case r.Kind == searchindex.KindDisplay || r.Kind == searchindex.KindLogical:
			case r.Kind == searchindex.KindCanonical:
				// El texto de un canonical es el que se escribió: `url[|versión][#fragmento]`
				// (references.html, «Canonical Reference and Fragments»), sin importar si
				// el fragmento está en su campo o dentro de URL o de Version.
				text := r.URL
				if r.Version != "" {
					text += "|" + r.Version
				}
				if r.Fragment != "" {
					text += "#" + r.Fragment
				}
				if text != "" {
					out = append(out, []sCol{st(text)})
				}
			case r.Type != "" && r.ID != "":
				out = append(out, []sCol{st(r.Type + "/" + r.ID)})
			case r.URL != "":
				out = append(out, []sCol{st(r.URL)})
			}
		case "number":
			if v.num != nil {
				out = append(out, []sCol{{kind: 'n', d: *v.num}})
			}
		case "date":
			if v.date == nil {
				continue
			}
			d := v.date
			switch {
			case desc && d.openEnd:
				out = append(out, []sCol{{kind: 't', inf: 1}})
			case desc:
				out = append(out, []sCol{{kind: 't', t: d.end}})
			case d.openStart:
				out = append(out, []sCol{{kind: 't', inf: -1}})
			default:
				out = append(out, []sCol{{kind: 't', t: d.start}})
			}
		case "quantity":
			if v.qty != nil {
				out = append(out, quantityCandidate(*v.qty, desc))
			}
		}
	}
	return out
}

// quantityCandidate: (unidad, valor); un Range, por su mínimo o su máximo, y un extremo
// que falta es ∓∞ con la unidad del otro (el extractor de los tests no tiene forma
// canónica: la unidad es el código o, sin él, la unidad).
func quantityCandidate(q oQty, desc bool) []sCol {
	unit := func(q oQty) string {
		if q.code != "" {
			return q.code
		}
		return q.unit
	}
	if !q.rng {
		return []sCol{{kind: 's', s: unit(q)}, {kind: 'n', d: q.v}}
	}
	bound, other, inf := q.low, q.high, -1
	if desc {
		bound, other, inf = q.high, q.low, 1
	}
	if bound != nil {
		return []sCol{{kind: 's', s: unit(*bound)}, {kind: 'n', d: bound.v}}
	}
	u := ""
	if other != nil {
		u = unit(*other)
	}
	return []sCol{{kind: 's', s: u}, {kind: 'n', inf: inf}}
}

// pickExpected: el mínimo de los candidatos en ascendente y el máximo en descendente.
func pickExpected(cands [][]sCol, desc bool) sExp {
	if len(cands) == 0 {
		return sExp{missing: true}
	}
	sorted := slices.Clone(cands)
	slices.SortFunc(sorted, cmpCols)
	if desc {
		return sExp{cols: sorted[len(sorted)-1]}
	}
	return sExp{cols: sorted[0]}
}

// cmpExp compara dos claves esperadas en la dirección dada: la ausencia siempre al final.
func cmpExp(a, b sExp, desc bool) int {
	switch {
	case a.missing && b.missing:
		return 0
	case a.missing:
		return 1
	case b.missing:
		return -1
	}
	c := cmpCols(a.cols, b.cols)
	if desc {
		c = -c
	}
	return c
}

// scalarOf: la clave de un solo valor, si invertir la dirección invierte el orden. Un
// intervalo de fecha solo si no tiene un extremo abierto; la comparación de anchos la hace
// el que arma el grupo. Un Range de cantidad no es escalar.
func scalarOf(sp searchindex.SearchParameter, p oParam, cands [][]sCol) ([]sCol, bool) {
	if len(p.vals) != 1 || len(cands) != 1 {
		return nil, false
	}
	v := p.vals[0]
	switch sp.Type {
	case "quantity":
		if v.qty.rng {
			return nil, false
		}
	case "date":
		if v.date.openStart || v.date.openEnd {
			return nil, false
		}
	}
	return cands[0], true
}

type sortOracleStats struct {
	resources, pairs, skipped, incomplete, parseSkips int
	groups, meaningful                                map[string]int // por tipo de parámetro
	orders, multi, inverted, permuted                 int
	scalar                                            map[string]int
}

func newSortStats() *sortOracleStats {
	return &sortOracleStats{groups: map[string]int{}, meaningful: map[string]int{}, scalar: map[string]int{}}
}

func (s *sortOracleStats) merge(o *sortOracleStats) {
	s.resources += o.resources
	s.pairs += o.pairs
	s.skipped += o.skipped
	s.incomplete += o.incomplete
	s.parseSkips += o.parseSkips
	s.orders += o.orders
	s.multi += o.multi
	s.inverted += o.inverted
	s.permuted += o.permuted
	for k, v := range o.groups {
		s.groups[k] += v
	}
	for k, v := range o.meaningful {
		s.meaningful[k] += v
	}
	for k, v := range o.scalar {
		s.scalar[k] += v
	}
}

// sortChecker agrupa la población de una fuente y la comprueba.
type sortChecker struct {
	t      *testing.T
	v      version
	defs   searchindex.Definitions
	x      *searchindex.Extractor
	rd     *oracleReader
	groups map[string]*sortGroup
	order  []string
	byType map[string][]string // tipo de recurso → claves de grupo
	qs     map[string]query.Query
	st     *sortOracleStats
	fails  int
}

func (c *sortChecker) fail(format string, args ...any) {
	c.fails++
	if c.fails <= 30 {
		c.t.Errorf(format, args...)
	}
}

// sortQuery lee `_sort=[-]code[:text]` una vez por combinación.
func (c *sortChecker) sortQuery(rt, code string, text, desc bool) (query.Query, bool) {
	key := fmt.Sprintf("%s|%s|%v|%v", rt, code, text, desc)
	if q, ok := c.qs[key]; ok {
		return q, q.Sort != nil
	}
	v := code
	if desc {
		v = "-" + v
	}
	if text {
		v += ":text"
	}
	q, err := query.Parse(c.defs, c.x.Unsupported(), rt, []query.Param{{Key: "_sort", Value: v}})
	if err != nil || len(q.Sort) != 1 {
		q = query.Query{}
	}
	c.qs[key] = q
	return q, q.Sort != nil
}

func (c *sortChecker) addResource(in oracleInput) {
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
	c.st.resources++
	for _, sp := range c.defs.SearchParameters(in.rt) {
		if sp.Expression == "" || !slices.Contains(sortTypes, sp.Type) {
			continue
		}
		c.st.pairs++
		warns := filter(res.Warnings, func(w searchindex.Warning) bool { return w.Param == sp.Code })
		if slices.ContainsFunc(warns, func(w searchindex.Warning) bool { return w.Kind == searchindex.WarningIncomplete }) {
			c.st.incomplete++
			continue
		}
		p, skip := c.rd.read(or, sp, warns)
		if skip != "" {
			c.st.skipped++
			continue
		}
		texts := []bool{false}
		if c.v.name == "R5" && (sp.Type == "token" || sp.Type == "reference") {
			texts = append(texts, true)
		}
		for _, text := range texts {
			qa, okA := c.sortQuery(in.rt, sp.Code, text, false)
			qd, okD := c.sortQuery(in.rt, sp.Code, text, true)
			if !okA || !okD {
				c.st.parseSkips++
				continue
			}
			it := &sortItem{name: in.name, nvals: len(p.vals)}
			ca, cd := expectedCandidates(sp, p, text, false), expectedCandidates(sp, p, text, true)
			it.exp = [2]sExp{pickExpected(ca, false), pickExpected(cd, true)}
			it.act = [2]query.Key{qa.SortKeys(res)[0], qd.SortKeys(res)[0]}
			if !text {
				if k, ok := scalarOf(sp, p, ca); ok {
					it.scalar, it.scalarKey = true, k
					if sp.Type == "date" {
						// El ancho decide: con anchos distintos, Start y End no invierten el orden.
						d := p.vals[0].date
						it.scalarKey = append(slices.Clone(k), sCol{kind: 'n', d: decimal.NewFromInt(int64(d.end.Sub(d.start) / time.Second))})
					}
				}
			}
			key := fmt.Sprintf("%s|%s|%v", in.rt, sp.Code, text)
			g := c.groups[key]
			if g == nil {
				g = &sortGroup{rt: in.rt, code: sp.Code, typ: sp.Type, text: text}
				c.groups[key] = g
				c.order = append(c.order, key)
				c.byType[in.rt] = append(c.byType[in.rt], key)
			}
			g.items = append(g.items, it)
		}
	}
}

// actualOrder ordena los nombres con query.CompareSorted sobre las claves publicadas.
func actualOrder(rt string, items []*sortItem, keys func(*sortItem) []query.Key) []string {
	ss := make([]query.Sorted, len(items))
	for i, it := range items {
		ss[i] = query.Sorted{Type: rt, ID: it.name, Keys: keys(it)}
	}
	slices.SortFunc(ss, query.CompareSorted)
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s.ID
	}
	return out
}

// expectedOrder ordena los nombres con el comparador del oráculo: cada clave con su dirección,
// y la identidad al final.
func expectedOrder(items []*sortItem, keys func(*sortItem) []sExp, desc []bool) []string {
	type pair struct {
		name string
		k    []sExp
	}
	ps := make([]pair, len(items))
	for i, it := range items {
		ps[i] = pair{it.name, keys(it)}
	}
	slices.SortFunc(ps, func(a, b pair) int {
		for i := range a.k {
			if c := cmpExp(a.k[i], b.k[i], desc[i]); c != 0 {
				return c
			}
		}
		return strings.Compare(a.name, b.name)
	})
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.name
	}
	return out
}

func sameOrder(a, b []string) (int, bool) {
	if len(a) != len(b) {
		return -1, false
	}
	for i := range a {
		if a[i] != b[i] {
			return i, false
		}
	}
	return 0, true
}

func idx(d bool) int {
	if d {
		return 1
	}
	return 0
}

// checkGroup: los dos órdenes de un parámetro y los metamórficos.
func (c *sortChecker) checkGroup(g *sortGroup, rng *rand.Rand) {
	present := 0
	for _, it := range g.items {
		if !it.exp[0].missing {
			present++
		}
	}
	c.st.groups[g.typ]++
	if present >= 2 {
		c.st.meaningful[g.typ]++
	}
	for _, desc := range []bool{false, true} {
		d := idx(desc)
		want := expectedOrder(g.items, func(it *sortItem) []sExp { return []sExp{it.exp[d]} }, []bool{desc})
		got := actualOrder(g.rt, g.items, func(it *sortItem) []query.Key { return []query.Key{it.act[d]} })
		c.st.orders++
		if i, ok := sameOrder(want, got); !ok {
			c.fail("%s desc=%v: position %d: the oracle expects %q and CompareSorted gives %q", g.label(), desc, i, sortAt(want, i), sortAt(got, i))
			continue
		}
		// Metamórfico: la población en otro orden da el mismo orden.
		shuffled := slices.Clone(g.items)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		c.st.permuted++
		if i, ok := sameOrder(got, actualOrder(g.rt, shuffled, func(it *sortItem) []query.Key { return []query.Key{it.act[d]} })); !ok {
			c.fail("%s desc=%v: another input order gives another order (position %d)", g.label(), desc, i)
		}
	}
	// Metamórfico: invertir las direcciones invierte lo presente en las claves escalares
	// de un valor y distintas; la ausencia sigue al final.
	var scal []*sortItem
	seen := map[string]int{}
	for _, it := range g.items {
		if it.scalar {
			seen[colsString(it.scalarKey)]++
		}
	}
	for _, it := range g.items {
		if it.scalar && seen[colsString(it.scalarKey)] == 1 {
			scal = append(scal, it)
		}
	}
	if g.typ == "date" {
		// Solo los de un mismo ancho: el último elemento de la clave es el ancho.
		width := map[string]int{}
		for _, it := range scal {
			width[colsString(it.scalarKey[len(it.scalarKey)-1:])]++
		}
		best, n := "", 0
		for w, k := range width {
			if k > n {
				best, n = w, k
			}
		}
		scal = slices.DeleteFunc(scal, func(it *sortItem) bool { return colsString(it.scalarKey[len(it.scalarKey)-1:]) != best })
	}
	if len(scal) >= 2 {
		asc := actualOrder(g.rt, scal, func(it *sortItem) []query.Key { return []query.Key{it.act[0]} })
		desc := actualOrder(g.rt, scal, func(it *sortItem) []query.Key { return []query.Key{it.act[1]} })
		slices.Reverse(desc)
		c.st.inverted++
		c.st.scalar[g.typ]++
		if i, ok := sameOrder(asc, desc); !ok {
			c.fail("%s: reversing the direction does not reverse the order of the scalar keys (position %d)", g.label(), i)
		}
	}
}

func sortAt(xs []string, i int) string {
	if i < 0 || i >= len(xs) {
		return "<none>"
	}
	return xs[i]
}

// checkPairs: dos claves en orden de prioridad por tipo de recurso, con direcciones al azar.
// El tipo de recurso trae los grupos de sus parámetros; los de una pareja se ordenan sobre
// los recursos que están en los dos.
func (c *sortChecker) checkPairs(rng *rand.Rand) {
	rts := make([]string, 0, len(c.byType))
	for rt := range c.byType {
		rts = append(rts, rt)
	}
	sort.Strings(rts)
	for _, rt := range rts {
		keys := slices.Clone(c.byType[rt])
		sort.Strings(keys)
		var pairs [][2]string
		// `_id,-_lastUpdated`: tiene empates (ids repetidos en la población).
		idKey, luKey := rt+"|_id|false", rt+"|_lastUpdated|false"
		if c.groups[idKey] != nil && c.groups[luKey] != nil {
			pairs = append(pairs, [2]string{idKey, luKey})
		}
		for i := 0; i < 8 && len(keys) >= 2; i++ {
			a, b := keys[rng.Intn(len(keys))], keys[rng.Intn(len(keys))]
			if a != b {
				pairs = append(pairs, [2]string{a, b})
			}
		}
		for pi, pr := range pairs {
			ga, gb := c.groups[pr[0]], c.groups[pr[1]]
			da, db := rng.Intn(2) == 1, rng.Intn(2) == 1
			if pi == 0 && pr[0] == idKey {
				da, db = false, true
			}
			// Los recursos que están en los dos grupos.
			inB := map[string]*sortItem{}
			for _, it := range gb.items {
				inB[it.name] = it
			}
			type both struct{ a, b *sortItem }
			var items []*sortItem
			link := map[string]both{}
			for _, ia := range ga.items {
				if ib, ok := inB[ia.name]; ok {
					link[ia.name] = both{ia, ib}
					items = append(items, ia)
				}
			}
			if len(items) < 2 {
				continue
			}
			want := expectedOrder(items, func(it *sortItem) []sExp {
				l := link[it.name]
				return []sExp{l.a.exp[idx(da)], l.b.exp[idx(db)]}
			}, []bool{da, db})
			got := actualOrder(rt, items, func(it *sortItem) []query.Key {
				l := link[it.name]
				return []query.Key{l.a.act[idx(da)], l.b.act[idx(db)]}
			})
			c.st.multi++
			if i, ok := sameOrder(want, got); !ok {
				c.fail("%s %v,%v (%v,%v): position %d: the oracle expects %q and CompareSorted gives %q", rt, ga.label(), gb.label(), da, db, i, sortAt(want, i), sortAt(got, i))
			}
		}
	}
}

func TestSortOracle(t *testing.T) {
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
			total := newSortStats()
			for _, src := range matchOracleSources(t, dir, v) {
				start := time.Now()
				c := &sortChecker{t: t, v: v, defs: defs, x: x, rd: rd, groups: map[string]*sortGroup{}, byType: map[string][]string{},
					qs: map[string]query.Query{}, st: newSortStats()}
				inputs := src.load()
				for _, in := range inputs {
					c.addResource(in)
				}
				inputs = nil
				runtime.GC()
				rng := rand.New(rand.NewSource(seedOf("sort", v.name, src.name)))
				for _, key := range c.order {
					c.checkGroup(c.groups[key], rng)
				}
				c.checkPairs(rng)
				t.Logf("%s %s: %d resources, %d pairs (%d incomplete, %d unreadable, %d not parseable), %d groups, %s",
					v.name, src.name, c.st.resources, c.st.pairs, c.st.incomplete, c.st.skipped, c.st.parseSkips, len(c.groups), time.Since(start).Round(time.Millisecond))
				total.merge(c.st)
			}
			t.Logf("%s sort oracle: %d single-key orders, %d two-key orders, %d reversal checks, %d permutation checks; groups with two or more present values by type %v; reversal groups by type %v",
				v.name, total.orders, total.multi, total.inverted, total.permuted, total.meaningful, total.scalar)
			// El piso: cientos de órdenes y todos los tipos de parámetro con grupos de más de un valor.
			if total.orders < 200 || total.multi < 50 {
				t.Errorf("%s: only %d single-key and %d two-key orders; the oracle needs hundreds", v.name, total.orders, total.multi)
			}
			for _, typ := range sortTypes {
				// number tiene pocos parámetros en los packages (RiskAssessment, Observation…).
				floor := 10
				if typ == "number" {
					floor = 5
				}
				if total.meaningful[typ] < floor {
					t.Errorf("%s %s: only %d groups with two or more present values", v.name, typ, total.meaningful[typ])
				}
			}
		})
	}
}

// colsString es una clave comparable de las columnas: los decimales por su valor (2.0 y 2.00 son
// la misma), no por su representación interna.
func colsString(cs []sCol) string {
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "%c|%d|%q|%s|%s;", c.kind, c.inf, c.s, c.d.String(), c.t.UTC().Format(time.RFC3339Nano))
	}
	return b.String()
}
