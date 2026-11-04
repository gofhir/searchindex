package definitions_test

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Casos a mano sobre el núcleo (plan 006 §3). Los valores salen de los JSON de
// los packages hl7.fhir.r4.core 4.0.1, r4b.core 4.3.0 y r5.core 5.0.0, leídos
// con un script independiente (no corriendo este código); cada caso cita el
// archivo del package.

const fhirSP = "http://hl7.org/fhir/SearchParameter/"

func urls(ids ...string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = fhirSP + id
	}
	sort.Strings(out)
	return out
}

var coreVersions = []string{"R4", "R4B", "R5"}

// SearchParameter-example-reference.json (code subject, base Condition,
// experimental true, en los tres núcleos) contra SearchParameter-Condition-subject.json
// (sin experimental); y SearchParameter-example.json (code _id, base Resource,
// experimental true) contra SearchParameter-Resource-id.json. R1 los resuelve.
func TestCoreConflictsResolvedByExperimental(t *testing.T) {
	for _, v := range coreVersions {
		t.Run(v, func(t *testing.T) {
			s := load(t, v)
			cs := s.Conflicts()
			want := []searchindex.Conflict{
				{ResourceType: "Condition", Code: "subject", URLs: urls("Condition-subject", "example-reference"), Winner: fhirSP + "Condition-subject", Rule: searchindex.ConflictExperimental},
				{ResourceType: "Patient", Code: "_id", URLs: urls("Resource-id", "example"), Winner: fhirSP + "Resource-id", Rule: searchindex.ConflictExperimental},
			}
			for _, w := range want {
				got, ok := find(cs, w.ResourceType, w.Code)
				if !ok || !reflect.DeepEqual(got, w) {
					t.Errorf("(%s, %s):\n got  %+v\n want %+v", w.ResourceType, w.Code, got, w)
				}
				if u := paramURL(s, w.ResourceType, w.Code); u != w.Winner {
					t.Errorf("SearchParameters(%s) %s = %s, want %s", w.ResourceType, w.Code, u, w.Winner)
				}
			}
			// _id es un conflicto en cada tipo concreto: Bundle (que hereda de Resource) también.
			if c, ok := find(cs, "Bundle", "_id"); !ok || c.Winner != fhirSP+"Resource-id" {
				t.Errorf("Bundle _id: %+v", c)
			}
			// Los perdedores siguen por URL y en AllSearchParameters.
			for _, u := range []string{fhirSP + "example-reference", fhirSP + "example"} {
				if _, ok := s.SearchParameterByURL(u); !ok {
					t.Errorf("SearchParameterByURL(%s) lost", u)
				}
			}
			found := false
			for _, p := range s.AllSearchParameters() {
				found = found || p.URL == fhirSP+"example-reference"
			}
			if !found {
				t.Error("AllSearchParameters lost example-reference")
			}
		})
	}
}

// _filter: R4 solo trae filter.json (special, sin expresión). R4B trae
// Resource-filter.json (token) y filter.json (special); R5, las dos como
// special. Ninguna es experimental, ninguna tiene expresión y las dos aplican
// a Resource: R1 y R0 no deciden y el código queda sin resolver. Los conteos
// de tipos (141 en R4B, 158 en R5) son los tipos concretos del núcleo, medidos
// con el oráculo independiente (scripts/oracle_conflicts.py).
func TestCoreFilterIsUnresolved(t *testing.T) {
	for _, tc := range []struct {
		version string
		types   int // tipos concretos con conflicto sin resolver en _filter
	}{{"R4", 0}, {"R4B", 141}, {"R5", 158}} {
		t.Run(tc.version, func(t *testing.T) {
			s := load(t, tc.version)
			n := 0
			for _, c := range s.Conflicts() {
				if c.Code == "_filter" {
					n++
					if c.Rule != searchindex.ConflictUnresolved || c.Winner != "" || !reflect.DeepEqual(c.URLs, urls("Resource-filter", "filter")) {
						t.Fatalf("%s _filter: %+v", c.ResourceType, c)
					}
				}
			}
			if n != tc.types {
				t.Errorf("%d types with an unresolved _filter, want %d", n, tc.types)
			}
			for _, typ := range []string{"Patient", "Bundle"} {
				u := paramURL(s, typ, "_filter")
				if tc.types == 0 && u != fhirSP+"filter" {
					t.Errorf("R4 %s _filter = %q, want the only definition (filter)", typ, u)
				}
				if tc.types > 0 && u != "" {
					t.Errorf("%s _filter = %q, want none: it is unresolved", typ, u)
				}
			}
		})
	}
}

// _text en R4B y R5: DomainResource-text.json y Resource-text.json (los dos sin
// experimental). Para Patient aplican las dos y R0 elige la del DomainResource;
// Bundle no hereda de DomainResource y solo tiene Resource-text (no es un
// conflicto). R4 no trae Resource-text. Los conteos (138 en R4B, 155 en R5) son
// los tipos que derivan de DomainResource, del oráculo independiente.
func TestCoreTextIsResolvedByClosestBase(t *testing.T) {
	for _, tc := range []struct {
		version string
		types   int
	}{{"R4", 0}, {"R4B", 138}, {"R5", 155}} {
		t.Run(tc.version, func(t *testing.T) {
			s := load(t, tc.version)
			n := 0
			for _, c := range s.Conflicts() {
				if c.Code != "_text" {
					continue
				}
				n++
				if c.Rule != searchindex.ConflictClosestBase || c.Winner != fhirSP+"DomainResource-text" || !reflect.DeepEqual(c.URLs, urls("DomainResource-text", "Resource-text")) {
					t.Fatalf("%s _text: %+v", c.ResourceType, c)
				}
			}
			if n != tc.types {
				t.Errorf("%d types with a _text conflict, want %d", n, tc.types)
			}
			if _, ok := find(s.Conflicts(), "Bundle", "_text"); ok {
				t.Error("Bundle _text is not a conflict")
			}
			if tc.types > 0 {
				if u := paramURL(s, "Patient", "_text"); u != fhirSP+"DomainResource-text" {
					t.Errorf("Patient _text = %q", u)
				}
				if u := paramURL(s, "Bundle", "_text"); u != fhirSP+"Resource-text" {
					t.Errorf("Bundle _text = %q", u)
				}
			}
		})
	}
}

// Los únicos conflictos del núcleo son estos cuatro códigos: Condition:subject
// y _id (R1), _filter (sin resolver) y _text (R0).
func TestCoreConflictCodes(t *testing.T) {
	want := map[string][]string{
		"R4":  {"_id", "subject"},
		"R4B": {"_filter", "_id", "_text", "subject"},
		"R5":  {"_filter", "_id", "_text", "subject"},
	}
	for v, w := range want {
		set := map[string]bool{}
		for _, c := range load(t, v).Conflicts() {
			set[c.Code] = true
		}
		var got []string
		for c := range set {
			got = append(got, c)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s: conflict codes %v, want %v", v, got, w)
		}
	}
}

// Data.Experimental: los SearchParameter con experimental true de cada núcleo
// (24 en R4, 24 en R4B, 101 en R5, contados en los JSON de los packages).
func TestEmbeddedDataHasExperimental(t *testing.T) {
	for _, tc := range []struct {
		file string
		want int
	}{{"data/r4.json.gz", 24}, {"data/r4b.json.gz", 24}, {"data/r5.json.gz", 101}} {
		f, err := os.Open(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		gz, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		var d definitions.Data
		if err := json.NewDecoder(gz).Decode(&d); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if len(d.Experimental) != tc.want {
			t.Errorf("%s: %d experimental URLs, want %d", tc.file, len(d.Experimental), tc.want)
		}
		if !sort.StringsAreSorted(d.Experimental) {
			t.Errorf("%s: Experimental not sorted", tc.file)
		}
		has := func(u string) bool {
			for _, x := range d.Experimental {
				if x == u {
					return true
				}
			}
			return false
		}
		if !has(fhirSP+"example") || !has(fhirSP+"example-reference") || has(fhirSP+"Resource-id") {
			t.Errorf("%s: Experimental does not match the packages", tc.file)
		}
	}
}

// Conflicts viene ordenado por (tipo, código) en las tres versiones.
func TestCoreConflictsSorted(t *testing.T) {
	for _, v := range coreVersions {
		cs := load(t, v).Conflicts()
		if len(cs) == 0 {
			t.Fatalf("%s: no conflicts", v)
		}
		if !sort.SliceIsSorted(cs, func(i, j int) bool {
			if cs[i].ResourceType != cs[j].ResourceType {
				return cs[i].ResourceType < cs[j].ResourceType
			}
			return cs[i].Code < cs[j].Code
		}) {
			t.Errorf("%s: Conflicts not sorted", v)
		}
	}
}
