package searchindex_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"math/rand"
	"regexp"
	"runtime"
	"runtime/debug"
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

// TestChainOracle (plan 011a, criterio 3): las aristas entre recursos se leen
// del JSON con los oráculos de fuente (oracleReader), sin Extract ni
// MemoryResources, y de ellas sale el esperado de las cadenas, de _has y de los
// compartimentos:
//
//   - cadena `p:T.q=v` sobre un origen O: verdadera si algún destino de O por p
//     (presente en la población) cumple `q=v`, con el veredicto de las consultas
//     generadas del destino (queryGen, el del oráculo 010b). Un origen sin
//     destinos presentes por p es un negativo certificado;
//   - `_has:T:p:q=v` sobre un destino S: verdadera si algún referente de S por p
//     cumple `q=v`; sin referentes, un negativo certificado;
//     La memoria de cada `_has` trae además recursos del mismo tipo que
//     referencian a otros destinos (decoys): el esperado sale de las aristas del
//     JSON, no de lo que se le entrega a Match (plan 011a, §6.7 hallazgo 10);
//   - cadena por un contenido (`containedChains`): el destino de una arista se
//     reescribe como recurso contenido del origen (`#c1`), con un servidor vacío,
//     y el esperado sale del JSON resultante (hallazgo 11);
//   - búsqueda de contenidos (`containedSearch`, plan 011b D8): cada recurso se
//     arma como contenido de otro (con id y sin id) junto a uno de otro tipo, y
//     `MatchContained` con `_contained=true` y `both` devuelve ese contenido, con
//     su contenedor y su lugar, si las consultas del JSON del contenido lo dan;
//     con `false` nada;
//   - compartimento: la pertenencia directa por los param de la fila, y los
//     pacientes enlazados en R4 y R4B (R4 §5.6.2; un solo nivel).
//
// El universo de cada comprobación es la población (los ejemplos oficiales y
// los generados): un destino que no está en ella no existe, y el MemoryResources
// de la comprobación trae exactamente lo que el oráculo necesita. Las aristas
// que el oráculo no juzga (referencias con versión, absolutas, contenidas,
// lógicas, o a un Type/id repetido en la población) se descartan con su motivo
// y se cuentan. La cobertura se informa por tipo de origen y parámetro.
type cEdge struct {
	param string // código del parámetro de referencia
	typ   string // tipo del destino
	id    string
}

type cCanon struct{ param, url, version string }

type cNode struct {
	in       oracleInput
	typ, id  string
	edges    []cEdge // locales, relativas y sin versión
	versions []cEdge // locales con versión (el compartimento las admite)
	// canons son las referencias canónicas (plan 011b: las sigue _include, no las
	// cadenas): el parámetro, la URL y la versión, sin el fragmento.
	canons []cCanon
	// url y version son los de un recurso canónico, del JSON (plan 011b).
	url, version string
	// tainted: por parámetro, hay una referencia que el oráculo de cadenas no
	// juzga (absoluta, contenida, con versión...).
	tainted map[string]string
	// contained memoriza hasContainedKey del JSON del nodo: 0 sin calcular, 1 no, 2 sí.
	contained int8
}

// hasContained es hasContainedKey sobre el JSON del nodo, calculado una vez.
func (n *cNode) hasContained() bool {
	if n.contained == 0 {
		n.contained = 1
		if hasContainedKey(n.in.raw) {
			n.contained = 2
		}
	}
	return n.contained == 2
}

func (n *cNode) key() string { return n.typ + "/" + n.id }

type chainWorld struct {
	v      version
	defs   searchindex.Definitions
	rd     *oracleReader
	nodes  map[string]*cNode // Type/id → nodo; los repetidos están en dups
	dups   map[string]bool
	order  []string
	byType map[string][]string
	// into: destino → referentes (clave del origen) por (tipo del origen, param).
	into map[string][]cEdgeFrom
	x    *searchindex.Extractor
	// caches de lo costoso, acotadas.
	results map[string]searchindex.Result
	genned  map[string][]genQuery
	// contLeaves: las hojas del recurso que se contuvo, por clave del contenedor.
	contLeaves map[string]func() leaves
}

type cEdgeFrom struct{ from, param string }

func (w *chainWorld) load(t *testing.T, srcs []oracleInput) {
	t.Helper()
	w.nodes, w.dups, w.byType, w.into = map[string]*cNode{}, map[string]bool{}, map[string][]string{}, map[string][]cEdgeFrom{}
	for _, in := range srcs {
		var head struct{ ID, URL, Version string }
		var top map[string]json.RawMessage
		if json.Unmarshal(in.raw, &top) != nil || json.Unmarshal(top["id"], &head.ID) != nil || head.ID == "" {
			continue
		}
		// url y version solo si son texto: un elemento con otro tipo no es del recurso canónico.
		_ = json.Unmarshal(top["url"], &head.URL)
		_ = json.Unmarshal(top["version"], &head.Version)
		n := &cNode{in: in, typ: in.rt, id: head.ID, url: head.URL, version: head.Version, tainted: map[string]string{}}
		if _, ok := w.nodes[n.key()]; ok || w.dups[n.key()] {
			w.dups[n.key()] = true
			delete(w.nodes, n.key())
			continue
		}
		w.nodes[n.key()] = n
	}
	for k := range w.nodes {
		w.order = append(w.order, k)
	}
	sort.Strings(w.order)
	for _, k := range w.order {
		n := w.nodes[k]
		doc, err := fhirpath.NewDocument(n.in.raw)
		if err != nil {
			continue
		}
		or := &oracleResource{in: n.in, doc: doc}
		for _, sp := range w.defs.SearchParameters(n.typ) {
			if sp.Type != "reference" || sp.Expression == "" {
				continue
			}
			p, skip := w.rd.read(or, sp, nil)
			if skip != "" {
				n.tainted[sp.Code] = "unreadable"
				continue
			}
			for _, val := range p.vals {
				if val.ref == nil {
					continue
				}
				r := *val.ref
				switch {
				case (r.Kind == searchindex.KindRelative) && r.ID != "" && r.Version == "":
					n.edges = append(n.edges, cEdge{sp.Code, r.Type, r.ID})
				case r.Kind == searchindex.KindRelative && r.ID != "":
					n.versions = append(n.versions, cEdge{sp.Code, r.Type, r.ID})
					n.tainted[sp.Code] = "versioned"
				case r.Kind == searchindex.KindCanonical:
					u, ver, _ := r.CanonicalParts()
					n.canons = append(n.canons, cCanon{sp.Code, u, ver})
				case r.Kind == searchindex.KindAbsolute:
					n.tainted[sp.Code] = "absolute"
				case r.Kind == searchindex.KindContained:
					n.tainted[sp.Code] = "contained"
				case r.Kind == searchindex.KindResource:
					n.tainted[sp.Code] = "embedded resource"
				}
			}
		}
		for _, e := range n.edges {
			w.into[e.typ+"/"+e.id] = append(w.into[e.typ+"/"+e.id], cEdgeFrom{k, e.param})
		}
		w.byType[n.typ] = append(w.byType[n.typ], k)
	}
}

func (w *chainWorld) result(t *testing.T, n *cNode) searchindex.Result {
	if len(w.results) > 8000 {
		w.results = map[string]searchindex.Result{}
	}
	if r, ok := w.results[n.key()]; ok {
		return r
	}
	r, err := w.x.Extract(n.typ, n.in.raw, nil)
	if err != nil {
		t.Fatalf("%s: %v", n.key(), err)
	}
	w.results[n.key()] = r
	return r
}

// queries son las consultas del oráculo 010b sobre los parámetros de n, con
// veredicto cierto (sí o no).
func (w *chainWorld) queries(n *cNode) []genQuery {
	if qs, ok := w.genned[n.key()]; ok {
		return qs
	}
	if len(w.genned) > 3000 {
		w.genned = map[string][]genQuery{}
	}
	doc, err := fhirpath.NewDocument(n.in.raw)
	if err != nil {
		return nil
	}
	or := &oracleResource{in: n.in, doc: doc}
	var out []genQuery
	for _, sp := range w.defs.SearchParameters(n.typ) {
		if sp.Expression == "" || !slices.Contains(oracleTypes, sp.Type) {
			continue
		}
		p, skip := w.rd.read(or, sp, nil)
		if skip != "" {
			continue
		}
		g := &queryGen{version: w.v.name, p: p, defs: w.defs, rng: rand.New(rand.NewSource(seedOf("chain", w.v.name, n.key(), sp.Code)))}
		for _, q := range g.gen() {
			if q.exp != triUnknown && len(q.params) == 1 {
				out = append(out, q)
			}
		}
	}
	w.genned[n.key()] = out
	return out
}

// pickQueries: hasta k consultas de n, con las de ambos signos.
func (w *chainWorld) pickQueries(n *cNode, k int, seed string) []genQuery {
	qs := w.queries(n)
	if len(qs) == 0 {
		return nil
	}
	rng := rand.New(rand.NewSource(seedOf("pick", w.v.name, n.key(), seed)))
	idx := rng.Perm(len(qs))
	var out []genQuery
	var yes, no int
	for _, i := range idx {
		q := qs[i]
		if q.exp == triYes && yes >= (k+1)/2 || q.exp == triNo && no >= (k+1)/2 {
			continue
		}
		if q.exp == triYes {
			yes++
		} else {
			no++
		}
		out = append(out, q)
		if len(out) == k {
			break
		}
	}
	return out
}

func (w *chainWorld) memory(t *testing.T, nodes ...*cNode) *query.MemoryResources {
	m := query.NewMemoryResources()
	seen := map[string]bool{}
	for _, n := range nodes {
		if n == nil || seen[n.key()] {
			continue
		}
		seen[n.key()] = true
		m.Add(query.Identified{Type: n.typ, ID: n.id, Result: w.result(t, n)})
	}
	return m
}

type chainCoverage struct {
	yes, no, unknown, skipped map[string]int
	skips                     map[string]int
	typedRejected, untyped    int
}

func newChainCoverage() *chainCoverage {
	return &chainCoverage{yes: map[string]int{}, no: map[string]int{}, unknown: map[string]int{}, skipped: map[string]int{}, skips: map[string]int{}}
}

func (c *chainCoverage) total(m map[string]int) (n int) {
	for _, v := range m {
		n += v
	}
	return n
}

type chainChecker struct {
	t     *testing.T
	w     *chainWorld
	cov   *chainCoverage
	fails int
}

func (c *chainChecker) fail(format string, args ...any) {
	c.fails++
	if c.fails <= 40 {
		c.t.Errorf(format, args...)
	}
}

// run parsea y juzga una consulta sobre el recurso n con los recursos dados;
// exp es el veredicto del oráculo; sure: el verdadero es certero, el falso no
// (otros destinos podrían cumplirlo).
func (c *chainChecker) run(label string, n *cNode, mem *query.MemoryResources, params []query.Param, exp tri, codes []string, bucket string) {
	w := c.w
	q, err := query.Parse(w.defs, w.x.Unsupported(), n.typ, params, query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)))
	if err != nil {
		// La declaración del parámetro no deja apuntar al tipo, o un destino sin
		// tipo rechaza el valor: la especificación da un error, no un false.
		if errors.Is(err, query.ErrInvalidValue) || errors.Is(err, query.ErrInvalidModifier) || errors.Is(err, query.ErrInvalidPrefix) || errors.Is(err, query.ErrUnsupportedParameter) {
			c.cov.skipped[bucket]++
			c.cov.skips[label+": "+errClass(err)]++
			return
		}
		c.fail("%s %s %v: %v", label, n.key(), params, err)
		return
	}
	got, err := query.Match(w.result(c.t, n), q, query.Identity(n.typ, n.id), query.WithResources(mem))
	switch {
	case errors.Is(err, query.ErrIndeterminate):
		c.cov.unknown[bucket]++
		return
	case err != nil:
		c.fail("%s %s %v: %v", label, n.key(), params, err)
		return
	}
	if got != (exp == triYes) {
		c.fail("%s %s %v: Match = %v, the oracle says %v", label, n.key(), params, got, exp == triYes)
		return
	}
	if exp == triYes {
		c.cov.yes[bucket]++
	} else {
		c.cov.no[bucket]++
	}
}

func errClass(err error) string {
	for _, e := range []error{query.ErrInvalidValue, query.ErrInvalidModifier, query.ErrInvalidPrefix, query.ErrUnsupportedParameter} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "other"
}

// chains: una consulta por (origen, parámetro, destino) y consulta del destino.
func (c *chainChecker) chains(t *testing.T) {
	w := c.w
	for _, ok := range w.order {
		o := w.nodes[ok]
		byParam := map[string][]cEdge{}
		for _, e := range o.edges {
			byParam[e.param] = append(byParam[e.param], e)
		}
		params := make([]string, 0, len(byParam))
		for p := range byParam {
			params = append(params, p)
		}
		sort.Strings(params)
		for _, p := range params {
			bucket := o.typ + "." + p
			if why := o.tainted[p]; why != "" {
				c.cov.skips["chain: the origin has a "+why+" reference by the parameter"]++
				continue
			}
			var present []*cNode
			dup := false
			for _, e := range byParam[p] {
				k := e.typ + "/" + e.id
				if w.dups[k] {
					dup = true
				}
				if n := w.nodes[k]; n != nil {
					present = append(present, n)
				}
			}
			if dup || len(present) == 0 || len(present) > 8 {
				c.cov.skips["chain: dangling, repeated or too many targets"]++
				continue
			}
			target := present[0]
			for _, q := range w.pickQueries(target, 4, o.key()+p) {
				if len(present) > 1 && q.exp != triYes {
					continue // otro destino podría cumplirlo
				}
				key := q.params[0].Key
				val := q.params[0].Value
				mem := w.memory(t, append([]*cNode{o}, present...)...)
				c.run("chain typed", o, mem, []query.Param{{Key: p + ":" + target.typ + "." + key, Value: val}}, q.exp, q.codes, bucket)
				// Sin tipo: la unión de los destinos que definen el código (D-3.3).
				c.untyped(o, target, mem, p, key, val, q, bucket)
			}
			// Un negativo certificado de otro tipo de origen sin destino por p.
			for _, other := range w.sameTypeWithout(o, p) {
				q := w.pickQueries(target, 1, other.key())
				if len(q) == 0 {
					continue
				}
				mem := w.memory(t, other)
				c.run("chain without targets", other, mem, []query.Param{{Key: p + ":" + target.typ + "." + q[0].params[0].Key, Value: q[0].params[0].Value}}, triNo, nil, bucket)
			}
		}
	}
}

func (c *chainChecker) untyped(o, target *cNode, mem *query.MemoryResources, p, key, val string, q genQuery, bucket string) {
	// D-3.3: una cadena sin tipo solo sigue los destinos que el parámetro declara;
	// una referencia a otro tipo no se sigue (la tipada es un error de
	// declaración, la sin tipo no la ve).
	if sp, ok := paramOf(c.w.defs, o.typ, p); !ok || !slices.Contains(sp.Targets, target.typ) {
		c.cov.skips["chain untyped: the target's type is not declared by the parameter"]++
		return
	}
	_, err := query.Parse(c.w.defs, c.w.x.Unsupported(), o.typ, []query.Param{{Key: p + "." + key, Value: val}})
	if err != nil {
		c.cov.typedRejected++
		return
	}
	c.cov.untyped++
	c.run("chain untyped", o, mem, []query.Param{{Key: p + "." + key, Value: val}}, q.exp, q.codes, bucket)
}

func paramOf(defs searchindex.Definitions, rt, code string) (searchindex.SearchParameter, bool) {
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Code == code {
			return sp, true
		}
	}
	return searchindex.SearchParameter{}, false
}

// sameTypeWithout: orígenes del mismo tipo sin ninguna referencia por p (de
// cualquier clase): el recorrido no encuentra nada.
func (w *chainWorld) sameTypeWithout(o *cNode, p string) []*cNode {
	var out []*cNode
	for _, k := range w.byType[o.typ] {
		n := w.nodes[k]
		if n == o || n.tainted[p] != "" || slices.ContainsFunc(n.edges, func(e cEdge) bool { return e.param == p }) {
			continue
		}
		out = append(out, n)
		if len(out) == 1 {
			break
		}
	}
	return out
}

// has: `_has:T:p:q=v` sobre un destino S, con los referentes de S.
func (c *chainChecker) has(t *testing.T) {
	w := c.w
	targets := make([]string, 0, len(w.into))
	for k := range w.into {
		if w.nodes[k] != nil {
			targets = append(targets, k)
		}
	}
	sort.Strings(targets)
	for _, tk := range targets {
		s := w.nodes[tk]
		groups := map[string][]*cNode{} // "Type|param" → referentes
		for _, f := range w.into[tk] {
			r := w.nodes[f.from]
			g := r.typ + "|" + f.param
			groups[g] = append(groups[g], r)
		}
		keys := make([]string, 0, len(groups))
		for g := range groups {
			keys = append(keys, g)
		}
		sort.Strings(keys)
		for _, g := range keys {
			refs := groups[g]
			typ, p, _ := strings.Cut(g, "|")
			if len(refs) > 20 {
				c.cov.skips["has: too many referrers"]++
				continue
			}
			bucket := "_has " + typ + "." + p
			// Los referentes de S por p tienen que ser todos: los que referencian a S
			// de otra forma (versión, URL absoluta, contenido) no se juzgan.
			if w.taintedToward(typ, p, s) {
				c.cov.skips["has: a referrer reaches the target by a reference the oracle does not judge"]++
				continue
			}
			for _, q := range w.pickQueries(refs[0], 4, tk+g) {
				if len(refs) > 1 && q.exp != triYes {
					continue
				}
				// La memoria trae también recursos del mismo tipo que referencian a
				// otros destinos por p (o a ninguno): el esperado sale solo de las
				// aristas del JSON, y una búsqueda inversa que ignora el destino
				// los toma por referentes (plan 011a, §6.7 hallazgo 10).
				nodes := append([]*cNode{s}, refs...)
				nodes = append(nodes, w.decoys(typ, p, tk, refs, 40)...)
				mem := w.memory(t, nodes...)
				c.run("has", s, mem, []query.Param{{Key: "_has:" + typ + ":" + p + ":" + q.params[0].Key, Value: q.params[0].Value}}, q.exp, q.codes, bucket)
			}
		}
	}
}

// decoys: hasta k recursos de tipo typ que no referencian a target por p (ni de
// ninguna forma que el oráculo no juzgue) y sí a otros recursos por p: los
// referentes que una búsqueda inversa no debe devolver. Determinista, por clave.
func (w *chainWorld) decoys(typ, p, target string, refs []*cNode, k int) []*cNode {
	var out []*cNode
	for _, key := range w.byType[typ] {
		n := w.nodes[key]
		if slices.Contains(refs, n) || n.tainted[p] != "" {
			continue
		}
		toOthers := false
		for _, e := range n.edges {
			if e.param != p {
				continue
			}
			if e.typ+"/"+e.id == target {
				toOthers = false
				break
			}
			toOthers = true
		}
		if toOthers {
			out = append(out, n)
			if len(out) == k {
				break
			}
		}
	}
	return out
}

// taintedToward: algún recurso de tipo typ referencia a s por p con una forma
// que el oráculo de aristas no cuenta como arista (versión, absoluta).
func (w *chainWorld) taintedToward(typ, p string, s *cNode) bool {
	for _, k := range w.byType[typ] {
		n := w.nodes[k]
		for _, e := range n.versions {
			if e.param == p && e.typ == s.typ && e.id == s.id {
				return true
			}
		}
	}
	return false
}

// compartments: la pertenencia al compartimento de un paciente.
func (c *chainChecker) compartments(t *testing.T) {
	w := c.w
	set, err := w.v.defs()
	if err != nil {
		t.Fatal(err)
	}
	def, ok := set.Compartment(searchindex.PatientCompartmentURL)
	if !ok {
		t.Fatal("no patient compartment")
	}
	linked := w.v.name != "R5" // R4 §5.6.2; en R5 no
	var patients []string
	for k := range w.into {
		if w.nodes[k] != nil && w.nodes[k].typ == def.Code {
			patients = append(patients, k)
		}
	}
	for _, k := range w.order {
		if n := w.nodes[k]; n.typ == def.Code && len(n.edges) > 0 {
			patients = append(patients, k)
		}
	}
	patients = slices.Compact(slices.Sorted(slices.Values(patients)))
	types := make([]string, 0, len(def.Params))
	for typ := range def.Params {
		types = append(types, typ)
	}
	sort.Strings(types)
	rowParams := func(typ string) []string {
		return slices.DeleteFunc(slices.Clone(def.Params[typ]), func(s string) bool { return s == searchindex.CompartmentSelf || strings.Contains(s, ".") })
	}
	// direct: pertenencia directa de n al compartimento de Patient/id.
	direct := func(n *cNode, id string) bool {
		if slices.Contains(def.Params[n.typ], searchindex.CompartmentSelf) && n.typ == def.Code && n.id == id {
			return true
		}
		for _, p := range rowParams(n.typ) {
			for _, e := range append(slices.Clone(n.edges), n.versions...) {
				if e.param == p && e.typ == def.Code && e.id == id {
					return true
				}
			}
		}
		return false
	}
	// tainted: el recurso tiene una referencia por un param de la fila que el oráculo no juzga.
	untrusted := func(n *cNode) bool {
		for _, p := range rowParams(n.typ) {
			if why := n.tainted[p]; why != "" && why != "versioned" {
				return true
			}
		}
		return false
	}
	for _, pk := range patients {
		pat := w.nodes[pk]
		if pat == nil {
			continue
		}
		// Los pacientes que enlazan a pat (R4 y R4B).
		var linkers []*cNode
		for _, l := range w.nodes {
			if l.typ != def.Code || l.id == pat.id {
				continue
			}
			for _, lp := range def.Params[def.Code] {
				if lp == searchindex.CompartmentSelf {
					continue
				}
				for _, e := range append(slices.Clone(l.edges), l.versions...) {
					if e.param == lp && e.typ == def.Code && e.id == pat.id {
						linkers = append(linkers, l)
					}
				}
			}
		}
		linkers = slices.Compact(slices.SortedFunc(slices.Values(linkers), func(a, b *cNode) int { return strings.Compare(a.key(), b.key()) }))
		expected := func(n *cNode) tri {
			if direct(n, pat.id) {
				return triYes
			}
			if linked {
				for _, l := range linkers {
					if direct(n, l.id) {
						return triYes
					}
				}
			}
			return triNo
		}
		for _, typ := range types {
			cands := w.compartmentCandidates(typ, pat, direct, rand.New(rand.NewSource(seedOf("comp", w.v.name, pk, typ))))
			for _, n := range cands {
				bucket := "compartment " + typ
				if untrusted(n) || w.dups[n.key()] {
					c.cov.skips["compartment: a reference the oracle does not judge"]++
					continue
				}
				// Lo que Match necesita: los pacientes a los que n apunta por su fila
				// y los que enlazan a pat.
				nodes := []*cNode{n}
				for _, e := range n.edges {
					if t2 := w.nodes[e.typ+"/"+e.id]; t2 != nil && slices.Contains(def.Params[n.typ], e.param) {
						nodes = append(nodes, t2)
					}
				}
				nodes = append(nodes, linkers...)
				mem := w.memory(t, nodes...)
				exp := expected(n)
				q, err := query.Parse(w.defs, w.x.Unsupported(), n.typ, nil, query.InCompartment(def, pat.id))
				if err != nil {
					c.fail("compartment %s: %v", n.key(), err)
					continue
				}
				got, err := query.Match(w.result(t, n), q, query.Identity(n.typ, n.id), query.WithResources(mem))
				if err != nil {
					c.fail("compartment %s in %s: %v", n.key(), pk, err)
					continue
				}
				if got != (exp == triYes) {
					c.fail("compartment %s in %s: Match = %v, the oracle says %v", n.key(), pk, got, exp == triYes)
					continue
				}
				if exp == triYes && !direct(n, pat.id) {
					bucket = "compartment linked patients"
				}
				if exp == triYes {
					c.cov.yes[bucket]++
				} else {
					c.cov.no[bucket]++
				}
			}
		}
	}
}

// chainedCompartments (plan 011a, D7 y §4.2): los compartimentos núcleo solo
// tienen filas directas; una CompartmentDefinition sintética con un param
// encadenado `p:S.q` (el recurso O está en el compartimento de X/id si algún
// S al que O apunta por p apunta a X/id por q) ejercita el camino de aristas.
func (c *chainChecker) chainedCompartments(t *testing.T) {
	w := c.w
	count := 0
	for _, ok := range w.order {
		o := w.nodes[ok]
		if count > 400 {
			break
		}
		byParam := map[string][]cEdge{}
		for _, e := range o.edges {
			byParam[e.param] = append(byParam[e.param], e)
		}
		params := make([]string, 0, len(byParam))
		for p := range byParam {
			params = append(params, p)
		}
		sort.Strings(params)
		for _, p := range params {
			if o.tainted[p] != "" {
				continue
			}
			var mids []*cNode
			for _, e := range byParam[p] {
				if w.dups[e.typ+"/"+e.id] {
					mids = nil
					break
				}
				if m := w.nodes[e.typ+"/"+e.id]; m != nil {
					mids = append(mids, m)
				}
			}
			for _, m := range mids {
				for _, e2 := range m.edges {
					x := w.nodes[e2.typ+"/"+e2.id]
					if x == nil || m.tainted[e2.param] != "" {
						continue
					}
					def := searchindex.CompartmentDefinition{URL: guideCompartmentURL, Code: x.typ,
						Params: map[string][]string{o.typ: {p + ":" + m.typ + "." + e2.param}}}
					// exp: algún destino de O por p apunta a X/id por e2.param.
					exp := func(n *cNode) tri {
						for _, e := range n.edges {
							if e.param != p {
								continue
							}
							if mm := w.nodes[e.typ+"/"+e.id]; mm != nil && mm.typ == m.typ {
								for _, f := range mm.edges {
									if f.param == e2.param && f.typ == x.typ && f.id == x.id {
										return triYes
									}
								}
							}
						}
						return triNo
					}
					cands := []*cNode{o}
					for _, other := range w.sameTypeWithout(o, p) {
						cands = append(cands, other)
					}
					if x.typ == o.typ && x != o && !slices.Contains(cands, x) {
						// La raíz del compartimento, para la regla implícita de R5.
						cands = append(cands, x)
					}
					for _, n := range cands {
						if n.tainted[p] != "" || (n != o && len(n.edges) > 0 && exp(n) == triYes) {
							continue
						}
						var nodes []*cNode
						nodes = append(nodes, n)
						for _, e := range n.edges {
							if mm := w.nodes[e.typ+"/"+e.id]; mm != nil && e.param == p {
								nodes = append(nodes, mm)
							}
						}
						mem := w.memory(t, nodes...)
						q, err := query.Parse(w.defs, w.x.Unsupported(), n.typ, nil, query.InCompartment(def, x.id))
						if err != nil {
							if errors.Is(err, query.ErrInvalidCompartment) {
								c.cov.skipped["synthetic compartment"]++
								continue
							}
							c.fail("synthetic compartment %v: %v", def.Params, err)
							continue
						}
						got, err := query.Match(w.result(t, n), q, query.Identity(n.typ, n.id), query.WithResources(mem))
						if err != nil {
							c.fail("synthetic compartment %s: %v", n.key(), err)
							continue
						}
						// «A compartment implicitly always includes the resource that
						// is a 'root' of the compartment» (R5 compartmentdefinition,
						// §5.7.4.3): se calcula aquí desde la versión, no con el
						// código que se prueba. R4 y R4B no tienen ese texto.
						implicitRoot := w.v.name == "R5" && n.typ == x.typ && n.id == x.id
						want := exp(n) == triYes || implicitRoot
						if got != want {
							c.fail("synthetic compartment %v %s in %s: Match = %v, the oracle says %v", def.Params, n.key(), x.key(), got, want)
							continue
						}
						count++
						if implicitRoot {
							c.cov.yes["synthetic implicit root"]++
						}
						if want {
							c.cov.yes["synthetic chained compartment"]++
						} else {
							c.cov.no["synthetic chained compartment"]++
						}
					}
				}
			}
		}
	}
}

// containedCases es el tope de contenedores armados por versión.
const containedCases = 1500

// containIn arma el JSON de un contenedor: el de o, con las referencias a tg
// reescritas a `#id` y tg, con ese id, en `contained` (R5 references.html
// §2.1.3.0.10). Es una transformación de texto del JSON: lo que Match tiene que
// seguir lo lee el oráculo del JSON resultante, no de esta función.
//
// decoys son otros recursos contenidos, con otros ids (c0, c2...) y antes y
// después de tg: un resolvedor que ignora el id del fragmento y toma uno
// cualquiera falla el oráculo. Ni o, ni tg ni un señuelo pueden traer su propio
// `contained`: «contained resources SHALL NOT contain additional contained
// resources» (dom-2, resource.html#contained).
func containIn(o, tg *cNode, id string, decoys []*cNode) ([]byte, bool) {
	hasContained := hasContainedKey
	if hasContained(o.in.raw) || hasContained(tg.in.raw) {
		return nil, false
	}
	re := regexp.MustCompile(`("reference"\s*:\s*)"` + regexp.QuoteMeta(tg.typ+"/"+tg.id) + `"`)
	raw := re.ReplaceAll(o.in.raw, []byte(`${1}"#`+id+`"`))
	if bytes.Equal(raw, o.in.raw) {
		return nil, false
	}
	var tgm, om map[string]json.RawMessage
	if json.Unmarshal(tg.in.raw, &tgm) != nil || json.Unmarshal(raw, &om) != nil {
		return nil, false
	}
	tgm["id"] = json.RawMessage(strconv.Quote(id))
	inner, err := json.Marshal(tgm)
	if err != nil {
		return nil, false
	}
	items := []string{string(inner)}
	var decoyRefs []string // dom-3: cada contenido se refiere desde el contenedor
	for i, d := range decoys {
		var dm map[string]json.RawMessage
		if hasContained(d.in.raw) || json.Unmarshal(d.in.raw, &dm) != nil {
			continue
		}
		did := "c" + strconv.Itoa(2*i) // c0, c2, c4: nunca el id del destino
		if did == id {
			did = "d" + did
		}
		dm["id"] = json.RawMessage(strconv.Quote(did))
		b, err := json.Marshal(dm)
		if err != nil {
			continue
		}
		decoyRefs = append(decoyRefs, did)
		if i%2 == 0 {
			items = append([]string{string(b)}, items...) // antes del destino
		} else {
			items = append(items, string(b))
		}
	}
	om["contained"] = json.RawMessage("[" + strings.Join(items, ",") + "]")
	if len(decoyRefs) > 0 {
		// dom-3 (resource.html#contained): un contenido «SHALL be referred to
		// from elsewhere in the resource». Los señuelos se refieren desde una
		// extensión del contenedor, que no es un parámetro de búsqueda: no
		// cambia lo que mide el oráculo.
		var exts []json.RawMessage
		if raw, ok := om["extension"]; ok && json.Unmarshal(raw, &exts) != nil {
			return nil, false
		}
		for _, did := range decoyRefs {
			e, err := json.Marshal(map[string]any{"url": "http://example.org/fhir/decoy", "valueReference": map[string]string{"reference": "#" + did}})
			if err != nil {
				return nil, false
			}
			exts = append(exts, e)
		}
		b, err := json.Marshal(exts)
		if err != nil {
			return nil, false
		}
		om["extension"] = b
	}
	out, err := json.Marshal(om)
	return out, err == nil
}

// hasContainedKey dice si el JSON del recurso trae la clave `contained`,
// leída del JSON decodificado: una clave escapada (`cont\u0061ined`) es la misma
// clave. Un JSON que no se decodifica cuenta como que la trae.
func hasContainedKey(raw []byte) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return true
	}
	_, ok := m["contained"]
	return ok
}

// containedDecoys: hasta dos recursos del tipo de tg, distintos de tg y sin
// `contained` propio, que se eligen según el origen (no siempre los primeros).
func (w *chainWorld) containedDecoys(o, tg *cNode) []*cNode {
	keys := w.byType[tg.typ]
	var out []*cNode
	if len(keys) == 0 {
		return nil
	}
	start := int(crc32.ChecksumIEEE([]byte(o.key()+tg.key()))) % len(keys)
	for i := 0; i < len(keys) && len(out) < 2; i++ {
		n := w.nodes[keys[(start+i)%len(keys)]]
		if n == nil || n == tg || w.dups[n.key()] || n.hasContained() || bytes.Equal(n.in.raw, tg.in.raw) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// containedTargets: los recursos contenidos a los que n se refiere por p, leídos
// del JSON de n con el oráculo de fuente (la referencia `#x` y el elemento
// `contained` con ese id).
func (w *chainWorld) containedTargets(n *cNode, p string) []*cNode {
	sp, ok := paramOf(w.defs, n.typ, p)
	if !ok {
		return nil
	}
	doc, err := fhirpath.NewDocument(n.in.raw)
	if err != nil {
		return nil
	}
	pv, skip := w.rd.read(&oracleResource{in: n.in, doc: doc}, sp, nil)
	if skip != "" {
		return nil
	}
	var top struct {
		Contained []json.RawMessage `json:"contained"`
	}
	if json.Unmarshal(n.in.raw, &top) != nil {
		return nil
	}
	var out []*cNode
	for _, val := range pv.vals {
		if val.ref == nil || val.ref.Kind != searchindex.KindContained || val.ref.ID == "" {
			continue
		}
		for _, raw := range top.Contained {
			var head struct{ ID, ResourceType string }
			if json.Unmarshal(raw, &head) != nil || head.ID != val.ref.ID {
				continue
			}
			out = append(out, &cNode{in: oracleInput{name: n.in.name + "#" + head.ID, rt: head.ResourceType, raw: raw, leaves: w.leavesOf(head.ResourceType, n)},
				typ: head.ResourceType, id: n.key() + "#" + head.ID, tainted: map[string]string{}})
		}
	}
	return out
}

// leavesOf: las hojas del contenido son las de su original (el contenido es una
// copia de él con otro id), guardadas por el nodo que se contuvo.
func (w *chainWorld) leavesOf(typ string, container *cNode) func() leaves {
	if lv := w.contLeaves[container.key()]; lv != nil {
		return lv
	}
	return func() leaves { return leaves{} }
}

// containedSearchCases es el tope de recursos buscados como contenidos, por versión.
const containedSearchCases = 600

// containerOf arma el JSON del contenedor o con los hijos dados en `contained`,
// en ese orden. Ni o ni los hijos pueden traer su propio `contained` (dom-2).
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func containerOf(o *cNode, children ...json.RawMessage) ([]byte, bool) {
	var om map[string]json.RawMessage
	if o.hasContained() || json.Unmarshal(o.in.raw, &om) != nil {
		return nil, false
	}
	items := make([]string, len(children))
	for i, c := range children {
		items[i] = string(c)
	}
	om["contained"] = json.RawMessage("[" + strings.Join(items, ",") + "]")
	b, err := json.Marshal(om)
	return b, err == nil
}

// childOf es el JSON de tg como recurso contenido, con el id dado o sin id.
func childOf(tg *cNode, id string) (json.RawMessage, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(tg.in.raw, &m) != nil {
		return nil, false
	}
	if id == "" {
		delete(m, "id")
	} else {
		m["id"] = json.RawMessage(strconv.Quote(id))
	}
	b, err := json.Marshal(m)
	return b, err == nil
}

// containedSearch (plan 011b, D8): cada recurso tg se arma de nuevo como un
// contenido de otro recurso, con id (`#c1`) y sin id (por posición), junto a
// un contenido de otro tipo; `MatchContained` con `_contained=true` y `both`
// tiene que devolver exactamente ese contenido cuando el oráculo de la fuente
// da sí a una consulta de tg, y ninguno cuando da no. Con `false` no se busca.
// El esperado sale del JSON del contenido con los oráculos de fuente, no de
// Extract. Un segundo contenedor con el mismo `#c1` es otro resultado.
func (c *chainChecker) containedSearch(t *testing.T) {
	w := c.w
	// La población ya está en memoria: con el GC por defecto el pico del proceso
	// crece cientos de MB por los contenedores que se extraen y se sueltan.
	defer debug.SetGCPercent(debug.SetGCPercent(50))
	count := 0
	// Los contenedores solo son el portador de los contenidos: se prefieren los
	// chicos (Extract del contenedor es lo que más cuesta) y solo si no alcanzan
	// se admiten los grandes, así la cobertura de tipos no baja.
	const smallContainer = 3000
	pick := func(tg *cNode, salt string, n int) []*cNode {
		var out []*cNode
		start := int(crc32.ChecksumIEEE([]byte(tg.key() + salt)))
		for pass := 0; pass < 2 && len(out) < n; pass++ {
			for i := 0; i < len(w.order) && len(out) < n; i++ {
				k := w.order[(start+i*7919)%len(w.order)]
				o := w.nodes[k]
				if o != nil && pass == 0 && len(o.in.raw) > smallContainer {
					continue
				}
				if o == nil || slices.Contains(out, o) || o.typ == tg.typ || w.dups[k] || w.v.model.TypeOf(o.typ+".contained") == "" || o.hasContained() || slices.ContainsFunc(out, func(x *cNode) bool { return x.typ == o.typ }) {
					continue
				}
				out = append(out, o)
			}
		}
		return out
	}
	for _, key := range w.order {
		if count >= containedSearchCases {
			break
		}
		tg := w.nodes[key]
		if tg == nil || w.dups[key] || tg.hasContained() {
			continue
		}
		cs := pick(tg, "o", 3)
		if len(cs) < 3 {
			continue
		}
		o, o2, decoy := cs[0], cs[1], cs[2]
		dj, ok := childOf(decoy, "d1")
		if !ok {
			continue
		}
		count++
		if count%50 == 0 {
			runtime.GC() // los contenedores extraídos no se reusan
		}
		idJSON, ok := childOf(tg, "c1")
		if !ok {
			continue
		}
		idChild := &cNode{in: oracleInput{name: tg.in.name + "#c1", rt: tg.typ, raw: idJSON, leaves: tg.in.leaves}, typ: tg.typ, id: tg.id + "~cm", tainted: map[string]string{}}
		for _, variant := range []struct{ id, label string }{{"c1", "by id"}, {"", "by position"}} {
			cj := idJSON // el contenido con id `c1` es el mismo JSON
			if variant.id == "" {
				var ok bool
				if cj, ok = childOf(tg, ""); !ok {
					continue
				}
			}
			child := idChild
			children := []json.RawMessage{dj, cj}
			position := 1
			// Con id: antes del destino; sin id, el destino va primero en el segundo contenedor.
			build := func(o *cNode, first bool) (searchindex.Result, bool) {
				cc := children
				if first {
					cc = []json.RawMessage{cj, dj}
				}
				raw, ok := containerOf(o, cc...)
				if !ok {
					return searchindex.Result{}, false
				}
				r, err := w.x.Extract(o.typ, raw, nil)
				if err != nil {
					t.Fatalf("%s: %v", o.key(), err)
				}
				return r, true
			}
			r1, ok1 := build(o, false)
			var r2 searchindex.Result
			ok2 := true
			if variant.id != "" { // el segundo contenedor, con el mismo `#c1`, solo con id
				r2, ok2 = build(o2, true)
			}
			if !ok1 || !ok2 {
				c.cov.skips["contained search: the container cannot be rebuilt"]++
				continue
			}
			want := func(o *cNode, pos int) query.ContainedRef {
				ref := query.ContainedRef{ContainerType: o.typ, ContainerID: o.id}
				if variant.id != "" {
					ref.ID = variant.id
				} else {
					ref.Position = pos
				}
				return ref
			}
			bucket := "contained search " + variant.label + " " + tg.typ
			// Las consultas de un contenido se generan una vez por recurso (con su id):
			// el contenido sin id las comparte, salvo las de `_id`, que dependen de él.
			picked := w.pickQueries(idChild, 5, tg.key()+variant.label)
			picked = slices.DeleteFunc(picked, func(gq genQuery) bool {
				return variant.id == "" && strings.HasPrefix(gq.params[0].Key, "_id")
			})
			if len(picked) > 4 {
				picked = picked[:4]
			}
			for _, gq := range picked {
				params := append(slices.Clone(gq.params), query.Param{Key: "_contained", Value: "true"})
				base, err := query.Parse(w.defs, w.x.Unsupported(), tg.typ, params, query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)))
				if err != nil {
					c.cov.skipped[bucket]++
					c.cov.skips["contained search: "+errClass(err)]++
					continue
				}
				for _, mode := range []string{"true", "both", "false"} {
					q := base
					q.Contained = query.ContainedMode(mode)
					expected := func(o *cNode, pos int) []query.ContainedRef {
						if gq.exp != triYes || mode == "false" {
							return nil
						}
						return []query.ContainedRef{want(o, pos)}
					}
					for i, cc := range []struct {
						o   *cNode
						r   searchindex.Result
						pos int
					}{{o, r1, position}, {o2, r2, 0}}[:1+boolInt(variant.id != "")] {
						got, err := query.MatchContained(cc.r, q, query.Identity(cc.o.typ, cc.o.id), query.WithResources(query.NewMemoryResources()))
						if errors.Is(err, query.ErrIndeterminate) {
							c.cov.unknown[bucket]++
							continue
						}
						if err != nil {
							c.fail("contained search %s %v: %v", child.key(), params, err)
							continue
						}
						exp := expected(cc.o, cc.pos)
						var refs []query.ContainedRef
						for _, m := range got {
							refs = append(refs, m.ContainedRef)
							if m.Type != tg.typ {
								c.fail("contained search %s: a %s was returned for a %s query", child.key(), m.Type, tg.typ)
							}
						}
						if !slices.Equal(refs, exp) {
							c.fail("contained search %s %v (container %d): got %v, the oracle says %v", child.key(), params, i, refs, exp)
							continue
						}
						if mode == "true" && i == 0 {
							if gq.exp == triYes {
								c.cov.yes[bucket]++
							} else {
								c.cov.no[bucket]++
							}
						}
					}
				}
			}
		}
		// Las consultas del contenido no se guardan: son muchas y no se reusan.
		delete(w.genned, idChild.key())
	}
}

// containedChains (plan 011a, criterio 2, «contenidos incluidos»): cada origen
// de un destino presente por un parámetro se arma de nuevo con ese destino como
// recurso contenido, y la cadena por ese parámetro tiene que seguir el `#id` y
// juzgar al contenido con el veredicto de sus consultas generadas. El servidor
// está vacío: un true solo puede salir del contenido.
func (c *chainChecker) containedChains(t *testing.T) {
	w := c.w
	count := 0
	for _, ok := range w.order {
		if count >= containedCases {
			break
		}
		o := w.nodes[ok]
		byParam := map[string][]cEdge{}
		for _, e := range o.edges {
			byParam[e.param] = append(byParam[e.param], e)
		}
		params := make([]string, 0, len(byParam))
		for p := range byParam {
			params = append(params, p)
		}
		sort.Strings(params)
		for _, p := range params {
			es := byParam[p]
			tg := w.nodes[es[0].typ+"/"+es[0].id]
			if len(es) != 1 || o.tainted[p] != "" || tg == nil || w.dups[tg.key()] {
				continue
			}
			raw, ok := containIn(o, tg, "c1", w.containedDecoys(o, tg))
			if !ok {
				c.cov.skips["contained: the reference cannot be rewritten"]++
				continue
			}
			o2 := &cNode{in: oracleInput{name: o.in.name, rt: o.typ, raw: raw, leaves: o.in.leaves}, typ: o.typ, id: o.id + "~c~" + p, tainted: map[string]string{}}
			w.contLeaves[o2.key()] = tg.in.leaves
			cont := w.containedTargets(o2, p)
			if len(cont) != 1 {
				c.cov.skips["contained: the oracle does not read a contained target"]++
				continue
			}
			count++
			bucket := "contained " + o.typ + "." + p
			mem := w.memory(t)
			for _, q := range w.pickQueries(cont[0], 4, o.key()+p+"c") {
				key, val := q.params[0].Key, q.params[0].Value
				c.run("chain contained", o2, mem, []query.Param{{Key: p + ":" + tg.typ + "." + key, Value: val}}, q.exp, q.codes, bucket)
				c.untyped(o2, tg, mem, p, key, val, q, bucket)
			}
		}
	}
}

// fragmentRewrite (plan 012, D3): reescribe la arista de o hacia tg como una
// referencia a un contenido de OTRO recurso, `H/hid#c1` (R5 references §2.1.3.0.12),
// y arma ese contenedor con tg como su contenido `c1`. Con versioned la referencia
// nombra la versión 1 del contenedor (`H/hid/_history/1#c1`). Devuelve el JSON del
// origen y del contenedor, con ids nuevos para que no choquen con la población.
func fragmentRewrite(o, tg, h *cNode, seq int, versioned bool) (oraw, hraw []byte, hid string, ok bool) {
	if hasContainedKey(o.in.raw) || hasContainedKey(tg.in.raw) || h.hasContained() {
		return nil, nil, "", false
	}
	child, okc := childOf(tg, "c1")
	if !okc {
		return nil, nil, "", false
	}
	hraw, okh := containerOf(h, child)
	if !okh {
		return nil, nil, "", false
	}
	hid = fmt.Sprintf("fh%d", seq)
	var hm map[string]json.RawMessage
	if json.Unmarshal(hraw, &hm) != nil {
		return nil, nil, "", false
	}
	hm["id"] = json.RawMessage(strconv.Quote(hid))
	hraw, err := json.Marshal(hm)
	if err != nil {
		return nil, nil, "", false
	}
	ref := h.typ + "/" + hid
	if versioned {
		ref += "/_history/1"
	}
	re := regexp.MustCompile(`("reference"\s*:\s*)"` + regexp.QuoteMeta(tg.typ+"/"+tg.id) + `"`)
	oraw = re.ReplaceAll(o.in.raw, []byte(`${1}"`+ref+`#c1"`))
	if bytes.Equal(oraw, o.in.raw) {
		return nil, nil, "", false
	}
	var om map[string]json.RawMessage
	if json.Unmarshal(oraw, &om) != nil {
		return nil, nil, "", false
	}
	om["id"] = json.RawMessage(strconv.Quote(fmt.Sprintf("fn%d", seq)))
	oraw, err = json.Marshal(om)
	return oraw, hraw, hid, err == nil
}

// currentWithoutChild es la versión actual (2) del contenedor de una referencia a
// la versión 1: el recurso original, sin el contenido nombrado. Quien lea la actual
// en lugar de la que se nombró no encuentra al hijo.
func (w *chainWorld) currentWithoutChild(t *testing.T, h *cNode, hid string) query.Identified {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(h.in.raw, &m); err != nil {
		t.Fatalf("%s: %v", h.key(), err)
	}
	m["id"] = json.RawMessage(strconv.Quote(hid))
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("%s: %v", h.key(), err)
	}
	r, err := w.x.Extract(h.typ, raw, nil)
	if err != nil {
		t.Fatalf("%s: %v", h.key(), err)
	}
	return query.Identified{Type: h.typ, ID: hid, Version: "2", Result: r}
}

// fragmentHolder: un recurso de la población, distinto de o y de tg, sin
// contenidos propios, que se elige según el origen.
func (w *chainWorld) fragmentHolder(o, tg *cNode) *cNode {
	start := int(crc32.ChecksumIEEE([]byte("holder" + o.key() + tg.key())))
	for i := 0; i < len(w.order) && i < 64; i++ {
		n := w.nodes[w.order[(start+i)%len(w.order)]]
		if n != nil && n != o && n != tg && !w.dups[n.key()] && !n.hasContained() && n.typ != tg.typ && w.v.model.TypeOf(n.typ+".contained") != "" {
			return n
		}
	}
	return nil
}

// fragmentCases es el tope de cadenas por un contenido de otro recurso, por versión.
const fragmentCases = 400

// fragmentChains (plan 012, D3): el destino de una arista se reescribe como
// contenido `c1` de otro recurso del servidor y el origen lo referencia por
// `H/id#c1`. En R5 la cadena sigue al contenido y el esperado sale del JSON del
// contenido con los oráculos de fuente (como containedChains); con la versión 1 del
// contenedor en la mitad de los casos. En R4 y R4B esa forma no se entiende
// (§2.3.0.8) y nada casa. Un parámetro con filtro de tipo (`resolve() is X`) no
// puede tipar al hijo: da indeterminado, que no cuenta.
func (c *chainChecker) fragmentChains(t *testing.T) {
	w := c.w
	r5 := w.v.name == "R5"
	count := 0
	for _, ok := range w.order {
		if count >= fragmentCases {
			break
		}
		o := w.nodes[ok]
		byParam := map[string][]cEdge{}
		for _, e := range o.edges {
			byParam[e.param] = append(byParam[e.param], e)
		}
		params := make([]string, 0, len(byParam))
		for p := range byParam {
			params = append(params, p)
		}
		sort.Strings(params)
		for _, p := range params {
			es := byParam[p]
			tg := w.nodes[es[0].typ+"/"+es[0].id]
			if len(es) != 1 || o.tainted[p] != "" || tg == nil || w.dups[tg.key()] {
				continue
			}
			h := w.fragmentHolder(o, tg)
			if h == nil {
				c.cov.skips["fragment: no container"]++
				continue
			}
			versioned := count%2 == 1
			oraw, hraw, hid, okr := fragmentRewrite(o, tg, h, count, versioned)
			if !okr {
				c.cov.skips["fragment: the reference cannot be rewritten"]++
				continue
			}
			o2 := &cNode{in: oracleInput{name: o.in.name, rt: o.typ, raw: oraw, leaves: o.in.leaves}, typ: o.typ, id: fmt.Sprintf("fn%d", count), tainted: map[string]string{}}
			child, _ := childOf(tg, "c1")
			cont := &cNode{in: oracleInput{name: tg.in.name + "#c1", rt: tg.typ, raw: child, leaves: tg.in.leaves}, typ: tg.typ, id: h.typ + "/" + hid + "#c1", tainted: map[string]string{}}
			hn := &cNode{in: oracleInput{name: h.in.name, rt: h.typ, raw: hraw, leaves: h.in.leaves}, typ: h.typ, id: hid, tainted: map[string]string{}}
			mem := query.NewMemoryResources()
			version := ""
			if versioned {
				version = "1"
			}
			mem.Add(query.Identified{Type: hn.typ, ID: hn.id, Version: version, Result: w.result(t, hn)})
			if versioned {
				mem.Add(w.currentWithoutChild(t, h, hn.id))
			}
			// Señuelo: el destino original, con el mismo id que el contenido nombrado en
			// otra parte, no es el hijo.
			mem.Add(query.Identified{Type: tg.typ, ID: tg.id, Result: w.result(t, tg)})
			count++
			bucket := "fragment " + o.typ + "." + p
			for _, q := range w.pickQueries(cont, 4, o.key()+p+"f") {
				exp := q.exp
				if !r5 {
					exp = triNo
				}
				key, val := q.params[0].Key, q.params[0].Value
				c.run("chain fragment", o2, mem, []query.Param{{Key: p + ":" + tg.typ + "." + key, Value: val}}, exp, q.codes, bucket)
			}
		}
	}
}

const guideCompartmentURL = "http://example.org/fhir/CompartmentDefinition/guide"

// compartmentCandidates: hasta 3 recursos de typ que están en el compartimento
// de pat y hasta 2 que no.
func (w *chainWorld) compartmentCandidates(typ string, pat *cNode, direct func(*cNode, string) bool, rng *rand.Rand) []*cNode {
	var in, out []*cNode
	keys := w.byType[typ]
	if len(keys) == 0 {
		return nil
	}
	for _, f := range w.into[pat.key()] {
		if n := w.nodes[f.from]; n != nil && n.typ == typ && direct(n, pat.id) {
			in = append(in, n)
		}
	}
	if typ == pat.typ && direct(pat, pat.id) {
		in = append(in, pat)
	}
	for i := 0; i < 2 && len(out) < 2; i++ {
		n := w.nodes[keys[rng.Intn(len(keys))]]
		if !direct(n, pat.id) {
			out = append(out, n)
		}
	}
	if len(in) > 3 {
		in = in[:3]
	}
	return append(in, out...)
}

// TestChainOracleImplicitRoot arma a mano una cadena de Patient (a → b → c por
// link) para que el oráculo de compartimentos sintéticos juzgue la raíz
// implícita de R5 (§5.7.4.3), que el corpus no produce: el compartimento de c,
// por la cadena `link:Patient.link`, contiene a c en R5 y no en R4 ni R4B.
func TestChainOracleImplicitRoot(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			w := &chainWorld{v: v, defs: defs, x: newExtractor(t, v), nodes: map[string]*cNode{}, results: map[string]searchindex.Result{}}
			for _, pair := range [][2]string{{"a", "b"}, {"b", "c"}, {"c", ""}} {
				id, to := pair[0], pair[1]
				raw := `{"resourceType":"Patient","id":"` + id + `"`
				n := &cNode{typ: "Patient", id: id, tainted: map[string]string{}}
				if to != "" {
					raw += `,"link":[{"type":"seealso","other":{"reference":"Patient/` + to + `"}}]`
					n.edges = []cEdge{{"link", "Patient", to}}
				}
				n.in = oracleInput{rt: "Patient", raw: []byte(raw + "}")}
				w.nodes[n.key()] = n
				w.order = append(w.order, n.key())
			}
			w.byType = map[string][]string{"Patient": w.order}
			c := chainChecker{t: t, w: w, cov: newChainCoverage()}
			c.chainedCompartments(t)
			if got := c.cov.yes["synthetic implicit root"]; (got > 0) != (v.name == "R5") {
				t.Errorf("implicit root judged %d times in %s", got, v.name)
			}
		})
	}
}

func TestChainOracle(t *testing.T) {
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
			start := time.Now()
			w.load(t, inputs)
			inputs = nil
			runtime.GC()
			edges, withEdges := 0, 0
			for _, n := range w.nodes {
				edges += len(n.edges)
				if len(n.edges) > 0 {
					withEdges++
				}
			}
			t.Logf("%s: %d resources (%d repeated ids dropped), %d local edges from %d resources, read in %s", v.name, len(w.nodes), len(w.dups), edges, withEdges, time.Since(start).Round(time.Millisecond))
			for _, kind := range []string{"chains", "has", "contained", "fragment", "contained search", "compartments"} {
				cov := newChainCoverage()
				c := &chainChecker{t: t, w: w, cov: cov}
				start := time.Now()
				switch kind {
				case "chains":
					c.chains(t)
				case "has":
					c.has(t)
				case "contained":
					c.containedChains(t)
				case "fragment":
					c.fragmentChains(t)
				case "contained search":
					c.containedSearch(t)
				case "compartments":
					c.compartments(t)
					c.chainedCompartments(t)
				}
				reportChainCoverage(t, v.name, kind, cov, time.Since(start))
				y, n := cov.total(cov.yes), cov.total(cov.no)
				if y < chainFloors[v.name][kind][0] || n < chainFloors[v.name][kind][1] {
					t.Errorf("%s %s: %d certified positives and %d certified negatives, the floor is %v", v.name, kind, y, n, chainFloors[v.name][kind])
				}
				runtime.GC()
			}
		})
	}
}

// chainFloors: [positivos, negativos] certificados por versión y clase, de la
// primera medición.
// Medido el 20-12-2026 (R4 / R4B / R5): cadenas 5052/5119/5707 y 5594/5673/6333;
// _has 1070/1080/1288 y 748/756/920; compartimentos (con los 400 sintéticos encadenados) 475/478/561 y 2329/2328/3345.
// Medido el 21-12-2026, `contained` (cadenas por un destino contenido, §6.8 y §6.11, con señuelos y sin destinos que ya tienen `contained`) 3448/3448, 3498/3501 y 3946/3950.
// Medido el 24-12-2026, `contained search` (`MatchContained`, plan 011b D8; 600 recursos por versión, con y sin id): 2191/2587, 2189/2598 y 2184/2611.
// Medido el 26-12-2026, `fragment` (cadenas por `Tipo/id#hijo`, plan 012 D3; 400 contenedores por versión): R4 0/1600, R4B 0/1604 (la forma no se entiende), R5 600/600 (y 396 indeterminadas por los parámetros con filtro de tipo).
// Los pisos son cerca del 80 % de lo medido.
var chainFloors = map[string]map[string][2]int{
	"R4":  {"chains": {4000, 4400}, "has": {850, 600}, "contained": {2800, 2800}, "fragment": {0, 1280}, "contained search": {1750, 2050}, "compartments": {380, 1800}},
	"R4B": {"chains": {4000, 4500}, "has": {850, 600}, "contained": {2850, 2850}, "fragment": {0, 1280}, "contained search": {1750, 2050}, "compartments": {380, 1800}},
	"R5":  {"chains": {4500, 5000}, "has": {1000, 700}, "contained": {3250, 3250}, "fragment": {480, 480}, "contained search": {1750, 2050}, "compartments": {450, 2600}},
}

func reportChainCoverage(t *testing.T, version, kind string, c *chainCoverage, d time.Duration) {
	t.Helper()
	buckets := map[string]bool{}
	for _, m := range []map[string]int{c.yes, c.no, c.unknown, c.skipped} {
		for k := range m {
			buckets[k] = true
		}
	}
	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %d certified positives, %d certified negatives, %d indeterminate, %d rejected by the declaration (%s); untyped judged %d, rejected %d\n",
		version, kind, c.total(c.yes), c.total(c.no), c.total(c.unknown), c.total(c.skipped), d.Round(time.Millisecond), c.untyped, c.typedRejected)
	for _, k := range keys {
		fmt.Fprintf(&b, "  %-45s yes %4d no %4d indeterminate %3d rejected %3d\n", k, c.yes[k], c.no[k], c.unknown[k], c.skipped[k])
	}
	skips := make([]string, 0, len(c.skips))
	for k := range c.skips {
		skips = append(skips, k)
	}
	sort.Strings(skips)
	for _, k := range skips {
		fmt.Fprintf(&b, "  skipped %-60s %d\n", k, c.skips[k])
	}
	t.Log(b.String())
}
