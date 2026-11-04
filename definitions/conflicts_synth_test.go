package definitions_test

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Los packages de este archivo son FIXTURES SINTÉTICOS DE TEST, no packages
// publicados (plan 006 §3). Cada caso nombra la regla que ejerce; las reglas
// y su fuente están en la ADR-009:
//   - R1: SearchParameter.experimental (R4, R4B y R5, "for testing purposes ...
//     not intended to be used for genuine usage"). Ausente cuenta como no
//     experimental: lo dice R5 en meaningWhenMissing ("If absent, this resource
//     is treated as though it is not experimental") y R4 y R4B se tratan igual.
//   - R0: el tipo más cercano en la cadena baseDefinition gana.
//   - Selección: CapabilityStatement.rest.resource.searchParam.definition.

const exNS = "http://example.org/SearchParameter/"

type tarEntry struct {
	name string
	v    any
}

// writeTgz escribe un .tgz con las entradas en el orden dado.
func writeTgz(t *testing.T, file string, entries []tarEntry) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		raw, err := json.Marshal(e.v)
		if err != nil {
			t.Fatal(err)
		}
		if err := tw.WriteHeader(&tar.Header{Name: "package/" + e.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(raw))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

// synthSDs son los StructureDefinition del fixture: Resource y DomainResource
// abstractos; Patient y Observation heredan de DomainResource; Bundle, de
// Resource.
func synthSDs() []tarEntry {
	sd := func(typ, base string, abstract bool) tarEntry {
		m := map[string]any{"resourceType": "StructureDefinition", "kind": "resource", "derivation": "specialization", "type": typ, "abstract": abstract}
		if base != "" {
			m["baseDefinition"] = "http://hl7.org/fhir/StructureDefinition/" + base
		}
		return tarEntry{"sd-" + typ + ".json", m}
	}
	return []tarEntry{sd("Resource", "", true), sd("DomainResource", "Resource", true), sd("Patient", "DomainResource", false),
		sd("Observation", "DomainResource", false), sd("Bundle", "Resource", false)}
}

// synthSP arma un SearchParameter del fixture. experimental: nil lo omite.
func synthSP(id, code string, bases []string, experimental any) map[string]any {
	m := map[string]any{"resourceType": "SearchParameter", "url": exNS + id, "code": code, "status": "active", "type": "token", "base": bases, "expression": "Resource.id"}
	if experimental != nil {
		m["experimental"] = experimental
	}
	return m
}

// synthIG escribe un package con los SD del fixture y los SearchParameter dados;
// reverse invierte el orden de las entradas del tar.
func synthIG(t *testing.T, dir, name, version string, fhirVersions []string, reverse bool, sps ...map[string]any) string {
	t.Helper()
	manifest := map[string]any{"name": name, "version": version}
	if fhirVersions != nil {
		manifest["fhirVersions"] = fhirVersions
	}
	entries := []tarEntry{{"package.json", manifest}}
	entries = append(entries, synthSDs()...)
	for i, sp := range sps {
		entries = append(entries, tarEntry{fmt.Sprintf("sp%02d.json", i), sp})
	}
	if reverse {
		slices.Reverse(entries)
	}
	file := filepath.Join(dir, fmt.Sprintf("%s-%s.tgz", name, version))
	writeTgz(t, file, entries)
	return file
}

func synthCore(t *testing.T, dir string, reverse bool, sps ...map[string]any) string {
	return synthIG(t, dir, "hl7.fhir.r4.core", "4.0.1", nil, reverse, sps...)
}

func find(cs []searchindex.Conflict, typ, code string) (searchindex.Conflict, bool) {
	for _, c := range cs {
		if c.ResourceType == typ && c.Code == code {
			return c, true
		}
	}
	return searchindex.Conflict{}, false
}

func paramURL(s *definitions.Set, typ, code string) string {
	for _, p := range s.SearchParameters(typ) {
		if p.Code == code {
			return p.URL
		}
	}
	return ""
}

func ex(ids ...string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = exNS + id
	}
	sort.Strings(out)
	return out
}

var (
	patient = []string{"Patient"}
	domain  = []string{"DomainResource"}
	resrc   = []string{"Resource"}
)

// TestResolutionRules: cada caso es un fixture con el ganador y la regla
// escritos a mano desde la regla de la ADR-009, no corridos.
func TestResolutionRules(t *testing.T) {
	cases := []struct {
		name       string
		sps        []map[string]any
		sel        []definitions.Selection
		winner     string // id; "" si queda sin resolver
		rule       string
		candidates []string
	}{
		// R1
		{name: "R1: experimental loses to an absent flag", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1: same, URLs in the other ASCII order", sps: []map[string]any{synthSP("b", "x", patient, nil), synthSP("a", "x", patient, true)}, winner: "b", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1: explicit false is not experimental", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", patient, false)}, winner: "b", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1 before R0: the type's experimental loses to the inherited one", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", resrc, nil)}, winner: "b", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "R1 does not decide when all are experimental (R0 does)", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", resrc, true)}, winner: "a", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b"}},
		{name: "R1 does not decide when all are experimental (same level: unresolved)", sps: []map[string]any{synthSP("a", "x", patient, true), synthSP("b", "x", patient, true)}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b"}},
		{name: "R1 narrows and R0 decides", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", resrc, nil), synthSP("c", "x", patient, true)}, winner: "a", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b", "c"}},
		{name: "R1 narrows to two at the same level: unresolved", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil), synthSP("c", "x", resrc, nil)}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b", "c"}},
		// R0
		{name: "R0: DomainResource over Resource (neither is the exact type)", sps: []map[string]any{synthSP("a", "x", domain, nil), synthSP("b", "x", resrc, nil)}, winner: "a", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b"}},
		{name: "R0: the Resource one first in ASCII order does not win", sps: []map[string]any{synthSP("a", "x", resrc, nil), synthSP("b", "x", domain, nil)}, winner: "b", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b"}},
		{name: "R0: type, DomainResource and Resource", sps: []map[string]any{synthSP("a", "x", resrc, nil), synthSP("b", "x", domain, nil), synthSP("c", "x", patient, nil)}, winner: "c", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b", "c"}},
		{name: "unresolved: two at the same level", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b"}},
		{name: "unresolved: two at DomainResource and one at Patient is not unresolved", sps: []map[string]any{synthSP("a", "x", domain, nil), synthSP("b", "x", domain, nil), synthSP("c", "x", patient, nil)}, winner: "c", rule: searchindex.ConflictClosestBase, candidates: []string{"a", "b", "c"}},
		// Selección
		{name: "Select over R1", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "b"}}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select over R0", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", resrc, nil)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "b"}}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select over unresolved", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "a"}}, winner: "a", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select applies to any base of the SearchParameter, not only the first", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", []string{"Observation", "Patient"}, nil)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "b"}}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select applies to an inherited SearchParameter", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", resrc, nil)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "b"}}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select of another type does not decide", sps: []map[string]any{synthSP("a", "x", []string{"Patient", "Observation"}, nil), synthSP("b", "x", []string{"Patient", "Observation"}, true)}, sel: []definitions.Selection{{Type: "Observation", URL: exNS + "b"}}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "Select with a canonical |version", sps: []map[string]any{synthSP("a", "x", patient, nil), withVersion(synthSP("b", "x", patient, true), "2.0")}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "b|2.0"}}, winner: "b", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		{name: "Select with another |version is not found: R1 decides", sps: []map[string]any{synthSP("a", "x", patient, nil), withVersion(synthSP("b", "x", patient, true), "2.0")}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "b|3.0"}}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "two different Selects for the same code: unresolved", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "a"}, {Type: "Patient", URL: exNS + "b"}}, winner: "", rule: searchindex.ConflictUnresolved, candidates: []string{"a", "b"}},
		{name: "the same Select twice is one choice", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "a", Source: "cs1"}, {Type: "Patient", URL: exNS + "a", Source: "cs2"}}, winner: "a", rule: searchindex.ConflictSelection, candidates: []string{"a", "b"}},
		// Invalid selections do not decide and do not fail
		{name: "Select of a URL that does not exist is ignored", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "nope"}}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
		{name: "Select of a type the URL does not apply to is ignored", sps: []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true), synthSP("c", "y", []string{"Observation"}, nil)}, sel: []definitions.Selection{{Type: "Patient", URL: exNS + "c"}}, winner: "a", rule: searchindex.ConflictExperimental, candidates: []string{"a", "b"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			set, err := definitions.LoadPackagesWith(definitions.Options{Select: c.sel}, synthCore(t, dir, false, c.sps...))
			if err != nil {
				t.Fatalf("LoadPackagesWith: %v", err)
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
			// Los perdedores y los sin resolver siguen en AllSearchParameters y por URL
			// (los composites resuelven sus componentes por URL).
			for _, id := range c.candidates {
				if _, ok := set.SearchParameterByURL(exNS + id); !ok {
					t.Errorf("SearchParameterByURL(%s) lost", id)
				}
			}
			if n := len(set.AllSearchParameters()); n < len(c.candidates) {
				t.Errorf("AllSearchParameters has %d, want at least %d", n, len(c.candidates))
			}
		})
	}
}

func withVersion(sp map[string]any, v string) map[string]any {
	sp["version"] = v
	return sp
}

// Un perdedor se quita solo del tipo donde pierde: a (Patient y Observation)
// pierde en Patient contra b, y en Observation es la única candidata.
func TestLoserOnlyLeavesTheTypeWhereItLoses(t *testing.T) {
	dir := t.TempDir()
	set, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{{Type: "Patient", URL: exNS + "b"}}},
		synthCore(t, dir, false, synthSP("a", "x", []string{"Patient", "Observation"}, nil), synthSP("b", "x", patient, nil)))
	if err != nil {
		t.Fatal(err)
	}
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

// Un código con una sola candidata no es un conflicto, ni con Select.
func TestSingleCandidateIsNotAConflict(t *testing.T) {
	dir := t.TempDir()
	set, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{{Type: "Patient", URL: exNS + "a"}}},
		synthCore(t, dir, false, synthSP("a", "x", patient, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(set.Conflicts()); n != 0 {
		t.Errorf("%d conflicts, want 0: %+v", n, set.Conflicts())
	}
	if got := paramURL(set, "Patient", "x"); got != exNS+"a" {
		t.Errorf("Patient x = %q", got)
	}
	if sel := set.Selections(); len(sel) != 1 || !sel[0].Applied || sel[0].Diagnostic != "" {
		t.Errorf("Selections: %+v", sel)
	}
}

// Los diagnósticos de Select no hacen fallar la carga (los CapabilityStatement
// publicados traen selecciones inválidas: plan 006 §2.3, ronda 2 N1).
func TestSelectionDiagnostics(t *testing.T) {
	sps := []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true), synthSP("o", "y", []string{"Observation"}, nil),
		withVersion(synthSP("v", "z", patient, nil), "1.0")}
	cases := []struct {
		name    string
		sel     definitions.Selection
		applied bool
		diag    string // subcadena; vacía si no hay diagnóstico
	}{
		{"valid", definitions.Selection{Type: "Patient", URL: exNS + "a", Source: "cs"}, true, ""},
		{"SearchParameter of another type", definitions.Selection{Type: "Patient", URL: exNS + "o"}, false, "does not apply"},
		{"URL that does not exist", definitions.Selection{Type: "Patient", URL: exNS + "nope"}, false, "not found"},
		{"canonical with another version", definitions.Selection{Type: "Patient", URL: exNS + "v|2.0"}, false, "not found"},
		{"canonical with the version", definitions.Selection{Type: "Patient", URL: exNS + "v|1.0"}, true, ""},
		{"type that does not exist", definitions.Selection{Type: "Nothing", URL: exNS + "a"}, false, "resource type"},
		{"abstract type", definitions.Selection{Type: "DomainResource", URL: exNS + "a"}, false, "resource type"},
		{"SearchParameter that does not apply to the type", definitions.Selection{Type: "Observation", URL: exNS + "a"}, false, "does not apply"},
		{"empty URL", definitions.Selection{Type: "Patient"}, false, "not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			set, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{c.sel}}, synthCore(t, dir, false, sps...))
			if err != nil {
				t.Fatalf("an invalid selection must not fail the load: %v", err)
			}
			res := set.Selections()
			if len(res) != 1 {
				t.Fatalf("Selections: %+v", res)
			}
			if res[0].Selection != c.sel || res[0].Applied != c.applied {
				t.Errorf("result %+v, want selection %+v applied %v", res[0], c.sel, c.applied)
			}
			if c.diag == "" && res[0].Diagnostic != "" || c.diag != "" && !strings.Contains(res[0].Diagnostic, c.diag) {
				t.Errorf("diagnostic %q, want it to contain %q", res[0].Diagnostic, c.diag)
			}
			// Una selección inválida no cuenta: el conflicto de x se resuelve por R1.
			if got := paramURL(set, "Patient", "x"); got != exNS+"a" {
				t.Errorf("Patient x = %q, want a", got)
			}
		})
	}
	t.Run("two URLs for the same code name both selections", func(t *testing.T) {
		dir := t.TempDir()
		sel := []definitions.Selection{{Type: "Patient", URL: exNS + "b", Source: "cs-two"}, {Type: "Patient", URL: exNS + "a", Source: "cs-one"}}
		set, err := definitions.LoadPackagesWith(definitions.Options{Select: sel}, synthCore(t, dir, false, sps...))
		if err != nil {
			t.Fatal(err)
		}
		res := set.Selections()
		if len(res) != 2 {
			t.Fatalf("Selections: %+v", res)
		}
		// Ordenadas por (Type, URL, Source): a antes que b.
		for i, src := range []string{"cs-one", "cs-two"} {
			if res[i].Source != src || res[i].Applied || !strings.Contains(res[i].Diagnostic, "same code") {
				t.Errorf("result %d: %+v", i, res[i])
			}
		}
		if !strings.Contains(res[0].Diagnostic, "cs-two") || !strings.Contains(res[1].Diagnostic, "cs-one") {
			t.Errorf("each diagnostic must name the other selection's source: %q / %q", res[0].Diagnostic, res[1].Diagnostic)
		}
		if got, ok := find(set.Conflicts(), "Patient", "x"); !ok || got.Rule != searchindex.ConflictUnresolved {
			t.Errorf("Patient x: %+v", got)
		}
	})
	t.Run("the result is the same for any order of the selections", func(t *testing.T) {
		dir := t.TempDir()
		core := synthCore(t, dir, false, sps...)
		a := []definitions.Selection{{Type: "Patient", URL: exNS + "a"}, {Type: "Patient", URL: exNS + "nope"}, {Type: "Observation", URL: exNS + "o"}}
		b := []definitions.Selection{a[2], a[1], a[0]}
		s1, _ := definitions.LoadPackagesWith(definitions.Options{Select: a}, core)
		s2, _ := definitions.LoadPackagesWith(definitions.Options{Select: b}, core)
		if !reflect.DeepEqual(s1.Selections(), s2.Selections()) {
			t.Errorf("%+v\n%+v", s1.Selections(), s2.Selections())
		}
	})
}

// Conflicts devuelve una copia ordenada por (tipo, código).
func TestConflictsSortedAndCopied(t *testing.T) {
	dir := t.TempDir()
	set, err := definitions.LoadPackages(synthCore(t, dir, false,
		synthSP("a", "zz", patient, nil), synthSP("b", "zz", patient, true), synthSP("c", "aa", domain, nil), synthSP("d", "aa", resrc, nil),
		synthSP("e", "mm", []string{"Observation", "Patient"}, nil), synthSP("f", "mm", []string{"Observation", "Patient"}, true)))
	if err != nil {
		t.Fatal(err)
	}
	cs := set.Conflicts()
	if len(cs) != 5 { // aa: Patient y Observation (R0); mm: Observation y Patient; zz: Patient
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

// TestResolutionMetamorphic: la resolución no depende del orden de los
// packages, del orden de los archivos dentro de un package ni del orden ASCII
// de las URL (plan 006 §3).
func TestResolutionMetamorphic(t *testing.T) {
	type spec struct {
		id, code string
		bases    []string
		exp      any
	}
	specs := []spec{
		{"p1", "x", patient, nil}, {"p2", "x", patient, true}, // R1
		{"p3", "y", domain, nil}, {"p4", "y", resrc, nil}, // R0
		{"p5", "z", patient, nil}, {"p6", "z", patient, nil}, // sin resolver
		{"p7", "w", patient, true}, {"p8", "w", resrc, nil}, // R1 antes que R0
		{"p9", "v", []string{"Observation", "Patient"}, nil}, {"p10", "v", []string{"Patient"}, nil}, // sin resolver en Patient
	}
	// rename invierte el orden ASCII de las URL.
	rename := func(i int, flip bool) string {
		if flip {
			return fmt.Sprintf("n%02d", 99-i)
		}
		return fmt.Sprintf("n%02d", i)
	}
	build := func(t *testing.T, flip, reverseFiles, swapIGs bool) *definitions.Set {
		dir := t.TempDir()
		var core, ig1, ig2 []map[string]any
		for i, s := range specs {
			sp := synthSP(rename(i, flip), s.code, s.bases, s.exp)
			switch {
			case i%3 == 0:
				core = append(core, sp)
			case i%3 == 1:
				ig1 = append(ig1, sp)
			default:
				ig2 = append(ig2, sp)
			}
		}
		c := synthIG(t, dir, "hl7.fhir.r4.core", "4.0.1", nil, reverseFiles, core...)
		g1 := synthIG(t, dir, "ig.one", "1.0.0", []string{"4.0.1"}, reverseFiles, ig1...)
		g2 := synthIG(t, dir, "ig.two", "1.0.0", []string{"4.0.1"}, reverseFiles, ig2...)
		paths := []string{c, g1, g2}
		if swapIGs {
			paths = []string{c, g2, g1}
		}
		set, err := definitions.LoadPackages(paths...)
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	// normalize traduce las URL a ids lógicos (p1...) para comparar.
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
	base := normalize(build(t, false, false, false), false)
	if !strings.Contains(base, "Patient/x") || !strings.Contains(base, `"p1" not-experimental`) || !strings.Contains(base, `"" unresolved`) {
		t.Fatalf("the baseline does not exercise the rules:\n%s", base)
	}
	for _, v := range []struct {
		name                     string
		flip, reverseFiles, swap bool
	}{
		{"URLs renamed to invert their ASCII order", true, false, false},
		{"files of each package reversed", false, true, false},
		{"guides in the other order", false, false, true},
		{"all three", true, true, true},
	} {
		t.Run(v.name, func(t *testing.T) {
			if got := normalize(build(t, v.flip, v.reverseFiles, v.swap), v.flip); got != base {
				t.Errorf("resolution changed:\n%s\nwant\n%s", got, base)
			}
		})
	}
}

// R5 y R4: el ausente es no experimental en las dos series (R5 lo dice en
// meaningWhenMissing; R4 y R4B se tratan igual, ADR-009).
func TestAbsentExperimentalIsNotExperimentalPerSeries(t *testing.T) {
	for _, c := range []struct{ name, pkg, version string }{{"R4", "hl7.fhir.r4.core", "4.0.1"}, {"R4B", "hl7.fhir.r4b.core", "4.3.0"}, {"R5", "hl7.fhir.r5.core", "5.0.0"}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			set, err := definitions.LoadPackages(synthIG(t, dir, c.pkg, c.version, nil, false, synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)))
			if err != nil {
				t.Fatal(err)
			}
			if got := paramURL(set, "Patient", "x"); got != exNS+"a" {
				t.Errorf("Patient x = %q, want a", got)
			}
		})
	}
}

// El indicador experimental sobrevive al formato embebido (JSON con gzip): un
// Set cargado de Data.Encode resuelve igual (plan 006 §2.6, ronda 2 N3).
func TestExperimentalSurvivesEncodeAndLoad(t *testing.T) {
	dir := t.TempDir()
	d, err := definitions.ReadPackages(synthCore(t, dir, false, synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Experimental, []string{exNS + "b"}) {
		t.Fatalf("Data.Experimental = %v", d.Experimental)
	}
	f := filepath.Join(dir, "d.json.gz")
	out, _ := os.Create(f)
	if err := d.Encode(out); err != nil {
		t.Fatal(err)
	}
	out.Close()
	in, _ := os.Open(f)
	defer in.Close()
	set, err := definitions.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := find(set.Conflicts(), "Patient", "x"); !ok || c.Winner != exNS+"a" || c.Rule != searchindex.ConflictExperimental {
		t.Errorf("after Encode and Load: %+v", c)
	}
}

// Dos definiciones de la misma URL que solo difieren en experimental no son
// idénticas: la cascada por URL no las junta (empatan en status y versión y es
// un error), en vez de quedarse con una y perder el indicador (ADR-009).
func TestDuplicateURLDifferingOnlyInExperimentalIsNotIdentical(t *testing.T) {
	dir := t.TempDir()
	core := synthCore(t, dir, false, synthSP("a", "x", patient, true))
	ig := synthIG(t, dir, "ig.b", "1.0.0", []string{"4.0.1"}, false, synthSP("a", "x", patient, nil))
	_, err := definitions.LoadPackages(core, ig)
	if err == nil || !strings.Contains(err.Error(), "different content") {
		t.Fatalf("error %v, want different content", err)
	}
}

// loadEncoded construye un Set desde Data por el camino Encode + Load.
func loadEncoded(t *testing.T, d *definitions.Data) *definitions.Set {
	t.Helper()
	f := filepath.Join(t.TempDir(), "d.json.gz")
	out, err := os.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Encode(out); err != nil {
		t.Fatal(err)
	}
	out.Close()
	in, err := os.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	set, err := definitions.Load(in)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// Equal compara lo que decide el comportamiento: el conjunto de tipos
// abstractos y el resultado efectivo (conflictos, parámetros por tipo y
// selecciones), no solo los datos de entrada.
func TestEqualComparesAbstractAndEffectiveResolution(t *testing.T) {
	sps := []map[string]any{synthSP("a", "x", patient, nil), synthSP("b", "x", patient, nil)}
	core := synthCore(t, t.TempDir(), false, sps...)

	t.Run("abstract-only difference", func(t *testing.T) {
		d1, err := definitions.ReadPackages(core)
		if err != nil {
			t.Fatal(err)
		}
		d2, err := definitions.ReadPackages(core)
		if err != nil {
			t.Fatal(err)
		}
		d2.Abstract = append(d2.Abstract, "Patient")
		s1, s2 := loadEncoded(t, d1), loadEncoded(t, d2)
		if !s1.Equal(loadEncoded(t, d1)) {
			t.Error("identical data must be Equal")
		}
		if s1.Equal(s2) || s2.Equal(s1) {
			t.Error("sets differing only in Abstract must not be Equal")
		}
	})
	t.Run("selection-only difference", func(t *testing.T) {
		plain, err := definitions.LoadPackagesWith(definitions.Options{}, core)
		if err != nil {
			t.Fatal(err)
		}
		picked, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{{Type: "Patient", URL: exNS + "a", Source: "cs"}}}, core)
		if err != nil {
			t.Fatal(err)
		}
		again, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{{Type: "Patient", URL: exNS + "a", Source: "cs"}}}, core)
		if err != nil {
			t.Fatal(err)
		}
		if plain.Equal(picked) || picked.Equal(plain) {
			t.Error("sets differing only in the selection must not be Equal")
		}
		if !picked.Equal(again) {
			t.Error("the same selection must be Equal")
		}
	})
}
