package query_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// _contained y _containedType con efecto (plan 011b, D8; ADR-013): R4
// §3.1.1.5.5 y R5 §3.2.1.7.8.4, «false (default): Do not search and return
// contained resources; true: search and return only contained resources; both:
// search and return both contained and non-contained (normal) resources»;
// `_containedType` elige si se devuelve el contenedor o el contenido, no cambia
// qué casa. Un contenido puede no tener id: R4 y R4B references §2.3.0.8, R5
// §2.1.3.0.10: «For a resource that references the container, the reference is
// "#"… no id necessary (though still allowed)».

// mcQuery lee una consulta con sus parámetros de control.
func mcQuery(t testing.TB, e *env, rt string, popts []query.ParseOption, kv ...string) query.Query {
	t.Helper()
	return e.parseQ(t, rt, popts, kv...)
}

// matchContained extrae el contenedor y juzga sus contenidos.
func matchContained(t testing.TB, e *env, js, ctype, cid string, q query.Query, mopts ...query.MatchOption) ([]query.ContainedMatch, error) {
	t.Helper()
	r := e.extract(t, ctype, js)
	return query.MatchContained(r, q, append([]query.MatchOption{query.Identity(ctype, cid)}, mopts...)...)
}

func refs(ms []query.ContainedMatch) []string {
	var out []string
	for _, m := range ms {
		loc := "#" + m.ID
		if m.ByPosition() {
			loc = fmt.Sprintf("@%d", m.Position)
		}
		out = append(out, fmt.Sprintf("%s/%s%s", m.ContainerType, m.ContainerID, loc))
	}
	return out
}

// El ejemplo de la especificación: `Medication?ingredient-code=abc&_contained=…`.
// El Medication contenido en una MedicationRequest casa con `true` y `both`, y
// no con `false` (el valor por defecto); el Medication que no es contenido solo
// con `false` y `both`: con `true` se devuelven «only contained resources».
func TestSpecContainedModesCrossedWithType(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		container := medReq(v, "r1", medication(v, "m1", "abc"))
		normal := medication(v, "med1", "abc")
		other := medication(v, "med2", "xyz")
		for _, c := range []struct {
			mode        string
			wantContain []string
			wantNormal  bool
		}{
			{"", nil, true},
			{"false", nil, true},
			{"true", []string{"MedicationRequest/r1#m1"}, false},
			{"both", []string{"MedicationRequest/r1#m1"}, true},
		} {
			for _, typ := range []string{"", "container", "contained"} {
				kv := []string{"ingredient-code", "abc"}
				if c.mode != "" {
					kv = append(kv, "_contained", c.mode)
				}
				if typ != "" {
					kv = append(kv, "_containedType", typ)
				}
				q := mcQuery(t, e, "Medication", nil, kv...)
				got, err := matchContained(t, e, container, "MedicationRequest", "r1", q)
				if err != nil || !slices.Equal(refs(got), c.wantContain) {
					t.Errorf("_contained=%q _containedType=%q: contained %v, %v; want %v", c.mode, typ, refs(got), err, c.wantContain)
				}
				// _containedType no cambia qué casa: el mismo resultado con cualquiera.
				if ok, err := query.Match(e.extract(t, "Medication", normal), q); err != nil || ok != c.wantNormal {
					t.Errorf("_contained=%q _containedType=%q: Match(normal) = %v, %v; want %v", c.mode, typ, ok, err, c.wantNormal)
				}
				// Otro ingrediente no casa en ninguna combinación.
				if ok, err := query.Match(e.extract(t, "Medication", other), q); err != nil || ok {
					t.Errorf("a normal resource with another ingredient: %v, %v", ok, err)
				}
			}
		}
		// Otro ingrediente dentro del contenedor, y un contenido de otro tipo.
		q := mcQuery(t, e, "Medication", nil, "ingredient-code", "zzz", "_contained", "both")
		if got, err := matchContained(t, e, container, "MedicationRequest", "r1", q); err != nil || len(got) != 0 {
			t.Errorf("another ingredient: %v, %v", got, err)
		}
		q = mcQuery(t, e, "Patient", nil, "_contained", "true")
		if got, err := matchContained(t, e, container, "MedicationRequest", "r1", q); err != nil || len(got) != 0 {
			t.Errorf("a contained Medication is not a Patient: %v, %v", got, err)
		}
	})
}

// Dos contenedores con el mismo `#m1` son resultados distintos (D8): cada
// coincidencia lleva su contenedor, y el orden y la deduplicación los separan.
func TestSpecContainedSameLocalIDInTwoContainers(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := mcQuery(t, e, "Medication", nil, "ingredient-code", "abc", "_contained", "true")
		var all []query.ContainedMatch
		for _, id := range []string{"r2", "r1", "r3"} {
			got, err := matchContained(t, e, medReq(v, id, medication(v, "m1", "abc")), "MedicationRequest", id, q, query.IdentityVersion("7"))
			if err != nil || len(got) != 1 {
				t.Fatalf("%s: %v, %v", id, got, err)
			}
			if got[0].ContainerType != "MedicationRequest" || got[0].ContainerID != id || got[0].ContainerVersion != "7" || got[0].ID != "m1" || got[0].ByPosition() || got[0].Type != "Medication" {
				t.Errorf("%s: %+v", id, got[0].ContainedRef)
			}
			all = append(all, got...)
		}
		sorted := make([]query.Sorted, len(all))
		for i, m := range all {
			sorted[i] = q.SortedContained(m)
		}
		slices.SortFunc(sorted, query.CompareSorted)
		var order []string
		for _, s := range sorted {
			order = append(order, s.Contained.ContainerID)
			if s.ID != "" || s.Type != "Medication" {
				t.Errorf("the sort identity of a contained resource: %+v", s)
			}
		}
		if !slices.Equal(order, []string{"r1", "r2", "r3"}) {
			t.Errorf("order %v, want the containers' order", order)
		}
		if query.CompareSorted(sorted[0], sorted[1]) == 0 {
			t.Error("two containers with the same #m1 compare as equal")
		}
		// Un recurso del servidor Medication/m1 no es el contenido #m1.
		normal := query.Sorted{Type: "Medication", ID: "m1"}
		if query.CompareSorted(normal, sorted[0]) == 0 {
			t.Error("Medication/m1 compares as equal to a contained #m1")
		}
	})
}

// El ejemplo oficial (R4 y R4B §2.3.0.8, R5 §2.1.3.0.10): un Provenance contenido
// sin id cuyo target es `#`, el contenedor. Es buscable, por posición; un `#x` no
// lo resuelve y el índice del contenedor no lo tiene en Contained.
func TestSpecContainedWithoutIDReferencingTheContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		patient := func(id string) string {
			return res("Patient", id, `"name":[{"family":"Peter"}],"contained":[`+
				`{"resourceType":"Organization","id":"o","name":"Org"},`+
				`{"resourceType":"Provenance","target":[{"reference":"#"}],"recorded":"2020-01-01T00:00:00Z","agent":[{"who":{"reference":"#o"}}]}]`)
		}
		r := e.extract(t, "Patient", patient("p1"))
		if !r.ContainedByPosition || len(r.Contained) != 1 || len(r.ContainedAt) != 1 || r.ContainedAt[1].Type != "Provenance" {
			t.Fatalf("Extract: byPosition %v, by id %v, at %v", r.ContainedByPosition, r.Contained, r.ContainedAt)
		}
		// `#` es el contenedor: el target se cruza con la identidad del contenedor.
		for _, c := range []struct {
			name, id string
			kv       []string
			want     []string
		}{
			{"the target is the container", "p1", []string{"target", "Patient/p1"}, []string{"Patient/p1@1"}},
			{"another container", "p2", []string{"target", "Patient/p1"}, nil},
			{"the container by chain", "p1", []string{"target:Patient.name", "Peter"}, []string{"Patient/p1@1"}},
			{"the container by chain, another name", "p1", []string{"target:Patient.name", "Zed"}, nil},
			{"a sibling by chain", "p1", []string{"agent:Organization.name", "Org"}, []string{"Patient/p1@1"}},
			{"no filter", "p1", nil, []string{"Patient/p1@1"}},
		} {
			q := mcQuery(t, e, "Provenance", nil, append(c.kv, "_contained", "true")...)
			got, err := matchContained(t, e, patient(c.id), "Patient", c.id, q)
			if err != nil || !slices.Equal(refs(got), c.want) {
				t.Errorf("%s: %v, %v; want %v", c.name, refs(got), err, c.want)
			}
			if err == nil && len(got) == 1 && (!got[0].ByPosition() || got[0].Position != 1 || got[0].ID != "") {
				t.Errorf("%s: %+v", c.name, got[0].ContainedRef)
			}
		}
	})
}

// Un Result escrito antes de la fase C2 no indexó los contenidos sin id (no
// tiene ContainedByPosition): la falta de un contenido no prueba nada y
// MatchContained es indeterminado, no un falso negativo. Con `_contained=false`
// no se busca nada y no hay error.
func TestSpecContainedOldResultIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		js := res("Patient", "p1", `"contained":[{"resourceType":"Provenance","target":[{"reference":"#"}],"recorded":"2020-01-01T00:00:00Z"}]`)
		old := e.extract(t, "Patient", js)
		old.ContainedAt, old.ContainedByPosition = nil, false // la 011a: ContainedIndexed y nada más
		q := mcQuery(t, e, "Provenance", nil, "target", "Patient/p1", "_contained", "both")
		got, err := query.MatchContained(old, q, query.Identity("Patient", "p1"))
		if !errors.Is(err, query.ErrIndeterminate) || len(got) != 0 {
			t.Errorf("a 011a Result: %v, %v; want ErrIndeterminate", got, err)
		}
		pre := old
		pre.Contained, pre.ContainedIndexed = nil, false // antes de la 011a
		if _, err := query.MatchContained(pre, q, query.Identity("Patient", "p1")); !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("a pre-011a Result: %v; want ErrIndeterminate", err)
		}
		q = mcQuery(t, e, "Provenance", nil, "target", "Patient/p1")
		if got, err := query.MatchContained(old, q, query.Identity("Patient", "p1")); err != nil || got != nil {
			t.Errorf("_contained default on an old Result: %v, %v", got, err)
		}
		// El Result de ahora sí lo encuentra.
		q = mcQuery(t, e, "Provenance", nil, "target", "Patient/p1", "_contained", "both")
		if got, err := query.MatchContained(e.extract(t, "Patient", js), q, query.Identity("Patient", "p1")); err != nil || len(got) != 1 {
			t.Errorf("a fresh Result: %v, %v", got, err)
		}
	})
}

// Un `_has` dentro de un contenido, sobre un Result de la 011a: un contenido sin
// id que no se indexó podría ser el referente, así que un false no se puede
// afirmar (ErrIndeterminate); un true seguro gana.
func TestSpecContainedHasOnAnOldResult(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		js := func(group string) string {
			return res("Observation", "o1", `"status":"final","code":{"text":"x"},"subject":{"reference":"#p"},"contained":[{"resourceType":"Patient","id":"p"}`+group+`]`)
		}
		q := mcQuery(t, e, "Observation", nil, "subject._has:Group:member:type", "animal")
		for _, c := range []struct {
			name  string
			group string
			old   bool
			ok    bool
			err   bool
		}{
			{"a Result with the contents by position, nobody refers to #p", "", false, false, false},
			{"a 011a Result, nobody refers to #p: it cannot be a false", "", true, false, true},
			{"a 011a Result, a sibling with an id refers to #p: a sure true", `,{"resourceType":"Group","id":"g","type":"animal","actual":true,"member":[{"entity":{"reference":"#p"}}]}`, true, true, false},
		} {
			r := e.extract(t, "Observation", js(c.group))
			if c.old {
				r.ContainedAt, r.ContainedByPosition = nil, false
			}
			ok, err := query.Match(r, q, query.Identity("Observation", "o1"))
			if ok != c.ok || (err != nil) != c.err || c.err && !errors.Is(err, query.ErrIndeterminate) {
				t.Errorf("%s: %v, %v", c.name, ok, err)
			}
		}
	})
}

// La identidad del contenedor es obligatoria: sin ella dos contenedores con el
// mismo `#p` no se distinguirían.
func TestSpecContainedNeedsTheContainerIdentity(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		r := e.extract(t, "MedicationRequest", medReq(v, "r1", medication(v, "m1", "abc")))
		q := mcQuery(t, e, "Medication", nil, "ingredient-code", "abc", "_contained", "true")
		if _, err := query.MatchContained(r, q); !errors.Is(err, query.ErrNoIdentity) {
			t.Errorf("no Identity: %v", err)
		}
		if _, err := query.MatchContained(r, q, query.Identity("MedicationRequest", "")); !errors.Is(err, query.ErrNoIdentity) {
			t.Errorf("an empty id: %v", err)
		}
		bad := query.Query{Errors: []query.KeyError{{}}}
		if _, err := query.MatchContained(r, bad); !errors.Is(err, query.ErrInvalidQuery) {
			t.Errorf("a query with errors: %v", err)
		}
	})
}

// Las cadenas y `_has` se evalúan dentro de los contenidos (R4 §3.1.1.5.5), con
// el contenedor como contexto: `#x` es un hermano, con id o sin él para un
// referente.
func TestSpecContainedChainsAndHasInsideContents(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		obs := func(id, orgName string, groupBody string) string {
			return res("Observation", id, `"status":"final","code":{"text":"x"},"subject":{"reference":"#p"},"contained":[`+
				`{"resourceType":"Patient","id":"p","managingOrganization":{"reference":"#org"}},`+
				fmt.Sprintf(`{"resourceType":"Organization","id":"org","name":%q},`, orgName)+groupBody+`]`)
		}
		anon := `{"resourceType":"Group","type":"animal","actual":true,"member":[{"entity":{"reference":"#p"}}]}`
		named := `{"resourceType":"Group","id":"g","type":"person","actual":false,"member":[{"entity":{"reference":"#p"}}]}`
		for _, c := range []struct {
			name, js string
			kv       []string
			want     bool
		}{
			{"a chain to a sibling", obs("o1", "Hospital", named), []string{"organization.name", "Hospital"}, true},
			{"a chain to a sibling, another value", obs("o1", "Hospital", named), []string{"organization.name", "Clinic"}, false},
			{"another container's sibling", obs("o2", "Clinic", named), []string{"organization.name", "Hospital"}, false},
			{"_has: a sibling with an id refers to it", obs("o1", "H", named), []string{"_has:Group:member:_id", "g"}, true},
			{"_has: a sibling with an id, another id", obs("o1", "H", named), []string{"_has:Group:member:_id", "x"}, false},
			{"_has: a sibling without id refers to it", obs("o1", "H", anon), []string{"_has:Group:member:type", "animal"}, true},
			{"_has: the sibling without id, another value", obs("o1", "H", anon), []string{"_has:Group:member:type", "person"}, false},
			{"_has: nobody refers to it", obs("o1", "H", `{"resourceType":"Group","type":"animal","actual":true}`), []string{"_has:Group:member:type", "animal"}, false},
		} {
			q := mcQuery(t, e, "Patient", nil, append(c.kv, "_contained", "true")...)
			got, err := matchContained(t, e, c.js, "Observation", "o1", q)
			if err != nil || (len(got) == 1) != c.want || len(got) > 1 {
				t.Errorf("%s: %v, %v; want %v", c.name, refs(got), err, c.want)
			}
		}
	})
}

// Compartimentos (D8): un contenido `#p` no es `Patient/p`, y el `#` del
// contenido es el contenedor, que sí tiene identidad en el servidor.
func TestSpecContainedCompartments(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		def := compartmentDef(t, v, "patient")
		inComp := []query.ParseOption{query.InCompartment(def, "p")}
		// R4 y R4B: los pacientes enlazados (R4 §5.6.2) se buscan en el servidor.
		srv := query.WithResources(query.NewMemoryResources())
		// Un Patient contenido #p en otro Patient x: ni `{def}` ni nada lo pone en el
		// compartimento de Patient/p.
		other := res("Patient", "x", `"contained":[{"resourceType":"Patient","id":"p"}],"link":[{"other":{"reference":"#p"},"type":"seealso"}]`)
		q := mcQuery(t, e, "Patient", inComp, "_contained", "true")
		if got, err := matchContained(t, e, other, "Patient", "x", q, srv); err != nil || len(got) != 0 {
			t.Errorf("a contained Patient #p is not Patient/p: %v, %v", refs(got), err)
		}
		// Un Encounter sin id contenido en Patient/p, con subject `#`: es del
		// compartimento de p, y no del de otro.
		cont := func(id string) string {
			return res("Patient", id, `"contained":[{"resourceType":"Encounter","status":"finished","class":{"code":"x"},"subject":{"reference":"#"}}]`)
		}
		q = mcQuery(t, e, "Encounter", inComp, "_contained", "true")
		if got, err := matchContained(t, e, cont("p"), "Patient", "p", q, srv); err != nil || !slices.Equal(refs(got), []string{"Patient/p@0"}) {
			t.Errorf("the container's compartment: %v, %v", refs(got), err)
		}
		if got, err := matchContained(t, e, cont("q"), "Patient", "q", q, srv); err != nil || len(got) != 0 {
			t.Errorf("another container: %v, %v", refs(got), err)
		}
		// Un contenido #q del mismo contenedor tampoco es `Patient/q`.
		sib := res("Patient", "p", `"contained":[{"resourceType":"Patient","id":"q"},{"resourceType":"Encounter","id":"e","status":"finished","class":{"code":"x"},"subject":{"reference":"#q"}}]`)
		q = mcQuery(t, e, "Encounter", []query.ParseOption{query.InCompartment(def, "q")}, "_contained", "true")
		if got, err := matchContained(t, e, sib, "Patient", "p", q, srv); err != nil || len(got) != 0 {
			t.Errorf("a #q sibling is not Patient/q: %v, %v", refs(got), err)
		}
	})
}

// Match con `_contained=true` no devuelve ningún recurso que no sea contenido, y
// MatchContained nunca es recursivo: un contenido no contiene (dom-2).
func TestSpecContainedNotRecursive(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		js := res("Patient", "p1", `"contained":[{"resourceType":"Organization","id":"o","name":"Org","contained":[{"resourceType":"Organization","id":"deep","name":"Org"}]}]`)
		q := mcQuery(t, e, "Organization", nil, "name", "Org", "_contained", "both")
		got, err := matchContained(t, e, js, "Patient", "p1", q)
		if err != nil || !slices.Equal(refs(got), []string{"Patient/p1#o"}) {
			t.Errorf("%v, %v; want only the first level", refs(got), err)
		}
	})
}

// Include (D8): la coincidencia contenida es un elemento de la página con su
// referencia: `Organization/o` incluido no se confunde con el contenido `#o`, y
// dos contenedores con el mismo `#o` no se funden. Un contenido no se incluye
// con `_revinclude`: no tiene identidad en el servidor.
func TestSpecContainedInPageOfInclude(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "Organization", "o", "", res("Organization", "o", `"name":"Server"`))
		w.add(t, "Organization", "top", "", res("Organization", "top", `"name":"Top"`))
		q := mcQuery(t, e, "Organization", nil, "name", "Child", "_contained", "true", "_include", "Organization:partof:Organization", "_include:iterate", "Organization:partof")
		var page []query.Identified
		for _, id := range []string{"p1", "p2"} {
			js := res("Patient", id, `"contained":[{"resourceType":"Organization","id":"o","name":"Child","partOf":{"reference":"Organization/o"}}]`)
			got, err := matchContained(t, e, js, "Patient", id, q)
			if err != nil || len(got) != 1 {
				t.Fatalf("%s: %v, %v", id, got, err)
			}
			page = append(page, got[0].Identified())
		}
		if page[0].Contained == nil || page[0].Type != "Organization" || page[0].ID != "" {
			t.Fatalf("the page element: %+v", page[0])
		}
		inc, err := query.Include(context.Background(), q, page, query.WithResources(w.mem))
		if err != nil {
			t.Fatal(err)
		}
		if len(inc) != 1 || inc[0].Type != "Organization" || inc[0].ID != "o" || inc[0].Contained != nil {
			t.Errorf("included %+v; want only the server's Organization/o, once", inc)
		}
		// `_revinclude` no sale de un contenido.
		rq := mcQuery(t, e, "Organization", nil, "name", "Child", "_contained", "true", "_revinclude", "Organization:partof")
		w.add(t, "Organization", "kid", "", res("Organization", "kid", `"partOf":{"reference":"Organization/o"}`))
		inc, err = query.Include(context.Background(), rq, page, query.WithResources(w.spy))
		if err != nil || len(inc) != 0 {
			t.Errorf("_revinclude from a contained resource: %v, %v", inc, err)
		}
		if _, refs := w.spy.calls(); refs != 0 {
			t.Errorf("Referencing was called %d times for contained resources, which no resource can reference", refs)
		}
	})
}

// Un contenido sin id no se puede referir: el `#` de un hermano es el contenedor,
// no él (R5 §2.1.3.0.10), así que `_has` sobre el contenido sin id no lo ve como
// referente.
func TestSpecContainedWithoutIDIsNotReferredByTheContainerReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		js := res("Observation", "o1", `"status":"final","code":{"text":"x"},"contained":[`+
			`{"resourceType":"Patient","name":[{"family":"Anon"}]},`+
			`{"resourceType":"Group","id":"g","type":"person","actual":true,"member":[{"entity":{"reference":"#"}}]}]`)
		q := mcQuery(t, e, "Patient", nil, "_has:Group:member:type", "person", "_contained", "true")
		got, err := matchContained(t, e, js, "Observation", "o1", q)
		if err != nil || len(got) != 0 {
			t.Errorf("%v, %v; want none: the Group refers to the container, not to the anonymous Patient", refs(got), err)
		}
	})
}
