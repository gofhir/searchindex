package query_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Plan 012, fase 2 (D3; ADR-002 enmendada, ADR-014): referencias a un contenido
// de otro recurso. Cada esperado sale del texto de la especificación, escrito a
// mano, nunca de correr el código:
//
//   - R5 references §2.1.3.0.12: «To reference a contained resource in a
//     different entry … the reference must include the containing resource. E.g.
//     Observation/123#pat»; «[type]/[id]/_history/[version]#[containedId]» es
//     válida y «[type]/[id]#[containedId]/_history/[version]» no; un contenido
//     que referencia a su contenedor o a un hermano «must always be a local
//     relative reference (i.e. it must be or start with '#')».
//   - R4 y R4B references §2.3.0.8: «References to contained resources are never
//     resolved outside the container resource»: la forma nueva no se entiende.
//   - R5 search §3.2.1.5.12 (modificador [type]): con `:[type]` el valor es un id
//     y equivale a `Type/id`.
//   - R5 search §3.2.1.7.8.1 («resolving the version named in the reference»).

const (
	peter  = `"contained":[{"resourceType":"Patient","id":"pat","name":[{"family":"Peter"}]}]`
	server = "https://example.org/fhir"
)

func subjType(ref, typ string) string {
	return fmt.Sprintf(`,"subject":{"reference":%q,"type":%q}`, ref, typ)
}

// tryMatch lee y juzga una consulta; invalid dice que Parse la rechazó. R4 y R4B
// rechazan un valor `Tipo/id#frag` (no es un id, una ruta ni una URL absoluta,
// §3.1.1.4.12): es el comportamiento que esta fase no cambia.
func (w *world) tryMatch(t testing.TB, rt, id, js string, popts []query.ParseOption, kv ...string) (got, invalid bool, err error) {
	t.Helper()
	var ps []query.Param
	for i := 0; i+1 < len(kv); i += 2 {
		ps = append(ps, query.Param{Key: kv[i], Value: kv[i+1]})
	}
	opts := append([]query.ParseOption{query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))}, popts...)
	q, perr := query.Parse(w.e.defs, w.e.x.Unsupported(), rt, ps, opts...)
	if perr != nil || len(q.Errors) > 0 {
		return false, true, nil
	}
	got, err = w.run(t, w.e.extract(t, rt, js), rt, id, q)
	return got, false, err
}

// relativeFragment: un valor `Tipo/id#frag` sin esquema: en R4 y R4B no se lee.
func relativeFragment(value string) bool {
	return strings.Contains(value, "#") && !strings.Contains(value, "://")
}

// expect compara un resultado con lo esperado; en R4 y R4B un valor relativo con
// fragmento se rechaza y todo lo demás no casa.
func expect(t testing.TB, v ver, name, value string, got, invalid bool, err error, want bool) {
	t.Helper()
	switch {
	case isR5(v) && invalid, !isR5(v) && invalid != relativeFragment(value):
		t.Errorf("%s: %s: invalid=%v on %s", name, value, invalid, v.name)
	case invalid:
	case err != nil || got != want:
		t.Errorf("%s: %s = %v, %v; want %v", name, value, got, err, want)
	}
}

// fragWorld: Observation/123 con un Patient contenido `pat` (Peter) y el
// recurso `o` que lo referencia desde otra entrada.
func fragWorld(t *testing.T, v ver, defs searchindex.Definitions) *world {
	w := newWorld(t, envFor(t, v, defs))
	w.add(t, "Observation", "123", "", obs("123", ","+peter))
	return w
}

// R5 §2.1.3.0.12: `Observation/123#pat` es el contenido, no el contenedor; las dos
// escrituras (relativa y URL absoluta del servidor) son la misma identidad.
func TestSpecFragmentReferenceMatch(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := fragWorld(t, v, defs)
		base := []query.ParseOption{query.Base(server)}
		run := func(name, entry, value string, want bool, popts []query.ParseOption) {
			t.Helper()
			got, invalid, err := w.tryMatch(t, "Observation", "o", obs("o", subj(entry)), popts, "subject", value)
			expect(t, v, name+" against "+entry, value, got, invalid, err, want)
		}
		r5 := isR5(v) // R4 y R4B no entienden la forma (§2.3.0.8): nada casa
		run("relative both", "Observation/123#pat", "Observation/123#pat", r5, nil)
		run("absolute query, relative entry", "Observation/123#pat", server+"/Observation/123#pat", r5, base)
		run("relative query, absolute entry", server+"/Observation/123#pat", "Observation/123#pat", r5, base)
		run("absolute both", server+"/Observation/123#pat", server+"/Observation/123#pat", r5, base)
		run("absolute without Base is not the relative one", server+"/Observation/123#pat", "Observation/123#pat", false, nil)
		run("absolute external both, literal", "https://other.example/fhir/Observation/123#pat", "https://other.example/fhir/Observation/123#pat", r5, base)
		run("absolute external is not this server", "https://other.example/fhir/Observation/123#pat", "Observation/123#pat", false, base)
		// El destino es el contenido: ni el contenedor ni otro hijo ni otro contenedor.
		run("the container is not the child", "Observation/123#pat", "Observation/123", false, nil)
		run("the child is not the container", "Observation/123", "Observation/123#pat", false, nil)
		run("another child", "Observation/123#pat", "Observation/123#other", false, nil)
		run("another container", "Observation/123#pat", "Observation/124#pat", false, nil)
		run("an id only", "Observation/123#pat", "123", false, nil)
		run("the child id only", "Observation/123#pat", "pat", false, nil)
		// Versiones: una consulta sin versión casa con la referencia relativa
		// versionada (R5 §3.2.1.5.11); con versión, solo con esa.
		run("versioned entry, same version", "Observation/123/_history/2#pat", "Observation/123/_history/2#pat", r5, nil)
		run("versioned entry, unversioned query", "Observation/123/_history/2#pat", "Observation/123#pat", r5, nil)
		run("versioned entry, another version", "Observation/123/_history/2#pat", "Observation/123/_history/3#pat", false, nil)
		run("unversioned entry, versioned query", "Observation/123#pat", "Observation/123/_history/2#pat", false, nil)
		// `#pat/_history/2` es inválida: no es una entrada que alguien pueda nombrar.
		got, invalid, err := w.tryMatch(t, "Observation", "o", obs("o", subj("Observation/123#pat/_history/2")), nil, "subject", "Observation/123#pat")
		expect(t, v, "an invalid entry", "Observation/123#pat", got, invalid, err, false)
	})
}

// R5 search §3.2.1.5.12: con `:[type]` el valor es solo un id y `subject:Patient=pat`
// equivale a `subject=Patient/pat`. Un Patient en `Observation/123#pat` es otra
// identidad: ninguna de las dos escrituras casa, con o sin Resources; solo la
// búsqueda calificada. El parser conserva la regla del id solo.
func TestSpecFragmentTypeModifierIsIDOnly(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := fragWorld(t, v, defs)
		o := obs("o", subjType("Observation/123#pat", "Patient"))
		for _, kv := range [][2]string{{"subject:Patient", "pat"}, {"subject", "Patient/pat"}, {"subject:Location", "123"}, {"subject:Location", "pat"}} {
			got, err := w.match(t, "Observation", "o", o, nil, nil, kv[0], kv[1])
			if err != nil || got {
				t.Errorf("%s=%s with Resources: %v, %v; want false", kv[0], kv[1], got, err)
			}
			// Sin Resources, la misma respuesta (no hace falta leer nada).
			got, err = w.e.matchWith(t, w.e.extract(t, "Observation", o), "Observation", nil, nil, kv[0], kv[1])
			if err != nil || got {
				t.Errorf("%s=%s without Resources: %v, %v; want false", kv[0], kv[1], got, err)
			}
		}
		if gets, refs := w.spy.calls(); gets != 0 || refs != 0 {
			t.Errorf("Resources was called %d/%d times for an id that cannot be the child", gets, refs)
		}
		got, invalid, err := w.tryMatch(t, "Observation", "o", o, nil, "subject", "Observation/123#pat")
		expect(t, v, "the qualified search", "Observation/123#pat", got, invalid, err, true)
		// El valor con tipo no admite una ruta (regla del parser, en las tres versiones).
		ps := []query.Param{{Key: "subject:Patient", Value: "Observation/123#pat"}}
		if q, err := query.Parse(w.e.defs, nil, "Observation", ps); err == nil && len(q.Errors) == 0 {
			t.Errorf("subject:Patient=Observation/123#pat was accepted")
		}
	})
}

// Cadenas (R5 search §3.2.1.6.5, ADR-012): `subject:Patient.name=peter` lee el
// contenedor (con la versión si la nombra) y sigue al contenido.
func TestSpecFragmentChain(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := fragWorld(t, v, defs)
		w.add(t, "Observation", "9", "1", obs("9", `,"contained":[{"resourceType":"Patient","id":"pat","name":[{"family":"Old"}]}]`))
		w.add(t, "Observation", "9", "2", obs("9", `,"contained":[{"resourceType":"Patient","id":"pat","name":[{"family":"New"}]}]`))
		r5 := isR5(v)
		o := func(ref string) string { return obs("o", subj(ref)) }
		w.want(t, "name of the contained child", r5, "Observation", "o", o("Observation/123#pat"), "subject:Patient.name", "peter")
		w.want(t, "another name", false, "Observation", "o", o("Observation/123#pat"), "subject:Patient.name", "paul")
		w.want(t, "untyped chain", r5, "Observation", "o", o("Observation/123#pat"), "subject.name", "peter")
		w.want(t, "the child is a Patient, not a Location", false, "Observation", "o", o("Observation/123#pat"), "subject:Location.name", "peter")
		w.want(t, "a dangling child", false, "Observation", "o", o("Observation/123#nope"), "subject:Patient.name", "peter")
		w.want(t, "a container that does not exist", false, "Observation", "o", o("Observation/404#pat"), "subject:Patient.name", "peter")
		// Con la versión que nombra la referencia (R5 §3.2.1.7.8.1) o la actual.
		w.want(t, "version 1", r5, "Observation", "o", o("Observation/9/_history/1#pat"), "subject:Patient.name", "old")
		w.want(t, "version 1, not the current name", false, "Observation", "o", o("Observation/9/_history/1#pat"), "subject:Patient.name", "new")
		w.want(t, "unversioned is the current one", r5, "Observation", "o", o("Observation/9#pat"), "subject:Patient.name", "new")
		w.want(t, "absolute URL of this server", false, "Observation", "o", o(server+"/Observation/123#pat"), "subject:Patient.name", "peter") // sin Base no es de este servidor
		got, err := w.match(t, "Observation", "o", o(server+"/Observation/123#pat"), []query.ParseOption{query.Base(server)}, nil, "subject:Patient.name", "peter")
		if err != nil || got != r5 {
			t.Errorf("absolute URL with Base: %v, %v; want %v", got, err, r5)
		}
		if !r5 {
			if gets, refs := w.spy.calls(); gets != 0 || refs != 0 {
				t.Errorf("R4/R4B read Resources %d/%d times for a form it does not understand", gets, refs)
			}
			return
		}
		// Sin Resources, no se puede salir del recurso: un error, nunca un false.
		_, err = w.e.matchWith(t, w.e.extract(t, "Observation", o("Observation/123#pat")), "Observation", nil, nil, "subject:Patient.name", "peter")
		if !errors.Is(err, query.ErrNoResources) {
			t.Errorf("without Resources: %v, want ErrNoResources", err)
		}
		// Un contenedor indexado sin sus contenidos no prueba que no haya hijo.
		stale := w.e.extract(t, "Observation", obs("old", ","+peter))
		stale.ContainedIndexed = false
		stale.Contained = nil
		w.mem.Add(query.Identified{Type: "Observation", ID: "old", Result: stale})
		ok, err := w.match(t, "Observation", "o", o("Observation/old#pat"), nil, nil, "subject:Patient.name", "peter")
		if ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("a container indexed without contained resources: %v, %v; want indeterminate", ok, err)
		}
	})
}

// `_include` (R5 search §3.2.1.7.8.1): `Observation/123#pat` incluye al contenedor
// (política de la ADR-012) si el hijo es de un tipo destino del parámetro y de
// `:Target`. Con `Reference.type` se decide sin leer; sin él, leyendo el contenedor.
func TestSpecFragmentInclude(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "Observation", "123", "", obs("123", ","+peter))
		w.add(t, "Observation", "9", "1", obs("9", `,"contained":[{"resourceType":"Patient","id":"pat"}]`))
		w.add(t, "Observation", "9", "2", obs("9", `,"contained":[{"resourceType":"Group","id":"pat"}]`))
		page := func(ref string) []query.Identified {
			return []query.Identified{w.add(t, "Observation", "o", "", obs("o", subj(ref)))}
		}
		typed := func(ref, typ string) []query.Identified {
			return []query.Identified{w.add(t, "Observation", "o", "", obs("o", subjType(ref, typ)))}
		}
		inc := func(p []query.Identified, kv ...string) []string {
			got, err := w.include(t, "Observation", p, nil, nil, kv...)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		inc5 := func(ids ...string) []string {
			if isR5(v) {
				return ids
			}
			return nil
		}
		eq(t, "the container", inc(page("Observation/123#pat"), "_include", "Observation:subject"), inc5("Observation/123"))
		eq(t, "target Patient", inc(page("Observation/123#pat"), "_include", "Observation:subject:Patient"), inc5("Observation/123"))
		eq(t, "target Group, the child is a Patient", inc(page("Observation/123#pat"), "_include", "Observation:subject:Group"), nil)
		eq(t, "Reference.type decides without reading", inc(typed("Observation/123#pat", "Group"), "_include", "Observation:subject:Patient"), nil)
		eq(t, "Reference.type matches", inc(typed("Observation/123#pat", "Patient"), "_include", "Observation:subject:Patient"), inc5("Observation/123"))
		eq(t, "no such child", inc(page("Observation/123#nope"), "_include", "Observation:subject"), nil)
		eq(t, "no such container", inc(page("Observation/404#pat"), "_include", "Observation:subject"), nil)
		// Un hijo de un tipo que el parámetro no declara no cuenta (subject no apunta a Observation).
		eq(t, "a child of another target type", inc(page("Observation/123#pat"), "_include", "Observation:subject:Location"), nil)
		// La versión que nombra la referencia: la 1 tiene un Patient, la 2 un Group.
		eq(t, "version 1 has a Patient", inc(page("Observation/9/_history/1#pat"), "_include", "Observation:subject:Patient"), inc5("Observation/9/1"))
		eq(t, "version 2 has a Group", inc(page("Observation/9/_history/2#pat"), "_include", "Observation:subject:Patient"), nil)
		eq(t, "the page reference to the container is not the child", inc(page("Observation/123"), "_include", "Observation:subject:Patient"), nil)
	})
}

// strictResources cumple exactamente el contrato de Resources de hoy:
// Referencing devuelve a quien referencia `targetType/targetID` y nada más (no
// conoce los contenidos de un recurso).
type strictResources struct {
	items []query.Identified
}

func (s *strictResources) Get(_ context.Context, rt, id, version string) (query.Found, error) {
	for _, r := range s.items {
		if r.Type == rt && r.ID == id {
			return query.Found{Exists: true, Resource: r}, nil
		}
	}
	return query.Found{}, nil
}

func (s *strictResources) Referencing(_ context.Context, rt, param, tt, tid string, _ []string) (query.Referrers, error) {
	out := query.Referrers{Edges: []query.Edge{}}
	for _, r := range s.items {
		if r.Type != rt {
			continue
		}
		for _, e := range r.Result.Index.References[param] {
			if e.Fragment == "" && e.Type == tt && e.ID == tid && e.Kind == searchindex.KindRelative {
				out.Resources = append(out.Resources, r)
				out.Edges = append(out.Edges, query.Edge{From: r, Version: e.Version})
				break
			}
		}
	}
	return out, nil
}

// Pérdida conocida (plan 012, Ajustes v3 y ADR-013): `_revinclude` hacia un
// contenido. `Referencing` pregunta por el tipo y el id del destino; un backend
// que cumple el contrato no devuelve a quien nombra `Observation/123#pat` cuando
// se pregunta por `Observation/123`, y sin una interfaz nueva no hay cómo
// descubrirlo. Este test falla si alguien lo corrige: que actualice la lista.
func TestKnownLossRevIncludeTowardAContainedChild(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		container := query.Identified{Type: "Observation", ID: "123", Result: e.extract(t, "Observation", obs("123", `,"contained":[{"resourceType":"Observation","id":"inner","status":"final","code":{"text":"x"}}]`))}
		referrer := query.Identified{Type: "Observation", ID: "o", Result: e.extract(t, "Observation", obs("o", members("Observation/123#inner")))}
		control := query.Identified{Type: "Observation", ID: "c", Result: e.extract(t, "Observation", obs("c", members("Observation/123")))}
		backends := map[string]query.Resources{"strict": &strictResources{items: []query.Identified{container, referrer, control}}}
		mem := query.NewMemoryResources()
		mem.Add(container)
		mem.Add(referrer)
		mem.Add(control)
		backends["memory"] = mem
		for name, res := range backends {
			q := e.parseQ(t, "Observation", nil, "_revinclude", "Observation:has-member")
			got, err := query.Include(context.Background(), q, []query.Identified{container}, query.WithResources(res))
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, g := range got {
				ids = append(ids, g.Type+"/"+g.ID)
			}
			// Solo el que nombra al contenedor mismo: el que nombra al contenido es la pérdida.
			if !slices.Equal(ids, []string{"Observation/c"}) {
				t.Errorf("%s: %v, want only Observation/c (known loss: Observation/o names the contained child)", name, ids)
			}
		}
	})
}

// MemoryResources.Referencing responde por el recurso: quien nombra al contenido
// (`Observation/123#inner`) no es un referente de `Observation/123` (la pérdida
// conocida de `_revinclude`, ADR-013), y quien nombra al contenedor sí lo es.
func TestSpecMemoryResourcesReferencingSkipsFragmentEntries(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		mem := query.NewMemoryResources()
		mem.Add(query.Identified{Type: "Observation", ID: "o", Result: e.extract(t, "Observation", obs("o", members("Observation/123#inner")))})
		mem.Add(query.Identified{Type: "Observation", ID: "c", Result: e.extract(t, "Observation", obs("c", members("Observation/123")))})
		got, err := mem.Referencing(context.Background(), "Observation", "has-member", "Observation", "123", nil)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range got.Resources {
			ids = append(ids, r.ID)
		}
		if !slices.Equal(ids, []string{"c"}) {
			t.Errorf("referrers %v, want only c", ids)
		}
	})
}

// Jerarquías (R5 §3.2.1.6.3; plan 012 Ajustes v4): `:below` y `:above` con
// `Contenedor/id#hijo` juzgan por el tipo del hijo. Wing contiene el Location
// `room`, que es parte de A101 (BuildingA > A100 > A101).
func TestSpecFragmentHierarchy(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Location", "Wing", "", res("Location", "Wing", `"contained":[{"resourceType":"Location","id":"room","partOf":{"reference":"Location/A101"}},{"resourceType":"Patient","id":"pat"}]`))
		base := []query.ParseOption{query.Base(server)}
		at := func(name, loc, key, value string, want bool) {
			t.Helper()
			got, invalid, err := w.tryMatch(t, "Procedure", "p", procedureAt("p", loc), base, key, value)
			expect(t, v, name+" ["+loc+"]", value, got, invalid, err, want)
		}
		for _, loc := range []string{"Location/Wing#room", server + "/Location/Wing#room"} {
			// below: el hijo sube por A101 → A100 → BuildingA.
			at("below A100", loc, "location:below", "Location/A100", isR5(v))
			at("below the building", loc, "location:below", "Location/BuildingA", isR5(v))
			at("not below another building", loc, "location:below", "Location/BuildingB", false)
			// igualdad exacta, en las dos escrituras del valor
			at("below itself", loc, "location:below", "Location/Wing#room", isR5(v))
			at("below itself, absolute", loc, "location:below", server+"/Location/Wing#room", isR5(v))
			at("above itself", loc, "location:above", "Location/Wing#room", isR5(v))
			// el contenedor no es el hijo ni sube a él
			at("the container is not the child", loc, "location:below", "Location/Wing", false)
		}
		// above: lo que está arriba del hijo
		for _, value := range []string{"Location/Wing#room", server + "/Location/Wing#room"} {
			at("above the child, entry A101", "Location/A101", "location:above", value, isR5(v))
			at("above the child, entry the building", "Location/BuildingA", "location:above", value, isR5(v))
			at("above the child, another building", "Location/BuildingB", "location:above", value, false)
			// nadie cuelga de `room`: A101 es su padre
			at("below the child, entry A101", "Location/A101", "location:below", value, false)
		}
	})
}

// El tipo del hijo manda en la subida (plan 012, D3): `Reference.type` y el tipo
// real del contenido deciden si `Tipo/id#hijo` es un nodo de la jerarquía, no el
// tipo del contenedor; y lo que la entrada ya dice no se lee de otro recurso.
func TestSpecFragmentHierarchyChildTypeDecides(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		// Y tiene dos contenidos con el mismo padre A101: `loc` es un Location
		// y `org` es un Organization.
		w.add(t, "Location", "Y", "", res("Location", "Y", `"contained":[`+
			`{"resourceType":"Location","id":"loc","partOf":{"reference":"Location/A101"}},`+
			`{"resourceType":"Organization","id":"org","partOf":{"reference":"Location/A101"}}]`))
		partOfTyped := func(ref, typ string) string {
			if typ == "" {
				return `"partOf":{"reference":"` + ref + `"}`
			}
			return `"partOf":{"reference":"` + ref + `","type":"` + typ + `"}`
		}
		w.add(t, "Location", "RLoc", "", res("Location", "RLoc", partOfTyped("Location/Y#loc", "")))
		w.add(t, "Location", "ROrg", "", res("Location", "ROrg", partOfTyped("Location/Y#org", "")))
		w.add(t, "Location", "RTyped", "", res("Location", "RTyped", partOfTyped("Location/Y#loc", "Organization")))
		w.add(t, "Location", "RSame", "", res("Location", "RSame", partOfTyped("Location/Y#loc", "Location")))
		// R5 §2.1.3.0.12: el contenido de Y que es un Location sube a A101; el que es
		// un Organization no es un nodo de esta jerarquía (R4 y R4B no entienden la forma).
		want := func(b bool) []string {
			if isR5(v) && b {
				return []string{"true"}
			}
			return []string{"false"}
		}
		eq(t, "a Location child climbs", verdicts(t, w, "location:below", "Location/A101", "Location/RLoc"), want(true))
		eq(t, "an Organization child is not in the hierarchy", verdicts(t, w, "location:below", "Location/A101", "Location/ROrg"), want(false))
		eq(t, "Reference.type says Organization, so it is not read as a Location", verdicts(t, w, "location:below", "Location/A101", "Location/RTyped"), want(false))
		eq(t, "Reference.type agrees with the child", verdicts(t, w, "location:below", "Location/A101", "Location/RSame"), want(true))
		if !isR5(v) {
			return
		}
		// Con un solo destino (Procedure.location) la igualdad se decide sin leer el
		// contenedor: sin Resources no hay error.
		r := w.e.extract(t, "Procedure", procedureAt("p", "Location/Y#loc"))
		got, err := w.e.matchWith(t, r, "Procedure", nil, nil, "location:below", "Location/Y#loc")
		if err != nil || !got {
			t.Errorf("exact match of a fragment without Resources: %v, %v; want true", got, err)
		}
	})
}

// Un parámetro con varios destinos (Observation.subject): el hijo decide la
// elegibilidad, con `Reference.type` o leyendo el contenedor; un contenedor de un
// tipo que no es jerarquía puede tener un hijo que sí lo es.
func TestSpecFragmentHierarchyMultiTarget(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Observation", "123", "", obs("123", `,"contained":[{"resourceType":"Location","id":"loc","partOf":{"reference":"Location/A101"}},{"resourceType":"Patient","id":"pat"}]`))
		r5 := isR5(v)
		base := []query.ParseOption{query.Base(server)}
		check := func(name, subject, key, value string, want bool, reads func(int) bool) {
			t.Helper()
			before, _ := w.spy.calls()
			got, invalid, err := w.tryMatch(t, "Observation", "o", obs("o", subject), base, key, value)
			after, _ := w.spy.calls()
			expect(t, v, name, value, got, invalid, err, want)
			if r5 && reads != nil && !reads(after-before) {
				t.Errorf("%s: %d reads of Resources", name, after-before)
			}
		}
		noReads := func(n int) bool { return n == 0 }
		child := subjType("Observation/123#loc", "Location")
		unknown := subj("Observation/123#loc")
		// El hijo es un Location que sube a A100 (R5); el contenedor es un Observation.
		check("typed child below A100", child, "subject:below", "Location/A100", r5, nil)
		check("untyped child below A100 (the container is read)", unknown, "subject:below", "Location/A100", r5, nil)
		check("absolute entry, the container is not a hierarchy type", subjType(server+"/Observation/123#loc", "Location"), "subject:below", "Location/A100", r5, nil)
		check("absolute query on the child", child, "subject:below", server+"/Observation/123#loc", r5, nil)
		check("relative query on the child", child, "subject:below", "Observation/123#loc", r5, nil)
		check("above the child", subj("Location/A100"), "subject:above", "Observation/123#loc", r5, nil)
		// El hijo es un Patient: no es elegible, con o sin tipo; con tipo no se lee nada.
		patient := subjType("Observation/123#pat", "Patient")
		check("a Patient child, typed", patient, "subject:below", "Location/A100", false, noReads)
		check("a Patient child, typed, equal", patient, "subject:below", "Observation/123#pat", false, noReads)
		check("a Patient child, untyped", subj("Observation/123#pat"), "subject:below", "Location/A100", false, nil)
		check("a Patient child, untyped, equal", subj("Observation/123#pat"), "subject:below", "Observation/123#pat", false, nil)
		// Controles: una entrada del servidor no cambia.
		check("control: a Location of the server", subj("Location/A101"), "subject:below", "Location/BuildingA", true, nil)
		check("control: an Observation is not a hierarchy member", subj("Observation/123"), "subject:below", "Location/BuildingA", false, nil)
		// Parse: `subject:below=Observation/123` (un tipo que no es jerarquía) sigue
		// siendo inválido; con fragmento el tipo es el del hijo, que no se conoce.
		parses := func(value string) bool {
			q, err := query.Parse(w.e.defs, nil, "Observation", []query.Param{{Key: "subject:below", Value: value}})
			return err == nil && len(q.Errors) == 0
		}
		if parses("Observation/123") {
			t.Errorf("subject:below=Observation/123 was accepted")
		}
		if got := parses("Observation/123#loc"); got != r5 {
			t.Errorf("subject:below=Observation/123#loc accepted=%v, want %v", got, r5)
		}
	})
}

// R5 §2.1.3.0.12: un contenido que referencia a un hermano o a su contenedor debe
// escribir `#`/`#id`; una referencia calificada (`Location/R#up`) no se resuelve.
func TestSpecFragmentQualifiedFromContainedIsInvalid(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		contained := func(wardPartOf string) string {
			return res("Location", "R", `"partOf":{"reference":"#ward"},"contained":[`+
				`{"resourceType":"Location","id":"ward","partOf":{"reference":"`+wardPartOf+`"}},`+
				`{"resourceType":"Location","id":"up","partOf":{"reference":"Location/A101"}}]`)
		}
		w.add(t, "Location", "R", "", contained("#up"))
		eq(t, "local sibling reference", verdicts(t, w, "location:below", "Location/A101", "Location/R"), []string{"true"})
		w.add(t, "Location", "R", "", contained("Location/R#up"))
		eq(t, "a qualified reference to a sibling is invalid", verdicts(t, w, "location:below", "Location/A101", "Location/R"), []string{"false"})
		w.add(t, "Location", "R", "", contained("https://example.org/fhir/Location/R#up"))
		got, err := w.match(t, "Procedure", "p", procedureAt("p", "Location/R"), []query.ParseOption{query.Base(server)}, nil, "location:below", "Location/A101")
		if err != nil || got {
			t.Errorf("an absolute reference to a sibling is invalid: %v, %v", got, err)
		}
	})
}

// R5 references §2.1.3.0.12: un contenido que referencia a su contenedor «must
// always be a local relative reference (i.e. it must be or start with '#')»: la
// forma calificada `Location/R` no se resuelve al contenedor. R4 y R4B (§2.3.0.8)
// no tienen esa regla y `Location/R` es una referencia al recurso, que se sigue.
func TestSpecFragmentQualifiedChainFromContainedToItsContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		body := `"name":"Rname","partOf":{"reference":"#ward"},"contained":[` +
			`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/R"}}]`
		w.add(t, "Location", "R", "", res("Location", "R", body))
		want := true // R4 y R4B: el contenido apunta a R, y R se llama Rname
		if v.family == "R5" {
			want = false
		}
		got, err := w.match(t, "Location", "R", res("Location", "R", body), nil, nil, "partof:Location.partof:Location.name", "Rname")
		if err != nil || got != want {
			t.Errorf("%s: got %v, %v; want %v", v.name, got, err, want)
		}
	})
}

// R5 references §2.1.3.0.12: un contenido de la página que referencia a su
// contenedor por la forma calificada (`Observation/c`) no lo incluye con `_include`:
// debe escribir `#`. R4 y R4B no tienen la regla y es una referencia al recurso.
func TestSpecFragmentIncludeQualifiedFromContainedToItsContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		q := mcQuery(t, e, "Observation", nil, "status", "amended", "_contained", "true", "_include", "Observation:has-member")
		js := res("Observation", "c", `"status":"final","code":{"text":"x"},"contained":[`+
			`{"resourceType":"Observation","id":"inner","status":"amended","code":{"text":"x"},"hasMember":[{"reference":"Observation/c"}]}]`)
		w.add(t, "Observation", "c", "", js)
		got, err := matchContained(t, e, js, "Observation", "c", q, query.IdentityVersion("3"))
		if err != nil || len(got) != 1 {
			t.Fatalf("%v, %v", refs(got), err)
		}
		inc, err := query.Include(context.Background(), q, []query.Identified{got[0].Identified()}, query.WithResources(w.mem))
		if err != nil {
			t.Fatal(err)
		}
		if want := !isR5(v); (len(inc) == 1) != want || len(inc) > 1 {
			t.Errorf("%s: included %d resources; the container is included only outside R5", v.name, len(inc))
		}
	})
}

// `_sort` (plan 012, Ajustes v4): la clave de una referencia literal con
// fragmento es la URL completa; dos hermanos no colapsan y un Result escrito antes
// (KindUnknown con la URL entera) da la misma clave que el que se reextrae.
func TestSpecFragmentSortKey(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Observation", nil, "_sort", "subject")
		key := func(r searchindex.Result) string {
			ks := q.SortKeys(r)
			if len(ks) != 1 || len(ks[0].Columns) != 2 {
				t.Fatalf("keys %+v", ks)
			}
			return ks[0].Columns[1].Text
		}
		a := e.extract(t, "Observation", obs("a", subj("Observation/123#pat")))
		b := e.extract(t, "Observation", obs("b", subj("Observation/123#other")))
		if ka, kb := key(a), key(b); ka != "Observation/123#pat" || kb != "Observation/123#other" {
			t.Errorf("keys %q, %q; want the whole URL", ka, kb)
		}
		// Un Result escrito por la versión anterior.
		oldRes := a
		oldRes.Index.References = map[string][]searchindex.Reference{"subject": {{Kind: searchindex.KindUnknown, URL: "Observation/123#pat"}}}
		if key(oldRes) != key(a) {
			t.Errorf("old Result key %q, re-extracted %q", key(oldRes), key(a))
		}
		// Sin fragmento la clave sigue siendo Tipo/id.
		c := e.extract(t, "Observation", obs("c", subj("Observation/123/_history/2")))
		if k := key(c); k != "Observation/123" {
			t.Errorf("control key %q", k)
		}
	})
}

// Un Result viejo (KindUnknown) sigue sin casar, sin error, y uno nuevo
// serializado y leído de vuelta casa igual.
func TestSpecFragmentOldAndNewResults(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := fragWorld(t, v, defs)
		fresh := w.e.extract(t, "Observation", obs("o", subj("Observation/123#pat")))
		old := fresh
		old.Index.References = map[string][]searchindex.Reference{"subject": {{Kind: searchindex.KindUnknown, URL: "Observation/123#pat"}}}
		b, err := json.Marshal(fresh)
		if err != nil {
			t.Fatal(err)
		}
		var back searchindex.Result
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		for name, r := range map[string]searchindex.Result{"fresh": fresh, "round trip": back, "old": old} {
			want := isR5(v) && name != "old"
			if !isR5(v) {
				if _, err := query.Parse(w.e.defs, nil, "Observation", []query.Param{{Key: "subject", Value: "Observation/123#pat"}}); err == nil {
					t.Errorf("%s: R4 accepted a relative value with a fragment", name)
				}
				continue
			}
			got, err := w.run(t, r, "Observation", "o", w.e.parseQ(t, "Observation", nil, "subject", "Observation/123#pat"))
			if err != nil || got != want {
				t.Errorf("%s: %v, %v; want %v", name, got, err, want)
			}
		}
	})
}

// La raíz `Location/room` es un Location, sea cual sea el contenedor de la
// entrada (R5 references §2.1.3.0.12 y search §3.2.1.6.3).
func TestSpecFragmentHierarchyRootType(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Observation", "box", "", obs("box", `,"contained":[{"resourceType":"Location","id":"ward"}]`))
		w.add(t, "Location", "room", "", res("Location", "room", partOf("Observation/box#ward")))
		js := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"location":{"reference":"Observation/box#ward","type":"Location"}`)
		ok, err := w.match(t, "Procedure", "p", js, nil, nil, "location:above", "Location/room")
		expectVerdict(t, "above room", ok, err, "true")

		w.add(t, "Location", "box", "", res("Location", "box", `"contained":[{"resourceType":"Location","id":"ward"}]`))
		w.add(t, "Location", "room2", "", res("Location", "room2", partOf("Location/box#ward")))
		js = res("Procedure", "p2", `"status":"completed","subject":{"reference":"Patient/p"},"location":{"reference":"Location/box#ward"}`)
		ok, err = w.match(t, "Procedure", "p2", js, nil, nil, "location:above", "Location/room2")
		expectVerdict(t, "control: container of the root's type", ok, err, "true")
	})
}

// `Observation/box#ward` y `Encounter/box#ward` son recursos distintos (R5
// references §2.1.3.0.12): la memoria de subidas no los confunde.
func TestSpecFragmentHierarchyMemoKeepsContainerType(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "top", "", res("Location", "top", ""))
		w.add(t, "Observation", "box", "", obs("box", `,"contained":[{"resourceType":"Location","id":"ward"}]`))
		w.add(t, "Encounter", "box", "", res("Encounter", "box", `"status":"completed","contained":[{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/top"}}]`))
		loc := func(refs ...string) string {
			s := ""
			for i, r := range refs {
				if i > 0 {
					s += ","
				}
				s += `{"location":{"reference":"` + r + `","type":"Location"}}`
			}
			return res("Encounter", "e", `"status":"completed","location":[`+s+`]`)
		}
		for _, c := range []struct {
			name string
			refs []string
		}{
			{"control: only the child of Encounter", []string{"Encounter/box#ward"}},
			{"Observation first", []string{"Observation/box#ward", "Encounter/box#ward"}},
			{"Encounter first", []string{"Encounter/box#ward", "Observation/box#ward"}},
		} {
			ok, err := w.match(t, "Encounter", "e", loc(c.refs...), nil, nil, "location:below", "Location/top")
			expectVerdict(t, c.name, ok, err, "true")
		}
	})
}

// Un contenido nombra a su hermano con `#id`; la forma calificada
// `Encounter/q#ward` es inválida y no se resuelve (R5 references §2.1.3.0.12),
// tampoco como punto de partida de una jerarquía.
func TestSpecFragmentQualifiedSiblingFromContained(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		for _, c := range []struct{ name, ref, want string }{
			{"control: local form", "#ward", "true"},
			{"qualified form", "Encounter/q#ward", "false"},
		} {
			e := envFor(t, v, defs)
			w := newWorld(t, e)
			w.add(t, "Location", "top", "", res("Location", "top", ""))
			enc := res("Encounter", "q", `"status":"completed","contained":[`+
				`{"resourceType":"Procedure","id":"p","status":"completed","subject":{"reference":"Patient/p"},"location":{"reference":"`+c.ref+`"}},`+
				`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/top"}}]`)
			w.add(t, "Encounter", "q", "", enc)
			prov := res("Provenance", "pr", `"recorded":"2026-01-01T00:00:00Z","target":[{"reference":"Encounter/q#p"}]`)
			ok, err := w.match(t, "Provenance", "pr", prov, nil, nil, "target:Procedure.location:below", "Location/top")
			expectVerdict(t, c.name+" (chain)", ok, err, c.want)

			q := mcQuery(t, e, "Procedure", nil, "_contained", "true", "location:below", "Location/top")
			got, err := matchContained(t, e, enc, "Encounter", "q", q, query.WithResources(w.mem))
			expectVerdict(t, c.name+" (MatchContained)", len(got) > 0, err, c.want)
		}
	})
}

// El tipo y los padres del hijo no se leen de otra versión del contenedor: si la
// nombrada no existe, es indeterminado (R5 search §3.2.1.7.8.1; plan 012 §3,
// completitud), con o sin Reference.type.
func TestSpecFragmentHierarchyFallbackContainerIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		const entry = "Observation/v/_history/1#loc"
		for _, c := range []struct{ name, child, ref string }{
			{"current child is a Patient", `{"resourceType":"Patient","id":"loc"}`, subj(entry)},
			{"current child is a Location without parent", `{"resourceType":"Location","id":"loc"}`, subj(entry)},
			{"current child is below the root, typed reference", `{"resourceType":"Location","id":"loc","partOf":{"reference":"Location/someRoot"}}`, subjType(entry, "Location")},
		} {
			w := newWorld(t, envFor(t, v, defs))
			w.add(t, "Location", "someRoot", "", res("Location", "someRoot", ""))
			w.add(t, "Observation", "v", "2", obs("v", `,"contained":[`+c.child+`]`))
			ok, err := w.match(t, "Observation", "o", obs("o", c.ref), nil, nil, "subject:below", "Location/someRoot")
			expectVerdict(t, c.name, ok, err, "indeterminate")
		}
	})
}

// Una URL externa casa literalmente, fragmento incluido (R5 search §3.2.1.5.11).
func TestSpecFragmentExternalLiteral(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		const u = "https://elsewhere.org/fhir/Observation/x"
		for _, c := range []struct{ name, entry, value, want string }{
			{"control: equal with fragment", u + "#pat", u + "#pat", "true"},
			{"query with fragment, entry without", u, u + "#pat", "false"},
			{"entry with fragment, query without", u + "#pat", u, "false"},
		} {
			w := newWorld(t, envFor(t, v, defs))
			ok, err := w.match(t, "Observation", "o", obs("o", subj(c.entry)), nil, nil, "subject", c.value)
			expectVerdict(t, c.name, ok, err, c.want)
		}
	})
}

// Un contenido al que se llega por una arista `#id`, dentro de un contenedor del
// servidor, es el nodo `Tipo/id#hijo` (R5 references §2.1.3.0.12, search
// §3.2.1.6.3; ADR-014): se lo puede nombrar en los dos sentidos. No es el recurso
// suelto del mismo id.
func TestSpecFragmentHierarchySiblingIsAMember(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Observation", "box", "", obs("box", `,"contained":[{"resourceType":"Location","id":"room","partOf":{"reference":"#ward"}},{"resourceType":"Location","id":"ward"}]`))
		w.add(t, "Location", "ward", "", res("Location", "ward", ""))
		eq(t, "below the sibling", verdicts(t, w, "location:below", "Observation/box#ward", "Observation/box#room"), []string{"true"})
		eq(t, "above the child, entry the sibling", verdicts(t, w, "location:above", "Observation/box#room", "Observation/box#ward"), []string{"true"})
		eq(t, "below the standalone resource", verdicts(t, w, "location:below", "Location/ward", "Observation/box#room"), []string{"false"})
		// El `#room` del que parte la subida no es el nodo `Procedure/p#room`.
		p := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"contained":[{"resourceType":"Location","id":"room"}],"location":{"reference":"#room"}`)
		ok, err := w.match(t, "Procedure", "p", p, nil, nil, "location:below", "Procedure/p#room")
		expectVerdict(t, "the starting #room", ok, err, "false")
		// El hermano es un nodo de la versión del contenedor que se leyó (R5 search
		// §3.2.1.7.8.1), y de ninguna otra.
		w.add(t, "Observation", "old", "1", obs("old", `,"contained":[{"resourceType":"Location","id":"room","partOf":{"reference":"#ward"}},{"resourceType":"Location","id":"ward"}]`))
		w.add(t, "Observation", "old", "2", obs("old", ""))
		const room = "Observation/old/_history/1#room"
		eq(t, "below the sibling of that version", verdicts(t, w, "location:below", "Observation/old/_history/1#ward", room), []string{"true"})
		eq(t, "below the sibling of another version", verdicts(t, w, "location:below", "Observation/old/_history/2#ward", room), []string{"false"})
	})
}

// El hijo de una versión del contenedor que no existe es desconocido, aunque la
// consulta nombre una versión (R5 search §3.2.1.7.8.1; ADR-014): indeterminado.
func TestSpecFragmentHierarchyPinnedMissingContainerIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Observation", "box", "2", obs("box", `,"contained":[{"resourceType":"Location","id":"room"}]`))
		w.add(t, "Location", "site", "3", res("Location", "site", ""))
		eq(t, "pinned", verdicts(t, w, "location:below", "Location/site/_history/3", "Observation/box/_history/1#room"), []string{"indeterminate"})
		// También si el contenedor no existe en ninguna versión.
		eq(t, "no container at all", verdicts(t, w, "location:below", "Location/site/_history/3", "Observation/absent/_history/1#room"), []string{"indeterminate"})
	})
}

// Una URL externa con `_history` y fragmento casa con la misma escritura, también
// con `:below`, y sin el fragmento no (R5 search §3.2.1.5.11 y §3.2.1.6.3).
func TestSpecFragmentExternalLiteralWithHistoryAndBelow(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		const s = "https://elsewhere.org/fhir/Observation/x/_history/1#pat"
		ok, err := w.match(t, "Observation", "o", obs("o", subj(s)), nil, nil, "subject", s)
		expectVerdict(t, "history and fragment", ok, err, "true")
		const l = "https://elsewhere.org/fhir/Location/x"
		eq(t, "below the same literal", verdicts(t, w, "location:below", l+"#pat", l+"#pat"), []string{"true"})
		eq(t, "below without the fragment", verdicts(t, w, "location:below", l, l+"#pat"), []string{"false"})
	})
}

// Dos hijos del mismo contenedor se leen con una sola lectura de él (ADR-014,
// «Costo»: cada recurso una vez por Match).
func TestSpecFragmentHierarchyReadsAContainerOnce(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		w := newWorld(t, envFor(t, v, defs))
		plan := func(id, body string) string { return res("CarePlan", id, `"status":"active","intent":"plan"`+body) }
		w.add(t, "CarePlan", "o", "", plan("o", `,"contained":[{"resourceType":"CarePlan","id":"a","status":"active","intent":"plan"},{"resourceType":"CarePlan","id":"b","status":"active","intent":"plan"}]`))
		w.add(t, "CarePlan", "mid", "", plan("mid", `,"basedOn":[{"reference":"CarePlan/o#a"},{"reference":"CarePlan/o#b"}]`))
		w.add(t, "CarePlan", "unrelated", "", plan("unrelated", ""))
		ok, err := w.match(t, "CarePlan", "c", plan("c", `,"basedOn":[{"reference":"CarePlan/mid"}]`), nil, nil, "based-on:below", "CarePlan/unrelated")
		expectVerdict(t, "not below", ok, err, "false")
		if gets, _ := w.spy.calls(); gets != 2 {
			t.Errorf("%d gets, want 2 (mid and o, once each)", gets)
		}
	})
}
