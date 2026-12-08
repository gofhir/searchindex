package definitions_test

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Casos de precedencia con packages sintéticos (plan 009, criterio 2): los de
// la ADR-009, reescritos sobre fhirpkg. La precedencia es la de la ADR-003 de
// fhirpkg: selección, no experimental, nivel más cercano, núcleo, sin resolver.
// Cada caso conserva su resultado; el único cambio frente a la ADR-009 es el
// paso del núcleo (core-first), que decide entre candidatas del mismo nivel si
// una es del núcleo y la otra de una guía. Los valores esperados están escritos
// a mano desde esas reglas, no corridos.

func sel(typ, url string) fhirpkg.Selection { return fhirpkg.Selection{Type: typ, URL: url} }

// TestResolutionRules: cada caso es un fixture con el ganador y la regla
// escritos a mano.
func TestResolutionRules(t *testing.T) {
	cases := []struct {
		name       string
		sps        []map[string]any
		sel        []fhirpkg.Selection
		winner     string // id; "" si queda sin resolver
		rule       string
		candidates []string
	}{
		// no experimental
		{name: "R1: experimental loses to an absent flag", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1: same, URLs in the other ASCII order", sps: []map[string]any{synthSP("b", "x", patient, nil), synthSP("a", "x", patient, true)}, winner: "b", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1: explicit false is not experimental", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", patient, false)}, winner: "b", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1 before R0: the type's experimental loses to the inherited one", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", resrc, nil)}, winner: "b", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1 does not decide when all are experimental (R0 does)", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", resrc, true)}, winner: "a", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b"}},
		{name: "R1 does not decide when all are experimental (same level: unresolved)", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", patient, true)}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b"}},
		{name: "R1 narrows and R0 decides", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", resrc, nil), synthSP("c", "x", patient, true)}, winner: "a", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b", "c"}},
		{name: "R1 narrows to two at the same level: unresolved", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil), synthSP("c", "x", resrc, nil)}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b", "c"}},
		// el más cercano
		{name: "R0: DomainResource over Resource", sps: []map[string]any{synthSP("a", "x", domain, nil), synthSP("b", "x", resrc, nil)}, winner: "a", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b"}},
		{name: "R0: the Resource one first in ASCII order does not win", sps: []map[string]any{synthSP("a", "x", resrc, nil), synthSP("b", "x", domain, nil)}, winner: "b", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b"}},
		{name: "R0: type, DomainResource and Resource", sps: []map[string]any{synthSP("a", "x", resrc, nil), synthSP("b", "x", domain, nil), synthSP("c", "x", patient, nil)}, winner: "c", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b", "c"}},
		{name: "unresolved: two at the same level in one package", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b"}},
		{name: "two at DomainResource and one at Patient is not unresolved", sps: []map[string]any{synthSP("a", "x", domain, nil), synthSP("b", "x", domain, nil), synthSP("c", "x", patient, nil)}, winner: "c", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b", "c"}},
		// selección
		{name: "Select over R1", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"b")}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select over R0", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", resrc, nil)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"b")}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select over unresolved", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"a")}, winner: "a", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select applies to any base of the SearchParameter, not only the first", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", []string{"Observation", "Patient"}, nil)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"b")}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select applies to an inherited SearchParameter", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", resrc, nil)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"b")}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select of another type does not decide", sps: []map[string]any{synthSP("a", "x", []string{"Patient", "Observation"}, nil), synthSP("b", "x", []string{"Patient", "Observation"}, true)}, sel: []fhirpkg.Selection{sel("Observation", exNS+"b")}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "Select with a canonical |version", sps: []map[string]any{synthSP("a", "x", patient, nil), withField(synthSP("b", "x", patient, true), "version", "2.0")}, sel: []fhirpkg.Selection{sel("Patient", exNS+"b|2.0")}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select with another |version is not found: R1 decides", sps: []map[string]any{synthSP("a", "x", patient, nil), withField(synthSP("b", "x", patient, true), "version", "2.0")}, sel: []fhirpkg.Selection{sel("Patient", exNS+"b|3.0")}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "two different Selects for the same code: unresolved", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"a"), sel("Patient", exNS+"b")}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b"}},
		{name: "the same Select twice is one choice", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}, sel: []fhirpkg.Selection{{Type: "Patient", URL: exNS + "a", Source: "cs1"}, {Type: "Patient", URL: exNS + "a", Source: "cs2"}}, winner: "a", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		// una selección inválida no decide ni falla
		{name: "Select of a URL that does not exist is ignored", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"nope")}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "Select of a type the URL does not apply to is ignored", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true), synthSP("c", "y", []string{"Observation"}, nil)}, sel: []fhirpkg.Selection{sel("Patient", exNS+"c")}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := synthContext(t, []synthPkg{synthCore(c.sps...)}, fhirpkg.WithSelection(c.sel))
			set, err := definitions.FromContext(ctx)
			if err != nil {
				t.Fatalf("FromContext: %v", err)
			}
			got, ok := find(set.Conflicts(), "Patient", "x")
			if !ok {
				t.Fatalf("no conflict for (Patient, x): %+v", set.Conflicts())
			}
			want := searchindex.Conflict{ResourceType: "Patient", Code: "x", URLs: ex(c.candidates...), Rule: c.rule}
			if c.winner != "" {
				want.Winner = exNS + c.winner
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("conflict\n got  %+v\n want %+v", got, want)
			}
			if gotURL := paramURL(set, "Patient", "x"); gotURL != want.Winner {
				t.Errorf("SearchParameters(Patient) has x = %q, want %q", gotURL, want.Winner)
			}
			// Los perdedores y los sin resolver siguen por URL (los composites
			// resuelven sus componentes por URL).
			for _, id := range c.candidates {
				if _, ok := set.SearchParameterByURL(exNS + id); !ok {
					t.Errorf("SearchParameterByURL(%s) lost", id)
				}
			}
			// La misma resolución después de Encode y Load.
			if !set.Equal(roundTrip(t, ctx)) {
				t.Error("Load(Encode(DataFromContext(c))) is not Equal to FromContext(c)")
			}
		})
	}
}

// El paso del núcleo, nuevo frente a la ADR-009 (tabla de D1): entre candidatas
// del mismo nivel, la del núcleo gana a la de una guía. Con las dos en guías, o
// las dos en el núcleo, no decide.
func TestCoreWinsAmongTheSameLevel(t *testing.T) {
	core := func(sps ...map[string]any) synthPkg { return synthCore(sps...) }
	cases := []struct {
		name   string
		pkgs   []synthPkg
		winner string
		rule   string
	}{
		{"core against a guide at the same level", []synthPkg{core(synthSP("c", "x", patient, nil)), synthIG("ig.one", synthSP("g", "x", patient, nil))}, "c", searchindex.ConflictCore},
		{"the same, the guide's URL first in ASCII order", []synthPkg{core(synthSP("z", "x", patient, nil)), synthIG("ig.one", synthSP("a", "x", patient, nil))}, "z", searchindex.ConflictCore},
		{"two guides at the same level are unresolved", []synthPkg{core(), synthIG("ig.one", synthSP("g1", "x", patient, nil)), synthIG("ig.two", synthSP("g2", "x", patient, nil))}, "", searchindex.ConflictUnresolved},
		{"the closest level decides before the core", []synthPkg{core(synthSP("c", "x", resrc, nil)), synthIG("ig.one", synthSP("g", "x", patient, nil))}, "g", searchindex.ConflictClosestBase},
		{"not experimental decides before the core", []synthPkg{core(synthSP("c", "x", patient, true)), synthIG("ig.one", synthSP("g", "x", patient, nil))}, "g", searchindex.ConflictExperimental},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := synthSet(t, c.pkgs)
			got, ok := find(set.Conflicts(), "Patient", "x")
			if !ok || got.Rule != c.rule {
				t.Fatalf("conflict %+v (found %v), want rule %s", got, ok, c.rule)
			}
			want := ""
			if c.winner != "" {
				want = exNS + c.winner
			}
			if got.Winner != want || paramURL(set, "Patient", "x") != want {
				t.Errorf("winner %q / %q, want %q", got.Winner, paramURL(set, "Patient", "x"), want)
			}
		})
	}
}

// Un par bloqueado con una sola candidata se conserva como conflicto sin
// resolver (D1): dos definiciones distintas de la misma URL que ningún paso
// separa bloquean el código aunque la URL sea una sola. Unsupported tiene que
// verlo, y el código no está en SearchParameters.
func TestBlockedPairWithOneCandidateIsKept(t *testing.T) {
	a := synthSP("a", "x", patient, nil)
	b := withField(synthSP("a", "x", patient, nil), "expression", "Resource.meta.versionId")
	for _, c := range []struct {
		name string
		pkgs []synthPkg
	}{
		{"the same URL, two different definitions", []synthPkg{synthCore(), synthIG("ig.one", a), synthIG("ig.two", b)}},
		{"the same, one of them also has a sibling", []synthPkg{synthCore(synthSP("s", "x", patient, nil)), synthIG("ig.one", a), synthIG("ig.two", b)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := synthContext(t, c.pkgs)
			set, err := definitions.FromContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := find(set.Conflicts(), "Patient", "x")
			if !ok || got.Rule != searchindex.ConflictUnresolved || got.Winner != "" {
				t.Fatalf("conflict %+v (found %v), want unresolved without winner", got, ok)
			}
			if !slices.Contains(got.URLs, exNS+"a") {
				t.Errorf("URLs %v must list the blocking URL", got.URLs)
			}
			if u := paramURL(set, "Patient", "x"); u != "" {
				t.Errorf("Patient x = %q, want the code unresolved", u)
			}
			if !set.Equal(roundTrip(t, ctx)) {
				t.Error("round trip changed the set")
			}
		})
	}
	// Con una sola candidata bloqueada la lista de URL tiene un elemento.
	set := synthSet(t, []synthPkg{synthCore(), synthIG("ig.one", a), synthIG("ig.two", b)})
	if got, _ := find(set.Conflicts(), "Patient", "x"); !reflect.DeepEqual(got.URLs, ex("a")) {
		t.Errorf("URLs = %v, want the one blocked URL", got.URLs)
	}
}

// Un perdedor se quita solo del tipo donde pierde: a (Patient y Observation)
// pierde en Patient contra b, y en Observation es la única candidata.
func TestLoserOnlyLeavesTheTypeWhereItLoses(t *testing.T) {
	set := synthSet(t, []synthPkg{synthCore(synthSP("a", "x", []string{"Patient", "Observation"}, nil), synthSP("b", "x", patient, nil))},
		fhirpkg.WithSelection([]fhirpkg.Selection{sel("Patient", exNS+"b")}))
	if got := paramURL(set, "Patient", "x"); got != exNS+"b" {
		t.Errorf("Patient x = %q, want b", got)
	}
	if got := paramURL(set, "Observation", "x"); got != exNS+"a" {
		t.Errorf("Observation x = %q, want a (it is the only candidate there)", got)
	}
	if _, ok := find(set.Conflicts(), "Observation", "x"); ok {
		t.Error("Observation x is not a conflict")
	}
}

// Un código con una sola candidata no es un conflicto, ni con una selección.
func TestSingleCandidateIsNotAConflict(t *testing.T) {
	ctx := synthContext(t, []synthPkg{synthCore(synthSP("a", "x", patient, nil))}, fhirpkg.WithSelection([]fhirpkg.Selection{sel("Patient", exNS+"a")}))
	set, err := definitions.FromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(set.Conflicts()); n != 0 {
		t.Errorf("%d conflicts, want 0: %+v", n, set.Conflicts())
	}
	if got := paramURL(set, "Patient", "x"); got != exNS+"a" {
		t.Errorf("Patient x = %q", got)
	}
	if res := ctx.Selections(); len(res) != 1 || !res[0].Applied || res[0].Diagnostic != "" {
		t.Errorf("Selections: %+v", res)
	}
}

// Una selección inválida no hace fallar la carga (los CapabilityStatement
// publicados traen selecciones inválidas): queda en Context.Selections con su
// diagnóstico, y definitions no la reinterpreta (D2).
func TestSelectionDiagnostics(t *testing.T) {
	sps := []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true), synthSP("o", "y", []string{"Observation"}, nil),
		withField(synthSP("v", "z", patient, nil), "version", "1.0")}
	cases := []struct {
		name    string
		sel     fhirpkg.Selection
		applied bool
	}{
		{"valid", fhirpkg.Selection{Type: "Patient", URL: exNS + "a", Source: "cs"}, true},
		{"SearchParameter of another type", sel("Patient", exNS+"o"), false},
		{"URL that does not exist", sel("Patient", exNS+"nope"), false},
		{"canonical with another version", sel("Patient", exNS+"v|2.0"), false},
		{"canonical with the version", sel("Patient", exNS+"v|1.0"), true},
		{"type that does not exist", sel("Nothing", exNS+"a"), false},
		{"abstract type", sel("DomainResource", exNS+"a"), false},
		{"SearchParameter that does not apply to the type", sel("Observation", exNS+"a"), false},
		{"empty URL", sel("Patient", ""), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := synthContext(t, []synthPkg{synthCore(sps...)}, fhirpkg.WithSelection([]fhirpkg.Selection{c.sel}))
			set, err := definitions.FromContext(ctx)
			if err != nil {
				t.Fatalf("an invalid selection must not fail the load: %v", err)
			}
			res := ctx.Selections()
			if len(res) != 1 || res[0].Selection != c.sel || res[0].Applied != c.applied || (res[0].Diagnostic == "") != c.applied {
				t.Errorf("Selections: %+v, want %+v applied %v", res, c.sel, c.applied)
			}
			// Ninguna selección de este fixture cambia x: las inválidas no
			// cuentan y la válida elige a, que también gana por no ser experimental.
			if got := paramURL(set, "Patient", "x"); got != exNS+"a" {
				t.Errorf("Patient x = %q, want a", got)
			}
		})
	}
}

// Conflicts devuelve una copia ordenada por (tipo, código).
func TestConflictsSortedAndCopied(t *testing.T) {
	set := synthSet(t, []synthPkg{synthCore(
		synthSP("a", "zz", patient, nil), synthSP("b", "zz", patient, true), synthSP("c", "aa", domain, nil), synthSP("d", "aa", resrc, nil),
		synthSP("e", "mm", []string{"Observation", "Patient"}, nil), synthSP("f", "mm", []string{"Observation", "Patient"}, true))})
	cs := set.Conflicts()
	// aa: Patient, Observation y Bundle no (Bundle no hereda de DomainResource, pero sí
	// de Resource: aa tiene una sola candidata ahí); mm: Observation y Patient; zz: Patient.
	if len(cs) != 5 {
		t.Fatalf("%d conflicts: %+v", len(cs), cs)
	}
	if !sort.SliceIsSorted(cs, func(i, j int) bool {
		if cs[i].ResourceType != cs[j].ResourceType {
			return cs[i].ResourceType < cs[j].ResourceType
		}
		return cs[i].Code < cs[j].Code
	}) {
		t.Errorf("Conflicts not sorted by (type, code): %+v", cs)
	}
	for _, c := range cs {
		if !sort.StringsAreSorted(c.URLs) {
			t.Errorf("URLs not sorted: %+v", c)
		}
	}
	cs[0].Code = "mutated"
	cs[0].URLs[0] = "mutated"
	if again := set.Conflicts(); again[0].Code == "mutated" || again[0].URLs[0] == "mutated" {
		t.Error("Conflicts returns its internal state")
	}
}

// TestResolutionMetamorphic: la resolución no depende del orden de las raíces
// del lock ni del orden ASCII de las URL.
func TestResolutionMetamorphic(t *testing.T) {
	type spec struct {
		id, code string
		bases    []string
		exp      any
	}
	specs := []spec{
		{"p1", "x", patient, nil}, {"p2", "x", patient, true}, // no experimental
		{"p3", "y", domain, nil}, {"p4", "y", resrc, nil}, // el más cercano
		{"p5", "z", patient, nil}, {"p6", "z", patient, nil}, // sin resolver
		{"p7", "w", patient, true}, {"p8", "w", resrc, nil}, // no experimental antes que el más cercano
		{"p9", "v", []string{"Observation", "Patient"}, nil}, {"p10", "v", []string{"Patient"}, nil}, // sin resolver en Patient
	}
	rename := func(i int, flip bool) string {
		if flip {
			return fmt.Sprintf("n%02d", 99-i)
		}
		return fmt.Sprintf("n%02d", i)
	}
	build := func(t *testing.T, flip, swapIGs bool) *definitions.Set {
		var core, ig1, ig2 []map[string]any
		for i, s := range specs {
			sp := synthSP(rename(i, flip), s.code, s.bases, s.exp)
			switch i % 3 {
			case 0:
				core = append(core, sp)
			case 1:
				ig1 = append(ig1, sp)
			default:
				ig2 = append(ig2, sp)
			}
		}
		pkgs := []synthPkg{synthCore(core...), synthIG("ig.one", ig1...), synthIG("ig.two", ig2...)}
		if swapIGs {
			pkgs = []synthPkg{pkgs[0], pkgs[2], pkgs[1]}
		}
		return synthSet(t, pkgs)
	}
	normalize := func(set *definitions.Set, flip bool) string {
		back := map[string]string{}
		for i, s := range specs {
			back[exNS+rename(i, flip)] = s.id
		}
		var b strings.Builder
		for _, c := range set.Conflicts() {
			var ids []string
			for _, u := range c.URLs {
				ids = append(ids, back[u])
			}
			sort.Strings(ids)
			fmt.Fprintf(&b, "%s/%s %v -> %q %s\n", c.ResourceType, c.Code, ids, back[c.Winner], c.Rule)
		}
		for _, typ := range []string{"Patient", "Observation", "Bundle"} {
			var ids []string
			for _, p := range set.SearchParameters(typ) {
				ids = append(ids, p.Code+"="+back[p.URL])
			}
			sort.Strings(ids)
			fmt.Fprintf(&b, "%s: %v\n", typ, ids)
		}
		return b.String()
	}
	base := normalize(build(t, false, false), false)
	if !strings.Contains(base, "Patient/x") || !strings.Contains(base, `"p1" not-experimental`) || !strings.Contains(base, `"" unresolved`) || !strings.Contains(base, "core-first") {
		t.Fatalf("the baseline does not exercise the rules:\n%s", base)
	}
	for _, v := range []struct {
		name       string
		flip, swap bool
	}{
		{"URLs renamed to invert their ASCII order", true, false},
		{"guides in the other order", false, true},
		{"both", true, true},
	} {
		t.Run(v.name, func(t *testing.T) {
			if got := normalize(build(t, v.flip, v.swap), v.flip); got != base {
				t.Errorf("resolution changed:\n%s\nwant\n%s", got, base)
			}
		})
	}
}

// R5 y R4: el ausente es no experimental en las tres series (R5 lo dice en
// meaningWhenMissing; R4 y R4B se tratan igual).
func TestAbsentExperimentalIsNotExperimentalPerSeries(t *testing.T) {
	for _, c := range []struct{ name, pkg, version string }{{"R4", "hl7.fhir.r4.core", "4.0.1"}, {"R4B", "hl7.fhir.r4b.core", "4.3.0"}, {"R5", "hl7.fhir.r5.core", "5.0.0"}} {
		t.Run(c.name, func(t *testing.T) {
			set := synthSet(t, []synthPkg{synthCoreOf(c.pkg, c.version, synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true))})
			if got := paramURL(set, "Patient", "x"); got != exNS+"a" {
				t.Errorf("Patient x = %q, want a", got)
			}
			if set.FHIRVersion() != c.version {
				t.Errorf("FHIRVersion = %q, want %q", set.FHIRVersion(), c.version)
			}
		})
	}
}

// Equal compara lo que decide el comportamiento: la resolución efectiva (los
// conflictos y los parámetros por tipo), no solo el catálogo.
func TestEqualComparesEffectiveResolution(t *testing.T) {
	sps := []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}
	plain := synthSet(t, []synthPkg{synthCore(sps...)})
	picked := synthSet(t, []synthPkg{synthCore(sps...)}, fhirpkg.WithSelection([]fhirpkg.Selection{{Type: "Patient", URL: exNS + "a", Source: "cs"}}))
	again := synthSet(t, []synthPkg{synthCore(sps...)}, fhirpkg.WithSelection([]fhirpkg.Selection{{Type: "Patient", URL: exNS + "a", Source: "cs"}}))
	if plain.Equal(picked) || picked.Equal(plain) {
		t.Error("sets differing only in the selection must not be Equal")
	}
	if !picked.Equal(again) {
		t.Error("the same selection must be Equal")
	}
	if plain.Fingerprint() == picked.Fingerprint() {
		t.Error("the fingerprint must see the selection")
	}
	if picked.Fingerprint() != again.Fingerprint() {
		t.Error("the same content must have the same fingerprint")
	}
}
