package definitions_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// packagesDir es la carpeta con los packages oficiales (make check-packages).
func packagesDir(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set; run make check-packages")
	}
	return dir
}

// lockPath es un lock versionado en este repo: los de los embebidos
// (definitions/locks) y los de test con guías (definitions/testdata/locks).
func lockPath(name string) string {
	if _, err := os.Stat(filepath.Join("testdata", "locks", name+".lock")); err == nil {
		return filepath.Join("testdata", "locks", name+".lock")
	}
	return filepath.Join("locks", name+".lock")
}

// contexts guarda los Context ya construidos: son inmutables y seguros para uso
// concurrente, y armar el de US Core cuesta segundos. La clave es el lock más
// las selecciones.
var contexts sync.Map // string → *onceContext

type onceContext struct {
	once sync.Once
	set  *fhirpkg.Set
	c    *fhirpkg.Context
	err  error
}

// openContext abre un lock con los packages de SEARCHINDEX_PACKAGES y arma su
// Context, por la API pública de fhirpkg, con las selecciones dadas. Repite el
// mismo Context para el mismo lock y las mismas selecciones.
func openContext(t testing.TB, lockName string, sels []fhirpkg.Selection) *fhirpkg.Context {
	t.Helper()
	dir := packagesDir(t)
	v, _ := contexts.LoadOrStore(fmt.Sprintf("%s/%v", lockName, sels), &onceContext{})
	o := v.(*onceContext)
	o.once.Do(func() {
		lock, err := fhirpkg.ReadLockFile(lockPath(lockName))
		if err != nil {
			o.err = err
			return
		}
		set, err := fhirpkg.Open(lock, dir)
		if err != nil {
			o.err = err
			return
		}
		var opts []fhirpkg.ContextOption
		if sels != nil {
			opts = append(opts, fhirpkg.WithSelection(sels))
		}
		o.set = set
		o.c, o.err = fhirpkg.NewContext(set, opts...)
	})
	if o.err != nil {
		t.Fatal(o.err)
	}
	return o.c
}

// openSet es openContext más el fhirpkg.Set del que sale: lo necesitan
// DataFromSet y FromSet, que agregan las CompartmentDefinition.
func openSet(t testing.TB, lockName string) (*fhirpkg.Set, *fhirpkg.Context) {
	t.Helper()
	c := openContext(t, lockName, nil)
	v, _ := contexts.Load(fmt.Sprintf("%s/%v", lockName, []fhirpkg.Selection(nil)))
	return v.(*onceContext).set, c
}

// serverSelections son los pares (tipo, definition) de un CapabilityStatement
// de un package, como los juntaría el núcleo: leídos del .tgz sin pasar por
// definitions.
func serverSelections(t testing.TB, tgz, csFile string) []fhirpkg.Selection {
	t.Helper()
	raw := readTgzFile(t, filepath.Join(packagesDir(t), tgz), csFile)
	var cs struct {
		ID   string `json:"id"`
		Rest []struct {
			Resource []struct {
				Type        string `json:"type"`
				SearchParam []struct {
					Definition string `json:"definition"`
				} `json:"searchParam"`
			} `json:"resource"`
		} `json:"rest"`
	}
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}
	var out []fhirpkg.Selection
	for _, rest := range cs.Rest {
		for _, r := range rest.Resource {
			for _, sp := range r.SearchParam {
				if sp.Definition != "" {
					out = append(out, fhirpkg.Selection{Type: r.Type, URL: sp.Definition, Source: cs.ID})
				}
			}
		}
	}
	return out
}

// readTgzFile devuelve un archivo de package/ de un .tgz.
func readTgzFile(t testing.TB, tgz, name string) []byte {
	t.Helper()
	var found []byte
	forEachTgzFile(t, tgz, func(n string, raw []byte) {
		if n == name {
			found = raw
		}
	})
	if found == nil {
		t.Fatalf("%s is not in %s", name, tgz)
	}
	return found
}

// forEachTgzFile recorre los archivos del primer nivel de package/.
func forEachTgzFile(t testing.TB, tgz string, fn func(name string, raw []byte)) {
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
	for {
		h, err := tr.Next()
		if err != nil {
			return
		}
		if h.Typeflag != tar.TypeReg || filepath.Dir(h.Name) != "package" {
			continue
		}
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(tr); err != nil {
			t.Fatal(err)
		}
		fn(filepath.Base(h.Name), buf.Bytes())
	}
}

// Paquetes sintéticos. Son FIXTURES DE TEST, no packages publicados: cada
// caso nombra la regla que ejerce. La precedencia es la de fhirpkg (ADR-003).

const (
	exNS   = "http://example.org/SearchParameter/"
	sdBase = "http://hl7.org/fhir/StructureDefinition/"
)

// synthPkg es un package sintético.
type synthPkg struct {
	name, version, typ string
	fhirVersions       []string
	deps               map[string]string
	files              map[string]map[string]any // nombre dentro de package/ → recurso
}

func (p synthPkg) tgz(t testing.TB) []byte {
	t.Helper()
	m := map[string]any{"name": p.name, "version": p.version}
	if p.typ != "" {
		m["type"] = p.typ
	}
	if p.fhirVersions != nil {
		m["fhirVersions"] = p.fhirVersions
	}
	if p.deps != nil {
		m["dependencies"] = p.deps
	}
	names := make([]string, 0, len(p.files))
	for n := range p.files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name string, v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := tw.WriteHeader(&tar.Header{Name: "package/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(raw))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", m)
	for _, n := range names {
		write(n, p.files[n])
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// synthSD es un StructureDefinition mínimo de un tipo de recurso. La raíz de la
// herencia no declara derivation, como en R4 y R4B.
func synthSD(typ, base string, abstract bool) map[string]any {
	m := map[string]any{"resourceType": "StructureDefinition", "url": sdBase + typ, "kind": "resource", "type": typ, "abstract": abstract, "status": "active", "version": "4.0.1"}
	if base != "" {
		m["derivation"] = "specialization"
		m["baseDefinition"] = sdBase + base
	}
	return m
}

// synthSD de la herencia del fixture: Resource y DomainResource abstractos;
// Patient y Observation heredan de DomainResource; Bundle, de Resource.
func synthTypes() map[string]map[string]any {
	return map[string]map[string]any{
		"sd-Resource.json":       synthSD("Resource", "", true),
		"sd-DomainResource.json": synthSD("DomainResource", "Resource", true),
		"sd-Patient.json":        synthSD("Patient", "DomainResource", false),
		"sd-Observation.json":    synthSD("Observation", "DomainResource", false),
		"sd-Bundle.json":         synthSD("Bundle", "Resource", false),
	}
}

// synthSP arma un SearchParameter del fixture; experimental nil lo omite.
func synthSP(id, code string, bases []string, experimental any) map[string]any {
	m := map[string]any{"resourceType": "SearchParameter", "url": exNS + id, "code": code, "status": "active", "type": "token", "base": bases, "expression": "Resource.id"}
	if experimental != nil {
		m["experimental"] = experimental
	}
	return m
}

func withField(sp map[string]any, k string, v any) map[string]any {
	sp[k] = v
	return sp
}

// synthCore es el núcleo sintético de R4 (nombre y versión oficiales, para que
// fhirpkg lo reconozca), con los tipos del fixture y los SearchParameter dados.
func synthCore(sps ...map[string]any) synthPkg {
	return synthCoreOf("hl7.fhir.r4.core", "4.0.1", sps...)
}

func synthCoreOf(name, version string, sps ...map[string]any) synthPkg {
	files := synthTypes()
	for i, sp := range sps {
		files[fmt.Sprintf("sp%02d.json", i)] = sp
	}
	return synthPkg{name: name, version: version, typ: "fhir.core", fhirVersions: []string{version}, files: files}
}

// synthIG es una guía sintética de R4 que depende del núcleo.
func synthIG(name string, sps ...map[string]any) synthPkg {
	files := map[string]map[string]any{}
	for i, sp := range sps {
		files[fmt.Sprintf("sp%02d.json", i)] = sp
	}
	return synthPkg{name: name, version: "1.0.0", fhirVersions: []string{"4.0.1"}, deps: map[string]string{"hl7.fhir.r4.core": "4.0.1"}, files: files}
}

// synthLock escribe los packages en una carpeta temporal, resuelve su lock con
// fhirpkg (sin red) y lo devuelve junto con la carpeta.
func synthLock(t testing.TB, pkgs ...synthPkg) (fhirpkg.Lock, string) {
	t.Helper()
	dir := t.TempDir()
	var roots []string
	for _, p := range pkgs {
		if err := os.WriteFile(filepath.Join(dir, fhirpkg.PackageFile(p.name, p.version)), p.tgz(t), 0o644); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, p.name+"#"+p.version)
	}
	lock, err := fhirpkg.Resolve(context.Background(), roots, fhirpkg.DirRegistry{Dir: dir}, fhirpkg.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return lock, dir
}

// synthContext arma el Context de packages sintéticos.
func synthContext(t testing.TB, pkgs []synthPkg, opts ...fhirpkg.ContextOption) *fhirpkg.Context {
	t.Helper()
	lock, dir := synthLock(t, pkgs...)
	set, err := fhirpkg.Open(lock, dir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := fhirpkg.NewContext(set, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// synthSet arma las definiciones de packages sintéticos con FromContext.
func synthSet(t testing.TB, pkgs []synthPkg, opts ...fhirpkg.ContextOption) *definitions.Set {
	t.Helper()
	s, err := definitions.FromContext(synthContext(t, pkgs, opts...))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// roundTrip es Load(Encode(DataFromContext(c))).
func roundTrip(t testing.TB, c *fhirpkg.Context) *definitions.Set {
	t.Helper()
	d, err := definitions.DataFromContext(c)
	if err != nil {
		t.Fatal(err)
	}
	return loadData(t, d)
}

func loadData(t testing.TB, d *definitions.Data) *definitions.Set {
	t.Helper()
	var buf bytes.Buffer
	if err := d.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	s, err := definitions.Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func find(cs []searchindex.Conflict, typ, code string) (searchindex.Conflict, bool) {
	for _, c := range cs {
		if c.ResourceType == typ && c.Code == code {
			return c, true
		}
	}
	return searchindex.Conflict{}, false
}

func paramURL(s *definitions.Set, typ, code string) string {
	for _, p := range s.SearchParameters(typ) {
		if p.Code == code {
			return p.URL
		}
	}
	return ""
}

func ex(ids ...string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = exNS + id
	}
	sort.Strings(out)
	return out
}

var (
	patient = []string{"Patient"}
	domain  = []string{"DomainResource"}
	resrc   = []string{"Resource"}
)
