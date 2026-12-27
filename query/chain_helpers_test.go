package query_test

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// Los ayudantes de los tests de la 011a (cadenas, _has, contenidos y
// compartimentos): un servidor en memoria con recursos escritos a mano, juzgados
// con un Extractor real por versión. Ningún esperado sale de correr Match ni de
// MemoryResources: cada caso cita la sección de la especificación de la que sale.

// world es un servidor en memoria y los avisos que Match emitió.
type world struct {
	e     *env
	mem   *query.MemoryResources
	spy   *spyResources
	mu    sync.Mutex
	notes []query.Note
}

func newWorld(t testing.TB, e *env) *world {
	mem := query.NewMemoryResources()
	return &world{e: e, mem: mem, spy: &spyResources{inner: mem}}
}

// add guarda una versión de un recurso (la última de cada id es la actual).
func (w *world) add(t testing.TB, rt, id, version, js string) {
	t.Helper()
	w.mem.Add(query.Identified{Type: rt, ID: id, Version: version, Result: w.e.extract(t, rt, js)})
}

// res arma el JSON de un recurso: su tipo, su id y el cuerpo (sin llaves).
func res(rt, id, body string) string {
	if body != "" {
		body = "," + body
	}
	return fmt.Sprintf(`{"resourceType":%q,"id":%q%s}`, rt, id, body)
}

// match extrae el recurso y lo juzga con Identity, los recursos del mundo y los
// avisos. popts y mopts agregan opciones.
func (w *world) match(t testing.TB, rt, id, js string, popts []query.ParseOption, mopts []query.MatchOption, kv ...string) (bool, error) {
	t.Helper()
	q := w.e.parseQ(t, rt, popts, kv...)
	return w.run(t, w.e.extract(t, rt, js), rt, id, q, mopts...)
}

func (w *world) run(t testing.TB, r searchindex.Result, rt, id string, q query.Query, mopts ...query.MatchOption) (bool, error) {
	t.Helper()
	opts := []query.MatchOption{query.Identity(rt, id), query.WithResources(w.spy),
		query.WithNotes(func(n query.Note) { w.mu.Lock(); w.notes = append(w.notes, n); w.mu.Unlock() })}
	return query.Match(r, q, append(opts, mopts...)...)
}

// want comprueba un caso: el esperado y sin error.
func (w *world) want(t *testing.T, name string, ok bool, rt, id, js string, kv ...string) {
	t.Helper()
	got, err := w.match(t, rt, id, js, nil, nil, kv...)
	if err != nil || got != ok {
		t.Errorf("%s: %s %v = %v, %v; want %v", name, rt, kv, got, err, ok)
	}
}

// spyResources cuenta las llamadas a Resources.
type spyResources struct {
	inner query.Resources
	mu    sync.Mutex
	gets  int
	refs  int
}

func (s *spyResources) Get(ctx context.Context, rt, id, version string) (query.Found, error) {
	s.mu.Lock()
	s.gets++
	s.mu.Unlock()
	return s.inner.Get(ctx, rt, id, version)
}

func (s *spyResources) Referencing(ctx context.Context, rt, param, tt, tid string, base []string) (query.Referrers, error) {
	s.mu.Lock()
	s.refs++
	s.mu.Unlock()
	return s.inner.Referencing(ctx, rt, param, tt, tid, base)
}

func (s *spyResources) calls() (gets, refs int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets, s.refs
}

// incompleteResources responde Referencing con Incomplete, para la completitud
// propagada por Referrers.
type incompleteResources struct{ query.Resources }

func (r incompleteResources) Referencing(ctx context.Context, rt, param, tt, tid string, base []string) (query.Referrers, error) {
	out, err := r.Resources.Referencing(ctx, rt, param, tt, tid, base)
	out.Incomplete = true
	return out, err
}

// familyIs dice si la versión es de la familia R5 (el resto es R4 y R4B).
func isR5(v ver) bool { return v.family == "R5" }

// compartmentDef es una CompartmentDefinition núcleo de la versión.
func compartmentDef(t testing.TB, v ver, name string) searchindex.CompartmentDefinition {
	t.Helper()
	set, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := set.Compartment("http://hl7.org/fhir/CompartmentDefinition/" + name)
	if !ok {
		t.Fatalf("%s: no CompartmentDefinition %s", v.name, name)
	}
	return c
}

// guideDef es una CompartmentDefinition de una guía, hecha a mano: el tipo que
// la define, su canonical y las filas que se dan.
func guideDef(url, code string, rows map[string][]string) searchindex.CompartmentDefinition {
	return searchindex.CompartmentDefinition{URL: url, Code: code, Params: rows}
}

// targetTypes son los tipos de los destinos de una cadena, ordenados.
func targetTypes(f query.Filter) []string {
	var out []string
	if f.Chain != nil {
		for _, t := range f.Chain.Targets {
			out = append(out, t.ResourceType)
		}
	}
	sort.Strings(out)
	return out
}

var _ = definitions.R4

// expectVerdict compara el veredicto de un (match, error) con el esperado.
func expectVerdict(t testing.TB, name string, ok bool, err error, want string) {
	t.Helper()
	if got := verdict(ok, err); got != want {
		t.Errorf("%s: got %s (match=%v, err=%v), want %s", name, got, ok, err, want)
	}
}
