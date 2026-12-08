package definitions_test

import (
	"reflect"
	"sort"
	"testing"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Casos a mano con guías reales (plan 006 §3, reescritos sobre fhirpkg en el
// plan 009). Necesitan SEARCHINDEX_PACKAGES (make check-packages). Los valores
// esperados salen de los JSON de los packages, leídos aparte; cada caso nombra
// el archivo. La precedencia es la de fhirpkg (ADR-003): selección, no
// experimental, nivel más cercano, núcleo, sin resolver.

const (
	usCoreNS = "http://hl7.org/fhir/us/core/SearchParameter/"
	carinNS  = "http://hl7.org/fhir/us/carin-bb/SearchParameter/"
)

func sorted(s ...string) []string {
	sort.Strings(s)
	return s
}

func fromContext(t *testing.T, c *fhirpkg.Context) *definitions.Set {
	t.Helper()
	s, err := definitions.FromContext(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// SearchParameter-us-core-observation-{patient,code,date,status}.json (base
// Observation, sin experimental) contra clinical-patient, clinical-code,
// clinical-date y Observation-status del núcleo (los dos incluyen Observation
// en base, ninguno es experimental): mismo nivel. Antes, nada decidía; ahora
// decide el paso del núcleo (core-first), el de fhirpkg que la ADR-009 no tenía.
func TestUSCoreWithoutSelection(t *testing.T) {
	set := fromContext(t, openContext(t, "r4-us-core-6.1.0", nil))
	for code, core := range map[string]string{"patient": "clinical-patient", "code": "clinical-code", "date": "clinical-date", "status": "Observation-status"} {
		want := searchindex.Conflict{ResourceType: "Observation", Code: code, URLs: sorted(fhirSP+core, usCoreNS+"us-core-observation-"+code),
			Winner: fhirSP + core, Rule: searchindex.ConflictCore}
		got, ok := find(set.Conflicts(), "Observation", code)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("Observation %s:\n got  %+v\n want %+v", code, got, want)
		}
		if u := paramURL(set, "Observation", code); u != fhirSP+core {
			t.Errorf("Observation %s = %s, want the core's %s", code, u, fhirSP+core)
		}
		// El de la guía no gana pero resuelve por su URL (los composites lo usan).
		if _, ok := set.SearchParameterByURL(usCoreNS + "us-core-observation-" + code); !ok {
			t.Errorf("us-core-observation-%s does not resolve by URL", code)
		}
	}
	// SearchParameter-us-core-patient-id.json: base Patient, status active, sin
	// experimental. Contra Resource-id (base Resource) y example (experimental
	// true, base Resource): no experimental deja a los dos primeros y el nivel
	// más cercano elige el del tipo.
	want := searchindex.Conflict{ResourceType: "Patient", Code: "_id", URLs: sorted(fhirSP+"Resource-id", fhirSP+"example", usCoreNS+"us-core-patient-id"),
		Winner: usCoreNS + "us-core-patient-id", Rule: searchindex.ConflictClosestBase}
	if got, ok := find(set.Conflicts(), "Patient", "_id"); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Patient _id:\n got  %+v\n want %+v", got, want)
	}
}

// CapabilityStatement-us-core-server.json: 103 searchParam.definition. Con ellos
// como selección, cada uno que la guía declara y que compite con otro queda
// elegido, y el diagnóstico de fhirpkg los aplica.
func TestUSCoreWithSelection(t *testing.T) {
	sels := serverSelections(t, usCore610, "CapabilityStatement-us-core-server.json")
	if len(sels) != 103 {
		t.Fatalf("%d definitions in the CapabilityStatement, want 103", len(sels))
	}
	c := openContext(t, "r4-us-core-6.1.0", sels)
	set := fromContext(t, c)
	applied := 0
	for _, r := range c.Selections() {
		if r.Applied {
			applied++
		}
	}
	if applied != 103 {
		t.Errorf("%d selections applied, want 103", applied)
	}
	for _, s := range sels {
		code := ""
		for _, sp := range set.SearchParameters(s.Type) {
			if sp.URL == s.URL {
				code = sp.Code
			}
		}
		if code == "" {
			t.Errorf("%s: %s is not in SearchParameters", s.Type, s.URL)
			continue
		}
		if cf, ok := find(set.Conflicts(), s.Type, code); ok && (cf.Rule != searchindex.ConflictSelection || cf.Winner != s.URL) {
			t.Errorf("%s %s: %+v", s.Type, code, cf)
		}
	}
	for code, u := range map[string]string{"patient": "us-core-observation-patient", "code": "us-core-observation-code", "date": "us-core-observation-date", "status": "us-core-observation-status", "category": "us-core-observation-category"} {
		if got := paramURL(set, "Observation", code); got != usCoreNS+u {
			t.Errorf("Observation %s = %s, want %s", code, got, u)
		}
	}
	if cf, _ := find(set.Conflicts(), "Patient", "_id"); cf.Rule != searchindex.ConflictSelection || cf.Winner != usCoreNS+"us-core-patient-id" {
		t.Errorf("Patient _id: %+v", cf)
	}
}

// (Patient, Resource-id) elegido le gana a us-core-patient-id.
func TestSelectResourceIDOverUSCorePatientID(t *testing.T) {
	c := openContext(t, "r4-us-core-6.1.0", []fhirpkg.Selection{{Type: "Patient", URL: fhirSP + "Resource-id"}})
	set := fromContext(t, c)
	want := searchindex.Conflict{ResourceType: "Patient", Code: "_id", URLs: sorted(fhirSP+"Resource-id", fhirSP+"example", usCoreNS+"us-core-patient-id"),
		Winner: fhirSP + "Resource-id", Rule: searchindex.ConflictSelection}
	if got, _ := find(set.Conflicts(), "Patient", "_id"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if u := paramURL(set, "Patient", "_id"); u != fhirSP+"Resource-id" {
		t.Errorf("Patient _id = %s", u)
	}
}

// CARIN BB 2.0.0 (lock íntegro: trae US Core 3.1.1). CapabilityStatement-c4bb.json
// declara ExplanationOfBenefit identifier y patient con las definiciones
// explanationofbenefit-*; la carga no falla por lo que no resuelve.
func TestCARINBB(t *testing.T) {
	sels := serverSelections(t, carinBB, "CapabilityStatement-c4bb.json")
	c := openContext(t, "r4-carin-bb", sels)
	set, err := definitions.FromContext(c)
	if err != nil {
		t.Fatalf("an unresolved conflict must not fail the load: %v", err)
	}
	for _, r := range c.Selections() {
		if !r.Applied {
			t.Errorf("selection %+v", r)
		}
	}
	for code, u := range map[string]string{"patient": "explanationofbenefit-patient", "identifier": "explanationofbenefit-identifier"} {
		if got := paramURL(set, "ExplanationOfBenefit", code); got != carinNS+u {
			t.Errorf("ExplanationOfBenefit %s = %s, want %s", code, got, u)
		}
	}
	// Los sin resolver no están en SearchParameters y no fallan la carga.
	for _, cf := range set.Conflicts() {
		if cf.Rule == searchindex.ConflictUnresolved && paramURL(set, cf.ResourceType, cf.Code) != "" {
			t.Errorf("%s %s is unresolved but present", cf.ResourceType, cf.Code)
		}
	}
}

// Una guía de R5: hl7.fhir.uv.extensions.r5 5.2.0 (fhirVersions 5.0.0) trae
// codesystem-extensions-CodeSystem-effective y valueset-extensions-ValueSet-effective
// (base CodeSystem y ValueSet, status active, sin experimental) contra
// MetadataResource-effective del núcleo R5 (base incluye CodeSystem y ValueSet,
// sin experimental): mismo nivel, y gana el del núcleo (core-first). Con la
// selección de la extensión, gana ella.
func TestR5Guide(t *testing.T) {
	c := openContext(t, "r5-extensions", nil)
	set := fromContext(t, c)
	for typ, ext := range map[string]string{"CodeSystem": "codesystem-extensions-CodeSystem-effective", "ValueSet": "valueset-extensions-ValueSet-effective"} {
		want := searchindex.Conflict{ResourceType: typ, Code: "effective", URLs: sorted(fhirSP+"MetadataResource-effective", fhirSP+ext),
			Winner: fhirSP + "MetadataResource-effective", Rule: searchindex.ConflictCore}
		if got, ok := find(set.Conflicts(), typ, "effective"); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %+v\n want %+v", typ, got, want)
		}
		picked := fromContext(t, openContext(t, "r5-extensions", []fhirpkg.Selection{{Type: typ, URL: fhirSP + ext}}))
		if u := paramURL(picked, typ, "effective"); u != fhirSP+ext {
			t.Errorf("%s with a selection: %s", typ, u)
		}
	}
	if set.FHIRVersion() != "5.0.0" {
		t.Errorf("FHIRVersion = %s", set.FHIRVersion())
	}
}
