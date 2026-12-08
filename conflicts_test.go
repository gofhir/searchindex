package searchindex_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	r4 "github.com/gofhir/models/r4/v2"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Plan 006: los códigos con definiciones en conflicto sin resolver llegan a
// Unsupported por Definitions.Conflicts, una entrada por conflicto (mismo
// código y mismo conjunto de URL) y no una por tipo.

const (
	conflictReason = "conflicting SearchParameter definitions"
	hl7SP          = "http://hl7.org/fhir/SearchParameter/"
)

// conflictEntries son las entradas de Unsupported que vienen de un conflicto.
func conflictEntries(e *searchindex.Extractor) []searchindex.Unsupported {
	var out []searchindex.Unsupported
	for _, u := range e.Unsupported() {
		if u.Reason == conflictReason {
			out = append(out, u)
		}
	}
	return out
}

// _filter (Resource-filter.json y filter.json, sin expresión, mismo nivel):
// una sola entrada con las dos URL y todos los tipos concretos (141 en R4B, 158
// en R5, medidos con el oráculo independiente). Las entradas «without
// expression» de _filter desaparecen: ya no hay una elección arbitraria.
func TestUnsupportedFilterConflict(t *testing.T) {
	for _, tc := range []struct {
		version string
		types   int
	}{{"R4B", 141}, {"R5", 158}} {
		t.Run(tc.version, func(t *testing.T) {
			var v version
			for _, x := range versions {
				if x.name == tc.version {
					v = x
				}
			}
			e := newExtractor(t, v)
			got := conflictEntries(e)
			if len(got) != 1 {
				t.Fatalf("%d conflict entries, want 1: %+v", len(got), got)
			}
			u := got[0]
			if u.Param != "_filter" || u.URL != "" || u.ValueType != "" || u.Expression != "" || len(u.ResourceTypes) != tc.types ||
				!reflect.DeepEqual(u.URLs, []string{hl7SP + "Resource-filter", hl7SP + "filter"}) || !sort.StringsAreSorted(u.ResourceTypes) {
				t.Errorf("entry %+v (%d types)", u, len(u.ResourceTypes))
			}
			wantType := map[string]string{"R4B": "", "R5": "special"}[tc.version] // R4B: token y special; R5: special y special
			if u.ParamType != wantType {
				t.Errorf("ParamType %q, want %q", u.ParamType, wantType)
			}
			for _, u := range e.Unsupported() {
				if u.Param == "_filter" && u.Reason != conflictReason {
					t.Errorf("_filter entry left: %+v", u)
				}
			}
		})
	}
}

// R4 no tiene conflictos sin resolver: Unsupported no cambia (filter sigue sin
// expresión).
func TestUnsupportedR4HasNoConflictEntries(t *testing.T) {
	e := newExtractor(t, versions[0])
	if got := conflictEntries(e); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	found := false
	for _, u := range e.Unsupported() {
		found = found || (u.Param == "_filter" && u.URL == hl7SP+"filter" && u.Reason == "SearchParameter without expression")
	}
	// Unsupported crece con los recursos; el _filter de R4 aparece al extraer.
	if !found {
		extractAny(t, e)
		for _, u := range e.Unsupported() {
			found = found || (u.Param == "_filter" && u.URL == hl7SP+"filter" && u.Reason == "SearchParameter without expression")
		}
	}
	if !found {
		t.Error("R4 _filter (filter, without expression) is not in Unsupported")
	}
}

func extractAny(t *testing.T, e *searchindex.Extractor) {
	t.Helper()
	extract(t, e, `{"resourceType":"Patient","id":"p1"}`)
}

// Las entradas existentes no cambian en el JSON: los campos nuevos son omitempty
// (el dorado de los ejemplos no cambia).
func TestUnsupportedJSONOmitsNewFields(t *testing.T) {
	raw, err := json.Marshal(searchindex.Unsupported{Param: "p", URL: "u", ParamType: "token", Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"Param":"p","URL":"u","ParamType":"token","ValueType":"","Expression":"","Reason":"r"}`; string(raw) != want {
		t.Errorf("%s, want %s", raw, want)
	}
	raw, _ = json.Marshal(searchindex.Unsupported{Param: "p", ResourceTypes: []string{"A"}, URLs: []string{"u1", "u2"}})
	if !strings.Contains(string(raw), `"ResourceTypes":["A"]`) || !strings.Contains(string(raw), `"URLs":["u1","u2"]`) {
		t.Errorf("%s", raw)
	}
}

// conflictDefs son las definiciones de R4 con los conflictos que se indican.
type conflictDefs struct {
	searchindex.Definitions
	conflicts []searchindex.Conflict
}

func (d conflictDefs) Conflicts() []searchindex.Conflict { return d.conflicts }

func syntheticConflicts() []searchindex.Conflict {
	u := func(ids ...string) []string {
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = hl7SP + id
		}
		return out
	}
	return []searchindex.Conflict{
		// Mismo código y mismas URL en dos tipos: una entrada con los dos tipos.
		{ResourceType: "Observation", Code: "patient", URLs: u("Observation-subject", "clinical-patient"), Rule: searchindex.ConflictUnresolved},
		{ResourceType: "Procedure", Code: "patient", URLs: u("Procedure-subject", "clinical-patient"), Rule: searchindex.ConflictUnresolved},
		// Mismo código y otras URL: otra entrada.
		{ResourceType: "Encounter", Code: "patient", URLs: u("Encounter-subject", "clinical-patient"), Rule: searchindex.ConflictUnresolved},
		{ResourceType: "Condition", Code: "patient", URLs: u("Observation-subject", "clinical-patient"), Rule: searchindex.ConflictUnresolved},
		// Resueltos: no van a Unsupported.
		{ResourceType: "Patient", Code: "_id", URLs: u("Resource-id", "example"), Winner: hl7SP + "Resource-id", Rule: searchindex.ConflictExperimental},
		{ResourceType: "Patient", Code: "_text", URLs: u("DomainResource-text", "Resource-text"), Winner: hl7SP + "DomainResource-text", Rule: searchindex.ConflictClosestBase},
		{ResourceType: "Patient", Code: "name", URLs: u("A", "B"), Winner: hl7SP + "A", Rule: searchindex.ConflictSelection},
	}
}

func TestNewReportsUnresolvedConflicts(t *testing.T) {
	base, err := definitions.R4()
	if err != nil {
		t.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: conflictDefs{base, syntheticConflicts()}, Model: r4.FHIRPathModel()})
	if err != nil {
		t.Fatal(err)
	}
	got := conflictEntries(e)
	// Condition y Observation tienen el mismo conjunto: una entrada con los dos tipos.
	if len(got) != 3 {
		t.Fatalf("%d entries, want 3 (a conflict is one entry per code and URL set): %+v", len(got), got)
	}
	byTypes := map[string]searchindex.Unsupported{}
	for _, u := range got {
		byTypes[strings.Join(u.ResourceTypes, ",")] = u
	}
	if u, ok := byTypes["Condition,Observation"]; !ok || !reflect.DeepEqual(u.URLs, []string{hl7SP + "Observation-subject", hl7SP + "clinical-patient"}) {
		t.Errorf("Condition,Observation: %+v", byTypes)
	}
	if _, ok := byTypes["Encounter"]; !ok {
		t.Errorf("Encounter missing: %+v", byTypes)
	}
	if _, ok := byTypes["Procedure"]; !ok {
		t.Errorf("Procedure missing: %+v", byTypes)
	}
	for _, u := range got {
		if u.Param != "patient" || u.URL != "" || u.ValueType != "" || u.ParamType != "reference" || !sort.StringsAreSorted(u.ResourceTypes) {
			t.Errorf("entry %+v", u)
		}
	}
	// Orden fijado por (Param, URLs): la salida es la misma en cada llamada.
	if !reflect.DeepEqual(got, conflictEntries(e)) {
		t.Error("order changes between calls")
	}
	var urlsOrder [][]string
	for _, u := range got {
		urlsOrder = append(urlsOrder, u.URLs)
	}
	if !sort.SliceIsSorted(urlsOrder, func(i, j int) bool { return strings.Join(urlsOrder[i], "\x00") < strings.Join(urlsOrder[j], "\x00") }) {
		t.Errorf("entries not ordered by URLs: %v", urlsOrder)
	}
	// El orden no depende del mapa interno: 30 Extractores dan la misma lista.
	for i := 0; i < 30; i++ {
		again, err := searchindex.New(searchindex.Config{Definitions: conflictDefs{base, syntheticConflicts()}, Model: r4.FHIRPathModel()})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, conflictEntries(again)) {
			t.Fatalf("run %d: another order: %+v", i, conflictEntries(again))
		}
	}
	// Extraer no cambia la lista.
	extractAny(t, e)
	if !reflect.DeepEqual(got, conflictEntries(e)) {
		t.Error("Extract changed the conflict entries")
	}
}

// Sin conflictos sin resolver, New no agrega nada.
func TestNewWithoutConflicts(t *testing.T) {
	base, _ := definitions.R4()
	e, err := searchindex.New(searchindex.Config{Definitions: conflictDefs{base, nil}, Model: r4.FHIRPathModel()})
	if err != nil {
		t.Fatal(err)
	}
	if got := conflictEntries(e); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}

// Con US Core 6.1.0 (su lock íntegro) sin selección, Observation patient, code,
// date y status compiten con los del núcleo en el mismo nivel y decide el paso
// del núcleo (core-first, plan 009): ganan los del núcleo, así que no hay un
// conflicto sin resolver ni una entrada de Unsupported, y `code` se indexa con
// clinical-code. El composite Observation-code-value-quantity se extrae igual:
// sus componentes se resuelven por URL.
func TestUSCoreCoreFirstIndexesTheCode(t *testing.T) {
	set := usCoreSet(t, nil)
	e, err := searchindex.New(searchindex.Config{Definitions: set, Model: r4.FHIRPathModel()})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range conflictEntries(e) {
		if containsString(u.ResourceTypes, "Observation") {
			t.Errorf("a conflict in Observation is unresolved, but the core decides it: %+v", u)
		}
	}
	for code, usc := range map[string]string{"patient": "clinical-patient", "code": "clinical-code", "date": "clinical-date", "status": "Observation-status"} {
		var got searchindex.SearchParameter
		for _, sp := range set.SearchParameters("Observation") {
			if sp.Code == code {
				got = sp
			}
		}
		if got.URL != hl7SP+usc {
			t.Errorf("Observation %s = %s, want the core's %s", code, got.URL, hl7SP+usc)
		}
	}
	res := extract(t, e, obsWith(`,"valueQuantity":{"value":5,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}`))
	if got := compositeKeys(t, res.Index.Composites["code-value-quantity"]); !reflect.DeepEqual(got, []string{"http://loinc.org|85354-9$qty:5 mm[Hg]"}) {
		t.Errorf("code-value-quantity = %q", got)
	}
	if len(res.Index.Tokens["code"]) != 1 || res.Index.Tokens["code"][0].Code != "85354-9" {
		t.Errorf("code: %+v", res.Index.Tokens["code"])
	}
}

// Con las selecciones de CapabilityStatement-us-core-server.json de US Core 3.1.1
// y CapabilityStatement-c4bb.json de CARIN BB, dos selecciones distintas para
// (Patient, _id) dejan el código sin resolver: llega a Unsupported con las tres
// URL candidatas y no se indexa.
func TestCARINUnresolvedCodeGoesToUnsupported(t *testing.T) {
	c := openLock(t, "r4-carin-bb", append(
		serverSelections(t, "hl7.fhir.us.core-3.1.1.tgz", "CapabilityStatement-us-core-server.json"),
		serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json")...))
	set, err := definitions.FromContext(c)
	if err != nil {
		t.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: set, Model: r4.FHIRPathModel()})
	if err != nil {
		t.Fatal(err)
	}
	got := conflictEntries(e)
	if len(got) != 1 || got[0].Param != "_id" || !reflect.DeepEqual(got[0].ResourceTypes, []string{"Patient"}) ||
		!reflect.DeepEqual(got[0].URLs, sortedStrings(hl7SP+"Resource-id", hl7SP+"example", "http://hl7.org/fhir/us/core/SearchParameter/us-core-patient-id")) {
		t.Fatalf("Unsupported conflicts: %+v", got)
	}
	res := extract(t, e, `{"resourceType":"Patient","id":"p1"}`)
	if len(res.Index.Tokens["_id"]) != 0 {
		t.Errorf("Patient _id is unresolved and must not be indexed: %+v", res.Index.Tokens["_id"])
	}
}

// Con la selección de lo que declara CapabilityStatement-us-core-server.json
// (Observation code → us-core-observation-code), el código se indexa con esa
// definición y el composite sigue igual.
func TestUSCoreSelectIndexesTheCode(t *testing.T) {
	set := usCoreSet(t, []fhirpkg.Selection{{Type: "Observation", URL: "http://hl7.org/fhir/us/core/SearchParameter/us-core-observation-code"}})
	e, err := searchindex.New(searchindex.Config{Definitions: set, Model: r4.FHIRPathModel()})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range conflictEntries(e) {
		if u.Param == "code" && containsString(u.ResourceTypes, "Observation") {
			t.Errorf("Observation code is selected, but it is in Unsupported: %+v", u)
		}
	}
	for _, sp := range set.SearchParameters("Observation") {
		if sp.Code == "code" && sp.URL != "http://hl7.org/fhir/us/core/SearchParameter/us-core-observation-code" {
			t.Errorf("Observation code = %s, want the selected one", sp.URL)
		}
	}
	res := extract(t, e, obsWith(`,"valueQuantity":{"value":5,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}`))
	if len(res.Index.Tokens["code"]) != 1 || res.Index.Tokens["code"][0].Code != "85354-9" {
		t.Errorf("code: %+v", res.Index.Tokens["code"])
	}
	if got := compositeKeys(t, res.Index.Composites["code-value-quantity"]); !reflect.DeepEqual(got, []string{"http://loinc.org|85354-9$qty:5 mm[Hg]"}) {
		t.Errorf("code-value-quantity = %q", got)
	}
}

func containsString(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func sortedStrings(s ...string) []string {
	sort.Strings(s)
	return s
}

// Unsupported devuelve una copia: mutar URLs o ResourceTypes del resultado no
// altera las llamadas siguientes.
func TestUnsupportedResultIsACopy(t *testing.T) {
	var v version
	for _, x := range versions {
		if x.name == "R5" {
			v = x
		}
	}
	e := newExtractor(t, v)
	first := conflictEntries(e)
	if len(first) != 1 {
		t.Fatalf("%d conflict entries, want 1", len(first))
	}
	wantURLs := []string{hl7SP + "Resource-filter", hl7SP + "filter"}
	wantTypes := slices.Clone(first[0].ResourceTypes)
	first[0].URLs[0] = "mutated"
	first[0].ResourceTypes[0] = "mutated"
	second := conflictEntries(e)
	if !reflect.DeepEqual(second[0].URLs, wantURLs) || !reflect.DeepEqual(second[0].ResourceTypes, wantTypes) {
		t.Errorf("a caller mutation leaked into later calls: %v / %v", second[0].URLs, second[0].ResourceTypes[:1])
	}
}
