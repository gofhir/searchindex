package query_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// _include y _revinclude (plan 011b, D1 y D2; ADR-013). R4 y R4B search.html
// §3.1.1.5.4 («Including other resources in result»), R5 §3.2.1.7.8.1. Cada
// caso cita la sección de la que sale su esperado, escrito a mano.

func obs(id, body string) string {
	return res("Observation", id, `"status":"final","code":{"text":"x"}`+body)
}

func subj(ref string) string { return fmt.Sprintf(`,"subject":{"reference":%q}`, ref) }

func members(refs ...string) string {
	var parts []string
	for _, r := range refs {
		parts = append(parts, fmt.Sprintf(`{"reference":%q}`, r))
	}
	return `,"hasMember":[` + strings.Join(parts, ",") + `]`
}

func link(refs ...string) string {
	var parts []string
	for _, r := range refs {
		parts = append(parts, fmt.Sprintf(`{"other":{"reference":%q},"type":"seealso"}`, r))
	}
	return `"link":[` + strings.Join(parts, ",") + `]`
}

func provenance(id string, targets ...string) string {
	var parts []string
	for _, r := range targets {
		parts = append(parts, fmt.Sprintf(`{"reference":%q}`, r))
	}
	return res("Provenance", id, `"target":[`+strings.Join(parts, ",")+`],"recorded":"2020-01-01T00:00:00Z","agent":[{"who":{"reference":"Practitioner/x"}}]`)
}

// incWorld es un servidor en memoria para Include.
type incWorld struct {
	e     *env
	mem   *query.MemoryResources
	notes []query.Note
	mu    sync.Mutex
}

func newIncWorld(t testing.TB, e *env) *incWorld {
	return &incWorld{e: e, mem: query.NewMemoryResources()}
}

func (w *incWorld) add(t testing.TB, rt, id, version, js string) query.Identified {
	t.Helper()
	r := query.Identified{Type: rt, ID: id, Version: version, Result: w.e.extract(t, rt, js)}
	w.mem.Add(r)
	return r
}

func (w *incWorld) note(n query.Note) { w.mu.Lock(); w.notes = append(w.notes, n); w.mu.Unlock() }

func (w *incWorld) noteKinds() []query.NoteKind {
	var out []query.NoteKind
	for _, n := range w.notes {
		out = append(out, n.Kind)
	}
	return out
}

// include corre Include sobre la página y devuelve los incluidos como Type/id
// (con /version si la tienen), en el orden de salida.
func (w *incWorld) include(t testing.TB, rt string, page []query.Identified, res query.Resources, mopts []query.MatchOption, kv ...string) ([]string, error) {
	t.Helper()
	q := w.e.parseQ(t, rt, nil, kv...)
	if res == nil {
		res = w.mem
	}
	opts := append([]query.MatchOption{query.WithResources(res), query.WithNotes(w.note)}, mopts...)
	got, err := query.Include(context.Background(), q, page, opts...)
	var out []string
	for _, g := range got {
		s := g.Type + "/" + g.ID
		if g.Version != "" {
			s += "/" + g.Version
		}
		out = append(out, s)
	}
	return out, err
}

func eq(t testing.TB, name string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %v, want %v", name, got, want)
	}
}

// R4 §3.1.1.5.4: `MedicationRequest?_include=MedicationRequest:patient` «return
// all the patients that the medication prescriptions in the result set refer
// to»; «if there is no reference, or no matching resource, the resource cannot
// be retrieved (e.g. on a different server), then the resource is omitted, and
// no error is returned». Patient/1 y Group/1 son recursos distintos.
func TestSpecIncludeForward(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "1", "", res("Patient", "1", ""))
		w.add(t, "Group", "1", "", res("Group", "1", `"type":"person","actual":true`))
		o1 := w.add(t, "Observation", "o1", "", obs("o1", subj("Patient/1")))
		o2 := w.add(t, "Observation", "o2", "", obs("o2", subj("Patient/404")))
		o3 := w.add(t, "Observation", "o3", "", obs("o3", subj("http://other.example.org/fhir/Patient/1")))
		o4 := w.add(t, "Observation", "o4", "", obs("o4", subj("Group/1")))
		got, err := w.include(t, "Observation", []query.Identified{o1}, nil, nil, "_include", "Observation:patient")
		eq(t, "a patient", got, []string{"Patient/1"})
		if err != nil {
			t.Fatal(err)
		}
		got, _ = w.include(t, "Observation", []query.Identified{o1, o2, o3}, nil, nil, "_include", "Observation:patient")
		eq(t, "dangling and external are omitted", got, []string{"Patient/1"})
		got, _ = w.include(t, "Observation", []query.Identified{o4}, nil, nil, "_include", "Observation:subject")
		eq(t, "the type is part of the identity", got, []string{"Group/1"})
		got, _ = w.include(t, "Observation", []query.Identified{o4}, nil, nil, "_include", "Observation:subject:Patient")
		eq(t, ":Target filters the referenced type (R4 §3.1.1.5.4, third part)", got, nil)
		got, _ = w.include(t, "Observation", []query.Identified{o1, o4}, nil, nil, "_include", "Observation:subject:Patient")
		eq(t, ":Target keeps the right type", got, []string{"Patient/1"})
		// Una consulta sin directivas no incluye nada.
		got, _ = w.include(t, "Observation", []query.Identified{o1}, nil, nil)
		eq(t, "no directive", got, nil)
	})
}

// R4 §3.1.1.5.4: `_revinclude=Provenance:target` devuelve «all the provenance
// resources that refer to them».
func TestSpecIncludeReverse(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		o1 := w.add(t, "Observation", "o1", "", obs("o1", ""))
		o2 := w.add(t, "Observation", "o2", "", obs("o2", ""))
		w.add(t, "Provenance", "pr1", "", provenance("pr1", "Observation/o1"))
		w.add(t, "Provenance", "pr2", "", provenance("pr2", "Observation/o1", "Observation/o2"))
		w.add(t, "Provenance", "pr3", "", provenance("pr3", "Observation/o9"))
		w.add(t, "Provenance", "pr4", "", provenance("pr4", "http://other.example.org/fhir/Observation/o1"))
		got, err := w.include(t, "Observation", []query.Identified{o1}, nil, nil, "_revinclude", "Provenance:target")
		eq(t, "one observation", got, []string{"Provenance/pr1", "Provenance/pr2"})
		if err != nil {
			t.Fatal(err)
		}
		got, _ = w.include(t, "Observation", []query.Identified{o1, o2}, nil, nil, "_revinclude", "Provenance:target")
		eq(t, "a provenance that refers to both is included once", got, []string{"Provenance/pr1", "Provenance/pr2"})
		got, _ = w.include(t, "Observation", []query.Identified{o2}, nil, nil, "_revinclude", "Provenance:target:Observation")
		eq(t, "the target type", got, []string{"Provenance/pr2"})
	})
}

// R4 §3.1.1.5.4: «The inclusion process can be iterative, if (and only if) the
// modifier :iterate is included»; `Observation?_include=Observation:has-member`
// trae las directamente relacionadas y `_include:iterate` también las
// relacionadas con otras incluidas. R5 §3.2.1.7.8.1: «by default, invoked only
// on the initial results of the search set».
func TestSpecIncludeIterate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		o1 := w.add(t, "Observation", "o1", "", obs("o1", members("Observation/o2")))
		w.add(t, "Observation", "o2", "", obs("o2", members("Observation/o3")))
		w.add(t, "Observation", "o3", "", obs("o3", members("Observation/o4", "Observation/o1", "Observation/o2")))
		w.add(t, "Observation", "o4", "", obs("o4", ""))
		got, err := w.include(t, "Observation", []query.Identified{o1}, nil, nil, "_include", "Observation:has-member")
		eq(t, "directly related only", got, []string{"Observation/o2"})
		if err != nil {
			t.Fatal(err)
		}
		got, _ = w.include(t, "Observation", []query.Identified{o1}, nil, nil, "_include:iterate", "Observation:has-member")
		eq(t, "iterate, with a cycle back to the match and to itself", got, []string{"Observation/o2", "Observation/o3", "Observation/o4"})
		// Con :iterate y sin él en directivas distintas: solo la iterativa se repite.
		got, _ = w.include(t, "Observation", []query.Identified{o1}, nil, nil, "_include", "Observation:has-member", "_include:iterate", "Observation:patient")
		eq(t, "a non-iterative directive does not repeat", got, []string{"Observation/o2"})
		// El orden de la página no cambia el conjunto.
		all := []query.Identified{o1}
		o2m, _ := w.mem.Get(context.Background(), "Observation", "o2", "")
		all = append(all, o2m.Resource)
		a, _ := w.include(t, "Observation", all, nil, nil, "_include:iterate", "Observation:has-member")
		slices.Reverse(all)
		b, _ := w.include(t, "Observation", all, nil, nil, "_include:iterate", "Observation:has-member")
		eq(t, "page order", a, b)
		eq(t, "matches are not repeated", a, []string{"Observation/o3", "Observation/o4"})
	})
}

// R5 §3.2.1.7.8.1, ejemplo: `Observation?_include=Observation:patient&_include:iterate=Patient:link`
// incluye el paciente y, iterando, los enlazados.
func TestSpecIncludeIterateOtherType(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "p1", "", res("Patient", "p1", link("Patient/p2")))
		w.add(t, "Patient", "p2", "", res("Patient", "p2", link("Patient/p1", "Patient/p3")))
		w.add(t, "Patient", "p3", "", res("Patient", "p3", ""))
		o := w.add(t, "Observation", "o1", "", obs("o1", subj("Patient/p1")))
		got, err := w.include(t, "Observation", []query.Identified{o}, nil, nil, "_include", "Observation:patient", "_include:iterate", "Patient:link")
		eq(t, "linked patients", got, []string{"Patient/p1", "Patient/p2", "Patient/p3"})
		if err != nil {
			t.Fatal(err)
		}
		got, _ = w.include(t, "Observation", []query.Identified{o}, nil, nil, "_include", "Observation:patient")
		eq(t, "without iterate", got, []string{"Patient/p1"})
	})
}

// R4 §3.1.1.5.4: «Both _include and _revinclude use the wild card "*" for the
// search parameter name, indicating that any search parameter of type=reference
// be included».
func TestSpecIncludeWildcard(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "p1", "", res("Patient", "p1", ""))
		w.add(t, "Practitioner", "d1", "", res("Practitioner", "d1", ""))
		w.add(t, "Observation", "m1", "", obs("m1", ""))
		o := w.add(t, "Observation", "o1", "", obs("o1", subj("Patient/p1")+`,"performer":[{"reference":"Practitioner/d1"}]`+members("Observation/m1")))
		got, err := w.include(t, "Observation", []query.Identified{o}, nil, nil, "_include", "Observation:*")
		eq(t, "every reference parameter", got, []string{"Observation/m1", "Patient/p1", "Practitioner/d1"})
		if err != nil {
			t.Fatal(err)
		}
		got, _ = w.include(t, "Observation", []query.Identified{o}, nil, nil, "_include", "Observation:*:Patient")
		eq(t, "wildcard with a target type applies to each edge", got, []string{"Patient/p1"})
		w.add(t, "Provenance", "pr1", "", provenance("pr1", "Observation/o1"))
		got, _ = w.include(t, "Observation", []query.Identified{o}, nil, nil, "_revinclude", "Provenance:*")
		eq(t, "reverse wildcard", got, []string{"Provenance/pr1"})
		// R5 §3.2.1.7.8.1: `*` solo es el valor completo («TU»); en R4 y R4B es un error.
		q, err := parse(t, defs, "Observation", "_include", "*")
		switch {
		case isR5(v) && (err != nil || len(q.Includes) != 1):
			t.Errorf("R5 _include=*: %v", err)
		case !isR5(v) && !errors.Is(err, query.ErrInvalidValue):
			t.Errorf("%s _include=*: %v, want ErrInvalidValue", v.name, err)
		}
		if isR5(v) {
			got, _ = w.include(t, "Observation", []query.Identified{o}, nil, nil, "_include", "*")
			eq(t, "R5 _include=*", got, []string{"Observation/m1", "Patient/p1", "Practitioner/d1"})
		}
	})
}

// D1: lo que no se puede leer es un error del parámetro, por parámetro (D4 del
// 010); `:recurse` no está en la especificación; sin :iterate, el origen o el
// destino tiene que ser el tipo buscado.
func TestSpecIncludeParseErrors(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			name, key, value string
			want             error
		}{
			{"recurse is not in the specification", "_include:recurse", "Observation:patient", query.ErrInvalidModifier},
			{"another modifier", "_revinclude:exact", "Provenance:target", query.ErrInvalidModifier},
			{"empty", "_include", "", query.ErrInvalidValue},
			{"a single part", "_include", "Observation", query.ErrInvalidValue},
			{"four parts", "_include", "Observation:patient:Patient:x", query.ErrInvalidValue},
			{"empty target", "_include", "Observation:patient:", query.ErrInvalidValue},
			{"unknown source type", "_include", "Nope:patient", query.ErrInvalidValue},
			{"unknown parameter", "_include", "Observation:nope", query.ErrInvalidValue},
			{"not a reference", "_include", "Observation:code", query.ErrInvalidValue},
			{"values are not separated by commas", "_include", "Observation:patient,Observation:subject", query.ErrInvalidValue},
			{"a target that the parameter does not reference", "_include", "Observation:patient:Location", query.ErrInvalidValue},
			{"include without iterate from another source", "_include", "Patient:link", query.ErrInvalidValue},
			{"include from another source with a parameter the searched type also has", "_include", "Encounter:patient", query.ErrInvalidValue},
			{"revinclude whose parameter cannot reach the searched type", "_revinclude", "Provenance:agent", query.ErrInvalidValue},
			{"revinclude with a target that is not the searched type", "_revinclude", "Provenance:target:Patient", query.ErrInvalidValue},
		} {
			q, err := parse(t, defs, "Observation", c.key, c.value)
			if !errors.Is(err, c.want) || len(q.Includes) != 0 || len(q.Errors) != 1 {
				t.Errorf("%s (%s=%q): %v; includes %d errors %d, want %v", c.name, c.key, c.value, err, len(q.Includes), len(q.Errors), c.want)
			}
		}
		// Con :iterate se admite cualquier tipo.
		for _, c := range []struct{ key, value string }{
			{"_include:iterate", "Patient:link"},
			{"_revinclude:iterate", "Provenance:target:Patient"},
			{"_include:iterate", "Patient:*"},
		} {
			q, err := parse(t, defs, "Observation", c.key, c.value)
			if err != nil || len(q.Includes) != 1 || !q.Includes[0].Iterate {
				t.Errorf("%s=%s: %v %+v", c.key, c.value, err, q.Includes)
			}
		}
		// Cada parámetro termina en Includes o en Errors, con su posición; lo demás sigue.
		q, err := parse(t, defs, "Observation", "_include", "Observation:patient", "_include", "Observation:nope", "code", "x", "_revinclude", "Provenance:target")
		if err == nil || len(q.Includes) != 2 || len(q.Errors) != 1 || q.Errors[0].Pos != 1 || len(q.Filters) != 1 || q.Includes[1].Pos != 3 {
			t.Errorf("mixed: %v %+v", err, q)
		}
		if got := q.Includes[0]; got.Rev || got.Iterate || got.Source != "Observation" || got.Code != "patient" || got.Target != "" || len(got.Params["Observation"]) != 1 {
			t.Errorf("first: %+v", got)
		}
		// Una consulta con errores no se evalúa.
		if _, err := query.Include(context.Background(), q, nil, query.WithResources(query.NewMemoryResources())); !errors.Is(err, query.ErrInvalidQuery) {
			t.Errorf("Include with errors: %v", err)
		}
	})
}

// _include en una cadena, un _has o la fila de un compartimento no filtra al
// destino; en la entrada, mal escrito no se calla.
func TestSpecIncludeIsNotAFilter(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "_include", "Observation:patient", "code", "x")
		if err != nil || len(q.Filters) != 1 || len(q.Includes) != 1 || len(q.Unknown) != 0 {
			t.Errorf("%v %+v", err, q)
		}
		if _, err := parse(t, defs, "Observation", "subject:Patient._include", "Patient:link"); !errors.Is(err, query.ErrInvalidValue) {
			t.Errorf("chain: %v", err)
		}
	})
}

// R5 §3.2.1.7.8.1: «Servers SHOULD resolve _include and _revinclude requests for
// version-specific references by resolving the version named in the reference»;
// R4 §3.1.1.4.13: «the specified version SHOULD be provided».
func TestSpecIncludeVersions(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Patient", "p1", "1", res("Patient", "p1", `"active":false`))
		w.add(t, "Patient", "p1", "2", res("Patient", "p1", `"active":true`))
		o1 := w.add(t, "Observation", "o1", "", obs("o1", subj("Patient/p1/_history/1")))
		o2 := w.add(t, "Observation", "o2", "", obs("o2", subj("Patient/p1")))
		o3 := w.add(t, "Observation", "o3", "", obs("o3", subj("Patient/p1/_history/9")))
		got, _ := w.include(t, "Observation", []query.Identified{o1}, nil, nil, "_include", "Observation:patient")
		eq(t, "the named version", got, []string{"Patient/p1/1"})
		got, _ = w.include(t, "Observation", []query.Identified{o2}, nil, nil, "_include", "Observation:patient")
		eq(t, "the current one", got, []string{"Patient/p1/2"})
		got, _ = w.include(t, "Observation", []query.Identified{o1, o2}, nil, nil, "_include", "Observation:patient")
		eq(t, "two versions of the same resource are two resources", got, []string{"Patient/p1/1", "Patient/p1/2"})
		w.notes = nil
		got, _ = w.include(t, "Observation", []query.Identified{o3}, nil, nil, "_include", "Observation:patient")
		eq(t, "a version that does not exist falls back to the current one", got, []string{"Patient/p1/2"})
		if len(w.notes) != 1 || w.notes[0].Kind != query.NoteVersionFallback || w.notes[0].Version != "9" {
			t.Errorf("fallback note: %+v", w.notes)
		}
		// Una coincidencia sin versión cubre cualquier versión suya: un recurso que
		// se referencia a sí mismo no se incluye aunque Resources dé la versión actual.
		w.add(t, "Patient", "self", "1", res("Patient", "self", link("Patient/self")))
		w.add(t, "Patient", "self", "2", res("Patient", "self", link("Patient/self")))
		got, _ = w.include(t, "Patient", []query.Identified{{Type: "Patient", ID: "self", Result: w.e.extract(t, "Patient", res("Patient", "self", link("Patient/self")))}}, nil, nil, "_include", "Patient:link")
		eq(t, "a match without version is not included again", got, nil)
		// _revinclude: quien nombra otra versión que la del recurso de la página no entra.
		p1 := w.add(t, "Patient", "p1", "3", res("Patient", "p1", ""))
		p1v1 := query.Identified{Type: "Patient", ID: "p1", Version: "1"}
		w.add(t, "Observation", "o4", "", obs("o4", subj("Patient/p1/_history/1")))
		w.add(t, "Observation", "o5", "", obs("o5", subj("Patient/p1")))
		w.add(t, "Observation", "o6", "", obs("o6", subj("Patient/p1/_history/3")))
		got, _ = w.include(t, "Patient", []query.Identified{p1v1}, nil, nil, "_revinclude", "Observation:patient")
		eq(t, "referrers of version 1", got, []string{"Observation/o1", "Observation/o2", "Observation/o4", "Observation/o5"})
		got, _ = w.include(t, "Patient", []query.Identified{p1}, nil, nil, "_revinclude", "Observation:patient")
		eq(t, "referrers of version 3", got, []string{"Observation/o2", "Observation/o5", "Observation/o6"})
	})
}

// R4 §3.1.1.5.4: «It is at the server's discretion how deep to iteratively
// evaluate the inclusions … are not obliged to honor requests»: el tope es
// obligatorio y alcanzarlo se avisa, nunca un corte silencioso. El tope se
// aplica al terminar un nivel, ordenado por tipo, id y versión.
func TestSpecIncludeLimits(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		// Una cadena de observaciones o0 → o1 → … → o6.
		var page query.Identified
		for i := 6; i >= 0; i-- {
			body := ""
			if i < 6 {
				body = members(fmt.Sprintf("Observation/o%d", i+1))
			}
			r := w.add(t, "Observation", fmt.Sprintf("o%d", i), "", obs(fmt.Sprintf("o%d", i), body))
			if i == 0 {
				page = r
			}
		}
		pg := []query.Identified{page}
		got, _ := w.include(t, "Observation", pg, nil, nil, "_include:iterate", "Observation:has-member")
		eq(t, "no limit reached", got, []string{"Observation/o1", "Observation/o2", "Observation/o3", "Observation/o4", "Observation/o5", "Observation/o6"})
		if len(w.notes) != 0 {
			t.Errorf("notes without a limit: %+v", w.notes)
		}
		// Iteraciones: 0 deja solo el primer nivel.
		got, _ = w.include(t, "Observation", pg, nil, []query.MatchOption{query.WithIncludeLimit(0, 100)}, "_include:iterate", "Observation:has-member")
		eq(t, "no iteration beyond the first level", got, []string{"Observation/o1"})
		if !slices.Equal(w.noteKinds(), []query.NoteKind{query.NoteIncludeTruncated}) || w.notes[0].Level != 2 {
			t.Errorf("iteration limit note: %+v", w.notes)
		}
		w.notes = nil
		got, _ = w.include(t, "Observation", pg, nil, []query.MatchOption{query.WithIncludeLimit(2, 100)}, "_include:iterate", "Observation:has-member")
		eq(t, "two more levels", got, []string{"Observation/o1", "Observation/o2", "Observation/o3"})
		if len(w.notes) != 1 || w.notes[0].Kind != query.NoteIncludeTruncated {
			t.Errorf("notes: %+v", w.notes)
		}
		// Un límite que alcanza justo no avisa.
		w.notes = nil
		got, _ = w.include(t, "Observation", pg, nil, []query.MatchOption{query.WithIncludeLimit(5, 6)}, "_include:iterate", "Observation:has-member")
		eq(t, "exact limits", got, []string{"Observation/o1", "Observation/o2", "Observation/o3", "Observation/o4", "Observation/o5", "Observation/o6"})
		if len(w.notes) != 0 {
			t.Errorf("exact limits warned: %+v", w.notes)
		}
		// Recursos: una frontera que excede el cupo se ordena y se corta.
		w.notes = nil
		w.add(t, "Patient", "pa", "", res("Patient", "pa", ""))
		w.add(t, "Patient", "pb", "", res("Patient", "pb", ""))
		w.add(t, "Patient", "pc", "", res("Patient", "pc", ""))
		wide := w.add(t, "Observation", "wide", "", obs("wide", `,"performer":[{"reference":"Patient/pc"},{"reference":"Patient/pa"},{"reference":"Patient/pb"}]`))
		got, _ = w.include(t, "Observation", []query.Identified{wide}, nil, []query.MatchOption{query.WithIncludeLimit(3, 2)}, "_include", "Observation:performer")
		eq(t, "the cap applies after sorting", got, []string{"Patient/pa", "Patient/pb"})
		if len(w.notes) != 1 || w.notes[0].Kind != query.NoteIncludeTruncated {
			t.Errorf("resource limit note: %+v", w.notes)
		}
		// El mismo conjunto con cualquier orden de la página.
		got2, _ := w.include(t, "Observation", []query.Identified{wide}, nil, []query.MatchOption{query.WithIncludeLimit(3, 2)}, "_include", "Observation:performer")
		eq(t, "deterministic", got2, got)
	})
}

// Include necesita Resources; sin él es un error, nunca un conjunto vacío.
func TestSpecIncludeNeedsResources(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Observation", nil, "_include", "Observation:patient")
		page := []query.Identified{{Type: "Observation", ID: "o1", Result: e.extract(t, "Observation", obs("o1", subj("Patient/p")))}}
		if _, err := query.Include(context.Background(), q, page); !errors.Is(err, query.ErrNoResources) {
			t.Errorf("%v", err)
		}
	})
}

// errResources falla en cada llamada: un error de Resources se devuelve.
type errResources struct{ query.Resources }

func (errResources) Get(context.Context, string, string, string) (query.Found, error) {
	return query.Found{}, errors.New("boom")
}

func TestSpecIncludeReturnsResourcesErrors(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		o := w.add(t, "Observation", "o1", "", obs("o1", subj("Patient/p")))
		if _, err := w.include(t, "Observation", []query.Identified{o}, errResources{w.mem}, nil, "_include", "Observation:patient"); err == nil || err.Error() != "boom" {
			t.Errorf("%v", err)
		}
	})
}

// countingResources cuenta las llamadas por lote: lo que en SQL son viajes.
type countingResources struct {
	inner                                 *query.MemoryResources
	mu                                    sync.Mutex
	getMany, refMany, getOne, refOne      int
	canonMany, rcanonMany, canonOne, rone int
	sizes                                 []int
}

func (c *countingResources) Get(ctx context.Context, rt, id, v string) (query.Found, error) {
	c.mu.Lock()
	c.getOne++
	c.mu.Unlock()
	return c.inner.Get(ctx, rt, id, v)
}

func (c *countingResources) Referencing(ctx context.Context, rt, p, tt, tid string, base []string) (query.Referrers, error) {
	c.mu.Lock()
	c.refOne++
	c.mu.Unlock()
	return c.inner.Referencing(ctx, rt, p, tt, tid, base)
}

func (c *countingResources) GetMany(ctx context.Context, reqs []query.GetRequest) ([]query.Found, error) {
	c.mu.Lock()
	c.getMany++
	c.sizes = append(c.sizes, len(reqs))
	c.mu.Unlock()
	out := make([]query.Found, len(reqs))
	for i, r := range reqs {
		f, err := c.inner.Get(ctx, r.Type, r.ID, r.Version)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

func (c *countingResources) ReferencingMany(ctx context.Context, reqs []query.ReferencingRequest, base []string) ([]query.Referrers, error) {
	c.mu.Lock()
	c.refMany++
	c.sizes = append(c.sizes, len(reqs))
	c.mu.Unlock()
	out := make([]query.Referrers, len(reqs))
	for i, r := range reqs {
		f, err := c.inner.Referencing(ctx, r.ResourceType, r.Param, r.TargetType, r.TargetID, base)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

// Los lotes: una llamada por nivel y por parámetro, no una por recurso (D2).
func TestSpecIncludeBatches(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		var page []query.Identified
		for i := 0; i < 20; i++ {
			w.add(t, "Patient", fmt.Sprintf("p%d", i), "", res("Patient", fmt.Sprintf("p%d", i), ""))
			page = append(page, w.add(t, "Observation", fmt.Sprintf("o%d", i), "", obs(fmt.Sprintf("o%d", i), subj(fmt.Sprintf("Patient/p%d", i)))))
			w.add(t, "Provenance", fmt.Sprintf("pr%d", i), "", provenance(fmt.Sprintf("pr%d", i), fmt.Sprintf("Observation/o%d", i)))
		}
		c := &countingResources{inner: w.mem}
		got, err := w.include(t, "Observation", page, c, nil, "_include", "Observation:patient", "_revinclude", "Provenance:target")
		if err != nil || len(got) != 40 {
			t.Fatalf("%d included, %v", len(got), err)
		}
		if c.getMany != 1 || c.refMany != 1 || c.getOne != 0 || c.refOne != 0 {
			t.Errorf("calls: GetMany %d ReferencingMany %d Get %d Referencing %d, want 1, 1, 0, 0", c.getMany, c.refMany, c.getOne, c.refOne)
		}
		if !slices.Equal(c.sizes, []int{20, 20}) {
			t.Errorf("batch sizes %v", c.sizes)
		}
		// Sin la interfaz de lotes, el adaptador usa las unitarias.
		plain := struct{ query.Resources }{w.mem}
		got2, err := w.include(t, "Observation", page, plain, nil, "_include", "Observation:patient", "_revinclude", "Provenance:target")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "adapter", got2, got)
	})
}

// --- canonical -----------------------------------------------------------------

const qURL = "http://example.org/fhir/Questionnaire/q"

func questionnaire(id, version string) string {
	v := ""
	if version != "" {
		v = `,"version":"` + version + `"`
	}
	return res("Questionnaire", id, `"status":"active","url":"`+qURL+`"`+v)
}

func qr(id, canonical string) string {
	return res("QuestionnaireResponse", id, `"status":"completed","questionnaire":"`+canonical+`"`)
}

// R5 references §2.1.3.0.7: una referencia a un canonical «SHOULD first try to
// resolve the reference using the canonical reference»; con una versión parcial
// pueden casar varios y se incluyen todos («it is a matter of policy»: no se
// elige una «última»). R4 y R4B piden la versión igual. Un canonical
// `url|v#frag` apunta a un contenido del recurso `url|v`: se incluye el
// contenedor.
func TestSpecIncludeCanonical(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Questionnaire", "q1", "", questionnaire("q1", "1.2.1"))
		w.add(t, "Questionnaire", "q2", "", questionnaire("q2", "1.2.3-draft"))
		// q3 contiene al Questionnaire `item1`: es el destino de `…|2.0#item1`.
		w.add(t, "Questionnaire", "q3", "", res("Questionnaire", "q3", `"status":"active","url":"`+qURL+`","version":"2.0","contained":[{"resourceType":"Questionnaire","id":"item1","status":"active"}]`))
		w.add(t, "Questionnaire", "other", "", res("Questionnaire", "other", `"status":"active","url":"http://example.org/fhir/Questionnaire/other","version":"1.2.1"`))
		cases := []struct {
			name, ref string
			r4, r5    []string
		}{
			{"every version", qURL, []string{"Questionnaire/q1", "Questionnaire/q2", "Questionnaire/q3"}, []string{"Questionnaire/q1", "Questionnaire/q2", "Questionnaire/q3"}},
			{"the exact version", qURL + "|2.0", []string{"Questionnaire/q3"}, []string{"Questionnaire/q3"}},
			{"a partial version", qURL + "|1.2", nil, []string{"Questionnaire/q1", "Questionnaire/q2"}},
			{"a version that does not exist", qURL + "|3", nil, nil},
			{"a fragment includes the container that has that child", qURL + "|2.0#item1", []string{"Questionnaire/q3"}, []string{"Questionnaire/q3"}},
			{"a fragment the container does not have includes nothing", qURL + "|2.0#nothing", nil, nil},
		}
		for _, c := range cases {
			r := w.add(t, "QuestionnaireResponse", "r", "", qr("r", c.ref))
			got, err := w.include(t, "QuestionnaireResponse", []query.Identified{r}, nil, nil, "_include", "QuestionnaireResponse:questionnaire")
			want := c.r4
			if isR5(v) {
				want = c.r5
			}
			eq(t, c.name, got, want)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		// Un fragmento solo es un contenido: no se incluye nada.
		r := w.add(t, "QuestionnaireResponse", "r", "", qr("r", "#item1"))
		got, _ := w.include(t, "QuestionnaireResponse", []query.Identified{r}, nil, nil, "_include", "QuestionnaireResponse:questionnaire")
		eq(t, "fragment only", got, nil)
		// El destino filtra el tipo hallado.
		r = w.add(t, "QuestionnaireResponse", "r", "", qr("r", qURL+"|2.0"))
		got, _ = w.include(t, "QuestionnaireResponse", []query.Identified{r}, nil, nil, "_include", "QuestionnaireResponse:questionnaire:Questionnaire")
		eq(t, "typed", got, []string{"Questionnaire/q3"})
	})
}

// Sin Canonicals, un canonical no se sigue y se avisa: nunca en silencio (D2).
func TestSpecIncludeCanonicalWithoutSupport(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Questionnaire", "q3", "", questionnaire("q3", "2.0"))
		r := w.add(t, "QuestionnaireResponse", "r", "", qr("r", qURL+"|2.0"))
		plain := struct{ query.Resources }{w.mem}
		got, err := w.include(t, "QuestionnaireResponse", []query.Identified{r}, plain, nil, "_include", "QuestionnaireResponse:questionnaire")
		if err != nil || len(got) != 0 {
			t.Fatalf("%v %v", got, err)
		}
		if len(w.notes) != 1 || w.notes[0].Kind != query.NoteCanonicalNotResolved || w.notes[0].URL != qURL || w.notes[0].Version != "2.0" {
			t.Errorf("notes: %+v", w.notes)
		}
		// Lo mismo en la inversa: el canónico de la página no se puede buscar.
		w.notes = nil
		q3, _ := w.mem.Get(context.Background(), "Questionnaire", "q3", "")
		got, _ = w.include(t, "Questionnaire", []query.Identified{q3.Resource}, plain, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if len(got) != 0 || len(w.notes) != 1 || w.notes[0].Kind != query.NoteCanonicalNotResolved {
			t.Errorf("reverse: %v %+v", got, w.notes)
		}
	})
}

// _revinclude con un canonical: quien referencia al recurso por su URL, sin
// versión o con una que lo cubre; en R5 la versión parcial de la referencia
// cubre a la del recurso.
func TestSpecIncludeCanonicalReverse(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		q121 := w.add(t, "Questionnaire", "q1", "", questionnaire("q1", "1.2.1"))
		w.add(t, "QuestionnaireResponse", "any", "", qr("any", qURL))
		w.add(t, "QuestionnaireResponse", "exact", "", qr("exact", qURL+"|1.2.1"))
		w.add(t, "QuestionnaireResponse", "partial", "", qr("partial", qURL+"|1.2"))
		// `|1.2.1#item` apunta al contenido `item` del recurso, que este no tiene:
		// no es un referente suyo (ver TestSpecRevIncludeCanonicalFragmentNeedsTheContainedChild).
		w.add(t, "QuestionnaireResponse", "fragment", "", qr("fragment", qURL+"|1.2.1#item"))
		w.add(t, "QuestionnaireResponse", "other", "", qr("other", qURL+"|2.0"))
		w.add(t, "QuestionnaireResponse", "elsewhere", "", qr("elsewhere", "http://example.org/fhir/Questionnaire/zzz"))
		got, err := w.include(t, "Questionnaire", []query.Identified{q121}, nil, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		want := []string{"QuestionnaireResponse/any", "QuestionnaireResponse/exact"}
		if isR5(v) {
			want = []string{"QuestionnaireResponse/any", "QuestionnaireResponse/exact", "QuestionnaireResponse/partial"}
		}
		sort.Strings(want)
		eq(t, "referrers by canonical", got, want)
		if err != nil {
			t.Fatal(err)
		}
	})
}

// El destino de un parámetro de _revinclude:iterate lo declara el parámetro (R4
// §3.1.1.5.4): un referente que apunta con él a otro tipo no se incluye.
func TestSpecIncludeReverseIterateKeepsDeclaredTargets(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		org := w.add(t, "Organization", "org1", "", res("Organization", "org1", ""))
		// Observation.specimen solo apunta a un Specimen: este dato no lo cumple.
		w.add(t, "Observation", "bad", "", obs("bad", `,"specimen":{"reference":"Organization/org1"}`))
		w.add(t, "Observation", "good", "", obs("good", `,"performer":[{"reference":"Organization/org1"}]`))
		got, err := w.include(t, "Organization", []query.Identified{org}, nil, nil, "_revinclude:iterate", "Observation:*")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "only the parameters that can reference the page type", got, []string{"Observation/good"})
	})
}

// Un candidato de un canonical solo entra si su tipo es destino del parámetro
// (QuestionnaireResponse.questionnaire apunta a un Questionnaire) y es un tipo
// canónico: un Device con `url` igual (en R5 un uri, una dirección; «Device.url»
// no es un canonical) o un ValueSet con la misma URL no son lo que la
// referencia nombra (R4 §3.1.1.4.13: el destino de un parámetro de referencia
// lo declaran sus `target`; R5 references §2.1.3.0.7). Hallazgo 2 de la ronda 1.
func TestSpecIncludeCanonicalCandidatesAreTargetsOfTheParameter(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Questionnaire", "q1", "", questionnaire("q1", "1.0"))
		w.add(t, "Device", "d", "", res("Device", "d", `"url":"`+qURL+`"`))
		w.add(t, "ValueSet", "vs", "", res("ValueSet", "vs", `"status":"active","url":"`+qURL+`","version":"1.0"`))
		r := w.add(t, "QuestionnaireResponse", "r", "", qr("r", qURL))
		got, err := w.include(t, "QuestionnaireResponse", []query.Identified{r}, nil, nil, "_include", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "only a Questionnaire", got, []string{"Questionnaire/q1"})
		// Un Resources que ignora el filtro de tipos no cambia el resultado: la
		// librería no confía en lo que le devuelven.
		got, _ = w.include(t, "QuestionnaireResponse", []query.Identified{r}, ignoresTypes{w.mem}, nil, "_include", "QuestionnaireResponse:questionnaire")
		eq(t, "an implementation that returns every resource with the url", got, []string{"Questionnaire/q1"})
		// Y el contrato: se le pide con los tipos que el parámetro permite.
		rec := &recordsTypes{ignoresTypes: ignoresTypes{w.mem}}
		w.include(t, "QuestionnaireResponse", []query.Identified{r}, rec, nil, "_include", "QuestionnaireResponse:questionnaire")
		eq(t, "the types asked for", rec.types, []string{"Questionnaire"})
	})
}

// El contrato de Canonicals.ByCanonical: solo recursos de los tipos pedidos; sin
// tipos, sin restricción.
func TestSpecMemoryResourcesByCanonicalHonoursTypes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Questionnaire", "q1", "", questionnaire("q1", "1.0"))
		w.add(t, "Device", "d", "", res("Device", "d", `"url":"`+qURL+`"`))
		ids := func(types []string) []string {
			got, err := w.mem.ByCanonical(context.Background(), qURL, "", false, types)
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, g := range got {
				out = append(out, g.Type+"/"+g.ID)
			}
			return out
		}
		eq(t, "Questionnaire", ids([]string{"Questionnaire"}), []string{"Questionnaire/q1"})
		eq(t, "Device", ids([]string{"Device"}), []string{"Device/d"})
		eq(t, "both", ids([]string{"Device", "Questionnaire"}), []string{"Device/d", "Questionnaire/q1"})
		eq(t, "a type without it", ids([]string{"ValueSet"}), nil)
		eq(t, "no restriction", ids(nil), []string{"Device/d", "Questionnaire/q1"})
	})
}

// recordsReferrers anota los tipos por los que se pregunta en una consulta
// inversa, directa y de canonical.
type recordsReferrers struct {
	*query.MemoryResources
	mu        sync.Mutex
	types     map[string]bool
	canonical int // consultas inversas de canonical
}

func (r *recordsReferrers) see(rt string) { r.mu.Lock(); r.types[rt] = true; r.mu.Unlock() }

func (r *recordsReferrers) Referencing(ctx context.Context, rt, p, tt, tid string, base []string) (query.Referrers, error) {
	r.see(rt)
	return r.MemoryResources.Referencing(ctx, rt, p, tt, tid, base)
}

func (r *recordsReferrers) ReferencingCanonical(ctx context.Context, rt, p, url, version string, partial bool) (query.Referrers, error) {
	r.see(rt)
	r.mu.Lock()
	r.canonical++
	r.mu.Unlock()
	return r.MemoryResources.ReferencingCanonical(ctx, rt, p, url, version, partial)
}

// R5 §3.2.1.7.8.1: `_revinclude=*` incluye los recursos que referencian a los
// de la página por cualquier parámetro de referencia. Un parámetro heredado
// (`_profile`, de Resource) lo tiene cada tipo concreto, también los que no
// declaran ninguno propio (Binary): se consulta por los tipos concretos, no por
// los `base` declarados ni por los abstractos (Resource, DomainResource). R4 y
// R4B no tienen el `*` solo (§3.1.1.5.4). Hallazgo 1 de la ronda 1.
func TestSpecRevIncludeWildcardEnumeratesConcreteTypes(t *testing.T) {
	const sdURL = "http://example.org/fhir/StructureDefinition/sd"
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			t.Skip("`_revinclude=*` alone is only in R5")
		}
		w := newIncWorld(t, envFor(t, v, defs))
		rec := &recordsReferrers{MemoryResources: w.mem, types: map[string]bool{}}
		sd := w.add(t, "StructureDefinition", "sd", "", res("StructureDefinition", "sd",
			`"url":"`+sdURL+`","name":"n","status":"draft","kind":"resource","abstract":false,"type":"Patient"`))
		profiled := `"meta":{"profile":["` + sdURL + `"]}`
		w.add(t, "Binary", "b", "", res("Binary", "b", `"contentType":"text/plain",`+profiled))
		w.add(t, "Observation", "o", "", obs("o", `,`+profiled))
		w.add(t, "Patient", "p", "", res("Patient", "p", profiled))
		w.add(t, "Patient", "other", "", res("Patient", "other", ``))
		got, err := w.include(t, "StructureDefinition", []query.Identified{sd}, rec, nil, "_revinclude", "*")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "every concrete type with the inherited parameter", got, []string{"Binary/b", "Observation/o", "Patient/p"})
		for _, abstract := range []string{"Resource", "DomainResource"} {
			if rec.types[abstract] {
				t.Errorf("asked for referrers of the abstract type %s", abstract)
			}
		}
		for _, concrete := range []string{"Binary", "Observation", "Patient"} {
			if !rec.types[concrete] {
				t.Errorf("never asked for referrers of %s: %v", concrete, rec.types)
			}
		}
		// El mismo recorrido hacia adelante: `_include=*` sigue los parámetros
		// de referencia del tipo buscado, heredados incluidos.
		q := w.e.parseQ(t, "Binary", nil, "_include", "*")
		if len(q.Includes) != 1 || len(q.Includes[0].Params["Binary"]) == 0 {
			t.Errorf("_include=* on Binary follows no inherited parameter: %+v", q.Includes)
		}
	})
}

// En `_revinclude` la consulta inversa de canonical solo se hace para un
// recurso de la página cuyo tipo es canónico: la `url` de un Device (una
// dirección) no es una identidad canónica, aunque `Observation.focus` admita
// un Device como destino (hallazgo 2 de la ronda 1, la inversa).
func TestSpecRevIncludeCanonicalOnlyForCanonicalTypes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		rec := &recordsReferrers{MemoryResources: w.mem, types: map[string]bool{}}
		device := w.add(t, "Device", "d", "", res("Device", "d", `"url":"`+qURL+`"`))
		w.add(t, "Observation", "o", "", obs("o", `,"focus":[{"reference":"Device/d"}]`))
		got, err := w.include(t, "Device", []query.Identified{device}, rec, nil, "_revinclude", "Observation:focus")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "the referrer by reference", got, []string{"Observation/o"})
		if rec.canonical != 0 {
			t.Errorf("%d canonical referrer queries for a Device page", rec.canonical)
		}
		if len(w.notes) != 0 {
			t.Errorf("notes for a resource that has no canonical identity: %+v", w.notes)
		}
		// Con un recurso canónico en la página sí se pregunta.
		q := w.add(t, "Questionnaire", "q1", "", questionnaire("q1", "1.0"))
		w.add(t, "QuestionnaireResponse", "r", "", qr("r", qURL))
		got, _ = w.include(t, "Questionnaire", []query.Identified{q}, rec, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		eq(t, "a canonical page", got, []string{"QuestionnaireResponse/r"})
		if rec.canonical == 0 {
			t.Error("no canonical referrer query for a Questionnaire page")
		}
	})
}

// R4 y R4B references §2.3.0.6, R5 §2.1.3.0.8: «When the target of a canonical
// reference is a contained resource, the canonical reference will have a
// fragment as part of the URL: `valueSet = …/Questionnaire/example|1.0#vs1`.
// This is a reference to the value set with id "vs1" in version 1.0 of the
// identified questionnaire»: el destino es el hijo contenido (el ValueSet), y su
// tipo es el que el parámetro declara; el contenedor puede ser de cualquier
// tipo canónico (aquí un Questionnaire dentro de un ValueSet). Hallazgo 1 de la
// ronda 2: se filtraba el contenedor por los destinos y no se comprobaba el hijo.
func TestSpecIncludeCanonicalFragmentTargetsTheContainedChild(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		body := func(contained string) string {
			return `"status":"active","url":"` + qURL + `","version":"2.0","contained":[` + contained + `]`
		}
		child := `{"resourceType":"Questionnaire","id":"item1","status":"active"}`
		wrong := `{"resourceType":"ValueSet","id":"item1","status":"active"}`
		w.add(t, "Questionnaire", "has-child", "", res("Questionnaire", "has-child", body(child)))
		w.add(t, "ValueSet", "other-type-container", "", res("ValueSet", "other-type-container", body(child)))
		w.add(t, "Questionnaire", "no-child", "", res("Questionnaire", "no-child", body("")))
		w.add(t, "Questionnaire", "wrong-child-type", "", res("Questionnaire", "wrong-child-type", body(wrong)))
		w.add(t, "Questionnaire", "other-id", "", res("Questionnaire", "other-id", body(`{"resourceType":"Questionnaire","id":"zzz","status":"active"}`)))
		r := w.add(t, "QuestionnaireResponse", "r", "", qr("r", qURL+"|2.0#item1"))
		got, err := w.include(t, "QuestionnaireResponse", []query.Identified{r}, nil, nil, "_include", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "containers with the child of the parameter's type", got, []string{"Questionnaire/has-child", "ValueSet/other-type-container"})
		// `:Target` filtra el tipo del hijo, no el del contenedor.
		got, _ = w.include(t, "QuestionnaireResponse", []query.Identified{r}, nil, nil, "_include", "QuestionnaireResponse:questionnaire:Questionnaire")
		eq(t, ":Target is the child's type", got, []string{"Questionnaire/has-child", "ValueSet/other-type-container"})
	})
}

// R5 references §2.1.3.0.12 (R4 y R4B §2.3.0.8): «For a resource that references
// the container, the reference is "#"»: desde un contenido de la página, `#` es
// su contenedor y `_include` lo incluye; `#id` es un hermano, que ya está dentro
// del contenedor, y no se incluye. Hallazgo 7 de la ronda 2.
func TestSpecIncludeFromContainedFollowsTheContainerReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "Organization", "c", "", res("Organization", "c", `"name":"Container"`))
		w.add(t, "Organization", "sib", "", res("Organization", "sib", `"name":"Server sibling"`))
		q := mcQuery(t, e, "Organization", nil, "name", "Child", "_contained", "true", "_include", "Organization:partof")
		js := res("Organization", "c", `"name":"Container","contained":[`+
			`{"resourceType":"Organization","id":"o","name":"Child","partOf":{"reference":"#"}},`+
			`{"resourceType":"Organization","id":"sib","name":"Sibling"},`+
			`{"resourceType":"Organization","id":"p","name":"Child","partOf":{"reference":"#sib"}}]`)
		got, err := matchContained(t, e, js, "Organization", "c", q, query.IdentityVersion("3"))
		if err != nil || len(got) != 2 {
			t.Fatalf("%v, %v", refs(got), err)
		}
		var page []query.Identified
		for _, g := range got {
			page = append(page, g.Identified())
		}
		inc, err := query.Include(context.Background(), q, page, query.WithResources(w.mem))
		if err != nil {
			t.Fatal(err)
		}
		// `#` incluye al contenedor; `#sib` no incluye a Organization/sib del servidor.
		if len(inc) != 1 || inc[0].Type != "Organization" || inc[0].ID != "c" || inc[0].Contained != nil {
			t.Errorf("included %+v; want only the container Organization/c", inc)
		}
	})
}

// R4 y R4B references §2.3.0.6, R5 §2.1.3.0.8: «When the target of a canonical
// reference is a contained resource, the canonical reference will have a
// fragment as part of the URL: `valueSet = …/Questionnaire/example|1.0#vs1`»: el
// destino es el hijo contenido (de un tipo que el parámetro declara) del
// recurso `url|v`. Con `_revinclude`, el referente de `U|v#item` solo lo es del
// contenedor que de verdad contiene `item` de un tipo destino del parámetro.
// Hallazgo 1 de la ronda 3, simétrico del 1 de la ronda 2.
func TestSpecRevIncludeCanonicalFragmentNeedsTheContainedChild(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		withChild := func(id, contained string) query.Identified {
			return w.add(t, "Questionnaire", id, "", res("Questionnaire", id, `"status":"active","url":"`+qURL+`","version":"2.0","contained":[`+contained+`]`))
		}
		good := withChild("good", `{"resourceType":"Questionnaire","id":"item","status":"active"}`)
		none := withChild("none", ``)
		wrongType := withChild("wrong-type", `{"resourceType":"ValueSet","id":"item","status":"active"}`)
		otherID := withChild("other-id", `{"resourceType":"Questionnaire","id":"zzz","status":"active"}`)
		w.add(t, "QuestionnaireResponse", "r", "", qr("r", qURL+"|2.0#item"))
		w.add(t, "QuestionnaireResponse", "plain", "", qr("plain", qURL+"|2.0"))
		run := func(c query.Identified) []string {
			got, err := w.include(t, "Questionnaire", []query.Identified{query.Identified(c)}, nil, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		eq(t, "container with the child", run(good), []string{"QuestionnaireResponse/plain", "QuestionnaireResponse/r"})
		eq(t, "container without children", run(none), []string{"QuestionnaireResponse/plain"})
		eq(t, "child of another type", run(wrongType), []string{"QuestionnaireResponse/plain"})
		eq(t, "child with another id", run(otherID), []string{"QuestionnaireResponse/plain"})
	})
}

// Hallazgo 4 de la ronda 3. La versión de negocio de un canonical se lee del
// índice, del parámetro `version` (R5 canonicalresource.html: `url` y `version`
// son los parámetros de un recurso canónico). El TestPlan de R5 tiene el elemento
// `version` pero ningún SearchParameter `version` (se comprueba contra las
// definiciones embebidas): su índice no la guarda y ni `url|2` ni un
// `_include` por canonical lo encuentran. Pérdida conocida (ADR-013, «Pérdidas
// conocidas»): leerla del JSON no cabe en la regla de que todo sale de los
// parámetros de la especificación. Este test fija el comportamiento actual; la
// especificación esperaría un hallazgo de `TestPlan/tp` en el caso versionado.
func TestKnownLossCanonicalVersionWithoutVersionParameter(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			t.Skip("TestPlan exists only since R5")
		}
		hasParam := func(code string) bool {
			for _, sp := range defs.SearchParameters("TestPlan") {
				if sp.Code == code {
					return true
				}
			}
			return false
		}
		if !hasParam("url") || hasParam("version") {
			t.Fatalf("premise: TestPlan has url=%v version=%v; want url and no version", hasParam("url"), hasParam("version"))
		}
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "TestPlan", "tp", "", res("TestPlan", "tp", `"status":"active","url":"`+qURL+`","version":"2"`))
		w.add(t, "Questionnaire", "q", "", questionnaire("q", "2"))
		ids := func(version string) []string {
			got, err := w.mem.ByCanonical(context.Background(), qURL, version, false, []string{"TestPlan", "Questionnaire"})
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, g := range got {
				out = append(out, g.Type+"/"+g.ID)
			}
			sort.Strings(out)
			return out
		}
		eq(t, "without version both are found", ids(""), []string{"Questionnaire/q", "TestPlan/tp"})
		eq(t, "with the version only the one with the parameter (known loss)", ids("2"), []string{"Questionnaire/q"})
	})
}

// Hallazgo 8 de la ronda 3. R5 references §2.1.3.0.12: «To reference a contained
// resource in a different entry within a Parameters or Bundle (or anywhere
// else), the reference must include the containing resource. E.g.
// Observation/123#pat»: la referencia de otro recurso al contenido `pat` de
// `Observation/123`. `ParseReference` la clasifica como desconocida (una URL con
// fragmento no es una referencia literal) y `Include` no la sigue: no incluye al
// contenedor ni avisa del tipo de referencia. Pérdida conocida (ADR-013,
// «Pérdidas conocidas»): el destino es el hijo contenido de otro recurso, y un
// contenido no tiene identidad en el servidor. Se fija el comportamiento
// actual; la especificación llevaría a incluir `Observation/123`.
func TestKnownLossIncludeReferenceToAnotherContainersContained(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Observation", "123", "", obs("123", `,"contained":[{"resourceType":"Patient","id":"pat"}]`))
		w.add(t, "Patient", "plain", "", res("Patient", "plain", ""))
		r := w.add(t, "Observation", "other", "", obs("other", subj("Observation/123#pat")))
		got, err := w.include(t, "Observation", []query.Identified{r}, nil, nil, "_include", "Observation:subject")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "the container of the referenced contained resource is not included (known loss)", got, nil)
		// Control: una referencia literal a un recurso del servidor sí se incluye.
		r2 := w.add(t, "Observation", "other2", "", obs("other2", subj("Patient/plain")))
		got, _ = w.include(t, "Observation", []query.Identified{r2}, nil, nil, "_include", "Observation:subject")
		eq(t, "control", got, []string{"Patient/plain"})
	})
}

// Hallazgo 5 de la ronda 3. `_revinclude` desde un contenido de la página
// (`_contained=true`): el contenedor que lo referencia por `#id` no se incluye.
// La especificación no lo dice: R5 search §3.2.1.7.8.4 solo trata a `_contained`
// y `_containedType` de las coincidencias (el contenedor o el contenido), y
// references §2.1.3.0.12 deja a `#id` resoluble solo dentro del contenedor; ni
// `_revinclude` (§3.2.1.7.8.1: «follow reverse links» entre recursos) ni
// `_containedType=container` dicen que el contenedor sea el referente inverso de
// su contenido. Sin texto que lo respalde no es una corrección: pérdida conocida
// (ADR-013, «Pérdidas conocidas»), con el comportamiento actual fijado: un
// contenido no tiene identidad en el servidor, ningún otro recurso lo referencia.
func TestKnownLossRevIncludeFromContainedMatchSkipsTheContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		q := mcQuery(t, e, "Organization", nil, "name", "Child", "_contained", "true", "_revinclude", "Organization:partof")
		js := res("Organization", "c", `"name":"Container","contained":[`+
			`{"resourceType":"Organization","id":"o","name":"Child"},`+
			`{"resourceType":"Organization","id":"p","name":"Other","partOf":{"reference":"#o"}}]`)
		w.add(t, "Organization", "c", "", js)
		got, err := matchContained(t, e, js, "Organization", "c", q, query.IdentityVersion("3"))
		if err != nil || len(got) != 1 {
			t.Fatalf("%v, %v", refs(got), err)
		}
		inc, err := query.Include(context.Background(), q, []query.Identified{got[0].Identified()}, query.WithResources(w.mem))
		if err != nil {
			t.Fatal(err)
		}
		if len(inc) != 0 {
			t.Errorf("included %+v; the loss was fixed, update the test and the ADR", inc)
		}
	})
}
