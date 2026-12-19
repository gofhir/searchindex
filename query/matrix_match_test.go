package query_test

import (
	"errors"
	"testing"

	"github.com/gofhir/searchindex/query"
)

// Los casos de Match de TestModifierMatrix (plan 010, criterio 1): cada fila de
// la ADR-010 con estado «in» tiene un caso que casa y otro que no; cada fila de
// terminología, uno con el fake y otro sin la interfaz. Las filas que dan error
// o van al 011 se cubren en Parse. Una fila sin caso aquí hace fallar el test.
//
// Cada caso es un recurso escrito a mano, el parámetro con su modificador y dos
// valores: el que casa y el que no, con la sección de la especificación de la
// que sale.
type matchCase struct {
	rt, res, key, hit, miss string
}

const (
	absentPatient     = `{"resourceType":"Patient","active":true}`
	rowQuestionnaire  = "http://example.org/fhir/questionnaire/patient-intake"
	rowValueSetURL    = "http://acme.org/fhir/ValueSet/123"
	rowTypeIdentifier = v2Types + "|MR|12345"
)

var matchCases = map[string]matchCase{
	// :missing (R4 §3.1.1.4.18, R5 §3.2.1.5.5.9): true casa con la ausencia, false no.
	"missing number":    {"RiskAssessment", `{"resourceType":"RiskAssessment","status":"final"}`, "probability:missing", "true", "false"},
	"missing date":      {"Patient", absentPatient, "birthdate:missing", "true", "false"},
	"missing string":    {"Patient", absentPatient, "family:missing", "true", "false"},
	"missing token":     {"Patient", absentPatient, "gender:missing", "true", "false"},
	"missing reference": {"Observation", `{"resourceType":"Observation","status":"final","code":{"text":"x"}}`, "subject:missing", "true", "false"},
	"missing quantity":  {"Observation", `{"resourceType":"Observation","status":"final","code":{"text":"x"}}`, "value-quantity:missing", "true", "false"},
	"missing uri":       {"ValueSet", `{"resourceType":"ValueSet","status":"draft"}`, "url:missing", "true", "false"},
	// string: :exact distingue mayúsculas, :contains busca dentro (R4 §3.1.1.4.8, R5 §3.2.1.5.5.4 y .5).
	"exact string":    {"Patient", `{"resourceType":"Patient","name":[{"family":"Smith"}]}`, "family:exact", "Smith", "smith"},
	"contains string": {"Patient", `{"resourceType":"Patient","name":[{"family":"Smith"}]}`, "family:contains", "MIT", "xyz"},
	// token (R4 §3.1.1.4.10, R5 §3.2.1.5.5.10 y .12 y .13).
	"text token":    {"Observation", `{"resourceType":"Observation","status":"final","code":{"text":"Headache finding"}}`, "code:text", "head", "finding"},
	"not token":     {"Patient", `{"resourceType":"Patient","gender":"male"}`, "gender:not", "female", "male"},
	"of-type token": {"Patient", `{"resourceType":"Patient","identifier":[{"type":{"coding":[{"system":"` + v2Types + `","code":"MR"}]},"value":"12345"}]}`, "identifier:of-type", rowTypeIdentifier, v2Types + "|MR|99"},
	// R5 §3.2.1.5.5.3 (TU): el inicio del código sin distinguir mayúsculas.
	"code-text token": {"Patient", lang("en-AU"), "language:code-text", "EN", "fr"},
	// reference (R4 §3.1.1.4.12 y .13, R5 §3.2.1.5.5.6, .13 y §3.2.1.6.2).
	"identifier reference": {"Observation", obsRef(`{"identifier":{"system":"http://acme.org/mrn","value":"1"}}`), "subject:identifier", "http://acme.org/mrn|1", "http://acme.org/mrn|2"},
	"below reference":      {"QuestionnaireResponse", `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + rowQuestionnaire + `|3.0"}`, "questionnaire:below", rowQuestionnaire, "http://example.org/other"},
	"text reference":       {"Observation", obsRef(`{"display":"Patient X"}`), "subject:text", "patient", "zzz"},
	"code-text reference":  {"Observation", obsRef(`{"display":"Patient X"}`), "subject:code-text", "patient", "zzz"},
	// uri (R4 §3.1.1.4.9, R5 §3.2.1.5.5.1.4, .2.4 y .4).
	"above uri":    {"ValueSet", `{"resourceType":"ValueSet","status":"draft","url":"` + rowValueSetURL + `"}`, "url:above", rowValueSetURL + "/_history/5", "http://other.org/x"},
	"below uri":    {"ValueSet", `{"resourceType":"ValueSet","status":"draft","url":"` + rowValueSetURL + `"}`, "url:below", "http://acme.org/fhir/", "http://other.org/"},
	"contains uri": {"ValueSet", `{"resourceType":"ValueSet","status":"draft","url":"` + rowValueSetURL + `"}`, "url:contains", "ACME", "zzz"},
	// terminología (D9): el ValueSet y la jerarquía del fake.
	"in token":     {"Patient", lang("en-GB"), "language:in", langSetURL, "http://example.org/fhir/ValueSet/other"},
	"not-in token": {"Patient", lang("en-GB"), "language:not-in", "http://example.org/fhir/ValueSet/other", langSetURL},
	"above token":  {"Patient", lang("en"), "language:above", langSystem + "|en-GB", langSystem + "|fr"},
	"below token":  {"Patient", lang("en-GB"), "language:below", langSystem + "|en", langSystem + "|fr"},
}

// matchRow comprueba una fila «in» o de terminología de la tabla contra su caso.
func matchRow(t *testing.T, e *env, r query.Row) {
	t.Helper()
	name := r.Modifier + " " + r.ParamType
	c, ok := matchCases[name]
	if !ok {
		t.Errorf("%s %s: the row has no Match case", r.Family, name)
		return
	}
	res := e.extract(t, c.rt, c.res)
	if r.State == "terminology" {
		with := []query.MatchOption{query.WithTerminology(&fakeTerminology{})}
		for _, k := range []struct {
			value string
			ok    bool
		}{{c.hit, true}, {c.miss, false}} {
			got, err := e.matchWith(t, res, c.rt, nil, with, c.key, k.value)
			if err != nil || got != k.ok {
				t.Errorf("%s %s: %s=%s = %v, %v; want %v", r.Family, name, c.key, k.value, got, err, k.ok)
			}
		}
		if got, err := e.matchWith(t, res, c.rt, nil, nil, c.key, c.hit); !errors.Is(err, query.ErrNoTerminology) || got {
			t.Errorf("%s %s without Terminology: %v, %v; want ErrNoTerminology", r.Family, name, got, err)
		}
		return
	}
	for _, k := range []struct {
		value string
		ok    bool
	}{{c.hit, true}, {c.miss, false}} {
		got, err := e.matchWith(t, res, c.rt, nil, nil, c.key, k.value)
		if err != nil || got != k.ok {
			t.Errorf("%s %s: %s=%s = %v, %v; want %v", r.Family, name, c.key, k.value, got, err, k.ok)
		}
	}
}
