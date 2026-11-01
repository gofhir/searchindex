package definitions_test

import (
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

func load(t *testing.T, name string) *definitions.Set {
	t.Helper()
	loaders := map[string]func() (*definitions.Set, error){
		"R4": definitions.R4, "R4B": definitions.R4B, "R5": definitions.R5,
	}
	s, err := loaders[name]()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return s
}

func codes(params []searchindex.SearchParameter) map[string]searchindex.SearchParameter {
	m := map[string]searchindex.SearchParameter{}
	for _, p := range params {
		m[p.Code] = p
	}
	return m
}

func TestVersions(t *testing.T) {
	for name, want := range map[string]string{"R4": "4.0.1", "R4B": "4.3.0", "R5": "5.0.0"} {
		if got := load(t, name).FHIRVersion(); got != want {
			t.Errorf("%s: FHIRVersion = %q, quiero %q", name, got, want)
		}
	}
}

func TestSearchParametersIncludeInheritedOnce(t *testing.T) {
	for _, name := range []string{"R4", "R4B", "R5"} {
		params := load(t, name).SearchParameters("Observation")
		m := codes(params)
		if len(m) != len(params) {
			t.Errorf("%s: duplicate codes (%d parameters, %d codes)", name, len(params), len(m))
		}
		for _, code := range []string{"code", "subject", "date", "value-quantity", "component-code-value-quantity", "_id", "_lastUpdated", "_text"} {
			if _, ok := m[code]; !ok {
				t.Errorf("%s: Observation without parameter %q", name, code)
			}
		}
	}
}

func TestBundleDoesNotInheritDomainResource(t *testing.T) {
	m := codes(load(t, "R4").SearchParameters("Bundle"))
	if _, ok := m["_text"]; ok {
		t.Error("Bundle does not derive from DomainResource and must not have _text")
	}
	if _, ok := m["_id"]; !ok {
		t.Error("Bundle debe heredar _id de Resource")
	}
}

func TestBaseChainComesFromStructureDefinitions(t *testing.T) {
	// Sin listas a mano: la herencia sale de baseDefinition y los parámetros de
	// cada versión. R4 define _text solo para DomainResource; R4B y R5 agregan
	// Resource-text, así que ahí también Bundle, Binary y Parameters lo tienen.
	wantURL := map[string]string{
		"R4":  "",
		"R4B": "http://hl7.org/fhir/SearchParameter/Resource-text",
		"R5":  "http://hl7.org/fhir/SearchParameter/Resource-text",
	}
	for name, url := range wantURL {
		s := load(t, name)
		for _, rt := range []string{"Bundle", "Binary", "Parameters"} {
			got := codes(s.SearchParameters(rt))["_text"].URL
			if got != url {
				t.Errorf("%s: %s._text = %q, quiero %q", name, rt, got, url)
			}
		}
		// Patient deriva de DomainResource: gana DomainResource-text por estar
		// antes en la cadena de bases.
		if got := codes(s.SearchParameters("Patient"))["_text"].URL; got != "http://hl7.org/fhir/SearchParameter/DomainResource-text" {
			t.Errorf("%s: Patient._text = %q", name, got)
		}
	}
}

func TestCompositeComponentsResolve(t *testing.T) {
	for _, name := range []string{"R4", "R4B", "R5"} {
		s := load(t, name)
		sp := codes(s.SearchParameters("Observation"))["component-code-value-quantity"]
		if sp.Type != "composite" || len(sp.Components) != 2 {
			t.Fatalf("%s: composite inesperado: %+v", name, sp)
		}
		for _, c := range sp.Components {
			if _, ok := s.SearchParameterByURL(c.Definition); !ok {
				t.Errorf("%s: component %q does not resolve", name, c.Definition)
			}
		}
	}
}

func TestIsArrayElement(t *testing.T) {
	s := load(t, "R4")
	cases := map[string]bool{
		"Observation.component":      true,
		"Observation.category":       true,
		"Observation.component.code": false,
		"Observation.code":           false,
		"Observation.subject":        false,
		"Patient.name":               true,
		// Los elementos internos de un tipo de datos (HumanName.given) no están
		// en el snapshot del recurso: igual que IsArrayElement de server.
		"Patient.name.given": false,
	}
	for path, want := range cases {
		if got := s.IsArrayElement("Observation", path); path[:8] == "Observat" && got != want {
			t.Errorf("IsArrayElement(Observation, %s) = %v, quiero %v", path, got, want)
		}
		if got := s.IsArrayElement("Patient", path); path[:8] == "Patient." && got != want {
			t.Errorf("IsArrayElement(Patient, %s) = %v, quiero %v", path, got, want)
		}
	}
}

// D2 (plan 003): el sistema de Money.currency sale de su binding required, el
// ValueSet currencies, que incluye solo urn:iso:std:iso:4217 en las tres
// versiones (datatypes.html, Money). Un binding a un ValueSet que mezcla
// sistemas no tiene uno solo, y un binding extensible no cuenta.
func TestBindingSystem(t *testing.T) {
	for _, name := range []string{"R4", "R4B", "R5"} {
		s := load(t, name)
		if got, ok := s.BindingSystem("Money.currency"); !ok || got != "urn:iso:std:iso:4217" {
			t.Errorf("%s: Money.currency = %q, %v", name, got, ok)
		}
		// Quantity.comparator: required, CodeSystem quantity-comparator.
		if got, ok := s.BindingSystem("Quantity.comparator"); !ok || got != "http://hl7.org/fhir/quantity-comparator" {
			t.Errorf("%s: Quantity.comparator = %q, %v", name, got, ok)
		}
		// Observation.code: binding example, no required.
		if got, ok := s.BindingSystem("Observation.code"); ok {
			t.Errorf("%s: Observation.code = %q, want no system", name, got)
		}
		// Task.intent: required a task-intent, que incluye task-intent y
		// request-intent; con dos sistemas no hay uno solo.
		if got, ok := s.BindingSystem("Task.intent"); ok {
			t.Errorf("%s: Task.intent (two systems) = %q, want no system", name, got)
		}
		if got, ok := s.BindingSystem("Patient.maritalStatus"); ok {
			t.Errorf("%s: Patient.maritalStatus (extensible) = %q, want no system", name, got)
		}
	}
}

// SearchParameter.component.definition es un canonical (R4
// searchparameter-definitions.html#SearchParameter.component.definition), y
// un canonical puede llevar |version (references.html#canonical): resuelve
// solo si coincide con SearchParameter.version (plan 004 §3, 2).
func TestSearchParameterByCanonical(t *testing.T) {
	const url = "http://hl7.org/fhir/SearchParameter/Observation-value-quantity"
	for name, version := range map[string]string{"R4": "4.0.1", "R4B": "4.3.0", "R5": "5.0.0"} {
		s := load(t, name)
		sp, ok := s.SearchParameterByURL(url)
		if !ok || sp.Version != version {
			t.Fatalf("%s: %s = %+v, %v; want version %s", name, url, sp, ok, version)
		}
		if got, ok := s.SearchParameterByURL(url + "|" + version); !ok || got.URL != url {
			t.Errorf("%s: canonical with matching version does not resolve: %+v, %v", name, got, ok)
		}
		if _, ok := s.SearchParameterByURL(url + "|3.0.2"); ok {
			t.Errorf("%s: canonical with another version resolves", name)
		}
		if _, ok := s.SearchParameterByURL(url + "|"); ok {
			t.Errorf("%s: canonical with an empty version resolves", name)
		}
	}
}

// AllSearchParameters son todas las definiciones, una por URL, y cada una
// resuelve por su URL (plan 004 §3, 12).
func TestAllSearchParameters(t *testing.T) {
	for _, name := range []string{"R4", "R4B", "R5"} {
		s := load(t, name)
		all := s.AllSearchParameters()
		seen := map[string]bool{}
		composites := 0
		for _, sp := range all {
			if seen[sp.URL] {
				t.Errorf("%s: %s twice", name, sp.URL)
			}
			seen[sp.URL] = true
			if got, ok := s.SearchParameterByURL(sp.URL); !ok || got.URL != sp.URL {
				t.Errorf("%s: %s does not resolve", name, sp.URL)
			}
			if sp.Type == "composite" {
				composites++
			}
		}
		// Contados en los packages núcleo (plan 004 §1.4).
		want := map[string]int{"R4": 46, "R4B": 46, "R5": 26}[name]
		if composites != want {
			t.Errorf("%s: %d composites, want %d", name, composites, want)
		}
		for _, code := range []string{"component-code-value-quantity"} {
			found := false
			for _, sp := range s.SearchParameters("Observation") {
				found = found || (sp.Code == code && seen[sp.URL])
			}
			if !found {
				t.Errorf("%s: %s is not among all the definitions", name, code)
			}
		}
	}
}
