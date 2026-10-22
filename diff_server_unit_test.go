package searchindex_test

// Tests del plan 001f (§4) sobre la prueba diferencial misma, sin volcado de
// server: corren en make check. Cada clase tiene un caso positivo y uno
// negativo; los negativos de corrupción son las sondas de Codex de la ronda
// adversarial, que con las clases anteriores pasaban.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
)

func versionNamed(t *testing.T, name string) version {
	t.Helper()
	for _, v := range versions {
		if v.name == name {
			return v
		}
	}
	t.Fatalf("no version %s", name)
	return version{}
}

// diffOf: las clases y las diferencias sin explicar de una comparación.
func diffOf(f func(c cmpCtx), sp searchindex.SearchParameter, raw ...string) *diffCount {
	d := newDiffCount()
	f(cmpCtx{d: d, where: "x", sp: sp, raw: rawEval{Count: len(raw), Values: raw}, isType: knownType(versions[0].model)})
	return d
}

// D1: el volcado se lee sin colapsar ni saltar nada, y el inventario
// detecta lo que falta, sobra, cambia de tipo o falló en server.
func TestDiffDumpIdentity(t *testing.T) {
	for _, bad := range []string{
		`{"name":"a","resourceType":"Patient"}` + "\n" + `{"name":"a","resourceType":"Patient"}`,
		`{"name":"a"}`,
		`{"resourceType":"Patient"}`,
	} {
		if _, err := readDump(strings.NewReader(bad)); err == nil {
			t.Errorf("readDump accepts %s", bad)
		}
	}
	inputs := []example{{name: "a", resourceType: "Patient"}, {name: "b", resourceType: "Patient"}, {name: "c", resourceType: "Observation"}, {name: "e", resourceType: "Patient"}}
	dump := map[string]oldLine{
		"a": {Name: "a", ResourceType: "Patient"},
		"b": {Name: "b", ResourceType: "Patient", Error: "boom"},
		"c": {Name: "c", ResourceType: "Patient"},
		"d": {Name: "d", ResourceType: "Patient"},
	}
	got := inventoryProblems(inputs, dump)
	for _, want := range []string{"b: server failed", "c: resourceType Patient in the dump", "d: in the server dump but not", "e: missing from the server dump"} {
		found := false
		for _, p := range got {
			found = found || strings.HasPrefix(p, want)
		}
		if !found {
			t.Errorf("inventory does not report %q: %v", want, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("inventory reports %d problems, want 4: %v", len(got), got)
	}
	if p := inventoryProblems(inputs[:1], map[string]oldLine{"a": {Name: "a", ResourceType: "Patient"}}); len(p) != 0 {
		t.Errorf("a complete dump has problems: %v", p)
	}
}

// D2: un volcado de otra entrada, de otro serverdump o incompleto no pasa.
func TestDiffManifest(t *testing.T) {
	ok := dumpManifest{InputSHA256: "in", Read: 3, Written: 3, DumperSHA256: "dumper"}
	if p := manifestProblems(ok, "in", 3, "dumper"); len(p) != 0 {
		t.Errorf("a matching manifest has problems: %v", p)
	}
	for name, m := range map[string]dumpManifest{
		"other input":  {InputSHA256: "old", Read: 3, Written: 3, DumperSHA256: "dumper"},
		"short read":   {InputSHA256: "in", Read: 2, Written: 2, DumperSHA256: "dumper"},
		"short write":  {InputSHA256: "in", Read: 3, Written: 2, DumperSHA256: "dumper"},
		"other dumper": {InputSHA256: "in", Read: 3, Written: 3, DumperSHA256: "old"},
	} {
		if p := manifestProblems(m, "in", 3, "dumper"); len(p) == 0 {
			t.Errorf("%s: the manifest passes", name)
		}
	}
}

// D3: los tokens sin system ni code. R4 search.html §3.1.1.4.10: :text busca
// en «CodeableConcept.text, Coding.display, or Identifier.type.text».
func TestDiffKeylessTokenClasses(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "x", Type: "token"}
	tokens := func(old []oldToken, got ...searchindex.Token) func(cmpCtx) {
		return func(c cmpCtx) { compareTokens(c, old, got) }
	}
	for _, tc := range []struct {
		name, class string // class vacía: tiene que quedar sin explicar
		f           func(cmpCtx)
		raw         []string
	}{
		{"display-only Coding", classDisplayOnly, tokens(nil, searchindex.Token{Display: "X", Kind: "Coding"}), []string{`{"display":"X"}`}},
		{"Coding with a code is not display-only", "", tokens(nil, searchindex.Token{Display: "X", Kind: "Coding"}), []string{`{"code":"c","display":"X"}`}},
		{"Identifier with only type.text", classIdentifierText, tokens(nil, searchindex.Token{Text: "MR", Kind: "Identifier"}), []string{`{"type":{"text":"MR"}}`}},
		{"Identifier with a value is not text-only", "", tokens(nil, searchindex.Token{Text: "MR", Kind: "Identifier"}), []string{`{"value":"1","type":{"text":"MR"}}`}},
		{"text-only CodeableConcept", classTextOnlyCC, tokens(nil, searchindex.Token{Text: "T", Kind: "CodeableConcept"}), []string{`{"text":"T"}`}},
		{"invented text (Codex)", "", tokens(nil, searchindex.Token{Text: "INVENTED", Kind: "CodeableConcept"}), nil},
		{"empty server token from a keyless Coding", classEmptyServerToken, tokens([]oldToken{{Param: "x"}}), []string{`{"coding":[{"version":"1"}]}`}},
		{"empty server token with a system in raw", "", tokens([]oldToken{{Param: "x"}}), []string{`{"coding":[{"system":"s"}]}`}},
	} {
		d := diffOf(tc.f, sp, tc.raw...)
		switch {
		case tc.class == "" && len(d.unexplained) == 0:
			t.Errorf("%s: explained as %v", tc.name, d.classes)
		case tc.class != "" && d.classes[tc.class] != 1:
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
		}
	}
}

// D4: F, la unión de AuditEvent.authorization con un Coding solo con version
// y un text. server da dos tokens «|» (Text "" y Text T), searchindex uno
// (Text T): es C más una igualdad, no una diferencia de Text.
func TestDiffKeylessPairing(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "purpose", Type: "token"}
	d := diffOf(func(c cmpCtx) {
		compareTokens(c, []oldToken{{Param: "purpose"}, {Param: "purpose", Text: "T"}}, []searchindex.Token{{Text: "T", Kind: "CodeableConcept"}})
	}, sp, `{"coding":[{"version":"1"}],"text":"T"}`)
	if len(d.unexplained) != 0 || d.classes[classEmptyServerToken] != 1 || len(d.classes) != 1 {
		t.Errorf("classes %v, unexplained %v", d.classes, d.unexplained)
	}
}

// D3: las referencias. references.html §2.3.0.1 (Reference.type) y el bug
// de server con CodeableReference (extractReference espera un texto).
func TestDiffReferenceClasses(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "x", Type: "reference"}
	refs := func(old []oldRef, got ...searchindex.Reference) func(cmpCtx) {
		return func(c cmpCtx) { compareReferences(c, old, got) }
	}
	urn := "urn:uuid:10f3e4fc-0000-4000-8000-000000000001"
	serverEmpty := []oldRef{{Param: "x", URL: urn}}
	codeable := searchindex.Reference{Kind: searchindex.KindRelative, Type: "ObservationDefinition", ID: "1", URL: "ObservationDefinition/1"}
	for _, tc := range []struct {
		name string
		ok   bool
		f    func(cmpCtx)
		raw  []string
	}{
		{"urn with Reference.type", true, refs(serverEmpty, searchindex.Reference{Kind: searchindex.KindURN, Type: "Location", URL: urn}), []string{`{"reference":"` + urn + `","type":"Location"}`}},
		{"urn with another Type than Reference.type", false, refs(serverEmpty, searchindex.Reference{Kind: searchindex.KindURN, Type: "Location", URL: urn}), []string{`{"reference":"` + urn + `","type":"Patient"}`}},
		{"urn without Type, Kind relative", false, refs(serverEmpty, searchindex.Reference{Kind: searchindex.KindRelative, URL: urn}), []string{`{"reference":"` + urn + `"}`}},
		{"CodeableReference lost by server", true, refs(nil, codeable), []string{`{"reference":{"reference":"ObservationDefinition/1"}}`}},
		{"CodeableReference with another id", false, refs(nil, codeable), []string{`{"reference":{"reference":"ObservationDefinition/2"}}`}},
	} {
		d := diffOf(tc.f, sp, tc.raw...)
		if tc.ok != (len(d.unexplained) == 0) {
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
		}
	}
}

// D3: los valores que solo trae searchindex y que una clase atribuye a una
// pérdida de server tienen que salir de raw campo por campo (hallazgo 1 de
// Codex: con las clases anteriores, estos tres pasaban).
func TestDiffClassesRejectCorruption(t *testing.T) {
	v := versionNamed(t, "R4")
	e := newExtractor(t, v)
	sp := searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "X.value"}
	c := cmpCtx{d: newDiffCount(), sp: sp, raw: rawEval{Count: 1, Values: []string{`{"reference":"Patient/1","type":"Patient"}`}}}
	good := searchindex.Index{References: map[string][]searchindex.Reference{"x": {{URL: "Patient/1", Type: "Patient", ID: "1", Kind: searchindex.KindRelative}}}}
	if paramClass(c, e, oldLine{}, good) == "" {
		t.Error("the reference that raw does have is not explained")
	}
	corrupt := searchindex.Index{References: map[string][]searchindex.Reference{"x": {{URL: "Patient/1", Type: "WRONG", ID: "CORRUPT", Kind: searchindex.KindURN}}}}
	if class := paramClass(c, e, oldLine{}, corrupt); class != "" {
		t.Errorf("a corrupt reference is explained as %q", class)
	}
	c.sp = searchindex.SearchParameter{Code: "x", Type: "token", Expression: "X.value"}
	c.raw = rawEval{Count: 1, Values: []string{`{"system":"A","code":"B"}`}}
	for name, toks := range map[string][]searchindex.Token{
		"swapped":    {{System: "B", Code: "A", Kind: "Coding"}},
		"duplicated": {{System: "A", Code: "B", Kind: "Coding"}, {System: "A", Code: "B", Kind: "Coding"}},
	} {
		if class := paramClass(c, e, oldLine{}, searchindex.Index{Tokens: map[string][]searchindex.Token{"x": toks}}); class != "" {
			t.Errorf("%s tokens are explained as %q", name, class)
		}
	}
	if paramClass(c, e, oldLine{}, searchindex.Index{Tokens: map[string][]searchindex.Token{"x": {{System: "A", Code: "B", Kind: "Coding"}}}}) == "" {
		t.Error("the token that raw does have is not explained")
	}
}

// Un error de fhirpath en server no es una igualdad (hallazgo 5 de Codex).
func TestDiffRawErrorIsNotEqual(t *testing.T) {
	e := newExtractor(t, versionNamed(t, "R4"))
	d := newDiffCount()
	compareParam(cmpCtx{d: d, where: "x", sp: searchindex.SearchParameter{Code: "x", Type: "uri"}, raw: rawEval{Error: "evaluation failed"}}, e, oldLine{}, searchindex.Index{})
	if len(d.unexplained) != 1 {
		t.Errorf("a server evaluation error with empty outputs: classes %v, unexplained %v", d.classes, d.unexplained)
	}
}

// D3, E (plan 001f §2.7): un token sobre Quantity, que §3.1.1.4.10 no
// define. searchindex lo reporta en Unsupported; la clase exige esa entrada
// y que cada token de server salga de raw.
func TestDiffUnsupportedQuantityToken(t *testing.T) {
	v := versionNamed(t, "R5")
	e := newExtractor(t, v)
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	var sp searchindex.SearchParameter
	for _, p := range defs.SearchParameters("MedicinalProductDefinition") {
		if p.Code == "characteristic" {
			sp = p
		}
	}
	if sp.URL == "" {
		t.Fatal("R5 MedicinalProductDefinition has no characteristic parameter")
	}
	q := `{"value":1,"system":"http://unitsofmeasure.org","code":"mg"}`
	res := []byte(`{"resourceType":"MedicinalProductDefinition","characteristic":[{"type":{"text":"t"},"valueQuantity":` + q + `}]}`)
	if _, err := e.Extract("MedicinalProductDefinition", res, nil); err != nil {
		t.Fatal(err)
	}
	c := cmpCtx{d: newDiffCount(), sp: sp, raw: rawEval{Count: 1, Values: []string{q}}, res: res}
	server := func(code string) oldLine {
		return oldLine{Tokens: []oldToken{{Param: sp.Code, System: "http://unitsofmeasure.org", Value: code}}}
	}
	if paramClass(c, e, server("mg"), searchindex.Index{}) == "" {
		t.Error("the Quantity token server indexes is not explained")
	}
	if class := paramClass(c, e, server("g"), searchindex.Index{}); class != "" {
		t.Errorf("a server token that raw does not have is explained as %q", class)
	}
	// El valor de raw no es el de un elemento …Quantity del recurso: no es
	// el tipo que Unsupported reporta.
	c.res = []byte(`{"resourceType":"MedicinalProductDefinition","characteristic":[{"type":{"text":"t"},"valueCodeableConcept":` + q + `}]}`)
	if class := paramClass(c, e, server("mg"), searchindex.Index{}); class != "" {
		t.Errorf("a value of another type is explained as %q", class)
	}
}

// D1 y D2 sobre archivos: lo que lee TestDiffAgainstServerExtractor. Un
// volcado al que le falta un recurso, o cuyo manifiesto es de otra entrada o
// falta, no pasa.
func TestDiffSourceProblems(t *testing.T) {
	dir := t.TempDir()
	inputs := []example{{name: "a", resourceType: "Patient"}, {name: "b", resourceType: "Patient"}}
	write := func(name, dump, manifest string) string {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(dump), 0o644); err != nil {
			t.Fatal(err)
		}
		if manifest != "" {
			if err := os.WriteFile(f+".manifest.json", []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return f
	}
	both := `{"name":"a","resourceType":"Patient"}` + "\n" + `{"name":"b","resourceType":"Patient"}` + "\n"
	ok := `{"inputSHA256":"in","read":2,"written":2,"dumperSHA256":"d"}`
	if _, p := sourceProblems(write("ok", both, ok), "in", inputs, "d"); len(p) != 0 {
		t.Errorf("a complete dump has problems: %v", p)
	}
	for name, f := range map[string]string{
		"missing resource": write("missing", `{"name":"a","resourceType":"Patient"}`+"\n", ok),
		"other input":      write("other", both, `{"inputSHA256":"old","read":2,"written":2,"dumperSHA256":"d"}`),
		"no manifest":      write("nomanifest", both, ""),
		"duplicate":        write("dup", both+`{"name":"a","resourceType":"Patient"}`+"\n", ok),
	} {
		if _, p := sourceProblems(f, "in", inputs, "d"); len(p) == 0 {
			t.Errorf("%s: no problems", name)
		}
	}
}

// El dorado de clases (plan 001f §3.3): una cifra distinta no pasa.
func TestDiffGolden(t *testing.T) {
	f := filepath.Join(t.TempDir(), "classes.json")
	got := diffGolden{"R4": {"generated": {"a class": 2}}}
	if err := diffGoldenProblem(f, got, true); err != nil {
		t.Fatal(err)
	}
	if err := diffGoldenProblem(f, got, false); err != nil {
		t.Errorf("the same counts: %v", err)
	}
	if err := diffGoldenProblem(f, diffGolden{"R4": {"generated": {"a class": 3}}}, false); err == nil {
		t.Error("other counts pass")
	}
}

// Ronda 1 del code review (Codex): corrupciones que las clases todavía
// aceptaban. Cada una tiene que quedar sin explicar.
func TestDiffClassesRejectCrossedFields(t *testing.T) {
	e := newExtractor(t, versionNamed(t, "R4"))
	tok := func(raw string, toks ...searchindex.Token) string {
		c := cmpCtx{d: newDiffCount(), sp: searchindex.SearchParameter{Code: "x", Type: "token", Expression: "X.value"}, raw: rawEval{Count: 1, Values: []string{raw}}}
		return paramClass(c, e, oldLine{}, searchindex.Index{Tokens: map[string][]searchindex.Token{"x": toks}})
	}
	ref := func(raw string, r searchindex.Reference) string {
		c := cmpCtx{d: newDiffCount(), sp: searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "X.value"}, raw: rawEval{Count: 1, Values: []string{raw}}}
		return paramClass(c, e, oldLine{}, searchindex.Index{References: map[string][]searchindex.Reference{"x": {r}}})
	}
	twoCodings := `{"coding":[{"system":"A","code":"B","display":"X"},{"system":"C","code":"D","display":"Y"}],"text":"T"}`
	for name, class := range map[string]string{
		"Text of another object": tok(twoCodings, searchindex.Token{System: "A", Code: "B", Text: "Y", Kind: "Coding"}),
		"text-only token twice":  tok(`{"text":"T"}`, searchindex.Token{Text: "T", Kind: "CodeableConcept"}, searchindex.Token{Text: "T", Kind: "CodeableConcept"}),
		"primitive token twice":  tok(`"a"`, searchindex.Token{Code: "a", Kind: "code"}, searchindex.Token{Code: "a", Kind: "code"}),
		"ID that is a prefix":    ref(`{"reference":"Patient/123"}`, searchindex.Reference{URL: "Patient/123", Type: "Patient", ID: "1", Kind: searchindex.KindRelative}),
		"relative with Kind urn": ref(`{"reference":"Patient/1"}`, searchindex.Reference{URL: "Patient/1", Type: "Patient", ID: "1", Kind: searchindex.KindURN}),
		"another version":        ref(`{"reference":"Patient/1/_history/2"}`, searchindex.Reference{URL: "Patient/1/_history/2", Type: "Patient", ID: "1", Version: "3", Kind: searchindex.KindRelative}),
	} {
		if class != "" {
			t.Errorf("%s: explained as %q", name, class)
		}
	}
	if tok(`"a"`, searchindex.Token{Code: "a", Kind: "code"}) == "" {
		t.Error("the primitive that raw does have is not explained")
	}
	// addCodeableConcept: cada token de Coding lleva el text del concepto.
	if tok(twoCodings, searchindex.Token{System: "A", Code: "B", Display: "X", Text: "T", Kind: "CodeableConcept"}) == "" {
		t.Error("the Coding that raw does have is not explained")
	}
	if ref(`{"reference":"Patient/1/_history/2"}`, searchindex.Reference{URL: "Patient/1/_history/2", Type: "Patient", ID: "1", Version: "2", Kind: searchindex.KindRelative}) == "" {
		t.Error("the versioned reference that raw does have is not explained")
	}
	if ref(`{"reference":"http://x.org/fhir/Patient/1"}`, searchindex.Reference{URL: "http://x.org/fhir/Patient/1", Type: "Patient", ID: "1", Kind: searchindex.KindAbsolute}) == "" {
		t.Error("the absolute reference that raw does have is not explained")
	}
}

// El texto de un Identifier (§3.1.1.4.10: Identifier.type.text) que server
// no indexa tiene que ser el type.text del mismo Identifier en raw.
func TestDiffIdentifierTextFromRaw(t *testing.T) {
	sp := searchindex.SearchParameter{Code: "x", Type: "token"}
	cmp := func(raw string, text string) *diffCount {
		return diffOf(func(c cmpCtx) {
			compareTokens(c, []oldToken{{Param: "x", System: "s", Value: "1"}}, []searchindex.Token{{System: "s", Code: "1", Text: text, Kind: "Identifier"}})
		}, sp, raw)
	}
	if d := cmp(`{"system":"s","value":"1","type":{"text":"MR"}}`, "MR"); len(d.unexplained) != 0 {
		t.Errorf("type.text of the same Identifier: %v", d.unexplained)
	}
	if d := cmp(`{"system":"s","value":"1","type":{"text":"MR"}}`, "INVENTED"); len(d.unexplained) != 1 {
		t.Errorf("invented text: classes %v", d.classes)
	}
	if d := cmp(`[{"system":"s","value":"1"},{"system":"t","value":"2","type":{"text":"MR"}}]`, "MR"); len(d.unexplained) != 1 {
		t.Errorf("text of another Identifier: classes %v", d.classes)
	}
}

// Ronda 1 del code review (Fable): clases que no miraban raw.
func TestDiffClassesNeedTheirRawSource(t *testing.T) {
	tokSP := searchindex.SearchParameter{Code: "x", Type: "token"}
	refSP := searchindex.SearchParameter{Code: "x", Type: "reference"}
	toks := func(old []oldToken, got ...searchindex.Token) func(cmpCtx) {
		return func(c cmpCtx) { compareTokens(c, old, got) }
	}
	refs := func(old []oldRef, got ...searchindex.Reference) func(cmpCtx) {
		return func(c cmpCtx) { compareReferences(c, old, got) }
	}
	ident := `{"system":"s","value":"1","type":{"coding":[{"system":"t","code":"MR"},{"system":"t","code":"PI"}]}}`
	serverIdent := []oldToken{{Param: "x", System: "s", Value: "1", TypeSystem: "t", TypeCode: "MR"}}
	logical := `{"type":"Patient","identifier":{"system":"s","value":"v"}}`
	serverLogical := []oldRef{{Param: "x", IdentifierSystem: "s", IdentifierValue: "v"}}
	for _, tc := range []struct {
		name string
		ok   bool
		sp   searchindex.SearchParameter
		f    func(cmpCtx)
		raw  string
	}{
		{"logical with Reference.type", true, refSP, refs(serverLogical, searchindex.Reference{Kind: searchindex.KindLogical, Type: "Patient", IdentifierSystem: "s", IdentifierValue: "v"}), logical},
		{"logical with an invented Type", false, refSP, refs(serverLogical, searchindex.Reference{Kind: searchindex.KindLogical, Type: "INVENTED", IdentifierSystem: "s", IdentifierValue: "v"}), logical},
		{"every type.coding", true, tokSP, toks(serverIdent, searchindex.Token{System: "s", Code: "1", Kind: "Identifier", Types: []searchindex.TokenType{{System: "t", Code: "MR"}, {System: "t", Code: "PI"}}}), ident},
		{"an invented second type.coding", false, tokSP, toks(serverIdent, searchindex.Token{System: "s", Code: "1", Kind: "Identifier", Types: []searchindex.TokenType{{System: "t", Code: "MR"}, {System: "INVENTED", Code: "X"}}}), ident},
		{"system| from raw", true, tokSP, toks(nil, searchindex.Token{System: "s", Kind: "Coding"}), `{"system":"s"}`},
		{"system| invented", false, tokSP, toks(nil, searchindex.Token{System: "INVENTED", Kind: "Coding"}), `{"system":"s"}`},
		{"text-only token beside a coded one", false, tokSP, toks([]oldToken{{Param: "x", System: "s", Value: "c", Text: "T"}}, searchindex.Token{System: "s", Code: "c", Text: "T", Kind: "CodeableConcept"}, searchindex.Token{Text: "T", Kind: "CodeableConcept"}), `{"coding":[{"system":"s","code":"c"}],"text":"T"}`},
		{"empty server token from a Quantity", false, tokSP, toks([]oldToken{{Param: "x"}}), `{"value":1,"unit":"mg"}`},
		{"empty server token from a Reference", false, tokSP, toks([]oldToken{{Param: "x"}}), `{"reference":"Patient/1"}`},
		{"empty server token from a top-level Coding", true, tokSP, toks([]oldToken{{Param: "x"}}), `{"version":"1"}`},
		{"versioned with another id", false, refSP, refs([]oldRef{{Param: "x", URL: "Patient/1/_history/2", TargetType: "_history", TargetID: "2"}}, searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "9", Version: "2", URL: "Patient/1/_history/2"}), `{"reference":"Patient/1/_history/2"}`},
	} {
		d := diffOf(tc.f, tc.sp, tc.raw)
		if tc.ok != (len(d.unexplained) == 0) {
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
		}
	}
}

// Ronda 2 del code review (Codex): un valor legítimo que se rechazaba
// (Coding solo con code; una asignación válida que la golosa no hallaba) y
// corrupciones que se aceptaban (campos de una referencia Unknown o de un
// primitivo, un type.coding omitido, un duplicado sin fuente propia).
func TestDiffRound2CodeOnlyCoding(t *testing.T) {
	e := newExtractor(t, versionNamed(t, "R4"))
	c := cmpCtx{d: newDiffCount(), sp: searchindex.SearchParameter{Code: "x", Type: "token", Expression: "X.value"}, raw: rawEval{Count: 1, Values: []string{`{"code":"a"}`}}}
	ix := searchindex.Index{Tokens: map[string][]searchindex.Token{"x": {{Code: "a", Kind: "Coding"}}}}
	if paramClass(c, e, oldLine{}, ix) == "" {
		t.Fatal("legitimate code-only Coding rejected by allFromRaw")
	}
}

func TestDiffRound2Greedy(t *testing.T) {
	c := cmpCtx{sp: searchindex.SearchParameter{Code: "x"}, raw: rawEval{Count: 2, Values: []string{`{"reference":"Patient/1","identifier":{"system":"s","value":"v"}}`, `{"reference":"Patient/1"}`}}}
	bare := searchindex.Reference{URL: "Patient/1", Type: "Patient", ID: "1", Kind: searchindex.KindRelative}
	specific := bare
	specific.IdentifierSystem, specific.IdentifierValue = "s", "v"
	objs := rawObjects(c)
	if !refMatches(objs[0], specific) || !refMatches(objs[len(objs)-1], bare) {
		t.Fatal("invalid witness")
	}
	ix := searchindex.Index{References: map[string][]searchindex.Reference{"x": {bare, specific}}}
	if !allFromRaw(c, ix) {
		t.Fatal("valid assignment exists: specific -> first Reference, bare -> second; greedy rejects it")
	}
}

func TestDiffRound2UnknownErasesValidID(t *testing.T) {
	e := newExtractor(t, versionNamed(t, "R4"))
	c := cmpCtx{d: newDiffCount(), sp: searchindex.SearchParameter{Code: "x", Type: "reference", Expression: "X.value"}, raw: rawEval{Count: 1, Values: []string{`{"reference":"Patient/1"}`}}}
	ix := searchindex.Index{References: map[string][]searchindex.Reference{"x": {{URL: "Patient/1", Kind: searchindex.KindUnknown, Version: "invented"}}}}
	if class := paramClass(c, e, oldLine{}, ix); class != "" {
		t.Fatalf("corruption accepted as %q", class)
	}
}

func TestDiffRound2PrimitiveInventedFields(t *testing.T) {
	d := diffOf(func(c cmpCtx) {
		compareReferences(c, []oldRef{{Param: "x", URL: "http://example.org/ValueSet/v", TargetType: "ValueSet", TargetID: "v"}}, []searchindex.Reference{{URL: "http://example.org/ValueSet/v", Kind: searchindex.KindAbsolute, Type: "INVENTED", Version: "FAKE"}})
	}, searchindex.SearchParameter{Code: "x", Type: "reference"}, `"http://example.org/ValueSet/v"`)
	if len(d.unexplained) == 0 {
		t.Fatalf("invented Type and Version accepted: %v", d.classes)
	}
}

func TestDiffRound2IdentifierMissingType(t *testing.T) {
	d := diffOf(func(c cmpCtx) {
		compareTokens(c, []oldToken{{Param: "x", System: "s", Value: "1", TypeSystem: "t", TypeCode: "A"}}, []searchindex.Token{{System: "s", Code: "1", Kind: "Identifier", Types: []searchindex.TokenType{{System: "t", Code: "A"}, {System: "t", Code: "C"}}}})
	}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"system":"s","value":"1","type":{"coding":[{"system":"t","code":"A"},{"system":"t","code":"B"},{"system":"t","code":"C"}]}}`)
	if len(d.unexplained) == 0 {
		t.Fatalf("lost type B accepted as every type.coding: %v", d.classes)
	}
}

func TestDiffRound2SystemOnlyMultiplicity(t *testing.T) {
	d := diffOf(func(c cmpCtx) {
		compareTokens(c, []oldToken{{Param: "x", System: "a", Value: "b"}}, []searchindex.Token{{System: "a", Code: "b", Kind: "Coding"}, {System: "s", Kind: "Coding"}, {System: "s", Kind: "Coding"}})
	}, searchindex.SearchParameter{Code: "x", Type: "token"}, `{"coding":[{"system":"a","code":"b"},{"system":"s"}]}`)
	if len(d.unexplained) == 0 {
		t.Fatalf("duplicate system-only token accepted: %v", d.classes)
	}
}

// La gramática literal (references.html §2.3.0.2) exige un nombre de
// recurso: con uno que no lo es, la única lectura es la opaca, sin Type/id.
func TestDiffLiteralNeedsAResourceType(t *testing.T) {
	isResource := func(s string) bool { return s == "Patient" }
	node := func(raw string) rawNode {
		c := cmpCtx{raw: rawEval{Count: 1, Values: []string{raw}}, isResource: isResource}
		return rawNodes(c)[0]
	}
	url := "http://x.org/fhir/Network/1"
	if !refMatches(node(`{"reference":"`+url+`"}`), searchindex.Reference{URL: url, Kind: searchindex.KindAbsolute}) {
		t.Error("the opaque reading of a non-resource type is rejected")
	}
	if refMatches(node(`{"reference":"`+url+`"}`), searchindex.Reference{URL: url, Kind: searchindex.KindAbsolute, Type: "Network", ID: "1"}) {
		t.Error("Type/id read from a non-resource type")
	}
	p := "http://x.org/fhir/Patient/1"
	if refMatches(node(`{"reference":"`+p+`"}`), searchindex.Reference{URL: p, Kind: searchindex.KindAbsolute}) {
		t.Error("the Type/id of a literal reference erased")
	}
	if !refMatches(node(`{"reference":"`+p+`"}`), searchindex.Reference{URL: p, Kind: searchindex.KindAbsolute, Type: "Patient", ID: "1"}) {
		t.Error("a literal reference rejected")
	}
}

// El emparejamiento necesita caminos de aumento: el token general toma
// primero el Coding con display, que es el único del que sale el
// específico. Y dos referencias iguales necesitan dos fuentes.
func TestDiffAssignmentNeedsAugmenting(t *testing.T) {
	c := cmpCtx{sp: searchindex.SearchParameter{Code: "x"}, raw: rawEval{Count: 2, Values: []string{`{"system":"s","code":"c","display":"X"}`, `{"system":"s","code":"c"}`}}}
	ix := searchindex.Index{Tokens: map[string][]searchindex.Token{"x": {{System: "s", Code: "c", Kind: "Coding"}, {System: "s", Code: "c", Display: "X", Kind: "Coding"}}}}
	if !allFromRaw(c, ix) {
		t.Error("a valid assignment is rejected")
	}
	contained := searchindex.Reference{Kind: searchindex.KindContained, URL: "#p", ID: "p"}
	d := diffOf(func(c cmpCtx) {
		compareReferences(c, []oldRef{{Param: "x", URL: "#p"}, {Param: "x", URL: "#p"}}, []searchindex.Reference{contained, contained})
	}, searchindex.SearchParameter{Code: "x", Type: "reference"}, `{"reference":"#p"}`)
	if len(d.unexplained) == 0 {
		t.Errorf("two equal references from one source: %v", d.classes)
	}
}
