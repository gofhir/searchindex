package query_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	r4 "github.com/gofhir/models/r4/v2"
	r4b "github.com/gofhir/models/r4b/v2"
	r5 "github.com/gofhir/models/r5/v2"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
	"github.com/gofhir/searchindex/ucum"
)

// Los ayudantes de los tests de Match: un Extractor real por versión (con la
// forma canónica UCUM) y recursos escritos a mano. Ningún esperado sale de
// correr Match: salen del texto de la especificación que cita cada caso.

// env es un Extractor y las definiciones de una versión.
type env struct {
	v    ver
	defs searchindex.Definitions
	x    *searchindex.Extractor
	ucum searchindex.QuantityCanonicalizer
}

var (
	envMu    sync.Mutex
	envCache = map[string]*env{}
)

// envFor construye, una vez por versión, el Extractor de los tests de Match.
func envFor(t testing.TB, v ver, defs searchindex.Definitions) *env {
	t.Helper()
	envMu.Lock()
	defer envMu.Unlock()
	if e, ok := envCache[v.name]; ok {
		return e
	}
	canon, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	e := &env{v: v, defs: defs, ucum: canon}
	var x *searchindex.Extractor
	switch v.name {
	case "R4":
		x, err = searchindex.New(searchindex.Config{Definitions: defs, Model: r4.FHIRPathModel(), Quantities: canon})
	case "R4B":
		x, err = searchindex.New(searchindex.Config{Definitions: defs, Model: r4b.FHIRPathModel(), Quantities: canon})
	default:
		x, err = searchindex.New(searchindex.Config{Definitions: defs, Model: r5.FHIRPathModel(), Quantities: canon})
	}
	if err != nil {
		t.Fatal(err)
	}
	e.x = x
	envCache[v.name] = e
	return e
}

// extract extrae un recurso con el Extractor real.
func (e *env) extract(t testing.TB, rt, resource string) searchindex.Result {
	t.Helper()
	res, err := e.x.Extract(rt, []byte(resource), time.UTC)
	if err != nil {
		t.Fatalf("Extract %s: %v", rt, err)
	}
	return res
}

// parseQ lee una consulta y falla si Parse falla.
func (e *env) parseQ(t testing.TB, rt string, popts []query.ParseOption, kv ...string) query.Query {
	t.Helper()
	var ps []query.Param
	for i := 0; i+1 < len(kv); i += 2 {
		ps = append(ps, query.Param{Key: kv[i], Value: kv[i+1]})
	}
	opts := append([]query.ParseOption{query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))}, popts...)
	q, err := query.Parse(e.defs, e.x.Unsupported(), rt, ps, opts...)
	if err != nil {
		t.Fatalf("Parse %s %v: %v", rt, kv, err)
	}
	return q
}

// match extrae el recurso, lee la consulta y la evalúa.
func (e *env) match(t testing.TB, rt, resource string, kv ...string) (bool, error) {
	t.Helper()
	return e.matchWith(t, e.extract(t, rt, resource), rt, nil, nil, kv...)
}

func (e *env) matchWith(t testing.TB, res searchindex.Result, rt string, popts []query.ParseOption, mopts []query.MatchOption, kv ...string) (bool, error) {
	t.Helper()
	return query.Match(res, e.parseQ(t, rt, popts, kv...), mopts...)
}

// want comprueba un caso: ok esperado y sin error.
func (e *env) want(t *testing.T, name string, ok bool, rt, resource string, kv ...string) {
	t.Helper()
	got, err := e.match(t, rt, resource, kv...)
	if err != nil || got != ok {
		t.Errorf("%s: %s %v = %v, %v; want %v", name, rt, kv, got, err, ok)
	}
}

// fakeTerminology es la terminología de los tests: hecha a mano, con el
// ValueSet y la jerarquía que se describen aquí, y no desde los packages (cargar
// un CodeSystem de verdad cuesta cientos de MB y los packages de terminología
// no entran al contexto). El contenido es sintético y el test lo dice:
//   - ValueSet http://example.org/fhir/ValueSet/europe-languages: {en, es, fr, en-GB},
//     todos del sistema urn:ietf:bcp:47;
//   - jerarquía: «en» subsume a «en-GB» y a «en-AU», y lo mismo en general, por
//     el prefijo de la etiqueta de idioma (RFC 5646, «range matching»: la misma
//     relación que usa el ejemplo de :code-text, R5 §3.2.1.5.5.3).
type fakeTerminology struct {
	mu          sync.Mutex
	inCalls     int
	subsumeCall int
	err         error
	// failFor es un ValueSet para el que InValueSet falla, mientras los demás responden.
	failFor string
}

const (
	langSystem = "urn:ietf:bcp:47"
	langSetURL = "http://example.org/fhir/ValueSet/europe-languages"
)

func (f *fakeTerminology) InValueSet(_ context.Context, valueSet, system, code string) (bool, error) {
	f.mu.Lock()
	f.inCalls++
	f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	if f.failFor != "" && valueSet == f.failFor {
		return false, errors.New("terminology: value set unavailable")
	}
	if valueSet != langSetURL || system != langSystem {
		return false, nil
	}
	switch code {
	case "en", "es", "fr", "en-GB":
		return true, nil
	}
	return false, nil
}

func (f *fakeTerminology) Subsumes(_ context.Context, system, ancestor, code string) (bool, error) {
	f.mu.Lock()
	f.subsumeCall++
	f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	return system == langSystem && (code == ancestor || strings.HasPrefix(code, ancestor+"-")), nil
}
