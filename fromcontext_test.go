package searchindex_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpkg"
	r4 "github.com/gofhir/models/r4/v2"
	r4b "github.com/gofhir/models/r4b/v2"
	r5 "github.com/gofhir/models/r5/v2"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Plan 009: las definiciones salen de un fhirpkg.Context. Estos tests abren los
// locks de definitions/locks y definitions/testdata/locks con la API pública de
// fhirpkg y los packages de SEARCHINDEX_PACKAGES (make check-packages).

// openLock abre un lock versionado y arma su Context con las selecciones dadas.
func openLock(t testing.TB, name string, sels []fhirpkg.Selection) *fhirpkg.Context {
	t.Helper()
	dir := packagesDir(t)
	file := filepath.Join("definitions", "testdata", "locks", name+".lock")
	if _, err := os.Stat(file); err != nil {
		file = filepath.Join("definitions", "locks", name+".lock")
	}
	lock, err := fhirpkg.ReadLockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	set, err := fhirpkg.Open(lock, dir)
	if err != nil {
		t.Fatal(err)
	}
	var opts []fhirpkg.ContextOption
	if sels != nil {
		opts = append(opts, fhirpkg.WithSelection(sels))
	}
	c, err := fhirpkg.NewContext(set, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// usCoreSet son las definiciones de R4 con US Core 6.1.0 (su lock íntegro).
func usCoreSet(t testing.TB, sels []fhirpkg.Selection) *definitions.Set {
	t.Helper()
	set, err := definitions.FromContext(openLock(t, "r4-us-core-6.1.0", sels))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// serverSelections son los pares (tipo, definition) de un CapabilityStatement
// de un package, leídos del .tgz sin pasar por definitions.
func serverSelections(t testing.TB, tgz, csFile string) []fhirpkg.Selection {
	t.Helper()
	f, err := os.Open(filepath.Join(packagesDir(t), tgz))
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
		if errors.Is(err, io.EOF) {
			t.Fatalf("%s is not in %s", csFile, tgz)
		}
		if err != nil {
			t.Fatal(err)
		}
		if path.Dir(h.Name) != "package" || path.Base(h.Name) != csFile {
			continue
		}
		raw, _ := io.ReadAll(tr)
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
}

// minimalDefs es la lectura mínima de un Context: SearchParameters de
// json.Unmarshal del Raw, y Conflicts, SearchParameterByURL y
// AllSearchParameters de la API pública de fhirpkg, sin el código de
// definitions. IsArrayElement y BindingSystem no cambian lo que se compara y se
// toman del Set.
type minimalDefs struct {
	*definitions.Set
	c *fhirpkg.Context
}

func (m minimalDefs) read(raw []byte) searchindex.SearchParameter {
	var sp searchindex.SearchParameter
	if err := json.Unmarshal(raw, &sp); err != nil {
		panic(err)
	}
	return sp
}

func (m minimalDefs) SearchParameters(typ string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range m.c.SearchParameters(typ) {
		out = append(out, m.read(sp.Raw))
	}
	return out
}

func (m minimalDefs) Conflicts() []searchindex.Conflict {
	var out []searchindex.Conflict
	for _, cf := range m.c.Conflicts() {
		if cf.Kind != fhirpkg.KindSearchParameter {
			continue
		}
		x := searchindex.Conflict{ResourceType: cf.ResourceType, Code: cf.Key, Rule: string(cf.DecidedBy)}
		for i, cd := range cf.Candidates {
			if !slices.Contains(x.URLs, cd.URL) {
				x.URLs = append(x.URLs, cd.URL)
			}
			if i == cf.Winner {
				x.Winner = cd.URL
			}
		}
		slices.Sort(x.URLs)
		out = append(out, x)
	}
	return out
}

func (m minimalDefs) SearchParameterByURL(canonical string) (searchindex.SearchParameter, bool) {
	res, err := m.c.Resolve("SearchParameter", canonical)
	if err != nil {
		return searchindex.SearchParameter{}, false
	}
	return m.read(res.Resource.Raw), true
}

func (m minimalDefs) AllSearchParameters() []searchindex.SearchParameter {
	// Lo que New revisa son los composites: los de todos los tipos y los que
	// nombra un conflicto.
	seen := map[string]bool{}
	var out []searchindex.SearchParameter
	add := func(sp searchindex.SearchParameter) {
		if !seen[sp.URL] {
			seen[sp.URL] = true
			out = append(out, sp)
		}
	}
	for _, typ := range slices.Concat(m.c.ResourceTypes(), m.c.AbstractResourceTypes()) {
		for _, sp := range m.SearchParameters(typ) {
			add(sp)
		}
	}
	for _, cf := range m.Conflicts() {
		for _, u := range cf.URLs {
			if sp, ok := m.SearchParameterByURL(u); ok {
				add(sp)
			}
		}
	}
	for i := 0; i < len(out); i++ { // el cierre de los componentes
		for _, comp := range out[i].Components {
			if sp, ok := m.SearchParameterByURL(comp.Definition); ok {
				add(sp)
			}
		}
	}
	return out
}

// Criterio 1: Unsupported del extractor es igual con FromContext y con la
// lectura mínima del Context, en las versiones y con IG y selección.
func TestUnsupportedFromContextEqualsTheMinimalReading(t *testing.T) {
	carinSel := append(serverSelections(t, "hl7.fhir.us.core-3.1.1.tgz", "CapabilityStatement-us-core-server.json"),
		serverSelections(t, "hl7.fhir.us.carin-bb-2.0.0.tgz", "CapabilityStatement-c4bb.json")...)
	cases := []struct {
		name  string
		lock  string
		sels  []fhirpkg.Selection
		model fhirpath.Model
	}{
		{"R4", "r4", nil, r4.FHIRPathModel()},
		{"R4B", "r4b", nil, r4b.FHIRPathModel()},
		{"R5", "r5", nil, r5.FHIRPathModel()},
		{"US Core 6.1.0", "r4-us-core-6.1.0", nil, r4.FHIRPathModel()},
		{"CARIN BB", "r4-carin-bb", nil, r4.FHIRPathModel()},
		{"CARIN BB with selections", "r4-carin-bb", carinSel, r4.FHIRPathModel()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := openLock(t, c.lock, c.sels)
			set, err := definitions.FromContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			a, err := searchindex.New(searchindex.Config{Definitions: set, Model: c.model})
			if err != nil {
				t.Fatal(err)
			}
			b, err := searchindex.New(searchindex.Config{Definitions: minimalDefs{set, ctx}, Model: c.model})
			if err != nil {
				t.Fatal(err)
			}
			if got, want := a.Unsupported(), b.Unsupported(); !reflect.DeepEqual(got, want) {
				t.Errorf("Unsupported differs: %d entries with FromContext, %d with the minimal reading", len(got), len(want))
				for i := 0; i < min(len(got), len(want)); i++ {
					if !reflect.DeepEqual(got[i], want[i]) {
						t.Fatalf("first difference:\n FromContext %+v\n minimal     %+v", got[i], want[i])
					}
				}
			}
			// Con R4, US Core 6.1.0 y CARIN BB sin selección no hay nada sin resolver ni sin expresión
			// (el paso del núcleo decide todo): la igualdad vale igual.
			if len(a.Unsupported()) == 0 && c.name != "R4" && c.name != "US Core 6.1.0" && c.name != "CARIN BB" {
				t.Error("the comparison has nothing in Unsupported")
			}
		})
	}
}

// Un composite cuyo componente no existe queda en el catálogo (FromContext no
// falla) y el extractor lo informa en Unsupported: «definition not found»
// (plan 009, D6). Se parte de los datos del núcleo R4 y se le agrega el
// composite.
func TestMissingCompositeComponentIsUnsupported(t *testing.T) {
	d, err := definitions.DataFromContext(openLock(t, "r4", nil))
	if err != nil {
		t.Fatal(err)
	}
	const url = "http://example.org/SearchParameter/needs-a-missing-component"
	d.SearchParameters = append(d.SearchParameters, searchindex.SearchParameter{
		URL: url, Code: "needs-missing", Type: "composite", Base: []string{"Observation"}, Expression: "Observation",
		Components: []searchindex.Component{{Definition: "http://example.org/SearchParameter/missing", Expression: "code"}},
	})
	d.Params["Observation"] = append(d.Params["Observation"], url)
	var buf bytes.Buffer
	if err := d.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	set, err := definitions.Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: set, Model: r4.FHIRPathModel()})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range e.Unsupported() {
		if u.Param == "needs-missing" && strings.Contains(u.Reason, "definition not found") {
			found = true
		}
	}
	if !found {
		t.Errorf("no «definition not found» entry: %+v", e.Unsupported())
	}
}
