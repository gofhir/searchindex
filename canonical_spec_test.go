package searchindex_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Los canonical de la 011b (plan 011b, D6; ADR-013): references.html §2.3.0.5
// («References of type canonical may include a version… append the version to
// the reference with a '|'») y «Canonical Reference and Fragments»
// (`http://fhir.acme.com/Questionnaire/example|1.0#vs1` es el value set con id
// vs1 de la versión 1.0 del cuestionario). Cada esperado está escrito a mano
// desde el texto, no sale de correr el código.

// El fragmento va en su campo: ni la URL ni la versión lo contienen.
func TestSpecCanonicalFragmentIsSeparated(t *testing.T) {
	const u = "http://fhir.acme.com/Questionnaire/example"
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, c := range []struct {
			in   string
			want searchindex.Reference
		}{
			{u, searchindex.Reference{Kind: searchindex.KindCanonical, URL: u}},
			{u + "|1.0", searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Version: "1.0"}},
			// El ejemplo de la especificación.
			{u + "|1.0#vs1", searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Version: "1.0", Fragment: "vs1"}},
			{u + "#vs1", searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Fragment: "vs1"}},
			// «<answerValueSet value="#vs1"/>»: un fragmento solo es el contenido del propio recurso.
			{"#vs1", searchindex.Reference{Kind: searchindex.KindCanonical, Fragment: "vs1"}},
			// Un «#» sin nada detrás no es un fragmento.
			{u + "#", searchindex.Reference{Kind: searchindex.KindCanonical, URL: u + "#"}},
			// La consulta de un valor set implícito conserva su «?».
			{"http://snomed.info/sct?fhir_vs|2024", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://snomed.info/sct?fhir_vs", Version: "2024"}},
			{"http://snomed.info/sct?fhir_vs#a|2024", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://snomed.info/sct?fhir_vs", Version: "2024", Fragment: "a"}},
		} {
			js := `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + c.in + `"}`
			r := extract(t, e, js)
			got := r.Index.References["questionnaire"]
			if len(got) != 1 || got[0] != c.want {
				t.Errorf("%q: %+v, want %+v", c.in, got, c.want)
			}
		}
	})
}

// CanonicalParts lee las dos escrituras: la nueva (fragmento aparte) y la de un
// Result guardado antes de la 011b (el fragmento dentro de URL o de Version).
func TestSpecCanonicalPartsReadsOldIndexes(t *testing.T) {
	const u = "http://example.org/Q"
	for _, c := range []struct {
		name       string
		r          searchindex.Reference
		url, ver   string
		wantFrag   string
		wantReread bool
	}{
		{"new, with everything", searchindex.Reference{URL: u, Version: "1.0", Fragment: "vs1"}, u, "1.0", "vs1", false},
		{"new, no fragment", searchindex.Reference{URL: u, Version: "1.0"}, u, "1.0", "", false},
		{"old, fragment in the version", searchindex.Reference{URL: u, Version: "1.0#vs1"}, u, "1.0", "vs1", true},
		{"old, fragment in the URL", searchindex.Reference{URL: u + "#vs1"}, u, "", "vs1", true},
		{"old, fragment-only canonical", searchindex.Reference{URL: "#vs1"}, "", "", "vs1", true},
		{"old, fragment in the URL with a version", searchindex.Reference{URL: u + "#vs1", Version: "2"}, u, "2", "vs1", true},
		{"a trailing # is not a fragment", searchindex.Reference{URL: u + "#"}, u + "#", "", "", false},
		{"the new fragment wins", searchindex.Reference{URL: u, Fragment: "a"}, u, "", "a", false},
	} {
		url, ver, frag := c.r.CanonicalParts()
		if url != c.url || ver != c.ver || frag != c.wantFrag {
			t.Errorf("%s: (%q, %q, %q), want (%q, %q, %q)", c.name, url, ver, frag, c.url, c.ver, c.wantFrag)
		}
	}
}

// R5 references §2.1.3.0.7: «a partial version was specified e.g. …|1.2
// matches both versions 1.2.1 and 1.2.3-draft»; R4 §3.1.1.4.13 (:below): «|1
// matches 1.0 and 1.1». La regla es de uno o dos segmentos numéricos: cualquier
// otra versión solo se cubre a sí misma (ADR-013).
func TestSpecCanonicalVersionCovers(t *testing.T) {
	for _, c := range []struct {
		query, stored string
		want          bool
	}{
		// Los ejemplos del texto.
		{"1.2", "1.2.1", true}, {"1.2", "1.2.3-draft", true}, {"1", "1.0", true}, {"1", "1.1", true},
		// Igual, siempre.
		{"1.2", "1.2", true}, {"1.2.2", "1.2.2", true}, {"2023-Q1", "2023-Q1", true},
		// Una cifra más no es un segmento más.
		{"1.2", "1.20", false}, {"1", "10", false}, {"1", "1x", false}, {"1.2", "1.2x", false},
		// Un sufijo sin punto no es un hijo.
		{"1.2", "1.2-draft", false}, {"1", "1-draft", false},
		// Tres segmentos o más: solo igual.
		{"1.2.0", "1.2.0.1", false}, {"1.2.0", "1.2.0-draft", false}, {"1.2.0", "1.2.0", true}, {"1.2.3.4", "1.2.3.4.5", false},
		// Versiones que no son numéricas: solo igual (sin plegar mayúsculas).
		{"2023-Q1", "2023-Q1.1", false}, {"v1", "v1.2", false}, {"V1", "v1", false}, {"1.a", "1.a.1", false},
		{"1.2-draft", "1.2-draft.1", false}, {"2023", "2023-01", false}, {"2023", "2023.1", true},
		// Vacíos y segmentos vacíos.
		{"", "", true}, {"", "1.0", false}, {"1.0", "", false}, {"1.", "1.0", false}, {".1", ".1.2", false}, {"1..2", "1..2.3", false},
		// Dígitos que no son ASCII no son un segmento numérico.
		{"١", "١.0", false},
	} {
		if got := searchindex.CanonicalVersionCovers(c.query, c.stored); got != c.want {
			t.Errorf("CanonicalVersionCovers(%q, %q) = %v, want %v", c.query, c.stored, got, c.want)
		}
	}
}

// references.html §2.3.0.5 (R4 y R4B): la lista de los tipos con URL canónica,
// escrita a mano en queryrules.go, es la del texto de la especificación
// (testdata/spec/canonical-types-*.txt, que sale del texto). Con la copia local
// del texto (.cache/spec-011b/), también contra ella.
func TestSpecCanonicalSpecTypesMatchTheSpecText(t *testing.T) {
	for _, c := range []struct{ name, version string }{{"R4", "4.0.1"}, {"R4B", "4.3.0"}} {
		raw, err := os.ReadFile(filepath.Join("testdata", "spec", "canonical-types-"+c.name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Fields(string(raw))
		got := searchindex.CanonicalSpecTypes(c.version)
		sort.Strings(want)
		sorted := slices.Clone(got)
		sort.Strings(sorted)
		if !slices.Equal(sorted, want) {
			t.Errorf("%s: the list in queryrules.go differs from the text:\n got %v\nwant %v", c.name, sorted, want)
		}
		if len(got) < 25 {
			t.Errorf("%s: only %d types", c.name, len(got))
		}
		// La copia del texto de la especificación, si está.
		page, err := os.ReadFile(filepath.Join(".cache", "spec-011b", "ref-"+c.name+".txt"))
		if err != nil {
			continue
		}
		text := string(page)
		i := strings.Index(text, "allowed to be the target of a references to a canonical URLs:")
		j := strings.Index(text, "A few elements that have references to canonical URLs")
		if i < 0 || j < i {
			t.Errorf("%s: the list is not in the cached spec text", c.name)
			continue
		}
		var fromText []string
		word := regexp.MustCompile(`^[A-Za-z]+$`)
		for _, l := range strings.Split(text[i:j], "\n")[1:] {
			if l = strings.TrimSpace(l); word.MatchString(l) {
				fromText = append(fromText, l)
			}
		}
		sort.Strings(fromText)
		if !slices.Equal(fromText, want) {
			t.Errorf("%s: testdata/spec differs from the cached spec text:\n got %v\nwant %v", c.name, want, fromText)
		}
	}
	// R5 no tiene lista: sale de los packages.
	if got := searchindex.CanonicalSpecTypes("5.0.0"); got != nil {
		t.Errorf("R5: the list from the references page applies to R4 and R4B only: %v", got)
	}
	// Las dos listas difieren como difieren los textos (Citation de R4B, no de R4).
	r4, r4b := searchindex.CanonicalSpecTypes("4.0.1"), searchindex.CanonicalSpecTypes("4.3.0")
	if !slices.Contains(r4, "EffectEvidenceSynthesis") || slices.Contains(r4b, "EffectEvidenceSynthesis") ||
		slices.Contains(r4, "Citation") || !slices.Contains(r4b, "Citation") {
		t.Errorf("R4 and R4B lists are not the ones of their texts: R4 %v, R4B %v", r4, r4b)
	}
}

// En R5 los tipos canónicos salen de los packages: los que implementan
// CanonicalResource por structuredefinition-implements, directa o por una
// interfaz derivada (MetadataResource). Device tiene `url` y `version`, pero
// `Device.url` es una dirección y `Device.version` la versión del equipo: no es
// canónico (R5 §3.2.1.6.1.5, «specific data elements of type uri that act as
// canonical URL's»).
func TestSpecCanonicalTypesFromPackagesR5(t *testing.T) {
	r5, err := definitions.R5()
	if err != nil {
		t.Fatal(err)
	}
	got := r5.CanonicalResourceTypes()
	for _, in := range []string{"ValueSet", "CodeSystem", "StructureDefinition", "SearchParameter", "Questionnaire",
		"ActorDefinition", "Requirements", "TestPlan", "SubscriptionTopic", "ConditionDefinition", "MedicationKnowledge"} {
		// Implementan MetadataResource (que implementa CanonicalResource) o CanonicalResource.
		if !slices.Contains(got, in) {
			t.Errorf("R5: %s is missing from the canonical types", in)
		}
	}
	for _, out := range []string{"Device", "DeviceDefinition", "Patient", "Bundle", "Observation", "CanonicalResource", "MetadataResource", "DomainResource"} {
		if slices.Contains(got, out) {
			t.Errorf("R5: %s is not a canonical resource type", out)
		}
	}
	if !sort.StringsAreSorted(got) || len(got) < 30 {
		t.Errorf("R5: %d types, sorted %v", len(got), sort.StringsAreSorted(got))
	}
	// Quien consulta no puede cambiar los datos del conjunto.
	got[0] = "Tampered"
	if slices.Contains(r5.CanonicalResourceTypes(), "Tampered") {
		t.Error("CanonicalResourceTypes returns the Set's own slice")
	}
	// R4 y R4B no traen la extensión: sus tipos son la lista de references.
	for _, load := range []func() (*definitions.Set, error){definitions.R4, definitions.R4B} {
		set, err := load()
		if err != nil {
			t.Fatal(err)
		}
		if len(set.CanonicalResourceTypes()) != 0 {
			t.Errorf("%s: packages without the extension give types: %v", set.FHIRVersion(), set.CanonicalResourceTypes())
		}
		types, ok := searchindex.CanonicalResourceTypes(set)
		if !ok || !slices.Equal(types, searchindex.CanonicalSpecTypes(set.FHIRVersion())) {
			t.Errorf("%s: CanonicalResourceTypes = %v, %v", set.FHIRVersion(), types, ok)
		}
	}
	types, ok := searchindex.CanonicalResourceTypes(r5)
	if !ok || !slices.Equal(types, r5.CanonicalResourceTypes()) {
		t.Errorf("R5: CanonicalResourceTypes = %v, %v", types, ok)
	}
}

// Una implementación de Definitions que no dice qué tipos son canónicos (R5, sin
// la interfaz opcional) no los inventa: ok es falso.
func TestSpecCanonicalTypesWithoutProvider(t *testing.T) {
	r5, err := definitions.R5()
	if err != nil {
		t.Fatal(err)
	}
	// Solo la interfaz Definitions: sin los métodos extra del Set.
	var plain searchindex.Definitions = struct{ searchindex.Definitions }{r5}
	if types, ok := searchindex.CanonicalResourceTypes(plain); ok || types != nil {
		t.Errorf("a plain R5 Definitions: %v, %v", types, ok)
	}
}

// near (R4 §3.1.1.4.21, «using the WGS84 datum»): la latitud va de -90 a 90 y la
// longitud de -180 a 180, con los límites incluidos. Fuera de rango, Extract
// conserva el valor y agrega una advertencia no-value; sin latitud o sin
// longitud, una incomplete (plan 011b, D5).
func TestSpecExtractCoordinatesRange(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, c := range []struct {
			lat, lon string
			valid    bool
		}{
			{"0", "0", true}, {"90", "180", true}, {"-90", "-180", true}, {"90.0", "-180.000", true}, {"89.999999999", "179.999999999", true},
			{"90.000000001", "0", false}, {"-90.000000001", "0", false}, {"0", "180.000000001", false}, {"0", "-180.000000001", false},
			{"91", "0", false}, {"0", "181", false}, {"1000", "1000", false},
		} {
			js := `{"resourceType":"Location","position":{"longitude":` + c.lon + `,"latitude":` + c.lat + `}}`
			r := extract(t, e, js)
			if got := len(r.Index.Coordinates["near"]); got != 1 {
				t.Errorf("(%s, %s): %d entries, want 1: the index keeps the value as it came", c.lat, c.lon, got)
				continue
			}
			warned := hasWarning(r, "near")
			if warned == c.valid {
				t.Errorf("(%s, %s): valid=%v but warned=%v", c.lat, c.lon, c.valid, warned)
			}
			for _, w := range r.Warnings {
				if w.Param == "near" && w.Kind != searchindex.WarningNoValue {
					t.Errorf("(%s, %s): %q is %q, want no-value", c.lat, c.lon, w.Reason, w.Kind)
				}
			}
			ca := r.Index.Coordinates["near"][0]
			if searchindex.ValidCoordinates(ca.Latitude, ca.Longitude) != c.valid {
				t.Errorf("(%s, %s): ValidCoordinates = %v", c.lat, c.lon, !c.valid)
			}
		}
		// Sin longitud: la posición no se puede leer.
		r := extract(t, e, `{"resourceType":"Location","position":{"latitude":1}}`)
		if len(r.Index.Coordinates["near"]) != 0 || len(r.Warnings) != 1 || r.Warnings[0].Kind != searchindex.WarningIncomplete {
			t.Errorf("a position without longitude: %+v %+v", r.Index.Coordinates, r.Warnings)
		}
	})
}

// IsNearParameter: el special de Location.position, por su elemento y no por su
// código; los demás special no lo son.
func TestSpecIsNearParameter(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		set, err := definitions.R4()
		if v.name == "R4B" {
			set, err = definitions.R4B()
		}
		if v.name == "R5" {
			set, err = definitions.R5()
		}
		if err != nil {
			t.Fatal(err)
		}
		var near, other int
		for _, sp := range set.AllSearchParameters() {
			if searchindex.IsNearParameter(sp) {
				near++
				if sp.Code != "near" || sp.Type != "special" {
					t.Errorf("%s: %+v is taken for near", v.name, sp)
				}
			} else if sp.Type == "special" {
				other++
			}
		}
		if near != 1 || other == 0 {
			t.Errorf("%s: %d near parameters and %d other specials", v.name, near, other)
		}
	})
}
