package searchindex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// TestIncludeOracle (plan 011b, criterio 3 de la fase C1): el conjunto que
// _include, _revinclude y :iterate deben agregar se calcula desde las aristas del
// JSON de los ejemplos oficiales y de los generados, leídas con los oráculos de
// fuente (como TestChainOracle: sin Extract ni MemoryResources en el esperado), y
// se compara con query.Include.
//
//   - el esperado de un nivel es la unión de las aristas locales (relativas, con o
//     sin versión) del parámetro, o de todos los de referencia con `*`, hacia
//     recursos presentes en la población, menos la página; `:Target` filtra el tipo
//     al que apunta; la inversa sale de las aristas entrantes, con la declaración
//     de `target` del parámetro (R4 §3.1.1.5.4, R5 §3.2.1.7.8.1);
//   - `:iterate` es el cierre por niveles, calculado aparte, con ciclos (los
//     ejemplos tienen pocos: se agregan anillos sintéticos de Observation y de
//     Patient, con recursos de otro tipo y el mismo id como señuelos);
//   - los topes se calculan sobre los niveles del oráculo;
//   - metamórficos: permutar la página, repetir una coincidencia y partir la
//     página en dos dan el mismo conjunto;
//   - canonicals: el esperado sale de la URL y la versión de la arista y del
//     recurso sintético (regla parcial solo en R5, escrita aparte).
//
// La memoria de cada caso trae lo que el esperado necesita más señuelos (recursos
// de la población con el mismo id y otro tipo, y al azar): lo que no está en el
// esperado no debe entrar. Las aristas que el oráculo no juzga (absolutas,
// contenidas, incrustadas, a un Type/id repetido) descartan el caso con su motivo.
type incDir struct {
	rev, iterate     bool
	src, code, ftarg string // origen, parámetro (o `*`) y tipo destino
}

func (d incDir) key() string {
	k := "_include"
	if d.rev {
		k = "_revinclude"
	}
	if d.iterate {
		k += ":iterate"
	}
	return k
}

func (d incDir) value() string {
	v := d.src + ":" + d.code
	if d.ftarg != "" {
		v += ":" + d.ftarg
	}
	return v
}

type incRef struct {
	from  *cNode
	param string
}

type incCounts struct {
	cases, nonEmpty, empty, included, rejected, skipped, truncated map[string]int
}

func newIncCounts() *incCounts {
	return &incCounts{map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}}
}

type incOracle struct {
	t       *testing.T
	v       version
	w       *chainWorld
	byID    map[string][]*cNode
	rev     map[string][]incRef // clave del destino → quién lo referencia
	unsup   map[string]bool     // URL de los SearchParameter que el Extractor no indexa
	canonOK map[string]bool     // tipo → es un recurso con url y version
	cov     *incCounts
	rng     *rand.Rand
	fails   int
}

func (o *incOracle) fail(format string, args ...any) {
	o.fails++
	if o.fails <= 30 {
		o.t.Errorf(format, args...)
	}
}

// unsupported dice si el Extractor no indexa el parámetro del tipo.
func (o *incOracle) unsupported(typ, code string) bool {
	sp, ok := paramOf(o.w.defs, typ, code)
	return !ok || o.unsup[sp.URL]
}

func (o *incOracle) edgesOf(n *cNode) []cEdge { return append(slices.Clone(n.edges), n.versions...) }

func (o *incOracle) declOK(srcType, code, targetType string) bool {
	sp, ok := paramOf(o.w.defs, srcType, code)
	return ok && sp.Type == "reference" && !o.unsupported(srcType, code) && (len(sp.Targets) == 0 || slices.Contains(sp.Targets, targetType))
}

// sel: el parámetro entra en la directiva.
func (o *incOracle) sel(d incDir, typ, code string) bool {
	if o.unsupported(typ, code) {
		return false
	}
	return d.code == "*" || d.code == code
}

// badReason son las aristas de un parámetro que el oráculo no juzga y que
// Include sí seguiría o no sabría seguir.
func badTaint(reason string) bool { return reason == "embedded resource" || reason == "unreadable" }

// fwd: los destinos presentes de las aristas de n que la directiva sigue. ok es
// falso si el oráculo no puede juzgar algún parámetro seguido.
func (o *incOracle) fwd(n *cNode, d incDir) (out []*cNode, ok bool) {
	if n.typ != d.src {
		return nil, true
	}
	for code, why := range n.tainted {
		if o.sel(d, n.typ, code) && badTaint(why) {
			return nil, false
		}
	}
	for _, c := range n.canons {
		if !o.sel(d, n.typ, c.param) || c.url == "" {
			continue
		}
		for _, k := range o.w.order {
			if tg := o.w.nodes[k]; tg.url == c.url && o.canonOK[tg.typ] && (c.version == "" || tg.version != "" && canonCovers(o.v.name == "R5", c.version, tg.version)) && (d.ftarg == "" || tg.typ == d.ftarg) {
				out = append(out, tg)
			}
		}
	}
	for _, e := range o.edgesOf(n) {
		if !o.sel(d, n.typ, e.param) || d.ftarg != "" && e.typ != d.ftarg {
			continue
		}
		if d.code == "*" && d.ftarg != "" && !o.declOK(n.typ, e.param, d.ftarg) {
			continue
		}
		k := e.typ + "/" + e.id
		if o.w.dups[k] {
			return nil, false
		}
		if tg := o.w.nodes[k]; tg != nil {
			out = append(out, tg)
		}
	}
	return out, true
}

// bwd: los referentes presentes del recurso r que la directiva sigue.
func (o *incOracle) bwd(r *cNode, d incDir) (out []*cNode, ok bool) {
	if d.ftarg != "" && r.typ != d.ftarg {
		return nil, true
	}
	if r.url != "" && o.canonOK[r.typ] {
		for _, k := range o.w.order {
			n := o.w.nodes[k]
			for _, c := range n.canons {
				if n.typ == d.src && c.url == r.url && o.sel(d, n.typ, c.param) && o.declOK(n.typ, c.param, r.typ) &&
					(c.version == "" || r.version != "" && canonCovers(o.v.name == "R5", c.version, r.version)) {
					out = append(out, n)
				}
			}
		}
	}
	for _, ref := range o.rev[r.key()] {
		if ref.from.typ != d.src || !o.sel(d, d.src, ref.param) || !o.declOK(d.src, ref.param, r.typ) {
			continue
		}
		if badTaint(ref.from.tainted[ref.param]) {
			return nil, false
		}
		out = append(out, ref.from)
	}
	return out, true
}

type incExpect struct {
	levels [][]*cNode
}

// expect: los niveles del cierre, sin la página ni lo ya incluido. Sin límites.
func (o *incOracle) expect(page []*cNode, dirs []incDir) (incExpect, bool) {
	seen := map[string]bool{}
	for _, n := range page {
		seen[n.key()] = true
	}
	frontier := page
	var e incExpect
	for lvl := 0; len(frontier) > 0; lvl++ {
		cand := map[string]*cNode{}
		active := 0
		for _, d := range dirs {
			if lvl > 0 && !d.iterate {
				continue
			}
			active++
			for _, n := range frontier {
				var got []*cNode
				var ok bool
				if d.rev {
					got, ok = o.bwd(n, d)
				} else {
					got, ok = o.fwd(n, d)
				}
				if !ok {
					return e, false
				}
				for _, g := range got {
					if !seen[g.key()] {
						cand[g.key()] = g
					}
				}
			}
		}
		if active == 0 || len(cand) == 0 {
			break
		}
		next := make([]*cNode, 0, len(cand))
		for _, g := range cand {
			next = append(next, g)
		}
		sort.Slice(next, func(i, j int) bool {
			if next[i].typ != next[j].typ {
				return next[i].typ < next[j].typ
			}
			return next[i].id < next[j].id
		})
		for _, g := range next {
			seen[g.key()] = true
		}
		e.levels = append(e.levels, next)
		frontier = next
	}
	return e, true
}

// limited aplica los topes a los niveles del oráculo: los niveles permitidos son
// el primero y `iterations` más; el cupo corta el último nivel en orden.
func (e incExpect) limited(iterations, resources int) (list []string, truncated bool) {
	for i, lvl := range e.levels {
		if i > iterations {
			return list, true
		}
		room := resources - len(list)
		if len(lvl) > room {
			for _, n := range lvl[:room] {
				list = append(list, n.key())
			}
			return list, true
		}
		for _, n := range lvl {
			list = append(list, n.key())
		}
	}
	return list, false
}

func (e incExpect) all() []string {
	l, _ := e.limited(1<<30, 1<<30)
	return l
}

func ident(o *incOracle, n *cNode) query.Identified {
	return query.Identified{Type: n.typ, ID: n.id, Result: o.w.result(o.t, n)}
}

// memoryFor arma lo que el esperado necesita más señuelos.
func (o *incOracle) memoryFor(page []*cNode, e incExpect, rng *rand.Rand) *query.MemoryResources {
	need := map[string]*cNode{}
	for _, n := range page {
		need[n.key()] = n
	}
	for _, lvl := range e.levels {
		for _, n := range lvl {
			need[n.key()] = n
		}
	}
	keys := make([]string, 0, len(need))
	for k := range need {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	decoys := map[string]*cNode{}
	for _, k := range keys {
		n := need[k]
		for _, other := range o.byID[n.id] {
			if other.typ != n.typ && len(decoys) < 12 {
				decoys[other.key()] = other
			}
		}
	}
	for i := 0; i < 4 && len(o.w.order) > 0; i++ {
		d := o.w.nodes[o.w.order[rng.Intn(len(o.w.order))]]
		decoys[d.key()] = d
	}
	mem := query.NewMemoryResources()
	for _, n := range need {
		mem.Add(ident(o, n))
	}
	for k, d := range decoys {
		if need[k] == nil {
			mem.Add(ident(o, d))
		}
	}
	return mem
}

func keysOf(ns []*cNode) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.key()
	}
	return out
}

// run corre un caso: parsea las directivas, corre Include y compara. Devuelve el
// resultado obtenido (nil si el caso se descartó).
func (o *incOracle) run(kind string, typ string, page []*cNode, dirs []incDir, opts []query.MatchOption, wantList []string, wantTrunc bool, mem *query.MemoryResources, seed string) []string {
	var params []query.Param
	for _, d := range dirs {
		params = append(params, query.Param{Key: d.key(), Value: d.value()})
	}
	q, err := query.Parse(o.w.defs, o.w.x.Unsupported(), typ, params, query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)))
	if err != nil {
		// La declaración del parámetro o el tipo no deja la directiva: la
		// especificación da un error, no un conjunto vacío.
		if errors.Is(err, query.ErrInvalidValue) || errors.Is(err, query.ErrInvalidModifier) || errors.Is(err, query.ErrUnsupportedParameter) {
			o.cov.rejected[kind]++
			return nil
		}
		o.fail("%s %s %v: %v", kind, typ, params, err)
		return nil
	}
	var pg []query.Identified
	for _, n := range page {
		pg = append(pg, ident(o, n))
	}
	var notes []query.Note
	opts = append([]query.MatchOption{query.WithResources(mem), query.WithNotes(func(n query.Note) { notes = append(notes, n) })}, opts...)
	got, err := query.Include(context.Background(), q, pg, opts...)
	if err != nil {
		o.fail("%s %s %v %v: %v", kind, typ, keysOf(page), params, err)
		return nil
	}
	var out []string
	for _, g := range got {
		out = append(out, g.Type+"/"+g.ID)
	}
	trunc := false
	for _, n := range notes {
		if n.Kind == query.NoteIncludeTruncated {
			trunc = true
		}
	}
	if !slices.Equal(out, wantList) || trunc != wantTrunc {
		o.fail("%s %s %v %v: Include = %v (truncated %v), the oracle says %v (truncated %v)", kind, typ, keysOf(page), params, out, trunc, wantList, wantTrunc)
		return nil
	}
	o.cov.cases[kind]++
	if len(out) > 0 {
		o.cov.nonEmpty[kind]++
	} else {
		o.cov.empty[kind]++
	}
	o.cov.included[kind] += len(out)
	if wantTrunc {
		o.cov.truncated[kind]++
	}
	return out
}

// refParams son los parámetros de referencia que el Extractor indexa de un tipo.
func (o *incOracle) refParams(typ string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range o.w.defs.SearchParameters(typ) {
		if sp.Type == "reference" && sp.Expression != "" && !o.unsupported(typ, sp.Code) {
			out = append(out, sp)
		}
	}
	return out
}

func (o *incOracle) forward(rng *rand.Rand, limit int) {
	nodes := o.nodesWithEdges(func(n *cNode) bool { return len(o.edgesOf(n)) > 0 })
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	for _, n := range nodes {
		if limit == 0 {
			return
		}
		edges := o.edgesOf(n)
		e := edges[rng.Intn(len(edges))]
		_, ok := paramOf(o.w.defs, n.typ, e.param)
		if !ok || o.unsupported(n.typ, e.param) {
			continue
		}
		variants := []incDir{
			{src: n.typ, code: e.param},
			{src: n.typ, code: "*"},
			{src: n.typ, code: e.param, ftarg: e.typ},
			{src: n.typ, code: "*", ftarg: e.typ},
		}
		// Un parámetro de referencia del tipo que n no usa: un negativo.
		if ps := o.refParams(n.typ); len(ps) > 0 {
			p := ps[rng.Intn(len(ps))]
			variants = append(variants, incDir{src: n.typ, code: p.Code})
		}
		d := variants[rng.Intn(len(variants))]
		page := []*cNode{n}
		kind := "forward"
		if rng.Intn(3) == 0 {
			// Una página con más de un recurso del mismo tipo.
			for _, k := range rng.Perm(len(o.w.byType[n.typ]))[:min(3, len(o.w.byType[n.typ]))] {
				if m := o.w.nodes[o.w.byType[n.typ][k]]; m != nil && m != n {
					page = append(page, m)
				}
			}
			kind = "forward page"
		}
		e2, ok := o.expect(page, []incDir{d})
		if !ok {
			o.cov.skipped[kind]++
			continue
		}
		o.run(kind, n.typ, page, []incDir{d}, nil, e2.all(), false, o.memoryFor(page, e2, rng), "")
		limit--
	}
}

// typeFiltered dice si la parte de la expresión de un parámetro que corresponde a
// typ (los términos de la unión que empiezan con `typ.`) filtra por el tipo del
// destino con resolve(): un parámetro así no puede tipar al hijo de `Tipo/id#hijo`.
// Una expresión con paréntesis se juzga entera.
func typeFiltered(expr, typ string) bool {
	if strings.ContainsAny(expr, "()") && !strings.Contains(expr, " | ") {
		return strings.Contains(expr, "resolve()")
	}
	for _, term := range strings.Split(expr, " | ") {
		if strings.HasPrefix(strings.TrimSpace(term), typ+".") && strings.Contains(term, "resolve()") {
			return true
		}
	}
	return false
}

// fragment (plan 012, D3): el destino de la arista de un recurso se reescribe como
// contenido `c1` de otro recurso del servidor (`H/id#c1`, R5 references
// §2.1.3.0.12), y `_include` incluye al contenedor si el hijo es de un tipo que el
// parámetro declara y que `:Target` deja (política de la ADR-012). El esperado sale
// de la declaración del parámetro y del JSON, sin Include. Un parámetro con filtro de
// tipo en su expresión no puede tipar al hijo y no entra. En R4 y R4B la forma no
// se entiende (§2.3.0.8): nada se incluye. El destino original, con su id, está en
// la memoria como señuelo y nunca se incluye.
func (o *incOracle) fragment(rng *rand.Rand, limit int) {
	r5 := o.v.name == "R5"
	nodes := o.nodesWithEdges(func(n *cNode) bool { return len(n.edges) > 0 })
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	for seq, n := range nodes {
		if limit == 0 {
			return
		}
		e := n.edges[0]
		tg := o.w.nodes[e.typ+"/"+e.id]
		if tg == nil || o.w.dups[tg.key()] || len(n.tainted) > 0 {
			continue
		}
		var params []string // los parámetros que nombran a tg, y solo a tg
		same := true
		for _, f := range n.edges {
			if f.typ != e.typ || f.id != e.id {
				same = false
			}
			params = append(params, f.param)
		}
		if !same {
			continue
		}
		h := o.w.fragmentHolder(n, tg)
		if h == nil {
			continue
		}
		oraw, hraw, hid, ok := fragmentRewrite(n, tg, h, 100000+seq, seq%2 == 1)
		if !ok {
			o.cov.skipped["fragment"]++
			continue
		}
		n2 := &cNode{in: oracleInput{name: n.in.name, rt: n.typ, raw: oraw, leaves: n.in.leaves}, typ: n.typ, id: fmt.Sprintf("fn%d", 100000+seq), tainted: map[string]string{}}
		hn := &cNode{in: oracleInput{name: h.in.name, rt: h.typ, raw: hraw, leaves: h.in.leaves}, typ: h.typ, id: hid, tainted: map[string]string{}}
		// Directivas: el parámetro (con y sin :Target del hijo), un :Target de otro tipo
		// declarado, y `*`.
		sp, okp := paramOf(o.w.defs, n.typ, e.param)
		if !okp || o.unsupported(n.typ, e.param) {
			continue
		}
		variants := []incDir{{src: n.typ, code: e.param}, {src: n.typ, code: "*"}, {src: n.typ, code: e.param, ftarg: tg.typ}}
		for _, t := range sp.Targets {
			if t != tg.typ {
				variants = append(variants, incDir{src: n.typ, code: e.param, ftarg: t})
				break
			}
		}
		d := variants[rng.Intn(len(variants))]
		want := false
		if r5 {
			for _, p := range params {
				psp, okq := paramOf(o.w.defs, n.typ, p)
				if !okq || o.unsupported(n.typ, p) || !o.sel(d, n.typ, p) || typeFiltered(psp.Expression, n.typ) {
					continue
				}
				if o.declOK(n.typ, p, tg.typ) && (d.ftarg == "" || d.ftarg == tg.typ) {
					want = true
				}
			}
		}
		var wantList []string
		if want {
			wantList = []string{hn.typ + "/" + hn.id}
		}
		mem := query.NewMemoryResources()
		version := ""
		if seq%2 == 1 {
			version = "1"
		}
		mem.Add(query.Identified{Type: hn.typ, ID: hn.id, Version: version, Result: o.w.result(o.t, hn)})
		if version != "" {
			mem.Add(o.w.currentWithoutChild(o.t, h, hn.id))
		}
		mem.Add(ident(o, tg))
		o.run("fragment", n.typ, []*cNode{n2}, []incDir{d}, nil, wantList, false, mem, "")
		limit--
	}
}

// revFragment (plan 012, D4): `_revinclude` de un canonical con fragmento desde un
// contenedor de otro tipo. La referencia canonical de un recurso (`U|v`) se reescribe
// como `U|v#c1` (R4 y R4B §2.3.0.6, R5 §2.1.3.0.8: el destino es el hijo contenido
// en el recurso `U|v`), y la página es un recurso canónico sintético de un tipo que el
// parámetro NO declara como destino, con `U` y una versión que la referencia cubre o
// no, que contiene `c1` de un tipo que el parámetro declara o no. El esperado sale de
// la declaración del parámetro y de la regla de versión (escrita aparte): el
// referente entra si la versión se cubre, el hijo es de un tipo del parámetro y de
// `:Target`, y el parámetro lo sigue la directiva. Los tres tipos de backend (aristas
// con fragmento, sin fragmento y `Edges` nil) dan lo mismo.
func (o *incOracle) revFragment(rng *rand.Rand, limit int) {
	r5 := o.v.name == "R5"
	var canon []string
	for ty, ok := range o.canonOK {
		if ok && o.w.v.model.TypeOf(ty+".contained") != "" {
			canon = append(canon, ty)
		}
	}
	sort.Strings(canon)
	nodes := o.nodesWithEdges(func(n *cNode) bool { return len(n.canons) == 1 })
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	for seq, n := range nodes {
		if limit == 0 {
			return
		}
		c := n.canons[0]
		sp, ok := paramOf(o.w.defs, n.typ, c.param)
		if !ok || o.unsupported(n.typ, c.param) || c.url == "" || len(n.tainted) > 0 || n.hasContained() {
			continue
		}
		var children, others []string // tipos canónicos que el parámetro declara, y los que no
		for _, ty := range canon {
			if slices.Contains(sp.Targets, ty) {
				children = append(children, ty)
			} else {
				others = append(others, ty)
			}
		}
		if len(children) == 0 || len(others) == 0 {
			o.cov.skipped["fragment reverse"]++
			continue
		}
		ct := others[rng.Intn(len(others))]
		childType := children[rng.Intn(len(children))]
		if rng.Intn(4) == 0 {
			childType = others[rng.Intn(len(others))] // un hijo que el parámetro no declara
		}
		old := c.url
		if c.version != "" {
			old += "|" + c.version
		}
		re := regexp.MustCompile(`("reference"\s*:\s*|:\s*)"` + regexp.QuoteMeta(old) + `"`)
		raw := re.ReplaceAll(n.in.raw, []byte(`${1}"`+old+`#c1"`))
		if bytes.Equal(raw, n.in.raw) {
			o.cov.skipped["fragment reverse"]++
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		m["id"] = json.RawMessage(strconv.Quote(fmt.Sprintf("rf%d", seq)))
		raw, err := json.Marshal(m)
		if err != nil {
			continue
		}
		n2 := &cNode{in: oracleInput{name: n.in.name, rt: n.typ, raw: raw, leaves: n.in.leaves}, typ: n.typ, id: fmt.Sprintf("rf%d", seq), tainted: map[string]string{}}
		version := []string{c.version, c.version + ".1", "9.9", ""}[rng.Intn(4)]
		body := fmt.Sprintf(`{"resourceType":%q,"id":"synpage","url":%q`, ct, c.url)
		if version != "" {
			body += fmt.Sprintf(`,"version":%q`, version)
		}
		body += fmt.Sprintf(`,"contained":[{"resourceType":%q,"id":"c1"}]}`, childType)
		pr, err := o.w.x.Extract(ct, []byte(body), nil)
		if err != nil {
			o.t.Fatal(err)
		}
		page := query.Identified{Type: ct, ID: "synpage", Result: pr}
		variants := []incDir{{rev: true, src: n.typ, code: c.param}, {rev: true, src: n.typ, code: "*"}, {rev: true, src: n.typ, code: c.param, ftarg: childType}}
		for _, t := range children {
			if t != childType {
				variants = append(variants, incDir{rev: true, src: n.typ, code: c.param, ftarg: t})
				break
			}
		}
		d := variants[rng.Intn(len(variants))]
		covered := c.version == "" || version != "" && canonCovers(r5, c.version, version)
		var want []string
		if covered && slices.Contains(sp.Targets, childType) && (d.ftarg == "" || d.ftarg == childType) {
			want = []string{n2.key()}
		}
		// El backend: con el fragmento, sin él, o sin aristas.
		base := query.NewMemoryResources()
		base.Add(ident(o, n2))
		var res query.Resources = base
		switch seq % 3 {
		case 1:
			res = stripsEdges{base, true}
		case 2:
			res = stripsEdges{base, false}
		}
		q, err := query.Parse(o.w.defs, o.w.x.Unsupported(), ct, []query.Param{{Key: d.key(), Value: d.value()}}, query.Location(time.UTC))
		if err != nil {
			if errors.Is(err, query.ErrInvalidValue) {
				o.cov.rejected["fragment reverse"]++
				continue
			}
			o.fail("fragment reverse %s %v: %v", n2.key(), d, err)
			continue
		}
		got, err := query.Include(context.Background(), q, []query.Identified{page}, query.WithResources(res))
		var gl []string
		for _, g := range got {
			gl = append(gl, g.Type+"/"+g.ID)
		}
		if err != nil || !slices.Equal(gl, want) {
			o.fail("fragment reverse %s %s|%s page %s version %q child %s backend %d: %s=%s: %v %v, want %v", n2.key(), c.url, c.version, ct, version, childType, seq%3, d.key(), d.value(), gl, err, want)
			continue
		}
		o.cov.cases["fragment reverse"]++
		if len(gl) > 0 {
			o.cov.nonEmpty["fragment reverse"]++
		} else {
			o.cov.empty["fragment reverse"]++
		}
		limit--
	}
}

// stripsEdges es un MemoryResources que no informa el fragmento de las aristas
// canonical: con keep, devuelve las aristas sin él; sin keep, `Edges` nil.
type stripsEdges struct {
	*query.MemoryResources
	keep bool
}

func (s stripsEdges) ReferencingCanonical(ctx context.Context, rt, param, url, version string, partial bool) (query.Referrers, error) {
	got, err := s.MemoryResources.ReferencingCanonical(ctx, rt, param, url, version, partial)
	if !s.keep {
		got.Edges = nil
		return got, err
	}
	for i := range got.Edges {
		got.Edges[i].Fragment = ""
	}
	return got, err
}

func (o *incOracle) nodesWithEdges(f func(*cNode) bool) []*cNode {
	var out []*cNode
	for _, k := range o.w.order {
		if n := o.w.nodes[k]; f(n) {
			out = append(out, n)
		}
	}
	return out
}

func (o *incOracle) reverse(rng *rand.Rand, limit int) {
	nodes := o.nodesWithEdges(func(n *cNode) bool { return len(o.rev[n.key()]) > 0 })
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	for _, n := range nodes {
		if limit == 0 {
			return
		}
		refs := o.rev[n.key()]
		r := refs[rng.Intn(len(refs))]
		variants := []incDir{
			{rev: true, src: r.from.typ, code: r.param},
			{rev: true, src: r.from.typ, code: "*"},
			{rev: true, src: r.from.typ, code: r.param, ftarg: n.typ},
			{rev: true, src: r.from.typ, code: "*", ftarg: n.typ},
		}
		if ps := o.refParams(r.from.typ); len(ps) > 0 {
			variants = append(variants, incDir{rev: true, src: r.from.typ, code: ps[rng.Intn(len(ps))].Code})
		}
		d := variants[rng.Intn(len(variants))]
		page := []*cNode{n}
		kind := "reverse"
		if rng.Intn(3) == 0 {
			for _, k := range rng.Perm(len(o.w.byType[n.typ]))[:min(3, len(o.w.byType[n.typ]))] {
				if m := o.w.nodes[o.w.byType[n.typ][k]]; m != nil && m != n {
					page = append(page, m)
				}
			}
			kind = "reverse page"
		}
		e, ok := o.expect(page, []incDir{d})
		if !ok {
			o.cov.skipped[kind]++
			continue
		}
		o.run(kind, n.typ, page, []incDir{d}, nil, e.all(), false, o.memoryFor(page, e, rng), "")
		limit--
	}
}

// iterate: el cierre por niveles, con un subconjunto de tipos de origen, mezclado
// con una directiva no iterativa y con topes al azar.
func (o *incOracle) iterate(rng *rand.Rand, limit int, reverse bool) {
	pick := func(n *cNode) bool {
		if reverse {
			return len(o.rev[n.key()]) > 0
		}
		return len(o.edgesOf(n)) > 0
	}
	nodes := o.nodesWithEdges(pick)
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	kind := "iterate"
	if reverse {
		kind = "iterate reverse"
	}
	types := make([]string, 0, len(o.w.byType))
	for t := range o.w.byType {
		if len(o.refParams(t)) > 0 {
			types = append(types, t)
		}
	}
	sort.Strings(types)
	for _, n := range nodes {
		if limit == 0 {
			return
		}
		// El conjunto de tipos de origen: el del recurso y unos al azar de la población.
		set := []string{n.typ}
		for i := 0; i < 1+rng.Intn(6); i++ {
			if t := types[rng.Intn(len(types))]; !slices.Contains(set, t) {
				set = append(set, t)
			}
		}
		var dirs []incDir
		for _, t := range set {
			dirs = append(dirs, incDir{rev: reverse, iterate: true, src: t, code: "*"})
		}
		if rng.Intn(2) == 0 {
			// Una directiva que solo vale sobre la página.
			dirs = append(dirs, incDir{rev: reverse, src: n.typ, code: "*"})
		}
		page := []*cNode{n}
		e, ok := o.expect(page, dirs)
		if !ok {
			o.cov.skipped[kind]++
			continue
		}
		var opts []query.MatchOption
		want, trunc := e.all(), false
		if rng.Intn(3) == 0 && len(e.levels) > 0 {
			iters, res := rng.Intn(len(e.levels)+1), 1+rng.Intn(8)
			want, trunc = e.limited(iters, res)
			opts = append(opts, query.WithIncludeLimit(iters, res))
		}
		out := o.run(kind, n.typ, page, dirs, opts, want, trunc, o.memoryFor(page, e, rng), "")
		if out == nil {
			continue
		}
		limit--
		// Metamórfico: el orden de las directivas no cambia el conjunto.
		if len(opts) == 0 && len(dirs) > 1 {
			rd := slices.Clone(dirs)
			rng.Shuffle(len(rd), func(i, j int) { rd[i], rd[j] = rd[j], rd[i] })
			o.run(kind+" (directives permuted)", n.typ, page, rd, nil, want, false, o.memoryFor(page, e, rng), "")
		}
	}
}

// metamorphic: permutar la página, repetir una coincidencia y partirla en dos
// da el mismo conjunto (una sola directiva no iterativa).
func (o *incOracle) metamorphic(rng *rand.Rand, limit int) {
	nodes := o.nodesWithEdges(func(n *cNode) bool { return len(o.edgesOf(n)) > 0 })
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	for _, n := range nodes {
		if limit == 0 {
			return
		}
		same := o.w.byType[n.typ]
		if len(same) < 3 {
			continue
		}
		page := []*cNode{n}
		for _, k := range rng.Perm(len(same))[:3] {
			if m := o.w.nodes[same[k]]; m != nil && m != n {
				page = append(page, m)
			}
		}
		d := incDir{src: n.typ, code: "*"}
		e, ok := o.expect(page, []incDir{d})
		if !ok {
			continue
		}
		mem := o.memoryFor(page, e, rng)
		want := e.all()
		perm := slices.Clone(page)
		rng.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
		if o.run("metamorphic permuted page", n.typ, perm, []incDir{d}, nil, want, false, mem, "") == nil {
			continue
		}
		o.run("metamorphic repeated match", n.typ, append(slices.Clone(page), page[0]), []incDir{d}, nil, want, false, mem, "")
		// Partir la página en dos: la unión menos las dos mitades.
		a, b := page[:len(page)/2], page[len(page)/2:]
		ea, oka := o.expect(a, []incDir{d})
		eb, okb := o.expect(b, []incDir{d})
		if !oka || !okb {
			continue
		}
		union := map[string]bool{}
		for _, k := range append(ea.all(), eb.all()...) {
			union[k] = true
		}
		for _, k := range append(keysOf(a), keysOf(b)...) {
			delete(union, k)
		}
		var wantUnion []string
		for k := range union {
			wantUnion = append(wantUnion, k)
		}
		sort.Slice(wantUnion, func(i, j int) bool { return lessKey(wantUnion[i], wantUnion[j]) })
		if !slices.Equal(wantUnion, want) {
			o.fail("metamorphic oracle: the union of two halves %v differs from the whole page %v", wantUnion, want)
		}
		limit--
	}
}

func lessKey(a, b string) bool {
	at, ai, _ := strings.Cut(a, "/")
	bt, bi, _ := strings.Cut(b, "/")
	if at != bt {
		return at < bt
	}
	return ai < bi
}

// --- canonical -----------------------------------------------------------------

// canonCovers es la regla de versión de la especificación, escrita aparte: R5
// references §2.1.3.0.7 (una versión de uno o dos segmentos numéricos cubre a las
// que empiezan con ella y un punto) y R4 §3.1.1.4.13 (igual).
func canonCovers(r5 bool, query, stored string) bool {
	if query == "" || query == stored {
		return true
	}
	if !r5 {
		return false
	}
	segs := strings.Split(query, ".")
	if len(segs) > 2 {
		return false
	}
	for _, s := range segs {
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return false
		}
	}
	return strings.HasPrefix(stored, query+".")
}

// ringCases: el cierre iterativo sobre los anillos sintéticos, con cada recurso del
// anillo como página, para las dos formas de la directiva (el parámetro y `*`), la
// forma inversa y el tope de iteraciones (los ciclos no repiten ni devuelven la
// coincidencia).
func (o *incOracle) ringCases(rng *rand.Rand) {
	for k := 0; k < 12; k++ {
		n := 2 + k%5
		for i := 0; i < n; i++ {
			for _, typ := range []string{"Observation", "Patient"} {
				node := o.w.nodes[fmt.Sprintf("%s/ring%d-%d", typ, k, i)]
				if node == nil {
					continue
				}
				code := map[string]string{"Observation": "has-member", "Patient": "link"}[typ]
				for _, d := range []incDir{
					{iterate: true, src: typ, code: code}, {iterate: true, src: typ, code: "*"},
					{rev: true, iterate: true, src: typ, code: code}, {rev: true, iterate: true, src: typ, code: "*"},
				} {
					e, ok := o.expect([]*cNode{node}, []incDir{d})
					if !ok {
						continue
					}
					if len(e.levels) != n-1 && len(e.levels) != 0 && d.src == typ {
						o.fail("ring %s: the oracle found %d levels for a ring of %d", node.key(), len(e.levels), n)
					}
					o.run("ring", typ, []*cNode{node}, []incDir{d}, nil, e.all(), false, o.memoryFor([]*cNode{node}, e, rng), "")
					if len(e.levels) > 1 {
						want, trunc := e.limited(0, 100)
						o.run("ring limited", typ, []*cNode{node}, []incDir{d}, []query.MatchOption{query.WithIncludeLimit(0, 100)}, want, trunc, o.memoryFor([]*cNode{node}, e, rng), "")
					}
				}
			}
		}
	}
}

// canonical: un recurso con una referencia canónica a U|v, y recursos sintéticos
// con la URL U en versiones que la cubren y no. El esperado sale de la regla de
// versión escrita arriba.
func (o *incOracle) canonical(rng *rand.Rand, limit int) {
	r5 := o.v.name == "R5"
	nodes := o.nodesWithEdges(func(n *cNode) bool { return len(n.canons) > 0 })
	rng.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
	for _, n := range nodes {
		if limit == 0 {
			return
		}
		c := n.canons[rng.Intn(len(n.canons))]
		sp, ok := paramOf(o.w.defs, n.typ, c.param)
		if !ok || o.unsupported(n.typ, c.param) || c.url == "" {
			continue
		}
		var tTypes []string
		for _, t := range sp.Targets {
			if o.canonOK[t] {
				tTypes = append(tTypes, t)
			}
		}
		if len(tTypes) == 0 {
			continue
		}
		sort.Strings(tTypes)
		tt := tTypes[rng.Intn(len(tTypes))]
		versions := []string{"", "1", "1.2", "1.2.1", "1.2.3-draft", "1.20", "2.0", "2023-Q1", "10", "1.2.1.4"}
		if c.version != "" {
			versions = append(versions, c.version, c.version+".1", c.version+"0", "x"+c.version)
		}
		mem := query.NewMemoryResources()
		var want []string
		for i, v := range versions {
			if rng.Intn(2) == 0 {
				continue
			}
			id := fmt.Sprintf("syn%d", i)
			body := fmt.Sprintf(`{"resourceType":%q,"id":%q,"url":%q`, tt, id, c.url)
			if v != "" {
				body += fmt.Sprintf(`,"version":%q`, v)
			}
			body += `}`
			r, err := o.w.x.Extract(tt, []byte(body), nil)
			if err != nil {
				o.t.Fatal(err)
			}
			mem.Add(query.Identified{Type: tt, ID: id, Result: r})
			// Sin versión en el recurso, solo una referencia sin versión lo cubre; una
			// referencia con versión no cubre un recurso sin ella.
			if c.version == "" || v != "" && canonCovers(r5, c.version, v) {
				want = append(want, tt+"/"+id)
			}
		}
		// Un recurso con otra URL no entra.
		other, _ := o.w.x.Extract(tt, []byte(fmt.Sprintf(`{"resourceType":%q,"id":"other","url":%q,"version":%q}`, tt, c.url+"-other", c.version)), nil)
		mem.Add(query.Identified{Type: tt, ID: "other", Result: other})
		sort.Slice(want, func(i, j int) bool { return lessKey(want[i], want[j]) })
		d := incDir{src: n.typ, code: c.param}
		page := []*cNode{n}
		if o.run("canonical", n.typ, page, []incDir{d}, nil, want, false, mem, "") != nil {
			limit--
		}
		// La inversa: la página es un recurso canónico sintético y n lo referencia.
		for _, v := range []string{c.version, c.version + ".1", "9.9"} {
			id := "synpage"
			body := fmt.Sprintf(`{"resourceType":%q,"id":%q,"url":%q,"version":%q}`, tt, id, c.url, v)
			if v == "" {
				body = fmt.Sprintf(`{"resourceType":%q,"id":%q,"url":%q}`, tt, id, c.url)
			}
			r, err := o.w.x.Extract(tt, []byte(body), nil)
			if err != nil {
				o.t.Fatal(err)
			}
			mem2 := query.NewMemoryResources()
			mem2.Add(ident(o, n))
			var wantRev []string
			if c.version == "" || v != "" && canonCovers(r5, c.version, v) {
				wantRev = []string{n.key()}
			}
			q, err := query.Parse(o.w.defs, o.w.x.Unsupported(), tt, []query.Param{{Key: "_revinclude", Value: n.typ + ":" + c.param}})
			if err != nil {
				o.cov.rejected["canonical reverse"]++
				continue
			}
			got, err := query.Include(context.Background(), q, []query.Identified{{Type: tt, ID: id, Result: r}}, query.WithResources(mem2))
			var gl []string
			for _, g := range got {
				gl = append(gl, g.Type+"/"+g.ID)
			}
			if err != nil || !slices.Equal(gl, wantRev) {
				o.fail("canonical reverse %s %s|%s page version %q: %v %v, want %v", n.key(), c.url, c.version, v, gl, err, wantRev)
				continue
			}
			o.cov.cases["canonical reverse"]++
			if len(gl) > 0 {
				o.cov.nonEmpty["canonical reverse"]++
			} else {
				o.cov.empty["canonical reverse"]++
			}
		}
	}
}

// rings son anillos sintéticos de Observation (has-member) y de Patient (link): los
// ejemplos tienen pocos ciclos. Cada recurso lleva un señuelo de otro tipo con el
// mismo id.
func rings() []oracleInput {
	var out []oracleInput
	add := func(rt, id, body string) {
		out = append(out, oracleInput{name: "synthetic ring", rt: rt, raw: []byte(fmt.Sprintf(`{"resourceType":%q,"id":%q%s}`, rt, id, body))})
	}
	for k := 0; k < 12; k++ {
		n := 2 + k%5
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("ring%d-%d", k, i)
			next := fmt.Sprintf("ring%d-%d", k, (i+1)%n)
			add("Observation", id, fmt.Sprintf(`,"status":"final","code":{"text":"x"},"hasMember":[{"reference":"Observation/%s"}]`, next))
			add("Patient", id, fmt.Sprintf(`,"link":[{"other":{"reference":"Patient/%s"},"type":"seealso"}]`, next))
			add("Group", id, `,"type":"person","actual":true`)
		}
	}
	return out
}

func TestIncludeOracle(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			set, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			defs := &memoDefs{Definitions: set, byType: map[string][]searchindex.SearchParameter{}}
			cache := fhirpath.NewExpressionCache(4096)
			rd := &oracleReader{v: v, defs: defs, cache: cache,
				run: oracleRun{defs: defs, v: v, res: testResolver{isResource: v.model.IsResource}, cache: cache, skipLeafControls: true}}
			w := &chainWorld{v: v, defs: defs, rd: rd, x: newExtractor(t, v), results: map[string]searchindex.Result{}, genned: map[string][]genQuery{}, contLeaves: map[string]func() leaves{}}
			var inputs []oracleInput
			for _, src := range matchOracleSources(t, dir, v) {
				inputs = append(inputs, src.load()...)
			}
			inputs = append(inputs, rings()...)
			start := time.Now()
			w.load(t, inputs)
			inputs = nil
			runtime.GC()
			o := &incOracle{t: t, v: v, w: w, byID: map[string][]*cNode{}, rev: map[string][]incRef{}, unsup: map[string]bool{}, canonOK: map[string]bool{}, cov: newIncCounts()}
			for _, u := range w.x.Unsupported() {
				if u.ValueType == "" {
					o.unsup[u.URL] = true
				}
			}
			for _, k := range w.order {
				n := w.nodes[k]
				o.byID[n.id] = append(o.byID[n.id], n)
				for _, e := range o.edgesOf(n) {
					o.rev[e.typ+"/"+e.id] = append(o.rev[e.typ+"/"+e.id], incRef{n, e.param})
				}
			}
			if types, ok := searchindex.CanonicalResourceTypes(set); ok {
				for _, ty := range types {
					// Un tipo canónico sin los parámetros url y version (en R5
					// MedicationKnowledge) no se puede resolver por canonical.
					var hasURL, hasVersion bool
					for _, sp := range set.SearchParameters(ty) {
						hasURL = hasURL || sp.Code == searchindex.CanonicalURLCode && sp.Type == "uri"
						hasVersion = hasVersion || sp.Code == searchindex.CanonicalVersionCode && sp.Type == "token"
					}
					o.canonOK[ty] = hasURL && hasVersion
				}
			}
			t.Logf("%s: %d resources, read in %s", v.name, len(w.nodes), time.Since(start).Round(time.Millisecond))
			start = time.Now()
			run := func(name string, f func(rng *rand.Rand)) {
				f(rand.New(rand.NewSource(seedOf("include", v.name, name))))
			}
			run("forward", func(r *rand.Rand) { o.forward(r, 900) })
			run("reverse", func(r *rand.Rand) { o.reverse(r, 700) })
			run("iterate", func(r *rand.Rand) { o.iterate(r, 500, false) })
			run("iterate reverse", func(r *rand.Rand) { o.iterate(r, 300, true) })
			run("rings", func(r *rand.Rand) { o.ringCases(r) })
			run("metamorphic", func(r *rand.Rand) { o.metamorphic(r, 200) })
			run("canonical", func(r *rand.Rand) { o.canonical(r, 150) })
			run("fragment", func(r *rand.Rand) { o.fragment(r, 400) })
			run("fragment reverse", func(r *rand.Rand) { o.revFragment(r, 300) })
			reportInclude(t, v.name, o.cov, time.Since(start))
			for kind, floor := range includeFloors[v.name] {
				if o.cov.nonEmpty[kind] < floor[0] || o.cov.empty[kind] < floor[1] {
					t.Errorf("%s %s: %d non-empty and %d empty cases, the floor is %v", v.name, kind, o.cov.nonEmpty[kind], o.cov.empty[kind], floor)
				}
			}
		})
	}
}

// includeFloors: [con incluidos, vacíos] por versión y clase, cerca del 80 % de la
// primera medición.
var includeFloors = func() map[string]map[string][2]int {
	m := map[string][2]int{
		"forward": {250, 40}, "forward page": {130, 15}, "reverse": {110, 3}, "reverse page": {45, 1},
		"iterate": {400, 22}, "iterate reverse": {95, 70}, "metamorphic permuted page": {160, 0},
		"canonical": {120, 5}, "canonical reverse": {350, 15}, "ring": {100, 0}, "ring limited": {50, 0},
	}
	// «fragment»: en R4 y R4B no se incluye nada (§2.3.0.8); los pisos son cerca del
	// 80 % de lo medido el 26-12-2026 (R4 0/166, R4B 0/163, R5 127/54).
	m4 := map[string][2]int{}
	for k, v := range m {
		m4[k] = v
	}
	m4["fragment"] = [2]int{0, 130}
	// «fragment reverse» (plan 012, D4): medido el 26-12-2026, R4 238/62, R4B 242/58
	// y R5 33/12 (pocos recursos con una sola referencia canonical en R5).
	m4["fragment reverse"] = [2]int{190, 45}
	m5 := map[string][2]int{}
	for k, v := range m {
		m5[k] = v
	}
	m5["fragment"] = [2]int{100, 40}
	m5["fragment reverse"] = [2]int{26, 9}
	return map[string]map[string][2]int{"R4": m4, "R4B": m4, "R5": m5}
}()

func reportInclude(t *testing.T, version string, c *incCounts, d time.Duration) {
	t.Helper()
	kinds := make([]string, 0, len(c.cases))
	for k := range c.cases {
		kinds = append(kinds, k)
	}
	for k := range c.rejected {
		if _, ok := c.cases[k]; !ok {
			kinds = append(kinds, k)
		}
	}
	sort.Strings(kinds)
	var b strings.Builder
	fmt.Fprintf(&b, "%s: Include judged in %s\n", version, d.Round(time.Millisecond))
	for _, k := range kinds {
		fmt.Fprintf(&b, "  %-40s cases %4d non-empty %4d empty %4d included %6d truncated %3d rejected %3d skipped %3d\n",
			k, c.cases[k], c.nonEmpty[k], c.empty[k], c.included[k], c.truncated[k], c.rejected[k], c.skipped[k])
	}
	t.Log(b.String())
}
