package searchindex_test

// Prueba diferencial contra el Extractor de gofhir/server (plan 001 §4;
// NUCLEO.md §10 paso 7). El Extractor viejo corre en su propio módulo, con
// sus propias dependencias: scripts/server-diff.sh (make check-server-diff)
// lo ejecuta en un worktree temporal de go-fhir-server con tools/serverdump y
// escribe un NDJSON por versión. Para cada parámetro, el volcado trae además
// la evaluación directa de la expresión con el fhirpath de server sin modelo
// (raw): permite demostrar si un valor lo pierde fhirpath o el Extractor.
//
// Cada diferencia tiene que caer en una clase con evidencia: una corrección
// deliberada (DESIGN §7, plan 001 §2.3-2.4) verificada campo a campo, o un bug
// de server demostrado con raw. Una diferencia sin clase hace fallar el test.

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

type oldToken struct{ Param, System, Value, Text, TypeSystem, TypeCode string }

type oldString struct{ Param, Normalized, Original string }

type oldRef struct {
	Param, TargetType, TargetID, URL, IdentifierSystem, IdentifierValue string
}

type rawEval struct {
	Count  int      `json:"count"`
	Dates  []string `json:"dates"`
	Values []string `json:"values"`
	Error  string   `json:"error"`
	// Expression: la que server evaluó (plan 002b); puede no ser la del
	// package núcleo.
	Expression string `json:"expression"`
}

type oldLine struct {
	Name         string `json:"name"`
	ResourceType string `json:"resourceType"`
	Error        string `json:"error"`
	Tokens       []oldToken
	Strings      []oldString
	References   []oldRef
	URIs         []struct{ Param, Value string }
	Dates        []oldDate          `json:"dates"`
	Numbers      []oldNumber        `json:"numbers"`
	Quantities   []oldQuantity      `json:"quantities"`
	Raw          map[string]rawEval `json:"raw"`
}

type diffCount struct {
	classes     map[string]int
	byVerdict   map[string]map[string]int // por clase, cuántas en recursos valid, invalid…
	verdict     string                    // el veredicto de HL7 del recurso en curso
	unexplained []string
	// canonicals: cuántas cantidades tienen forma canónica en los dos lados,
	// es decir, cuántas comparó canonicalClass (plan 003).
	canonicals int
}

func newDiffCount() *diffCount {
	return &diffCount{classes: map[string]int{}, byVerdict: map[string]map[string]int{}}
}

func (d *diffCount) add(class, detail string) {
	if class == "" {
		if len(d.unexplained) < 200 {
			d.unexplained = append(d.unexplained, detail)
		}
		class = "UNEXPLAINED"
	}
	d.classes[class]++
	if d.verdict != "" {
		if d.byVerdict[class] == nil {
			d.byVerdict[class] = map[string]int{}
		}
		d.byVerdict[class][d.verdict]++
	}
}

// groupBy agrupa por clave conservando el orden; el i-ésimo de un lado se
// empareja con el i-ésimo del otro.
func groupBy[T any](xs []T, key func(T) string) (map[string][]T, []string) {
	m := map[string][]T{}
	var keys []string
	for _, x := range xs {
		k := key(x)
		if _, ok := m[k]; !ok {
			keys = append(keys, k)
		}
		m[k] = append(m[k], x)
	}
	return m, keys
}

func filter[T any](xs []T, keep func(T) bool) []T {
	var out []T
	for _, x := range xs {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

// cmpCtx es lo que cada comparación necesita saber de un par ejemplo-parámetro.
type cmpCtx struct {
	d     *diffCount
	where string
	sp    searchindex.SearchParameter
	raw   rawEval
	res   []byte // el recurso, para el oráculo de string
	// isResource: los tipos de recurso del modelo de la versión, para la
	// gramática de una referencia literal (references.html §2.3.0.2). Nil
	// en los tests unitarios: cualquier nombre con mayúscula inicial.
	isResource func(string) bool
	// contactSystem: los códigos de ContactPoint.system de la versión, desde
	// su binding (contactPointSystems). Nil en los tests unitarios que no lo
	// cargan: entonces ningún resultado es un ContactPoint.
	contactSystem map[string]bool
	// isType: los tipos del modelo de la versión. Nil: cualquier nombre en
	// minúscula es un primitivo.
	isType func(string) bool
	// unsupportedType: searchindex reportó en Unsupported un valor de ese
	// tipo para el parámetro. Nil en los tests unitarios que no lo usan.
	unsupportedType func(valueType string) bool
	// modelStrings: cuántas veces da la expresión cada texto que el modelo
	// de la versión tipa string (modelStringsOf). Nil: ninguno.
	modelStrings func() map[string]int
	// sampledCodes: SampledData.data admite códigos en la versión (R5,
	// «decimal values or codes»).
	sampledCodes bool
	// typed: el tipo que da el modelo a cada valor de la expresión
	// (typedRaw), para number y quantity.
	typed func() map[string][]string
	// canon: el canonicalizador con que se extrajo el Index.
	canon *ucum.Canonicalizer
}

func TestDiffAgainstServerExtractor(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_SERVER_DIFF")
	if dir == "" {
		t.Skip("SEARCHINDEX_SERVER_DIFF not set (make check-server-diff)")
	}
	commit, err := os.ReadFile(filepath.Join(dir, "server-commit"))
	if err != nil {
		t.Fatalf("server-commit missing in %s: regenerate with make check-server-diff", dir)
	}
	t.Logf("server Extractor at commit %s", strings.TrimSpace(string(commit)))
	// scripts/server-diff.sh pasa el HEAD actual de server: un volcado viejo
	// no puede pasar en silencio.
	if want := os.Getenv("SEARCHINDEX_SERVER_COMMIT"); want != "" && want != strings.TrimSpace(string(commit)) {
		t.Fatalf("dump is from commit %s but server is at %s: regenerate with make check-server-diff", strings.TrimSpace(string(commit)), want)
	}
	// En los generados, el lado de searchindex lo prueba el oráculo de índice
	// esperado (plan 001f §2.4): una diferencia con server solo se clasifica
	// si searchindex es igual al oráculo. Corre aquí, para que la precondición
	// no dependa de cómo se invoque el test (hallazgo 6 de Fable, ronda 1).
	if !t.Run("expected-index oracle", TestGeneratedResources) {
		t.Fatal("searchindex differs from the expected-index oracle on generated resources; the differential needs it equal")
	}
	pkgs := packagesDir(t)
	dumperSHA := fileSHA256(t, filepath.Join("tools", "serverdump", "main.go"))
	golden := diffGolden{}
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, _ := v.defs()
			// Con forma canónica: server la calcula (plan 003, C8b).
			canon, err := ucum.New()
			if err != nil {
				t.Fatal(err)
			}
			e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, Quantities: canon})
			if err != nil {
				t.Fatal(err)
			}
			examples := filepath.Join(pkgs, examplePackages[v.name])
			contact := contactPointSystems(t, filepath.Join(pkgs, corePackages[v.name]))
			generated := generatedInputs(t, pkgs, v)
			genSHA, err := writeGenDump(io.Discard, generated)
			if err != nil {
				t.Fatal(err)
			}
			verdicts := readHL7Classes(t, v)
			golden[v.name] = map[string]map[string]int{}
			for _, src := range []struct {
				name, dump, inputSHA string
				inputs               []example
			}{
				{"examples", strings.ToLower(v.name) + ".ndjson", fileSHA256(t, examples), readExamples(t, examples)},
				{"generated", "gen-" + strings.ToLower(v.name) + ".ndjson", genSHA, generated},
			} {
				old, problems := sourceProblems(filepath.Join(dir, src.dump), src.inputSHA, src.inputs, dumperSHA)
				for i, p := range problems {
					if i == 20 {
						t.Errorf("%s: … and %d more", src.name, len(problems)-i)
						break
					}
					t.Errorf("%s: %s", src.name, p)
				}
				d := newDiffCount()
				compared, notCompared := map[string]int{}, map[string]int{}
				for _, ex := range src.inputs {
					o, ok := old[ex.name]
					if !ok || o.Error != "" {
						continue // ya está en problems
					}
					d.verdict = ""
					if src.name == "generated" {
						d.verdict = verdicts.of(ex.resourceType+"/"+ex.name, contentHash(ex.raw))
					}
					res, err := e.Extract(ex.resourceType, ex.raw, nil)
					if err != nil {
						t.Errorf("%s: %v", ex.name, err)
						continue
					}
					for _, sp := range defs.SearchParameters(ex.resourceType) {
						switch sp.Type {
						case "token", "string", "uri", "reference", "date", "number", "quantity":
						default:
							notCompared[sp.Type]++
							continue
						}
						compared[sp.Type]++
						compareParam(cmpCtx{d: d, where: ex.name + " " + sp.Code, sp: sp, raw: o.Raw[sp.Code], res: ex.raw, isResource: v.model.IsResource, contactSystem: contact, isType: knownType(v.model), unsupportedType: func(t string) bool { return unsupportedFor(e, sp.URL, t) }, modelStrings: func() map[string]int { return modelStringsOf(v.model, ex.raw, sp.Expression) }, typed: func() map[string][]string { return typedRaw(v.model, ex.raw, sp.Expression) }, canon: canon, sampledCodes: v.name == "R5"}, e, o, res.Index)
					}
				}
				logDiff(t, v.name+" "+src.name, d, compared, notCompared)
				t.Logf("%s %s: %d quantities with a canonical form on both sides", v.name, src.name, d.canonicals)
				golden[v.name][src.name] = d.classes
				if len(d.unexplained) > 0 {
					t.Errorf("%s %s: %d unexplained differences; first ones:\n  %s", v.name, src.name, d.classes["UNEXPLAINED"], strings.Join(d.unexplained[:min(40, len(d.unexplained))], "\n  "))
				}
			}
		})
	}
	if !t.Failed() {
		checkDiffGolden(t, golden)
	}
}

// compareParam compara un par recurso-parámetro.
func compareParam(c cmpCtx, e *searchindex.Extractor, o oldLine, ix searchindex.Index) {
	// Un error de fhirpath en server no es una igualdad (hallazgo 5 de Codex
	// en la ronda adversarial).
	if c.raw.Error != "" {
		c.d.add("", fmt.Sprintf("%s: server fhirpath error: %s", c.where, c.raw.Error))
		return
	}
	if class := paramClass(c, e, o, ix); class != "" {
		c.d.add(class, "")
		return
	}
	code := c.sp.Code
	switch c.sp.Type {
	case "token":
		compareTokens(c, filter(o.Tokens, func(x oldToken) bool { return x.Param == code }), ix.Tokens[code])
	case "string":
		compareStrings(c, filter(o.Strings, func(x oldString) bool { return x.Param == code }), ix.Strings[code])
	case "uri":
		compareURIs(c, o, ix.URIs[code])
	case "reference":
		compareReferences(c, filter(o.References, func(x oldRef) bool { return x.Param == code }), ix.References[code])
	case "date":
		compareDates(c, filter(o.Dates, func(x oldDate) bool { return x.Param == code }), ix.Dates[code])
	case "number":
		compareNumbers(c, c.typed(), filter(o.Numbers, func(x oldNumber) bool { return x.Param == code }), ix.Numbers[code])
	case "quantity":
		compareQuantities(c, c.canon, c.typed(), filter(o.Quantities, func(x oldQuantity) bool { return x.Param == code }), ix.Quantities[code])
	}
}

func logDiff(t *testing.T, what string, d *diffCount, compared, notCompared map[string]int) {
	total := 0
	for _, n := range compared {
		total += n
	}
	t.Logf("%s: %d resource-parameter pairs compared %v; not compared (type not extracted yet) %v", what, total, compared, notCompared)
	classes := make([]string, 0, len(d.classes))
	for c := range d.classes {
		classes = append(classes, c)
	}
	sort.Strings(classes)
	for _, c := range classes {
		by := ""
		if v := d.byVerdict[c]; len(v) > 0 {
			by = fmt.Sprintf(" %v", v)
		}
		t.Logf("  %-80s %d%s", c, d.classes[c], by)
	}
}

// diffGolden: cuántas diferencias cae en cada clase, por versión y fuente
// (plan 001f §3.3). Ensanchar una clase cambia una cifra, y el test falla
// hasta que el diff de testdata/server-diff-classes.json se revisa.
type diffGolden map[string]map[string]map[string]int

const diffGoldenFile = "testdata/server-diff-classes.json"

func checkDiffGolden(t *testing.T, got diffGolden) {
	t.Helper()
	if err := diffGoldenProblem(diffGoldenFile, got, os.Getenv("SEARCHINDEX_UPDATE_DIFF_GOLDEN") != ""); err != nil {
		t.Error(err)
	}
}

// diffGoldenProblem compara las cifras con el dorado de file, o lo escribe
// si update.
func diffGoldenProblem(file string, got diffGolden, update bool) error {
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if update {
		return os.WriteFile(file, b, 0o644)
	}
	want, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("%w: create it with SEARCHINDEX_UPDATE_DIFF_GOLDEN=1 make check-server-diff", err)
	}
	if string(want) != string(b) {
		return fmt.Errorf("%s changed; review with SEARCHINDEX_UPDATE_DIFF_GOLDEN=1 make check-server-diff and git diff", file)
	}
	return nil
}

// hl7Classes: el veredicto de HL7 de cada recurso generado, si su hash sigue
// siendo el juzgado (testdata/hl7, plan 001c).
type hl7Classes map[string]struct{ hash, class string }

func readHL7Classes(t *testing.T, v version) hl7Classes {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "hl7", strings.ToLower(v.name)+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := hl7Classes{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var l struct{ Key, Hash, Class string }
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		if l.Key != "" {
			out[l.Key] = struct{ hash, class string }{l.Hash, l.Class}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (h hl7Classes) of(key, hash string) string {
	switch v, ok := h[key]; {
	case !ok:
		return "no verdict"
	case v.hash != hash:
		return "stale"
	default:
		return v.class
	}
}

func oldCount(o oldLine, code string) int {
	n := 0
	for _, x := range o.Tokens {
		if x.Param == code {
			n++
		}
	}
	for _, x := range o.Strings {
		if x.Param == code {
			n++
		}
	}
	for _, x := range o.References {
		if x.Param == code {
			n++
		}
	}
	for _, x := range o.URIs {
		if x.Param == code {
			n++
		}
	}
	return n
}

// paramClass explica, con evidencia, un parámetro en el que un lado no tiene
// ningún valor.
func paramClass(c cmpCtx, e *searchindex.Extractor, o oldLine, ix searchindex.Index) string {
	oldN := oldCount(o, c.sp.Code)
	newN := len(ix.Tokens[c.sp.Code]) + len(ix.Strings[c.sp.Code]) + len(ix.URIs[c.sp.Code]) + len(ix.References[c.sp.Code])
	switch {
	case oldN > 0 && newN == 0 && unsupportedFor(e, c.sp.URL, "id"):
		// R5 _in = Resource.id: server lo indexaba como una referencia sin
		// tipo ni id; searchindex lo reporta en Unsupported.
		return "server indexed an id as an empty reference (R5 _in); searchindex reports it in Unsupported (plan 001 §2.2)"
	case oldN > 0 && newN == 0 && (c.sp.Expression == "" || serverDefinitionDiffers[c.sp.URL]):
		return "different definition: server also loads hl7.fhir.uv.extensions, with another expression for the parameter"
	case oldN > 0 && newN == 0 && unsupportedTokenFromRaw(c, e, o):
		// E (plan 001f §2.7, decisión del usuario): la definición es token
		// sobre un tipo que §3.1.1.4.10 no define (R5 characteristic sobre
		// Quantity). searchindex lo deja en Unsupported; se reporta a HL7.
		return "token over a type §3.1.1.4.10 does not define: searchindex reports Unsupported, server indexes system|code (HL7 observation)"
	case oldN == 0 && newN > 0 && c.raw.Count > 0 && c.raw.Error == "" && allDates(ix, c.sp.Code, c.raw.Dates) && allFromRaw(c, ix):
		// Como toda clase, solo con los valores probados (ronda 4).
		return classDate
	case oldN == 0 && newN > 0 && c.raw.Count > 0 && c.raw.Error == "" && perElementTrigger(c.sp.Expression) && allFromRaw(c, ix):
		// El fhirpath de server, sin modelo, sí da valores (raw.Count) y el
		// Extractor no produce ninguno: la pérdida está en el Extractor, que
		// con .where( / as / .ofType( / .value sobre un array recorta la
		// expresión como texto y la evalúa por elemento (extractor.go:146-148,
		// 299-351).
		return "server bug: fhirpath yields values (raw) and the Extractor per-element evaluation loses them"
	}
	return ""
}

// unsupportedTokenFromRaw: el parámetro es token, searchindex reporta en
// Unsupported un tipo de valor para su URL, ese es el tipo de un valor de
// raw, y cada token de server sale de un objeto de raw con ese system y ese
// code.
func unsupportedTokenFromRaw(c cmpCtx, e *searchindex.Extractor, o oldLine) bool {
	if c.sp.Type != "token" {
		return false
	}
	reported := false
	for _, u := range e.Unsupported() {
		if u.URL == c.sp.URL && u.ValueType != "" && rawHasChoiceOf(c, u.ValueType) {
			reported = true
		}
	}
	if !reported {
		return false
	}
	objs := rawObjects(c)
	for _, ot := range o.Tokens {
		if ot.Param != c.sp.Code {
			continue
		}
		// server no guarda display: basta system y code (tokenMatches exige
		// todos los campos).
		found := false
		for _, ob := range objs {
			found = found || (str(ob.obj, "system") == ot.System && str(ob.obj, "code") == ot.Value)
		}
		if !found {
			return false
		}
	}
	return true
}

// rawHasChoiceOf: raw no trae tipos (fhirpath sin modelo no los sabe), así
// que el tipo sale del recurso: un elemento de elección se llama con el
// nombre del tipo al final (formats.html §2.6.0.1.2), y su valor tiene que ser
// uno de raw.
func rawHasChoiceOf(c cmpCtx, typ string) bool {
	var res any
	if json.Unmarshal(c.res, &res) != nil {
		return false
	}
	var vals []any
	for _, v := range c.raw.Values {
		var x any
		if json.Unmarshal([]byte(v), &x) == nil {
			vals = append(vals, x)
		}
	}
	suffix := strings.ToUpper(typ[:1]) + typ[1:]
	var walk func(v any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if strings.HasSuffix(k, suffix) && k != suffix {
					for _, r := range vals {
						if reflect.DeepEqual(c, r) {
							return true
						}
					}
				}
				if walk(c) {
					return true
				}
			}
		case []any:
			for _, c := range x {
				if walk(c) {
					return true
				}
			}
		}
		return false
	}
	return walk(res)
}

func unsupportedFor(e *searchindex.Extractor, url, valueType string) bool {
	for _, u := range e.Unsupported() {
		if u.URL == url && u.ValueType == valueType {
			return true
		}
	}
	return false
}

// allDates: todos los tokens nuevos del parámetro son valores que fhirpath sin
// modelo tipó como Date en esta misma expresión.
func allDates(ix searchindex.Index, code string, dates []string) bool {
	if len(ix.Tokens[code]) == 0 {
		return false
	}
	set := map[string]bool{}
	for _, d := range dates {
		set[d] = true
	}
	for _, t := range ix.Tokens[code] {
		if !set[t.Code] {
			return false
		}
	}
	return true
}

// serverDefinitionDiffers: SearchParameter cuya expresión en el package núcleo
// no es la que server usa (server carga también hl7.fhir.uv.extensions). En
// R4, el núcleo trae para mothersMaidenName una URL de extensión equivocada
// (defecto registrado en el plan 001).
var serverDefinitionDiffers = map[string]bool{
	"http://hl7.org/fhir/SearchParameter/patient-extensions-Patient-mothersMaidenName": true,
}

// fromRaw: el texto s está en lo que devolvió el fhirpath de server para esta
// expresión (raw): como primitivo, o como valor de un campo de un objeto. Es
// la prueba de que el valor que solo trae searchindex es un valor real del
// recurso que el Extractor de server perdió, y no uno que searchindex inventó.
func fromRaw(c cmpCtx, s string) bool {
	q, _ := json.Marshal(s)
	for _, v := range c.raw.Values {
		if v == string(q) || strings.Contains(v, ":"+string(q)) || strings.Contains(v, ": "+string(q)) {
			return true
		}
	}
	return false
}

// rawNode: un objeto JSON de raw, con la clave bajo la que estaba (vacía en
// un resultado de la expresión) y el objeto que lo contiene.
type rawNode struct {
	key    string
	obj    map[string]any
	parent map[string]any
	pkey   string  // la clave bajo la que estaba el objeto que lo contiene
	prim   *string // un resultado primitivo de la expresión, como texto
	// isResource viene de cmpCtx; nil acepta cualquier nombre de tipo.
	isResource func(string) bool
	// contactSystem e isType vienen de cmpCtx.
	contactSystem map[string]bool
	isType        func(string) bool
}

// isSource: un objeto de raw del que puede salir un valor. Es un resultado de
// la expresión o, dentro de uno, un Coding de un CodeableConcept, o el
// concept o el reference de un CodeableReference (§3.1.1.4.10 y §3.1.1.4.12).
// Un objeto más adentro, como el type de un Identifier, no se indexa por sí
// mismo (ronda 3 del review).
func isSource(o rawNode) bool {
	switch o.key {
	case "":
		return true
	case "concept", "reference":
		return o.pkey == ""
	case "coding":
		return o.pkey == "" || o.pkey == "concept"
	}
	return false
}

// rawNodes: los objetos de raw y sus resultados primitivos, las fuentes de
// las que sale cada valor de searchindex (ronda 2 del review).
func rawNodes(c cmpCtx) []rawNode {
	var out []rawNode
	for _, o := range rawObjects(c) {
		if isSource(o) {
			out = append(out, o)
		}
	}
	for p, n := range rawPrimitives(c) {
		for ; n > 0; n-- {
			out = append(out, rawNode{prim: &p, isResource: c.isResource, contactSystem: c.contactSystem, isType: c.isType})
		}
	}
	return out
}

// rawObjects: todos los objetos de lo que devolvió el fhirpath de server, en
// cualquier profundidad.
func rawObjects(c cmpCtx) []rawNode {
	var out []rawNode
	var walk func(key, pkey string, v any, parent map[string]any)
	walk = func(key, pkey string, v any, parent map[string]any) {
		switch x := v.(type) {
		case map[string]any:
			out = append(out, rawNode{key: key, pkey: pkey, obj: x, parent: parent, isResource: c.isResource, contactSystem: c.contactSystem, isType: c.isType})
			for k, c := range x {
				walk(k, key, c, x)
			}
		case []any:
			for _, c := range x {
				walk(key, pkey, c, parent)
			}
		}
	}
	for _, v := range c.raw.Values {
		var x any
		if json.Unmarshal([]byte(v), &x) == nil {
			walk("", "", x, nil)
		}
	}
	return out
}

// stringFields: los campos de HumanName y de Address en los que busca un
// parámetro string (search.html §3.1.1.4.8).
var stringFields = []string{"family", "given", "prefix", "suffix", "text", "line", "city", "district", "state", "postalCode", "country"}

// omittedStringFields: los campos de stringFields que server no indexaba
// (HumanName.text, prefix, suffix y Address.district).
var omittedStringFields = []string{"text", "prefix", "suffix", "district"}

// stringSources: cuántas veces aparece cada texto del que puede salir un
// valor string. Es un resultado primitivo o, en un resultado objeto, un campo
// de stringFields. Otro campo, como HumanName.use, no es fuente (sospecha
// de Fable en la ronda 4, confirmada).
func stringSources(c cmpCtx) map[string]int {
	out := rawPrimitives(c)
	for text, n := range stringFieldSources(c, stringFields) {
		out[text] += n
	}
	return out
}

// stringFieldSources: cuántas veces aparece cada texto en los campos fields
// de los resultados objeto de raw (ronda 5 del review: antes, la clase de los
// elementos que server omitía los buscaba en el recurso entero).
func stringFieldSources(c cmpCtx, fields []string) map[string]int {
	out := map[string]int{}
	for _, o := range rawObjects(c) {
		if o.key != "" {
			continue
		}
		for _, f := range fields {
			switch v := o.obj[f].(type) {
			case string:
				out[v]++
			case []any:
				for _, e := range v {
					if t, ok := e.(string); ok {
						out[t]++
					}
				}
			}
		}
	}
	return out
}

// rawPrimitives: cuántas veces aparece cada resultado primitivo de la
// expresión (no los campos de un objeto), como texto.
func rawPrimitives(c cmpCtx) map[string]int {
	out := map[string]int{}
	for _, v := range c.raw.Values {
		var x any
		if json.Unmarshal([]byte(v), &x) != nil {
			continue
		}
		switch p := x.(type) {
		case string:
			out[p]++
		case bool, float64:
			out[fmt.Sprint(p)]++
		}
	}
	return out
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// tokenText: el texto que acompaña a un objeto de raw para :text
// (§3.1.1.4.10): el text del CodeableConcept que contiene a un Coding, el
// type.text de un Identifier o el text del objeto mismo.
func tokenText(o rawNode) string {
	if o.key == "coding" && o.parent != nil {
		return str(o.parent, "text")
	}
	if typ, ok := o.obj["type"].(map[string]any); ok {
		return str(typ, "text")
	}
	return str(o.obj, "text")
}

// hasIndexableCoding: el objeto trae un Coding que produce un token: con
// system, code o display (ADR-001, addCoding).
func hasIndexableCoding(m map[string]any) bool {
	cs, _ := m["coding"].([]any)
	for _, c := range cs {
		if cm, ok := c.(map[string]any); ok && (str(cm, "system") != "" || str(cm, "code") != "" || str(cm, "display") != "") {
			return true
		}
	}
	return false
}

// tokenMatches: el token t puede salir del objeto o, con todos sus campos
// asociados al mismo objeto: system y code (o value), display y el texto
// de su contexto (hallazgo 1 de Codex en la ronda adversarial, y hallazgo 2
// de la ronda 1 del review: antes bastaba que el texto estuviera en raw).
func tokenMatches(o rawNode, t searchindex.Token) bool {
	if !kindFits(o, t.Kind) {
		return false
	}
	if o.prim != nil {
		// Un primitivo (code, boolean, string…): el resultado mismo.
		return t.System == "" && t.Display == "" && t.Text == "" && len(t.Types) == 0 && t.Code == *o.prim
	}
	if t.Kind == "ContactPoint" {
		// DESIGN §7: el token de ContactPoint es solo value, sin system
		// (§3.1.1.4.10).
		return t.System == "" && t.Display == "" && t.Text == "" && len(t.Types) == 0 && t.Code != "" && t.Code == str(o.obj, "value")
	}
	code := str(o.obj, "code")
	if code == "" {
		code = str(o.obj, "value")
	}
	if str(o.obj, "system") != t.System || code != t.Code {
		return false
	}
	if t.Display != str(o.obj, "display") || t.Text != tokenText(o) {
		return false
	}
	if !sameTypes(o.obj, t.Types) {
		return false
	}
	if t.System == "" && t.Code == "" {
		// Sin clave: un Coding con display, o un concepto o un Identifier
		// con texto y sin Coding con clave.
		// ADR-001: el texto del CodeableConcept da su propio token solo si
		// ningún Coding produce uno, y un Coding con display también lo
		// produce (ronda 5 del review).
		return (t.Display != "" || t.Text != "") && !hasIndexableCoding(o.obj)
	}
	return true
}

// kindFits: Token.Kind es el tipo del resultado de la expresión (index.go).
// raw, sin modelo, no lo trae, pero su estructura lo acota (ronda 4 del
// review):
//   - un primitivo tiene un tipo primitivo del modelo, que en FHIR empieza
//     con minúscula;
//   - un Coding bajo un resultado es de un CodeableConcept, y bajo concept,
//     de un CodeableReference, igual que el concept mismo;
//   - un resultado con code es un Coding;
//   - uno con coding o solo text es un CodeableConcept;
//   - uno con value es un Identifier o un ContactPoint. ContactPoint.system,
//     si está, es uno de los códigos de su binding requerido
//     (contactSystem; ronda 5 del review: un system sin «:» no bastaba), y
//     ContactPoint no tiene type ni assigner; Identifier no tiene rank.
func kindFits(o rawNode, kind string) bool {
	if o.prim != nil {
		// Ronda 5 del review: además, un tipo que el modelo conoce.
		return kind != "" && unicode.IsLower(rune(kind[0])) && (o.isType == nil || o.isType(kind))
	}
	switch {
	case o.key == "coding" && o.pkey == "":
		return kind == "CodeableConcept"
	case o.key == "coding" && o.pkey == "concept", o.key == "concept" && o.pkey == "":
		return kind == "CodeableReference"
	case o.key != "":
		return false
	}
	has := func(k string) bool { _, ok := o.obj[k]; return ok }
	// Ronda 5 del review: Coding, Identifier y ContactPoint no tienen text;
	// CodeableConcept, Identifier y ContactPoint no tienen display.
	switch kind {
	case "Coding":
		return !has("value") && !has("coding") && !has("text")
	case "CodeableConcept":
		return !has("code") && !has("value") && !has("system") && !has("display")
	case "Identifier":
		return !has("code") && !has("coding") && !has("rank") && !has("text") && !has("display")
	case "ContactPoint":
		return !has("code") && !has("coding") && !has("type") && !has("assigner") && !has("text") && !has("display") && (!has("system") || o.contactSystem[str(o.obj, "system")])
	}
	return false
}

// knownType: un tipo que el modelo conoce (ParentType no es vacío en ningún
// tipo de FHIR: Element, DataType o PrimitiveType en la raíz).
func knownType(m fhirpath.Model) func(string) bool {
	return func(t string) bool { return m.ParentType(t) != "" }
}

// contactPointSystems: los códigos que admite ContactPoint.system en la
// versión del package núcleo core. Se siguen la definición del elemento, su
// binding requerido y el ValueSet hasta los CodeSystem que incluye (ronda 5
// del review), sin escribir los códigos en el test.
func contactPointSystems(t testing.TB, core string) map[string]bool {
	t.Helper()
	sd := packageResource(t, core, "StructureDefinition", "http://hl7.org/fhir/StructureDefinition/ContactPoint")
	var def struct {
		Snapshot struct {
			Element []struct {
				Path    string
				Binding struct{ Strength, ValueSet string }
			}
		}
	}
	if err := json.Unmarshal(sd, &def); err != nil {
		t.Fatal(err)
	}
	var vsURL string
	for _, el := range def.Snapshot.Element {
		if el.Path == "ContactPoint.system" && el.Binding.Strength == "required" {
			vsURL, _, _ = strings.Cut(el.Binding.ValueSet, "|")
		}
	}
	if vsURL == "" {
		t.Fatalf("%s: ContactPoint.system has no required binding", core)
	}
	var vs struct {
		Compose struct{ Include []struct{ System string } }
	}
	if err := json.Unmarshal(packageResource(t, core, "ValueSet", vsURL), &vs); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, inc := range vs.Compose.Include {
		var cs struct{ Concept []struct{ Code string } }
		if err := json.Unmarshal(packageResource(t, core, "CodeSystem", inc.System), &cs); err != nil {
			t.Fatal(err)
		}
		for _, c := range cs.Concept {
			out[c.Code] = true
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: no codes for ContactPoint.system", core)
	}
	return out
}

// packageResource: el recurso de un package .tgz con ese resourceType y url.
func packageResource(t testing.TB, tgz, resourceType, url string) []byte {
	t.Helper()
	f, err := os.Open(tgz)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	prefix := "package/" + resourceType + "-"
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(h.Name, prefix) || !strings.HasSuffix(h.Name, ".json") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		var head struct{ ResourceType, URL string }
		if json.Unmarshal(raw, &head) == nil && head.ResourceType == resourceType && head.URL == url {
			return raw
		}
	}
	t.Fatalf("%s: no %s %s", tgz, resourceType, url)
	return nil
}

// sameTypes: los Types del token son exactamente los Coding con clave de
// type.coding del mismo objeto, como multiconjunto (:of-type, §3.1.1.4.10;
// rondas 2 y 3 del review); un objeto sin type.coding no da Types.
func sameTypes(obj map[string]any, types []searchindex.TokenType) bool {
	var codings []rawNode
	if typ, ok := obj["type"].(map[string]any); ok {
		cs, _ := typ["coding"].([]any)
		for _, c := range cs {
			if cm, ok := c.(map[string]any); ok && (str(cm, "system") != "" || str(cm, "code") != "") {
				codings = append(codings, rawNode{key: "coding", obj: cm, parent: typ})
			}
		}
	}
	match := func(o rawNode, tt searchindex.TokenType) bool {
		return str(o.obj, "system") == tt.System && str(o.obj, "code") == tt.Code
	}
	return len(codings) == len(types) && consume(codings, types, match)
}

// literalRef: una referencia literal según la ADR-002 sobre references.html
// §2.3.0.2: [base/]Type/id[/_history/version], con el tipo como nombre de
// recurso y el id según su gramática (datatypes.html, id). La base es http o
// https con cualquier ruta: la expresión regular de §2.3.0.2 dice cuándo una
// referencia es coherente con una API FHIR, no que las demás no lo sean
// (ADR-002, ronda 4 del review).
var literalRef = regexp.MustCompile(`^(https?://[^/?#]+(?:/[^/?#]+)*/)?([A-Z][A-Za-z]+)/([A-Za-z0-9\-.]{1,64})(/_history/([A-Za-z0-9\-.]{1,64}))?$`)

// idGrammar: la gramática de id (datatypes.html, id).
var idGrammar = regexp.MustCompile(`^[A-Za-z0-9\-.]{1,64}$`)

// uriScheme: un texto con esquema (RFC 3986), como mailto:, es una URI
// absoluta aunque no traiga «//».
var uriScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.\-]*:`)

// refCandidates: las referencias que puede dar una fuente de raw, leídas
// según la ADR-002 y la especificación, sin el parser de searchindex (plan
// 001f §6, «Rediseño tras la ronda 3»). Un objeto Reference tiene una sola
// lectura; un primitivo, la literal y la de canonical.
func refCandidates(o rawNode) []searchindex.Reference {
	isResource := o.isResource
	if isResource == nil {
		isResource = func(string) bool { return true }
	}
	if o.prim != nil {
		text := *o.prim
		url, version, _ := strings.Cut(text, "|")
		return []searchindex.Reference{
			// Un canonical (§3.1.1.4.13): url|version.
			{Kind: searchindex.KindCanonical, URL: url, Version: version},
			readReference(text, "", isResource),
		}
	}
	if rt := str(o.obj, "resourceType"); rt != "" && isResource(rt) {
		// §3.1.1.4.12: un elemento de tipo Resource.
		return []searchindex.Reference{{Kind: searchindex.KindResource, Type: rt, ID: str(o.obj, "id")}}
	}
	ref, refOK := o.obj["reference"].(string)
	ident, _ := o.obj["identifier"].(map[string]any)
	var r searchindex.Reference
	switch {
	case refOK:
		r = readReference(ref, str(o.obj, "type"), isResource)
	case str(ident, "system") != "" || str(ident, "value") != "":
		r = searchindex.Reference{Kind: searchindex.KindLogical}
		if t := str(o.obj, "type"); isResource(t) {
			r.Type = t
		}
	default:
		return nil
	}
	r.IdentifierSystem, r.IdentifierValue = str(ident, "system"), str(ident, "value")
	return []searchindex.Reference{r}
}

// readReference: la lectura de un texto de referencia según la ADR-002.
// rtype es Reference.type: completa Type solo si es un tipo de recurso del
// modelo y la lectura no trae uno, y nunca en contained ni unknown
// (references.html §2.3.0.1).
func readReference(text, rtype string, isResource func(string) bool) searchindex.Reference {
	r := searchindex.Reference{URL: text, Kind: searchindex.KindUnknown}
	m := literalRef.FindStringSubmatch(text)
	literal := m != nil && isResource(m[2])
	switch {
	case strings.HasPrefix(text, "#"):
		// references.html §2.3.0.8: «#» es el contenedor y «#id», un recurso
		// contenido, con un id según su gramática; si no, unknown (ADR-002).
		if id := text[1:]; id == "" || idGrammar.MatchString(id) {
			return searchindex.Reference{Kind: searchindex.KindContained, URL: text, ID: id}
		}
		return r
	case strings.HasPrefix(text, "urn:uuid:"), strings.HasPrefix(text, "urn:oid:"):
		// bundle.html §3.3.1.4.2: solo urn:uuid y urn:oid; otro urn es una
		// URI absoluta.
		r.Kind = searchindex.KindURN
	case strings.ContainsAny(text, "?#"):
		// ADR-002: una condicional, o una URL con consulta o fragmento, no
		// es una referencia literal.
		return r
	case strings.Contains(text, "://"):
		r.Kind = searchindex.KindAbsolute
		if literal && m[1] != "" {
			r.Type, r.ID, r.Version = m[2], m[3], m[5]
		}
	case literal && m[1] == "":
		r.Kind, r.Type, r.ID, r.Version = searchindex.KindRelative, m[2], m[3], m[5]
	case uriScheme.MatchString(text):
		r.Kind = searchindex.KindAbsolute
	}
	if r.Kind != searchindex.KindUnknown && r.Type == "" && rtype != "" && isResource(rtype) {
		r.Type = rtype
	}
	return r
}

func refMatches(o rawNode, r searchindex.Reference) bool {
	for _, cand := range refCandidates(o) {
		if cand == r {
			return true
		}
	}
	return false
}

func refSources(objs []rawNode, r searchindex.Reference) int {
	n := 0
	for _, o := range objs {
		if refMatches(o, r) {
			n++
		}
	}
	return n
}

// consume asigna cada valor a un objeto de raw distinto del que puede salir,
// con un emparejamiento bipartito (caminos de aumento): una asignación
// golosa podía dar el único objeto de un valor a otro que tenía más (ronda
// 2 del review). Falla si no hay asignación para todos.
func consume[T any](objs []rawNode, vals []T, matches func(rawNode, T) bool) bool {
	owner := make([]int, len(objs))
	for i := range owner {
		owner[i] = -1
	}
	var try func(v int, seen []bool) bool
	try = func(v int, seen []bool) bool {
		for i, o := range objs {
			if seen[i] || !matches(o, vals[v]) {
				continue
			}
			seen[i] = true
			if owner[i] < 0 || try(owner[i], seen) {
				owner[i] = v
				return true
			}
		}
		return false
	}
	for v := range vals {
		if !try(v, make([]bool, len(objs))) {
			return false
		}
	}
	return true
}

// provenFromRaw: la única verificación del lado de searchindex (plan 001f
// §6, «Rediseño tras la ronda 3»). Cada valor token y reference del
// parámetro es igual, en todos sus campos, a la lectura de una fuente
// distinta: un objeto o un primitivo de raw y, si la expresión usa
// resolve(), un objeto Reference versionado del recurso: resolve() en server
// toma _history como el tipo y where(resolve() is X) lo deja fuera de raw.
// Devuelve el primer valor sin fuente, o vacío.
func provenFromRaw(c cmpCtx, toks []searchindex.Token, refs []searchindex.Reference) string {
	nodes := append(rawNodes(c), resolvedSources(c)...)
	if !consume(nodes, toks, tokenMatches) {
		return fmt.Sprintf("searchindex tokens without a distinct source in raw: %+v", unmatched(nodes, toks, tokenMatches))
	}
	if !consume(nodes, refs, refMatches) {
		return fmt.Sprintf("searchindex references without a distinct source in raw: %+v", unmatched(nodes, refs, refMatches))
	}
	return ""
}

// resolveBranch: una rama de la unión que es exactamente
// Tipo.ruta.where(resolve() is X). Las expresiones con resolve() de R4, R4B y
// R5 tienen esa forma (ronda 4 del review). Una rama con algo más, como otro
// where después, no rescata nada y su valor queda sin explicar (ronda 5).
var resolveBranch = regexp.MustCompile(`^([A-Za-z]+)((?:\.[A-Za-z]+)+)\.where\(resolve\(\) is ([A-Za-z]+)\)$`)

// resolvedSources: las referencias versionadas que where(resolve() is X) deja
// fuera de raw, porque el resolvedor de server toma _history como el tipo.
// Solo cuentan las que están en la ruta de una rama para este tipo de
// recurso y cuya lectura tiene el tipo X. Una que raw ya trae no se agrega
// otra vez: la unión de FHIRPath no repite valores (ronda 4 del review).
func resolvedSources(c cmpCtx) []rawNode {
	if !strings.Contains(c.sp.Expression, "resolve()") || len(c.res) == 0 {
		return nil
	}
	var res map[string]any
	if json.Unmarshal(c.res, &res) != nil {
		return nil
	}
	// Lo que raw ya trae se descuenta por el objeto completo, no por su URL:
	// dos Reference con la misma URL y distinto identifier son distintas
	// (ronda 5 del review).
	inRaw := map[string]int{}
	for _, o := range rawObjects(c) {
		if o.key == "" {
			inRaw[canonicalJSON(o.obj)]++
		}
	}
	// La misma ocurrencia del recurso, alcanzada por dos ramas, es una sola
	// fuente: la unión de FHIRPath no repite valores (ronda 5 del review).
	seen := map[uintptr]bool{}
	var out []rawNode
	for _, branch := range strings.Split(c.sp.Expression, "|") {
		m := resolveBranch.FindStringSubmatch(strings.TrimSpace(branch))
		if m == nil || m[1] != str(res, "resourceType") {
			continue
		}
		for _, obj := range followPath(res, strings.Split(m[2][1:], ".")) {
			ref, _ := obj["reference"].(string)
			o := rawNode{obj: obj, isResource: c.isResource}
			id := reflect.ValueOf(obj).Pointer()
			if !strings.Contains(ref, "/_history/") || seen[id] {
				continue
			}
			if cs := refCandidates(o); len(cs) != 1 || cs[0].Type != m[3] {
				continue
			}
			seen[id] = true
			if key := canonicalJSON(obj); inRaw[key] > 0 {
				inRaw[key]--
				continue
			}
			out = append(out, o)
		}
	}
	return out
}

// canonicalJSON: el objeto como JSON con las claves ordenadas, para comparar
// dos objetos por todo su valor.
func canonicalJSON(m map[string]any) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// followPath: los objetos a los que llega la ruta desde v, aplanando los
// arreglos como FHIRPath.
func followPath(v any, path []string) []map[string]any {
	switch x := v.(type) {
	case []any:
		var out []map[string]any
		for _, e := range x {
			out = append(out, followPath(e, path)...)
		}
		return out
	case map[string]any:
		if len(path) == 0 {
			return []map[string]any{x}
		}
		return followPath(x[path[0]], path[1:])
	}
	return nil
}

// unmatched: los valores sin ninguna fuente o, si todos tienen alguna, todos
// (falta una asignación sin repetir fuentes).
func unmatched[T any](nodes []rawNode, vals []T, matches func(rawNode, T) bool) []T {
	var out []T
	for _, v := range vals {
		found := false
		for _, o := range nodes {
			found = found || matches(o, v)
		}
		if !found {
			out = append(out, v)
		}
	}
	if out == nil {
		return vals
	}
	return out
}

// allFromRaw: todos los valores de searchindex para el parámetro salen de
// raw: los token y reference por provenFromRaw; los string, de stringSources
// y con la normalización del oráculo; los uri, de un resultado primitivo.
// Ninguna fuente se usa dos veces.
func allFromRaw(c cmpCtx, ix searchindex.Index) bool {
	code := c.sp.Code
	if provenFromRaw(c, ix.Tokens[code], ix.References[code]) != "" {
		return false
	}
	texts := stringSources(c)
	for _, s := range ix.Strings[code] {
		if texts[s.Exact] == 0 || s.Normalized != oracleNormalize(s.Exact) {
			return false
		}
		texts[s.Exact]--
	}
	prims := rawPrimitives(c)
	for _, u := range ix.URIs[code] {
		if prims[u] == 0 {
			return false
		}
		prims[u]--
	}
	return true
}

func unionLoss(c cmpCtx, oldN int) bool {
	return c.raw.Error == "" && c.raw.Count > oldN && strings.Contains(c.sp.Expression, " | ") && perElementTrigger(c.sp.Expression)
}

const classUnion = "server bug: fhirpath yields values (raw) and per-element evaluation loses a union branch"
const classDate = "server bug: without a model fhirpath types the value as Date (raw) and the Extractor drops it"

func perElementTrigger(expr string) bool {
	for _, s := range []string{".ofType(", " as ", ".where(", ".value"} {
		if strings.Contains(expr, s) {
			return true
		}
	}
	return false
}

// --- token ------------------------------------------------------------------

// combinedText: server guardaba en Text CodeableConcept.text y Coding.display
// juntos; searchindex los separa.
func combinedText(t searchindex.Token) string {
	switch {
	case t.Text != "" && t.Display != "":
		return t.Text + " " + t.Display
	case t.Display != "":
		return t.Display
	}
	return t.Text
}

// Clases de los tokens sin system ni code (plan 001f §1.2). Cada una se
// verifica en raw: el objeto del que sale el token existe y no trae ni
// system ni code.
const (
	classTextOnlyCC       = "text-only CodeableConcept token, for :text (DESIGN §7)"
	classDisplayOnly      = "display-only Coding token, for :text (spec §3.1.1.4.10: Coding.display; DESIGN §7)"
	classIdentifierText   = "Identifier with only type.text, token for :text (spec §3.1.1.4.10: Identifier.type.text; DESIGN §7)"
	classEmptyServerToken = "server token with no system and no code from a Coding that has neither (nothing to search; DESIGN §7)"
)

// noKey: el objeto no trae ni system ni code (ni value, en un Identifier).
func noKey(m map[string]any) bool {
	return str(m, "system") == "" && str(m, "code") == "" && str(m, "value") == ""
}

// rawKeylessCodings: cuántos Coding de raw no traen ni system ni code (un
// objeto bajo «coding», o un resultado sin campos de CodeableConcept).
func rawKeylessCodings(objs []rawNode) int {
	n := 0
	for _, o := range objs {
		if !isSource(o) {
			// Ronda 4 del review: un Coding fuera de la estructura de
			// fuentes, como Identifier.type.coding, no da token.
			continue
		}
		// Un resultado de primer nivel es un Coding solo si trae algún
		// elemento propio de Coding (hallazgo 4 de Fable en la ronda 1: una
		// Quantity o una Reference contaban).
		_, version := o.obj["version"]
		_, display := o.obj["display"]
		_, selected := o.obj["userSelected"]
		if (o.key == "coding" || (o.key == "" && (version || display || selected))) && str(o.obj, "system") == "" && str(o.obj, "code") == "" {
			n++
		}
	}
	return n
}

// compareKeyless empareja, como multiconjunto de texto, los tokens sin system
// ni code de los dos lados; antes se emparejaban por posición y uno vacío de
// server tomaba el lugar del que tenía texto (hallazgo 3, F, de la ronda
// adversarial).
func compareKeyless(c cmpCtx, old []oldToken, got []searchindex.Token) {
	objs := rawObjects(c)
	pending := map[string]int{}
	for _, ot := range old {
		pending[ot.Text]++
	}
	for _, nt := range got {
		if pending[combinedText(nt)] > 0 {
			pending[combinedText(nt)]--
			continue
		}
		// provenFromRaw ya probó la fuente de cada token; aquí solo se
		// etiqueta.
		switch {
		case nt.Kind == "CodeableConcept" && nt.Display == "" && nt.Text != "":
			c.d.add(classTextOnlyCC, "")
		case nt.Kind == "Coding" && nt.Display != "":
			c.d.add(classDisplayOnly, "")
		case nt.Kind == "Identifier" && nt.Text != "":
			c.d.add(classIdentifierText, "")
		case nt.Kind == "CodeableReference":
			c.d.add("token CodeableReference.concept (plan 001 §2.3)", "")
		default:
			c.d.add("", fmt.Sprintf("%s: keyless token only in searchindex %+v", c.where, nt))
		}
	}
	keyless := rawKeylessCodings(objs)
	for text, n := range pending {
		for ; n > 0; n-- {
			if text == "" && keyless > 0 {
				keyless--
				c.d.add(classEmptyServerToken, "")
				continue
			}
			c.d.add("", fmt.Sprintf("%s: keyless token only in server, Text %q", c.where, text))
		}
	}
}

func compareTokens(c cmpCtx, old []oldToken, got []searchindex.Token) {
	// Antes de comparar con server, cada token de searchindex tiene su
	// fuente en raw; las clases de abajo solo etiquetan.
	if why := provenFromRaw(c, got, nil); why != "" {
		c.d.add("", c.where+": "+why)
		return
	}
	keylessOld := filter(old, func(t oldToken) bool { return t.System == "" && t.Value == "" })
	keylessNew := filter(got, func(t searchindex.Token) bool { return t.System == "" && t.Code == "" })
	compareKeyless(c, keylessOld, keylessNew)
	old = filter(old, func(t oldToken) bool { return t.System != "" || t.Value != "" })
	got = filter(got, func(t searchindex.Token) bool { return t.System != "" || t.Code != "" })
	oldBy, oldKeys := groupBy(old, func(t oldToken) string { return t.System + "|" + t.Value })
	newBy, newKeys := groupBy(got, func(t searchindex.Token) string { return t.System + "|" + t.Code })
	dates := map[string]bool{}
	for _, d := range c.raw.Dates {
		dates[d] = true
	}
	contact := map[string]int{} // valores de ContactPoint nuevos, para emparejar con system=phone…
	for _, k := range newKeys {
		ns, olds := newBy[k], oldBy[k]
		for i, nt := range ns {
			if i < len(olds) {
				compareTokenFields(c, olds[i], nt)
				continue
			}
			switch {
			case nt.Kind == "ContactPoint" && nt.System == "":
				contact[nt.Code]++
				c.d.add("ContactPoint token without system (spec §3.1.1.4.10; DESIGN §7)", "")
			case dates[nt.Code]:
				c.d.add(classDate, "")
			case nt.Code == "" && nt.System != "" && (nt.Kind == "Coding" || nt.Kind == "Identifier" || nt.Kind == "CodeableConcept"):
				c.d.add("Coding or Identifier token without code or value, for system| (plan 001 §2.3)", "")
			case nt.Kind == "CodeableReference":
				c.d.add("token CodeableReference.concept (plan 001 §2.3)", "")
			case unionLoss(c, len(old)) && fromRaw(c, nt.Code):
				c.d.add(classUnion, "")
			default:
				c.d.add("", fmt.Sprintf("%s: token only in searchindex %q %+v", c.where, k, nt))
			}
		}
	}
	for _, k := range oldKeys {
		olds, ns := oldBy[k], newBy[k]
		for i := len(ns); i < len(olds); i++ {
			ot := olds[i]
			switch {
			case ot.System != "" && contact[ot.Value] > 0:
				contact[ot.Value]-- // la contraparte de un ContactPoint, contada arriba
			case ot.Value == "" && hasDateFor(newBy, ot.System, dates):
				// el code tipado como Date quedó vacío en server; la contraparte está arriba
			default:
				c.d.add("", fmt.Sprintf("%s: token only in server %q %+v", c.where, k, ot))
			}
		}
	}
	// Cada ContactPoint sin sistema tiene que haber emparejado con el de
	// server (system=phone|email…, mismo valor).
	for v, n := range contact {
		if n > 0 {
			c.d.add("", fmt.Sprintf("%s: ContactPoint %q only in searchindex, with no server counterpart", c.where, v))
		}
	}
}

func hasDateFor(newBy map[string][]searchindex.Token, system string, dates map[string]bool) bool {
	for k := range newBy {
		if s, code, _ := strings.Cut(k, "|"); s == system && dates[code] {
			return true
		}
	}
	return false
}

// compareTokenFields compara un token que ambos tienen: Text, e
// Identifier.type para :of-type.
func compareTokenFields(c cmpCtx, ot oldToken, nt searchindex.Token) {
	if ot.Text != combinedText(nt) {
		// provenFromRaw ya probó que el texto es el type.text del mismo
		// Identifier de raw.
		if nt.Kind == "Identifier" && ot.Text == "" && nt.Text != "" {
			c.d.add("Identifier.type.text token for :text (spec §3.1.1.4.10)", "")
		} else {
			c.d.add("", fmt.Sprintf("%s: Text differs for %s|%s: server %q, searchindex %+v", c.where, nt.System, nt.Code, ot.Text, nt))
		}
	}
	switch {
	case ot.TypeCode != "" || ot.TypeSystem != "":
		if len(nt.Types) == 0 || nt.Types[0].System != ot.TypeSystem || nt.Types[0].Code != ot.TypeCode {
			c.d.add("", fmt.Sprintf("%s: Identifier.type differs: server %s|%s, searchindex %+v", c.where, ot.TypeSystem, ot.TypeCode, nt.Types))
		} else if len(nt.Types) > 1 {
			c.d.add("Identifier token with every type.coding, not just the first (spec :of-type)", "")
		}
	case len(nt.Types) > 0:
		c.d.add("", fmt.Sprintf("%s: Identifier.type only in searchindex %+v", c.where, nt.Types))
	}
}

// --- string -----------------------------------------------------------------

// oracleNormalize es una implementación independiente de la regla de R4
// §3.1.1.4.8 (sin acentos ni mayúsculas; los espacios colapsados son decisión
// del plan 001), con la cadena estándar de x/text, para verificar
// NormalizeString valor por valor.
func oracleNormalize(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), runes.Remove(runes.In(unicode.Mc)), runes.Remove(runes.In(unicode.Me)))
	out, _, _ := transform.String(t, strings.ToValidUTF8(s, "�"))
	return strings.Join(strings.Fields(strings.ToLower(out)), " ")
}

func compareStrings(c cmpCtx, old []oldString, got []searchindex.String) {
	oldBy, oldKeys := groupBy(old, func(x oldString) string { return x.Original })
	newBy, newKeys := groupBy(got, func(x searchindex.String) string { return x.Exact })
	var omitted, sources, dates map[string]int
	for _, k := range newKeys {
		ns, ol := newBy[k], oldBy[k]
		for i, s := range ns {
			if want := oracleNormalize(s.Exact); s.Normalized != want {
				c.d.add("", fmt.Sprintf("%s: NormalizeString(%q) = %q, oracle gives %q", c.where, s.Exact, s.Normalized, want))
				continue
			}
			if i < len(ol) {
				if ol[i].Normalized != s.Normalized {
					c.d.add("string normalized without accents and with collapsed spaces (spec §3.1.1.4.8; DESIGN §7)", "")
				}
				continue
			}
			if omitted == nil {
				// Las dos clases consumen la misma fuente de raw: un texto
				// no explica dos valores (ronda 5 del review; antes, la
				// clase de los elementos omitidos miraba el recurso entero).
				omitted = stringFieldSources(c, omittedStringFields)
				sources = stringSources(c)
				// Una fuente ya emparejada con un valor de server no explica
				// otro (ronda 5 del review).
				for k, ns := range newBy {
					sources[k] -= min(len(ns), len(oldBy[k]))
				}
				dates = map[string]int{}
				for _, d := range c.raw.Dates {
					dates[d]++
				}
			}
			if dates[s.Exact] > 0 {
				dates[s.Exact]--
				c.d.add(classDate, "")
			} else if unionLoss(c, len(old)) && sources[s.Exact] > 0 {
				sources[s.Exact]--
				c.d.add(classUnion, "")
			} else if omitted[s.Exact] > 0 && sources[s.Exact] > 0 {
				omitted[s.Exact]--
				sources[s.Exact]--
				c.d.add("string from a string-typed element server skipped (HumanName.text, prefix, suffix, Address.district; spec §3.1.1.4.8)", "")
			} else {
				c.d.add("", fmt.Sprintf("%s: string only in searchindex %q", c.where, s.Exact))
			}
		}
	}
	for _, k := range oldKeys {
		for i := len(newBy[k]); i < len(oldBy[k]); i++ {
			c.d.add("", fmt.Sprintf("%s: string only in server %q", c.where, k))
		}
	}
}

func inDates(dates []string, v string) bool {
	for _, d := range dates {
		if d == v {
			return true
		}
	}
	return false
}

func compareURIs(c cmpCtx, o oldLine, got []string) {
	count := map[string]int{}
	for _, u := range o.URIs {
		if u.Param == c.sp.Code {
			count[u.Value]++
		}
	}
	for _, u := range got {
		count[u]--
	}
	for k, n := range count {
		for ; n > 0; n-- {
			c.d.add("", fmt.Sprintf("%s: uri only in server %q", c.where, k))
		}
		for ; n < 0; n++ {
			c.d.add("", fmt.Sprintf("%s: uri only in searchindex %q", c.where, k))
		}
	}
}

// --- reference --------------------------------------------------------------

// fullURL: el texto original de la referencia, como lo guardaba server (un
// canonical con su |versión).
func fullURL(r searchindex.Reference) string {
	if r.Kind == searchindex.KindCanonical && r.Version != "" {
		return r.URL + "|" + r.Version
	}
	return r.URL
}

func compareReferences(c cmpCtx, old []oldRef, got []searchindex.Reference) {
	if why := provenFromRaw(c, nil, got); why != "" {
		c.d.add("", c.where+": "+why)
		return
	}
	oldBy, oldKeys := groupBy(old, func(r oldRef) string { return r.URL })
	newBy, newKeys := groupBy(got, fullURL)
	for _, k := range newKeys {
		ns, olds := newBy[k], oldBy[k]
		for i, nr := range ns {
			if i < len(olds) {
				compareRefFields(c, olds[i], nr)
				continue
			}
			switch {
			case nr.Kind == searchindex.KindResource:
				c.d.add("reference on an element of type Resource (spec §3.1.1.4.12)", "")
			case nr.Version != "" && strings.Contains(nr.URL, "/_history/") && strings.Contains(c.sp.Expression, "resolve()"):
				// El resolvedor de server toma _history como tipo
				// (extractor.go:830-846), así que where(resolve() is X) excluye
				// la referencia versionada.
				c.d.add("server bug: resolve() takes _history as the type and where(resolve() is X) drops the versioned reference", "")
			case unionLoss(c, len(old)) && fromRaw(c, fullURL(nr)):
				c.d.add(classUnion, "")
			case codeableReferenceSource(c, nr):
				c.d.add("server bug: CodeableReference.reference is an object and the Extractor reads it as a string (extractReference)", "")
			default:
				c.d.add("", fmt.Sprintf("%s: reference only in searchindex %q %+v", c.where, k, nr))
			}
		}
	}
	for _, k := range oldKeys {
		for i := len(newBy[k]); i < len(oldBy[k]); i++ {
			c.d.add("", fmt.Sprintf("%s: reference only in server %+v", c.where, oldBy[k][i]))
		}
	}
}

// codeableReferenceSource: raw trae un CodeableReference cuyo reference (un
// objeto Reference) es nr, campo por campo. server espera un texto en
// reference y lo descarta (hallazgo 10 de la ronda adversarial; R4B).
func codeableReferenceSource(c cmpCtx, nr searchindex.Reference) bool {
	for _, o := range rawObjects(c) {
		if ref, ok := o.obj["reference"].(map[string]any); ok && refSources([]rawNode{{key: "reference", obj: ref, parent: o.obj, isResource: o.isResource}}, nr) > 0 {
			return true
		}
	}
	return false
}

// compareRefFields compara la misma referencia (el mismo texto): cada
// diferencia de Type/ID tiene que ser una corrección con su regla verificada.
func compareRefFields(c cmpCtx, or oldRef, nr searchindex.Reference) {
	if or.IdentifierSystem == nr.IdentifierSystem && or.IdentifierValue == "" && inDates(c.raw.Dates, nr.IdentifierValue) {
		c.d.add(classDate, "") // server: Reference.identifier.value tipado como Date, vacío
		or.IdentifierValue = nr.IdentifierValue
	}
	if or.IdentifierSystem != nr.IdentifierSystem || or.IdentifierValue != nr.IdentifierValue {
		c.d.add("", fmt.Sprintf("%s: identifier differs: server %s|%s, searchindex %+v", c.where, or.IdentifierSystem, or.IdentifierValue, nr))
		return
	}
	if or.TargetType == nr.Type && or.TargetID == nr.ID {
		// Kind y Version ya los probó provenFromRaw contra la lectura de la
		// ADR-002; inferirlos aquí otra vez contradecía esa lectura (ronda 5
		// del review).
		return
	}
	// provenFromRaw ya probó que cada referencia sale, campo por campo, de
	// una fuente distinta de raw: las clases de abajo solo etiquetan.
	switch {
	case nr.Kind == searchindex.KindURN && or.TargetType == "" && or.TargetID == "" && nr.ID == "" && nr.Type != "":
		// refSources exige que Type sea el Reference.type del mismo objeto.
		c.d.add("urn reference with Type from Reference.type; server left Type/ID empty (references.html §2.3.0.1; DESIGN §7)", "")
	case or.TargetType == "_history" && nr.Version == or.TargetID:
		c.d.add("versioned reference Type/id/_history/v (server took _history as the type: bug)", "")
	case nr.Kind == searchindex.KindCanonical && nr.Type == "" && nr.ID == "" && strings.HasSuffix(fullURL(nr), "/"+or.TargetID):
		c.d.add("canonical reference url|version without invented Type/id (spec §3.1.1.4.13)", "")
	case nr.Kind == searchindex.KindContained && or.TargetType == "" && or.TargetID == "":
		c.d.add("contained reference #id with its id", "")
	case nr.Kind == searchindex.KindLogical && or.TargetType == "" && or.TargetID == "" && nr.ID == "" && nr.Type != "":
		c.d.add("logical reference with Type from Reference.type (references.html §2.3.0.1)", "")
	case (nr.Kind == searchindex.KindAbsolute || nr.Kind == searchindex.KindURN || nr.Kind == searchindex.KindUnknown) &&
		nr.ID == "" && strings.HasSuffix(nr.URL, or.TargetType+"/"+or.TargetID):
		c.d.add("reference without invented Type/id for a URL that is not Type/id (references.html §2.3.0.1)", "")
	default:
		c.d.add("", fmt.Sprintf("%s: Type/ID differ: server %s/%s, searchindex %+v", c.where, or.TargetType, or.TargetID, nr))
	}
}
