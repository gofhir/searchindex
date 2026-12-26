package query_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// Plan 012, fase 1 (D1+D2): el costo de juzgar `:below` subiendo desde cada
// entrada (lo que hace Match) contra bajar desde la raíz con la consulta
// inversa por niveles (lo que hacía la 011b, reescrito aquí con la API pública
// como referencia de comparación). El presupuesto está escrito en el plan 012,
// §8.4, y lo hace cumplir TestHierarchyUpwardBudget. Los benchmarks informan las
// llamadas al backend (solicitudes y lotes) y el tiempo.

// batchSpy cuenta lo que llega al backend: solicitudes y lotes (una llamada de
// GetMany o ReferencingMany es un lote, un viaje en un servidor sobre SQL).
type batchSpy struct {
	inner         *query.MemoryResources
	getReqs, gets atomic.Int64 // solicitudes de Get y lotes de Get
	refReqs, refs atomic.Int64 // solicitudes de Referencing y lotes
}

func (s *batchSpy) Get(ctx context.Context, rt, id, version string) (query.Found, error) {
	s.getReqs.Add(1)
	s.gets.Add(1)
	return s.inner.Get(ctx, rt, id, version)
}

func (s *batchSpy) Referencing(ctx context.Context, rt, p, tt, tid string, base []string) (query.Referrers, error) {
	s.refReqs.Add(1)
	s.refs.Add(1)
	return s.inner.Referencing(ctx, rt, p, tt, tid, base)
}

func (s *batchSpy) GetMany(ctx context.Context, reqs []query.GetRequest) ([]query.Found, error) {
	s.gets.Add(1)
	s.getReqs.Add(int64(len(reqs)))
	out := make([]query.Found, len(reqs))
	for i, q := range reqs {
		f, err := s.inner.Get(ctx, q.Type, q.ID, q.Version)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

func (s *batchSpy) ReferencingMany(ctx context.Context, reqs []query.ReferencingRequest, base []string) ([]query.Referrers, error) {
	s.refs.Add(1)
	s.refReqs.Add(int64(len(reqs)))
	out := make([]query.Referrers, len(reqs))
	for i, q := range reqs {
		f, err := s.inner.Referencing(ctx, q.ResourceType, q.Param, q.TargetType, q.TargetID, base)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

func (s *batchSpy) reset() {
	s.getReqs.Store(0)
	s.gets.Store(0)
	s.refReqs.Store(0)
	s.refs.Store(0)
}

// reverseBelow es el recorrido hacia abajo de la 011b: por niveles, un lote de
// Referencing por nivel, hasta agotar los hijos. Devuelve los ids alcanzados.
func reverseBelow(ctx context.Context, r query.BatchResources, root string) (map[string]bool, error) {
	members := map[string]bool{root: true}
	frontier := []string{root}
	for len(frontier) > 0 {
		reqs := make([]query.ReferencingRequest, len(frontier))
		for i, id := range frontier {
			reqs[i] = query.ReferencingRequest{ResourceType: "Location", Param: "partof", TargetType: "Location", TargetID: id}
		}
		rs, err := r.ReferencingMany(ctx, reqs, nil)
		if err != nil {
			return nil, err
		}
		frontier = frontier[:0:0]
		for _, got := range rs {
			for _, e := range got.Edges {
				if !members[e.From.ID] {
					members[e.From.ID] = true
					frontier = append(frontier, e.From.ID)
				}
			}
		}
	}
	return members, nil
}

type hierFixture struct {
	name    string
	spy     *batchSpy
	entries []string // ids de las ubicaciones de la entrada juzgada
	root    string
	want    bool // si alguna entrada está debajo de la raíz
	depth   int
	nodes   int // nodos del subárbol de la raíz
	enc     searchindex.Result
	q       query.Query
}

func addLocation(tb testing.TB, e *env, mem *query.MemoryResources, id, parent string) {
	p := ""
	if parent != "" {
		p = partOf("Location/" + parent)
	}
	mem.Add(query.Identified{Type: "Location", ID: id, Result: e.extract(tb, "Location", res("Location", id, p))})
}

// shallowWide: la raíz tiene 30 hijos y cada uno 30 más (931 nodos, 2 niveles);
// otro árbol, `alt`, tiene 30 hijos con una hoja cada uno. Las entradas son tres
// hojas del árbol grande (positivo) o tres hojas de `alt` (negativo: hay que
// subir cada entrada hasta agotarla, y el inverso lee los 931 nodos).
func shallowWide(tb testing.TB, e *env, positive bool) *hierFixture {
	mem := query.NewMemoryResources()
	addLocation(tb, e, mem, "root", "")
	addLocation(tb, e, mem, "alt", "")
	n := 1
	for i := 0; i < 30; i++ {
		mid := fmt.Sprintf("m%d", i)
		addLocation(tb, e, mem, mid, "root")
		n++
		for j := 0; j < 30; j++ {
			addLocation(tb, e, mem, fmt.Sprintf("%s-l%d", mid, j), mid)
			n++
		}
		addLocation(tb, e, mem, fmt.Sprintf("a%d", i), "alt")
		addLocation(tb, e, mem, fmt.Sprintf("a%d-l", i), fmt.Sprintf("a%d", i))
	}
	entries := []string{"m3-l4", "m17-l29", "m29-l0"}
	name := "shallow-wide/positive"
	if !positive {
		entries, name = []string{"a3-l", "a17-l", "a29-l"}, "shallow-wide/negative"
	}
	return finishFixture(tb, e, mem, name, "root", entries, positive, 2, n)
}

// deepShared: una cadena de 12 niveles y una entrada por nivel: todas comparten
// los ancestros. En el positivo se busca por debajo del extremo de la cadena; en
// el negativo, por debajo de una raíz aparte con un solo hijo (el inverso es
// barato y la subida lee toda la cadena).
func deepShared(tb testing.TB, e *env, positive bool) *hierFixture {
	mem := query.NewMemoryResources()
	var entries []string
	for i := 0; i <= 12; i++ {
		id := fmt.Sprintf("d%d", i)
		p := ""
		if i > 0 {
			p = fmt.Sprintf("d%d", i-1)
			entries = append(entries, id)
		}
		addLocation(tb, e, mem, id, p)
	}
	addLocation(tb, e, mem, "z0", "")
	addLocation(tb, e, mem, "z1", "z0")
	if positive {
		return finishFixture(tb, e, mem, "deep-shared/positive", "d0", entries, true, 12, 13)
	}
	return finishFixture(tb, e, mem, "deep-shared/negative", "z0", entries, false, 12, 2)
}

func finishFixture(tb testing.TB, e *env, mem *query.MemoryResources, name, root string, entries []string, want bool, depth, nodes int) *hierFixture {
	locs := ""
	for i, l := range entries {
		if i > 0 {
			locs += ","
		}
		locs += `{"location":{"reference":"Location/` + l + `"}}`
	}
	enc := e.extract(tb, "Encounter", res("Encounter", "e", `"status":"finished","class":{"code":"AMB"},"location":[`+locs+`]`))
	return &hierFixture{name: name, spy: &batchSpy{inner: mem}, entries: entries, root: root, want: want, depth: depth, nodes: nodes, enc: enc,
		q: e.parseQ(tb, "Encounter", nil, "location:below", "Location/"+root)}
}

func (f *hierFixture) upward() (bool, error) {
	return query.Match(f.enc, f.q, query.Identity("Encounter", "e"), query.WithResources(f.spy))
}

func (f *hierFixture) reverse() (bool, error) {
	members, err := reverseBelow(context.Background(), f.spy, f.root)
	if err != nil {
		return false, err
	}
	for _, l := range f.entries {
		if members[l] {
			return true, nil
		}
	}
	return false, nil
}

func hierEnv(tb testing.TB) *env {
	defs, err := definitions.R4()
	if err != nil {
		tb.Fatal(err)
	}
	return envFor(tb, ver{"R4", "R4", definitions.R4}, defs)
}

// Presupuesto de la subida (plan 012 §8.4). Sobre los cuatro fixtures:
//  1. cada nodo se lee a lo más una vez por Match (memoria): solicitudes de Get
//     ≤ entradas × (profundidad + 1);
//  2. lotes de Get ≤ entradas × (profundidad + 1): un lote por nivel y por
//     entrada, como máximo;
//  3. nada de Referencing;
//  4. en el fixture ancho y poco profundo, la subida pide al menos 20 veces menos
//     solicitudes que el recorrido inverso (que lee todo el subárbol), en el
//     positivo y en el negativo.
//
// En el profundo y compartido el inverso puede ser más barato (el subárbol de la
// raíz es chico): el presupuesto allí es el de 1 y 2. El tiempo se mide en
// BenchmarkHierarchy, con el presupuesto de que la subida no pase de 100 µs/op
// con el backend en memoria en los cuatro fixtures; no se hace cumplir en un
// test por el ruido del reloj. Medido el 26-12-2026 (plan 012 §8.4): 1,5 a 40 µs
// la subida; el inverso, 150 ms en el ancho.
func TestHierarchyUpwardBudget(t *testing.T) {
	e := hierEnv(t)
	for _, f := range []*hierFixture{shallowWide(t, e, true), shallowWide(t, e, false), deepShared(t, e, true), deepShared(t, e, false)} {
		f.spy.reset()
		ok, err := f.upward()
		if err != nil || ok != f.want {
			t.Fatalf("%s: %v, %v; want %v", f.name, ok, err, f.want)
		}
		up, upBatches := f.spy.getReqs.Load(), f.spy.gets.Load()
		if f.spy.refReqs.Load() != 0 {
			t.Errorf("%s: the upward walk asked Referencing", f.name)
		}
		f.spy.reset()
		if got, err := f.reverse(); err != nil || got != f.want {
			t.Fatalf("%s reverse: %v, %v; want %v", f.name, got, err, f.want)
		}
		rev, revBatches := f.spy.refReqs.Load(), f.spy.refs.Load()
		t.Logf("%s: upward %d requests in %d batches; reverse %d requests in %d batches (%d nodes below the root, depth %d)",
			f.name, up, upBatches, rev, revBatches, f.nodes, f.depth)
		budget := len(f.entries) * (f.depth + 1)
		if int(up) > budget || int(upBatches) > budget {
			t.Errorf("%s: %d Get requests in %d batches, budget %d each", f.name, up, upBatches, budget)
		}
		if f.name[:12] == "shallow-wide" && up*20 > rev {
			t.Errorf("%s: upward %d requests against %d of the reverse walk: not 20 times fewer", f.name, up, rev)
		}
	}
}

func BenchmarkHierarchy(b *testing.B) {
	e := hierEnv(b)
	for _, f := range []*hierFixture{shallowWide(b, e, true), shallowWide(b, e, false), deepShared(b, e, true), deepShared(b, e, false)} {
		for _, dir := range []struct {
			name string
			run  func() (bool, error)
		}{{"upward", f.upward}, {"reverse", f.reverse}} {
			b.Run(f.name+"/"+dir.name, func(b *testing.B) {
				b.ReportAllocs()
				f.spy.reset()
				for i := 0; i < b.N; i++ {
					if ok, err := dir.run(); err != nil || ok != f.want {
						b.Fatalf("%v, %v", ok, err)
					}
				}
				n := float64(b.N)
				b.ReportMetric(float64(f.spy.getReqs.Load()+f.spy.refReqs.Load())/n, "requests/op")
				b.ReportMetric(float64(f.spy.gets.Load()+f.spy.refs.Load())/n, "batches/op")
			})
		}
	}
}
