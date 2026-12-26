package searchindex_test

// Casos a mano de las reglas de source_rules_test.go: la lectura de cada
// fuente según la especificación (§3.1.1.4.8 a §3.1.1.4.13) y la gramática de
// referencias (ADR-002). Las reglas son el oráculo de TestSourceCompleteness,
// así que cada una se prueba aquí campo a campo: un valor que difiere en un
// solo campo de la lectura no puede salir de la fuente. Heredan los casos que
// el clasificador del diferencial contra server probaba sobre las mismas
// reglas (plan 004 §8.2).

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
)

// ruleNodes: las fuentes de un resultado, con el tipo del modelo.
func ruleNodes(t *testing.T, typ string, result string) []rawNode {
	t.Helper()
	nodes := rawNodes([]string{result}, versions[0].model.IsResource)
	for i := range nodes {
		nodes[i].typ = typ
		nodes[i].canonical = isCanonicalType(versions[0].model, typ)
	}
	return nodes
}

// El Reference que da cada texto, y los que no puede dar. rtype es
// Reference.type. Los esperados salen de la ADR-002 y de references.html
// §2.3.0.1, §2.3.0.2 y §2.3.0.8, no del parser de searchindex.
func TestSpecReferenceReading(t *testing.T) {
	ref := func(kind searchindex.ReferenceKind, url string) searchindex.Reference {
		return searchindex.Reference{Kind: kind, URL: url}
	}
	for _, tc := range []struct {
		name, result string
		want         searchindex.Reference
		bad          []searchindex.Reference
	}{
		{"conditional with type", `{"reference":"Patient?identifier=s|v","type":"Patient"}`,
			ref(searchindex.KindUnknown, "Patient?identifier=s|v"),
			[]searchindex.Reference{{Kind: searchindex.KindUnknown, URL: "Patient?identifier=s|v", Type: "Patient"}, ref(searchindex.KindAbsolute, "Patient?identifier=s|v")}},
		{"incomplete path with type", `{"reference":"Patient/a/b","type":"Patient"}`,
			ref(searchindex.KindUnknown, "Patient/a/b"),
			[]searchindex.Reference{{Kind: searchindex.KindUnknown, URL: "Patient/a/b", Type: "Patient"}}},
		{"urn with a logical model type", `{"reference":"urn:uuid:abc","type":"http://example.org/LogicalModel"}`,
			ref(searchindex.KindURN, "urn:uuid:abc"),
			[]searchindex.Reference{{Kind: searchindex.KindURN, URL: "urn:uuid:abc", Type: "http://example.org/LogicalModel"}}},
		{"urn with a resource type", `{"reference":"urn:uuid:abc","type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindURN, URL: "urn:uuid:abc", Type: "Patient"},
			[]searchindex.Reference{ref(searchindex.KindURN, "urn:uuid:abc")}},
		{"urn other than uuid and oid is an absolute URI (bundle.html 3.3.1.4.2)", `{"reference":"urn:isbn:0451450523"}`,
			ref(searchindex.KindAbsolute, "urn:isbn:0451450523"),
			[]searchindex.Reference{ref(searchindex.KindURN, "urn:isbn:0451450523")}},
		{"opaque http with a logical model type", `{"reference":"http://example.org/opaque","type":"http://example.org/LogicalModel"}`,
			ref(searchindex.KindAbsolute, "http://example.org/opaque"),
			[]searchindex.Reference{ref(searchindex.KindUnknown, "http://example.org/opaque")}},
		{"mailto", `{"reference":"mailto:patient@example.org"}`,
			ref(searchindex.KindAbsolute, "mailto:patient@example.org"),
			[]searchindex.Reference{ref(searchindex.KindUnknown, "mailto:patient@example.org")}},
		{"non-resource path", `{"reference":"http://x.org/fhir/Network/1"}`,
			ref(searchindex.KindAbsolute, "http://x.org/fhir/Network/1"),
			[]searchindex.Reference{{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Network/1", Type: "Network", ID: "1"}}},
		{"absolute literal", `{"reference":"http://x.org/fhir/Patient/1/_history/2"}`,
			searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient/1/_history/2", Type: "Patient", ID: "1", Version: "2"},
			[]searchindex.Reference{ref(searchindex.KindAbsolute, "http://x.org/fhir/Patient/1/_history/2"),
				{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient/1/_history/2", Type: "Patient", ID: "1"},
				{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient/1/_history/2", Type: "Patient", ID: "10", Version: "2"},
				{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient/1/_history/2", Type: "Group", ID: "1", Version: "2"},
				{Kind: searchindex.KindRelative, URL: "http://x.org/fhir/Patient/1/_history/2", Type: "Patient", ID: "1", Version: "2"}}},
		{"relative literal with a version", `{"reference":"Patient/1/_history/2"}`,
			searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/1/_history/2", Type: "Patient", ID: "1", Version: "2"},
			[]searchindex.Reference{{Kind: searchindex.KindRelative, URL: "Patient/1/_history/2", Type: "Patient", ID: "1"},
				{Kind: searchindex.KindRelative, URL: "Patient/1/_history/2", Type: "Patient", ID: "1", Version: "3"}}},
		{"an id is read whole", `{"reference":"Patient/10"}`,
			searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/10", Type: "Patient", ID: "10"},
			[]searchindex.Reference{{Kind: searchindex.KindRelative, URL: "Patient/10", Type: "Patient", ID: "1"}}},
		{"contained ignores Reference.type", `{"reference":"#p1","type":"Patient"}`,
			searchindex.Reference{Kind: searchindex.KindContained, URL: "#p1", ID: "p1"},
			[]searchindex.Reference{{Kind: searchindex.KindContained, URL: "#p1", ID: "p1", Type: "Patient"}}},
		{"a contained id out of the id grammar is unknown (2.3.0.8)", `{"reference":"#a b"}`,
			ref(searchindex.KindUnknown, "#a b"),
			[]searchindex.Reference{{Kind: searchindex.KindContained, URL: "#a b", ID: "a b"}}},
		{"# is the container", `{"reference":"#"}`,
			ref(searchindex.KindContained, "#"),
			[]searchindex.Reference{ref(searchindex.KindUnknown, "#")}},
		{"conditional URL", `{"reference":"http://x.org/fhir/Patient?identifier=1"}`,
			ref(searchindex.KindUnknown, "http://x.org/fhir/Patient?identifier=1"),
			[]searchindex.Reference{{Kind: searchindex.KindAbsolute, URL: "http://x.org/fhir/Patient?identifier=1", Type: "Patient"}}},
		{"base with any path", `{"reference":"http://example.org/fhir_r4/Patient/1"}`,
			searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/fhir_r4/Patient/1", Type: "Patient", ID: "1"},
			[]searchindex.Reference{ref(searchindex.KindAbsolute, "http://example.org/fhir_r4/Patient/1")}},
		{"logical with a logical model type", `{"type":"http://example.org/LogicalModel","identifier":{"system":"s","value":"1"}}`,
			searchindex.Reference{Kind: searchindex.KindLogical, IdentifierSystem: "s", IdentifierValue: "1"},
			[]searchindex.Reference{{Kind: searchindex.KindLogical, Type: "http://example.org/LogicalModel", IdentifierSystem: "s", IdentifierValue: "1"}}},
		{"logical with a resource type", `{"type":"Patient","identifier":{"system":"s","value":"1"}}`,
			searchindex.Reference{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "s", IdentifierValue: "1"},
			[]searchindex.Reference{{Kind: searchindex.KindLogical, IdentifierSystem: "s", IdentifierValue: "1"},
				{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "s2", IdentifierValue: "1"},
				{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "s", IdentifierValue: "2"}}},
		{"a literal with its identifier", `{"reference":"Patient/1","identifier":{"system":"s","value":"1"}}`,
			searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/1", Type: "Patient", ID: "1", IdentifierSystem: "s", IdentifierValue: "1"},
			[]searchindex.Reference{{Kind: searchindex.KindRelative, URL: "Patient/1", Type: "Patient", ID: "1"}}},
		{"an element of type Resource", `{"resourceType":"Composition","id":"c1"}`,
			searchindex.Reference{Kind: searchindex.KindResource, Type: "Composition", ID: "c1"},
			[]searchindex.Reference{{Kind: searchindex.KindResource, Type: "Composition", ID: "c2"}, {Kind: searchindex.KindResource, Type: "Patient", ID: "c1"}}},
	} {
		nodes := ruleNodes(t, "", tc.result)
		if len(nodes) == 0 {
			t.Fatalf("%s: no source", tc.name)
		}
		n := nodes[0]
		if !refMatches(n, tc.want) {
			t.Errorf("%s: %+v is not a reading of the source (%+v)", tc.name, tc.want, refCandidates(n))
		}
		for _, b := range tc.bad {
			if refMatches(n, b) {
				t.Errorf("%s: %+v accepted", tc.name, b)
			}
		}
	}
}

// La gramática literal de references.html §2.3.0.2.
func TestSpecLiteralGrammar(t *testing.T) {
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
	// Un nombre que no es un tipo de recurso del modelo no es una literal.
	isResource := versions[0].model.IsResource
	if r := readReference("Network/1", "", isResource); r.Type != "" || r.Kind != searchindex.KindUnknown {
		t.Errorf("Network/1 read as %+v", r)
	}
}

// El token que puede salir de una fuente: cada campo tiene que ser el de la
// fuente (§3.1.1.4.10). Un token que difiere en un solo campo no sale de ella.
func TestSpecTokenReading(t *testing.T) {
	tt := func(system, code string) searchindex.TokenType {
		return searchindex.TokenType{System: system, Code: code}
	}
	identifier := `{"system":"s","value":"v","type":{"text":"T","coding":[{"system":"ts","code":"tc"}]}}`
	for _, tc := range []struct {
		name, typ, result string
		pick              func(rawNode) bool
		want              *searchindex.Token // nil: la fuente no da un token propio
		bad               []searchindex.Token
	}{
		{"a code", "code", `"a"`, nil,
			&searchindex.Token{Code: "a", Kind: "code"},
			[]searchindex.Token{{Code: "b", Kind: "code"}, {Code: "a", Display: "d", Kind: "code"}, {Code: "a", System: "s", Kind: "code"}, {Code: "a", Kind: "Coding"}, {Code: "a", Kind: "string"}}},
		{"a Coding", "Coding", `{"system":"s","code":"c","display":"d"}`, nil,
			&searchindex.Token{System: "s", Code: "c", Display: "d", Kind: "Coding"},
			[]searchindex.Token{{System: "s", Code: "c", Kind: "Coding"}, {System: "s", Code: "c", Display: "d", Text: "t", Kind: "Coding"}, {System: "s2", Code: "c", Display: "d", Kind: "Coding"},
				{System: "s", Code: "c2", Display: "d", Kind: "Coding"}, {System: "s", Code: "c", Display: "d", Types: []searchindex.TokenType{tt("a", "b")}, Kind: "Coding"},
				{System: "s", Code: "c", Display: "d", Kind: "Identifier"}, {System: "s", Code: "c", Display: "d", Kind: "CodeableConcept"}}},
		{"an Identifier with its type", "Identifier", identifier, nil,
			&searchindex.Token{System: "s", Code: "v", Text: "T", Types: []searchindex.TokenType{tt("ts", "tc")}, Kind: "Identifier"},
			[]searchindex.Token{{System: "s", Code: "v", Types: []searchindex.TokenType{tt("ts", "tc")}, Kind: "Identifier"},
				{System: "s", Code: "v", Text: "T", Kind: "Identifier"},
				{System: "s", Code: "v", Text: "T", Types: []searchindex.TokenType{tt("ts", "other")}, Kind: "Identifier"},
				{System: "s", Code: "v", Text: "T", Types: []searchindex.TokenType{tt("ts", "tc"), tt("ts", "tc")}, Kind: "Identifier"},
				{System: "v", Code: "s", Text: "T", Types: []searchindex.TokenType{tt("ts", "tc")}, Kind: "Identifier"},
				{System: "s", Code: "v", Text: "T", Types: []searchindex.TokenType{tt("ts", "tc")}, Kind: "Coding"}}},
		{"an Identifier with two type codings", "Identifier", `{"system":"s","value":"v","type":{"coding":[{"system":"a","code":"1"},{"system":"a","code":"1"},{"system":"b","code":"2"}]}}`, nil,
			&searchindex.Token{System: "s", Code: "v", Types: []searchindex.TokenType{tt("b", "2"), tt("a", "1"), tt("a", "1")}, Kind: "Identifier"},
			[]searchindex.Token{{System: "s", Code: "v", Types: []searchindex.TokenType{tt("a", "1"), tt("b", "2")}, Kind: "Identifier"},
				{System: "s", Code: "v", Types: []searchindex.TokenType{tt("a", "1"), tt("b", "2"), tt("b", "2")}, Kind: "Identifier"}}},
		{"a CodeableConcept with only text", "CodeableConcept", `{"text":"t"}`, nil,
			&searchindex.Token{Text: "t", Kind: "CodeableConcept"},
			[]searchindex.Token{{Text: "x", Kind: "CodeableConcept"}, {Kind: "CodeableConcept"}, {Display: "t", Kind: "CodeableConcept"}}},
		{"a CodeableConcept with a Coding does not give its own token for the text", "CodeableConcept", `{"text":"t","coding":[{"system":"s","code":"c"}]}`,
			func(n rawNode) bool { return n.key == "" },
			nil,
			[]searchindex.Token{{Text: "t", Kind: "CodeableConcept"}, {Kind: "CodeableConcept"}}},
		{"a CodeableConcept with no text and no Coding that gives a key gives no token", "CodeableConcept", `{"coding":[{"version":"1"}]}`,
			func(n rawNode) bool { return n.key == "" },
			nil,
			[]searchindex.Token{{Kind: "CodeableConcept"}}},
		{"a CodeableConcept whose Coding has only a display", "CodeableConcept", `{"text":"t","coding":[{"display":"d"}]}`,
			func(n rawNode) bool { return n.key == "" },
			nil,
			[]searchindex.Token{{Text: "t", Kind: "CodeableConcept"}}},
		{"the Coding of a CodeableConcept carries its text", "CodeableConcept", `{"text":"t","coding":[{"system":"s","code":"c"}]}`,
			func(n rawNode) bool { return n.key == "coding" },
			&searchindex.Token{System: "s", Code: "c", Text: "t", Kind: "CodeableConcept"},
			[]searchindex.Token{{System: "s", Code: "c", Kind: "CodeableConcept"}, {System: "s", Code: "c", Text: "x", Kind: "CodeableConcept"}, {System: "s", Code: "c", Text: "t", Kind: "Coding"}}},
		{"a ContactPoint is only its value", "ContactPoint", `{"system":"phone","value":"123"}`, nil,
			&searchindex.Token{Code: "123", Kind: "ContactPoint"},
			[]searchindex.Token{{Code: "999", Kind: "ContactPoint"}, {System: "phone", Code: "123", Kind: "ContactPoint"}, {Code: "123", Kind: "Identifier"}, {Kind: "ContactPoint"}}},
	} {
		nodes := ruleNodes(t, tc.typ, tc.result)
		var n rawNode
		found := false
		for _, c := range nodes {
			if tc.pick == nil || tc.pick(c) {
				n, found = c, true
				break
			}
		}
		if !found {
			t.Fatalf("%s: no source", tc.name)
		}
		if tc.want == nil {
			if tokenRequired(n) {
				t.Errorf("%s: a token is required from the source", tc.name)
			}
		} else if !tokenMatches(n, *tc.want) {
			t.Errorf("%s: %+v is not a reading of the source", tc.name, *tc.want)
		}
		for _, b := range tc.bad {
			if tokenMatches(n, b) {
				t.Errorf("%s: %+v accepted", tc.name, b)
			}
		}
	}
}

// Las fuentes de un resultado: el objeto, los Coding de un CodeableConcept y
// el concept y el reference de un CodeableReference, y nada más adentro
// (§3.1.1.4.10 y §3.1.1.4.12). Los textos de un string: solo los campos de
// HumanName y Address (§3.1.1.4.8).
func TestSpecSources(t *testing.T) {
	isResource := versions[0].model.IsResource
	keys := func(nodes []rawNode) []string {
		var out []string
		for _, n := range nodes {
			out = append(out, n.key+"/"+n.pkey)
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		name, result string
		want         []string
	}{
		{"an Identifier: its type and the coding of its type are not sources", `{"system":"s","value":"v","type":{"coding":[{"system":"ts","code":"tc"}]}}`, []string{"/"}},
		{"a CodeableConcept and its codings", `{"coding":[{"code":"a"},{"code":"b"}]}`, []string{"/", "coding/", "coding/"}},
		{"a CodeableReference", `{"concept":{"coding":[{"code":"a"}]},"reference":{"reference":"Patient/1"}}`, []string{"/", "coding/concept", "concept/", "reference/"}},
	} {
		if got := keys(rawNodes([]string{tc.result}, isResource)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: sources %q, want %q", tc.name, got, tc.want)
		}
	}
	// Qué fuentes dan un token propio: el Coding de un CodeableConcept sí, y
	// el CodeableConcept no si algún Coding da su clave (§3.1.1.4.10).
	cc := rawNodes([]string{`{"text":"t","coding":[{"system":"s","code":"c"}]}`}, isResource)
	for _, n := range cc {
		if want := n.key == "coding"; tokenRequired(n) != want {
			t.Errorf("source %q of a CodeableConcept: token required %v, want %v", n.key, tokenRequired(n), want)
		}
	}
	texts := func(result string) []string {
		var out []string
		for _, n := range stringNodes([]string{result}) {
			out = append(out, *n.prim)
		}
		slices.Sort(out)
		return out
	}
	if got, want := texts(`{"use":"official","family":"F","given":["G","H"],"period":{"start":"2020"},"text":"T"}`), []string{"F", "G", "H", "T"}; !slices.Equal(got, want) {
		t.Errorf("HumanName strings %q, want %q", got, want)
	}
	if got, want := texts(`{"use":"home","type":"postal","line":["L"],"city":"C","district":"D","state":"S","postalCode":"P","country":"K"}`), []string{"C", "D", "K", "L", "P", "S"}; !slices.Equal(got, want) {
		t.Errorf("Address strings %q, want %q", got, want)
	}
	b, _ := json.Marshal("plain")
	if got := texts(string(b)); !slices.Equal(got, []string{"plain"}) {
		t.Errorf("a string result %q", got)
	}
}

// La lectura de un primitivo depende de su tipo: canonical separa |version
// (R4 §3.1.1.4.12, «canonical»); uri y los demás, la gramática literal
// (ADR-002). El oráculo no acepta la lectura del otro tipo, aunque el texto
// de la una parezca el de la otra.
func TestSpecReferenceTypeReading(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, typ, text string
				good, bad       searchindex.Reference
			}{
				{"canonical read as a literal", "canonical", "http://example.org/ValueSet/v|1",
					searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://example.org/ValueSet/v", Version: "1"},
					searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/ValueSet/v|1"}},
				{"canonical keeps its version", "canonical", "http://example.org/ValueSet/v|1",
					searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://example.org/ValueSet/v", Version: "1"},
					searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://example.org/ValueSet/v"}},
				{"uri read as a canonical", "uri", "http://example.org/Patient/p",
					searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/Patient/p", Type: "Patient", ID: "p"},
					searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://example.org/Patient/p"}},
				{"uri with a bar is not split", "uri", "http://example.org/x|1",
					searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/x|1"},
					searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://example.org/x", Version: "1"}},
			} {
				mk := func(r searchindex.Reference) srcCase {
					return srcCase{sp: searchindex.SearchParameter{Code: "ref", Type: "reference"}, model: v.model,
						results: []srcResult{{typ: tc.typ, text: tc.text, json: jsonText(tc.text)}},
						index:   searchindex.Index{References: map[string][]searchindex.Reference{"ref": {r}}}}
				}
				if p := completenessProblems(mk(tc.good)); len(p) != 0 {
					t.Errorf("%s: the reading of its type is rejected: %v", tc.name, p)
				}
				if p := completenessProblems(mk(tc.bad)); len(p) == 0 {
					t.Errorf("%s: the oracle accepts %+v", tc.name, tc.bad)
				}
			}
		})
	}
}

// Un identifier sin system ni value no da una clave para :identifier
// (R4 §3.1.1.4.12): no hay referencia que exigir.
func TestSpecReferenceWithoutKey(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			sp := searchindex.SearchParameter{URL: "urn:spec:ref", Code: "ref", Type: "reference", Expression: "Patient.generalPractitioner"}
			c := probeCase(t, v, sp, `{"resourceType":"Patient","generalPractitioner":[{"identifier":{"type":{"text":"Medical record number"}}}]}`)
			if len(c.index.References["ref"]) != 0 {
				t.Fatal("invalid witness: a reference was indexed")
			}
			if p := completenessProblems(c); len(p) != 0 {
				t.Errorf("a valid empty index is rejected: %v", p)
			}
		})
	}
}

// La tabla de auditoría del plan 004 §8.12: por cada tipo de dato y cada
// combinación de campos presentes o ausentes, las filas que exige la
// especificación (R4 search.html §3.1.1.4.10 y §3.1.1.4.12, y references.html
// §2.3), escritas a mano. Cada fila pasa con el índice correcto, falla con una
// fila de menos y falla con una de más o repetida, en R4, R4B y R5.
type specRow struct {
	name   string
	typ    string // el tipo del resultado, como lo da el modelo
	result string // el resultado, en JSON
	tokens []searchindex.Token
	refs   []searchindex.Reference
}

func tok(kind, system, code, display, text string) searchindex.Token {
	return searchindex.Token{System: system, Code: code, Display: display, Text: text, Kind: kind}
}

func lit(kind searchindex.ReferenceKind, typ, id, version, url string) searchindex.Reference {
	return searchindex.Reference{Kind: kind, Type: typ, ID: id, Version: version, URL: url}
}

// El resultado se pasa como lo da la expresión: un primitivo es JSON escalar.
func specCase(v version, paramType string, r specRow, tokens []searchindex.Token, refs []searchindex.Reference) srcCase {
	idx := searchindex.Index{}
	if len(tokens) > 0 {
		idx.Tokens = map[string][]searchindex.Token{"p": tokens}
	}
	if len(refs) > 0 {
		idx.References = map[string][]searchindex.Reference{"p": refs}
	}
	return srcCase{sp: searchindex.SearchParameter{Code: "p", Type: paramType}, model: v.model,
		results: []srcResult{{typ: r.typ, text: r.result, json: r.result}}, index: idx}
}

func runSpecRows(t *testing.T, paramType string, rows []specRow) {
	t.Helper()
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			for _, r := range rows {
				check := func(what string, wantProblems bool, tokens []searchindex.Token, refs []searchindex.Reference) {
					t.Helper()
					p := completenessProblems(specCase(v, paramType, r, tokens, refs))
					if wantProblems && len(p) == 0 {
						t.Errorf("%s: %s accepted", r.name, what)
					}
					if !wantProblems && len(p) != 0 {
						t.Errorf("%s: %s rejected: %v", r.name, what, p)
					}
				}
				toks, refs := r.tokens, r.refs
				if paramType == "reference" {
					toks = nil
				} else {
					refs = nil
				}
				n := len(toks) + len(refs)
				check("the rows the specification gives", false, toks, refs)
				// Una fila de menos, cada una por turno.
				for i := 0; i < n; i++ {
					if paramType == "reference" {
						check(fmt.Sprintf("row %d missing", i), true, nil, slices.Delete(slices.Clone(refs), i, i+1))
					} else {
						check(fmt.Sprintf("row %d missing", i), true, slices.Delete(slices.Clone(toks), i, i+1), nil)
					}
				}
				// Una fila inventada, y la primera repetida.
				if paramType == "reference" {
					check("an invented row", true, nil, append(slices.Clone(refs), lit(searchindex.KindRelative, "Patient", "zzz", "", "Patient/zzz")))
					if n > 0 {
						check("a repeated row", true, nil, append(slices.Clone(refs), refs[0]))
					}
				} else {
					check("an invented row", true, append(slices.Clone(toks), tok(fhirTypeName(r.typ), "", "zzz", "", "")), nil)
					if n > 0 {
						check("a repeated row", true, append(slices.Clone(toks), toks[0]), nil)
					}
				}
			}
		})
	}
}

// Token, R4 search.html §3.1.1.4.10. La tabla de tipos: Coding y
// CodeableConcept dan system y code, Identifier da system y value,
// ContactPoint da solo value, y code, boolean, string y uri dan su valor.
// :text busca en CodeableConcept.text, Coding.display e Identifier.type.text;
// :of-type, en Identifier.type.coding. Un elemento sin ninguno de esos campos
// no da token. Un CodeableConcept da una fila por Coding que da algo, con su
// texto; sin un Coding que dé algo, una fila solo con el texto.
func TestSpecTokenTable(t *testing.T) { runSpecRows(t, "token", specTokenRows()) }

func specTokenRows() []specRow {
	ty := func(s, c string) searchindex.TokenType { return searchindex.TokenType{System: s, Code: c} }
	idTok := func(system, code, text string, types ...searchindex.TokenType) searchindex.Token {
		return searchindex.Token{System: system, Code: code, Text: text, Types: types, Kind: "Identifier"}
	}
	return []specRow{
		// Primitivos: una fila con el valor, sin system.
		{name: "code", typ: "code", result: `"a"`, tokens: []searchindex.Token{tok("code", "", "a", "", "")}},
		{name: "boolean true", typ: "boolean", result: `true`, tokens: []searchindex.Token{tok("boolean", "", "true", "", "")}},
		{name: "boolean false", typ: "boolean", result: `false`, tokens: []searchindex.Token{tok("boolean", "", "false", "", "")}},
		{name: "string", typ: "string", result: `"Abc"`, tokens: []searchindex.Token{tok("string", "", "Abc", "", "")}},
		{name: "uri", typ: "uri", result: `"http://x.org/a"`, tokens: []searchindex.Token{tok("uri", "", "http://x.org/a", "", "")}},
		// Coding: system|code, y display para :text.
		{name: "Coding with system, code and display", typ: "Coding", result: `{"system":"s","code":"c","display":"d"}`, tokens: []searchindex.Token{tok("Coding", "s", "c", "d", "")}},
		{name: "Coding with system and code", typ: "Coding", result: `{"system":"s","code":"c"}`, tokens: []searchindex.Token{tok("Coding", "s", "c", "", "")}},
		{name: "Coding with only system", typ: "Coding", result: `{"system":"s"}`, tokens: []searchindex.Token{tok("Coding", "s", "", "", "")}},
		{name: "Coding with only code", typ: "Coding", result: `{"code":"c"}`, tokens: []searchindex.Token{tok("Coding", "", "c", "", "")}},
		{name: "Coding with only display", typ: "Coding", result: `{"display":"d"}`, tokens: []searchindex.Token{tok("Coding", "", "", "d", "")}},
		{name: "Coding with only version", typ: "Coding", result: `{"version":"1"}`},
		{name: "Coding with only userSelected", typ: "Coding", result: `{"userSelected":true}`},
		// CodeableConcept: una fila por Coding que da algo, con el texto.
		{name: "CodeableConcept with text and two codings", typ: "CodeableConcept", result: `{"text":"t","coding":[{"system":"s","code":"a"},{"system":"s","code":"b","display":"d"}]}`,
			tokens: []searchindex.Token{tok("CodeableConcept", "s", "a", "", "t"), tok("CodeableConcept", "s", "b", "d", "t")}},
		{name: "CodeableConcept with only text", typ: "CodeableConcept", result: `{"text":"t"}`, tokens: []searchindex.Token{tok("CodeableConcept", "", "", "", "t")}},
		{name: "CodeableConcept with a Coding and no text", typ: "CodeableConcept", result: `{"coding":[{"system":"s","code":"c"}]}`, tokens: []searchindex.Token{tok("CodeableConcept", "s", "c", "", "")}},
		{name: "CodeableConcept with text and a Coding of only display", typ: "CodeableConcept", result: `{"text":"t","coding":[{"display":"d"}]}`, tokens: []searchindex.Token{tok("CodeableConcept", "", "", "d", "t")}},
		{name: "R11-2: CodeableConcept with text and a Coding of only version", typ: "CodeableConcept", result: `{"text":"Married","coding":[{"version":"1"}]}`, tokens: []searchindex.Token{tok("CodeableConcept", "", "", "", "Married")}},
		{name: "CodeableConcept with text, a keyed Coding and a Coding of only version", typ: "CodeableConcept", result: `{"text":"t","coding":[{"system":"s","code":"c"},{"version":"1"}]}`, tokens: []searchindex.Token{tok("CodeableConcept", "s", "c", "", "t")}},
		{name: "CodeableConcept with only a Coding of only version", typ: "CodeableConcept", result: `{"coding":[{"version":"1"}]}`},
		{name: "CodeableConcept with two equal codings", typ: "CodeableConcept", result: `{"coding":[{"system":"s","code":"c"},{"system":"s","code":"c"}]}`, tokens: []searchindex.Token{tok("CodeableConcept", "s", "c", "", ""), tok("CodeableConcept", "s", "c", "", "")}},
		// Identifier: system|value, type.text para :text y type.coding para :of-type.
		{name: "Identifier with system and value", typ: "Identifier", result: `{"system":"s","value":"v"}`, tokens: []searchindex.Token{idTok("s", "v", "")}},
		{name: "Identifier with only value", typ: "Identifier", result: `{"value":"v"}`, tokens: []searchindex.Token{idTok("", "v", "")}},
		{name: "Identifier with only system", typ: "Identifier", result: `{"system":"s"}`, tokens: []searchindex.Token{idTok("s", "", "")}},
		{name: "Identifier with only type.text", typ: "Identifier", result: `{"type":{"text":"T"}}`, tokens: []searchindex.Token{idTok("", "", "T")}},
		{name: "Identifier with only type.coding", typ: "Identifier", result: `{"type":{"coding":[{"system":"ts","code":"tc"}]}}`},
		{name: "Identifier with value and type.coding", typ: "Identifier", result: `{"value":"v","type":{"coding":[{"system":"ts","code":"tc"}]}}`, tokens: []searchindex.Token{idTok("", "v", "", ty("ts", "tc"))}},
		{name: "Identifier with value and a type.coding of only display", typ: "Identifier", result: `{"value":"v","type":{"coding":[{"display":"d"}]}}`, tokens: []searchindex.Token{idTok("", "v", "")}},
		{name: "Identifier with everything", typ: "Identifier", result: `{"system":"s","value":"v","type":{"text":"T","coding":[{"system":"ts","code":"a"},{"system":"ts","code":"b"}]}}`, tokens: []searchindex.Token{idTok("s", "v", "T", ty("ts", "a"), ty("ts", "b"))}},
		{name: "Identifier with only use", typ: "Identifier", result: `{"use":"official"}`},
		{name: "Identifier with only period", typ: "Identifier", result: `{"period":{"start":"2020"}}`},
		// ContactPoint: solo value, sin system.
		{name: "ContactPoint with system and value", typ: "ContactPoint", result: `{"system":"phone","value":"123"}`, tokens: []searchindex.Token{tok("ContactPoint", "", "123", "", "")}},
		{name: "ContactPoint with only value", typ: "ContactPoint", result: `{"value":"123"}`, tokens: []searchindex.Token{tok("ContactPoint", "", "123", "", "")}},
		{name: "R11-1: ContactPoint with only system", typ: "ContactPoint", result: `{"system":"phone"}`},
		{name: "ContactPoint with system, use and rank", typ: "ContactPoint", result: `{"system":"phone","use":"home","rank":1}`},
		// CodeableReference (R4B y R5): el concept da tokens, el reference no.
		{name: "CodeableReference with a concept and a reference", typ: "CodeableReference", result: `{"concept":{"coding":[{"system":"s","code":"c"}]},"reference":{"reference":"Patient/1","display":"P"}}`, tokens: []searchindex.Token{tok("CodeableReference", "s", "c", "", "")}},
		{name: "CodeableReference with a concept of only text", typ: "CodeableReference", result: `{"concept":{"text":"t"}}`, tokens: []searchindex.Token{tok("CodeableReference", "", "", "", "t")}},
		{name: "CodeableReference with only a reference", typ: "CodeableReference", result: `{"reference":{"reference":"Patient/1","display":"P"}}`},
	}
}

// Reference, R4 search.html §3.1.1.4.12 y references.html §2.3: una fila por
// Reference con reference o con identifier que tenga system o value (:identifier
// busca por ellos); canonical y uri, una fila por valor; un elemento de tipo
// Resource, una fila. Un Reference sin ninguno no da fila.
func TestSpecReferenceTable(t *testing.T) { runSpecRows(t, "reference", specReferenceRows()) }

func specReferenceRows() []specRow {
	rel := func(typ, id, version, url string) searchindex.Reference {
		return lit(searchindex.KindRelative, typ, id, version, url)
	}
	withIdent := func(r searchindex.Reference, system, value string) searchindex.Reference {
		r.IdentifierSystem, r.IdentifierValue = system, value
		return r
	}
	return []specRow{
		{name: "relative", typ: "Reference", result: `{"reference":"Patient/1"}`, refs: []searchindex.Reference{rel("Patient", "1", "", "Patient/1")}},
		{name: "relative with version", typ: "Reference", result: `{"reference":"Patient/1/_history/2"}`, refs: []searchindex.Reference{rel("Patient", "1", "2", "Patient/1/_history/2")}},
		{name: "absolute", typ: "Reference", result: `{"reference":"http://x.org/fhir/Patient/1"}`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "Patient", "1", "", "http://x.org/fhir/Patient/1")}},
		{name: "absolute with version", typ: "Reference", result: `{"reference":"http://x.org/fhir/Patient/1/_history/2"}`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "Patient", "1", "2", "http://x.org/fhir/Patient/1/_history/2")}},
		{name: "absolute with an empty base segment", typ: "Reference", result: `{"reference":"http://x.org/fhir//Patient/1/_history/2"}`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "Patient", "1", "2", "http://x.org/fhir//Patient/1/_history/2")}},
		{name: "absolute opaque", typ: "Reference", result: `{"reference":"http://x.org/opaque"}`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "", "", "", "http://x.org/opaque")}},
		{name: "urn:uuid", typ: "Reference", result: `{"reference":"urn:uuid:abc"}`, refs: []searchindex.Reference{lit(searchindex.KindURN, "", "", "", "urn:uuid:abc")}},
		{name: "urn:oid", typ: "Reference", result: `{"reference":"urn:oid:1.2.3"}`, refs: []searchindex.Reference{lit(searchindex.KindURN, "", "", "", "urn:oid:1.2.3")}},
		{name: "urn:uuid with Reference.type", typ: "Reference", result: `{"reference":"urn:uuid:abc","type":"Patient"}`, refs: []searchindex.Reference{lit(searchindex.KindURN, "Patient", "", "", "urn:uuid:abc")}},
		{name: "other urn is an absolute URI", typ: "Reference", result: `{"reference":"urn:isbn:1"}`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "", "", "", "urn:isbn:1")}},
		{name: "contained", typ: "Reference", result: `{"reference":"#p1"}`, refs: []searchindex.Reference{lit(searchindex.KindContained, "", "p1", "", "#p1")}},
		{name: "contained ignores Reference.type", typ: "Reference", result: `{"reference":"#p1","type":"Patient"}`, refs: []searchindex.Reference{lit(searchindex.KindContained, "", "p1", "", "#p1")}},
		{name: "the container", typ: "Reference", result: `{"reference":"#"}`, refs: []searchindex.Reference{lit(searchindex.KindContained, "", "", "", "#")}},
		{name: "conditional", typ: "Reference", result: `{"reference":"Patient?identifier=s|v"}`, refs: []searchindex.Reference{lit(searchindex.KindUnknown, "", "", "", "Patient?identifier=s|v")}},
		{name: "relative with Reference.type", typ: "Reference", result: `{"reference":"Patient/1","type":"Group"}`, refs: []searchindex.Reference{rel("Patient", "1", "", "Patient/1")}},
		{name: "opaque with Reference.type", typ: "Reference", result: `{"reference":"http://x.org/opaque","type":"Patient"}`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "Patient", "", "", "http://x.org/opaque")}},
		{name: "unknown ignores Reference.type", typ: "Reference", result: `{"reference":"a b","type":"Patient"}`, refs: []searchindex.Reference{lit(searchindex.KindUnknown, "", "", "", "a b")}},
		// :identifier busca por system y value.
		{name: "identifier with system and value", typ: "Reference", result: `{"identifier":{"system":"s","value":"v"}}`, refs: []searchindex.Reference{{Kind: searchindex.KindLogical, IdentifierSystem: "s", IdentifierValue: "v"}}},
		{name: "identifier with only system", typ: "Reference", result: `{"identifier":{"system":"s"}}`, refs: []searchindex.Reference{{Kind: searchindex.KindLogical, IdentifierSystem: "s"}}},
		{name: "identifier with only value", typ: "Reference", result: `{"identifier":{"value":"v"}}`, refs: []searchindex.Reference{{Kind: searchindex.KindLogical, IdentifierValue: "v"}}},
		{name: "identifier with type", typ: "Reference", result: `{"type":"Patient","identifier":{"value":"v"}}`, refs: []searchindex.Reference{{Kind: searchindex.KindLogical, Type: "Patient", IdentifierValue: "v"}}},
		{name: "identifier with only type.text", typ: "Reference", result: `{"identifier":{"type":{"text":"MRN"}}}`},
		{name: "identifier with only use", typ: "Reference", result: `{"identifier":{"use":"official"}}`},
		{name: "reference and identifier", typ: "Reference", result: `{"reference":"Patient/1","identifier":{"system":"s","value":"v"}}`, refs: []searchindex.Reference{withIdent(rel("Patient", "1", "", "Patient/1"), "s", "v")}},
		{name: "reference and an identifier without a key", typ: "Reference", result: `{"reference":"Patient/1","identifier":{"type":{"text":"MRN"}}}`, refs: []searchindex.Reference{rel("Patient", "1", "", "Patient/1")}},
		// Solo display: una entrada de texto, sin id ni URL, para :text de R5
		// sobre reference (§3.2.1.5.5.13, TU; plan 010, D2).
		{name: "only display", typ: "Reference", result: `{"display":"Someone"}`, refs: []searchindex.Reference{{Kind: searchindex.KindDisplay, Display: "Someone"}}},
		{name: "only type", typ: "Reference", result: `{"type":"Patient"}`},
		// canonical y uri: un primitivo.
		{name: "canonical with version", typ: "canonical", result: `"http://x.org/ValueSet/v|1.0"`, refs: []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: "http://x.org/ValueSet/v", Version: "1.0"}}},
		{name: "canonical without version", typ: "canonical", result: `"http://x.org/ValueSet/v"`, refs: []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: "http://x.org/ValueSet/v"}}},
		{name: "uri literal", typ: "uri", result: `"http://x.org/fhir/Patient/1"`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "Patient", "1", "", "http://x.org/fhir/Patient/1")}},
		{name: "uri urn", typ: "uri", result: `"urn:uuid:abc"`, refs: []searchindex.Reference{lit(searchindex.KindURN, "", "", "", "urn:uuid:abc")}},
		{name: "uri with a bar is not split", typ: "uri", result: `"http://x.org/a|1"`, refs: []searchindex.Reference{lit(searchindex.KindAbsolute, "", "", "", "http://x.org/a|1")}},
		// Un elemento de tipo Resource.
		{name: "Resource with id", typ: "Composition", result: `{"resourceType":"Composition","id":"c1"}`, refs: []searchindex.Reference{lit(searchindex.KindResource, "Composition", "c1", "", "")}},
		{name: "Resource without id", typ: "Composition", result: `{"resourceType":"Composition"}`, refs: []searchindex.Reference{lit(searchindex.KindResource, "Composition", "", "", "")}},
		// CodeableReference (R4B y R5): el reference da fila, el concept no.
		{name: "CodeableReference with a concept and a reference", typ: "CodeableReference", result: `{"concept":{"text":"t"},"reference":{"reference":"Patient/1"}}`, refs: []searchindex.Reference{rel("Patient", "1", "", "Patient/1")}},
		{name: "CodeableReference with only a concept", typ: "CodeableReference", result: `{"concept":{"coding":[{"system":"s","code":"c"}]}}`},
	}
}

// Un recurso contenido en otro recurso (R5 references.html §2.1.3.0.12: la forma
// `Organization/o1#gp1`, que debe incluir al contenedor). Plan 012, D3: en R5 se
// lee con el contenedor en Type e ID, el hijo en Fragment y la URL entera; la forma
// absoluta del mismo texto se guarda tal cual y el servidor decide al consultar si
// la base es suya. R4 y R4B (§2.3.0.8: «never resolved outside the container
// resource») no la conocen: unknown, sin tipo ni id, con la advertencia «not a
// valid literal reference». Antes de la 012 era unknown en las tres versiones
// (plan 004 §8.13, R12-2).
func TestSpecContainedInAnotherResourceIsUnknown(t *testing.T) {
	// Con Reference.type (§2.3.0.1) el hijo tiene tipo: en R5 va a TargetType y el
	// Type sigue siendo el del contenedor; en R4 y R4B la referencia es unknown y
	// no se completa.
	for _, refType := range []string{"", "Group"} {
		for _, url := range []string{"Organization/o1#gp1", "http://example.org/fhir/Organization/o1#gp1"} {
			for _, v := range versions {
				t.Run(v.name+" "+url+" "+refType, func(t *testing.T) {
					sp := searchindex.SearchParameter{URL: "urn:test:contained", Code: "ref", Type: "reference", Expression: "Patient.generalPractitioner"}
					typed := ""
					if refType != "" {
						typed = `,"type":"` + refType + `"`
					}
					c := probeCase(t, v, sp, `{"resourceType":"Patient","generalPractitioner":[{"reference":"`+url+`"`+typed+`}]}`)
					want := []searchindex.Reference{{Kind: searchindex.KindUnknown, URL: url}}
					if v.name == "R5" {
						kind := searchindex.KindRelative
						if strings.Contains(url, "://") {
							kind = searchindex.KindAbsolute
						}
						want = []searchindex.Reference{{Kind: kind, Type: "Organization", ID: "o1", URL: url, Fragment: "gp1", TargetType: refType}}
					}
					if got := c.index.References["ref"]; !reflect.DeepEqual(got, want) {
						t.Fatalf("got %+v, want %+v", got, want)
					}
					if v.name == "R5" {
						if len(c.warnings) != 0 {
							t.Errorf("warnings: %+v", c.warnings)
						}
					} else if len(c.warnings) != 1 || !strings.Contains(c.warnings[0].Reason, "not a valid literal reference") {
						t.Errorf("warnings: %+v", c.warnings)
					}
					if p := completenessProblems(c); len(p) != 0 {
						t.Errorf("oracle rejects the documented reading: %v", p)
					}
				})
			}
		}
	}
}

// El reference de un CodeableReference no da token: solo su concept (R4B y R5,
// §3.1.1.4.10). Un token con el display de ese Reference no sale de ninguna
// fuente, aunque un objeto con display pudiera dar uno.
func TestSpecCodeableReferencePartGivesNoToken(t *testing.T) {
	r := specRow{typ: "CodeableReference", result: `{"concept":{"coding":[{"system":"s","code":"c"}]},"reference":{"reference":"Patient/1","display":"P"}}`}
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			good := []searchindex.Token{tok("CodeableReference", "s", "c", "", "")}
			if p := completenessProblems(specCase(v, "token", r, good, nil)); len(p) != 0 {
				t.Fatalf("the rows the specification gives are rejected: %v", p)
			}
			bad := append(slices.Clone(good), tok("CodeableReference", "", "", "P", ""))
			if p := completenessProblems(specCase(v, "token", r, bad, nil)); len(p) == 0 {
				t.Error("a token from the display of the reference part accepted")
			}
		})
	}
}
