package definitions_test

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gofhir/searchindex/definitions"
)

// TestEmbeddedMatchesPackages verifica que los datos embebidos son idénticos
// a cargar los packages oficiales en tiempo de ejecución (regla de datos
// derivados de NUCLEO.md). Necesita los packages: make check-packages los
// descarga y define SEARCHINDEX_PACKAGES.
func TestEmbeddedMatchesPackages(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set; run make check-packages")
	}
	cases := []struct {
		name     string
		embedded func() (*definitions.Set, error)
		pattern  string
	}{
		{"R4", definitions.R4, "hl7.fhir.r4.core-*.tgz"},
		{"R4B", definitions.R4B, "hl7.fhir.r4b.core-*.tgz"},
		{"R5", definitions.R5, "hl7.fhir.r5.core-*.tgz"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files, _ := filepath.Glob(filepath.Join(dir, c.pattern))
			if len(files) != 1 {
				t.Fatalf("expected one %s package in %s, found %d", c.pattern, dir, len(files))
			}
			runtime, err := definitions.LoadPackages(files[0])
			if err != nil {
				t.Fatal(err)
			}
			embedded, err := c.embedded()
			if err != nil {
				t.Fatal(err)
			}
			if embedded.FHIRVersion() != runtime.FHIRVersion() {
				t.Errorf("version: embedded %q, package %q", embedded.FHIRVersion(), runtime.FHIRVersion())
			}
			if !reflect.DeepEqual(embedded.Packages(), runtime.Packages()) {
				t.Errorf("packages: embebidos %v, cargados %v", embedded.Packages(), runtime.Packages())
			}
			if !embedded.Equal(runtime) {
				t.Error("embedded definitions differ from the package: regenerate with scripts/gendefs.sh")
			}
		})
	}
}

// synthPackage escribe un .tgz mínimo con package.json, un StructureDefinition
// (para que haya tipos base) y los SearchParameter dados.
func synthPackage(t *testing.T, dir, name, version string, fhirVersions []string, sps ...map[string]any) string {
	t.Helper()
	manifest := map[string]any{"name": name, "version": version}
	if fhirVersions != nil {
		manifest["fhirVersions"] = fhirVersions
	}
	files := map[string]any{
		"package.json": manifest,
		"sd.json": map[string]any{
			"resourceType": "StructureDefinition", "kind": "resource", "derivation": "specialization",
			"type": "Patient", "baseDefinition": "http://hl7.org/fhir/StructureDefinition/DomainResource",
		},
	}
	for i, sp := range sps {
		sp["resourceType"] = "SearchParameter"
		files[fmt.Sprintf("sp%d.json", i)] = sp
	}
	file := filepath.Join(dir, name+"-"+version+".tgz")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for n, v := range files {
		raw, _ := json.Marshal(v)
		if err := tw.WriteHeader(&tar.Header{Name: "package/" + n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(raw))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return file
}

func sp(url, code, status, version, expression string) map[string]any {
	m := map[string]any{"url": url, "code": code, "status": status, "type": "token", "base": []string{"Patient"}, "expression": expression}
	if version != "" {
		m["version"] = version
	}
	return m
}

func TestLoadPackagesVersionSynthetic(t *testing.T) {
	dir := t.TempDir()
	core := synthPackage(t, dir, "hl7.fhir.r4.core", "4.0.1", nil)
	cases := []struct {
		name    string
		pkg     string
		wantErr string
	}{
		{"family package without fhirVersions", synthPackage(t, dir, "hl7.fhir.r4.examples", "4.0.1", nil), ""},
		{"family package with another version", synthPackage(t, dir, "hl7.fhir.r4.expansions", "4.0.0", nil), "family"},
		{"foreign package without fhirVersions", synthPackage(t, dir, "example.ig", "1.0.0", nil), "does not declare fhirVersions"},
		{"IG of the same series", synthPackage(t, dir, "ig.same", "1.0.0", []string{"4.0.0"}), ""},
		{"IG of another series", synthPackage(t, dir, "ig.other", "1.0.0", []string{"5.0.0"}), "is for FHIR 5.0.0"},
		{"multiversion IG with one match", synthPackage(t, dir, "ig.multi", "1.0.0", []string{"5.0.0", "4.0.1"}), ""},
		{"multiversion IG without match", synthPackage(t, dir, "ig.nomatch", "1.0.0", []string{"4.3.0", "5.0.0"}), "is for FHIR"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set, err := definitions.LoadPackages(core, c.pkg)
			if c.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				if set.FHIRVersion() != "4.0.1" {
					t.Errorf("version %q", set.FHIRVersion())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
	t.Run("first package that is not a core and declares nothing", func(t *testing.T) {
		if _, err := definitions.LoadPackages(synthPackage(t, dir, "ig.first", "1.0.0", nil)); err == nil {
			t.Fatal("expected an error")
		}
	})
	t.Run("first package is an IG with fhirVersions", func(t *testing.T) {
		set, err := definitions.LoadPackages(synthPackage(t, dir, "ig.first2", "1.0.0", []string{"4.3.0"}))
		if err != nil || set.FHIRVersion() != "4.3.0" {
			t.Fatalf("%v %v", set, err)
		}
	})
}

func TestLoadPackagesDuplicateURL(t *testing.T) {
	const u = "http://example.org/SearchParameter/x"
	cases := []struct {
		name         string
		a, b         map[string]any
		wantExpr     string // la expresión que queda
		wantStep     string
		wantKept     string // "a" o "b"
		wantErr      string
		wantOverride bool
	}{
		{name: "same content, different status", a: sp(u, "x", "draft", "1.0.0", "Patient.a"), b: sp(u, "x", "active", "1.0.0", "Patient.a"), wantExpr: "Patient.a", wantStep: "status", wantKept: "b", wantOverride: true},
		{name: "identical", a: sp(u, "x", "active", "1.0.0", "Patient.a"), b: sp(u, "x", "active", "1.0.0", "Patient.a"), wantExpr: "Patient.a", wantStep: "identical", wantKept: "a", wantOverride: true},
		{name: "status active over draft", a: sp(u, "x", "draft", "9.0.0", "Patient.a"), b: sp(u, "x", "active", "1.0.0", "Patient.b"), wantExpr: "Patient.b", wantStep: "status", wantKept: "b", wantOverride: true},
		{name: "status active over draft, first wins", a: sp(u, "x", "active", "", "Patient.a"), b: sp(u, "x", "draft", "", "Patient.b"), wantExpr: "Patient.a", wantStep: "status", wantKept: "a", wantOverride: true},
		{name: "draft over retired", a: sp(u, "x", "retired", "", "Patient.a"), b: sp(u, "x", "draft", "", "Patient.b"), wantExpr: "Patient.b", wantStep: "status", wantKept: "b", wantOverride: true},
		{name: "draft over unknown", a: sp(u, "x", "unknown", "", "Patient.a"), b: sp(u, "x", "draft", "", "Patient.b"), wantExpr: "Patient.b", wantStep: "status", wantKept: "b", wantOverride: true},
		{name: "higher semver", a: sp(u, "x", "active", "1.2.0", "Patient.a"), b: sp(u, "x", "active", "1.10.0", "Patient.b"), wantExpr: "Patient.b", wantStep: "version", wantKept: "b", wantOverride: true},
		{name: "release over prerelease", a: sp(u, "x", "active", "1.0.0", "Patient.a"), b: sp(u, "x", "active", "1.0.0-rc.1", "Patient.b"), wantExpr: "Patient.a", wantStep: "version", wantKept: "a", wantOverride: true},
		{name: "prerelease order", a: sp(u, "x", "active", "1.0.0-rc.2", "Patient.a"), b: sp(u, "x", "active", "1.0.0-rc.10", "Patient.b"), wantExpr: "Patient.b", wantStep: "version", wantKept: "b", wantOverride: true},
		{name: "non semver versions that differ", a: sp(u, "x", "active", "2024-01", "Patient.a"), b: sp(u, "x", "active", "1.0.0", "Patient.b"), wantErr: "not semver"},
		{name: "one version empty and one not", a: sp(u, "x", "active", "", "Patient.a"), b: sp(u, "x", "active", "1.0.0", "Patient.b"), wantErr: "not semver"},
		{name: "tie", a: sp(u, "x", "active", "1.0.0", "Patient.a"), b: sp(u, "x", "active", "1.0.0", "Patient.b"), wantErr: "different content"},
		{name: "tie without version", a: sp(u, "x", "active", "", "Patient.a"), b: sp(u, "x", "active", "", "Patient.b"), wantErr: "different content"},
		{name: "build metadata does not count", a: sp(u, "x", "active", "1.0.0+a", "Patient.a"), b: sp(u, "x", "active", "1.0.0+a", "Patient.b"), wantErr: "different content"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			core := synthPackage(t, dir, "hl7.fhir.r4.core", "4.0.1", nil, c.a)
			ig := synthPackage(t, dir, "ig.b", "1.0.0", []string{"4.0.1"}, c.b)
			set, err := definitions.LoadPackages(core, ig)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) || !strings.Contains(err.Error(), u) {
					t.Fatalf("error %v, want it to contain %q and the URL", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := set.SearchParameterByURL(u)
			if !ok || got.Expression != c.wantExpr {
				t.Fatalf("kept %+v, want expression %q", got, c.wantExpr)
			}
			if n := len(set.AllSearchParameters()); n != 1 {
				t.Errorf("%d search parameters, want 1", n)
			}
			kept, dropped := "hl7.fhir.r4.core@4.0.1", "ig.b@1.0.0"
			if c.wantKept == "b" {
				kept, dropped = dropped, kept
			}
			want := []definitions.Override{{URL: u, Kept: kept, Dropped: dropped, Step: c.wantStep}}
			if !reflect.DeepEqual(set.Overrides(), want) {
				t.Errorf("overrides %+v, want %+v", set.Overrides(), want)
			}
		})
	}
	t.Run("order of the packages does not change the winner", func(t *testing.T) {
		dir := t.TempDir()
		a, b := sp(u, "x", "draft", "", "Patient.a"), sp(u, "x", "active", "", "Patient.b")
		p1 := synthPackage(t, dir, "hl7.fhir.r4.core", "4.0.1", nil, a)
		p2 := synthPackage(t, dir, "ig.b", "1.0.0", []string{"4.0.1"}, b)
		p3 := synthPackage(t, dir, "ig.c", "1.0.0", []string{"4.0.1"}, sp(u, "x", "active", "", "Patient.b"))
		set, err := definitions.LoadPackages(p1, p2, p3)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := set.SearchParameterByURL(u); got.Expression != "Patient.b" {
			t.Errorf("kept %q", got.Expression)
		}
		if n := len(set.Overrides()); n != 2 {
			t.Errorf("%d overrides, want 2", n)
		}
	})
}

// TestLoadPackagesRealSets carga los packages oficiales en las combinaciones
// reales de cada versión (plan 005, §3.4). Necesita SEARCHINDEX_PACKAGES.
func TestLoadPackagesRealSets(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set; run make check-packages")
	}
	pkg := func(names ...string) []string {
		var out []string
		for _, n := range names {
			out = append(out, filepath.Join(dir, n+".tgz"))
		}
		return out
	}
	t.Run("R4 core, examples, expansions and the IGs", func(t *testing.T) {
		set, err := definitions.LoadPackages(pkg("hl7.fhir.r4.core-4.0.1", "hl7.fhir.r4.examples-4.0.1", "hl7.fhir.r4.expansions-4.0.1",
			"hl7.fhir.uv.extensions.r4-5.2.0", "hl7.terminology.r4-6.2.0", "hl7.fhir.xver-extensions-0.1.0")...)
		if err != nil {
			t.Fatal(err)
		}
		// Los packages de ejemplos y de expansiones repiten los SearchParameter
		// del núcleo, idénticos: cada copia queda como descartada.
		var ov []definitions.Override
		for _, o := range set.Overrides() {
			if o.Dropped == "hl7.fhir.r4.examples@4.0.1" || o.Dropped == "hl7.fhir.r4.expansions@4.0.1" {
				continue
			}
			if o.Step == "identical" {
				t.Errorf("identical repetition outside the core family: %+v", o)
				continue
			}
			ov = append(ov, o)
		}
		if len(ov) != 13 {
			t.Fatalf("%d overrides, want 13: %+v", len(ov), ov)
		}
		for _, o := range ov {
			if o.Kept != "hl7.fhir.uv.extensions.r4@5.2.0" || o.Dropped != "hl7.fhir.r4.core@4.0.1" || o.Step != "status" {
				t.Errorf("unexpected override %+v", o)
			}
		}
		age, ok := set.SearchParameterByURL("http://hl7.org/fhir/SearchParameter/patient-extensions-Patient-age")
		if !ok || age.Expression == "" {
			t.Errorf("Patient-age: %+v, want the IG definition with an expression", age)
		}
	})
	t.Run("R4B", func(t *testing.T) {
		set, err := definitions.LoadPackages(pkg("hl7.fhir.r4b.core-4.3.0", "hl7.fhir.r4b.examples-4.3.0", "hl7.fhir.r4b.expansions-4.3.0")...)
		if err != nil {
			t.Fatal(err)
		}
		// El package de ejemplos de R4B repite 21 SearchParameter del núcleo con
		// la versión 4.3.0-cibuild: gana la versión publicada, 4.3.0.
		versions := 0
		for _, o := range set.Overrides() {
			switch {
			case o.Step == "identical":
			case o.Step == "version" && o.Kept == "hl7.fhir.r4b.core@4.3.0" && o.Dropped == "hl7.fhir.r4b.examples@4.3.0":
				versions++
			default:
				t.Errorf("override: %+v", o)
			}
		}
		if versions != 21 {
			t.Errorf("%d version decisions, want 21", versions)
		}
		// Las IG de extensiones de R4 y R5 no son de la serie 4.3.
		if _, err := definitions.LoadPackages(pkg("hl7.fhir.r4b.core-4.3.0", "hl7.fhir.uv.extensions.r4-5.2.0")...); err == nil {
			t.Error("expected an error loading the R4 extensions IG over R4B")
		}
	})
	t.Run("R5", func(t *testing.T) {
		set, err := definitions.LoadPackages(pkg("hl7.fhir.r5.core-5.0.0", "hl7.fhir.r5.examples-5.0.0", "hl7.fhir.r5.expansions-5.0.0",
			"hl7.fhir.uv.extensions.r5-5.2.0", "hl7.terminology.r5-7.1.0", "hl7.fhir.xver-extensions-0.1.0")...)
		if err == nil {
			t.Fatalf("xver-extensions is for R4 (fhirVersions 4.0.1); expected an error, got %d overrides", len(set.Overrides()))
		}
		set, err = definitions.LoadPackages(pkg("hl7.fhir.r5.core-5.0.0", "hl7.fhir.r5.examples-5.0.0", "hl7.fhir.r5.expansions-5.0.0",
			"hl7.fhir.uv.extensions.r5-5.2.0", "hl7.terminology.r5-7.1.0")...)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range set.Overrides() {
			if o.Step != "identical" {
				t.Errorf("override: %+v", o)
			}
		}
		// Dos versiones de la misma IG: 19 URL comunes, con distinto contenido.
		set, err = definitions.LoadPackages(pkg("hl7.fhir.r5.core-5.0.0", "hl7.fhir.uv.extensions.r5-5.2.0", "hl7.fhir.uv.extensions-5.3.0")...)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(set.Overrides()); n != 19 {
			t.Errorf("%d overrides, want 19", n)
		}
		for _, o := range set.Overrides() {
			if o.Step != "status" && o.Step != "version" {
				t.Errorf("override: %+v", o)
			}
		}
	})
}

// TestLoadPackagesOrderIndependent: el resultado (Set y Overrides) es el mismo
// en todas las permutaciones de las guías; el núcleo sigue siendo el primero
// (plan 005, R1-1).
func TestLoadPackagesOrderIndependent(t *testing.T) {
	const u = "http://example.org/SearchParameter/x"
	const v = "http://example.org/SearchParameter/y"
	cases := []struct {
		name     string
		sps      [][]map[string]any // una lista por guía
		wantExpr string             // "" si se espera error
	}{
		{"two draft ties before an active (Codex)", [][]map[string]any{
			{sp(u, "x", "draft", "1.0.0", "Patient.a")},
			{sp(u, "x", "draft", "1.0.0", "Patient.b")},
			{sp(u, "x", "active", "1.0.0", "Patient.c")},
		}, "Patient.c"},
		{"versions across three IGs", [][]map[string]any{
			{sp(u, "x", "active", "1.2.0", "Patient.a")},
			{sp(u, "x", "active", "1.10.0", "Patient.b")},
			{sp(u, "x", "active", "1.9.0", "Patient.c")},
		}, "Patient.b"},
		{"identical copies and a lower one", [][]map[string]any{
			{sp(u, "x", "active", "2.0.0", "Patient.a")},
			{sp(u, "x", "active", "2.0.0", "Patient.a")},
			{sp(u, "x", "active", "1.0.0", "Patient.b"), sp(v, "y", "draft", "", "Patient.v")},
		}, "Patient.a"},
		{"two identical drafts and an active (R2-2)", [][]map[string]any{
			{sp(u, "x", "draft", "1.0.0", "Patient.a")},
			{sp(u, "x", "draft", "1.0.0", "Patient.a")},
			{sp(u, "x", "active", "1.0.0", "Patient.c")},
		}, "Patient.c"},
		// Los grupos perdedores {b, d} y {c}: sin ordenar por Dropped, d iría antes que c.
		{"order of overrides by Dropped (R2-3)", [][]map[string]any{
			{sp(u, "x", "active", "1.0.0", "Patient.a")},
			{sp(u, "x", "draft", "1.0.0", "Patient.b")},
			{sp(u, "x", "retired", "1.0.0", "Patient.c")},
			{sp(u, "x", "draft", "1.0.0", "Patient.b")},
		}, "Patient.a"},
		{"tie at the top is an error", [][]map[string]any{
			{sp(u, "x", "active", "1.0.0", "Patient.a")},
			{sp(u, "x", "active", "1.0.0", "Patient.b")},
			{sp(u, "x", "draft", "3.0.0", "Patient.c")},
		}, ""},
		{"non semver at the top is an error", [][]map[string]any{
			{sp(u, "x", "active", "2024-01", "Patient.a")},
			{sp(u, "x", "active", "1.0.0", "Patient.b")},
			{sp(u, "x", "draft", "3.0.0", "Patient.c")},
		}, ""},
	}
	// Descartados esperados (Dropped/Step), en el orden documentado de
	// Overrides: por Dropped y luego por Step (R2-2, R2-3).
	wantDropped := map[string][]string{
		"two identical drafts and an active (R2-2)": {"ig.a@1.0.0/status", "ig.b@1.0.0/status"},
		"order of overrides by Dropped (R2-3)":      {"ig.b@1.0.0/status", "ig.c@1.0.0/status", "ig.d@1.0.0/status"},
	}
	permute := func(n int) [][]int {
		var out [][]int
		var rec func(p []int, used []bool)
		rec = func(p []int, used []bool) {
			if len(p) == n {
				out = append(out, append([]int(nil), p...))
				return
			}
			for i := 0; i < n; i++ {
				if !used[i] {
					used[i] = true
					rec(append(p, i), used)
					used[i] = false
				}
			}
		}
		rec(nil, make([]bool, n))
		return out
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			core := synthPackage(t, dir, "hl7.fhir.r4.core", "4.0.1", nil)
			igs := make([]string, len(c.sps))
			for i, sps := range c.sps {
				igs[i] = synthPackage(t, dir, fmt.Sprintf("ig.%c", 'a'+i), "1.0.0", []string{"4.0.1"}, sps...)
			}
			var firstOverrides []definitions.Override
			var firstErr string
			for n, perm := range permute(len(igs)) {
				paths := []string{core}
				for _, i := range perm {
					paths = append(paths, igs[i])
				}
				set, err := definitions.LoadPackages(paths...)
				if c.wantExpr == "" {
					if err == nil {
						t.Fatalf("permutation %v: expected an error", perm)
					}
					if n == 0 {
						firstErr = err.Error()
					} else if firstErr != err.Error() {
						t.Errorf("permutation %v: error %q differs from %q", perm, err, firstErr)
					}
					continue
				}
				if err != nil {
					t.Fatalf("permutation %v: %v", perm, err)
				}
				got, _ := set.SearchParameterByURL(u)
				if got.Expression != c.wantExpr {
					t.Errorf("permutation %v: kept %q, want %q", perm, got.Expression, c.wantExpr)
				}
				if want, ok := wantDropped[c.name]; ok {
					var dropped []string
					for _, o := range set.Overrides() {
						dropped = append(dropped, o.Dropped+"/"+o.Step)
					}
					if !reflect.DeepEqual(dropped, want) {
						t.Errorf("permutation %v: dropped %v, want %v", perm, dropped, want)
					}
				}
				if n == 0 {
					firstOverrides = set.Overrides()
				} else if !reflect.DeepEqual(firstOverrides, set.Overrides()) {
					t.Errorf("permutation %v: overrides %+v differ from %+v", perm, set.Overrides(), firstOverrides)
				}
			}
		})
	}
}

// TestLoadPackagesIdenticalKeepsCore: una guía con id menor que el del núcleo
// y una copia idéntica de un SearchParameter no desplaza al núcleo como
// conservado (plan 005, R2-1).
func TestLoadPackagesIdenticalKeepsCore(t *testing.T) {
	const u = "http://example.org/SearchParameter/x"
	dir := t.TempDir()
	core := synthPackage(t, dir, "hl7.fhir.r4.core", "4.0.1", nil, sp(u, "x", "active", "1.0.0", "Patient.a"))
	ig := synthPackage(t, dir, "aa.guide", "1.0.0", []string{"4.0.1"}, sp(u, "x", "active", "1.0.0", "Patient.a"))
	set, err := definitions.LoadPackages(core, ig)
	if err != nil {
		t.Fatal(err)
	}
	want := []definitions.Override{{URL: u, Kept: "hl7.fhir.r4.core@4.0.1", Dropped: "aa.guide@1.0.0", Step: "identical"}}
	if got := set.Overrides(); !reflect.DeepEqual(got, want) {
		t.Errorf("overrides %+v, want %+v", got, want)
	}
}

// TestCompareSemver: SemVer 2.0.0 estricto y la precedencia de la sección 11
// (plan 005, R1-2).
func TestCompareSemver(t *testing.T) {
	ordered := []string{ // semver.org §11, en orden ascendente estricto
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "2.0.0", "2.1.0", "2.1.1",
	}
	for i := range ordered {
		for j := range ordered {
			c, ok := definitions.CompareSemver(ordered[i], ordered[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if !ok || c != want {
				t.Errorf("compare(%s, %s) = %d, %v; want %d", ordered[i], ordered[j], c, ok, want)
			}
		}
	}
	cases := []struct {
		a, b string
		want int
	}{
		{"18446744073709551616.0.0", "18446744073709551617.0.0", -1},
		{"1.0.0-999999999999999999999", "1.0.0-1000000000000000000000", -1},
		{"1.0.0-99999999999999999999999999", "1.0.0-99999999999999999999999999", 0},
		{"1.0.0+a", "1.0.0+b", 0},
		{"1.0.0-rc.1+a", "1.0.0-rc.1+b", 0},
		{"1.0.0-1", "1.0.0-a", -1},
		{"1.0.0-0", "1.0.0-00a", -1},
		{"1.0.0-a-b", "1.0.0-a-c", -1},
	}
	for _, c := range cases {
		if got, ok := definitions.CompareSemver(c.a, c.b); !ok || got != c.want {
			t.Errorf("compare(%s, %s) = %d, %v; want %d", c.a, c.b, got, ok, c.want)
		}
	}
	for _, bad := range []string{"", "1", "1.0", "1.0.0.0", "01.0.0", "1.01.0", "1.0.01", "1.0.0-01", "1.0.0-rc.01", "1.0.0-", "1.0.0-a..b", "1.0.0+", "1.0.0+a..b", "v1.0.0", "1.0.0-a_b", "-1.0.0"} {
		if _, ok := definitions.CompareSemver(bad, "1.0.0"); ok {
			t.Errorf("%q accepted as semver", bad)
		}
	}
}
