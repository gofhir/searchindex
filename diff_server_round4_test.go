package searchindex_test

// Pruebas de la ronda 4 del code review del 001f (Codex y Fable). Cada una
// falla si la verificación única acepta un valor sin fuente o rechaza uno
// legítimo.

import (
	"encoding/json"
	"testing"

	"github.com/gofhir/searchindex"
)

// Una fecha no autoriza campos inventados ni fuentes duplicadas.
func TestDiffRound4DateParamBypass(t *testing.T) {
	for _, tc := range []struct {
		name string
		toks []searchindex.Token
	}{
		{"invented fields", []searchindex.Token{{Code: "2020-01-01", System: "INVENTED", Display: "INVENTED", Kind: "Coding"}}},
		{"duplicate source", []searchindex.Token{{Code: "2020-01-01", Kind: "code"}, {Code: "2020-01-01", Kind: "code"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDiffCount()
			c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "x", Type: "token"}, raw: rawEval{Count: 1, Dates: []string{"2020-01-01"}, Values: []string{`"2020-01-01"`}}}
			compareParam(c, nil, oldLine{}, searchindex.Index{Tokens: map[string][]searchindex.Token{"x": tc.toks}})
			if len(d.unexplained) == 0 {
				t.Fatalf("corruption accepted: %v", d.classes)
			}
		})
	}
}

// El rescate debe respetar la ruta y el filtro de tipo de la expresión.
func TestDiffRound4ResolveScope(t *testing.T) {
	for _, tc := range []struct {
		name, res string
		r         searchindex.Reference
	}{
		{"unrelated path", `{"resourceType":"Observation","subject":{"reference":"Patient/p"},"performer":[{"reference":"Patient/other/_history/v"}]}`, searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/other/_history/v", Type: "Patient", ID: "other", Version: "v"}},
		{"wrong target type", `{"resourceType":"Observation","subject":{"reference":"Group/g/_history/v"}}`, searchindex.Reference{Kind: searchindex.KindRelative, URL: "Group/g/_history/v", Type: "Group", ID: "g", Version: "v"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDiffCount()
			c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "patient", Type: "reference", Expression: "Observation.subject.where(resolve() is Patient)"}, res: []byte(tc.res)}
			compareReferences(c, nil, []searchindex.Reference{tc.r})
			if len(d.unexplained) == 0 {
				t.Fatalf("out-of-expression reference accepted: %v", d.classes)
			}
		})
	}
}

// Un resultado raw y su objeto en el recurso son una sola ocurrencia.
func TestDiffRound4ResolveDoubleSource(t *testing.T) {
	raw := `{"reference":"Patient/p/_history/v"}`
	r := searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/p/_history/v", Type: "Patient", ID: "p", Version: "v"}
	d := newDiffCount()
	c := cmpCtx{d: d, sp: searchindex.SearchParameter{Code: "subject", Type: "reference", Expression: "Observation.subject | Observation.subject.where(resolve() is Patient)"}, res: []byte(`{"resourceType":"Observation","subject":` + raw + `}`), raw: rawEval{Count: 1, Values: []string{raw}}}
	compareReferences(c, []oldRef{{URL: r.URL, TargetType: "_history", TargetID: "v"}}, []searchindex.Reference{r, r})
	if len(d.unexplained) == 0 {
		t.Fatalf("one occurrence consumed twice: %v", d.classes)
	}
}

// Kind forma parte del índice y debe corresponder al tipo de la fuente.
func TestDiffRound4TokenKind(t *testing.T) {
	d := unexplainedTokens([]oldToken{{Param: "x", System: "s", Value: "c"}}, []searchindex.Token{{System: "s", Code: "c", Kind: "INVENTED"}}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"system":"s","code":"c"}`)
	if len(d.unexplained) == 0 {
		t.Fatalf("invented Kind accepted: %v", d.classes)
	}
}

// Un Identifier no se convierte en ContactPoint para descartar su system.
func TestDiffRound4ContactPointReading(t *testing.T) {
	d := unexplainedTokens([]oldToken{{Param: "x", System: "urn:mrn", Value: "123"}}, []searchindex.Token{{Code: "123", Kind: "ContactPoint"}}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"system":"urn:mrn","value":"123"}`)
	if len(d.unexplained) == 0 {
		t.Fatalf("Identifier system discarded through Kind: %v", d.classes)
	}
}

// Fable, P1: la clase de fecha de paramClass no pasa por provenFromRaw: un system
// inventado, o un duplicado, se explica como classDate.
func TestDiffRound4DateClassSkipsRaw(t *testing.T) {
	e := newExtractor(t, versionNamed(t, "R4"))
	sp := searchindex.SearchParameter{Code: "x", Type: "token", Expression: "X.value"}
	raw := rawEval{Count: 1, Values: []string{`{"system":"s","code":"2020-01-01"}`}, Dates: []string{"2020-01-01"}}
	for name, toks := range map[string][]searchindex.Token{
		"invented system": {{System: "INVENTED", Code: "2020-01-01", Kind: "Coding"}},
		"duplicated":      {{System: "s", Code: "2020-01-01", Kind: "Coding"}, {System: "s", Code: "2020-01-01", Kind: "Coding"}},
		"invented text":   {{System: "s", Code: "2020-01-01", Text: "INVENTED", Kind: "Coding"}},
	} {
		d := newDiffCount()
		compareParam(cmpCtx{d: d, where: "x", sp: sp, raw: raw}, e, oldLine{}, searchindex.Index{Tokens: map[string][]searchindex.Token{"x": toks}})
		if len(d.unexplained) == 0 {
			t.Errorf("%s: accepted as %v", name, d.classes)
		}
	}
}

// Fable, P2: con resolve(), cualquier Reference versionada del recurso es fuente,
// esté en el elemento que esté (otro elemento, un contained, una extensión).
func TestDiffRound4ResolveSourcesAnyElement(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "subject", Type: "reference", Expression: "X.subject.where(resolve() is Patient)"}
	res := []byte(`{"resourceType":"X",
		"subject":[{"reference":"Patient/1"}],
		"performer":[{"reference":"Practitioner/9/_history/1"}],
		"contained":[{"resourceType":"Y","id":"c","link":{"reference":"Patient/7/_history/3"}}]}`)
	raw := rawEval{Count: 1, Values: []string{`{"reference":"Patient/1"}`}}
	old := []oldRef{{Param: "subject", URL: "Patient/1", TargetType: "Patient", TargetID: "1"}}
	ok := searchindex.Reference{Kind: searchindex.KindRelative, URL: "Patient/1", Type: "Patient", ID: "1"}
	for name, extra := range map[string]searchindex.Reference{
		"from another element":      {Kind: searchindex.KindRelative, URL: "Practitioner/9/_history/1", Type: "Practitioner", ID: "9", Version: "1"},
		"from a contained resource": {Kind: searchindex.KindRelative, URL: "Patient/7/_history/3", Type: "Patient", ID: "7", Version: "3"},
	} {
		d := newDiffCount()
		compareReferences(cmpCtx{d: d, where: "x", sp: sp, raw: raw, res: res}, old, []searchindex.Reference{ok, extra})
		if len(d.unexplained) == 0 {
			t.Errorf("%s: accepted as %v", name, d.classes)
		}
	}
}

// Fable, P3: Kind no se verifica en los tokens.
func TestDiffRound4TokenKindUnchecked(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "x", Type: "token"}
	for name, tc := range map[string]struct {
		tok searchindex.Token
		raw string
	}{
		"primitive as Coding":    {searchindex.Token{Code: "a", Kind: "Coding"}, `"a"`},
		"Coding as Identifier":   {searchindex.Token{System: "s", Code: "c", Kind: "Identifier"}, `{"system":"s","code":"c"}`},
		"Coding as ContactPoint": {searchindex.Token{Code: "c", Kind: "ContactPoint"}, `{"code":"x","value":"c"}`},
	} {
		if why := provenFromRaw(cmpCtx{sp: sp, raw: rawEval{Count: 1, Values: []string{tc.raw}}}, []searchindex.Token{tc.tok}, nil); why == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Fable, P4: la lectura sigue la ADR-002 y la especificación en los casos que la
// ronda 4 encontró divergentes. Los valores esperados salen de la ADR, no
// del parser de searchindex.
func TestDiffRound4ReadingFollowsADR(t *testing.T) {
	isResource := versionNamed(t, "R4").model.IsResource
	for _, tc := range []struct {
		text string
		want searchindex.Reference
	}{
		// bundle.html §3.3.1.4.2: solo urn:uuid y urn:oid son urn.
		{"urn:isbn:0451450523", searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "urn:isbn:0451450523"}},
		// ADR-002: una condicional es unknown.
		{"http://x.org/fhir/Patient?identifier=1", searchindex.Reference{Kind: searchindex.KindUnknown, URL: "http://x.org/fhir/Patient?identifier=1"}},
		// ADR-002: http(s) con Type/id al final, con cualquier base.
		{"http://example.org/fhir_r4/Patient/1", searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/fhir_r4/Patient/1", Type: "Patient", ID: "1"}},
		{"http://example.org/~fhir/Patient/1", searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://example.org/~fhir/Patient/1", Type: "Patient", ID: "1"}},
		// §2.3.0.8 y la gramática de id: «#a b» no es un contenido.
		{"#a b", searchindex.Reference{Kind: searchindex.KindUnknown, URL: "#a b"}},
		// §2.3.0.8: «#» es el contenedor.
		{"#", searchindex.Reference{Kind: searchindex.KindContained, URL: "#"}},
	} {
		b, _ := json.Marshal(map[string]string{"reference": tc.text})
		node := rawNodes(cmpCtx{raw: rawEval{Count: 1, Values: []string{string(b)}}, isResource: isResource})[0]
		if got := refCandidates(node); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%q: read as %+v, want %+v", tc.text, got, tc.want)
		}
	}
}

// Fable, P6: el token vacío de server se explica con un Coding sin clave a cualquier
// profundidad, aunque no sea fuente (Identifier.type.coding).
func TestDiffRound4EmptyServerTokenFromNonSource(t *testing.T) {
	d := diffOf(func(c cmpCtx) {
		compareTokens(c, []oldToken{{Param: "x"}, {Param: "x", System: "s", Value: "1"}}, []searchindex.Token{{System: "s", Code: "1", Kind: "Identifier"}})
	}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"system":"s","value":"1","type":{"coding":[{"display":"MR"}]}}`)
	if len(d.unexplained) == 0 {
		t.Errorf("accepted as %v", d.classes)
	}
}

// Fable, sospecha confirmada: una string sale de un resultado primitivo o de
// los campos de HumanName y Address que lista search.html §3.1.1.4.8, no de
// cualquier campo de raw, y con la normalización del oráculo.
func TestDiffRound4StringSources(t *testing.T) {
	e := newExtractor(t, versionNamed(t, "R4"))
	sp := searchindex.SearchParameter{Code: "x", Type: "string", Expression: "Patient.name.where(use='official')"}
	raw := rawEval{Count: 1, Values: []string{`{"use":"official","family":"Pérez","given":["Ana"]}`}}
	class := func(ss ...searchindex.String) string {
		c := cmpCtx{d: newDiffCount(), sp: sp, raw: raw}
		return paramClass(c, e, oldLine{}, searchindex.Index{Strings: map[string][]searchindex.String{"x": ss}})
	}
	if got := class(searchindex.String{Exact: "Pérez", Normalized: "perez"}, searchindex.String{Exact: "Ana", Normalized: "ana"}); got == "" {
		t.Error("strings from HumanName.family and given left unexplained")
	}
	for name, s := range map[string]searchindex.String{
		"HumanName.use":  {Exact: "official", Normalized: "official"},
		"not normalized": {Exact: "Pérez", Normalized: "Pérez"},
		"invented":       {Exact: "Gómez", Normalized: "gomez"},
	} {
		if got := class(s); got != "" {
			t.Errorf("%s: accepted as %q", name, got)
		}
	}
	if got := class(searchindex.String{Exact: "Ana", Normalized: "ana"}, searchindex.String{Exact: "Ana", Normalized: "ana"}); got != "" {
		t.Errorf("one source used twice: accepted as %q", got)
	}
}
