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
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/gofhir/searchindex"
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
}

type oldLine struct {
	Name         string `json:"name"`
	ResourceType string `json:"resourceType"`
	Error        string `json:"error"`
	Tokens       []oldToken
	Strings      []oldString
	References   []oldRef
	URIs         []struct{ Param, Value string }
	Raw          map[string]rawEval `json:"raw"`
}

func readOld(t *testing.T, file string) map[string]oldLine {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]oldLine{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 256<<20)
	for sc.Scan() {
		var l oldLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		out[l.Name] = l
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type diffCount struct {
	classes     map[string]int
	unexplained []string
}

func (d *diffCount) add(class, detail string) {
	if class == "" {
		if len(d.unexplained) < 40 {
			d.unexplained = append(d.unexplained, detail)
		}
		d.classes["SIN EXPLICAR"]++
		return
	}
	d.classes[class]++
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
}

func TestDiffAgainstServerExtractor(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_SERVER_DIFF")
	if dir == "" {
		t.Skip("SEARCHINDEX_SERVER_DIFF no definido (make check-server-diff)")
	}
	commit, err := os.ReadFile(filepath.Join(dir, "server-commit"))
	if err != nil {
		t.Fatalf("falta server-commit en %s: regenerar con make check-server-diff", dir)
	}
	t.Logf("Extractor de server en el commit %s", strings.TrimSpace(string(commit)))
	// scripts/server-diff.sh pasa el HEAD actual de server: un volcado viejo
	// no puede pasar en silencio.
	if want := os.Getenv("SEARCHINDEX_SERVER_COMMIT"); want != "" && want != strings.TrimSpace(string(commit)) {
		t.Fatalf("el volcado es del commit %s y server está en %s: regenerar con make check-server-diff", strings.TrimSpace(string(commit)), want)
	}
	pkgs := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, _ := v.defs()
			e := newExtractor(t, v)
			old := readOld(t, filepath.Join(dir, strings.ToLower(v.name)+".ndjson"))
			d := &diffCount{classes: map[string]int{}}
			var compared int
			for _, ex := range readExamples(t, filepath.Join(pkgs, examplePackages[v.name])) {
				o, ok := old[ex.name]
				if !ok || o.Error != "" {
					continue
				}
				res, err := e.Extract(ex.resourceType, ex.raw, nil)
				if err != nil {
					t.Errorf("%s: %v", ex.name, err)
					continue
				}
				for _, sp := range defs.SearchParameters(ex.resourceType) {
					c := cmpCtx{d: d, where: ex.name + " " + sp.Code, sp: sp, raw: o.Raw[sp.Code], res: ex.raw}
					compared++
					if class := paramClass(c, e, o, res.Index); class != "" {
						d.add(class, "")
						continue
					}
					switch sp.Type {
					case "token":
						compareTokens(c, filter(o.Tokens, func(x oldToken) bool { return x.Param == sp.Code }), res.Index.Tokens[sp.Code])
					case "string":
						compareStrings(c, filter(o.Strings, func(x oldString) bool { return x.Param == sp.Code }), res.Index.Strings[sp.Code])
					case "uri":
						compareURIs(c, o, res.Index.URIs[sp.Code])
					case "reference":
						compareReferences(c, filter(o.References, func(x oldRef) bool { return x.Param == sp.Code }), res.Index.References[sp.Code])
					}
				}
			}
			classes := make([]string, 0, len(d.classes))
			for c := range d.classes {
				classes = append(classes, c)
			}
			sort.Strings(classes)
			t.Logf("%s: %d pares ejemplo-parámetro comparados", v.name, compared)
			for _, c := range classes {
				t.Logf("  %-80s %d", c, d.classes[c])
			}
			if len(d.unexplained) > 0 {
				t.Errorf("%d diferencias sin explicar; primeras:\n  %s", d.classes["SIN EXPLICAR"], strings.Join(d.unexplained, "\n  "))
			}
		})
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
		return "server indexaba un id como referencia vacía (R5 _in); searchindex lo reporta en Unsupported (plan 001 §2.2)"
	case oldN > 0 && newN == 0 && (c.sp.Expression == "" || serverDefinitionDiffers[c.sp.URL]):
		return "definición distinta: server carga además hl7.fhir.uv.extensions, con otra expresión para el parámetro"
	case oldN == 0 && newN > 0 && c.raw.Count > 0 && c.raw.Error == "" && allDates(ix, c.sp.Code, c.raw.Dates):
		return classDate
	case oldN == 0 && newN > 0 && c.raw.Count > 0 && c.raw.Error == "" && perElementTrigger(c.sp.Expression) && allFromRaw(c, ix):
		// El fhirpath de server, sin modelo, sí da valores (raw.Count) y el
		// Extractor no produce ninguno: la pérdida está en el Extractor, que
		// con .where( / as / .ofType( / .value sobre un array recorta la
		// expresión como texto y la evalúa por elemento (extractor.go:146-148,
		// 299-351).
		return "bug de server: fhirpath da valores (raw) y la evaluación por elemento del Extractor los pierde"
	}
	return ""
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

// allFromRaw: todos los valores de searchindex para el parámetro salen de raw.
func allFromRaw(c cmpCtx, ix searchindex.Index) bool {
	code := c.sp.Code
	for _, t := range ix.Tokens[code] {
		for _, f := range []string{t.Code, t.System, t.Text, t.Display} {
			if f != "" && !fromRaw(c, f) {
				return false
			}
		}
	}
	for _, s := range ix.Strings[code] {
		if !fromRaw(c, s.Exact) {
			return false
		}
	}
	for _, u := range ix.URIs[code] {
		if !fromRaw(c, u) {
			return false
		}
	}
	for _, r := range ix.References[code] {
		switch {
		case r.Kind == searchindex.KindResource:
			if !fromRaw(c, r.ID) {
				return false
			}
		case !fromRaw(c, fullURL(r)) && !(r.IdentifierValue != "" && fromRaw(c, r.IdentifierValue)):
			return false
		}
	}
	return true
}

// unionLoss: un valor que solo trae searchindex, en una expresión con unión
// que dispara la evaluación por elemento de server, cuando el fhirpath de
// server da más valores (raw) que su Extractor: el Extractor conserva una
// rama de la unión y pierde la otra.
func unionLoss(c cmpCtx, oldN int) bool {
	return c.raw.Error == "" && c.raw.Count > oldN && strings.Contains(c.sp.Expression, " | ") && perElementTrigger(c.sp.Expression)
}

const classUnion = "bug de server: fhirpath da valores (raw) y la evaluación por elemento pierde una rama de la unión"
const classDate = "bug de server: sin modelo, fhirpath tipa el valor como Date (raw) y el Extractor lo descarta"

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

func compareTokens(c cmpCtx, old []oldToken, got []searchindex.Token) {
	oldBy, oldKeys := groupBy(old, func(t oldToken) string { return t.System + "|" + t.Value })
	newBy, newKeys := groupBy(got, func(t searchindex.Token) string { return t.System + "|" + t.Code })
	dates := map[string]bool{}
	for _, d := range c.raw.Dates {
		dates[d] = true
	}
	contact := map[string]int{} // valores de ContactPoint nuevos, para emparejar con system=phone…
	for _, k := range newKeys {
		ns, os := newBy[k], oldBy[k]
		for i, nt := range ns {
			if i < len(os) {
				compareTokenFields(c, os[i], nt)
				continue
			}
			switch {
			case nt.Kind == "ContactPoint" && nt.System == "":
				contact[nt.Code]++
				c.d.add("token ContactPoint sin sistema (spec §3.1.1.4.10; DESIGN §7)", "")
			case dates[nt.Code]:
				c.d.add(classDate, "")
			case nt.Code == "" && nt.System == "" && nt.Text != "" && nt.Kind == "CodeableConcept":
				c.d.add("token CodeableConcept solo con text, para :text (DESIGN §7)", "")
			case nt.Code == "" && nt.System != "" && (nt.Kind == "Coding" || nt.Kind == "Identifier" || nt.Kind == "CodeableConcept"):
				c.d.add("token Coding o Identifier sin código o valor, para system| (plan 001 §2.3)", "")
			case nt.Kind == "CodeableReference":
				c.d.add("token CodeableReference.concept (plan 001 §2.3)", "")
			case unionLoss(c, len(old)) && fromRaw(c, nt.Code):
				c.d.add(classUnion, "")
			default:
				c.d.add("", fmt.Sprintf("%s: token solo en searchindex %q %+v", c.where, k, nt))
			}
		}
	}
	for _, k := range oldKeys {
		os, ns := oldBy[k], newBy[k]
		for i := len(ns); i < len(os); i++ {
			ot := os[i]
			switch {
			case ot.System != "" && contact[ot.Value] > 0:
				contact[ot.Value]-- // la contraparte de un ContactPoint, contada arriba
			case ot.Value == "" && hasDateFor(newBy, ot.System, dates):
				// el code tipado como Date quedó vacío en server; la contraparte está arriba
			default:
				c.d.add("", fmt.Sprintf("%s: token solo en server %q %+v", c.where, k, ot))
			}
		}
	}
	// Cada ContactPoint sin sistema tiene que haber emparejado con el de
	// server (system=phone|email…, mismo valor).
	for v, n := range contact {
		if n > 0 {
			c.d.add("", fmt.Sprintf("%s: ContactPoint %q solo en searchindex, sin contraparte en server", c.where, v))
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
		if nt.Kind == "Identifier" && ot.Text == "" && nt.Text != "" {
			c.d.add("token Identifier.type.text para :text (spec §3.1.1.4.10)", "")
		} else {
			c.d.add("", fmt.Sprintf("%s: Text distinto en %s|%s: server %q, searchindex %+v", c.where, nt.System, nt.Code, ot.Text, nt))
		}
	}
	switch {
	case ot.TypeCode != "" || ot.TypeSystem != "":
		if len(nt.Types) == 0 || nt.Types[0].System != ot.TypeSystem || nt.Types[0].Code != ot.TypeCode {
			c.d.add("", fmt.Sprintf("%s: Identifier.type distinto: server %s|%s, searchindex %+v", c.where, ot.TypeSystem, ot.TypeCode, nt.Types))
		} else if len(nt.Types) > 1 {
			c.d.add("token Identifier con todos los type.coding, no solo el primero (spec :of-type)", "")
		}
	case len(nt.Types) > 0:
		c.d.add("", fmt.Sprintf("%s: Identifier.type solo en searchindex %+v", c.where, nt.Types))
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

// stringsUnder: los textos del recurso bajo los elementos de tipo string que
// server no indexaba (HumanName.text, prefix, suffix, Address.district): el
// oráculo de las strings que solo trae searchindex.
func stringsUnder(raw []byte, keys ...string) map[string]int {
	var v any
	_ = json.Unmarshal(raw, &v)
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	out := map[string]int{}
	// Un objeto con forma de HumanName o Address (alguna de sus partes): el
	// text de un CodeableConcept o una Annotation no cuenta.
	shaped := func(m map[string]any) bool {
		for _, k := range []string{"family", "given", "prefix", "suffix", "line", "city", "district", "state", "postalCode", "country"} {
			if _, ok := m[k]; ok {
				return true
			}
		}
		return false
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if want[k] && shaped(x) {
					switch y := c.(type) {
					case string:
						out[y]++
					case []any:
						for _, s := range y {
							if s, ok := s.(string); ok {
								out[s]++
							}
						}
					}
				}
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(v)
	return out
}

func compareStrings(c cmpCtx, old []oldString, got []searchindex.String) {
	oldBy, oldKeys := groupBy(old, func(x oldString) string { return x.Original })
	newBy, newKeys := groupBy(got, func(x searchindex.String) string { return x.Exact })
	var omitted map[string]int
	for _, k := range newKeys {
		ns, ol := newBy[k], oldBy[k]
		for i, s := range ns {
			if want := oracleNormalize(s.Exact); s.Normalized != want {
				c.d.add("", fmt.Sprintf("%s: NormalizeString(%q) = %q, el oráculo da %q", c.where, s.Exact, s.Normalized, want))
				continue
			}
			if i < len(ol) {
				if ol[i].Normalized != s.Normalized {
					c.d.add("string normalizado sin acentos y con espacios colapsados (spec §3.1.1.4.8; DESIGN §7)", "")
				}
				continue
			}
			if omitted == nil {
				omitted = stringsUnder(c.res, "text", "prefix", "suffix", "district")
			}
			if inDates(c.raw.Dates, s.Exact) {
				c.d.add(classDate, "")
			} else if unionLoss(c, len(old)) && fromRaw(c, s.Exact) {
				c.d.add(classUnion, "")
			} else if omitted[s.Exact] > 0 {
				omitted[s.Exact]--
				c.d.add("string de un elemento de tipo string que server omitía (HumanName.text, prefix, suffix, Address.district; spec §3.1.1.4.8)", "")
			} else {
				c.d.add("", fmt.Sprintf("%s: string solo en searchindex %q", c.where, s.Exact))
			}
		}
	}
	for _, k := range oldKeys {
		for i := len(newBy[k]); i < len(oldBy[k]); i++ {
			c.d.add("", fmt.Sprintf("%s: string solo en server %q", c.where, k))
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
			c.d.add("", fmt.Sprintf("%s: uri solo en server %q", c.where, k))
		}
		for ; n < 0; n++ {
			c.d.add("", fmt.Sprintf("%s: uri solo en searchindex %q", c.where, k))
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
	oldBy, oldKeys := groupBy(old, func(r oldRef) string { return r.URL })
	newBy, newKeys := groupBy(got, fullURL)
	for _, k := range newKeys {
		ns, os := newBy[k], oldBy[k]
		for i, nr := range ns {
			if i < len(os) {
				compareRefFields(c, os[i], nr)
				continue
			}
			switch {
			case nr.Kind == searchindex.KindResource:
				c.d.add("reference sobre un elemento de tipo Resource (spec §3.1.1.4.12)", "")
			case nr.Version != "" && strings.Contains(nr.URL, "/_history/") && strings.Contains(c.sp.Expression, "resolve()"):
				// El resolvedor de server toma _history como tipo
				// (extractor.go:830-846), así que where(resolve() is X) excluye
				// la referencia versionada.
				c.d.add("bug de server: resolve() toma _history como tipo y where(resolve() is X) excluye la referencia versionada", "")
			case unionLoss(c, len(old)) && fromRaw(c, fullURL(nr)):
				c.d.add(classUnion, "")
			default:
				c.d.add("", fmt.Sprintf("%s: reference solo en searchindex %q %+v", c.where, k, nr))
			}
		}
	}
	for _, k := range oldKeys {
		for i := len(newBy[k]); i < len(oldBy[k]); i++ {
			c.d.add("", fmt.Sprintf("%s: reference solo en server %+v", c.where, oldBy[k][i]))
		}
	}
}

// compareRefFields compara la misma referencia (el mismo texto): cada
// diferencia de Type/ID tiene que ser una corrección con su regla verificada.
func compareRefFields(c cmpCtx, or oldRef, nr searchindex.Reference) {
	if or.IdentifierSystem == nr.IdentifierSystem && or.IdentifierValue == "" && inDates(c.raw.Dates, nr.IdentifierValue) {
		c.d.add(classDate, "") // server: Reference.identifier.value tipado como Date, vacío
		or.IdentifierValue = nr.IdentifierValue
	}
	if or.IdentifierSystem != nr.IdentifierSystem || or.IdentifierValue != nr.IdentifierValue {
		c.d.add("", fmt.Sprintf("%s: identifier distinto: server %s|%s, searchindex %+v", c.where, or.IdentifierSystem, or.IdentifierValue, nr))
		return
	}
	if or.TargetType == nr.Type && or.TargetID == nr.ID {
		// Mismo Type/ID: la clase y la versión tienen que corresponder al
		// texto (references.html §2.3.0.1).
		wantKind := searchindex.KindRelative
		if strings.Contains(nr.URL, "://") {
			wantKind = searchindex.KindAbsolute
		}
		if nr.Type != "" && (nr.Kind != wantKind || nr.Version != "") {
			c.d.add("", fmt.Sprintf("%s: Kind/Version incoherentes con %q: %+v", c.where, nr.URL, nr))
		}
		return
	}
	switch {
	case or.TargetType == "_history" && nr.Version == or.TargetID && strings.Contains(nr.URL, nr.Type+"/"+nr.ID+"/_history/"):
		c.d.add("reference versionada Type/id/_history/v (server tomaba _history como tipo: bug)", "")
	case nr.Kind == searchindex.KindCanonical && nr.Type == "" && nr.ID == "" && strings.HasSuffix(fullURL(nr), "/"+or.TargetID):
		c.d.add("reference canonical url|versión sin Type/id inventados (spec §3.1.1.4.13)", "")
	case nr.Kind == searchindex.KindContained && or.TargetType == "" && or.TargetID == "" && "#"+nr.ID == nr.URL:
		c.d.add("reference contained #id con su id", "")
	case nr.Kind == searchindex.KindLogical && or.TargetType == "" && or.TargetID == "" && nr.ID == "" && nr.Type != "":
		c.d.add("reference lógica con Type desde Reference.type (references.html §2.3.0.1)", "")
	case (nr.Kind == searchindex.KindAbsolute || nr.Kind == searchindex.KindURN || nr.Kind == searchindex.KindUnknown) &&
		nr.ID == "" && strings.HasSuffix(nr.URL, or.TargetType+"/"+or.TargetID):
		c.d.add("reference sin Type/id inventados para una URL que no es Type/id (references.html §2.3.0.1)", "")
	default:
		c.d.add("", fmt.Sprintf("%s: Type/ID distintos: server %s/%s, searchindex %+v", c.where, or.TargetType, or.TargetID, nr))
	}
}
