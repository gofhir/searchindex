package gen

// Tests del plan 001d-2. R1: un elemento con ElementDefinition.type.profile
// SHALL conformar al perfil (R4 elementdefinition-definitions.html
// #ElementDefinition.type.profile; SimpleQuantity: datatypes.html
// #SimpleQuantity). R3: Attachment.size son los bytes de data antes del
// base64 y Attachment.hash su SHA-1 en base64 (R4 datatypes.html#Attachment).
// Los perfiles se leen del package con structs propios del test, no con los
// del generador.

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/eval"
	"github.com/gofhir/fhirpath/types"
)

type testSD struct {
	URL        string `json:"url"`
	Version    string `json:"version"`
	Type       string `json:"type"`
	Kind       string `json:"kind"`
	Derivation string `json:"derivation"`
	Snapshot   struct {
		Element []testElement `json:"element"`
	} `json:"snapshot"`
}

type testElement struct {
	Path             string `json:"path"`
	Max              string `json:"max"`
	ContentReference string `json:"contentReference"`
	Type             []struct {
		Code    string   `json:"code"`
		Profile []string `json:"profile"`
	} `json:"type"`
	Constraint []struct {
		Key        string `json:"key"`
		Severity   string `json:"severity"`
		Expression string `json:"expression"`
		Source     string `json:"source"`
	} `json:"constraint"`
}

// testSDs: los StructureDefinition de un core, leídos por el test: los tipos
// y recursos por nombre (sin los perfiles) y todos por URL.
type testSDs struct {
	byType, byURL map[string]testSD
}

func loadTestSDs(t *testing.T, dir string, p genPackages) testSDs {
	t.Helper()
	out := testSDs{byType: map[string]testSD{}, byURL: map[string]testSD{}}
	for _, sd := range readStructureDefinitions(t, filepath.Join(dir, p.Core)) {
		out.byURL[sd.URL] = sd
		if sd.Derivation != "constraint" {
			out.byType[sd.Type] = sd
		}
	}
	return out
}

// profileFor: el perfil que nombra el canonical u («url» o «url|versión»,
// references.html, canonical) si restringe el tipo code.
func (s testSDs) profileFor(u, code string) (testSD, bool) {
	url, version, _ := strings.Cut(u, "|")
	prof, ok := s.byURL[url]
	return prof, ok && (version == "" || prof.Version == version) && prof.Derivation == "constraint" && prof.Type == code
}

// profiledElements: por ruta de elemento de los StructureDefinition base, el
// perfil (de derivation constraint, sobre el mismo tipo) que declara su
// type.profile.
func profiledElements(t *testing.T, dir string, p genPackages) map[string]testSD {
	t.Helper()
	sds := loadTestSDs(t, dir, p)
	out := map[string]testSD{}
	for _, sd := range sds.byType {
		// gen no genera modelos lógicos (R5 Product).
		if sd.Kind == "logical" {
			continue
		}
		for _, e := range sd.Snapshot.Element {
			for _, ty := range e.Type {
				for _, u := range ty.Profile {
					if prof, ok := sds.profileFor(u, ty.Code); ok {
						out[e.Path] = prof
					}
				}
			}
		}
	}
	return out
}

// readStructureDefinitions lee los StructureDefinition de un package.
func readStructureDefinitions(t *testing.T, file string) []testSD {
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
	var out []testSD
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if path.Dir(h.Name) != "package" || !strings.HasPrefix(path.Base(h.Name), "StructureDefinition-") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		var sd testSD
		if err := json.Unmarshal(raw, &sd); err != nil {
			t.Fatal(err)
		}
		out = append(out, sd)
	}
}

// forbiddenChildren: los hijos directos que el perfil deja en max 0.
func forbiddenChildren(prof testSD) []string {
	var out []string
	for _, e := range prof.Snapshot.Element {
		rest, ok := strings.CutPrefix(e.Path, prof.Type+".")
		if ok && !strings.Contains(rest, ".") && e.Max == "0" {
			out = append(out, rest)
		}
	}
	return out
}

var indexSuffix = regexp.MustCompile(`\[[0-9]+\]`)

// objectsAt recorre un recurso y entrega cada objeto JSON con su ruta de
// elemento (sin índices) y su ubicación.
func objectsAt(loc string, v any, visit func(elemPath, loc string, obj map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		visit(indexSuffix.ReplaceAllString(loc, ""), loc, x)
		for k, c := range x {
			objectsAt(loc+"."+k, c, visit)
		}
	case []any:
		for i, c := range x {
			objectsAt(loc+"["+strconv.Itoa(i)+"]", c, visit)
		}
	}
}

// defWalker recorre un recurso junto con los snapshot de sus tipos, leídos
// por el test, para saber qué definición tiene cada objeto. Así ve los
// elementos perfilados dentro de BackboneElement, tipos de dato, [x],
// contentReference y recursos embebidos (hallazgos de Fable en la ronda 1 y
// de Codex en la ronda 2). Las claves que no resuelve quedan en unresolved.
type defWalker struct {
	sds        testSDs
	children   map[string]map[string]defChild // por StructureDefinition y ruta del hijo
	visit      func(e testElement, code, loc string, obj map[string]any)
	unresolved []string
}

type defChild struct {
	e    testElement
	code string // el tipo que toma la clave JSON (el sufijo, en un [x])
}

func (w *defWalker) index(sd testSD) map[string]defChild {
	if c, ok := w.children[sd.URL]; ok {
		return c
	}
	c := map[string]defChild{}
	for _, e := range sd.Snapshot.Element {
		for _, ty := range e.Type {
			if base, ok := strings.CutSuffix(e.Path, "[x]"); ok {
				c[base+strings.ToUpper(ty.Code[:1])+ty.Code[1:]] = defChild{e, ty.Code}
			} else {
				c[e.Path] = defChild{e, ty.Code}
			}
		}
		if len(e.Type) == 0 {
			c[e.Path] = defChild{e: e}
		}
	}
	w.children[sd.URL] = c
	return c
}

// walk recorre los hijos de obj, que es un valor del elemento elemPath de sd.
func (w *defWalker) walk(sd testSD, elemPath, loc string, obj map[string]any) {
	idx := w.index(sd)
	for k, v := range obj {
		// Las extensiones de primitivos («_birthDate») no se recorren: gen no
		// las emite (medido: 0 claves en R4, R4B y R5). Quedan como sin
		// resolver, así que el test falla si aparecen (hallazgo de Codex en la
		// ronda 3).
		if k == "resourceType" {
			continue
		}
		c, ok := idx[elemPath+"."+k]
		if !ok {
			w.unresolved = append(w.unresolved, loc+"."+k)
			continue
		}
		items, isList := v.([]any)
		if !isList {
			items = []any{v}
		}
		for i, it := range items {
			m, isObj := it.(map[string]any)
			if !isObj {
				continue
			}
			l := loc + "." + k
			if isList {
				l += "[" + strconv.Itoa(i) + "]"
			}
			w.node(sd, c, l, m)
		}
	}
}

func (w *defWalker) node(sd testSD, c defChild, loc string, m map[string]any) {
	if ref := c.e.ContentReference; ref != "" {
		// «#Observation.referenceRange» (R4) o con la URL delante (R5).
		w.walk(sd, ref[strings.Index(ref, "#")+1:], loc, m)
		return
	}
	w.visit(c.e, c.code, loc, m)
	// Los hijos definidos en línea (BackboneElement) siguen en sd. Va antes
	// que resourceType, que también es el nombre de un elemento en línea
	// (ExampleScenario.instance.resourceType).
	for p := range w.index(sd) {
		if strings.HasPrefix(p, c.e.Path+".") {
			w.walk(sd, c.e.Path, loc, m)
			return
		}
	}
	// Un recurso embebido sigue en el snapshot de su resourceType; un tipo
	// de dato, en el de ese tipo.
	if rt, ok := m["resourceType"].(string); ok {
		w.walk(w.sds.byType[rt], rt, loc, m)
		return
	}
	tsd := w.sds.byType[c.code]
	w.walk(tsd, tsd.Type, loc, m)
}

// TestProfiledTypesFollowTheirProfile (C1 y C1b): el valor de cada elemento
// perfilado no tiene los hijos que el perfil deja en max 0, y cumple las
// invariantes propias del perfil (sqty-1: comparator.empty()).
func TestProfiledTypesFollowTheirProfile(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			sds := loadTestSDs(t, dir, p)
			profiled := profiledElements(t, dir, p)
			if len(profiled) == 0 {
				t.Fatal("no element declares a type.profile on its own type")
			}
			type compiled struct {
				key  string
				expr *fhirpath.Expression
			}
			invariants := map[string][]compiled{}
			for _, prof := range profiled {
				if _, done := invariants[prof.URL]; done {
					continue
				}
				invariants[prof.URL] = nil
				for _, e := range prof.Snapshot.Element {
					for _, c := range e.Constraint {
						// Las propias del perfil no traen source (sqty-1 en los tres
						// cores) o traen su URL; las heredadas traen la del tipo
						// que las define (ele-1, qty-3). constraint.source es
						// opcional (R4 elementdefinition-definitions.html
						// #ElementDefinition.constraint.source).
						own := c.Source == "" || c.Source == prof.URL
						if e.Path == prof.Type && c.Severity == "error" && own {
							invariants[prof.URL] = append(invariants[prof.URL], compiled{c.Key, fhirpath.MustCompile(c.Expression)})
						}
					}
				}
				// Sin invariantes propias, C1b no probaría nada (hallazgo de
				// Fable, ronda 1).
				if len(invariants[prof.URL]) == 0 {
					t.Fatalf("%s has no invariant of its own", prof.URL)
				}
			}
			g := loadGen(t, dir, p)
			seen, bad, comparators := 0, 0, 0
			defs := map[string]bool{}
			w := &defWalker{sds: sds, children: map[string]map[string]defChild{}}
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					w.visit = func(e testElement, code, loc string, obj map[string]any) {
						if _, ok := obj["comparator"]; ok {
							comparators++
						}
						prof, ok := profileOf(sds, e, code)
						if !ok {
							return
						}
						defs[e.Path] = true
						seen++
						for _, name := range forbiddenChildren(prof) {
							if _, present := obj[name]; present {
								if bad++; bad <= 5 {
									t.Errorf("%s %s: %s is max 0 in %s", in.Name, loc, name, prof.URL)
								}
							}
						}
						raw, _ := json.Marshal(obj)
						root, err := types.ReadRootWithType(raw, prof.Type)
						if err != nil {
							t.Fatal(err)
						}
						for _, c := range invariants[prof.URL] {
							got, err := c.expr.EvaluateWithContext(eval.NewContextForRoot(root))
							if err != nil || len(got) != 1 || !got.AllTrue() {
								if bad++; bad <= 5 {
									t.Errorf("%s %s: %s gives %v (%v)", in.Name, loc, c.key, got, err)
								}
							}
						}
					}
					w.walk(sds.byType[rt], rt, rt, in.Resource)
				}
			}
			// Sin ningún comparator en todo el generado, el test no probaría
			// nada; la cobertura de los perfilados se exige por definición.
			if seen == 0 || comparators == 0 {
				t.Errorf("only %d profiled values and %d comparators generated", seen, comparators)
			}
			t.Logf("%d profiled values of %d definitions checked against %d profiles", seen, len(defs), len(invariants))
			// Cobertura por definición: cada elemento perfilado del core tiene
			// al menos un valor generado (hallazgo de Codex, ronda 2).
			for elemPath := range profiled {
				if !defs[elemPath] {
					t.Errorf("no generated value for the profiled element %s", elemPath)
				}
			}
			if len(w.unresolved) > 0 {
				t.Errorf("%d keys without a definition, e.g. %v", len(w.unresolved), w.unresolved[:min(5, len(w.unresolved))])
			}
			if bad > 0 {
				t.Errorf("%d profiled values break their profile", bad)
			}
		})
	}
}

// profileOf: el perfil del valor de e con tipo code, si lo declara.
func profileOf(sds testSDs, e testElement, code string) (testSD, bool) {
	for _, ty := range e.Type {
		if ty.Code != code {
			continue
		}
		for _, u := range ty.Profile {
			if prof, ok := sds.profileFor(u, code); ok {
				return prof, true
			}
		}
	}
	return testSD{}, false
}

// TestAttachmentDigest (C4): los valores esperados se calcularon aparte
// (base64 -d | wc -c y openssl dgst -sha1 -binary | base64).
func TestAttachmentDigest(t *testing.T) {
	for _, c := range []struct {
		data string
		size int
		hash string
	}{
		{"aGVsbG8=", 5, "qvTGHdzF6KLavt4PO0gs2a6pQ00="},
		{"Zm9vYmFy", 6, "iEPX+SQWIR3p67lj/0zigSWTKHg="},
	} {
		size, hash, ok := attachmentDigest(c.data)
		if !ok || size != c.size || hash != c.hash {
			t.Errorf("attachmentDigest(%q) = %d, %q, %v; want %d, %q", c.data, size, hash, ok, c.size, c.hash)
		}
	}
	if _, _, ok := attachmentDigest("not base64!"); ok {
		t.Error("attachmentDigest accepts data that is not base64")
	}
}

// TestAttachmentSizeAndHashFromData (C4): en todo Attachment generado, size y
// hash corresponden a data; sin data no hay ni size ni hash.
func TestAttachmentSizeAndHashFromData(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			withData, derived, bad := 0, 0, 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					objectsAt(rt, in.Resource, func(_, loc string, obj map[string]any) {
						if g.TypeOf(in.Resource, loc) != "Attachment" {
							return
						}
						data, hasData := obj["data"].(string)
						_, hasSize := obj["size"]
						_, hasHash := obj["hash"]
						if !hasData {
							if hasSize || hasHash {
								if bad++; bad <= 5 {
									t.Errorf("%s %s: size or hash without data", in.Name, loc)
								}
							}
							return
						}
						withData++
						size, hash, _ := attachmentDigest(data)
						if hasSize || hasHash {
							derived++
						}
						// size es unsignedInt (número JSON) en R4 y R4B, e
						// integer64 (string JSON) en R5.
						gotSize := ""
						switch s := obj["size"].(type) {
						case float64:
							gotSize = strconv.Itoa(int(s))
						case int:
							gotSize = strconv.Itoa(s)
						case string:
							gotSize = s
						}
						if (hasSize && gotSize != strconv.Itoa(size)) || (hasHash && obj["hash"] != hash) {
							if bad++; bad <= 5 {
								t.Errorf("%s %s: size %v and hash %v; data %q has %d bytes and SHA-1 %s", in.Name, loc, obj["size"], obj["hash"], data, size, hash)
							}
						}
					})
				}
			}
			if withData == 0 || derived == 0 {
				t.Errorf("%d generated attachments with data, %d of them with size or hash", withData, derived)
			}
			if bad > 0 {
				t.Errorf("%d attachments with size or hash that do not match data", bad)
			}
		})
	}
}

// TestDeriveAttachmentWithoutData (C4, hallazgo de Codex en la ronda 1): sin
// data, deriveAttachment quita size y hash del JSON y de las hojas.
func TestDeriveAttachmentWithoutData(t *testing.T) {
	b := &builder{nodes: []Node{
		{Location: "X.a." + keyContentTypeForTest, Value: "text/plain"},
		{Location: "X.a." + keySize, Value: "1"},
		{Location: "X.a." + keyHash, Value: "aGVsbG8="},
	}}
	obj := map[string]any{keyContentTypeForTest: "text/plain", keySize: 1, keyHash: "aGVsbG8="}
	b.deriveAttachment("X.a", obj, 0)
	if _, ok := obj[keySize]; ok {
		t.Error("size kept without data")
	}
	if _, ok := obj[keyHash]; ok {
		t.Error("hash kept without data")
	}
	if len(b.nodes) != 1 || b.nodes[0].Location != "X.a."+keyContentTypeForTest {
		t.Errorf("nodes after deriveAttachment: %v", b.nodes)
	}
}

// keyContentTypeForTest: un hermano cualquiera de data, que no se toca.
const keyContentTypeForTest = "contentType"

// TestTypeSDVersionedProfile (hallazgo de Codex, ronda 1): un type.profile
// con «|versión» se busca por su URL y solo vale con esa versión.
func TestTypeSDVersionedProfile(t *testing.T) {
	base := &structureDefinition{URL: "http://x/T", Type: "T"}
	prof := &structureDefinition{URL: "http://x/P", Version: "2", Type: "T", Derivation: derivationConstraint}
	g := &Generator{sds: map[string]*structureDefinition{"T": base, base.URL: base, prof.URL: prof}}
	for _, c := range []struct {
		profile string
		want    *structureDefinition
	}{
		{"http://x/P", prof},
		{"http://x/P|2", prof},
		{"http://x/P|3", base},
		{"http://x/missing", base},
	} {
		if got := g.typeSD(elementType{Code: "T", Profile: []string{c.profile}}); got != c.want {
			t.Errorf("typeSD(%s) = %s, want %s", c.profile, got.URL, c.want.URL)
		}
	}
}

// TestNoProfileOnSpecialBuilders (hallazgo de Codex, ronda 1): coded,
// reference y los bordes de _edges construyen sus tipos sin pasar por
// typeSD. Si un package perfila uno de esos tipos, este test falla en vez de
// dejar el perfil sin aplicar en silencio.
func TestNoProfileOnSpecialBuilders(t *testing.T) {
	dir := packagesDir(t)
	special := map[string]bool{typeCoding: true, typeCodeableConcept: true, typeIdentifier: true, typeContactPoint: true, typeReference: true, typeCodeableReference: true}
	for _, p := range readGenPackages(t) {
		profiled := profiledElements(t, dir, p)
		for elemPath, prof := range profiled {
			if special[prof.Type] {
				t.Errorf("%s: %s profiles %s, which gen builds without typeSD", p.FHIRVersion, elemPath, prof.Type)
			}
		}
	}
}

// TestProfileForVersioned (hallazgo de Codex, ronda 2): el lector del test
// resuelve un canonical con «|versión» igual que typeSD, para que
// TestNoProfileOnSpecialBuilders no quede ciego ante uno versionado.
func TestProfileForVersioned(t *testing.T) {
	prof := testSD{URL: "http://x/P", Version: "2", Type: "T", Derivation: "constraint"}
	sds := testSDs{byURL: map[string]testSD{prof.URL: prof}}
	for u, want := range map[string]bool{"http://x/P": true, "http://x/P|2": true, "http://x/P|3": false, "http://x/Q": false} {
		if _, got := sds.profileFor(u, "T"); got != want {
			t.Errorf("profileFor(%s) = %v, want %v", u, got, want)
		}
	}
	if _, got := sds.profileFor("http://x/P", "U"); got {
		t.Error("profileFor accepts a profile of another type")
	}
}
