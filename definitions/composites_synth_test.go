package definitions_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"
	r4 "github.com/gofhir/models/r4/v2"
	r4b "github.com/gofhir/models/r4b/v2"
	r5 "github.com/gofhir/models/r5/v2"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Criterio 6 del plan 009: un composite sigue resolviendo sus componentes por URL
// aunque el componente no esté en SearchParameters(tipo). Packages sintéticos;
// los esperados salen de SearchParameter.component.definition, que es un
// canonical (R4 searchparameter-definitions.html), no de correr el código.

func compositeSP(id string, bases []string, components ...string) map[string]any {
	var comps []any
	for _, c := range components {
		comps = append(comps, map[string]any{"definition": c, "expression": "id"})
	}
	return withField(withField(synthSP(id, "c-"+id, bases, nil), "type", "composite"), "component", comps)
}

func TestCompositeComponentThatLosesItsCodeStillResolves(t *testing.T) {
	core := synthSP("a", "x", patient, nil)
	loser := synthSP("b", "x", patient, nil)
	ctx := synthContext(t, []synthPkg{synthCore(core, compositeSP("c", patient, exNS+"b")), synthIG("ig.one", loser)})
	set, err := definitions.FromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u := paramURL(set, "Patient", "x"); u != exNS+"a" {
		t.Fatalf("Patient x = %q, want the core's", u)
	}
	if sp, ok := set.SearchParameterByURL(exNS + "b"); !ok || sp.URL != exNS+"b" {
		t.Error("the losing component does not resolve by URL")
	}
	if !set.Equal(roundTrip(t, ctx)) {
		t.Error("round trip changed the set")
	}
}

func TestCompositeClosureIsTransitiveAndVersioned(t *testing.T) {
	// Ni b ni c tienen base: solo se llega a ellos por los componentes.
	c := withField(synthSP("c", "cc", nil, nil), "version", "2")
	b := withField(compositeSP("b", nil, exNS+"c|2"), "version", "1")
	ctx := synthContext(t, []synthPkg{synthCore(compositeSP("a", patient, exNS+"b|1"), b, c)})
	set, err := definitions.FromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, canonical := range []string{exNS + "b", exNS + "b|1", exNS + "c", exNS + "c|2"} {
		if _, ok := set.SearchParameterByURL(canonical); !ok {
			t.Errorf("%s does not resolve", canonical)
		}
	}
	if _, ok := set.SearchParameterByURL(exNS + "c|3"); ok {
		t.Error("a component with another version resolves")
	}
	if !set.Equal(roundTrip(t, ctx)) {
		t.Error("round trip changed the set")
	}
}

func TestCompositeWithMissingComponentIsKept(t *testing.T) {
	ctx := synthContext(t, []synthPkg{synthCore(compositeSP("a", patient, exNS+"nope"))})
	set, err := definitions.FromContext(ctx)
	if err != nil {
		t.Fatalf("a missing component must not fail the load: %v", err)
	}
	found := false
	for _, sp := range set.AllSearchParameters() {
		found = found || sp.URL == exNS+"a"
	}
	if !found {
		t.Error("the composite is not in the catalog")
	}
	if _, ok := set.SearchParameterByURL(exNS + "nope"); ok {
		t.Error("the missing component resolves")
	}
	if !set.Equal(roundTrip(t, ctx)) {
		t.Error("round trip changed the set")
	}
}

func TestEqualSeesBindingsAndArrayPaths(t *testing.T) {
	ctx := synthContext(t, []synthPkg{synthCore(synthSP("a", "x", patient, nil))})
	d1, err := definitions.DataFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := definitions.DataFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d2.BindingSystems["Patient.zzz"] = "http://example.org/s"
	if loadData(t, d1).Equal(loadData(t, d2)) {
		t.Error("sets differing only in a binding system are Equal")
	}
}

// D6 y D4 del plan 009: una referencia de componente que el Context no resuelve
// (dos versiones de la URL sin ganadora) no puede resolver en el Set por otra
// versión de la misma URL que entró por otro componente. Falla cerrado.
func TestAmbiguousComponentAfterPinnedComponentFailsClosed(t *testing.T) {
	a := withField(synthSP("part", "p", nil, nil), "version", "draft-a")
	b := withField(synthSP("part", "p", nil, nil), "version", "draft-b")
	b["expression"] = "Resource.meta.versionId"
	for name, refs := range map[string][]string{
		"pinned first":   {exNS + "part|draft-a", exNS + "part"},
		"unpinned first": {exNS + "part", exNS + "part|draft-a"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := synthContext(t, []synthPkg{synthCore(compositeSP("comp", patient, refs...), a), synthIG("ig.one", b)})
			set, err := definitions.FromContext(ctx)
			if err == nil {
				if _, ok := set.SearchParameterByURL(exNS + "part"); ok {
					t.Fatal("the unresolved canonical resolves in the Set")
				}
			}
		})
	}
}

// D4: consultar una definición no puede cambiar el catálogo ni, por tanto, lo que
// representa la huella.
func TestAccessorsReturnIndependentCopies(t *testing.T) {
	core := synthCore(withField(compositeSP("comp", patient, exNS+"part"), "target", []any{"Patient"}), synthSP("part", "p", patient, nil))
	set := synthSet(t, []synthPkg{core})
	fp := set.Fingerprint()
	scribble := func(sp searchindex.SearchParameter) {
		for i := range sp.Base {
			sp.Base[i] = "X"
		}
		for i := range sp.Targets {
			sp.Targets[i] = "X"
		}
		for i := range sp.Components {
			sp.Components[i].Expression = "X"
		}
	}
	byURL, _ := set.SearchParameterByURL(exNS + "comp")
	scribble(byURL)
	for _, sp := range set.SearchParameters("Patient") {
		scribble(sp)
	}
	for _, sp := range set.AllSearchParameters() {
		scribble(sp)
	}
	again, _ := set.SearchParameterByURL(exNS + "comp")
	if again.Components[0].Expression == "X" || again.Base[0] == "X" || again.Targets[0] == "X" {
		t.Errorf("an accessor shares memory with the catalog: %+v", again)
	}
	for _, sp := range set.SearchParameters("Patient") {
		if sp.URL == exNS+"comp" && sp.Components[0].Expression == "X" {
			t.Error("SearchParameters shares memory")
		}
	}
	if !set.Equal(roundTrip(t, synthContext(t, []synthPkg{core}))) || set.Fingerprint() != fp {
		t.Error("the set no longer equals its source")
	}
}

// D6 del plan 009 (fuera de alcance: references.html#contained): un componente que
// apunta a un recurso contenido no tiene URL propia y no entra al catálogo. El
// composite queda, FromContext no falla (tampoco con dos composites así) y el
// extractor lo informa como «definition not found».
func TestContainedComponentIsNotInTheCatalog(t *testing.T) {
	for _, series := range []struct {
		name, version string
		model         fhirpath.Model
	}{
		{"hl7.fhir.r4.core", "4.0.1", r4.FHIRPathModel()},
		{"hl7.fhir.r4b.core", "4.3.0", r4b.FHIRPathModel()},
		{"hl7.fhir.r5.core", "5.0.0", r5.FHIRPathModel()},
	} {
		for _, form := range []string{"#part", "|1#part"} {
			for _, n := range []int{1, 2} {
				t.Run(fmt.Sprintf("%s %s %d", series.name, form, n), func(t *testing.T) {
					var sps []map[string]any
					var ids []string
					for i := 1; i <= n; i++ {
						id := fmt.Sprintf("comp%d", i)
						part := synthSP("part", "p", patient, nil)
						delete(part, "url")
						part["id"] = "part"
						comp := compositeSP(id, patient, exNS+id+form)
						comp["version"] = "1"
						comp["expression"] = "Patient"
						comp["contained"] = []any{part}
						sps = append(sps, comp)
						ids = append(ids, "c-"+id)
					}
					ctx := synthContext(t, []synthPkg{synthCoreOf(series.name, series.version, sps...)})
					set, err := definitions.FromContext(ctx)
					if err != nil {
						t.Fatalf("a contained component must not fail the load: %v", err)
					}
					for _, sp := range set.AllSearchParameters() {
						if sp.URL == "" {
							t.Errorf("an entry without URL in the catalog: %+v", sp)
						}
					}
					if !set.Equal(roundTrip(t, ctx)) {
						t.Error("round trip changed the set")
					}
					x, err := searchindex.New(searchindex.Config{Definitions: set, Model: series.model})
					if err != nil {
						t.Fatal(err)
					}
					for _, id := range ids {
						found := false
						for _, u := range x.Unsupported() {
							found = found || (u.Param == id && strings.Contains(u.Reason, "definition not found"))
						}
						if !found {
							t.Errorf("%s is not in Unsupported as definition not found: %+v", id, x.Unsupported())
						}
					}
				})
			}
		}
	}
}
