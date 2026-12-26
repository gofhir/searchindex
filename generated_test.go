package searchindex_test

// Validación con recursos generados desde las StructureDefinition (planes
// 001b y 001b-2). Necesita los packages (make check-packages); sin
// SEARCHINDEX_PACKAGES se omite.
//
// Oráculo de índice esperado (plan 001b-2): para cada SearchParameter y cada
// resultado que fhirpath devuelve para su expresión sobre la instancia
// generada, el oráculo calcula las entradas exactas que la búsqueda tiene que
// producir, desde las hojas que escribió gen y la estructura de cada tipo de
// dato (search.html §3.1.1.4.8-12, escrita aquí por separado de adr001.go), y
// exige igualdad exacta, como multiconjunto, con el Index del extractor.
//
// Lo que el oráculo no soporta sale de su propia tabla, no del extractor: un
// tipo que la tabla no cubre no espera entradas y tiene que figurar en
// Unsupported; uno que cubre no puede figurar ahí (hallazgo A1 del plan).
// Un valor que la tabla da por vacío (p. ej. un Identifier sin system, value
// ni type.text) espera una advertencia (R8).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/internal/gen"
)

var corePackages = map[string]string{
	"R4":  "hl7.fhir.r4.core-4.0.1.tgz",
	"R4B": "hl7.fhir.r4b.core-4.3.0.tgz",
	"R5":  "hl7.fhir.r5.core-5.0.0.tgz",
}

// loadGen carga gen con los packages que testdata/gen-packages.json declara
// para el core de la versión (plan 001d §2.1): el core y, encima, los de
// terminología.
func loadGen(t testing.TB, dir string, v version) *gen.Generator {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "gen-packages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sets []struct {
		Core        string   `json:"core"`
		Terminology []string `json:"terminology"`
	}
	if err := json.Unmarshal(raw, &sets); err != nil {
		t.Fatal(err)
	}
	for _, s := range sets {
		if s.Core != corePackages[v.name] {
			continue
		}
		var term []string
		for _, f := range s.Terminology {
			term = append(term, filepath.Join(dir, f))
		}
		g, err := gen.Load(filepath.Join(dir, s.Core), term...)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	t.Fatalf("%s: testdata/gen-packages.json does not declare %s", v.name, corePackages[v.name])
	return nil
}

// Primitivos de texto (search.html §3.1.1.4.8-10: string, code, id, uri y sus
// subtipos, más markdown) y de uri (§3.1.1.4.9).
var (
	textTypes = map[string]bool{"string": true, "String": true, "code": true, "id": true, "markdown": true,
		"uri": true, "url": true, "canonical": true, "oid": true, "uuid": true}
	uriTypes = map[string]bool{"uri": true, "url": true, "canonical": true, "oid": true, "uuid": true}
)

// hintsFor: los tipos de destino que dan los SearchParameter.target del tipo
// de recurso, del más citado al menos citado, para los Reference(Resource).
func hintsFor(defs interface {
	SearchParameters(string) []searchindex.SearchParameter
}, resourceType string) gen.Hints {
	count := map[string]int{}
	for _, sp := range defs.SearchParameters(resourceType) {
		for _, t := range sp.Targets {
			count[t]++
		}
	}
	types := make([]string, 0, len(count))
	for t := range count {
		types = append(types, t)
	}
	sort.Slice(types, func(i, j int) bool {
		if count[types[i]] != count[types[j]] {
			return count[types[i]] > count[types[j]]
		}
		return types[i] < types[j]
	})
	return gen.Hints{ReferenceTypes: types}
}

// testResolver es el resolvedor de resolve() de las expresiones de los
// oráculos: da el tipo desde la referencia literal (ADR-002).
type testResolver struct{ isResource func(string) bool }

func (r testResolver) Resolve(_ context.Context, ref string) ([]byte, error) {
	p := searchindex.ParseReference(ref, r.isResource)
	if p.Type == "" {
		return nil, fmt.Errorf("no type: %s", ref)
	}
	return json.Marshal(map[string]string{"resourceType": p.Type, "id": p.ID})
}

// expectedRef reconstruye Kind, Type, ID y Version desde el texto de una
// referencia que gen escribió como Reference.reference, sin ParseReference
// (código bajo prueba): gen escribe "<base>/<Tipo>/<id>[/_history/<v>]",
// "#<id>" o "urn:uuid:…".
func expectedRef(literal string) (kind searchindex.ReferenceKind, typ, id, version string) {
	switch {
	case strings.HasPrefix(literal, "#"):
		return searchindex.KindContained, "", literal[1:], ""
	case strings.HasPrefix(literal, "urn:"):
		return searchindex.KindURN, "", "", ""
	}
	kind = searchindex.KindRelative
	if strings.Contains(literal, "://") {
		kind = searchindex.KindAbsolute
	}
	if base, v, ok := strings.Cut(literal, "/_history/"); ok {
		literal, version = base, v
	}
	parts := strings.Split(literal, "/")
	if len(parts) < 2 {
		return kind, "", "", ""
	}
	return kind, parts[len(parts)-2], parts[len(parts)-1], version
}

// leaves: las hojas de una instancia por ubicación y por valor.
type leaves struct {
	at map[string]gen.Node
	// byValue se arma al primer uso (solo lo piden los composites): la mayoría
	// de los oráculos no lo necesita y construirlo es lo más caro de newLeaves.
	byValue *valueIndex
	nodes   []gen.Node
	// sampledCodes: SampledData.data admite códigos además de decimales,
	// «decimal values or codes» en la definición de R5; R4 y R4B solo
	// decimales (plan 003, ronda 1 del review).
	sampledCodes bool
	// typeOf: el tipo FHIR de una ubicación, desde las StructureDefinition de
	// gen (gen.TypeOf), o nil.
	typeOf func(loc string) string
}

func newLeaves(nodes []gen.Node) leaves {
	lv := leaves{at: make(map[string]gen.Node, len(nodes)), byValue: &valueIndex{nodes: nodes}, nodes: nodes}
	for _, n := range nodes {
		lv.at[n.Location] = n
	}
	return lv
}

// valueIndex indexa las hojas por valor, una sola vez y a pedido.
type valueIndex struct {
	once  sync.Once
	nodes []gen.Node
	m     map[string][]gen.Node
}

// withValue son las hojas cuyo valor es v, en el orden de nodes.
func (lv leaves) withValue(v string) []gen.Node {
	vi := lv.byValue
	if vi == nil {
		return nil
	}
	vi.once.Do(func() {
		vi.m = make(map[string][]gen.Node, len(vi.nodes))
		for _, n := range vi.nodes {
			vi.m[n.Value] = append(vi.m[n.Value], n)
		}
	})
	return vi.m[v]
}

func (lv leaves) get(loc string) string { return lv.at[loc].Value }

// indices: los índices i de las hojas bajo prefix+"[i]".
func (lv leaves) indices(prefix string) []int {
	seen := map[int]bool{}
	for _, n := range lv.nodes {
		if !strings.HasPrefix(n.Location, prefix+"[") {
			continue
		}
		rest := n.Location[len(prefix)+1:]
		if j := strings.Index(rest, "]"); j > 0 {
			if i, err := strconv.Atoi(rest[:j]); err == nil {
				seen[i] = true
			}
		}
	}
	out := make([]int, 0, len(seen))
	for i := range seen {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}

var directChild = regexp.MustCompile(`^\.[A-Za-z0-9]+(\[\d+\])?$`)

// expectation: lo que un resultado tiene que producir. El orden de las
// entradas no es parte del contrato del Index: se compara como multiconjunto.
type expectation struct {
	entries     []string // entradas esperadas, serializadas
	unsupported bool     // el tipo no está en la tabla: Unsupported, sin entradas
	warning     bool     // la tabla lo da por vacío o sin tipo: una advertencia
	invalid     string   // una forma que gen no escribe: falla el oráculo, no se adivina
	// reasons son las advertencias de fecha esperadas, con su motivo (plan 002).
	reasons []string
}

func entryKey(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// kindOf: el Kind de un token primitivo, la convención de la ADR-001 copiada
// deliberadamente (plan 001b-2 M2): el tipo FHIR, con los de sistema
// canonizados.
func kindOf(t string) string {
	switch t {
	case "String":
		return "string"
	case "Boolean":
		return "boolean"
	}
	return t
}

// primitive: la expectativa de un resultado primitivo, desde las hojas que
// tienen su valor y su tipo, y cuántas son. Si son varias, todas tienen que dar la
// misma expectativa completa; si no, el oráculo no elige una y lo marca
// inválido (plan 001d §4).
func (lv leaves) primitive(paramType string, v types.Value, isResource func(string) bool) (expectation, int) {
	nodes := lv.withValue(v.String())
	if len(nodes) == 0 {
		return expectation{}, 0
	}
	// El tipo FHIR del valor, si fhirpath lo da, descarta las hojas de otro
	// tipo con el mismo texto (un display igual a un código).
	var typed []gen.Node
	for _, n := range nodes {
		if n.Type == kindOf(v.Type()) {
			typed = append(typed, n)
		}
	}
	if len(typed) > 0 {
		nodes = typed
	}
	x := lv.expected(paramType, v, nodes[0].Location, isResource)
	for _, n := range nodes[1:] {
		if y := lv.expected(paramType, v, n.Location, isResource); !sameExpectation(x, y) {
			return expectation{invalid: fmt.Sprintf("ambiguous value %q: %s and %s expect different entries", v.String(), nodes[0].Location, n.Location)}, len(nodes)
		}
	}
	return x, len(nodes)
}

func sameExpectation(a, b expectation) bool {
	return a.unsupported == b.unsupported && a.warning == b.warning && a.invalid == b.invalid && slices.Equal(a.entries, b.entries) && slices.Equal(a.reasons, b.reasons)
}

// expected calcula las entradas de un resultado. loc es su ubicación (de
// Location() si es complejo; de la hoja con su valor si es primitivo).
func (lv leaves) expected(paramType string, v types.Value, loc string, isResource func(string) bool) expectation {
	var e expectation
	add := func(x any) { e.entries = append(e.entries, entryKey(x)) }
	o, complex := v.(*types.ObjectValue)
	if !complex {
		// Primitivos.
		s := v.String()
		_, isBool := v.(types.Boolean)
		typ := kindOf(v.Type())
		if n, ok := lv.at[loc]; ok {
			typ = n.Type
		}
		switch paramType {
		case "token":
			switch {
			case isBool:
				add(searchindex.Token{Code: s, Kind: "boolean"})
			case textTypes[typ]:
				add(searchindex.Token{Code: s, Kind: kindOf(typ)})
			default:
				e.unsupported = true // p. ej. un date: no es un tipo de token
			}
		case "string":
			if textTypes[typ] && !uriTypes[typ] || typ == "markdown" {
				add(searchindex.String{Exact: s, Normalized: oracleNormalize(s)})
			} else {
				e.unsupported = true
			}
		case "uri":
			if uriTypes[typ] {
				add(s)
			} else {
				e.unsupported = true
			}
		case "reference":
			if typ == "canonical" {
				url, version, _ := strings.Cut(s, "|")
				add(searchindex.Reference{Kind: searchindex.KindCanonical, URL: url, Version: version})
			} else if typ == "uri" || typ == "url" || typ == "oid" || typ == "uuid" {
				// Un uri suelto de gen no es Type/id (hallazgo A2): solo Kind y
				// URL. gen escribe uri absolutos (http://localhost/fhir/gen/…) y
				// urn:oid/urn:uuid; otra forma es un error del oráculo, no se adivina.
				switch {
				case strings.HasPrefix(s, "urn:"):
					add(searchindex.Reference{Kind: searchindex.KindURN, URL: s})
				case strings.Contains(s, "://"):
					add(searchindex.Reference{Kind: searchindex.KindAbsolute, URL: s})
				default:
					e.invalid = "uri form gen does not write: " + s
				}
			} else {
				e.unsupported = true // p. ej. reference sobre un id (R5 _in)
			}
		case "date":
			if !dateTypes[typ] {
				e.unsupported = true // p. ej. string, Age o Range (R4 Procedure.performed[x])
				break
			}
			r, err := oracleDate(s)
			if err != nil {
				e.invalid = err.Error()
				break
			}
			e.reasons = append(e.reasons, oracleDateReasons(typ, s)...)
			add(r)
		case "number":
			lv.expectedNumber(&e, typ, s)
		case "quantity":
			e.unsupported = true // un primitivo no es una cantidad
		}
		return e
	}
	typ := o.Type()
	if typ == "Object" {
		e.warning = true // tipo que el modelo no resolvió; desde fhirpath v1.16.6 (#214) no aparece en los datos
		return e
	}
	switch paramType {
	case "token":
		switch typ {
		case "Coding":
			// spec: system|code; decisión ADR-001: un coding con solo display
			// da un token, para :text.
			s, c, d := lv.get(loc+".system"), lv.get(loc+".code"), lv.get(loc+".display")
			if s == "" && c == "" && d == "" {
				e.warning = true
			} else {
				add(searchindex.Token{System: s, Code: c, Display: d, Kind: typ})
			}
		case "CodeableConcept", "CodeableReference":
			base := loc
			if typ == "CodeableReference" {
				base = loc + ".concept"
			}
			text := lv.get(base + ".text")
			for _, i := range lv.indices(base + ".coding") {
				c := fmt.Sprintf("%s.coding[%d]", base, i)
				s, code, d := lv.get(c+".system"), lv.get(c+".code"), lv.get(c+".display")
				if s != "" || code != "" || d != "" {
					add(searchindex.Token{System: s, Code: code, Display: d, Text: text, Kind: typ})
				}
			}
			// decisión ADR-001: sin coding indexable, el text solo (:text).
			if len(e.entries) == 0 {
				if text != "" {
					add(searchindex.Token{Text: text, Kind: typ})
				} else {
					e.warning = true
				}
			}
		case "Identifier":
			s, val, text := lv.get(loc+".system"), lv.get(loc+".value"), lv.get(loc+".type.text")
			// §3.1.1.4.10: :text busca en Identifier.type.text, así que un
			// Identifier solo con type.text se indexa (plan 001f §2.6); sin
			// ninguno de los tres, nada.
			if s == "" && val == "" && text == "" {
				e.warning = true
				break
			}
			tok := searchindex.Token{System: s, Code: val, Text: text, Kind: typ}
			for _, i := range lv.indices(loc + ".type.coding") {
				c := fmt.Sprintf("%s.type.coding[%d]", loc, i)
				if ts, tc := lv.get(c+".system"), lv.get(c+".code"); ts != "" || tc != "" {
					tok.Types = append(tok.Types, searchindex.TokenType{System: ts, Code: tc})
				}
			}
			add(tok)
		case "ContactPoint":
			// decisión ADR-001 (spec: la columna de sistema de ContactPoint vacía).
			if val := lv.get(loc + ".value"); val != "" {
				add(searchindex.Token{Code: val, Kind: typ})
			} else {
				e.warning = true
			}
		default:
			e.unsupported = true
		}
	case "string":
		// spec: «the elements of type string»: las hojas hijas declaradas
		// string (no System.String). decisión ADR-001: markdown, subtipo de
		// string, no cuenta como hijo de un complejo; un complejo sin hijos
		// string es un valor vacío (advertencia), no Unsupported.
		for _, n := range lv.nodes {
			if strings.HasPrefix(n.Location, loc) && directChild.MatchString(n.Location[len(loc):]) &&
				n.DeclaredType == "string" {
				add(searchindex.String{Exact: n.Value, Normalized: oracleNormalize(n.Value)})
			}
		}
		if len(e.entries) == 0 {
			e.warning = true
		}
	case "uri":
		e.unsupported = true
	case "date":
		lv.expectedDate(&e, typ, loc, add)
	case "number":
		switch {
		case oracleDecimalTypes[typ] || oracleIntegerTypes[typ]:
			e.warning = true // una primitiva sin valor, solo con extensiones
		default:
			e.unsupported = true // p. ej. Range (R4 RiskAssessment.probability[x])
		}
	case "quantity":
		lv.expectedQuantity(&e, typ, loc)
	case "reference":
		switch {
		case typ == "Reference" || typ == "CodeableReference":
			base := loc
			if typ == "CodeableReference" {
				base = loc + ".reference"
			}
			lit, sys, val, rtype := lv.get(base+".reference"), lv.get(base+".identifier.system"), lv.get(base+".identifier.value"), lv.get(base+".type")
			switch {
			case lit != "":
				kind, t, id, version := expectedRef(lit)
				if t == "" && rtype != "" && isResource(rtype) && kind != searchindex.KindContained {
					t = rtype
				}
				add(searchindex.Reference{Kind: kind, Type: t, ID: id, Version: version, URL: lit, IdentifierSystem: sys, IdentifierValue: val})
			case sys != "" || val != "":
				t := ""
				if isResource(rtype) {
					t = rtype
				}
				add(searchindex.Reference{Kind: searchindex.KindLogical, Type: t, IdentifierSystem: sys, IdentifierValue: val})
			default:
				e.warning = true
			}
		case isResource(typ):
			add(searchindex.Reference{Kind: searchindex.KindResource, Type: typ, ID: lv.get(loc + ".id")})
		default:
			e.unsupported = true
		}
	}
	return e
}

// actualEntries: las entradas del Index para un parámetro, serializadas.
func actualEntries(ix searchindex.Index, code string) []string {
	var out []string
	for _, t := range ix.Tokens[code] {
		out = append(out, entryKey(t))
	}
	for _, s := range ix.Strings[code] {
		out = append(out, entryKey(s))
	}
	for _, u := range ix.URIs[code] {
		out = append(out, entryKey(u))
	}
	for _, r := range ix.References[code] {
		out = append(out, entryKey(r))
	}
	for _, d := range ix.Dates[code] {
		out = append(out, entryKey(d))
	}
	for _, n := range ix.Numbers[code] {
		out = append(out, keyOfNumber(n))
	}
	for _, q := range ix.Quantities[code] {
		out = append(out, keyOfQuantity(q))
	}
	for _, c := range ix.Composites[code] {
		out = append(out, keyOfComposite(c))
	}
	for _, c := range ix.Coordinates[code] {
		out = append(out, keyOfCoordinates(c))
	}
	return out
}

// multisetDiff: lo que sobra y lo que falta en got respecto de want.
func multisetDiff(got, want []string) (extra, missing []string) {
	count := map[string]int{}
	for _, x := range want {
		count[x]++
	}
	for _, x := range got {
		count[x]--
	}
	for x, n := range count {
		for ; n > 0; n-- {
			missing = append(missing, x)
		}
		for ; n < 0; n++ {
			extra = append(extra, x)
		}
	}
	sort.Strings(extra)
	sort.Strings(missing)
	return extra, missing
}

type generatedStats struct {
	instances, entries, untraceable, ambiguous, unsupported, expectedWarnings, tableWarnings int
	params                                                                                   map[string]int
	digests                                                                                  map[string]hash.Hash
}

func TestGeneratedResources(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			g := loadGen(t, dir, v)
			e := newExtractor(t, v)
			res := testResolver{isResource: v.model.IsResource}
			cache := fhirpath.NewExpressionCache(4096)
			st := generatedStats{params: map[string]int{}, digests: map[string]hash.Hash{}}
			var failures []string
			fail := func(f string, args ...any) {
				if len(failures) < 30 {
					failures = append(failures, fmt.Sprintf(f, args...))
				}
			}
			run := oracleRun{st: &st, fail: fail, e: e, defs: defs, v: v, res: res, cache: cache}
			for _, gi := range generatedInstances(t, dir, v) {
				run.check(t, gi)
			}
			t.Logf("%s: %d instances, %d entries compared, %d primitive results untraceable, %d ambiguous, %d results unsupported by the oracle table, %d empty values warned as the table expects, %d R5 «as» warnings",
				v.name, st.instances, st.entries, st.untraceable, st.ambiguous, st.unsupported, st.tableWarnings, st.expectedWarnings)
			if st.tableWarnings == 0 {
				t.Errorf("no empty value was exercised: the _edges variant does not reach the empty rows of the table")
			}
			if st.untraceable > 0 {
				t.Errorf("%d primitive results are not generated leaves (values must be unique per path)", st.untraceable)
			}
			if len(failures) > 0 {
				t.Errorf("%d+ oracle failures; first ones:\n  %s", len(failures), strings.Join(failures, "\n  "))
			}
			checkGeneratedReach(t, v.name, defs, g.ResourceTypes(), st.params)
			checkGeneratedGolden(t, v.name, st)
		})
	}
}

// oracleRun es una corrida del oráculo sobre una población de instancias.
type oracleRun struct {
	st    *generatedStats
	fail  func(string, ...any)
	e     *searchindex.Extractor
	defs  searchindex.Definitions
	v     version
	res   testResolver
	cache *fhirpath.ExpressionCache
	// skipLeafControls omite los controles de hojas de expectedComposite
	// (missedLeaves y missedElements): TestGeneratedResources ya los corre; el
	// oráculo de Match solo necesita las entradas y no repite su costo.
	skipLeafControls bool
}

// check compara el Index de una instancia con el oráculo, parámetro por
// parámetro, y sus advertencias con las que el oráculo espera.
func (run oracleRun) check(t *testing.T, gi generatedInstance) {
	st, fail, e, defs, v, res, cache := run.st, run.fail, run.e, run.defs, run.v, run.res, run.cache
	rt, in := gi.resourceType, gi.Instance
	st.instances++
	raw := in.JSON()
	extracted, err := e.Extract(rt, raw, nil)
	if err != nil {
		fail("%s: %v", in.Name, err)
		return
	}
	// Metamórfico: las claves en orden inverso dan el mismo Index.
	if doc, err := decodeNumbers(raw); err == nil {
		if re, err := json.Marshal(reorder(doc)); err == nil {
			if again, err := e.Extract(rt, re, nil); err != nil || !reflect.DeepEqual(again.Index, extracted.Index) {
				fail("%s: reordering keys changed the Index (err=%v)", in.Name, err)
			}
		}
	}
	warned := map[string][]string{}
	for _, w := range extracted.Warnings {
		warned[w.Param] = append(warned[w.Param], w.Reason)
		if w.Kind == "" {
			fail("%s %s: warning without Kind: %q", in.Name, w.Param, w.Reason)
		}
		switch w.Reason {
		case oracleReasonIncomplete:
			if w.Kind != searchindex.WarningIncomplete {
				fail("%s %s: %q is %q, want incomplete", in.Name, w.Param, w.Reason, w.Kind)
			}
		case oracleReasonOutOfRange:
			if w.Kind != searchindex.WarningNoValue {
				fail("%s %s: %q is %q, want no-value", in.Name, w.Param, w.Reason, w.Kind)
			}
		}
	}
	lv := newLeaves(in.Nodes)
	lv.sampledCodes = run.v.name == "R5"
	lv.typeOf = gi.typeOf
	doc, err := fhirpath.NewDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	expectWarn := map[string]int{}         // advertencias esperadas por parámetro
	expectReasons := map[string][]string{} // advertencias de fecha esperadas, por motivo
	evalErr := map[string]bool{}           // R5 «as» sobre listas
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Expression == "" {
			continue
		}
		switch sp.Type {
		case "token", "string", "uri", "reference", "date", "number", "quantity":
		case "composite", "special":
			// Plan 004: el oráculo propio de composites y near.
			empties, reasons := run.checkCompositeOrSpecial(in, lv, doc, sp, extracted.Index)
			expectWarn[sp.Code] += empties
			expectReasons[sp.Code] = append(expectReasons[sp.Code], reasons...)
			st.tableWarnings += empties
			continue
		default:
			continue
		}
		empties, reasons, asErr := checkExpected(st, fail, e, in, lv, doc, cache, v, res, sp, extracted.Index)
		expectWarn[sp.Code] += empties
		expectReasons[sp.Code] = append(expectReasons[sp.Code], reasons...)
		st.tableWarnings += empties
		if asErr {
			evalErr[sp.Code] = true
		}
	}
	// Exactamente una advertencia por valor vacío de la tabla, y una
	// por la de R5 «as» sobre listas (FHIRPath N1; plan 001b H11).
	for code, reasons := range warned {
		empty, singleton := 0, 0
		pending := slices.Clone(expectReasons[code])
		for _, r := range reasons {
			switch {
			case evalErr[code] && strings.HasPrefix(r, "evaluation error: SingletonExpectedError"):
				singleton++
				st.expectedWarnings++
			case strings.HasSuffix(r, "produced no entries") || strings.HasPrefix(r, "the model did not resolve"):
				empty++
			case slices.Contains(pending, r):
				// Una advertencia de fecha que el oráculo espera (plan 002).
				i := slices.Index(pending, r)
				pending = slices.Delete(pending, i, i+1)
				st.expectedWarnings++
			default:
				fail("%s %s: unexpected warning %q", in.Name, code, r)
			}
		}
		if len(pending) > 0 {
			fail("%s %s: the oracle expects the warnings %q", in.Name, code, pending)
		}
		if empty != expectWarn[code] {
			fail("%s %s: %d empty-value warnings, the oracle expects %d", in.Name, code, empty, expectWarn[code])
		}
		if evalErr[code] && singleton != 1 {
			fail("%s %s: %d evaluation-error warnings, the oracle expects 1", in.Name, code, singleton)
		}
	}
	for code := range evalErr {
		if len(warned[code]) == 0 {
			fail("%s %s: the oracle expects an evaluation-error warning and there is none", in.Name, code)
		}
	}
	for code, rs := range expectReasons {
		if len(rs) > 0 && len(warned[code]) == 0 {
			fail("%s %s: the oracle expects the warnings %q and there is none", in.Name, code, rs)
		}
	}
	for code, n := range expectWarn {
		if n > 0 && len(warned[code]) == 0 {
			fail("%s %s: the oracle expects %d warnings (empty values) and there is none", in.Name, code, n)
		}
	}
}

// checkExpected compara el Index de un parámetro con el índice esperado.
// Devuelve cuántos valores vacíos esperan una advertencia, y si la evaluación
// falló por R5 «as» sobre una colección en la variante de listas (la única
// falla de evaluación esperada).
func checkExpected(st *generatedStats, fail func(string, ...any), e *searchindex.Extractor, in gen.Instance, lv leaves,
	doc *fhirpath.Document, cache *fhirpath.ExpressionCache, v version, res testResolver, sp searchindex.SearchParameter, ix searchindex.Index) (int, []string, bool) {
	n := valuesOf(ix, sp.Code)
	st.params[sp.URL] += n
	if n > 0 {
		h := st.digests[sp.URL]
		if h == nil {
			h = sha256.New()
			st.digests[sp.URL] = h
		}
		b, _ := json.Marshal(digestOf(in.Name, ix, sp.Code))
		h.Write(b)
	}
	expr, err := cache.Get(sp.Expression)
	if err != nil {
		fail("%s %s: expression does not compile: %v", in.Name, sp.Code, err)
		return 0, nil, false
	}
	col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(v.model), fhirpath.WithResolver(res))
	if err != nil {
		if strings.HasSuffix(in.Name, "_lists") && strings.Contains(err.Error(), "SingletonExpectedError") {
			if got := actualEntries(ix, sp.Code); len(got) > 0 {
				fail("%s %s: the expression fails, but the index has %d entries", in.Name, sp.Code, len(got))
			}
			return 0, nil, true
		}
		fail("%s %s: unexpected evaluation error: %v", in.Name, sp.Code, err)
		return 0, nil, false
	}
	var want, reasons []string
	empties := 0
	for _, val := range col {
		var x expectation
		if o, ok := val.(*types.ObjectValue); ok {
			x = lv.expected(sp.Type, val, o.Location(), v.model.IsResource)
		} else if _, isBool := val.(types.Boolean); isBool {
			x = lv.expected(sp.Type, val, "", v.model.IsResource)
		} else {
			var n int
			x, n = lv.primitive(sp.Type, val, v.model.IsResource)
			switch {
			case n == 0:
				st.untraceable++
				continue
			case n > 1:
				st.ambiguous++
			}
		}
		if x.invalid != "" {
			fail("%s %s: oracle: %s", in.Name, sp.Code, x.invalid)
			continue
		}
		switch {
		case x.unsupported:
			st.unsupported++
			if !unsupportedFor(e, sp.URL, val.Type()) {
				fail("%s %s: type %s is not in the oracle table, and the extractor does not report it as Unsupported", in.Name, sp.Code, val.Type())
			}
		default:
			if unsupportedFor(e, sp.URL, val.Type()) {
				fail("%s %s: type %s is in the oracle table, but the extractor reports it as Unsupported", in.Name, sp.Code, val.Type())
			}
		}
		if x.warning {
			empties++
		}
		reasons = append(reasons, x.reasons...)
		want = append(want, x.entries...)
	}
	got := actualEntries(ix, sp.Code)
	st.entries += len(got)
	if extra, missing := multisetDiff(got, want); len(extra) > 0 || len(missing) > 0 {
		fail("%s %s: index differs from the expected one:\n    extra   %v\n    missing %v", in.Name, sp.Code, extra, missing)
	}
	return empties, reasons, false
}

// checkGeneratedGolden: el dorado de los generados (testdata/golden/generated-
// <versión>.json): instancias, resultados ambiguos, y valores y digest por
// parámetro. Detecta los cambios que los oráculos no cubren (p. ej. cuántas
// instancias genera gen). SEARCHINDEX_UPDATE_GOLDEN=1 lo regenera; revisar el
// diff.
func checkGeneratedGolden(t *testing.T, version string, st generatedStats) {
	t.Helper()
	// Solo para medir los oráculos sin el dorado (make mutations).
	if os.Getenv("SEARCHINDEX_SKIP_GOLDEN") != "" {
		return
	}
	type entry struct {
		Values int    `json:"values"`
		Digest string `json:"digest"`
	}
	out := struct {
		Instances int              `json:"instances"`
		Ambiguous int              `json:"ambiguous"`
		Params    map[string]entry `json:"params"`
	}{Instances: st.instances, Ambiguous: st.ambiguous, Params: map[string]entry{}}
	for url, n := range st.params {
		if n > 0 {
			out.Params[url] = entry{n, hex.EncodeToString(st.digests[url].Sum(nil))}
		}
	}
	got, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("testdata", "golden", "generated-"+strings.ToLower(version)+".json")
	if os.Getenv("SEARCHINDEX_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (SEARCHINDEX_UPDATE_GOLDEN=1 creates it; review the diff)", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s changed; review with SEARCHINDEX_UPDATE_GOLDEN=1 and git diff", file)
	}
}

// checkGeneratedReach: cada parámetro produce valores entre los ejemplos
// oficiales (dorado) y los generados, o tiene motivo en expected-gaps.json.
func checkGeneratedReach(t *testing.T, version string, defs interface {
	SearchParameters(string) []searchindex.SearchParameter
}, resourceTypes []string, generated map[string]int) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "golden", strings.ToLower(version)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var gold golden
	if err := json.Unmarshal(b, &gold); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "expected-gaps.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]map[string]map[string]string
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	gaps := all["generated"][version]
	seen := map[string]bool{}
	var missing []string
	var total, reached int
	for _, rt := range resourceTypes {
		for _, sp := range defs.SearchParameters(rt) {
			if seen[sp.URL] || sp.Expression == "" {
				continue
			}
			switch sp.Type {
			case "token", "string", "uri", "reference", "date", "number", "quantity":
			default:
				continue
			}
			seen[sp.URL] = true
			total++
			if generated[sp.URL] > 0 || (gold.Params[sp.URL] != nil && gold.Params[sp.URL].Values > 0) {
				reached++
				if gaps[sp.URL] != "" {
					t.Errorf("%s: %s is in expected-gaps.json (generated) but now produces values", version, sp.URL)
				}
				continue
			}
			if gaps[sp.URL] == "" {
				missing = append(missing, sp.URL)
			}
		}
	}
	sort.Strings(missing)
	t.Logf("%s: reach %d/%d parameters (examples + generated)", version, reached, total)
	if len(missing) > 0 {
		t.Errorf("%s: %d parameters never produce values and have no reason in expected-gaps.json (generated):\n  %s", version, len(missing), strings.Join(missing, "\n  "))
	}
}

// generatedInstance es una instancia de la población del oráculo: la misma
// que TestGeneratedResources (gen con hintsFor), compartida con
// TestHL7Verdicts (plan 001c §3.5).
type generatedInstance struct {
	resourceType string
	gen.Instance
	// typeOf: el tipo FHIR de una ubicación de la instancia, desde las
	// StructureDefinition del generador que la creó (gen.TypeOf).
	typeOf func(loc string) string
}

func (g generatedInstance) key() string { return g.resourceType + "/" + g.Name }

func generatedInstances(t testing.TB, dir string, v version) []generatedInstance {
	t.Helper()
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	g := loadGen(t, dir, v)
	var out []generatedInstance
	for _, rt := range g.ResourceTypes() {
		ins, err := g.Instances(rt, hintsFor(defs, rt))
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range ins {
			res := in.Resource
			out = append(out, generatedInstance{rt, in, func(loc string) string { return g.TypeOf(res, loc) }})
		}
	}
	return out
}

func contentHash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// --- date (plan 002) -----------------------------------------------------

// dateTypes: los tipos con semántica de fecha de la §3.1.1.4.7, copiados
// deliberadamente de la ADR-001 (como kindOf).
var dateTypes = map[string]bool{"date": true, "dateTime": true, "instant": true}

// oracleDateForm: las formas de date, dateTime e instant, leídas aparte del
// extractor: año, mes, día, u hora con minuto, segundo, fracción y zona
// opcionales. Cubre lo que gen escribe y la tabla de la sustitución (plan 002
// §11.4).
var oracleDateForm = regexp.MustCompile(`^(\d{4})(-(\d{2})(-(\d{2})(T(\d{2})(:(\d{2})(:(\d{2})(\.\d+)?)?)?(Z|[+-]\d{2}:\d{2})?)?)?)?$`)

// oracleDate es el intervalo de un valor en UTC (Extract sin zona).
func oracleDate(s string) (searchindex.DateRange, error) {
	r, _, err := oracleDateIn(s, time.UTC)
	return r, err
}

// oracleDateIn es el intervalo de un valor, R4 search.html §3.1.1.4.7, con el
// milisegundo como mayor precisión (ADR-008). Sin zona, se lee en z. Se
// calcula con time.Date y AddDate, sin datebounds ni el lector del extractor:
// en UTC y en un offset fijo no hay días de DST. El segundo 60 se normaliza
// al siguiente, como lo hace time.Date.
func oracleDateIn(s string, z *time.Location) (r searchindex.DateRange, hasZone bool, err error) {
	m := oracleDateForm.FindStringSubmatch(s)
	if m == nil {
		return searchindex.DateRange{}, false, fmt.Errorf("not a date form: %q", s)
	}
	atoi := func(i int) int { n, _ := strconv.Atoi(m[i]); return n }
	if m[13] != "" {
		z, hasZone = oracleZone(m[13]), true
	}
	y, mo, d := atoi(1), 1, 1
	if m[3] != "" {
		mo = atoi(3)
	}
	if m[5] != "" {
		d = atoi(5)
	}
	// Un día o una hora que no existe no se lee: time.Date lo normalizaría
	// a otro (ronda 1 del review del 002b, Codex 2). El segundo 60 sí.
	if mo < 1 || mo > 12 || d < 1 || d > time.Date(y, time.Month(mo)+1, 0, 0, 0, 0, 0, time.UTC).Day() || atoi(7) > 23 || atoi(9) > 59 || atoi(11) > 60 {
		return searchindex.DateRange{}, false, fmt.Errorf("not a calendar date: %q", s)
	}
	ms := 0
	if frac := m[12]; frac != "" {
		// FHIRPath llega al milisegundo: la fracción se trunca a 3 dígitos.
		ms, _ = strconv.Atoi((frac[1:] + "00")[:3])
	}
	start := time.Date(y, time.Month(mo), d, atoi(7), atoi(9), atoi(11), ms*int(time.Millisecond), z)
	var end time.Time
	p := searchindex.PrecisionYear
	switch {
	case m[3] == "":
		end = start.AddDate(1, 0, 0)
	case m[5] == "":
		end, p = start.AddDate(0, 1, 0), searchindex.PrecisionMonth
	case m[6] == "":
		end, p = start.AddDate(0, 0, 1), searchindex.PrecisionDay
	case m[8] == "":
		end, p = start.Add(time.Hour), searchindex.PrecisionHour
	case m[10] == "":
		end, p = start.Add(time.Minute), searchindex.PrecisionMinute
	case m[12] == "":
		end, p = start.Add(time.Second), searchindex.PrecisionSecond
	default:
		end, p = start.Add(time.Millisecond), searchindex.PrecisionMillisecond
	}
	return searchindex.DateRange{Start: start.UTC(), End: end.UTC(), Precision: p}, hasZone, nil
}

// oracleDateReasons: las advertencias de un valor de tipo typ, desde la tabla
// de la ADR-008, escrita aparte de validForm: date sin hora; dateTime sin
// hora o con segundos; instant con segundos y zona. La hora sin zona tiene su
// propio motivo.
func oracleDateReasons(typ, s string) []string {
	m := oracleDateForm.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	hasTime, seconds, zone := m[6] != "", m[10] != "", m[13] != ""
	var invalid bool
	switch typ {
	case "date":
		invalid = hasTime
	case "instant":
		invalid = !seconds || !zone
	default:
		invalid = hasTime && !seconds
	}
	var out []string
	if invalid {
		out = append(out, wantInvalidForm)
	}
	if hasTime && !zone {
		out = append(out, wantNoZone)
	}
	return out
}

// expectedDate: Period, desde su start hasta su end; Timing, la envolvente de
// sus event y de repeat.boundsPeriod (R4 §3.1.1.4.7; ADR-008).
func (lv leaves) expectedDate(e *expectation, typ, loc string, add func(any)) {
	period := func(base string) (searchindex.DateRange, bool) {
		start, end := lv.get(base+".start"), lv.get(base+".end")
		if start == "" && end == "" {
			e.reasons = append(e.reasons, "Period without start or end")
			return searchindex.DateRange{}, false
		}
		out := searchindex.DateRange{OpenStart: start == "", OpenEnd: end == ""}
		// ADR-008: si un límite trae zona y el otro no, el otro se lee en ese
		// offset.
		startZone, endZone := time.UTC, time.UTC
		if start != "" && end != "" {
			_, zs, errS := oracleDateIn(start, time.UTC)
			_, ze, errE := oracleDateIn(end, time.UTC)
			if errS == nil && errE == nil && zs != ze {
				if zs {
					endZone = offsetOf(start)
				} else {
					startZone = offsetOf(end)
				}
			}
		}
		for _, b := range []struct {
			loc, text string
			zone      *time.Location
			set       func(searchindex.DateRange)
		}{
			{base + ".start", start, startZone, func(r searchindex.DateRange) { out.Start = r.Start }},
			{base + ".end", end, endZone, func(r searchindex.DateRange) { out.End = r.End }},
		} {
			if b.text == "" {
				continue
			}
			r, _, err := oracleDateIn(b.text, b.zone)
			if err != nil {
				e.invalid = err.Error()
				return searchindex.DateRange{}, false
			}
			e.reasons = append(e.reasons, oracleDateReasons(lv.at[b.loc].Type, b.text)...)
			b.set(r)
		}
		if start != "" && end != "" && !out.Start.Before(out.End) {
			e.reasons = append(e.reasons, "Period ends before it starts")
			return searchindex.DateRange{}, false
		}
		return out, true
	}
	switch {
	case dateTypes[typ]:
		e.warning = true // una primitiva sin valor, solo con extensiones
	case typ == "Period":
		if r, ok := period(loc); ok {
			add(r)
		}
	case typ == "Timing":
		var ranges []searchindex.DateRange
		seen := false
		for _, i := range lv.indices(loc + ".event") {
			v := lv.get(fmt.Sprintf("%s.event[%d]", loc, i))
			if v == "" {
				continue
			}
			seen = true
			// ADR-008: un event ilegible se advierte y no impide la envolvente
			// de los demás.
			r, err := oracleDate(v)
			if err != nil {
				e.reasons = append(e.reasons, wantUnparseable)
				continue
			}
			e.reasons = append(e.reasons, oracleDateReasons(lv.at[fmt.Sprintf("%s.event[%d]", loc, i)].Type, v)...)
			ranges = append(ranges, r)
		}
		if lv.hasUnder(loc + ".repeat.boundsPeriod") {
			seen = true
			if r, ok := period(loc + ".repeat.boundsPeriod"); ok {
				ranges = append(ranges, r)
			}
		}
		if !seen {
			e.reasons = append(e.reasons, "Timing has no absolute bounds")
			return
		}
		if len(ranges) == 0 {
			return
		}
		h := ranges[0]
		for _, r := range ranges[1:] {
			if r.OpenStart || (!h.OpenStart && r.Start.Before(h.Start)) {
				h.Start, h.OpenStart = r.Start, r.OpenStart
			}
			if r.OpenEnd || (!h.OpenEnd && r.End.After(h.End)) {
				h.End, h.OpenEnd = r.End, r.OpenEnd
			}
		}
		h.Precision = searchindex.PrecisionNone
		add(h)
	default:
		e.unsupported = true
	}
}

// hasUnder: alguna hoja de la instancia está bajo prefix.
func (lv leaves) hasUnder(prefix string) bool {
	for _, n := range lv.nodes {
		if n.Location == prefix || strings.HasPrefix(n.Location, prefix+".") || strings.HasPrefix(n.Location, prefix+"[") {
			return true
		}
	}
	return false
}

// TestOracleDate: el lector de fechas del oráculo, con valores calculados a
// mano (R4 search.html §3.1.1.4.7; ADR-008).
func TestOracleDate(t *testing.T) {
	utc := func(y int, m time.Month, d, h, mi, s, ms int) time.Time {
		return time.Date(y, m, d, h, mi, s, ms*int(time.Millisecond), time.UTC)
	}
	for _, c := range []struct {
		in         string
		start, end time.Time
		p          searchindex.Precision
	}{
		{"2020", utc(2020, 1, 1, 0, 0, 0, 0), utc(2021, 1, 1, 0, 0, 0, 0), searchindex.PrecisionYear},
		{"2020-12", utc(2020, 12, 1, 0, 0, 0, 0), utc(2021, 1, 1, 0, 0, 0, 0), searchindex.PrecisionMonth},
		{"2020-01-15", utc(2020, 1, 15, 0, 0, 0, 0), utc(2020, 1, 16, 0, 0, 0, 0), searchindex.PrecisionDay},
		{"2020-01-15T10:30:00Z", utc(2020, 1, 15, 10, 30, 0, 0), utc(2020, 1, 15, 10, 30, 1, 0), searchindex.PrecisionSecond},
		{"2020-01-15T10:30:00.000Z", utc(2020, 1, 15, 10, 30, 0, 0), utc(2020, 1, 15, 10, 30, 0, 1), searchindex.PrecisionMillisecond},
		{"2020-01-15T10:30:00.1234+02:00", utc(2020, 1, 15, 8, 30, 0, 123), utc(2020, 1, 15, 8, 30, 0, 124), searchindex.PrecisionMillisecond},
		// Las formas de la sustitución (plan 002 §11.4): hora y minuto sin
		// segundos (DESIGN §7), sin zona (en la zona de la llamada, UTC), la
		// fracción larga y el segundo 60, que se normaliza al siguiente.
		{"2020-01-15T10Z", utc(2020, 1, 15, 10, 0, 0, 0), utc(2020, 1, 15, 11, 0, 0, 0), searchindex.PrecisionHour},
		{"2020-01-15T10:30-03:00", utc(2020, 1, 15, 13, 30, 0, 0), utc(2020, 1, 15, 13, 31, 0, 0), searchindex.PrecisionMinute},
		{"2020-01-15T10:30:00", utc(2020, 1, 15, 10, 30, 0, 0), utc(2020, 1, 15, 10, 30, 1, 0), searchindex.PrecisionSecond},
		{"2020-01-15T10:30:00.1234567891Z", utc(2020, 1, 15, 10, 30, 0, 123), utc(2020, 1, 15, 10, 30, 0, 124), searchindex.PrecisionMillisecond},
		{"2020-12-31T23:59:60Z", utc(2021, 1, 1, 0, 0, 0, 0), utc(2021, 1, 1, 0, 0, 1, 0), searchindex.PrecisionSecond},
	} {
		got, err := oracleDate(c.in)
		if err != nil || !got.Start.Equal(c.start) || !got.End.Equal(c.end) || got.Precision != c.p || got.Start.Location() != time.UTC {
			t.Errorf("oracleDate(%q) = %s, %v; want [%s, %s) %s", c.in, show(got), err, c.start, c.end, c.p)
		}
	}
	for _, bad := range []string{"x", "2020-01-15T", "2020-1-15", "2020-01T10:30:00Z"} {
		if _, err := oracleDate(bad); err == nil {
			t.Errorf("oracleDate(%q) should fail: it is no date form", bad)
		}
	}
	// Sin zona, en la zona que se le pasa.
	got, hasZone, err := oracleDateIn("2020-01-15T10:30:00", time.FixedZone("", 5*3600))
	if err != nil || hasZone || !got.Start.Equal(utc(2020, 1, 15, 5, 30, 0, 0)) {
		t.Errorf("oracleDateIn without a zone = %s, %v, %v", show(got), hasZone, err)
	}
}

// TestOracleDateReasons: las advertencias de cada forma por tipo, desde la
// tabla de la ADR-008: date sin hora; dateTime sin hora o con segundos;
// instant con segundos y zona; la hora sin zona tiene su propio motivo.
func TestOracleDateReasons(t *testing.T) {
	for _, c := range []struct {
		typ, in string
		want    []string
	}{
		{"date", "2020", nil},
		{"date", "2020-01-15T10:30:00Z", []string{wantInvalidForm}},
		{"dateTime", "2020-01-15T10:30:00Z", nil},
		{"dateTime", "2020-01-15T10Z", []string{wantInvalidForm}},
		{"dateTime", "2020-01-15T10:30", []string{wantInvalidForm, wantNoZone}},
		{"dateTime", "2020-01-15T10:30:00", []string{wantNoZone}},
		{"instant", "2020-01-15", []string{wantInvalidForm}},
		{"instant", "2020-01-15T10:30:00", []string{wantInvalidForm, wantNoZone}},
		{"instant", "2020-01-15T10:30:00.1Z", nil},
	} {
		if got := oracleDateReasons(c.typ, c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s %q: %q, want %q", c.typ, c.in, got, c.want)
		}
	}
}

// TestOracleExpectedDate: Period y Timing en el oráculo, con hojas armadas a
// mano. gen escribe Periods con los dos límites, así que los abiertos solo se
// prueban aquí (y en la sustitución del 002b).
func TestOracleExpectedDate(t *testing.T) {
	leaf := func(loc, typ, v string) gen.Node { return gen.Node{Location: loc, Type: typ, Value: v} }
	day := func(d int) time.Time { return time.Date(2020, 1, d, 0, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		name    string
		typ     string
		nodes   []gen.Node
		want    []searchindex.DateRange
		reasons []string
	}{
		{"closed Period", "Period", []gen.Node{leaf("X.p.start", "dateTime", "2020-01-02"), leaf("X.p.end", "dateTime", "2020-01-03")},
			[]searchindex.DateRange{{Start: day(2), End: day(4)}}, nil},
		{"open end", "Period", []gen.Node{leaf("X.p.start", "dateTime", "2020-01-02")},
			[]searchindex.DateRange{{Start: day(2), OpenEnd: true}}, nil},
		{"open start", "Period", []gen.Node{leaf("X.p.end", "dateTime", "2020-01-03")},
			[]searchindex.DateRange{{End: day(4), OpenStart: true}}, nil},
		{"inverted", "Period", []gen.Node{leaf("X.p.start", "dateTime", "2020-01-05"), leaf("X.p.end", "dateTime", "2020-01-03")},
			nil, []string{"Period ends before it starts"}},
		{"empty Period", "Period", nil, nil, []string{"Period without start or end"}},
		{"Timing hull", "Timing", []gen.Node{leaf("X.p.event[0]", "dateTime", "2020-01-09"), leaf("X.p.repeat.boundsPeriod.start", "dateTime", "2020-01-02")},
			[]searchindex.DateRange{{Start: day(2), OpenEnd: true}}, nil},
		{"Timing without bounds", "Timing", []gen.Node{leaf("X.p.repeat.frequency", "positiveInt", "1")},
			nil, []string{"Timing has no absolute bounds"}},
		// ADR-008: el límite sin zona se lee en el offset del otro.
		{"end without a zone", "Period", []gen.Node{leaf("X.p.start", "dateTime", "2020-01-15T10:00:00+05:00"), leaf("X.p.end", "dateTime", "2020-01-15T12:00:00")},
			[]searchindex.DateRange{{Start: time.Date(2020, 1, 15, 5, 0, 0, 0, time.UTC), End: time.Date(2020, 1, 15, 7, 0, 1, 0, time.UTC)}}, []string{wantNoZone}},
		{"start day without a zone", "Period", []gen.Node{leaf("X.p.start", "dateTime", "2020-01-15"), leaf("X.p.end", "dateTime", "2020-01-16T10:00:00+05:00")},
			[]searchindex.DateRange{{Start: time.Date(2020, 1, 14, 19, 0, 0, 0, time.UTC), End: time.Date(2020, 1, 16, 5, 0, 1, 0, time.UTC)}}, nil},
		{"bound of an invalid form", "Period", []gen.Node{leaf("X.p.start", "date", "2020-01-15T10:30:00Z"), leaf("X.p.end", "dateTime", "2020-01-16")},
			[]searchindex.DateRange{{Start: time.Date(2020, 1, 15, 10, 30, 0, 0, time.UTC), End: day(17)}}, []string{wantInvalidForm}},
		{"Timing with an unreadable event", "Timing", []gen.Node{leaf("X.p.event[0]", "dateTime", "2020-01-02"), leaf("X.p.event[1]", "dateTime", "x"), leaf("X.p.event[2]", "dateTime", "2020-01-05")},
			[]searchindex.DateRange{{Start: day(2), End: day(6)}}, []string{wantUnparseable}},
	} {
		var e expectation
		lv := newLeaves(c.nodes)
		lv.expectedDate(&e, c.typ, "X.p", func(x any) { e.entries = append(e.entries, entryKey(x)) })
		var want []string
		for _, r := range c.want {
			want = append(want, entryKey(r))
		}
		if e.invalid != "" || !slices.Equal(e.entries, want) || !slices.Equal(e.reasons, c.reasons) {
			t.Errorf("%s: entries %v reasons %v (%s); want %v %v", c.name, e.entries, e.reasons, e.invalid, want, c.reasons)
		}
	}
}

// offsetOf: la zona fija del offset escrito en s, que lo trae.
func offsetOf(s string) *time.Location {
	return oracleZone(oracleDateForm.FindStringSubmatch(s)[13])
}

// oracleZone: «Z» o «±hh:mm» como zona fija.
func oracleZone(zone string) *time.Location {
	if zone == "Z" {
		return time.UTC
	}
	sign := 1
	if zone[0] == '-' {
		sign = -1
	}
	h, _ := strconv.Atoi(zone[1:3])
	mi, _ := strconv.Atoi(zone[4:6])
	return time.FixedZone("", sign*(h*3600+mi*60))
}

// generatedInputs: las instancias de gen como entradas de los oráculos, con
// su nombre de instancia (único entre tipos).
func generatedInputs(t testing.TB, dir string, v version) []example {
	t.Helper()
	var out []example
	for _, gi := range generatedInstances(t, dir, v) {
		out = append(out, example{name: gi.Name, resourceType: gi.resourceType, raw: gi.JSON()})
	}
	return out
}
