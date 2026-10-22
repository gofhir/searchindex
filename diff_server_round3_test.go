package searchindex_test

// Ronda 3 del code review del 001f (Opus y Codex): las sondas que llevaron al
// rediseño con una sola verificación contra raw (plan 001f §6, «Rediseño tras
// la ronda 3»). Cada valor esperado sale de la ADR-002 o de la
// especificación, no de lo que produce el extractor.

import (
	"encoding/json"
	"testing"

	"github.com/gofhir/searchindex"
)

func unexplainedTokens(old []oldToken, got []searchindex.Token, sp searchindex.SearchParameter, raw ...string) *diffCount {
	return diffOf(func(c cmpCtx) { compareTokens(c, old, got) }, sp, raw...)
}

func unexplainedRefs(old []oldRef, got []searchindex.Reference, sp searchindex.SearchParameter, raw ...string) *diffCount {
	return diffOf(func(c cmpCtx) { compareReferences(c, old, got) }, sp, raw...)
}

// Casos legítimos que tienen que quedar explicados: cada valor tiene su propia
// fuente aunque compartan URL o system (Opus 7 y 8; Codex 1).
func TestDiffRound3DistinctSourcesSameKey(t *testing.T) {
	tokSP := searchindex.SearchParameter{Code: "x", Type: "token"}
	refSP := searchindex.SearchParameter{Code: "x", Type: "reference"}
	cases := map[string]*diffCount{
		"system| with distinct displays": unexplainedTokens(nil,
			[]searchindex.Token{{System: "s", Display: "A", Kind: "Coding"}, {System: "s", Display: "B", Kind: "Coding"}},
			tokSP, `{"system":"s","display":"A"}`, `{"system":"s","display":"B"}`),
		"system| beside a coded token": unexplainedTokens([]oldToken{{Param: "x", System: "other", Value: "v"}},
			// Los Coding de un CodeableConcept llevan su Kind (ADR-001).
			[]searchindex.Token{{System: "other", Code: "v", Kind: "CodeableConcept"}, {System: "s", Display: "A", Kind: "CodeableConcept"}, {System: "s", Display: "B", Kind: "CodeableConcept"}},
			tokSP, `{"coding":[{"system":"other","code":"v"},{"system":"s","display":"A"},{"system":"s","display":"B"}]}`),
		"logical references with distinct identifiers": unexplainedRefs(
			[]oldRef{{Param: "x", IdentifierSystem: "s", IdentifierValue: "1"}, {Param: "x", IdentifierSystem: "s", IdentifierValue: "2"}},
			[]searchindex.Reference{
				{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "s", IdentifierValue: "1"},
				{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "s", IdentifierValue: "2"},
			}, refSP, `{"type":"Patient","identifier":{"system":"s","value":"1"}}`, `{"type":"Patient","identifier":{"system":"s","value":"2"}}`),
		"versioned references with distinct identifiers": unexplainedRefs(
			[]oldRef{{URL: "Patient/p/_history/v", TargetType: "_history", TargetID: "v", IdentifierValue: "a"}, {URL: "Patient/p/_history/v", TargetType: "_history", TargetID: "v", IdentifierValue: "b"}},
			[]searchindex.Reference{
				{URL: "Patient/p/_history/v", Type: "Patient", ID: "p", Version: "v", Kind: searchindex.KindRelative, IdentifierValue: "a"},
				{URL: "Patient/p/_history/v", Type: "Patient", ID: "p", Version: "v", Kind: searchindex.KindRelative, IdentifierValue: "b"},
			}, refSP, `{"reference":"Patient/p/_history/v","identifier":{"value":"a"}}`, `{"reference":"Patient/p/_history/v","identifier":{"value":"b"}}`),
	}
	for name, d := range cases {
		if len(d.unexplained) != 0 {
			t.Errorf("%s: legitimate values left unexplained: %v", name, d.unexplained)
		}
	}
}

// Corrupciones que ninguna clase puede aceptar (Opus 1 a 6, Codex 2 y 3).
func TestDiffRound3ClassesCannotSkipRaw(t *testing.T) {
	tokSP := searchindex.SearchParameter{Code: "x", Type: "token"}
	refSP := searchindex.SearchParameter{Code: "x", Type: "reference"}
	canonical := searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org/ValueSet/v", Version: "1"}
	codeable := searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/p", Type: "Patient", ID: "p"}
	cases := map[string]*diffCount{
		"KindResource with invented Type/ID": unexplainedRefs(nil, []searchindex.Reference{{Kind: searchindex.KindResource, Type: "INVENTED", ID: "bogus"}},
			searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "Bundle.entry[0].resource"}, `{"resourceType":"Composition","id":"c1"}`),
		"union token with an invented system": unexplainedTokens(nil, []searchindex.Token{{System: "INVENTED", Code: "c", Kind: "Coding"}},
			searchindex.SearchParameter{Code: "x", Type: "token", Expression: "X.a.where(b) | X.c"}, `{"system":"s","code":"c"}`),
		"equal Type/ID with another Kind and version": unexplainedRefs([]oldRef{{Param: "x", URL: "#p1"}}, []searchindex.Reference{{Kind: searchindex.KindRelative, URL: "#p1", Version: "FAKE"}},
			refSP, `{"reference":"#p1"}`),
		"CodeableReference token invented": unexplainedTokens(nil, []searchindex.Token{{System: "INVENTED", Code: "bogus", Kind: "CodeableReference"}},
			tokSP, `{"concept":{"coding":[{"system":"s","code":"c"}]}}`),
		"resolve() _history with invented Type/ID": unexplainedRefs(nil, []searchindex.Reference{{Kind: searchindex.KindRelative, URL: "Patient/1/_history/2", Type: "INVENTED", ID: "9", Version: "2"}},
			searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "X.subject.where(resolve() is Patient)"}, `{"reference":"Patient/1/_history/2"}`),
		"date token with an invented system": diffOf(func(c cmpCtx) {
			c.raw.Dates = []string{"2020-01-01"}
			compareTokens(c, nil, []searchindex.Token{{System: "INVENTED", Code: "2020-01-01", Kind: "Coding"}})
		}, tokSP, `"2020-01-01"`),
		"two canonicals from one primitive": unexplainedRefs(
			[]oldRef{{Param: "x", URL: "http://x.org/ValueSet/v|1", TargetType: "ValueSet", TargetID: "v|1"}, {Param: "x", URL: "http://x.org/ValueSet/v|1", TargetType: "ValueSet", TargetID: "v|1"}},
			[]searchindex.Reference{canonical, canonical}, refSP, `"http://x.org/ValueSet/v|1"`),
		"two references from one CodeableReference": unexplainedRefs(nil, []searchindex.Reference{codeable, codeable},
			refSP, `{"reference":{"reference":"Patient/p"}}`),
		"Identifier truncated to its first type.coding": unexplainedTokens(
			[]oldToken{{Param: "x", System: "s", Value: "v", TypeSystem: "t", TypeCode: "A"}},
			[]searchindex.Token{{System: "s", Code: "v", Kind: "Identifier", Types: []searchindex.TokenType{{System: "t", Code: "A"}}}},
			tokSP, `{"system":"s","value":"v","type":{"coding":[{"system":"t","code":"A"},{"system":"t","code":"B"}]}}`),
		"Identifier with a type.coding repeated instead of another": unexplainedTokens(nil,
			[]searchindex.Token{{System: "s", Code: "v", Kind: "Identifier", Types: []searchindex.TokenType{{Code: "A"}, {Code: "B"}, {Code: "B"}}}},
			tokSP, `{"system":"s","value":"v","type":{"coding":[{"code":"A"},{"code":"B"},{"code":"C"}]}}`),
		"a third system| from two sources": unexplainedTokens([]oldToken{{System: "z", Value: "v"}},
			[]searchindex.Token{{System: "z", Code: "v", Kind: "Coding"}, {System: "s", Kind: "Coding"}, {System: "s", Kind: "Coding"}, {System: "s", Kind: "Coding"}},
			tokSP, `{"coding":[{"system":"z","code":"v"},{"system":"s"},{"system":"s"}]}`),
		"keyless text merged from two objects": unexplainedTokens([]oldToken{{Param: "x", Text: "a b"}}, []searchindex.Token{{Text: "a b", Kind: "Coding"}},
			tokSP, `{"coding":[{"display":"b"}],"text":"a"}`),
	}
	for name, d := range cases {
		if len(d.unexplained) == 0 {
			t.Errorf("%s: accepted as %v", name, d.classes)
		}
	}
}

// La lectura única de una referencia, según la ADR-002 y references.html
// §2.3.0.1 (Reference.type completa Type solo con un tipo de recurso del
// modelo, nunca en contained ni unknown) y §2.3.0.2 (gramática literal).
func TestDiffRound3ReferenceReading(t *testing.T) {
	isResource := versionNamed(t, "R4").model.IsResource
	read := func(raw string) []searchindex.Reference {
		c := cmpCtx{raw: rawEval{Count: 1, Values: []string{raw}}, isResource: isResource}
		return refCandidates(rawNodes(c)[0])
	}
	for _, tc := range []struct {
		name, raw string
		want      searchindex.Reference
		bad       []searchindex.Reference
	}{
		{"conditional with type", `{"reference":"Patient?identifier=s|v","type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindUnknown, URL: "Patient?identifier=s|v"},
			[]searchindex.Reference{{Kind: searchindex.KindUnknown, URL: "Patient?identifier=s|v", Type: "Patient"}}},
		{"incomplete path with type", `{"reference":"Patient/a/b","type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindUnknown, URL: "Patient/a/b"},
			[]searchindex.Reference{{Kind: searchindex.KindUnknown, URL: "Patient/a/b", Type: "Patient"}}},
		{"urn with a logical model type", `{"reference":"urn:uuid:abc","type":"http://example.org/LogicalModel"}`,
			searchindex.Reference{Kind: searchindex.KindURN, URL: "urn:uuid:abc"},
			[]searchindex.Reference{{Kind: searchindex.KindURN, URL: "urn:uuid:abc", Type: "http://example.org/LogicalModel"}}},
		{"urn with a resource type", `{"reference":"urn:uuid:abc","type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindURN, URL: "urn:uuid:abc", Type: "Patient"},
			[]searchindex.Reference{{Kind: searchindex.KindURN, URL: "urn:uuid:abc"}}},
		{"opaque http with a logical model type", `{"reference":"http://example.org/opaque","type":"http://example.org/LogicalModel"}`,
			searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/opaque"},
			[]searchindex.Reference{{Kind: searchindex.KindUnknown, URL: "http://example.org/opaque"}}},
		{"mailto", `{"reference":"mailto:patient@example.org"}`,
			searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "mailto:patient@example.org"},
			[]searchindex.Reference{{Kind: searchindex.KindUnknown, URL: "mailto:patient@example.org"}}},
		{"non-resource path", `{"reference":"http://x.org/fhir/Network/1"}`,
			searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Network/1"},
			[]searchindex.Reference{{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Network/1", Type: "Network", ID: "1"}}},
		{"absolute literal", `{"reference":"http://x.org/fhir/Patient/1/_history/2"}`,
			searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient/1/_history/2", Type: "Patient", ID: "1", Version: "2"},
			[]searchindex.Reference{{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient/1/_history/2"}}},
		{"contained ignores Reference.type", `{"reference":"#p1","type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindContained, URL: "#p1", ID: "p1"},
			[]searchindex.Reference{{Kind: searchindex.KindContained, URL: "#p1", ID: "p1", Type: "Patient"}}},
		{"logical with a logical model type", `{"type":"http://example.org/LogicalModel","identifier":{"system":"s","value":"1"}}`,
			searchindex.Reference{Kind: searchindex.KindLogical, IdentifierSystem: "s", IdentifierValue: "1"},
			[]searchindex.Reference{{Kind: searchindex.KindLogical, Type: "http://example.org/LogicalModel", IdentifierSystem: "s", IdentifierValue: "1"}}},
		{"canonical keeps its version", `"http://x.org/ValueSet/v|1"`,
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org/ValueSet/v", Version: "1"},
			[]searchindex.Reference{{Kind: searchindex.KindCanonical, URL: "http://x.org/ValueSet/v"}}},
		{"KindResource", `{"resourceType":"Composition","id":"c1"}`,
			searchindex.Reference{Kind: searchindex.KindResource, Type: "Composition", ID: "c1"},
			[]searchindex.Reference{{Kind: searchindex.KindResource, Type: "Composition", ID: "c2"}}},
	} {
		got := read(tc.raw)
		if !containsRef(got, tc.want) {
			t.Errorf("%s: %+v not among %+v", tc.name, tc.want, got)
		}
		for _, b := range tc.bad {
			if containsRef(got, b) {
				t.Errorf("%s: %+v accepted", tc.name, b)
			}
		}
	}
	// Un primitivo literal no pierde su Type/ID (Codex), pero también puede
	// ser un canonical (§3.1.1.4.13).
	b, _ := json.Marshal("Patient/p")
	got := read(string(b))
	if containsRef(got, searchindex.Reference{Kind: searchindex.KindUnknown, URL: "Patient/p"}) {
		t.Errorf("primitive literal read as unknown: %+v", got)
	}
	if !containsRef(got, searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/p", Type: "Patient", ID: "p"}) ||
		!containsRef(got, searchindex.Reference{Kind: searchindex.KindCanonical, URL: "Patient/p"}) {
		t.Errorf("primitive literal readings: %+v", got)
	}
}

func containsRef(rs []searchindex.Reference, r searchindex.Reference) bool {
	for _, x := range rs {
		if x == r {
			return true
		}
	}
	return false
}

// La gramática literal de references.html §2.3.0.2 (Codex).
func TestDiffRound3LiteralGrammar(t *testing.T) {
	for _, s := range []string{"Patient/a-b.c", "http://host/fhir/Patient/p/_history/v"} {
		if !literalRef.MatchString(s) {
			t.Errorf("valid literal rejected: %q", s)
		}
	}
	for _, s := range []string{`Patient/a\b`, "Patient/a+b", "Patient/a,b", "Patient/a/b"} {
		if literalRef.MatchString(s) {
			t.Errorf("invalid literal accepted: %q", s)
		}
	}
}

// El emparejamiento reasigna en cadena y no reutiliza una fuente (Codex).
func TestDiffRound3AugmentingChain(t *testing.T) {
	nodes := []rawNode{{key: "a"}, {key: "b"}, {key: "c"}}
	match := func(n rawNode, v int) bool {
		return v == 0 && (n.key == "a" || n.key == "b") || v == 1 && (n.key == "b" || n.key == "c") || v == 2 && n.key == "a"
	}
	if !consume(nodes, []int{0, 1, 2}, match) {
		t.Error("valid chain rejected")
	}
	if consume(nodes, []int{0, 1, 2, 2}, match) {
		t.Error("source reused")
	}
}

// Lo que la regla única no puede aceptar aunque el campo sea el único que
// cambia: un primitivo da su propio valor, un ContactPoint su value
// (§3.1.1.4.10) y, con resolve(), solo una referencia versionada del recurso
// suple lo que raw no trae (pruebas de las mutaciones del rediseño).
func TestDiffRedesignFieldExactness(t *testing.T) {
	// server trae el mismo valor: lo único que puede rechazarlo es que raw
	// no sea su fuente.
	tok := func(sp searchindex.SearchParameter, old oldToken, got searchindex.Token, raw string) *diffCount {
		return diffOf(func(c cmpCtx) { compareTokens(c, []oldToken{old}, []searchindex.Token{got}) }, sp, raw)
	}
	sp := searchindex.SearchParameter{Code: "x", Type: "token"}
	proven := func(got searchindex.Token, raw string) string {
		return provenFromRaw(cmpCtx{sp: sp, raw: rawEval{Count: 1, Values: []string{raw}}}, []searchindex.Token{got}, nil)
	}
	if why := proven(searchindex.Token{Code: "a", Kind: "code"}, `"a"`); why != "" {
		t.Errorf("primitive token from its own value: %s", why)
	}
	if d := tok(sp, oldToken{Param: "x", Value: "b"}, searchindex.Token{Code: "b", Kind: "code"}, `"a"`); len(d.unexplained) == 0 {
		t.Errorf("primitive token with another code accepted: %v", d.classes)
	}

	ref := searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "X.subject.where(resolve() is Patient)"}
	res := []byte(`{"resourceType":"X","subject":[{"reference":"Patient/1/_history/2"},{"reference":"Patient/3"}]}`)
	refs := func(old []oldRef, got searchindex.Reference) *diffCount {
		d := newDiffCount()
		compareReferences(cmpCtx{d: d, where: "x", sp: ref, res: res}, old, []searchindex.Reference{got})
		return d
	}
	if d := refs(nil, searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/1/_history/2", Type: "Patient", ID: "1", Version: "2"}); len(d.unexplained) != 0 {
		t.Errorf("versioned reference dropped by server's resolve() unexplained: %v", d.unexplained)
	}
	if d := refs([]oldRef{{Param: "x", URL: "Patient/3", TargetType: "Patient", TargetID: "3"}}, searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/3", Type: "Patient", ID: "3"}); len(d.unexplained) == 0 {
		t.Errorf("unversioned reference raw does not have accepted: %v", d.classes)
	}
}
