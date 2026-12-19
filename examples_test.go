package searchindex_test

// Validación sobre los packages oficiales de ejemplos de HL7 (plan 001 §3-4).
// Necesita los packages descargados (make check-packages); sin
// SEARCHINDEX_PACKAGES se omite.
//
// - Archivo dorado (testdata/golden/<versión>.json): conteos por parámetro,
//   advertencias por motivo y Unsupported. Todo cambio se revisa en el diff.
//   SEARCHINDEX_UPDATE_GOLDEN=1 lo regenera.
// - Cobertura mínima: un parámetro con advertencias o Unsupported y ningún
//   valor tiene que figurar en testdata/expected-gaps.json con su motivo.
// - Metamórficos: reordenar claves y agregar una extensión desconocida no
//   cambian el Index; un ejemplo idéntico en R4 y R4B, con el mismo
//   SearchParameter, da lo mismo.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
)

var examplePackages = map[string]string{
	"R4":  "hl7.fhir.r4.examples-4.0.1.tgz",
	"R4B": "hl7.fhir.r4b.examples-4.3.0.tgz",
	"R5":  "hl7.fhir.r5.examples-5.0.0.tgz",
}

type example struct {
	name, resourceType string
	raw                []byte
}

func readExamples(t testing.TB, file string) []example {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out []example
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		base := path.Base(h.Name)
		if path.Dir(h.Name) != "package" || !strings.HasSuffix(base, ".json") || base == "package.json" || strings.HasPrefix(base, ".") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		var head struct{ ResourceType string }
		if json.Unmarshal(raw, &head) != nil || head.ResourceType == "" {
			continue
		}
		out = append(out, example{base, head.ResourceType, raw})
	}
	return out
}

func packagesDir(t testing.TB) string {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	return dir
}

// golden es el resumen versionado de una versión.
type golden struct {
	Examples    int                       `json:"examples"`
	Params      map[string]*paramGolden   `json:"params"` // por URL
	Unsupported []searchindex.Unsupported `json:"unsupported"`
}

type paramGolden struct {
	Code      string         `json:"code"`
	Type      string         `json:"type"`
	Values    int            `json:"values"`
	Resources int            `json:"resources"` // ejemplos con al menos un valor
	Warnings  map[string]int `json:"warnings,omitempty"`
	// Kinds cuenta las advertencias por Warning.Kind (plan 010, D2).
	Kinds map[string]int `json:"kinds,omitempty"`
	// Digest es el SHA-256 de todos los valores del parámetro, en el orden de
	// los ejemplos: un cambio de cualquier valor cambia el dorado.
	Digest string `json:"digest,omitempty"`

	hash hash.Hash
}

// digestValues agrega al hash del parámetro sus valores en este recurso.
func (p *paramGolden) digestValues(name string, ix searchindex.Index, code string) {
	if p.hash == nil {
		p.hash = sha256.New()
	}
	b, _ := json.Marshal(digestOf(name, ix, code))
	p.hash.Write(b)
}

// digestOf son los valores de un parámetro que entran en el digest. Las fechas
// (plan 002) se agregan solo si hay, para no cambiar el digest de los demás.
func digestOf(name string, ix searchindex.Index, code string) []any {
	out := []any{name, ix.Tokens[code], ix.Strings[code], ix.URIs[code], ix.References[code]}
	if d := ix.Dates[code]; len(d) > 0 {
		out = append(out, d)
	}
	// Con su escala: decimal.Decimal se serializa sin los ceros finales.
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

func valuesOf(ix searchindex.Index, code string) int {
	return len(ix.Tokens[code]) + len(ix.Strings[code]) + len(ix.URIs[code]) + len(ix.References[code]) + len(ix.Dates[code]) +
		len(ix.Numbers[code]) + len(ix.Quantities[code]) + len(ix.Composites[code]) + len(ix.Coordinates[code])
}

// warningKind recorta el detalle variable del motivo (el texto de la
// referencia, el del error) para que el dorado cuente clases de motivo.
func warningKind(reason string) string {
	if i := strings.Index(reason, ": "); i > 0 {
		return reason[:i]
	}
	return reason
}

func TestOfficialExamples(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			exs := readExamples(t, filepath.Join(dir, examplePackages[v.name]))
			gaps := loadGaps(t)["examples"][v.name]
			g := golden{Examples: len(exs), Params: map[string]*paramGolden{}}
			for _, ex := range exs {
				res, err := e.Extract(ex.resourceType, ex.raw, nil)
				if err != nil {
					t.Errorf("%s: %v", ex.name, err)
					continue
				}
				warns := map[string][]string{}
				kinds := map[string][]string{}
				for _, w := range res.Warnings {
					if w.Kind == "" {
						t.Errorf("%s %s: warning without Kind: %q", ex.name, w.Param, w.Reason)
					}
					warns[w.Param] = append(warns[w.Param], warningKind(w.Reason))
					kinds[w.Param] = append(kinds[w.Param], string(w.Kind))
					// Un parámetro con su motivo en expected-gaps.json no produce
					// entradas a sabiendas (p. ej. una extensión entera sin .value).
					if strings.HasSuffix(w.Reason, "produced no entries") && gaps[urlOf(defs, ex.resourceType, w.Param)] == "" &&
						hasSearchableContent(paramTypeOf(defs, ex.resourceType, w.Param), w.Value) {
						t.Errorf("%s %s: value has searchable content and produced no entries: %s", ex.name, w.Param, w.Value)
					}
				}
				for _, sp := range defs.SearchParameters(ex.resourceType) {
					// composite y special también: sus cuentas son el piso de la
					// relación de composición (plan 004 §7.7, P7-1).
					switch sp.Type {
					case "token", "string", "uri", "reference", "date", "number", "quantity", "composite", "special":
					default:
						continue
					}
					p := g.Params[sp.URL]
					if p == nil {
						p = &paramGolden{Code: sp.Code, Type: sp.Type}
						g.Params[sp.URL] = p
					}
					if n := valuesOf(res.Index, sp.Code); n > 0 {
						p.Values += n
						p.Resources++
						p.digestValues(ex.name, res.Index, sp.Code)
					}
					for _, w := range warns[sp.Code] {
						if p.Warnings == nil {
							p.Warnings = map[string]int{}
						}
						p.Warnings[w]++
					}
					for _, k := range kinds[sp.Code] {
						if p.Kinds == nil {
							p.Kinds = map[string]int{}
						}
						p.Kinds[k]++
					}
				}
			}
			g.Unsupported = e.Unsupported()
			withValueType := map[string]bool{}
			for _, u := range g.Unsupported {
				if u.ValueType != "" {
					withValueType[u.URL] = true
				}
			}
			for url, p := range g.Params {
				if p.hash != nil {
					p.Digest = hex.EncodeToString(p.hash.Sum(nil))
				}
				// Sin datos en los ejemplos: no se registra. Uno con valores
				// de un tipo no admitido sí, para la cobertura.
				if p.Values == 0 && len(p.Warnings) == 0 && !withValueType[url] {
					delete(g.Params, url)
				}
			}
			checkGolden(t, v.name, g)
			checkCoverage(t, v.name, g)
		})
	}
}

// readGolden lee el dorado de los ejemplos de una versión.
func readGolden(t *testing.T, version string) golden {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "golden", strings.ToLower(version)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func checkGolden(t *testing.T, version string, g golden) {
	t.Helper()
	got, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := filepath.Join("testdata", "golden", strings.ToLower(version)+".json")
	if os.Getenv("SEARCHINDEX_UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (SEARCHINDEX_UPDATE_GOLDEN=1 creates it; review the diff)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s changed; review with SEARCHINDEX_UPDATE_GOLDEN=1 and git diff", file)
	}
}

// loadGaps lee testdata/expected-gaps.json: por fuente (examples, generated)
// y versión, URL del SearchParameter → motivo escrito a mano.
func loadGaps(t testing.TB) map[string]map[string]map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "expected-gaps.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]map[string]map[string]string // fuente → versión → URL → motivo
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	return all
}

// checkCoverage: los parámetros sin valores tienen su motivo en
// expected-gaps.json.
func checkCoverage(t *testing.T, version string, g golden) {
	t.Helper()
	gaps := loadGaps(t)["examples"]
	unsupported := map[string]bool{}
	for _, u := range g.Unsupported {
		unsupported[u.URL] = true
	}
	var missing []string
	for url, p := range g.Params {
		if p.Values == 0 && !onlyEmptyValues(p) && gaps[version][url] == "" {
			missing = append(missing, url)
		}
	}
	for _, u := range g.Unsupported {
		if u.ValueType != "" && (g.Params[u.URL] == nil || g.Params[u.URL].Values == 0) && gaps[version][u.URL] == "" {
			missing = append(missing, u.URL)
		}
	}
	sort.Strings(missing)
	missing = slicesCompact(missing)
	if len(missing) > 0 {
		t.Errorf("%s: parameters with data and no values, with no reason in expected-gaps.json:\n  %s", version, strings.Join(missing, "\n  "))
	}
	for url := range gaps[version] {
		switch p := g.Params[url]; {
		case p != nil && p.Values > 0:
			t.Errorf("%s: %s is in expected-gaps.json but now produces values", version, url)
		case p == nil && !unsupported[url]:
			t.Errorf("%s: %s is in expected-gaps.json but the examples no longer give it data: remove it", version, url)
		}
	}
}

// onlyEmptyValues: todas las advertencias del parámetro son valores sin
// contenido buscable, ya verificados uno a uno con hasSearchableContent.
func onlyEmptyValues(p *paramGolden) bool {
	for w := range p.Warnings {
		if !strings.HasSuffix(w, "produced no entries") {
			return false
		}
	}
	return len(p.Warnings) > 0
}

func paramTypeOf(defs interface {
	SearchParameters(string) []searchindex.SearchParameter
}, resourceType, code string) string {
	for _, sp := range defs.SearchParameters(resourceType) {
		if sp.Code == code {
			return sp.Type
		}
	}
	return ""
}

// hasSearchableContent es un oráculo independiente de las reglas de la
// ADR-001: un valor con alguno de los campos que lee su tipo de búsqueda, no
// vacío y en cualquier nivel, tendría que haber producido una entrada. Para
// token y uri son reference, system, code, value, text y display (:text
// busca en Coding.display); para reference, solo
// reference y lo que está bajo identifier (R4 search.html §3.1.1.4.12): el
// concept de un CodeableReference no es una referencia. Un valor con solo
// display, use, period o extensiones no aporta nada.
func hasSearchableContent(paramType, raw string) bool {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return false
	}
	fields := map[string]bool{"reference": true, "system": true, "code": true, "value": true, "text": true, "display": true}
	if paramType == "string" {
		return hasStringLeaf(v)
	}
	if paramType == "reference" {
		fields = map[string]bool{"reference": true}
		if m, ok := v.(map[string]any); ok {
			if id, ok := m["identifier"].(map[string]any); ok {
				for _, k := range []string{"system", "value"} {
					if s, _ := id[k].(string); s != "" {
						return true
					}
				}
			}
			delete(m, "concept")
		}
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if k == "extension" || k == "modifierExtension" {
					continue
				}
				if fields[k] {
					if s, ok := c.(string); ok && s != "" {
						return true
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
	return walk(v)
}

// hasStringLeaf: para string, cualquier texto no vacío fuera de los elementos
// que la búsqueda no cubre («does not cover elements such as use and
// period», R4 §3.1.1.4.8: use, type, period, id y las extensiones).
func hasStringLeaf(v any) bool {
	switch x := v.(type) {
	case string:
		return x != ""
	case map[string]any:
		for k, c := range x {
			switch k {
			case "use", "type", "period", "id", "extension", "modifierExtension":
				continue
			}
			if hasStringLeaf(c) {
				return true
			}
		}
	case []any:
		for _, c := range x {
			if hasStringLeaf(c) {
				return true
			}
		}
	}
	return false
}

func slicesCompact(s []string) []string {
	out := s[:0]
	for i, x := range s {
		if i == 0 || x != s[i-1] {
			out = append(out, x)
		}
	}
	return out
}

// --- metamórficos --------------------------------------------------------

// reorder invierte el orden de las claves de todos los objetos, conservando el
// orden de los arrays (que FHIR exige mantener).
func reorder(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(keys)))
		out := orderedObject{}
		for _, k := range keys {
			out = append(out, kv{k, reorder(x[k])})
		}
		return out
	case []any:
		for i := range x {
			x[i] = reorder(x[i])
		}
		return x
	}
	return v
}

type kv struct {
	k string
	v any
}

type orderedObject []kv

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(e.k)
		v, err := json.Marshal(e.v)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func decodeNumbers(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // conserva los decimales tal cual
	var v any
	err := d.Decode(&v)
	return v, err
}

func TestOfficialExamplesMetamorphic(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			var checked int
			for _, ex := range readExamples(t, filepath.Join(dir, examplePackages[v.name])) {
				base, err := e.Extract(ex.resourceType, ex.raw, nil)
				if err != nil {
					continue
				}
				doc, err := decodeNumbers(ex.raw)
				if err != nil {
					t.Fatal(err)
				}
				// (a) claves en orden inverso.
				reordered, err := json.Marshal(reorder(doc))
				if err != nil {
					t.Fatal(err)
				}
				got, err := e.Extract(ex.resourceType, reordered, nil)
				if err != nil || !reflect.DeepEqual(got.Index, base.Index) {
					t.Errorf("%s: reordering keys changed the Index (err=%v)", ex.name, err)
				}
				// (b) una extensión desconocida en la raíz.
				obj, _ := decodeNumbers(ex.raw)
				m := obj.(map[string]any)
				ext, _ := m["extension"].([]any)
				m["extension"] = append(ext, map[string]any{"url": "http://example.org/fhir/StructureDefinition/desconocida", "valueString": "x"})
				withExt, _ := json.Marshal(m)
				got, err = e.Extract(ex.resourceType, withExt, nil)
				if err != nil || !reflect.DeepEqual(got.Index, base.Index) {
					t.Errorf("%s: an unknown extension changed the Index (err=%v)", ex.name, err)
				}
				checked++
			}
			t.Logf("%s: %d examples checked", v.name, checked)
		})
	}
}

// withoutKind deja fuera Token.Kind, que es el tipo FHIR del valor según la
// versión (Resource.id es System.String en R4 e id en R4B): una diferencia
// real de la especificación, no del valor.
func withoutKind(ts []searchindex.Token) []searchindex.Token {
	out := make([]searchindex.Token, len(ts))
	for i, t := range ts {
		t.Kind = ""
		out[i] = t
	}
	return out
}

// (c) La misma entrada en R4 y R4B: cada ejemplo de R4 pasa por los dos
// extractores, y los SearchParameter con la misma URL y la misma expresión
// tienen que dar los mismos valores. Una diferencia es un cambio del modelo
// entre versiones que hay que explicar.
func TestOfficialExamplesSameAcrossR4AndR4B(t *testing.T) {
	dir := packagesDir(t)
	r4v, r4bv := versions[0], versions[1]
	e4, e4b := newExtractor(t, r4v), newExtractor(t, r4bv)
	d4, _ := r4v.defs()
	d4b, _ := r4bv.defs()
	var compared, params int
	diffs := map[string]int{}
	for _, ex := range readExamples(t, filepath.Join(dir, examplePackages["R4"])) {
		a, errA := e4.Extract(ex.resourceType, ex.raw, nil)
		b, errB := e4b.Extract(ex.resourceType, ex.raw, nil)
		if errA != nil || errB != nil {
			continue
		}
		same := map[string]bool{}
		for _, sp := range d4b.SearchParameters(ex.resourceType) {
			same[sp.URL+"\x00"+sp.Expression] = true
		}
		for _, sp := range d4.SearchParameters(ex.resourceType) {
			if !same[sp.URL+"\x00"+sp.Expression] {
				continue
			}
			params++
			if !reflect.DeepEqual(withoutKind(a.Index.Tokens[sp.Code]), withoutKind(b.Index.Tokens[sp.Code])) ||
				!reflect.DeepEqual(a.Index.Strings[sp.Code], b.Index.Strings[sp.Code]) ||
				!reflect.DeepEqual(a.Index.URIs[sp.Code], b.Index.URIs[sp.Code]) ||
				!reflect.DeepEqual(a.Index.References[sp.Code], b.Index.References[sp.Code]) {
				diffs[sp.URL]++
				if diffs[sp.URL] == 1 {
					t.Errorf("%s %s: R4 y R4B difieren\n R4:  %+v %+v %+v %+v\n R4B: %+v %+v %+v %+v", ex.name, sp.Code,
						a.Index.Tokens[sp.Code], a.Index.Strings[sp.Code], a.Index.URIs[sp.Code], a.Index.References[sp.Code],
						b.Index.Tokens[sp.Code], b.Index.Strings[sp.Code], b.Index.URIs[sp.Code], b.Index.References[sp.Code])
				}
			}
		}
		compared++
	}
	t.Logf("%d R4 examples through both extractors, %d parameter pairs, %d parameters with differences", compared, params, len(diffs))
	if compared == 0 {
		t.Error("the comparison checked nothing")
	}
}

// urlOf: la URL del SearchParameter de un recurso por su código.
func urlOf(defs interface {
	SearchParameters(string) []searchindex.SearchParameter
}, resourceType, code string) string {
	for _, sp := range defs.SearchParameters(resourceType) {
		if sp.Code == code {
			return sp.URL
		}
	}
	return ""
}
