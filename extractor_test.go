package searchindex_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"
	r4 "github.com/gofhir/models/r4/v2"
	r4b "github.com/gofhir/models/r4b/v2"
	r5 "github.com/gofhir/models/r5/v2"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

type version struct {
	name  string
	defs  func() (*definitions.Set, error)
	model fhirpath.Model
}

var versions = []version{
	{"R4", definitions.R4, r4.FHIRPathModel()},
	{"R4B", definitions.R4B, r4b.FHIRPathModel()},
	{"R5", definitions.R5, r5.FHIRPathModel()},
}

func newExtractor(t testing.TB, v version) *searchindex.Extractor {
	t.Helper()
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// forEachVersion corre f en las tres versiones FHIR (plan 001: las tres desde
// el primer test).
func forEachVersion(t *testing.T, f func(t *testing.T, v version, e *searchindex.Extractor)) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) { f(t, v, newExtractor(t, v)) })
	}
}

func extract(t *testing.T, e *searchindex.Extractor, resource string) searchindex.Result {
	t.Helper()
	rt := resource[strings.Index(resource, `"resourceType":"`)+16:]
	rt = rt[:strings.Index(rt, `"`)]
	res, err := e.Extract(rt, []byte(resource), nil)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	return res
}

func hasWarning(r searchindex.Result, param string) bool {
	for _, w := range r.Warnings {
		if w.Param == param {
			return true
		}
	}
	return false
}

func hasUnsupported(e *searchindex.Extractor, param, valueType string) bool {
	for _, u := range e.Unsupported() {
		if u.Param == param && (valueType == "" || u.ValueType == valueType) {
			return true
		}
	}
	return false
}

// --- New ---------------------------------------------------------------

func TestNewValidates(t *testing.T) {
	r5defs, _ := definitions.R5()
	if _, err := searchindex.New(searchindex.Config{Model: r4.FHIRPathModel()}); err == nil {
		t.Error("New without Definitions should fail")
	}
	if _, err := searchindex.New(searchindex.Config{Definitions: r5defs}); err == nil {
		t.Error("New without Model should fail")
	}
	if _, err := searchindex.New(searchindex.Config{Definitions: r5defs, Model: r4.FHIRPathModel()}); err == nil {
		t.Error("R4 model with R5 definitions should fail")
	}
}

func TestExtractRejectsInvalidInput(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, in := range []string{`[]`, `"x"`, `{`, `{"resourceType":"Observation"}`} {
			if _, err := e.Extract("Patient", []byte(in), nil); err == nil {
				t.Errorf("Extract(Patient, %s) should fail", in)
			}
		}
	})
}

// --- token (R4 search.html §3.1.1.4.10) --------------------------------

func TestTokenCoding(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","meta":{"security":[
			{"system":"http://terminology.hl7.org/CodeSystem/v3-Confidentiality","code":"R","display":"restricted"},
			{"system":"http://s","code":""},
			{"code":"code-only"},
			{"system":"http://system-only"}]}}`)
		want := []searchindex.Token{
			{System: "http://terminology.hl7.org/CodeSystem/v3-Confidentiality", Code: "R", Display: "restricted", Kind: "Coding"},
			{System: "http://s", Kind: "Coding"},
			{Code: "code-only", Kind: "Coding"},
			{System: "http://system-only", Kind: "Coding"}, // para la búsqueda system|
		}
		if got := r.Index.Tokens["_security"]; !reflect.DeepEqual(got, want) {
			t.Errorf("_security:\n got %+v\nwant %+v", got, want)
		}
	})
}

func TestTokenCodeableConcept(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{
			"coding":[{"system":"http://loinc.org","code":"8480-6","display":"Systolic"},{"system":"http://snomed.info/sct","code":"271649006"}],
			"text":"Systolic blood pressure"}}`)
		want := []searchindex.Token{
			{System: "http://loinc.org", Code: "8480-6", Display: "Systolic", Text: "Systolic blood pressure", Kind: "CodeableConcept"},
			{System: "http://snomed.info/sct", Code: "271649006", Text: "Systolic blood pressure", Kind: "CodeableConcept"},
		}
		if got := r.Index.Tokens["code"]; !reflect.DeepEqual(got, want) {
			t.Errorf("code:\n got %+v\nwant %+v", got, want)
		}
		// Un coding con solo display: un token sin código, para :text, que
		// busca también en Coding.display (§3.1.1.4.10). Caso encontrado por la
		// prueba diferencial (HealthcareService-example, characteristic).
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"coding":[{"display":"Wheelchair access"}]}}`)
		want = []searchindex.Token{{Display: "Wheelchair access", Kind: "CodeableConcept"}}
		if got := r.Index.Tokens["code"]; !reflect.DeepEqual(got, want) {
			t.Errorf("code with a display-only coding:\n got %+v\nwant %+v", got, want)
		}
		// Solo text: un token sin código, para :text.
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"text only"}}`)
		want = []searchindex.Token{{Text: "text only", Kind: "CodeableConcept"}}
		if got := r.Index.Tokens["code"]; !reflect.DeepEqual(got, want) {
			t.Errorf("code text only:\n got %+v\nwant %+v", got, want)
		}
		// Sin text y con un coding sin system, code ni display: nada que
		// buscar, ningún token y una advertencia (ADR-001; ronda 2 del review
		// del 001b-2, mutación X6).
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"coding":[{"version":"1"}]}}`)
		if got := r.Index.Tokens["code"]; len(got) != 0 {
			t.Errorf("code without text and with an empty coding: %+v", got)
		}
		if !hasWarning(r, "code") {
			t.Errorf("want a warning for code; warnings=%+v", r.Warnings)
		}
	})
}

func TestTokenIdentifier(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","identifier":[
			{"system":"urn:oid:2.16.152","value":"12345678-9","type":{"coding":[
				{"system":"http://terminology.hl7.org/CodeSystem/v2-0203","code":"NNCHL"},
				{"system":"http://otro","code":"RUN"}],"text":"Chilean RUN"}},
			{"system":"http://no-value"},
			{"type":{"coding":[{"system":"http://s","code":"MR"}],"text":"Medical record"}}]}`)
		// Un Identifier solo con type.text da un token sin system ni code,
		// para :text («CodeableConcept.text, Coding.display, or
		// Identifier.type.text», R4 search.html §3.1.1.4.10), como el Coding
		// solo con display y el CodeableConcept solo con text (plan 001f §2.6).
		want := []searchindex.Token{
			{System: "urn:oid:2.16.152", Code: "12345678-9", Text: "Chilean RUN", Kind: "Identifier",
				Types: []searchindex.TokenType{{System: "http://terminology.hl7.org/CodeSystem/v2-0203", Code: "NNCHL"}, {System: "http://otro", Code: "RUN"}}},
			{System: "http://no-value", Kind: "Identifier"},
			{Text: "Medical record", Kind: "Identifier", Types: []searchindex.TokenType{{System: "http://s", Code: "MR"}}},
		}
		if got := r.Index.Tokens["identifier"]; !reflect.DeepEqual(got, want) {
			t.Errorf("identifier:\n got %+v\nwant %+v", got, want)
		}
	})
}

func TestTokenContactPointHasNoSystem(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","telecom":[{"system":"phone","value":"+56 9 1234 5678","use":"mobile"}]}`)
		want := []searchindex.Token{{Code: "+56 9 1234 5678", Kind: "ContactPoint"}}
		if got := r.Index.Tokens["telecom"]; !reflect.DeepEqual(got, want) {
			t.Errorf("telecom:\n got %+v\nwant %+v", got, want)
		}
	})
}

func TestTokenPrimitives(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","id":"p-1","active":true,"deceasedBoolean":false}`)
		if got := r.Index.Tokens["active"]; len(got) != 1 || got[0].Code != "true" || got[0].System != "" {
			t.Errorf("active (boolean): %+v", got)
		}
		// deceased: «exists() and != false» da un System.Boolean.
		if got := r.Index.Tokens["deceased"]; len(got) != 1 || got[0].Code != "false" {
			t.Errorf("deceased (System.Boolean): %+v", got)
		}
		// _id: Resource.id es System.String en R4 (Kind canonizado a string) e
		// id en R4B y R5.
		wantKind := "id"
		if v.name == "R4" {
			wantKind = "string"
		}
		if got := r.Index.Tokens["_id"]; len(got) != 1 || got[0].Code != "p-1" || got[0].System != "" || got[0].Kind != wantKind {
			t.Errorf("_id: %+v (Kind esperado %s)", got, wantKind)
		}
		if got := r.Index.Tokens["deceased"]; len(got) != 1 || got[0].Kind != "boolean" {
			t.Errorf("deceased: Kind %+v, want boolean (System.Boolean canonicalized)", got)
		}
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"}}`)
		if got := r.Index.Tokens["status"]; len(got) != 1 || got[0].Code != "final" || got[0].Kind != "code" {
			t.Errorf("status (code): %+v", got)
		}
	})
}

// Un primitivo sin valor (solo _status con data-absent-reason) no produce
// entradas y lo advierte (plan 001 §2.2).
func TestTokenValuelessPrimitiveWarns(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","_status":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]},"code":{"text":"x"}}`)
		if got := r.Index.Tokens["status"]; len(got) != 0 {
			t.Errorf("status without value: %+v", got)
		}
		if !hasWarning(r, "status") {
			t.Errorf("want a warning for status; warnings=%+v", r.Warnings)
		}
	})
}

// CodeableReference (R4B; en R5 las expresiones ya apuntan a .concept): los
// tokens de su concept. Matriz de tipos de R5 §3.2.1.11.
func TestTokenCodeableReference(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		if v.name == "R4" {
			t.Skip("ClinicalUseDefinition does not exist in R4")
		}
		r := extract(t, e, `{"resourceType":"ClinicalUseDefinition","type":"indication","indication":{"diseaseSymptomProcedure":{"concept":{"coding":[{"system":"http://snomed.info/sct","code":"38341003"}]}}}}`)
		got := r.Index.Tokens["indication"]
		if len(got) != 1 || got[0].System != "http://snomed.info/sct" || got[0].Code != "38341003" {
			t.Errorf("indication: %+v", got)
		}
	})
}

// --- string (R4 search.html §3.1.1.4.8) --------------------------------

func TestStringHumanNameUsesStringElementsFromModel(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","name":[{"use":"official","text":"Dr. José Núñez Jr.",
			"family":"Núñez","given":["José","María"],"prefix":["Dr."],"suffix":["Jr."],"period":{"start":"2020-01-01"}}]}`)
		// «covers the elements of type string, and does not cover elements such
		// as use and period», en el orden de los elementos del tipo.
		want := []searchindex.String{
			{Exact: "Dr. José Núñez Jr.", Normalized: "dr. jose nunez jr."},
			{Exact: "Núñez", Normalized: "nunez"},
			{Exact: "José", Normalized: "jose"},
			{Exact: "María", Normalized: "maria"},
			{Exact: "Dr.", Normalized: "dr."},
			{Exact: "Jr.", Normalized: "jr."},
		}
		if got := r.Index.Strings["name"]; !reflect.DeepEqual(got, want) {
			t.Errorf("name:\n got %+v\nwant %+v", got, want)
		}
	})
}

func TestStringAddress(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","address":[{"use":"home","type":"both","text":"Av. Matta 123, Santiago",
			"line":["Av. Matta 123","Depto 4"],"city":"Santiago","district":"Ñuñoa","state":"RM","postalCode":"7750000","country":"CL"}]}`)
		want := []string{"av. matta 123, santiago", "av. matta 123", "depto 4", "santiago", "nunoa", "rm", "7750000", "cl"}
		var got []string
		for _, s := range r.Index.Strings["address"] {
			got = append(got, s.Normalized)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("address:\n got %q\nwant %q", got, want)
		}
	})
}

// Un elemento de tipo string con forma de fecha o de hora sigue siendo
// string (§3.1.1.4.8: el tipo es el del modelo, no la forma del texto). El
// código postal 3999 de los ejemplos oficiales (Patient-example) se perdía
// (ronda 7 del review del 004).
func TestStringAddressDateShapedElements(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","address":[{"line":["1999","12:00:00"],"city":"2020-01-01","postalCode":"3999","country":"2024-05"}]}`)
		want := []string{"1999", "12:00:00", "2020-01-01", "3999", "2024-05"}
		var got []string
		for _, s := range r.Index.Strings["address"] {
			got = append(got, s.Exact)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("address:\n got %q\nwant %q", got, want)
		}
		if len(r.Warnings) != 0 {
			t.Errorf("warnings %+v", r.Warnings)
		}
	})
}

func TestStringPrimitiveAndMarkdown(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","name":[{"family":"GARCÍA"}]}`)
		if got := r.Index.Strings["family"]; len(got) != 1 || got[0].Exact != "GARCÍA" || got[0].Normalized != "garcia" {
			t.Errorf("family: %+v", got)
		}
		r = extract(t, e, `{"resourceType":"ActivityDefinition","status":"active","description":"**Description** in markdown"}`)
		if got := r.Index.Strings["description"]; len(got) != 1 || got[0].Normalized != "**description** in markdown" {
			t.Errorf("description (markdown): %+v", got)
		}
	})
}

// --- uri (R4 search.html §3.1.1.4.9) -----------------------------------

func TestURI(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"ValueSet","status":"active","url":"http://example.org/fhir/ValueSet/Ejemplo"}`)
		if got := r.Index.URIs["url"]; !reflect.DeepEqual(got, []string{"http://example.org/fhir/ValueSet/Ejemplo"}) {
			t.Errorf("url: %q", got)
		}
	})
}

// _profile es uri en R4 y R4B, y reference (canonical) en R5.
func TestProfileCanonicalByVersion(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","meta":{"profile":["http://hl7.org/fhir/us/core/StructureDefinition/us-core-patient|6.1.0"]}}`)
		if v.name == "R5" {
			got := r.Index.References["_profile"]
			if len(got) != 1 || got[0].Kind != searchindex.KindCanonical || got[0].URL != "http://hl7.org/fhir/us/core/StructureDefinition/us-core-patient" || got[0].Version != "6.1.0" {
				t.Errorf("_profile R5: %+v", got)
			}
			return
		}
		if got := r.Index.URIs["_profile"]; !reflect.DeepEqual(got, []string{"http://hl7.org/fhir/us/core/StructureDefinition/us-core-patient|6.1.0"}) {
			t.Errorf("_profile: %q", got)
		}
	})
}

// --- reference (R4 search.html §3.1.1.4.12, references.html §2.3.0) -----

func TestReferenceForms(t *testing.T) {
	cases := []struct {
		subject string
		want    searchindex.Reference
		warn    bool
	}{
		{`{"reference":"Patient/1"}`, searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "1", URL: "Patient/1"}, false},
		// El bug de server (_history como tipo) corregido.
		{`{"reference":"Patient/1/_history/2"}`, searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "1", Version: "2", URL: "Patient/1/_history/2"}, false},
		{`{"reference":"http://otro.org/fhir/Patient/9"}`, searchindex.Reference{Kind: searchindex.KindAbsolute, Type: "Patient", ID: "9", URL: "http://otro.org/fhir/Patient/9"}, false},
		// references.html §2.3.0.1: Reference.type da el tipo de una URL opaca.
		{`{"reference":"http://otro.org/algo","type":"Patient"}`, searchindex.Reference{Kind: searchindex.KindAbsolute, Type: "Patient", URL: "http://otro.org/algo"}, false},
		{`{"reference":"urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc"}`, searchindex.Reference{Kind: searchindex.KindURN, URL: "urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc"}, false},
		// Referencia lógica: solo identifier.
		{`{"identifier":{"system":"urn:oid:2.16.152","value":"12345678-9"},"type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "urn:oid:2.16.152", IdentifierValue: "12345678-9"}, false},
		// reference e identifier: en la misma entrada.
		{`{"reference":"Patient/1","identifier":{"system":"s","value":"v"}}`,
			searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "1", URL: "Patient/1", IdentifierSystem: "s", IdentifierValue: "v"}, false},
		// Condicional: no es una referencia literal; se conserva y se advierte.
		{`{"reference":"Patient?identifier=s|v"}`, searchindex.Reference{Kind: searchindex.KindUnknown, URL: "Patient?identifier=s|v"}, true},
	}
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, c := range cases {
			r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":`+c.subject+`}`)
			got := r.Index.References["subject"]
			if len(got) != 1 || !reflect.DeepEqual(got[0], c.want) {
				t.Errorf("subject %s:\n got %+v\nwant %+v", c.subject, got, c.want)
			}
			if hasWarning(r, "subject") != c.warn {
				t.Errorf("subject %s: warning=%v, want %v (%+v)", c.subject, !c.warn, c.warn, r.Warnings)
			}
		}
	})
}

func TestReferenceContained(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},
			"contained":[{"resourceType":"Patient","id":"p1"}],"subject":{"reference":"#p1"}}`)
		got := r.Index.References["subject"]
		if len(got) != 1 || got[0].Kind != searchindex.KindContained || got[0].ID != "p1" {
			t.Errorf("subject contained: %+v", got)
		}
	})
}

// where(resolve() is Patient): el resolvedor sintético da el tipo desde la
// referencia literal.
func TestReferenceResolveWhere(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/1"}}`)
		if got := r.Index.References["patient"]; len(got) != 1 || got[0].Type != "Patient" || got[0].ID != "1" {
			t.Errorf("patient with Patient/1: %+v", got)
		}
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":{"reference":"Group/1"}}`)
		if got := r.Index.References["patient"]; len(got) != 0 {
			t.Errorf("patient with Group/1: %+v", got)
		}
	})
}

// Pérdida conocida (plan 001 §2.5): FHIR fhirpath.html define que resolve()
// solo resuelve Reference.reference, así que una referencia lógica no pasa
// where(resolve() is Patient) aunque traiga type. Limitación de la
// especificación, sin workaround (carta, principio 10). Si este test falla,
// la especificación o fhirpath cambiaron: revisar el plan.
func TestReferenceLogicalLostByResolveIsKnown(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":{"identifier":{"system":"s","value":"v"},"type":"Patient"}}`)
		if got := r.Index.References["patient"]; len(got) != 0 {
			t.Errorf("the known loss changed: patient = %+v", got)
		}
		if got := r.Index.References["subject"]; len(got) != 1 || got[0].Kind != searchindex.KindLogical {
			t.Errorf("subject must index the logical reference: %+v", got)
		}
	})
}

func TestReferenceCanonical(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"http://example.org/Questionnaire/q1|2.0"}`)
		want := searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://example.org/Questionnaire/q1", Version: "2.0"}
		if got := r.Index.References["questionnaire"]; len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("questionnaire:\n got %+v\nwant %+v", got, want)
		}
	})
}

// R4 search.html §3.1.1.4.12: reference «is also used to search resource
// elements of type Resource», Bundle composition y message.
func TestReferenceResourceElement(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Bundle","type":"document","entry":[{"fullUrl":"urn:uuid:1","resource":{"resourceType":"Composition","id":"c1","status":"final"}}]}`)
		want := searchindex.Reference{Kind: searchindex.KindResource, Type: "Composition", ID: "c1"}
		if got := r.Index.References["composition"]; len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("composition:\n got %+v\nwant %+v", got, want)
		}
	})
}

func TestReferenceCodeableReference(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		if v.name == "R4" {
			t.Skip("ClinicalUseDefinition does not exist in R4")
		}
		r := extract(t, e, `{"resourceType":"ClinicalUseDefinition","type":"contraindication","contraindication":{"diseaseSymptomProcedure":{"reference":{"reference":"Condition/c1"}}}}`)
		got := r.Index.References["contraindication-reference"]
		if len(got) != 1 || got[0].Type != "Condition" || got[0].ID != "c1" {
			t.Errorf("contraindication-reference: %+v", got)
		}
	})
}

// --- Unsupported (plan 001 §2.2) -----------------------------------------

// R5 _in: reference sobre Resource.id (un id). Es un problema de la
// definición: se registra una vez en Unsupported, no en cada recurso.
func TestUnsupportedIsReportedOncePerExtractor(t *testing.T) {
	e := newExtractor(t, versions[2])
	r := extract(t, e, `{"resourceType":"Patient","id":"p1"}`)
	if hasWarning(r, "_in") {
		t.Errorf("_in must not be a per-resource warning: %+v", r.Warnings)
	}
	if !hasUnsupported(e, "_in", "id") {
		t.Errorf("_in should be in Unsupported: %+v", e.Unsupported())
	}
	n := len(e.Unsupported())
	extract(t, e, `{"resourceType":"Patient","id":"p2"}`)
	if len(e.Unsupported()) != n {
		t.Errorf("Unsupported grew with the second resource: %d -> %d", n, len(e.Unsupported()))
	}
}

// Un SearchParameter string sobre una extensión entera (sin .value) no aporta
// valores: se advierte en cada recurso, nunca se pierde en silencio (R8). Con
// fhirpath v1.16.3 el valor llega como Object (defecto reportado:
// extension(url) no da tipo Extension); corregido el defecto, llega como
// Extension, que no tiene hijos de tipo string, y también se advierte.
func TestStringOnWholeExtensionIsReported(t *testing.T) {
	for _, v := range versions[:2] {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			// La URL de la extensión sale de la expresión del propio
			// SearchParameter: en R4 es …/patient-extensions-Patient-mothersMaidenName,
			// que no es la URL de la extensión (…/patient-mothersMaidenName), un
			// defecto del package R4 registrado en el plan 001.
			defs, _ := v.defs()
			var url string
			for _, sp := range defs.SearchParameters("Patient") {
				if sp.Code == "mothersMaidenName" {
					url = sp.Expression[strings.Index(sp.Expression, "'")+1 : strings.LastIndex(sp.Expression, "'")]
				}
			}
			r := extract(t, e, `{"resourceType":"Patient","extension":[{"url":"`+url+`","valueString":"Lorena Díaz"}]}`)
			if got := r.Index.Strings["mothersMaidenName"]; len(got) != 0 {
				t.Errorf("mothersMaidenName: %+v", got)
			}
			// Advertencia por recurso, no Unsupported (que se registra una vez y
			// dejaría sin reporte a los recursos siguientes).
			if !hasWarning(r, "mothersMaidenName") {
				t.Errorf("mothersMaidenName without a warning: %+v", r.Warnings)
			}
			if r2 := extract(t, e, `{"resourceType":"Patient","extension":[{"url":"`+url+`","valueString":"Otra"}]}`); !hasWarning(r2, "mothersMaidenName") {
				t.Error("the second resource must warn too")
			}
		})
	}
}

// Un tipo de parámetro que no está en search-param-type se reporta, no se omite.
func TestUnknownParamTypesAreReported(t *testing.T) {
	for _, v := range versions {
		e := extractorWith(t, v, sp("t-unknown", "geo", "Observation", "Observation.code"))
		extract(t, e, `{"resourceType":"Observation","code":{"coding":[{"system":"http://loinc.org","code":"1"}]},"valueQuantity":{"value":1,"unit":"mg"}}`)
		if !hasUnsupported(e, "t-unknown", "") {
			t.Errorf("%s: a parameter of an unknown type should be in Unsupported", v.name)
		}
	}
}

// Una colección mayor que MaxCollectionSize es una advertencia, no una pérdida
// silenciosa; con un límite mayor, se indexa.
func TestMaxCollectionSize(t *testing.T) {
	v := versions[0]
	defs, _ := v.defs()
	var b strings.Builder
	b.WriteString(`{"resourceType":"Provenance","recorded":"2020-01-01T00:00:00Z","agent":[{"who":{"reference":"Practitioner/1"}}],"target":[`)
	for i := 0; i < 12; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"reference":"Patient/` + string(rune('a'+i)) + `"}`)
	}
	b.WriteString(`]}`)
	small, _ := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, MaxCollectionSize: 10})
	r := extract(t, small, b.String())
	if len(r.Index.References["patient"]) != 0 || !hasWarning(r, "patient") {
		t.Errorf("with limit 10: patient=%d warnings=%+v", len(r.Index.References["patient"]), r.Warnings)
	}
	large, _ := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, MaxCollectionSize: 100})
	if got := extract(t, large, b.String()).Index.References["patient"]; len(got) != 12 {
		t.Errorf("with limit 100: patient=%d, want 12", len(got))
	}
}

// --- filas sin SearchParameter núcleo sobre ese tipo: Definitions de prueba ----

// withParams agrega SearchParameter sintéticos a las definiciones de una
// versión, para probar reglas de la ADR-001 sobre tipos que ningún parámetro
// núcleo usa en las tres versiones.
type withParams struct {
	*definitions.Set
	extra map[string][]searchindex.SearchParameter
}

func (w withParams) SearchParameters(rt string) []searchindex.SearchParameter {
	return append(w.Set.SearchParameters(rt), w.extra[rt]...)
}

func extractorWith(t *testing.T, v version, sps ...searchindex.SearchParameter) *searchindex.Extractor {
	t.Helper()
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	w := withParams{Set: defs, extra: map[string][]searchindex.SearchParameter{}}
	for _, sp := range sps {
		w.extra[sp.Base[0]] = append(w.extra[sp.Base[0]], sp)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: w, Model: v.model})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func sp(code, typ, base, expr string) searchindex.SearchParameter {
	return searchindex.SearchParameter{URL: "http://test/SearchParameter/" + code, Code: code, Type: typ, Base: []string{base}, Expression: expr}
}

// uri sobre subtipos (url, canonical), reference sobre uri, y valores sin dato.
func TestSubtypesAndValuelessRows(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := extractorWith(t, v,
				sp("t-url", "uri", "Endpoint", "Endpoint.address"),                                       // url
				sp("t-canonical", "uri", "QuestionnaireResponse", "QuestionnaireResponse.questionnaire"), // canonical
				sp("t-refuri", "reference", "Endpoint", "Endpoint.meta.source"),                          // uri
				sp("t-cp", "token", "Patient", "Patient.telecom"),
				sp("t-idtype", "token", "Patient", "Patient.identifier"),
				sp("t-str", "string", "Patient", "Patient.name.family"),
			)
			r := extract(t, e, `{"resourceType":"Endpoint","status":"active","address":"https://example.org/fhir","meta":{"source":"Patient/1"}}`)
			if got := r.Index.URIs["t-url"]; !reflect.DeepEqual(got, []string{"https://example.org/fhir"}) {
				t.Errorf("uri sobre url: %q", got)
			}
			if got := r.Index.References["t-refuri"]; len(got) != 1 || got[0].Type != "Patient" || got[0].ID != "1" {
				t.Errorf("reference sobre uri: %+v", got)
			}
			r = extract(t, e, `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"http://x/Questionnaire/q|1"}`)
			if got := r.Index.URIs["t-canonical"]; !reflect.DeepEqual(got, []string{"http://x/Questionnaire/q|1"}) {
				t.Errorf("uri sobre canonical: %q", got)
			}
			// ContactPoint sin value, Identifier con solo type, string sin
			// valor: sin entradas y con advertencia.
			r = extract(t, e, `{"resourceType":"Patient","telecom":[{"system":"phone","use":"home"}],
				"identifier":[{"type":{"coding":[{"system":"http://s","code":"MR"}]}}],
				"name":[{"_family":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]}}]}`)
			for _, code := range []string{"t-cp", "t-idtype"} {
				if len(r.Index.Tokens[code]) != 0 || !hasWarning(r, code) {
					t.Errorf("%s: tokens=%+v, warning=%v", code, r.Index.Tokens[code], hasWarning(r, code))
				}
			}
			if len(r.Index.Strings["t-str"]) != 0 || !hasWarning(r, "t-str") {
				t.Errorf("valueless string: %+v, warning=%v", r.Index.Strings["t-str"], hasWarning(r, "t-str"))
			}
		})
	}
}

// Reference.type solo completa Type si es un tipo de recurso del modelo, y
// nunca en una referencia contained o unknown.
func TestReferenceTypeValidated(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for subject, wantType := range map[string]string{
			`{"reference":"urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc","type":"http://example.org/StructureDefinition/Foo"}`: "",
			`{"reference":"urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc","type":"Patient"}`:                                    "Patient",
			`{"reference":"#p1","type":"Patient"}`:         "",
			`{"reference":"Patient?x=1","type":"Patient"}`: "",
		} {
			r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"contained":[{"resourceType":"Patient","id":"p1"}],"subject":`+subject+`}`)
			if got := r.Index.References["subject"]; len(got) != 1 || got[0].Type != wantType {
				t.Errorf("subject %s: %+v, Type esperado %q", subject, got, wantType)
			}
		}
	})
}

// CodeableReference con solo concept en un parámetro reference: no es una
// referencia; sin entradas y con advertencia.
func TestReferenceCodeableReferenceConceptOnly(t *testing.T) {
	e := newExtractor(t, versions[1]) // R4B: la expresión apunta al CodeableReference entero
	r := extract(t, e, `{"resourceType":"ClinicalUseDefinition","type":"contraindication","contraindication":{"diseaseSymptomProcedure":{"concept":{"text":"x"}}}}`)
	if got := r.Index.References["contraindication-reference"]; len(got) != 0 || !hasWarning(r, "contraindication-reference") {
		t.Errorf("contraindication-reference: %+v, warnings %+v", got, r.Warnings)
	}
}

// Un modelo sin ElementOrder no sirve para la búsqueda string.
type modelWithoutOrder struct{ fhirpath.Model }

func TestNewRequiresElementOrder(t *testing.T) {
	defs, _ := definitions.R4()
	if _, err := searchindex.New(searchindex.Config{Definitions: defs, Model: modelWithoutOrder{r4.FHIRPathModel()}}); err == nil {
		t.Error("a model without ElementOrder should fail")
	}
}

// json.html: un recurso es un único objeto JSON.
func TestExtractRejectsTrailingData(t *testing.T) {
	e := newExtractor(t, versions[0])
	if _, err := e.Extract("Patient", []byte(`{"resourceType":"Patient"} x`), nil); err == nil {
		t.Error("JSON with trailing text should fail")
	}
}
