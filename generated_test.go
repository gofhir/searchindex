package searchindex_test

// Validación con recursos generados desde las StructureDefinition (plan 001b
// §4). Necesita los packages (make check-packages); sin SEARCHINDEX_PACKAGES
// se omite.
//
// La referencia son los resultados que fhirpath devuelve para cada expresión
// sobre la instancia generada (la semántica de los filtros es de fhirpath, con
// su suite oficial como referencia) y la tabla de nodos del generador, donde
// cada valor de texto es único por ruta. Los oráculos conocen la estructura de
// cada tipo de dato (search.html §3.1.1.4.8-12: qué elemento de un Coding, un
// CodeableConcept o un Identifier lee cada campo), escrita aquí por separado
// de adr001.go:
//
//   - Procedencia por campo: cada campo de cada entrada del Index es la hoja
//     del elemento que le corresponde, bajo alguno de los resultados. Nada se
//     inventa ni se toma de un elemento hermano.
//   - Completitud: cada hoja buscable de cada resultado aparece en el campo
//     que le corresponde de alguna entrada, o el tipo del valor figura en
//     Unsupported. Nada se pierde, ni siquiera en parte.
//   - Referencias: Kind, Type, ID y Version coinciden con el texto escrito.
//   - Alcance: cada SearchParameter token, string, uri o reference produce
//     valores entre los ejemplos oficiales y los generados, o figura en
//     expected-gaps.json (fuente generated) con su motivo.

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
	"sort"
	"strings"
	"testing"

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

// fieldPaths: por tipo de parámetro y tipo del resultado, la ruta relativa al
// resultado de la hoja que lee cada campo de una entrada (search.html
// §3.1.1.4.10 y §3.1.1.4.12). Es la tabla de la ADR-001 escrita de nuevo, a
// partir de la especificación, para el oráculo.
var fieldPaths = map[string]map[string]map[string]string{
	"token": {
		"Coding": {"System": `\.system`, "Code": `\.code`, "Display": `\.display`},
		"CodeableConcept": {
			"System": `\.coding\[\d+\]\.system`, "Code": `\.coding\[\d+\]\.code`,
			"Display": `\.coding\[\d+\]\.display`, "Text": `\.text`,
		},
		"CodeableReference": {
			"System": `\.concept\.coding\[\d+\]\.system`, "Code": `\.concept\.coding\[\d+\]\.code`,
			"Display": `\.concept\.coding\[\d+\]\.display`, "Text": `\.concept\.text`,
		},
		"Identifier": {
			"System": `\.system`, "Code": `\.value`, "Text": `\.type\.text`,
			"Types.System": `\.type\.coding\[\d+\]\.system`, "Types.Code": `\.type\.coding\[\d+\]\.code`,
		},
		"ContactPoint": {"Code": `\.value`},
	},
	"reference": {
		"Reference": {"URL": `\.reference`, "IdentifierSystem": `\.identifier\.system`, "IdentifierValue": `\.identifier\.value`},
		"CodeableReference": {
			"URL": `\.reference\.reference`, "IdentifierSystem": `\.reference\.identifier\.system`,
			"IdentifierValue": `\.reference\.identifier\.value`,
		},
	},
}

// stringChild: una hoja hija directa de un tipo complejo (HumanName.given[1]).
var stringChild = regexp.MustCompile(`^\.[A-Za-z0-9]+(\[\d+\])?$`)

// primaryFields son los campos que lleva el valor de un resultado primitivo.
var primaryFields = map[string]bool{"Code": true, "Exact": true, "URI": true, "URL": true}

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

// field es un campo de una entrada del Index.
type field struct{ name, value string }

// entryFields son los campos de cada entrada que tienen que salir de hojas
// generadas. Los boolean no son únicos por ruta y no entran (plan 001b §4.4).
func entryFields(ix searchindex.Index, code string) [][]field {
	var out [][]field
	add := func(fs ...field) {
		var kept []field
		for _, f := range fs {
			if f.value != "" {
				kept = append(kept, f)
			}
		}
		out = append(out, kept)
	}
	for _, t := range ix.Tokens[code] {
		if t.Kind == "boolean" {
			continue
		}
		fs := []field{{"Code", t.Code}, {"System", t.System}, {"Display", t.Display}, {"Text", t.Text}}
		for _, ty := range t.Types {
			fs = append(fs, field{"Types.System", ty.System}, field{"Types.Code", ty.Code})
		}
		add(fs...)
	}
	for _, s := range ix.Strings[code] {
		add(field{"Exact", s.Exact})
	}
	for _, u := range ix.URIs[code] {
		add(field{"URI", u})
	}
	for _, r := range ix.References[code] {
		switch r.Kind {
		case searchindex.KindResource:
			add(field{"ID", r.ID})
		case searchindex.KindLogical:
			add(field{"IdentifierSystem", r.IdentifierSystem}, field{"IdentifierValue", r.IdentifierValue})
		default:
			// La hoja es el texto original de la referencia (el canonical con
			// su |versión).
			add(field{"URL", fullURL(r)})
		}
	}
	return out
}

// result es un resultado de fhirpath para la expresión, con su ubicación (o
// las ubicaciones candidatas de un primitivo, por su valor) y su tipo FHIR.
type result struct {
	locs      []string
	typ       string
	primitive bool
	value     types.Value
}

// instanceLeaves: las hojas de una instancia por valor y por ubicación.
type instanceLeaves struct {
	byValue map[string][]gen.Node
	nodes   []gen.Node
}

func newInstanceLeaves(nodes []gen.Node) instanceLeaves {
	ix := instanceLeaves{byValue: map[string][]gen.Node{}, nodes: nodes}
	for _, n := range nodes {
		ix.byValue[n.Value] = append(ix.byValue[n.Value], n)
	}
	return ix
}

func relativeMatch(loc, at, pattern string) bool {
	if !strings.HasPrefix(loc, at) {
		return false
	}
	ok, _ := regexp.MatchString("^"+pattern+"$", loc[len(at):])
	return ok
}

// traced: el campo es la hoja que le corresponde bajo alguno de los resultados.
func (lv instanceLeaves) traced(paramType string, f field, results []result) bool {
	for _, n := range lv.byValue[f.value] {
		for _, r := range results {
			for _, at := range r.locs {
				if lv.fieldAt(paramType, f.name, n, at, r) {
					return true
				}
			}
		}
	}
	return false
}

// fieldAt: la hoja n es la del campo name del resultado r en at.
func (lv instanceLeaves) fieldAt(paramType, name string, n gen.Node, at string, r result) bool {
	if r.primitive {
		return primaryFields[name] && n.Location == at
	}
	if pat, ok := fieldPaths[paramType][r.typ][name]; ok {
		return relativeMatch(n.Location, at, pat)
	}
	switch {
	case paramType == "string" && name == "Exact":
		// Un tipo complejo aporta sus hijos de tipo string (§3.1.1.4.8).
		return (n.Type == "string" || n.Type == "markdown") && strings.HasPrefix(n.Location, at) && stringChild.MatchString(n.Location[len(at):])
	case paramType == "reference" && name == "ID":
		// Un elemento de tipo Resource: su id.
		return n.Location == at+".id"
	}
	return false
}

// expectedRef reconstruye Kind, Type, ID y Version desde el texto de una
// referencia generada, sin ParseReference (código bajo prueba): gen escribe
// "<base>/<Tipo>/<id>[/_history/<v>]", "#<id>" o "urn:uuid:…".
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

type generatedStats struct {
	instances, entries, untraceable, ambiguous, reported, expectedWarnings int
	params                                                                 map[string]int // URL → valores
	digests                                                                map[string]hash.Hash
}

func TestGeneratedResources(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			g, err := gen.Load(filepath.Join(dir, corePackages[v.name]))
			if err != nil {
				t.Fatal(err)
			}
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
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, hintsFor(defs, rt))
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					st.instances++
					raw := in.JSON()
					extracted, err := e.Extract(rt, raw, nil)
					if err != nil {
						fail("%s: %v", in.Name, err)
						continue
					}
					for _, w := range extracted.Warnings {
						// Única advertencia esperada: R5 «as» sobre una colección
						// es un error (FHIRPath N1), y la variante de listas pone
						// dos ítems donde la expresión de HL7 usa «as» (plan 001b
						// H11).
						if strings.HasSuffix(in.Name, "_lists") && strings.HasPrefix(w.Reason, "evaluation error: SingletonExpectedError") {
							st.expectedWarnings++
							continue
						}
						fail("%s %s: unexpected warning %q (%s)", in.Name, w.Param, w.Reason, w.Value)
					}
					// Metamórfico: las claves en orden inverso dan el mismo Index.
					if doc, err := decodeNumbers(raw); err == nil {
						if re, err := json.Marshal(reorder(doc)); err == nil {
							if again, err := e.Extract(rt, re, nil); err != nil || !reflect.DeepEqual(again.Index, extracted.Index) {
								fail("%s: reordering keys changed the Index (err=%v)", in.Name, err)
							}
						}
					}
					lv := newInstanceLeaves(in.Nodes)
					doc, err := fhirpath.NewDocument(raw)
					if err != nil {
						t.Fatal(err)
					}
					for _, sp := range defs.SearchParameters(rt) {
						switch sp.Type {
						case "token", "string", "uri", "reference":
						default:
							continue
						}
						if sp.Expression == "" {
							continue
						}
						checkGeneratedParam(&st, fail, e, in, lv, doc, cache, v, res, sp, extracted.Index)
					}
				}
			}
			t.Logf("%s: %d instances, %d entries traced, %d primitive results untraceable, %d ambiguous, %d results reported (Unsupported), %d expected warnings",
				v.name, st.instances, st.entries, st.untraceable, st.ambiguous, st.reported, st.expectedWarnings)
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

// checkGeneratedParam aplica los oráculos a un SearchParameter en una instancia.
func checkGeneratedParam(st *generatedStats, fail func(string, ...any), e *searchindex.Extractor, in gen.Instance, lv instanceLeaves,
	doc *fhirpath.Document, cache *fhirpath.ExpressionCache, v version, res testResolver, sp searchindex.SearchParameter, ix searchindex.Index) {
	n := valuesOf(ix, sp.Code)
	st.params[sp.URL] += n
	if n > 0 {
		h := st.digests[sp.URL]
		if h == nil {
			h = sha256.New()
			st.digests[sp.URL] = h
		}
		b, _ := json.Marshal([]any{in.Name, ix.Tokens[sp.Code], ix.Strings[sp.Code], ix.URIs[sp.Code], ix.References[sp.Code]})
		h.Write(b)
	}
	expr, err := cache.Get(sp.Expression)
	if err != nil {
		return
	}
	col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(v.model), fhirpath.WithResolver(res))
	if err != nil {
		return // el extractor la reporta como advertencia
	}
	var results []result
	for _, val := range col {
		if o, ok := val.(*types.ObjectValue); ok {
			results = append(results, result{locs: []string{o.Location()}, typ: o.Type(), value: val})
			continue
		}
		if _, isBool := val.(types.Boolean); isBool {
			continue
		}
		var locs []string
		for _, node := range lv.byValue[val.String()] {
			locs = append(locs, node.Location)
		}
		switch {
		case len(locs) == 0:
			st.untraceable++
		case len(locs) > 1:
			st.ambiguous++
		}
		results = append(results, result{locs: locs, primitive: true, value: val})
	}
	entries := entryFields(ix, sp.Code)
	// Procedencia por campo.
	present := map[string]bool{} // campo + valor de las entradas
	for _, fs := range entries {
		st.entries++
		for _, f := range fs {
			present[f.name+"\x00"+f.value] = true
			if !lv.traced(sp.Type, f, results) {
				fail("%s %s: %s %q is not its leaf under the fhirpath results", in.Name, sp.Code, f.name, f.value)
			}
		}
	}
	checkGeneratedReferences(fail, in, lv, results, sp, ix)
	// Completitud.
	for _, r := range results {
		if len(r.locs) == 0 || !hasContent(sp.Type, r.value) {
			continue
		}
		excused := unsupportedFor(e, sp.URL, r.value.Type())
		if paths, ok := fieldPaths[sp.Type][r.typ]; ok && !r.primitive {
			// Cada hoja buscable del resultado, en su campo.
			for _, node := range lv.nodes {
				for name, pat := range paths {
					if relativeMatch(node.Location, r.locs[0], pat) && !present[name+"\x00"+node.Value] {
						if excused {
							st.reported++
						} else {
							fail("%s %s: leaf %s (%s) of the result at %s is not in any entry", in.Name, sp.Code, node.Location, name, r.locs[0])
						}
					}
				}
			}
			continue
		}
		// Primitivos y strings complejos: al menos una entrada del resultado.
		found := false
		for _, fs := range entries {
			for _, f := range fs {
				if lv.traced(sp.Type, f, []result{r}) {
					found = true
				}
			}
		}
		switch {
		case found:
		case excused:
			st.reported++
		default:
			fail("%s %s: result at %v (%s) produced no entry and is not Unsupported", in.Name, sp.Code, r.locs, r.value.Type())
		}
	}
}

// checkGeneratedReferences: Kind, Type, ID y Version de las referencias
// literales que gen escribió como Reference.reference, y URL y Version de los
// canonical por separado.
func checkGeneratedReferences(fail func(string, ...any), in gen.Instance, lv instanceLeaves, results []result, sp searchindex.SearchParameter, ix searchindex.Index) {
	for _, r := range ix.References[sp.Code] {
		switch r.Kind {
		case searchindex.KindLogical, searchindex.KindResource:
		case searchindex.KindCanonical:
			for _, n := range lv.byValue[fullURL(r)] {
				leafURL, leafVersion, _ := strings.Cut(n.Value, "|")
				if r.URL != leafURL || r.Version != leafVersion {
					fail("%s %s: canonical %q indexed as URL %q version %q", in.Name, sp.Code, n.Value, r.URL, r.Version)
				}
			}
		default:
			if !lv.traced("reference", field{"URL", r.URL}, results) {
				continue // un uri suelto: no tiene por qué ser Type/id
			}
			isRef := false
			for _, n := range lv.byValue[r.URL] {
				isRef = isRef || strings.HasSuffix(n.Location, ".reference")
			}
			if !isRef {
				continue
			}
			kind, typ, id, version := expectedRef(r.URL)
			if r.Kind != kind || r.ID != id || r.Version != version || (typ != "" && r.Type != typ) {
				fail("%s %s: reference %q indexed as %s %s/%s/%s, want %s %s/%s/%s", in.Name, sp.Code, r.URL, r.Kind, r.Type, r.ID, r.Version, kind, typ, id, version)
			}
		}
	}
}

// hasContent: un resultado con algo que la búsqueda de ese tipo lee (el mismo
// oráculo por tipo de parámetro que examples_test.go).
func hasContent(paramType string, v types.Value) bool {
	if o, ok := v.(*types.ObjectValue); ok {
		return hasSearchableContent(paramType, string(o.Data()))
	}
	return v.String() != ""
}

// checkGeneratedGolden: el dorado de los generados (testdata/golden/generated-
// <versión>.json): instancias, resultados ambiguos, y valores y digest por
// parámetro. Detecta las regresiones del generador que el alcance unido con
// los ejemplos esconde. SEARCHINDEX_UPDATE_GOLDEN=1 lo regenera; revisar el diff.
func checkGeneratedGolden(t *testing.T, version string, st generatedStats) {
	t.Helper()
	// Solo para medir los oráculos sin el dorado (corridas de mutaciones).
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
			case "token", "string", "uri", "reference":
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
