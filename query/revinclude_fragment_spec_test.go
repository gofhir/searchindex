package query_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Plan 012, D4 (ADR-014): `_revinclude` de un canonical con fragmento desde un
// contenedor de otro tipo. R4 y R4B §2.3.0.6, R5 §2.1.3.0.8: «When the target of
// a canonical reference is a contained resource, the canonical reference will
// have a fragment as part of the URL»: `url|v#frag` nombra al hijo `frag`
// contenido en el recurso `url|v`, que puede ser de cualquier tipo canónico. El
// parámetro `questionnaire` de la respuesta solo apunta a un Questionnaire (R4
// §3.1.1.4.13: los `target` del parámetro): ese destino es el hijo, no el
// contenedor, así que el referente de `vs|2.0#item1` es del ValueSet que lo
// contiene aunque ValueSet no sea un destino del parámetro. Una referencia
// común (`vs|2.0`) sí necesita que el ValueSet lo sea, y no lo es. R4
// §3.1.1.5.4 (`_revinclude`) y R5 §3.2.1.7.8.1 dan la unión; los esperados salen
// de esas reglas, escritos a mano.

const (
	vsURL  = "http://example.org/fhir/ValueSet/vs"
	vs2URL = "http://example.org/fhir/ValueSet/vs2"
)

// El contrato de Canonicals.ReferencingCanonical (plan 012, D4): cada arista
// trae el fragmento y la versión que nombra el referente. `Include` recupera el
// fragmento desde el índice cuando falta, así que este test es el que fija que
// MemoryResources, el backend de referencia de los tests, lo llene. Los
// canonicals con fragmento valen en las tres versiones (R4 §2.3.0.6, R5
// §2.1.3.0.8).
func TestSpecMemoryResourcesCanonicalEdgesCarryTheFragment(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		w.add(t, "QuestionnaireResponse", "a", "", qr("a", vsURL+"|2.0#q"))
		w.add(t, "QuestionnaireResponse", "b", "", qr("b", vsURL+"|2.0"))
		got, err := w.mem.ReferencingCanonical(context.Background(), "QuestionnaireResponse", "questionnaire", vsURL, "2.0", false)
		if err != nil {
			t.Fatal(err)
		}
		var edges []string
		for _, e := range got.Edges {
			edges = append(edges, e.From.ID+"|"+e.Version+"#"+e.Fragment)
		}
		slices.Sort(edges)
		eq(t, "edges", edges, []string{"a|2.0#q", "b|2.0#"})
	})
}

func vsWithContained(id, url, contained string) string {
	return res("ValueSet", id, `"status":"active","url":"`+url+`","version":"2.0","contained":[`+contained+`]`)
}

const (
	childQuestionnaire = `{"resourceType":"Questionnaire","id":"item1","status":"active"}`
	childValueSet      = `{"resourceType":"ValueSet","id":"item2","status":"active"}`
)

// stripsFragments es un backend que devuelve las aristas sin informar el
// fragmento (Edges nil: la regla del contrato; o Edges poblados sin él).
type stripsFragments struct {
	*query.MemoryResources
	keepEdges bool
}

func (s stripsFragments) ReferencingCanonical(ctx context.Context, rt, param, url, version string, partial bool) (query.Referrers, error) {
	got, err := s.MemoryResources.ReferencingCanonical(ctx, rt, param, url, version, partial)
	if !s.keepEdges {
		got.Edges = nil
		return got, err
	}
	for i := range got.Edges {
		got.Edges[i].Fragment = ""
	}
	return got, err
}

var _ query.Canonicals = stripsFragments{}

func revFragmentWorld(t *testing.T, v ver, defs searchindex.Definitions) (*incWorld, []query.Identified) {
	w := newIncWorld(t, envFor(t, v, defs))
	vs := w.add(t, "ValueSet", "vs", "", vsWithContained("vs", vsURL, childQuestionnaire+","+childValueSet))
	vs2 := w.add(t, "ValueSet", "vs2", "", vsWithContained("vs2", vs2URL, `{"resourceType":"Questionnaire","id":"item3","status":"active"}`))
	w.add(t, "QuestionnaireResponse", "r-child", "", qr("r-child", vsURL+"|2.0#item1"))
	w.add(t, "QuestionnaireResponse", "r-missing-child", "", qr("r-missing-child", vsURL+"|2.0#zzz"))
	w.add(t, "QuestionnaireResponse", "r-wrong-child-type", "", qr("r-wrong-child-type", vsURL+"|2.0#item2"))
	w.add(t, "QuestionnaireResponse", "r-plain", "", qr("r-plain", vsURL+"|2.0"))
	w.add(t, "QuestionnaireResponse", "r-sibling", "", qr("r-sibling", vsURL+"|2.0#item3"))
	w.add(t, "QuestionnaireResponse", "r-other-container", "", qr("r-other-container", vs2URL+"|2.0#item3"))
	w.add(t, "QuestionnaireResponse", "r-other-version", "", qr("r-other-version", vsURL+"|3.0#item1"))
	w.add(t, "QuestionnaireResponse", "r-other-url", "", qr("r-other-url", "http://example.org/fhir/ValueSet/zzz|2.0#item1"))
	return w, []query.Identified{vs, vs2}
}

func TestSpecRevIncludeCanonicalFragmentFromAnotherTypeContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, page := revFragmentWorld(t, v, defs)
		vs, vs2 := page[:1], page[1:]
		for _, c := range []struct {
			name string
			page []query.Identified
			kv   []string
			want []string
		}{
			// El hijo `item1` es un Questionnaire, destino del parámetro.
			{"no target", vs, []string{"_revinclude", "QuestionnaireResponse:questionnaire"}, []string{"QuestionnaireResponse/r-child"}},
			// `:Target` mira al hijo.
			{"explicit target", vs, []string{"_revinclude", "QuestionnaireResponse:questionnaire:Questionnaire"}, []string{"QuestionnaireResponse/r-child"}},
			{"wildcard", vs, []string{"_revinclude", "QuestionnaireResponse:*"}, []string{"QuestionnaireResponse/r-child"}},
			{"wildcard with target", vs, []string{"_revinclude", "QuestionnaireResponse:*:Questionnaire"}, []string{"QuestionnaireResponse/r-child"}},
			// Cada contenedor de la página recibe a sus referentes: el hermano `item3`
			// no es de `vs`, y la referencia de otra versión no es suya.
			{"sibling container", vs2, []string{"_revinclude", "QuestionnaireResponse:questionnaire"}, []string{"QuestionnaireResponse/r-other-container"}},
			{"both containers", page, []string{"_revinclude", "QuestionnaireResponse:questionnaire"}, []string{"QuestionnaireResponse/r-child", "QuestionnaireResponse/r-other-container"}},
		} {
			got, err := w.include(t, "ValueSet", c.page, nil, nil, c.kv...)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			eq(t, c.name, got, c.want)
		}
		// Un contenedor sin el hijo, o con un hijo de otro tipo, no tiene referentes; y
		// la referencia común `vs|2.0` tampoco: ValueSet no es destino del parámetro.
		got, err := w.include(t, "ValueSet", vs, nil, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"QuestionnaireResponse/r-missing-child", "QuestionnaireResponse/r-wrong-child-type", "QuestionnaireResponse/r-plain", "QuestionnaireResponse/r-sibling", "QuestionnaireResponse/r-other-version"} {
			for _, g := range got {
				if g == bad {
					t.Errorf("%s was included", bad)
				}
			}
		}
	})
}

// La arista sin fragmento es ambigua (Edges nil, o un backend que no lo
// informa): se verifica con las referencias del parámetro en el índice del
// referente, y si no se puede, no se admite.
func TestSpecRevIncludeCanonicalFragmentEdgeWithoutFragment(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, page := revFragmentWorld(t, v, defs)
		want := []string{"QuestionnaireResponse/r-child"}
		for name, res := range map[string]query.Resources{
			"Edges nil":                    stripsFragments{MemoryResources: w.mem},
			"Edges without their fragment": stripsFragments{MemoryResources: w.mem, keepEdges: true},
		} {
			got, err := w.include(t, "ValueSet", page[:1], res, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			eq(t, name+": index verified", got, want)
			got, _ = w.include(t, "ValueSet", page[:1], res, nil, "_revinclude", "QuestionnaireResponse:questionnaire:Questionnaire")
			eq(t, name+": explicit target", got, want)
		}
		// Sin evidencia en el índice del referente (un Result sin referencias): no se
		// admite, aunque el backend lo devuelva.
		empty := query.NewMemoryResources()
		empty.Add(page[0])
		bare := query.Identified{Type: "QuestionnaireResponse", ID: "bare"}
		res := bareEdges{MemoryResources: empty, edge: bare}
		got, err := w.include(t, "ValueSet", page[:1], res, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "unverifiable edge", got, nil)
	})
}

// ignoresReference es un backend que devuelve, para cualquier URL y versión, todo
// referente del parámetro, con aristas sin fragmento: no filtra, y la librería
// debe verificar con el índice de cada referente a quién nombra.
type ignoresReference struct{ *query.MemoryResources }

func (i ignoresReference) ReferencingCanonical(ctx context.Context, rt, param, _, _ string, _ bool) (query.Referrers, error) {
	var out query.Referrers
	seen := map[string]bool{}
	for _, url := range []string{vsURL, "http://example.org/fhir/ValueSet/zzz"} {
		for _, version := range []string{"2.0", "3.0"} {
			got, err := i.MemoryResources.ReferencingCanonical(ctx, rt, param, url, version, false)
			if err != nil {
				return out, err
			}
			for _, r := range got.Resources {
				if !seen[r.ID] {
					seen[r.ID] = true
					out.Resources = append(out.Resources, r)
					out.Edges = append(out.Edges, query.Edge{From: r})
				}
			}
		}
	}
	return out, nil
}

// Un backend que no filtra por la URL ni por la versión (aristas sin fragmento):
// el referente que nombra otra versión (`|3.0`) o otra URL no es de la página,
// aunque su `#item1` exista en ella (R4 §2.3.0.6: el destino es el hijo del
// recurso `url|v`).
func TestSpecRevIncludeCanonicalFragmentEdgeIsVerifiedAgainstTheNamedResource(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, page := revFragmentWorld(t, v, defs)
		got, err := w.include(t, "ValueSet", page[:1], ignoresReference{w.mem}, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "only the referrer that names vs|2.0#item1", got, []string{"QuestionnaireResponse/r-child"})
	})
}

// bareEdges devuelve una sola arista sin fragmento de un referente sin índice.
type bareEdges struct {
	*query.MemoryResources
	edge query.Identified
}

func (b bareEdges) ReferencingCanonical(context.Context, string, string, string, string, bool) (query.Referrers, error) {
	return query.Referrers{Resources: []query.Identified{b.edge}, Edges: []query.Edge{{From: b.edge}}}, nil
}

// Una referencia común no cambia: con la página de un tipo que el parámetro
// declara, `_revinclude` la incluye (R4 §3.1.1.5.4) y las de fragmento siguen
// necesitando el hijo contenido; con otro tipo, no (ver arriba).
func TestSpecRevIncludeCanonicalFragmentKeepsCommonReferences(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		q := w.add(t, "Questionnaire", "q1", "", res("Questionnaire", "q1", `"status":"active","url":"`+qURL+`","version":"2.0","contained":[`+childQuestionnaire+`]`))
		w.add(t, "QuestionnaireResponse", "plain", "", qr("plain", qURL+"|2.0"))
		w.add(t, "QuestionnaireResponse", "child", "", qr("child", qURL+"|2.0#item1"))
		w.add(t, "QuestionnaireResponse", "missing", "", qr("missing", qURL+"|2.0#zzz"))
		for _, kv := range [][]string{
			{"_revinclude", "QuestionnaireResponse:questionnaire"},
			{"_revinclude", "QuestionnaireResponse:questionnaire:Questionnaire"},
			{"_revinclude", "QuestionnaireResponse:*"},
		} {
			got, err := w.include(t, "Questionnaire", []query.Identified{q}, nil, nil, kv...)
			if err != nil {
				t.Fatal(err)
			}
			eq(t, kv[1], got, []string{"QuestionnaireResponse/child", "QuestionnaireResponse/plain"})
		}
		// Un backend que no informa el fragmento: la referencia a un hijo que la
		// página no tiene (`#zzz`) no se admite por la arista sin fragmento.
		for name, res := range map[string]query.Resources{
			"Edges nil":      stripsFragments{MemoryResources: w.mem},
			"Edges stripped": stripsFragments{MemoryResources: w.mem, keepEdges: true},
		} {
			got, err := w.include(t, "Questionnaire", []query.Identified{q}, res, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
			if err != nil {
				t.Fatal(err)
			}
			eq(t, name+": missing child is not a referrer", got, []string{"QuestionnaireResponse/child", "QuestionnaireResponse/plain"})
		}
	})
}

// El parámetro tiene que poder nombrar un hijo canónico: con un destino que no
// puede ser un hijo canónico, la validación de la directiva no cambia (R4
// §3.1.1.5.4: «_revinclude=Provenance:target:Patient» exige que el destino sea el
// tipo buscado).
func TestSpecRevIncludeCanonicalFragmentParseGates(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			name, value string
			ok          bool
		}{
			{"questionnaire as target of a ValueSet page", "QuestionnaireResponse:questionnaire:Questionnaire", true},
			{"a target that the parameter does not declare", "QuestionnaireResponse:questionnaire:ValueSet", false},
			{"a non-canonical target", "QuestionnaireResponse:questionnaire:Patient", false},
			{"a target that is not canonical", "Observation:subject:Patient", false},
			{"a parameter that cannot name a canonical child", "Observation:specimen", false},
			{"a parameter that cannot name a canonical child, with target", "Observation:specimen:Specimen", false},
		} {
			q, err := parse(t, defs, "ValueSet", "_revinclude", c.value)
			if c.ok != (err == nil && len(q.Includes) == 1) || !c.ok && !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("%s (%s): %v, includes %d", c.name, c.value, err, len(q.Includes))
			}
		}
	})
}

// Un canonical con fragmento solo nombra un hijo contenido en una página de tipo
// canónico (R4 §2.3.0.6, R5 §2.1.3.0.8): el `_revinclude` de un parámetro que
// no declara a la página de un tipo no canónico sigue siendo un error (R4
// §3.1.1.5.4: «use :iterate»).
func TestSpecRevIncludeCanonicalFragmentNeedsACanonicalPage(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, rt := range []string{"Patient", "Observation"} {
			q, err := parse(t, defs, rt, "_revinclude", "QuestionnaireResponse:questionnaire")
			if !errors.Is(err, query.ErrInvalidValue) || len(q.Includes) != 0 {
				t.Errorf("%s page: %v, includes %d, want ErrInvalidValue", rt, err, len(q.Includes))
			}
		}
	})
}

// Una página cuyos contenidos no están indexados (un `Result` anterior a su
// indexación) no permite verificar el hijo de `url|v#frag`: no se incluye y se
// avisa que el canonical no se resolvió (R4 §2.3.0.6).
func TestSpecRevIncludeCanonicalFragmentNeedsTheContainedIndex(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w, page := revFragmentWorld(t, v, defs)
		old := page[0]
		old.Result.ContainedIndexed = false
		got, err := w.include(t, "ValueSet", []query.Identified{old}, nil, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "page without indexed contents", got, nil)
		if !slices.Contains(w.noteKinds(), query.NoteCanonicalNotResolved) {
			t.Errorf("notes %v, want NoteCanonicalNotResolved", w.noteKinds())
		}
	})
}

// Un `_revinclude` verifica a quién nombra cada referente con una arista sin
// fragmento: otra URL o versión no es de la página (R5 search §3.2.1.7.8.1, R4
// references §2.3.0.6).
func TestSpecRevIncludeCanonicalFragmentUnverifiedEdgesAreNotAdmitted(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		q := w.add(t, "Questionnaire", "q1", "", res("Questionnaire", "q1", `"status":"active","url":"`+qURL+`","version":"2.0","contained":[`+childQuestionnaire+`]`))
		a := w.add(t, "QuestionnaireResponse", "a", "", qr("a", qURL+"|2.0"))
		b := w.add(t, "QuestionnaireResponse", "b", "", qr("b", "http://example.org/fhir/Questionnaire/other"))
		c := w.add(t, "QuestionnaireResponse", "c", "", qr("c", qURL+"|3.0#item1"))
		back := fixedReferrers{MemoryResources: w.mem, refs: []query.Identified{a, b, c}}
		got, err := w.include(t, "Questionnaire", []query.Identified{q}, back, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "only the referrer of U|2.0", got, []string{"QuestionnaireResponse/a"})
	})
}

// fixedReferrers devuelve siempre los mismos referentes, con aristas sin fragmento.
type fixedReferrers struct {
	*query.MemoryResources
	refs []query.Identified
}

func (f fixedReferrers) ReferencingCanonical(context.Context, string, string, string, string, bool) (query.Referrers, error) {
	out := query.Referrers{Resources: f.refs}
	for _, r := range f.refs {
		out.Edges = append(out.Edges, query.Edge{From: r})
	}
	return out, nil
}

// Sin Canonicals, el referente de un hijo de la página no se puede buscar: se
// avisa (R4 references §2.3.0.6, R5 §2.1.3.0.8).
func TestSpecRevIncludeCanonicalFragmentWithoutCanonicalsIsNoted(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newIncWorld(t, envFor(t, v, defs))
		const u = "http://example.org/fhir/Questionnaire/inside"
		vs := w.add(t, "ValueSet", "vs", "", vsWithContained("vs", vsURL, `{"resourceType":"Questionnaire","id":"q","status":"active","url":"`+u+`"}`))
		w.add(t, "QuestionnaireResponse", "r", "", qr("r", vsURL+"|2.0#q"))
		full, err := w.include(t, "ValueSet", []query.Identified{vs}, nil, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "control: with Canonicals", full, []string{"QuestionnaireResponse/r"})
		back := struct{ query.Resources }{w.mem}
		got, err := w.include(t, "ValueSet", []query.Identified{vs}, back, nil, "_revinclude", "QuestionnaireResponse:questionnaire")
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "without Canonicals", got, nil)
		if !slices.Contains(w.noteKinds(), query.NoteCanonicalNotResolved) {
			t.Errorf("notes %v, want NoteCanonicalNotResolved", w.noteKinds())
		}
	})
}
