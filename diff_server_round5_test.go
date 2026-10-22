package searchindex_test

// Pruebas de la ronda 5 del code review del 001f (Codex y Fable). Cada una
// falla si la verificación acepta un valor sin fuente en raw o rechaza uno
// legítimo.

import (
	"path/filepath"
	"testing"

	"github.com/gofhir/searchindex"
)

func TestDiffRound5ResolveUnionReusesOccurrence(t *testing.T) {
	d := newDiffCount()
	r := searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/p/_history/v", Type: "Patient", ID: "p", Version: "v"}
	c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "patient", Type: "reference", Expression: "Observation.subject.where(resolve() is Patient) | Observation.subject.where(resolve() is Patient)"}, res: []byte(`{"resourceType":"Observation","subject":{"reference":"Patient/p/_history/v"}}`)}
	compareReferences(c, nil, []searchindex.Reference{r, r})
	if len(d.unexplained) == 0 {
		t.Fatalf("one resource occurrence reused across union branches: %v", d.classes)
	}
}

func TestDiffRound5RelativeIdentifierSystemDiscarded(t *testing.T) {
	// Identifier.system is a uri and may be relative. local-mrn is not a
	// member of the required ContactPoint.system binding.
	d := unexplainedTokens([]oldToken{{Param: "x", System: "local-mrn", Value: "123"}}, []searchindex.Token{{Code: "123", Kind: "ContactPoint"}}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"system":"local-mrn","value":"123"}`)
	if len(d.unexplained) == 0 {
		t.Fatalf("Identifier system discarded: %v", d.classes)
	}
}

func TestDiffRound5InventedPrimitiveKind(t *testing.T) {
	d := unexplainedTokens([]oldToken{{Param: "x", Value: "active"}}, []searchindex.Token{{Code: "active", Kind: "notAFHIRType"}}, searchindex.SearchParameter{Code: "x", Type: "token"}, `"active"`)
	if len(d.unexplained) == 0 {
		t.Fatal("invented primitive Kind accepted")
	}
}

func TestDiffRound5ReadingsSurviveComparison(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		old       oldRef
		ref       searchindex.Reference
	}{
		{"non-uuid urn", `{"reference":"urn:isbn:0451450523"}`, oldRef{Param: "x", URL: "urn:isbn:0451450523"}, searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "urn:isbn:0451450523"}},
		{"opaque with type", `{"reference":"mailto:p@example.org","type":"Patient"}`, oldRef{Param: "x", URL: "mailto:p@example.org", TargetType: "Patient"}, searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "mailto:p@example.org", Type: "Patient"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := unexplainedRefs([]oldRef{tc.old}, []searchindex.Reference{tc.ref}, searchindex.SearchParameter{Code: "x", Type: "reference"}, tc.raw)
			if len(d.unexplained) > 0 {
				t.Fatalf("ADR-002 reading rejected: %v", d.unexplained)
			}
		})
	}
}

func TestDiffRound5StringUnionReusesMatchedSource(t *testing.T) {
	d := newDiffCount()
	c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "name", Type: "string", Expression: "Patient.name | Patient.name.where(use='official')"}, raw: rawEval{Count: 2, Values: []string{`{"given":["Ana"]}`, `{"given":["Bea"]}`}}}
	compareStrings(c, []oldString{{Param: "name", Original: "Ana", Normalized: "ana"}}, []searchindex.String{{Exact: "Ana", Normalized: "ana"}, {Exact: "Ana", Normalized: "ana"}})
	if len(d.unexplained) == 0 {
		t.Fatalf("one raw string occurrence consumed twice: %v", d.classes)
	}
}

func TestDiffRound5StringDateReusesSource(t *testing.T) {
	d := newDiffCount()
	c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "x", Type: "string"}, raw: rawEval{Count: 1, Values: []string{`"2020-01-01"`}, Dates: []string{"2020-01-01"}}}
	compareParam(c, nil, oldLine{}, searchindex.Index{Strings: map[string][]searchindex.String{"x": {{Exact: "2020-01-01", Normalized: "2020-01-01"}, {Exact: "2020-01-01", Normalized: "2020-01-01"}}}})
	if len(d.unexplained) == 0 {
		t.Fatalf("one raw date string consumed twice: %v", d.classes)
	}
}

func TestDiffRound5ConceptFallbackReusesText(t *testing.T) {
	d := unexplainedTokens([]oldToken{{Param: "x", Text: "T D"}}, []searchindex.Token{{Display: "D", Text: "T", Kind: "CodeableConcept"}, {Text: "T", Kind: "CodeableConcept"}}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"text":"T","coding":[{"display":"D"}]}`)
	if len(d.unexplained) == 0 {
		t.Fatalf("extra fallback token accepted alongside display-only coding: %v", d.classes)
	}
}

func TestDiffRound5ResolveSubtractsDifferentReferenceObject(t *testing.T) {
	// Equal literal URLs do not make distinct Reference objects equal: their
	// logical identifiers differ. The first branch is present in raw; the
	// second is the versioned occurrence lost by resolve().
	a := `{"reference":"Patient/p/_history/v","identifier":{"value":"a"}}`
	b := `{"reference":"Patient/p/_history/v","identifier":{"value":"b"}}`
	c := cmpCtx{sp: searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "Observation.subject | Observation.performer.where(resolve() is Patient)"}, res: []byte(`{"resourceType":"Observation","subject":` + a + `,"performer":[` + b + `]}`), raw: rawEval{Count: 1, Values: []string{a}}}
	r := searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/p/_history/v", Type: "Patient", ID: "p", Version: "v", IdentifierValue: "a"}
	s := r
	s.IdentifierValue = "b"
	if why := provenFromRaw(c, nil, []searchindex.Reference{r, s}); why != "" {
		t.Fatalf("different Reference occurrence incorrectly subtracted: %s", why)
	}
}

func TestDiffRound5ResolveIgnoresTrailingFilter(t *testing.T) {
	d := newDiffCount()
	r := searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/p/_history/v", Type: "Patient", ID: "p", Version: "v"}
	c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "Observation.subject.where(resolve() is Patient).where(identifier.value = 'keep')"}, res: []byte(`{"resourceType":"Observation","subject":{"reference":"Patient/p/_history/v"}}`)}
	compareReferences(c, nil, []searchindex.Reference{r})
	if len(d.unexplained) == 0 {
		t.Fatalf("Reference excluded by the full expression accepted: %v", d.classes)
	}
}

// El token de un ContactPoint es su value (§3.1.1.4.10; DESIGN §7), y un
// resultado es ContactPoint solo si su system es un código del binding
// requerido de ContactPoint.system, leído del package núcleo (ronda 5: un
// Identifier con system «local-mrn» pasaba por ContactPoint y perdía el
// system).
func TestDiffContactPointFromItsBinding(t *testing.T) {
	for _, v := range versions {
		contact := contactPointSystems(t, filepath.Join(packagesDir(t), corePackages[v.name]))
		sp := searchindex.SearchParameter{Code: "x", Type: "token"}
		ctx := func(raw string) cmpCtx {
			return cmpCtx{d: newDiffCount(), where: "x", sp: sp, raw: rawEval{Count: 1, Values: []string{raw}}, contactSystem: contact}
		}
		cp := func(code string) []searchindex.Token { return []searchindex.Token{{Code: code, Kind: "ContactPoint"}} }
		for _, raw := range []string{`{"system":"phone","value":"1"}`, `{"value":"1"}`} {
			if why := provenFromRaw(ctx(raw), cp("1"), nil); why != "" {
				t.Errorf("%s: ContactPoint token from %s: %s", v.name, raw, why)
			}
		}
		// server trae el mismo valor: solo la fuente puede rechazarlo.
		for name, tc := range map[string]struct{ raw, code string }{
			"another value":                {`{"system":"phone","value":"1"}`, "2"},
			"identifier with local system": {`{"system":"local-mrn","value":"123"}`, "123"},
			"identifier with uri system":   {`{"system":"urn:mrn","value":"123"}`, "123"},
		} {
			c := ctx(tc.raw)
			compareTokens(c, []oldToken{{Param: "x", Value: tc.code}}, cp(tc.code))
			if len(c.d.unexplained) == 0 {
				t.Errorf("%s: %s accepted as %v", v.name, name, c.d.classes)
			}
		}
	}
}

// Una string que solo trae searchindex se explicaba como «elemento que server
// omitió» con cualquier HumanName.text, prefix, suffix o Address.district del
// recurso entero, no de raw: el mismo hueco del hallazgo 7 de la ronda 4, en
// compareStrings (la rama con valores de server). La fuente tiene que ser un
// resultado de raw, y no se reutiliza.
func TestDiffRound5OmittedStringNeedsRawSource(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "name", Type: "string", Expression: "Patient.name"}
	res := []byte(`{"resourceType":"Patient","name":[{"family":"Pérez"}],"contact":[{"name":{"family":"Other","text":"Elsewhere"}}]}`)
	old := []oldString{{Param: "name", Original: "Pérez", Normalized: "pérez"}}
	perez := searchindex.String{Exact: "Pérez", Normalized: "perez"}
	cmp := func(raw string, got ...searchindex.String) *diffCount {
		d := newDiffCount()
		compareStrings(cmpCtx{d: d, where: "x", sp: sp, raw: rawEval{Count: 1, Values: []string{raw}}, res: res}, old, got)
		return d
	}
	if d := cmp(`{"family":"Pérez"}`, perez, searchindex.String{Exact: "Elsewhere", Normalized: "elsewhere"}); len(d.unexplained) == 0 {
		t.Errorf("HumanName.text of another element accepted as %v", d.classes)
	}
	full := searchindex.String{Exact: "Full Name", Normalized: "full name"}
	if d := cmp(`{"family":"Pérez","text":"Full Name"}`, perez, full); len(d.unexplained) != 0 {
		t.Errorf("HumanName.text that raw does have left unexplained: %v", d.unexplained)
	}
	if d := cmp(`{"family":"Pérez","text":"Full Name"}`, perez, full, full); len(d.unexplained) == 0 {
		t.Errorf("one HumanName.text source used twice: %v", d.classes)
	}
	// HumanName.use no es un campo de §3.1.1.4.8, tampoco aquí.
	if d := cmp(`{"use":"official","family":"Pérez"}`, perez, searchindex.String{Exact: "official", Normalized: "official"}); len(d.unexplained) == 0 {
		t.Errorf("HumanName.use accepted as %v", d.classes)
	}
}

// Kind se acota con la estructura de la fuente: Coding, Identifier y
// ContactPoint no tienen text, e Identifier y ContactPoint no tienen display
// (datatypes.html). Un token con Kind Coding o Identifier no sale de un
// CodeableConcept con solo text.
func TestDiffRound5KindFitsOwnFields(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "x", Type: "token"}
	for name, tc := range map[string]struct {
		tok searchindex.Token
		raw string
	}{
		"CodeableConcept.text as Coding":     {searchindex.Token{Text: "T", Kind: "Coding"}, `{"text":"T"}`},
		"CodeableConcept.text as Identifier": {searchindex.Token{Text: "T", Kind: "Identifier"}, `{"text":"T"}`},
		"Coding.display as Identifier":       {searchindex.Token{Display: "D", Kind: "Identifier"}, `{"display":"D"}`},
	} {
		if why := provenFromRaw(cmpCtx{sp: sp, raw: rawEval{Count: 1, Values: []string{tc.raw}}}, []searchindex.Token{tc.tok}, nil); why == "" {
			t.Errorf("%s: accepted", name)
		}
	}
	// Lo legítimo sigue pasando.
	for name, tc := range map[string]struct {
		tok searchindex.Token
		raw string
	}{
		"text-only CodeableConcept": {searchindex.Token{Text: "T", Kind: "CodeableConcept"}, `{"text":"T"}`},
		"display-only Coding":       {searchindex.Token{Display: "D", Kind: "Coding"}, `{"display":"D"}`},
		"Identifier with type.text": {searchindex.Token{System: "s", Code: "1", Text: "MR", Kind: "Identifier"}, `{"system":"s","value":"1","type":{"text":"MR"}}`},
	} {
		if why := provenFromRaw(cmpCtx{sp: sp, raw: rawEval{Count: 1, Values: []string{tc.raw}}}, []searchindex.Token{tc.tok}, nil); why != "" {
			t.Errorf("%s: rejected: %s", name, why)
		}
	}
}

// La clase de fecha de compareStrings tampoco reutiliza una fuente: una fecha
// de raw explica una sola string.
func TestDiffRound5DateStringSourceNotReused(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "x", Type: "string", Expression: "X.value"}
	d := newDiffCount()
	date := searchindex.String{Exact: "2020-01-01", Normalized: "2020-01-01"}
	compareStrings(cmpCtx{d: d, where: "x", sp: sp, raw: rawEval{Count: 1, Dates: []string{"2020-01-01"}, Values: []string{`"2020-01-01"`}}}, nil, []searchindex.String{date, date})
	if len(d.unexplained) == 0 {
		t.Errorf("one date source used twice: %v", d.classes)
	}
}
