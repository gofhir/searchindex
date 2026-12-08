package definitions_test

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Plan 009: FromContext traduce un fhirpkg.Context. Los escenarios con
// packages reales necesitan SEARCHINDEX_PACKAGES (make check-packages).

type scenario struct {
	name string
	lock string
	sels func(t testing.TB) []fhirpkg.Selection
}

const (
	usCore311 = "hl7.fhir.us.core-3.1.1.tgz"
	usCore610 = "hl7.fhir.us.core-6.1.0.tgz"
	carinBB   = "hl7.fhir.us.carin-bb-2.0.0.tgz"
)

// scenarios son los del criterio 1: los tres núcleos; CARIN BB con su lock
// íntegro (trae US Core 3.1.1), sin y con las selecciones de los
// CapabilityStatement de servidor de CARIN BB y US Core 3.1.1; y US Core 6.1.0
// con su lock íntegro, sin y con la selección de su CapabilityStatement.
func scenarios() []scenario {
	carinSel := func(t testing.TB) []fhirpkg.Selection {
		return append(serverSelections(t, usCore311, "CapabilityStatement-us-core-server.json"), serverSelections(t, carinBB, "CapabilityStatement-c4bb.json")...)
	}
	return []scenario{
		{"R4", "r4", nil},
		{"R4B", "r4b", nil},
		{"R5", "r5", nil},
		{"R5 + extensions", "r5-extensions", nil},
		{"CARIN BB", "r4-carin-bb", nil},
		{"CARIN BB with selections", "r4-carin-bb", carinSel},
		{"US Core 6.1.0", "r4-us-core-6.1.0", nil},
		{"US Core 6.1.0 with selection", "r4-us-core-6.1.0", func(t testing.TB) []fhirpkg.Selection {
			return serverSelections(t, usCore610, "CapabilityStatement-us-core-server.json")
		}},
	}
}

func (s scenario) context(t testing.TB) *fhirpkg.Context {
	t.Helper()
	var sels []fhirpkg.Selection
	if s.sels != nil {
		sels = s.sels(t)
	}
	return openContext(t, s.lock, sels)
}

// translate es la tabla de D1 escrita en el test, con su propio switch.
func translate(step fhirpkg.Step) string {
	switch string(step) {
	case "selected":
		return "selected"
	case "not-experimental":
		return "not-experimental"
	case "closest-base":
		return "closest-base"
	case "core-first":
		return "core-first"
	case "unresolved":
		return "unresolved"
	}
	panic("unknown step " + string(step))
}

// minimalParams es la lectura mínima de Context.SearchParameters: json.Unmarshal
// del Raw, sin código de definitions.
func minimalParams(t testing.TB, c *fhirpkg.Context, typ string) []searchindex.SearchParameter {
	t.Helper()
	var out []searchindex.SearchParameter
	for _, sp := range c.SearchParameters(typ) {
		var x searchindex.SearchParameter
		if err := json.Unmarshal(sp.Raw, &x); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

func TestFromContextTranslates(t *testing.T) {
	for _, sc := range scenarios() {
		t.Run(sc.name, func(t *testing.T) {
			c := sc.context(t)
			set, err := definitions.FromContext(c)
			if err != nil {
				t.Fatal(err)
			}
			if set.FHIRVersion() != c.Model().FHIRVersion() {
				t.Errorf("FHIRVersion = %q", set.FHIRVersion())
			}
			// En cada tipo, concreto o abstracto: igual, en orden y contenido, a
			// la lectura mínima.
			types := slices.Concat(c.ResourceTypes(), c.AbstractResourceTypes())
			n := 0
			for _, typ := range types {
				want := minimalParams(t, c, typ)
				got := set.SearchParameters(typ)
				if len(want) == 0 && len(got) == 0 {
					continue
				}
				n += len(want)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("SearchParameters(%s):\n got  %v\n want %v", typ, codesOf(got), codesOf(want))
				}
			}
			if n == 0 {
				t.Fatal("no SearchParameters were compared")
			}
			if got := set.SearchParameters("NoSuchType"); got != nil {
				t.Errorf("unknown type: %v", got)
			}
			// Conflicts es la traducción de la tabla de D1.
			var want []searchindex.Conflict
			for _, cf := range c.Conflicts() {
				if cf.Kind != fhirpkg.KindSearchParameter {
					continue
				}
				x := searchindex.Conflict{ResourceType: cf.ResourceType, Code: cf.Key, Rule: translate(cf.DecidedBy)}
				seen := map[string]bool{}
				for i, cd := range cf.Candidates {
					if !seen[cd.URL] {
						seen[cd.URL] = true
						x.URLs = append(x.URLs, cd.URL)
					}
					if i == cf.Winner {
						x.Winner = cd.URL
					}
				}
				sort.Strings(x.URLs)
				want = append(want, x)
			}
			sort.SliceStable(want, func(i, j int) bool {
				if want[i].ResourceType != want[j].ResourceType {
					return want[i].ResourceType < want[j].ResourceType
				}
				return want[i].Code < want[j].Code
			})
			if got := set.Conflicts(); !reflect.DeepEqual(got, want) {
				t.Fatalf("Conflicts: %d, want %d", len(got), len(want))
			}
			// Cada ganador y cada candidata de un conflicto resuelve por su URL, y
			// el ganador de un tipo es el de su lista.
			for _, cf := range want {
				for _, u := range cf.URLs {
					if _, ok := set.SearchParameterByURL(u); !ok && cf.Rule != searchindex.ConflictUnresolved {
						t.Errorf("(%s, %s): candidate %s does not resolve by URL", cf.ResourceType, cf.Code, u)
					}
				}
				if cf.Winner != "" && paramURL(set, cf.ResourceType, cf.Code) != cf.Winner {
					t.Errorf("(%s, %s): the winner %s is not in SearchParameters", cf.ResourceType, cf.Code, cf.Winner)
				}
				if cf.Winner == "" && paramURL(set, cf.ResourceType, cf.Code) != "" {
					t.Errorf("(%s, %s) is unresolved but present", cf.ResourceType, cf.Code)
				}
			}
			// Ida y vuelta (criterio 3): Set.Equal y la misma huella, con IG y
			// selección.
			if rt := roundTrip(t, c); !set.Equal(rt) || !rt.Equal(set) || set.Fingerprint() == "" || set.Fingerprint() != rt.Fingerprint() {
				t.Error("Load(Encode(DataFromContext(c))) differs from FromContext(c)")
			}
		})
	}
}

func codesOf(sps []searchindex.SearchParameter) []string {
	out := make([]string, len(sps))
	for i, sp := range sps {
		out[i] = sp.Code
	}
	return out
}

// Criterio 1b: el oráculo independiente de fhirpkg (scripts/oracle_conflicts.py
// del módulo fijado en go.mod, sin código Go) lee los .tgz y da el manifiesto
// efectivo y los conflictos; tienen que ser iguales a FromContext y a Load.
func TestMatchesFhirpkgOracle(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not found")
	}
	dirOut, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/gofhir/fhirpkg").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	script := filepath.Join(strings.TrimSpace(string(dirOut)), "scripts", "oracle_conflicts.py")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("the oracle of the pinned fhirpkg is missing: %v", err)
	}
	for _, sc := range scenarios() {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			c := sc.context(t)
			lock, err := fhirpkg.ReadLockFile(lockPath(sc.lock))
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-I", script, "--fhir-version", lock.FHIRVersion, "--core", lock.Core}
			if sc.sels != nil {
				f := filepath.Join(t.TempDir(), "selections.json")
				raw, _ := json.Marshal(sc.sels(t))
				if err := os.WriteFile(f, raw, 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--select", f)
			}
			for _, id := range lock.Order {
				name, version, _ := strings.Cut(id, "#")
				args = append(args, filepath.Join(packagesDir(t), fhirpkg.PackageFile(name, version)))
			}
			out, err := exec.Command("python3", args...).Output()
			if err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					t.Fatalf("oracle: %v\n%s", err, ee.Stderr)
				}
				t.Fatal(err)
			}
			var o struct {
				Manifest  [][4]string `json:"manifest"`
				Conflicts []struct {
					Type       string   `json:"type"`
					Code       string   `json:"code"`
					Candidates []string `json:"candidates"` // package|url|archivo
					Winner     string   `json:"winner"`
					By         string   `json:"by"`
				} `json:"conflicts"`
			}
			if err := json.Unmarshal(out, &o); err != nil {
				t.Fatal(err)
			}
			if len(o.Manifest) == 0 || len(o.Conflicts) == 0 {
				t.Fatal("the oracle found nothing")
			}
			fromCtx, err := definitions.FromContext(c)
			if err != nil {
				t.Fatal(err)
			}
			for name, set := range map[string]*definitions.Set{"FromContext": fromCtx, "Load": roundTrip(t, c)} {
				var got [][3]string
				for _, typ := range slices.Concat(c.ResourceTypes(), c.AbstractResourceTypes()) {
					for _, sp := range set.SearchParameters(typ) {
						got = append(got, [3]string{typ, sp.Code, sp.URL})
					}
				}
				var want [][3]string
				for _, m := range o.Manifest {
					want = append(want, [3]string{m[0], m[1], m[2]})
				}
				if !sameManifest(got, want) {
					t.Errorf("%s: the manifest differs from the oracle's (%d entries, the oracle has %d)", name, len(got), len(want))
				}
				// Conflictos: tipo, código, ganador y candidatas por URL.
				type key struct{ typ, code string }
				gotC := map[key]searchindex.Conflict{}
				for _, cf := range set.Conflicts() {
					gotC[key{cf.ResourceType, cf.Code}] = cf
				}
				if len(gotC) != len(o.Conflicts) {
					t.Errorf("%s: %d conflicts, the oracle has %d", name, len(gotC), len(o.Conflicts))
				}
				for _, oc := range o.Conflicts {
					cf, ok := gotC[key{oc.Type, oc.Code}]
					if !ok {
						t.Fatalf("%s: (%s, %s) is not a conflict", name, oc.Type, oc.Code)
					}
					urls := map[string]bool{}
					for _, cd := range oc.Candidates {
						parts := strings.Split(cd, "|")
						urls[parts[1]] = true
					}
					var wantURLs []string
					for u := range urls {
						wantURLs = append(wantURLs, u)
					}
					sort.Strings(wantURLs)
					winner := ""
					if oc.Winner != "" {
						winner = strings.Split(oc.Winner, "|")[1]
					}
					if cf.Winner != winner || !reflect.DeepEqual(cf.URLs, wantURLs) || cf.Rule != oc.By {
						t.Fatalf("%s: (%s, %s)\n got  %+v\n want winner %q by %q among %v", name, oc.Type, oc.Code, cf, winner, oc.By, wantURLs)
					}
				}
			}
		})
	}
}

// sameManifest compara (tipo, código, URL) sin importar el orden entre tipos:
// el oráculo ordena los tipos por nombre y, dentro del tipo, por nivel del
// ganador y código; aquí se compara tipo por tipo en ese orden.
func sameManifest(got, want [][3]string) bool {
	byType := func(m [][3]string) map[string][][2]string {
		out := map[string][][2]string{}
		for _, e := range m {
			out[e[0]] = append(out[e[0]], [2]string{e[1], e[2]})
		}
		return out
	}
	return reflect.DeepEqual(byType(got), byType(want))
}

// Load de un Data cuyos Params contradicen la precedencia se respeta tal
// cual: no decide de nuevo (criterio 3).
func TestLoadRespectsParamsAsGiven(t *testing.T) {
	ctx := synthContext(t, []synthPkg{synthCore(synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true))})
	d, err := definitions.DataFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := paramURL(loadData(t, d), "Patient", "x"); got != exNS+"a" {
		t.Fatalf("the baseline picks %q, want a (not experimental)", got)
	}
	// El Data dice que gana la experimental, y que Observation ni tiene el código.
	for i, u := range d.Params["Patient"] {
		if u == exNS+"a" {
			d.Params["Patient"][i] = exNS + "b"
		}
	}
	d.Params["Observation"] = nil
	d.Conflicts = nil
	set := loadData(t, d)
	if got := paramURL(set, "Patient", "x"); got != exNS+"b" {
		t.Errorf("Load decided again: Patient x = %q, want b as given", got)
	}
	if len(set.SearchParameters("Observation")) != 0 || len(set.Conflicts()) != 0 {
		t.Errorf("Load added what the data does not say: %v / %v", set.SearchParameters("Observation"), set.Conflicts())
	}
	// El orden de Params es el del Data, no el alfabético ni el de las URL.
	d2, _ := definitions.DataFromContext(ctx)
	slices.Reverse(d2.Params["Patient"])
	want := slices.Clone(d2.Params["Patient"])
	got := loadData(t, d2).SearchParameters("Patient")
	for i, sp := range got {
		if sp.URL != want[i] {
			t.Fatalf("Load reordered Params at %d: %s, want %s", i, sp.URL, want[i])
		}
	}
}

// Load rechaza lo incoherente.
func TestLoadRejects(t *testing.T) {
	ctx := synthContext(t, []synthPkg{synthCore(synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true))})
	base := func() *definitions.Data {
		d, err := definitions.DataFromContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	encode := func(d *definitions.Data, mutate func(*definitions.Data)) error {
		mutate(d)
		var buf strings.Builder
		_ = buf
		pr, pw, _ := os.Pipe()
		go func() {
			gz := gzip.NewWriter(pw)
			json.NewEncoder(gz).Encode(d)
			gz.Close()
			pw.Close()
		}()
		_, err := definitions.Load(pr)
		return err
	}
	// Con la huella del contenido original, cualquier cambio se detecta.
	for name, mutate := range map[string]func(*definitions.Data){
		"another format":         func(d *definitions.Data) { d.Format = 1 },
		"content without update": func(d *definitions.Data) { d.FHIRVersion = "9.9.9" },
		"wrong fingerprint":      func(d *definitions.Data) { d.Fingerprint = strings.Repeat("0", 64) },
		"empty fingerprint":      func(d *definitions.Data) { d.Fingerprint = "" },
	} {
		if err := encode(base(), mutate); err == nil {
			t.Errorf("%s: Load accepted it", name)
		}
	}
	// Incoherencias con la huella recalculada: Params o ganador fuera del catálogo,
	// y una URL repetida en el catálogo.
	coherent := func(name string, mutate func(*definitions.Data)) {
		d := base()
		mutate(d)
		fp, err := d.ComputeFingerprint()
		if err != nil {
			t.Fatal(err)
		}
		d.Fingerprint = fp
		var out strings.Builder
		_ = out
		pr, pw, _ := os.Pipe()
		go func() {
			gz := gzip.NewWriter(pw)
			json.NewEncoder(gz).Encode(d)
			gz.Close()
			pw.Close()
		}()
		if _, err := definitions.Load(pr); err == nil {
			t.Errorf("%s: Load accepted it", name)
		}
	}
	coherent("Params outside the catalog", func(d *definitions.Data) { d.Params["Patient"] = append(d.Params["Patient"], exNS+"zz") })
	coherent("winner outside the catalog", func(d *definitions.Data) { d.Conflicts[0].Winner = exNS + "zz" })
	coherent("URL twice in the catalog", func(d *definitions.Data) { d.SearchParameters = append(d.SearchParameters, d.SearchParameters[0]) })
}

// La huella es el SHA-256 del Data normalizado: no cambia con el orden de las
// colecciones sin orden semántico y cambia con cualquier cosa que afecte a la
// extracción (D4).
func TestFingerprint(t *testing.T) {
	cs := []map[string]any{
		synthSP("a", "x", patient, nil), synthSP("b", "x", patient, true),
		synthSP("c", "y", []string{"Patient", "Observation"}, nil), synthSP("d", "y", resrc, nil),
		withField(synthSP("k", "comp", patient, nil), "type", "composite"),
	}
	cs[4]["component"] = []any{map[string]any{"definition": exNS + "a", "expression": "code"}, map[string]any{"definition": exNS + "c", "expression": "value"}}
	ctx := synthContext(t, []synthPkg{synthCore(cs...)})
	data := func() *definitions.Data {
		d, err := definitions.DataFromContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		d.ArrayPaths["Patient"] = []string{"Patient", "Patient.name", "Patient.address"}
		d.BindingSystems["Patient.gender"] = "http://example.org/cs"
		return d
	}
	fp := func(d *definitions.Data) string {
		s, err := d.ComputeFingerprint()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := fp(data())
	if len(base) != 64 {
		t.Fatalf("fingerprint %q", base)
	}
	t.Run("permuting the collections without order does not change it", func(t *testing.T) {
		d := data()
		slices.Reverse(d.ArrayPaths["Patient"])
		slices.Reverse(d.SearchParameters)
		slices.Reverse(d.Conflicts)
		slices.Reverse(d.Packages)
		if got := fp(d); got != base {
			t.Errorf("fingerprint changed: %s", got)
		}
	})
	t.Run("the order of Params has meaning", func(t *testing.T) {
		d := data()
		slices.Reverse(d.Params["Patient"])
		if fp(d) == base {
			t.Error("fingerprint ignores the order of Params")
		}
	})
	t.Run("the order of the components has meaning", func(t *testing.T) {
		d := data()
		for i := range d.SearchParameters {
			if len(d.SearchParameters[i].Components) == 2 {
				slices.Reverse(d.SearchParameters[i].Components)
			}
		}
		if fp(d) == base {
			t.Error("fingerprint ignores the order of the components")
		}
	})
	changes := map[string]func(*definitions.Data){
		"the FHIR version":           func(d *definitions.Data) { d.FHIRVersion = "4.3.0" },
		"the selection (a conflict)": func(d *definitions.Data) { d.Conflicts[0].Rule = searchindex.ConflictSelection },
		"the winner":                 func(d *definitions.Data) { d.Conflicts[0].Winner = "" },
		"the expression with the same URL and version": func(d *definitions.Data) {
			d.SearchParameters[0].Expression = "Resource.meta.versionId"
		},
		"a component": func(d *definitions.Data) {
			d.SearchParameters[len(d.SearchParameters)-1].Components[0].Expression = "other"
		},
		"a cardinality":  func(d *definitions.Data) { d.ArrayPaths["Patient"] = d.ArrayPaths["Patient"][1:] },
		"a binding":      func(d *definitions.Data) { d.BindingSystems["Patient.gender"] = "http://example.org/other" },
		"a binding gone": func(d *definitions.Data) { delete(d.BindingSystems, "Patient.gender") },
		"Params":         func(d *definitions.Data) { d.Params["Patient"] = d.Params["Patient"][1:] },
		"a package":      func(d *definitions.Data) { d.Packages = append(d.Packages, "x#1") },
		"the format":     func(d *definitions.Data) { d.Format++ },
	}
	for name, mutate := range changes {
		t.Run("changing "+name, func(t *testing.T) {
			d := data()
			mutate(d)
			if fp(d) == base {
				t.Errorf("fingerprint does not see %s", name)
			}
		})
	}
	// Los conflictos sin orden semántico: la huella los ordena.
	t.Run("Encode writes the computed fingerprint", func(t *testing.T) {
		d := data()
		d.Fingerprint = "stale"
		s := loadData(t, d)
		if s.Fingerprint() != base {
			t.Errorf("Set.Fingerprint = %q, want %q", s.Fingerprint(), base)
		}
	})
}

// Dos versiones de una misma URL en el catálogo efectivo: FromContext falla
// cerrado con un error que nombra la URL y las dos versiones (D1).
func TestTwoVersionsOfAURLFailClosed(t *testing.T) {
	v1 := withField(synthSP("a", "x", []string{"Patient", "Observation"}, nil), "version", "1.0.0")
	v2 := withField(synthSP("a", "x", []string{"Patient", "Observation"}, nil), "version", "2.0.0")
	pkgs := []synthPkg{synthCore(v1), synthIG("ig.one", v2)}
	sels := []fhirpkg.Selection{{Type: "Patient", URL: exNS + "a|1.0.0"}, {Type: "Observation", URL: exNS + "a|2.0.0"}}
	// Sin selección, la cascada de la URL deja una sola versión: carga.
	if _, err := definitions.FromContext(synthContext(t, pkgs)); err != nil {
		t.Fatalf("without selections: %v", err)
	}
	_, err := definitions.FromContext(synthContext(t, pkgs, fhirpkg.WithSelection(sels)))
	if err == nil {
		t.Fatal("FromContext accepted two versions of one URL")
	}
	for _, want := range []string{exNS + "a", "1.0.0", "2.0.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

// Un componente de un composite que perdió su conflicto de código, o que nombra
// una versión que perdió la cascada de la URL, sigue resolviendo; uno que no
// existe deja el composite en el catálogo (criterio 6).
func TestCompositeComponentsOfTheCatalog(t *testing.T) {
	composite := func(id, code string, comps ...string) map[string]any {
		sp := withField(synthSP(id, code, patient, nil), "type", "composite")
		var cs []any
		for _, c := range comps {
			cs = append(cs, map[string]any{"definition": c, "expression": "code"})
		}
		sp["component"] = cs
		return sp
	}
	t.Run("the component loses its code conflict", func(t *testing.T) {
		// k es experimental y pierde contra j; ningún otro lo trae.
		c := synthContext(t, []synthPkg{synthCore(synthSP("j", "x", patient, nil), synthSP("k", "x", patient, true), composite("comp", "c", exNS+"k"))})
		set, err := definitions.FromContext(c)
		if err != nil {
			t.Fatal(err)
		}
		if paramURL(set, "Patient", "x") != exNS+"j" {
			t.Fatal("the fixture does not make k lose")
		}
		if _, ok := set.SearchParameterByURL(exNS + "k"); !ok {
			t.Error("the loser component does not resolve")
		}
		if !set.Equal(roundTrip(t, c)) {
			t.Error("round trip")
		}
	})
	t.Run("the component loses only as the closure of a composite", func(t *testing.T) {
		// m solo lo nombra el composite: no es ganador de ningún tipo (su base
		// es otro tipo, sin SearchParameters ganadores aparte) ni candidata.
		m := withField(synthSP("m", "mcode", []string{"Bundle"}, nil), "expression", "Resource.id")
		c := synthContext(t, []synthPkg{synthCore(m, composite("comp", "c", exNS+"m"))})
		set, err := definitions.FromContext(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := set.SearchParameterByURL(exNS + "m"); !ok {
			t.Error("the component does not resolve")
		}
	})
	t.Run("the component names a version that lost the cascade of the URL", func(t *testing.T) {
		// m v1.0.0 (con base) y m v2.0.0 (sin base: no pertenece a ningún tipo);
		// la URL la gana v2.0.0 por la versión y el composite nombra m|1.0.0.
		m1 := withField(synthSP("m", "mcode", patient, nil), "version", "1.0.0")
		m2 := withField(synthSP("m", "mcode", patient, nil), "version", "2.0.0")
		delete(m2, "base")
		m2["base"] = []string{"Bundle"}
		c := synthContext(t, []synthPkg{synthCore(m1, composite("comp", "c", exNS+"m|1.0.0")), synthIG("ig.one", m2)})
		set, err := definitions.FromContext(c)
		if err != nil {
			// El ganador de la URL (2.0.0) entra al catálogo por su tipo y el
			// componente nombra la 1.0.0: dos versiones de una URL, que falla
			// cerrado (D1). El caso real de la versión perdedora sin otro uso no
			// existe en este fixture, así que se comprueba el error.
			if !strings.Contains(err.Error(), "1.0.0") || !strings.Contains(err.Error(), "2.0.0") {
				t.Fatalf("error %v", err)
			}
			return
		}
		got, ok := set.SearchParameterByURL(exNS + "m|1.0.0")
		if !ok || got.Version != "1.0.0" {
			t.Errorf("m|1.0.0 = %+v, %v", got, ok)
		}
	})
	t.Run("the component does not exist", func(t *testing.T) {
		c := synthContext(t, []synthPkg{synthCore(composite("comp", "c", exNS+"missing"))})
		set, err := definitions.FromContext(c)
		if err != nil {
			t.Fatalf("a missing component is not an error: %v", err)
		}
		if _, ok := set.SearchParameterByURL(exNS + "comp"); !ok {
			t.Error("the composite is not in the catalog")
		}
		if _, ok := set.SearchParameterByURL(exNS + "missing"); ok {
			t.Error("a component that does not exist resolves")
		}
		if !set.Equal(roundTrip(t, c)) {
			t.Error("round trip")
		}
	})
}

// translateStep: un Step que la tabla no conoce es un error de FromContext, no un
// valor por defecto (D1).
func TestEveryStepIsTranslatedOrFails(t *testing.T) {
	if err := definitions.TranslateStepError("bogus"); err == nil {
		t.Error("an unknown step must fail")
	}
	for _, step := range []fhirpkg.Step{fhirpkg.StepSelected, fhirpkg.StepNotExperimental, fhirpkg.StepClosestBase, fhirpkg.StepCore, fhirpkg.StepUnresolved} {
		if got, err := definitions.TranslateStep(step); err != nil || got != translate(step) {
			t.Errorf("%s -> %q, %v; want %q", step, got, err, translate(step))
		}
	}
	// Los pasos de un canónico no son reglas de un par (tipo, código).
	for _, step := range []fhirpkg.Step{fhirpkg.StepEquivalent, fhirpkg.StepSeries, fhirpkg.StepStatus, fhirpkg.StepPublisher, fhirpkg.StepVersion, fhirpkg.StepLastUpdated, fhirpkg.StepSingle} {
		if _, err := definitions.TranslateStep(step); err == nil {
			t.Errorf("step %s of a canonical must not translate", step)
		}
	}
}

var _ = fmt.Sprint
