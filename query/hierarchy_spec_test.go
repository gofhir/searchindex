package query_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// :above y :below sobre una referencia (plan 011b, D7; ADR-013). R4 §3.1.1.4.14
// («GET [base]/Procedure?location:below=42 … returns not only all procedures
// that occurred at location with id 42, but also any procedures that occurred
// in locations that are part of location with id 42») y R5 §3.2.1.5.5.1.1,
// §3.2.1.5.5.2.1 y §3.2.1.6.3 (Location/A101 está en A100, que está en
// BuildingA). Cada esperado está escrito a mano.

func partOf(ref string) string {
	if ref == "" {
		return ""
	}
	return fmt.Sprintf(`"partOf":{"reference":%q}`, ref)
}

func procedureAt(id, location string) string {
	return res("Procedure", id, `"status":"completed","subject":{"reference":"Patient/p"},"location":{"reference":"`+location+`"}`)
}

// campus es el ejemplo de la especificación: BuildingA > A100 > A101, otro
// edificio y un recurso de otro tipo con el mismo id.
func campus(t testing.TB, w *world) {
	w.add(t, "Location", "BuildingA", "", res("Location", "BuildingA", ""))
	w.add(t, "Location", "A100", "", res("Location", "A100", partOf("Location/BuildingA")))
	w.add(t, "Location", "A101", "", res("Location", "A101", partOf("Location/A100")))
	w.add(t, "Location", "A102", "", res("Location", "A102", partOf("Location/A100")))
	w.add(t, "Location", "BuildingB", "", res("Location", "BuildingB", ""))
	w.add(t, "Location", "B1", "", res("Location", "B1", partOf("Location/BuildingB")))
	// Un Organization con el mismo id que un edificio: otro recurso.
	w.add(t, "Organization", "BuildingA", "", res("Organization", "BuildingA", ""))
}

func TestSpecHierarchyBelowAndAbove(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		where := []string{"BuildingA", "A100", "A101", "A102", "BuildingB", "B1", "Nowhere"}
		procs := map[string]string{}
		for _, l := range where {
			procs[l] = procedureAt("at-"+l, "Location/"+l)
		}
		// Los que casan, escritos a mano.
		cases := []struct {
			name, key, value string
			want             []string
		}{
			{"below the building", "location:below", "Location/BuildingA", []string{"BuildingA", "A100", "A101", "A102"}},
			{"below an id only", "location:below", "BuildingA", []string{"BuildingA", "A100", "A101", "A102"}},
			{"below the floor", "location:below", "Location/A100", []string{"A100", "A101", "A102"}},
			{"below a room is the room", "location:below", "Location/A101", []string{"A101"}},
			{"below an absolute URL of this server", "location:below", "https://example.org/fhir/Location/BuildingA", []string{"BuildingA", "A100", "A101", "A102"}},
			{"above a room", "location:above", "Location/A101", []string{"A101", "A100", "BuildingA"}},
			{"above an id only", "location:above", "A101", []string{"A101", "A100", "BuildingA"}},
			{"above the floor", "location:above", "Location/A100", []string{"A100", "BuildingA"}},
			{"above the building is the building", "location:above", "Location/BuildingA", []string{"BuildingA"}},
			{"above an absolute URL", "location:above", "https://example.org/fhir/Location/A102", []string{"A102", "A100", "BuildingA"}},
			{"a location that is not on the server", "location:below", "Location/Nowhere", []string{"Nowhere"}},
			{"or of two values", "location:below", "Location/A101,Location/B1", []string{"A101", "B1"}},
		}
		for _, c := range cases {
			var got []string
			for _, l := range where {
				ok, err := w.match(t, "Procedure", "at-"+l, procs[l], []query.ParseOption{query.Base("https://example.org/fhir")}, nil, c.key, c.value)
				if err != nil {
					t.Errorf("%s at %s: %v", c.name, l, err)
				}
				if ok {
					got = append(got, l)
				}
			}
			eq(t, c.name, got, orderLike(where, c.want))
		}
		// Combinado con otro filtro, y con una referencia que no es de la jerarquía.
		w.want(t, "AND with another filter", false, "Procedure", "at-A101", procs["A101"], "location:below", "Location/BuildingA", "status", "in-progress")
		w.want(t, "a procedure with several locations", true, "Procedure", "pm",
			res("Procedure", "pm", `"status":"completed","subject":{"reference":"Patient/p"},"location":{"reference":"Location/B1"}`), "location:below", "Location/BuildingB")
	})
}

func orderLike(order, subset []string) []string {
	var out []string
	for _, o := range order {
		for _, s := range subset {
			if o == s {
				out = append(out, o)
			}
		}
	}
	return out
}

// La jerarquía de una referencia que apunta a sí misma: Location.partOf con
// :below sobre el parámetro de la propia jerarquía (R4 §3.1.1.4.14: «a reference
// … points to another resource of the same type»).
func TestSpecHierarchyOnTheHierarchyParameter(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.want(t, "A101 is below the building", true, "Location", "A101", res("Location", "A101", partOf("Location/A100")), "partof:below", "Location/BuildingA")
		w.want(t, "B1 is not", false, "Location", "B1", res("Location", "B1", partOf("Location/BuildingB")), "partof:below", "Location/BuildingA")
		w.want(t, "above", true, "Location", "A100", res("Location", "A100", partOf("Location/BuildingA")), "partof:above", "Location/A101")
		w.want(t, "a root has no part-of", false, "Location", "BuildingA", res("Location", "BuildingA", ""), "partof:above", "Location/A101")
	})
}

// Los ciclos no son una jerarquía, pero un dato así no cuelga el recorrido
// (detección por tipo, id y versión): X > Y > X.
func TestSpecHierarchyCyclesTerminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "X", "", res("Location", "X", partOf("Location/Y")))
		w.add(t, "Location", "Y", "", res("Location", "Y", partOf("Location/X")))
		w.add(t, "Location", "S", "", res("Location", "S", partOf("Location/S")))
		w.add(t, "Location", "Z", "", res("Location", "Z", ""))
		for _, at := range []string{"X", "Y"} {
			p := procedureAt("at"+at, "Location/"+at)
			w.want(t, "below X from "+at, true, "Procedure", "at"+at, p, "location:below", "Location/X")
			w.want(t, "above X from "+at, true, "Procedure", "at"+at, p, "location:above", "Location/X")
		}
		pz := procedureAt("atZ", "Location/Z")
		w.want(t, "unrelated, below", false, "Procedure", "atZ", pz, "location:below", "Location/X")
		w.want(t, "unrelated, above", false, "Procedure", "atZ", pz, "location:above", "Location/X")
		ps := procedureAt("atS", "Location/S")
		w.want(t, "self-loop, below", true, "Procedure", "atS", ps, "location:below", "Location/S")
		w.want(t, "self-loop, above elsewhere", false, "Procedure", "atS", ps, "location:above", "Location/Z")
		w.want(t, "self-loop, other", false, "Procedure", "atZ", pz, "location:below", "Location/S")
	})
}

// El tope: si no deja decidir, ErrIndeterminate, nunca un false (D7). Lo que ya
// se alcanzó sigue valiendo como un true seguro.
func TestSpecHierarchyLimitIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		// L0 > L1 > … > L6.
		for i := 0; i <= 6; i++ {
			p := ""
			if i > 0 {
				p = partOf(fmt.Sprintf("Location/L%d", i-1))
			}
			w.add(t, "Location", fmt.Sprintf("L%d", i), "", res("Location", fmt.Sprintf("L%d", i), p))
		}
		limit := []query.MatchOption{query.WithIncludeLimit(2, 100)}
		for _, key := range []string{"location:below", "location:above"} {
			root, leaf := "Location/L0", "L6"
			if key == "location:above" {
				root, leaf = "Location/L6", "L0"
			}
			pl := procedureAt("far", "Location/"+leaf)
			if _, err := w.match(t, "Procedure", "far", pl, nil, limit, key, root); !errors.Is(err, query.ErrIndeterminate) {
				t.Errorf("%s with a low limit: %v, want ErrIndeterminate", key, err)
			}
			if ok, err := w.match(t, "Procedure", "far", pl, nil, nil, key, root); err != nil || !ok {
				t.Errorf("%s with the default limit: %v %v", key, ok, err)
			}
			// Alcanzado dentro del tope: verdadero.
			near := "L1"
			if key == "location:above" {
				near = "L5"
			}
			pn := procedureAt("near", "Location/"+near)
			if ok, err := w.match(t, "Procedure", "near", pn, nil, limit, key, root); err != nil || !ok {
				t.Errorf("%s within the limit: %v %v", key, ok, err)
			}
		}
		// El tope de recursos.
		if _, err := w.match(t, "Procedure", "far", procedureAt("far", "Location/L6"), nil, []query.MatchOption{query.WithIncludeLimit(50, 2)}, "location:below", "Location/L0"); !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("resource limit: %v", err)
		}
	})
}

// Sin Resources la jerarquía no se puede recorrer: ErrNoResources, salvo la
// coincidencia exacta, que no lo necesita.
func TestSpecHierarchyNeedsResources(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Procedure", nil, "location:below", "Location/A")
		r := e.extract(t, "Procedure", procedureAt("p", "Location/B"))
		if _, err := query.Match(r, q); !errors.Is(err, query.ErrNoResources) {
			t.Errorf("%v", err)
		}
		r = e.extract(t, "Procedure", procedureAt("p", "Location/A"))
		if ok, err := query.Match(r, q); err != nil || !ok {
			t.Errorf("exact match without Resources: %v %v", ok, err)
		}
	})
}

// D7: un parámetro cuyos destinos no tienen la jerarquía, o el tipo del valor
// que no la tiene: errores del parámetro. Un `Patient.link` circular no es una
// jerarquía (la extensión vale false).
func TestSpecHierarchyParseErrors(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			name, rt, key, value string
			want                 error
		}{
			{"targets without a hierarchy", "Observation", "patient:below", "Patient/1", query.ErrInvalidModifier},
			{"targets without a hierarchy, above", "Procedure", "patient:above", "Patient/1", query.ErrInvalidModifier},
			{"a circular reference that is not a hierarchy", "Patient", "link:below", "Patient/1", query.ErrInvalidModifier},
			{"a value of a type that is not the hierarchy", "Procedure", "location:below", "Patient/1", query.ErrInvalidValue},
			{"a malformed value", "Procedure", "location:above", "a/b/c/d", query.ErrInvalidValue},
		} {
			q, err := parse(t, defs, c.rt, c.key, c.value)
			if !errors.Is(err, c.want) || len(q.Filters) != 0 || len(q.Errors) != 1 {
				t.Errorf("%s: %v, want %v", c.name, err, c.want)
			}
		}
		// Las definiciones que no publican jerarquías no las adivinan.
		bare := struct{ searchindex.Definitions }{defs}
		if _, err := parse(t, bare, "Procedure", "location:below", "Location/1"); !errors.Is(err, query.ErrUnsupportedModifier) {
			t.Errorf("without a provider: %v", err)
		}
		// Un canonical con :below no necesita jerarquía (fase A), con o sin proveedor.
		if _, err := parse(t, bare, "QuestionnaireResponse", "questionnaire:below", "http://example.org/fhir/Questionnaire/q|1"); err != nil {
			t.Errorf("canonical below without a provider: %v", err)
		}
		q, err := parse(t, defs, "Procedure", "location:below", "Location/1")
		f := mustOne(t, q, err)
		if len(f.Hierarchy) != 1 || f.Hierarchy[0].ResourceType != "Location" || f.Hierarchy[0].Param != "partof" {
			t.Errorf("filter hierarchy: %+v", f.Hierarchy)
		}
	})
}

// Las jerarquías de las definiciones salen de la extensión
// structuredefinition-hierarchy de los packages (plan 011b, D7): R4 y R4B, Location,
// Organization, Encounter y CarePlan (tres); R5 suma más. Patient.link no está.
func TestSpecHierarchyDefinitions(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		prov, ok := defs.(searchindex.HierarchyProvider)
		if !ok {
			t.Fatal("definitions.Set does not publish hierarchies")
		}
		params := func(rt string) []string {
			var out []string
			for _, h := range prov.Hierarchies(rt) {
				if h.ResourceType != rt {
					t.Errorf("%s: %+v", rt, h)
				}
				out = append(out, h.Param)
			}
			return out
		}
		eq(t, "Location", params("Location"), []string{"partof"})
		eq(t, "Organization", params("Organization"), []string{"partof"})
		eq(t, "Encounter", params("Encounter"), []string{"part-of"})
		eq(t, "CarePlan", params("CarePlan"), []string{"based-on", "part-of", "replaces"})
		eq(t, "Patient.link is not a strict hierarchy", params("Patient"), nil)
		eq(t, "a type without a hierarchy", params("Observation"), nil)
		if isR5(v) {
			eq(t, "R5 Specimen", params("Specimen"), []string{"parent"})
			eq(t, "R5 Procedure", params("Procedure"), []string{"part-of"})
		} else {
			eq(t, "R4 Procedure", params("Procedure"), nil)
		}
		if h := prov.Hierarchies("Location"); h[0].Path != "Location.partOf" {
			t.Errorf("%+v", h)
		}
	})
}

// incompleteReferrers es una Resources cuyo índice inverso dice que puede faltar
// algo (Referrers.Incomplete).
type incompleteReferrers struct{ *query.MemoryResources }

func (r incompleteReferrers) Referencing(ctx context.Context, rt, p, tt, tid string, base []string) (query.Referrers, error) {
	got, err := r.MemoryResources.Referencing(ctx, rt, p, tt, tid, base)
	got.Incomplete = true
	return got, err
}

// Un índice inverso incompleto no puede dar un «no» (nunca un false en su lugar),
// pero un sí ya alcanzado sigue valiendo.
func TestSpecHierarchyIncompleteReferrers(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.spy.inner = incompleteReferrers{w.mem}
		if _, err := w.match(t, "Procedure", "x", procedureAt("x", "Location/B1"), nil, nil, "location:below", "Location/BuildingA"); !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("incomplete referrers and no match: %v, want ErrIndeterminate", err)
		}
		if ok, err := w.match(t, "Procedure", "x", procedureAt("x", "Location/A101"), nil, nil, "location:below", "Location/BuildingA"); err != nil || !ok {
			t.Errorf("incomplete referrers but reached: %v %v", ok, err)
		}
	})
}

// Una referencia de la jerarquía a otro tipo no se sigue: la jerarquía es de un
// tipo consigo mismo (R4 §3.1.1.4.14: «points to another resource of the same type»).
func TestSpecHierarchyAncestorsStayInTheType(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if v.name != "R5" {
			t.Skip("only R5 has a parameter whose targets include two hierarchy types")
		}
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Organization", "o1", "", res("Organization", "o1", partOf("Location/l1")))
		w.add(t, "Location", "l1", "", res("Location", "l1", ""))
		if ok, err := w.match(t, "Observation", "ob", res("Observation", "ob", `"status":"final","code":{"text":"x"},"subject":{"reference":"Location/l1"}`), nil, nil, "subject:above", "o1"); err != nil || ok {
			t.Errorf("an Organization is not below a Location: %v %v", ok, err)
		}
	})
}

// Con una referencia versionada en la consulta solo valen las aristas que no
// nombran versión o que nombran la misma: R5 §3.2.1.7.8.1 («Servers SHOULD
// resolve _include and _revinclude requests for version-specific references by
// resolving the version named in the reference») y R4 §3.1.1.4.13 (una
// referencia versionada nombra esa versión). Hallazgo 5 de la ronda 1: el
// recorrido de la jerarquía no comprobaba la versión de cada arista.
func TestSpecHierarchyVersionedQueryFollowsOnlyMatchingEdges(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "root", "1", res("Location", "root", ""))
		w.add(t, "Location", "root", "2", res("Location", "root", ""))
		w.add(t, "Location", "unversioned", "1", res("Location", "unversioned", partOf("Location/root")))
		w.add(t, "Location", "same", "1", res("Location", "same", partOf("Location/root/_history/2")))
		w.add(t, "Location", "other", "1", res("Location", "other", partOf("Location/root/_history/1")))
		// Nietos: por un hijo del que sirve («unversioned», actual 1), nombrando su
		// versión actual o no, y nombrando una que no es la actual.
		w.add(t, "Location", "g-plain", "1", res("Location", "g-plain", partOf("Location/unversioned")))
		w.add(t, "Location", "g-same", "1", res("Location", "g-same", partOf("Location/unversioned/_history/1")))
		w.add(t, "Location", "g-other", "1", res("Location", "g-other", partOf("Location/unversioned/_history/9")))
		// Un hijo de un hijo descartado no entra.
		w.add(t, "Location", "g-of-other", "1", res("Location", "g-of-other", partOf("Location/other")))
		where := []string{"unversioned", "same", "other", "g-plain", "g-same", "g-other", "g-of-other"}
		got := func(value string) []string {
			var out []string
			for _, l := range where {
				ok, err := w.match(t, "Procedure", "at-"+l, procedureAt("at-"+l, "Location/"+l), nil, nil, "location:below", value)
				if err != nil {
					t.Errorf("below %s at %s: %v", value, l, err)
				}
				if ok {
					out = append(out, l)
				}
			}
			return out
		}
		eq(t, "below root version 2", got("Location/root/_history/2"), []string{"unversioned", "same", "g-plain", "g-same"})
		eq(t, "below root version 1", got("Location/root/_history/1"), []string{"unversioned", "other", "g-plain", "g-same", "g-of-other"})
		// Sin versión en la consulta, las aristas no se distinguen por versión.
		eq(t, "below root", got("Location/root"), []string{"unversioned", "same", "other", "g-plain", "g-same", "g-other", "g-of-other"})

		// Hacia arriba, con la misma regla: una arista que nombra una versión que
		// el servidor no tiene (top versión 7) no es un ancestro de la consulta
		// versionada; sin versión en la consulta, la actual con un aviso.
		w2 := newWorld(t, envFor(t, v, defs))
		w2.add(t, "Location", "top", "1", res("Location", "top", ""))
		w2.add(t, "Location", "mid", "1", res("Location", "mid", partOf("Location/top/_history/7")))
		w2.add(t, "Location", "leaf", "2", res("Location", "leaf", partOf("Location/mid")))
		up := func(value string) []string {
			var out []string
			for _, l := range []string{"leaf", "mid", "top"} {
				ok, err := w2.match(t, "Procedure", "at-"+l, procedureAt("at-"+l, "Location/"+l), nil, nil, "location:above", value)
				if err != nil {
					t.Errorf("above %s at %s: %v", value, l, err)
				}
				if ok {
					out = append(out, l)
				}
			}
			return out
		}
		eq(t, "above leaf version 2", up("Location/leaf/_history/2"), []string{"leaf", "mid"})
		eq(t, "above leaf", up("Location/leaf"), []string{"leaf", "mid", "top"})
	})
}

// matching devuelve, de las entradas `Procedure.location` dadas, las que casan
// con la consulta (las referencias van como están escritas).
func matching(t *testing.T, w *world, key, value string, locations ...string) []string {
	t.Helper()
	var out []string
	for i, l := range locations {
		id := fmt.Sprintf("at-%d", i)
		ok, err := w.match(t, "Procedure", id, procedureAt(id, l), nil, nil, key, value)
		if err != nil {
			t.Errorf("%s=%s at %s: %v", key, value, l, err)
		}
		if ok {
			out = append(out, l)
		}
	}
	return out
}

// R5 §3.2.1.7.8.1: «resolving the version named in the reference»; R4 §3.1.1.4.13:
// una referencia versionada nombra esa versión. Una consulta `:below`/`:above`
// con versión no casa con una entrada que nombra otra versión del mismo recurso,
// ni en la raíz ni en los descendientes o ancestros. Hallazgo 2 de la ronda 2.
func TestSpecHierarchyVersionedQueryRespectsTheEntryVersion(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "root", "1", res("Location", "root", ""))
		w.add(t, "Location", "root", "2", res("Location", "root", ""))
		w.add(t, "Location", "kid", "1", res("Location", "kid", partOf("Location/root")))
		got := matching(t, w, "location:below", "Location/root/_history/2",
			"Location/root/_history/1", "Location/root/_history/2", "Location/kid/_history/1", "Location/kid/_history/2")
		eq(t, "below: the root and its child, only in the version asked or the current one", got,
			[]string{"Location/root/_history/2", "Location/kid/_history/1"})

		w2 := newWorld(t, envFor(t, v, defs))
		w2.add(t, "Location", "top", "5", res("Location", "top", ""))
		w2.add(t, "Location", "mid", "3", res("Location", "mid", partOf("Location/top")))
		w2.add(t, "Location", "leaf", "2", res("Location", "leaf", partOf("Location/mid")))
		got = matching(t, w2, "location:above", "Location/leaf/_history/2",
			"Location/leaf/_history/1", "Location/leaf/_history/2", "Location/mid/_history/2", "Location/mid/_history/3", "Location/top/_history/5")
		eq(t, "above: the root and its ancestors", got,
			[]string{"Location/leaf/_history/2", "Location/mid/_history/3", "Location/top/_history/5"})
		// Sin versión en la consulta, igual que antes: la versión de la entrada no cuenta.
		got = matching(t, w2, "location:above", "Location/leaf", "Location/mid/_history/2", "Location/mid/_history/3", "Location/top")
		eq(t, "unversioned query", got, []string{"Location/mid/_history/2", "Location/mid/_history/3", "Location/top"})
	})
}

// R5 §3.2.1.7.8.1 (igual que arriba): con una consulta `:above` versionada, un
// padre que la arista nombra con una versión y que el servidor no tiene (ni
// siquiera existe el recurso) no es un ancestro: es la misma regla de la rama
// de la versión inexistente. Sin versión en la consulta, el padre colgante
// sigue contando. Hallazgo 3 de la ronda 2.
func TestSpecHierarchyAboveVersionedMissingParentIsExcluded(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "leaf", "2", res("Location", "leaf", partOf("Location/gone/_history/3")))
		w.add(t, "Location", "leaf2", "1", res("Location", "leaf2", partOf("Location/gone2")))
		eq(t, "a missing parent named with a version", matching(t, w, "location:above", "Location/leaf/_history/2", "Location/gone", "Location/gone/_history/3", "Location/leaf/_history/2"),
			[]string{"Location/leaf/_history/2"})
		eq(t, "unversioned query keeps the dangling parent", matching(t, w, "location:above", "Location/leaf", "Location/gone"), []string{"Location/gone"})
		// Un padre colgante sin versión nombrada sigue valiendo con una consulta versionada.
		eq(t, "a missing parent without a version", matching(t, w, "location:above", "Location/leaf2/_history/1", "Location/gone2"), []string{"Location/gone2"})
	})
}

// R5 §3.2.1.7.8.1: «resolving the version named in the reference»: con una
// consulta `:above=Location/root/_history/2` y solo la versión 1 del servidor, la
// raíz se resuelve por el respaldo (la actual), pero el conjunto no fija la
// versión del respaldo: una entrada que nombra `_history/1` no es la raíz que
// la consulta nombró. Hallazgo 3 de la ronda 3. Los ancestros sí se siguen desde
// el respaldo, y sin versión en la consulta nada cambia.
func TestSpecHierarchyAboveVersionedFallbackDoesNotPinTheRootVersion(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "top", "", res("Location", "top", ""))
		w.add(t, "Location", "root", "1", res("Location", "root", partOf("Location/top")))
		got := matching(t, w, "location:above", "Location/root/_history/2",
			"Location/root/_history/1", "Location/root/_history/2", "Location/top")
		eq(t, "an entry at the fallback version is not the root named", got,
			[]string{"Location/root/_history/2", "Location/top"})
		got = matching(t, w, "location:above", "Location/root", "Location/root/_history/1", "Location/top")
		eq(t, "unversioned query", got, []string{"Location/root/_history/1", "Location/top"})
	})
}

// Hallazgo 2 de la ronda 3: un contenido intermedio en la jerarquía. R4
// §3.1.1.4.14: «procedures that occurred in locations that are part of
// location with id 42»; R5 references §2.1.3.0.12: `#id` se resuelve dentro del
// contenedor. Un Location guardado `R` con `partOf=#ward`, y `ward` contenido
// en R con `partOf=Location/site`, es hijo de `site` por el contenido. Esa
// arista no la ve ni el recorrido hacia abajo (la consulta inversa solo ve
// referencias a recursos del servidor, `Referencing`) ni el recorrido hacia
// arriba (los padres son referencias locales, sin `#id`): es una pérdida
// conocida (ADR-013, «Pérdidas conocidas»). Este test fija el comportamiento
// actual; el esperado de la especificación está en los comentarios de cada caso.
// Sí se sigue el intermedio cuando la entrada misma es un contenido (caso
// «through two contained levels» de TestSpecHierarchyFollowsContainedEntries).
func TestKnownLossHierarchyContainedIntermediate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Location", "R", "", res("Location", "R", `"partOf":{"reference":"#ward"},"contained":[`+
			`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/A101"}}]`))
		// Según la especificación R es descendiente de A101 y de BuildingA, y
		// A101 su ancestro; hoy no.
		if got := matching(t, w, "location:below", "Location/A101", "Location/R"); len(got) != 0 {
			t.Errorf("below: %v; the loss was fixed, update the test and the ADR (spec: [Location/R])", got)
		}
		if got := matching(t, w, "location:above", "Location/R", "Location/A101", "Location/BuildingA"); len(got) != 0 {
			t.Errorf("above: %v; the loss was fixed, update the test and the ADR (spec: both)", got)
		}
		// La entrada contenida sí sigue al intermedio contenido.
		proc := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"contained":[`+
			`{"resourceType":"Location","id":"room","partOf":{"reference":"#ward"}},`+
			`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/A101"}}],"location":{"reference":"#room"}`)
		got, err := w.match(t, "Procedure", "p", proc, nil, nil, "location:below", "Location/BuildingA")
		if err != nil || !got {
			t.Errorf("a contained entry through a contained intermediate: %v, %v; want true", got, err)
		}
	})
}

// Hallazgo 6 de la ronda 3. R5 §3.2.1.7.8.1: «resolving the version named in
// the reference»: `room/_history/1` fue hijo de `A/_history/2` y la versión 2
// de `room` ya no lo es. Una entrada que nombra `room/_history/1` está, por la
// especificación, debajo de `A/_history/2`. El recorrido hacia abajo pregunta
// por las referencias que apuntan al recurso (`Referencing`), que solo ven las
// versiones actuales: el descendiente histórico se pierde. Pérdida conocida
// (ADR-013, «Pérdidas conocidas»): pide a `Resources` una consulta por versión
// que su contrato no tiene. Se fija el comportamiento actual.
func TestKnownLossHierarchyBelowVersionedMissesHistoricalDescendants(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "A", "2", res("Location", "A", ""))
		w.add(t, "Location", "room", "1", res("Location", "room", partOf("Location/A/_history/2")))
		w.add(t, "Location", "room", "2", res("Location", "room", partOf("Location/B")))
		// Con la versión actual de room como hijo, sí está.
		w.add(t, "Location", "room2", "1", res("Location", "room2", partOf("Location/A/_history/2")))
		got := matching(t, w, "location:below", "Location/A/_history/2", "Location/room2/_history/1", "Location/room/_history/1")
		// Esperado por la especificación: ambos. Hoy, solo el actual.
		eq(t, "below a version: the historical descendant is lost", got, []string{"Location/room2/_history/1"})
	})
}

// R4 §3.1.1.4.14 / R5 §3.2.1.6.3: `:below` con una URL absoluta del propio
// servidor es la jerarquía del recurso, igual que la relativa; sin jerarquías
// publicadas (FromContext) es ErrUnsupportedModifier, no una igualdad
// silenciosa. Una URL externa o un canonical siguen su regla. Hallazgo 4 de la
// ronda 2.
func TestSpecHierarchyBelowAbsoluteLocalURL(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		base := query.Base("http://example.org/fhir")
		bare := struct{ searchindex.Definitions }{defs}
		parseBase := func(d searchindex.Definitions, value string) error {
			_, err := query.Parse(d, nil, "Procedure", []query.Param{{Key: "location:below", Value: value}}, base)
			return err
		}
		if err := parseBase(bare, "http://example.org/fhir/Location/1"); !errors.Is(err, query.ErrUnsupportedModifier) {
			t.Errorf("a local absolute URL without hierarchies: %v, want ErrUnsupportedModifier", err)
		}
		if err := parseBase(bare, "http://other.example.org/fhir/Location/1"); err != nil {
			t.Errorf("an external absolute URL does not need hierarchies: %v", err)
		}
		if err := parseBase(bare, "http://example.org/fhir/Location/1|2"); err != nil {
			t.Errorf("a canonical does not need hierarchies: %v", err)
		}
		// Con jerarquías, el recorrido es el de la relativa.
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		campus(t, w)
		q, err := query.Parse(defs, nil, "Procedure", []query.Param{{Key: "location:below", Value: "http://example.org/fhir/Location/BuildingA"}}, base)
		if err != nil {
			t.Fatal(err)
		}
		for loc, want := range map[string]bool{"Location/A101": true, "Location/BuildingB": false} {
			got, err := w.run(t, e.extract(t, "Procedure", procedureAt("p", loc)), "Procedure", "p", q)
			if err != nil || got != want {
				t.Errorf("%s: %v, %v; want %v", loc, got, err, want)
			}
		}
	})
}

// R4 §3.1.1.4.14: con un valor de solo id, `:below` busca en la jerarquía de
// los tipos que la tienen; la referencia a otro tipo del parámetro (`Patient/7`
// con `subject:below=7`) no es parte de ninguna jerarquía y no casa por tener
// el mismo id. Hallazgo 5 de la ronda 2.
func TestSpecHierarchyIDOnlyValueMatchesOnlyHierarchyTypes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "7", "", res("Location", "7", ""))
		w.add(t, "Location", "9", "", res("Location", "9", partOf("Location/7")))
		for _, mod := range []string{"below", "above"} {
			var got []string
			for _, ref := range []string{"Patient/7", "Group/7", "Location/7"} {
				ok, err := w.match(t, "Observation", "o", obs("o", subj(ref)), nil, nil, "subject:"+mod, "7")
				if err != nil {
					t.Fatalf("%s %s: %v", mod, ref, err)
				}
				if ok {
					got = append(got, ref)
				}
			}
			eq(t, "subject:"+mod+"=7", got, []string{"Location/7"})
		}
		// El hijo sigue entrando con `:below`.
		ok, err := w.match(t, "Observation", "o", obs("o", subj("Location/9")), nil, nil, "subject:below", "7")
		if err != nil || !ok {
			t.Errorf("Location/9 below 7: %v, %v", ok, err)
		}
	})
}

// El recurso contenido de una entrada `#room` es un Location que está en
// Location/A: las cadenas resuelven los contenidos (ADR-012) y la jerarquía
// también (R4 §3.1.1.4.14: «procedures that occurred in locations that are part
// of location with id 42»). Un contenido no tiene identidad en el servidor:
// no es ancestro de nadie. Hallazgo 6 de la ronda 2.
func TestSpecHierarchyFollowsContainedEntries(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		proc := func(contained, ref string) string {
			return res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"contained":[`+contained+`],"location":{"reference":"`+ref+`"}`)
		}
		room := `{"resourceType":"Location","id":"room","partOf":{"reference":"Location/A101"}}`
		hall := `{"resourceType":"Location","id":"hall","partOf":{"reference":"#room"}}`
		cyc1 := `{"resourceType":"Location","id":"a","partOf":{"reference":"#b"}}`
		cyc2 := `{"resourceType":"Location","id":"b","partOf":{"reference":"#a"}}`
		for _, c := range []struct {
			name, key, value, contained, ref string
			want                             bool
		}{
			{"the contained room is part of A101", "location:below", "Location/A101", room, "#room", true},
			{"and, transitively, of A100", "location:below", "Location/A100", room, "#room", true},
			{"and of the building", "location:below", "Location/BuildingA", room, "#room", true},
			{"not of another building", "location:below", "Location/BuildingB", room, "#room", false},
			{"through two contained levels", "location:below", "Location/A100", room + "," + hall, "#hall", true},
			{"a contained resource is nobody's ancestor", "location:above", "Location/A101", room, "#room", false},
			{"a cycle of contained resources ends", "location:below", "Location/A100", cyc1 + "," + cyc2, "#a", false},
			{"a dangling #id is not a match", "location:below", "Location/A100", room, "#nothing", false},
		} {
			got, err := w.match(t, "Procedure", "p", proc(c.contained, c.ref), nil, nil, c.key, c.value)
			if err != nil || got != c.want {
				t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
			}
		}
	})
}
