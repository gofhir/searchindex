package definitions_test

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Casos a mano con guías reales (plan 006 §3). Necesitan SEARCHINDEX_PACKAGES
// (make check-packages). Los valores esperados salen de los JSON de los
// packages, leídos con scripts independientes; cada caso nombra el archivo.

const (
	usCoreNS = "http://hl7.org/fhir/us/core/SearchParameter/"
	carinNS  = "http://hl7.org/fhir/us/carin-bb/SearchParameter/"
)

func pkgFiles(t *testing.T, names ...string) []string {
	t.Helper()
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set; run make check-packages")
	}
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = filepath.Join(dir, n+".tgz")
	}
	return out
}

// readTgzJSON lee los JSON del primer nivel de un package.
func readTgzJSON(t *testing.T, file string, match func(name string) bool) map[string]map[string]any {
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
	out := map[string]map[string]any{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if path.Dir(h.Name) != "package" || !match(path.Base(h.Name)) {
			continue
		}
		var m map[string]any
		raw, _ := io.ReadAll(tr)
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s: %v", h.Name, err)
		}
		out[path.Base(h.Name)] = m
	}
}

// serverSelections son los pares (tipo, definition) de un CapabilityStatement
// del package, como los juntaría el núcleo (solo los de servidor).
func serverSelections(t *testing.T, file, csFile string) []definitions.Selection {
	t.Helper()
	cs := readTgzJSON(t, file, func(n string) bool { return n == csFile })[csFile]
	if cs == nil {
		t.Fatalf("%s not in %s", csFile, file)
	}
	var out []definitions.Selection
	for _, rest := range cs["rest"].([]any) {
		for _, r := range rest.(map[string]any)["resource"].([]any) {
			res := r.(map[string]any)
			for _, sp := range asSlice(res["searchParam"]) {
				if d, ok := sp.(map[string]any)["definition"].(string); ok {
					out = append(out, definitions.Selection{Type: res["type"].(string), URL: d, Source: cs["id"].(string)})
				}
			}
		}
	}
	return out
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func TestUSCoreWithoutSelect(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0")
	set, err := definitions.LoadPackages(p...)
	if err != nil {
		t.Fatal(err)
	}
	// SearchParameter-us-core-observation-{patient,code,date,status}.json (base
	// Observation, sin experimental) contra clinical-patient, clinical-code,
	// clinical-date y Observation-status del núcleo (los dos incluyen Observation
	// en base, ninguno es experimental): mismo nivel, nada decide.
	for code, core := range map[string]string{"patient": "clinical-patient", "code": "clinical-code", "date": "clinical-date", "status": "Observation-status"} {
		want := searchindex.Conflict{ResourceType: "Observation", Code: code, URLs: sorted(fhirSP+core, usCoreNS+"us-core-observation-"+code), Rule: searchindex.ConflictUnresolved}
		got, ok := find(set.Conflicts(), "Observation", code)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("Observation %s:\n got  %+v\n want %+v", code, got, want)
		}
		if u := paramURL(set, "Observation", code); u != "" {
			t.Errorf("Observation %s resolved to %s without a selection", code, u)
		}
	}
	// SearchParameter-us-core-patient-id.json: base Patient, status active, sin
	// experimental. Contra Resource-id (base Resource) y example (experimental
	// true, base Resource): R1 deja a los dos primeros y R0 elige el del tipo.
	want := searchindex.Conflict{ResourceType: "Patient", Code: "_id", URLs: sorted(fhirSP+"Resource-id", fhirSP+"example", usCoreNS+"us-core-patient-id"),
		Winner: usCoreNS + "us-core-patient-id", Rule: searchindex.ConflictClosestBase}
	if got, ok := find(set.Conflicts(), "Patient", "_id"); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Patient _id:\n got  %+v\n want %+v", got, want)
	}
	if u := paramURL(set, "Patient", "_id"); u != usCoreNS+"us-core-patient-id" {
		t.Errorf("Patient _id = %s", u)
	}
	if len(set.Selections()) != 0 {
		t.Error("Selections without Select")
	}
}

func sorted(s ...string) []string {
	sort.Strings(s)
	return s
}

// CapabilityStatement-us-core-server.json: 103 searchParam.definition, todos
// existen y aplican a su tipo. Con ellos como Select, ningún (tipo, código)
// que el CapabilityStatement declara queda sin resolver.
func TestUSCoreWithSelect(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0")
	pairs := serverSelections(t, p[1], "CapabilityStatement-us-core-server.json")
	if len(pairs) != 103 {
		t.Fatalf("%d definitions in the CapabilityStatement, want 103", len(pairs))
	}
	set, err := definitions.LoadPackagesWith(definitions.Options{Select: pairs}, p...)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Selections()) != 103 {
		t.Errorf("%d selection results", len(set.Selections()))
	}
	for _, r := range set.Selections() {
		if !r.Applied || r.Diagnostic != "" {
			t.Errorf("selection %+v", r)
		}
	}
	for _, sel := range pairs {
		found := ""
		for _, sp := range set.SearchParameters(sel.Type) {
			if sp.URL == sel.URL {
				found = sp.Code
			}
		}
		if found == "" {
			t.Errorf("%s: %s is not in SearchParameters", sel.Type, sel.URL)
			continue
		}
		if c, ok := find(set.Conflicts(), sel.Type, found); ok && (c.Rule != searchindex.ConflictSelection || c.Winner != sel.URL) {
			t.Errorf("%s %s: %+v", sel.Type, found, c)
		}
	}
	// El server declara Observation patient → us-core-observation-patient.
	for code, u := range map[string]string{"patient": "us-core-observation-patient", "code": "us-core-observation-code", "date": "us-core-observation-date", "status": "us-core-observation-status", "category": "us-core-observation-category"} {
		if got := paramURL(set, "Observation", code); got != usCoreNS+u {
			t.Errorf("Observation %s = %s, want %s", code, got, u)
		}
	}
	// Patient _id: el CapabilityStatement elige us-core-patient-id (la selección
	// coincide con R0).
	if c, _ := find(set.Conflicts(), "Patient", "_id"); c.Rule != searchindex.ConflictSelection || c.Winner != usCoreNS+"us-core-patient-id" {
		t.Errorf("Patient _id: %+v", c)
	}
	// Lo que el CapabilityStatement no declara sigue sin resolver, y no se
	// confunde con los declarados.
	if c, ok := find(set.Conflicts(), "Observation", "performer"); ok && c.Rule == searchindex.ConflictSelection {
		t.Errorf("Observation performer was not selected: %+v", c)
	}
}

// (Patient, Resource-id) elegido le gana a us-core-patient-id.
func TestSelectResourceIDOverUSCorePatientID(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0")
	set, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{{Type: "Patient", URL: fhirSP + "Resource-id"}}}, p...)
	if err != nil {
		t.Fatal(err)
	}
	want := searchindex.Conflict{ResourceType: "Patient", Code: "_id", URLs: sorted(fhirSP+"Resource-id", fhirSP+"example", usCoreNS+"us-core-patient-id"),
		Winner: fhirSP + "Resource-id", Rule: searchindex.ConflictSelection}
	if got, _ := find(set.Conflicts(), "Patient", "_id"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if u := paramURL(set, "Patient", "_id"); u != fhirSP+"Resource-id" {
		t.Errorf("Patient _id = %s", u)
	}
}

// CARIN BB 2.0.0: CapabilityStatement-c4bb.json declara dos de los ocho códigos
// en conflicto (ExplanationOfBenefit identifier y patient, con las definiciones
// explanationofbenefit-*). Los otros seis quedan sin resolver y la carga no
// falla: Coverage payor; ExplanationOfBenefit care-team, coverage y provider;
// PractitionerRole organization y practitioner (SearchParameter-*.json de la
// guía contra Coverage-payor, etc., del núcleo; todos no experimentales y del
// mismo nivel).
func TestCARINBB(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.carin-bb-2.0.0")
	pairs := serverSelections(t, p[1], "CapabilityStatement-c4bb.json")
	set, err := definitions.LoadPackagesWith(definitions.Options{Select: pairs}, p...)
	if err != nil {
		t.Fatalf("an unresolved conflict must not fail the load: %v", err)
	}
	for _, r := range set.Selections() {
		if !r.Applied {
			t.Errorf("selection %+v", r)
		}
	}
	for code, u := range map[string]string{"patient": "explanationofbenefit-patient", "identifier": "explanationofbenefit-identifier"} {
		if got := paramURL(set, "ExplanationOfBenefit", code); got != carinNS+u {
			t.Errorf("ExplanationOfBenefit %s = %s, want %s", code, got, u)
		}
	}
	var unresolved []string
	for _, c := range set.Conflicts() {
		if c.Rule == searchindex.ConflictUnresolved {
			unresolved = append(unresolved, c.ResourceType+"/"+c.Code)
			if paramURL(set, c.ResourceType, c.Code) != "" {
				t.Errorf("%s %s is unresolved but present", c.ResourceType, c.Code)
			}
		}
	}
	want := []string{"Coverage/payor", "ExplanationOfBenefit/care-team", "ExplanationOfBenefit/coverage", "ExplanationOfBenefit/provider", "PractitionerRole/organization", "PractitionerRole/practitioner"}
	if !reflect.DeepEqual(unresolved, want) {
		t.Errorf("unresolved %v, want %v", unresolved, want)
	}
}

// mCODE 4.0.0: SearchParameter-Condition-code.json (base Condition,
// experimental true) contra clinical-code (sin experimental): R1, y queda
// registrado.
func TestMCODEConditionCode(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.mcode-4.0.0")
	set, err := definitions.LoadPackages(p...)
	if err != nil {
		t.Fatal(err)
	}
	want := searchindex.Conflict{ResourceType: "Condition", Code: "code", URLs: sorted(fhirSP+"clinical-code", "http://hl7.org/fhir/us/mcode/SearchParameter/Condition-code"),
		Winner: fhirSP + "clinical-code", Rule: searchindex.ConflictExperimental}
	if got, ok := find(set.Conflicts(), "Condition", "code"); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if u := paramURL(set, "Condition", "code"); u != fhirSP+"clinical-code" {
		t.Errorf("Condition code = %s", u)
	}
}

// Una guía de R5: hl7.fhir.uv.extensions.r5 5.2.0 (fhirVersions 5.0.0) trae
// codesystem-extensions-CodeSystem-effective y valueset-extensions-ValueSet-effective
// (base CodeSystem y ValueSet, status active, sin experimental) contra
// MetadataResource-effective del núcleo R5 (base incluye CodeSystem y ValueSet,
// sin experimental): mismo nivel, sin resolver.
func TestR5Guide(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r5.core-5.0.0", "hl7.fhir.uv.extensions.r5-5.2.0")
	set, err := definitions.LoadPackages(p...)
	if err != nil {
		t.Fatal(err)
	}
	for typ, ext := range map[string]string{"CodeSystem": "codesystem-extensions-CodeSystem-effective", "ValueSet": "valueset-extensions-ValueSet-effective"} {
		want := searchindex.Conflict{ResourceType: typ, Code: "effective", URLs: sorted(fhirSP+"MetadataResource-effective", fhirSP+ext), Rule: searchindex.ConflictUnresolved}
		if got, ok := find(set.Conflicts(), typ, "effective"); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got  %+v\n want %+v", typ, got, want)
		}
		// Con Select de la extensión, gana.
		sel, err := definitions.LoadPackagesWith(definitions.Options{Select: []definitions.Selection{{Type: typ, URL: fhirSP + ext}}}, p...)
		if err != nil {
			t.Fatal(err)
		}
		if u := paramURL(sel, typ, "effective"); u != fhirSP+ext {
			t.Errorf("%s with Select: %s", typ, u)
		}
	}
	if set.FHIRVersion() != "5.0.0" {
		t.Errorf("version %s", set.FHIRVersion())
	}
}

// Diagnósticos de Select con los CapabilityStatement publicados (ronda 2 N1):
// la carga no falla y Selections() lista cada diagnóstico.
func TestPublishedCapabilityStatementDiagnostics(t *testing.T) {
	type pair struct{ typ, url string }
	cases := []struct {
		name     string
		pkgs     []string
		selects  [][2]string // package index, CapabilityStatement file
		invalid  map[pair]string
		wantSame []pair // (tipo, url) que además quedan con "same code"
	}{
		{
			// CapabilityStatement-cl-core-server.json: Practitioner con
			// individual-birthdate, cuya base es Person, Patient y RelatedPerson.
			name: "cl-core 1.9.4", pkgs: []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.cl.clcore-1.9.4"},
			selects: [][2]string{{"1", "CapabilityStatement-cl-core-server.json"}},
			invalid: map[pair]string{{"Practitioner", fhirSP + "individual-birthdate"}: "does not apply"},
		},
		{
			// CapabilityStatement-au-core-responder.json: RelatedPerson con
			// au-core-clinical-patient (base sin RelatedPerson) y dos definiciones
			// de au.base (indigenous-status, gender-identity) que no se cargan.
			name: "AU Core 2.0.0 without au.base", pkgs: []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.au.core-2.0.0"},
			selects: [][2]string{{"1", "CapabilityStatement-au-core-responder.json"}},
			invalid: map[pair]string{
				{"RelatedPerson", "http://hl7.org.au/fhir/core/SearchParameter/au-core-clinical-patient"}: "does not apply",
				{"Patient", "http://hl7.org.au/fhir/SearchParameter/indigenous-status"}:                   "not found",
				{"Patient", "http://hl7.org.au/fhir/SearchParameter/gender-identity"}:                     "not found",
			},
		},
		{
			// CapabilityStatement-mcode-sender-patients-in-group.json pide
			// us-core-patient-id, y mCODE se carga sin US Core.
			name: "mCODE 4.0.0 without US Core", pkgs: []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.mcode-4.0.0"},
			selects: [][2]string{{"1", "CapabilityStatement-mcode-sender-patients-in-group.json"}},
			invalid: map[pair]string{{"Patient", usCoreNS + "us-core-patient-id"}: "not found"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := pkgFiles(t, c.pkgs...)
			var sels []definitions.Selection
			for _, s := range c.selects {
				i := int(s[0][0] - '0')
				sels = append(sels, serverSelections(t, p[i], s[1])...)
			}
			set, err := definitions.LoadPackagesWith(definitions.Options{Select: sels}, p...)
			if err != nil {
				t.Fatalf("a published CapabilityStatement must not fail the load: %v", err)
			}
			got := map[pair]string{}
			for _, r := range set.Selections() {
				if !r.Applied {
					got[pair{r.Type, r.URL}] = r.Diagnostic
				}
			}
			if len(got) != len(c.invalid) {
				t.Errorf("diagnostics %v, want %d", got, len(c.invalid))
			}
			for k, sub := range c.invalid {
				if d, ok := got[k]; !ok || !strings.Contains(d, sub) {
					t.Errorf("%v: diagnostic %q, want it to contain %q", k, d, sub)
				}
			}
		})
	}
	// US Core + CARIN BB: el CapabilityStatement de US Core elige us-core-*-id (o
	// Resource-id para Practitioner y RelatedPerson, que US Core declara) y el de
	// CARIN elige Resource-id para los mismos tipos: dos URL distintas para el
	// mismo (tipo, código), el código queda sin resolver.
	t.Run("US Core + CARIN BB", func(t *testing.T) {
		p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0", "hl7.fhir.us.carin-bb-2.0.0")
		sels := append(serverSelections(t, p[1], "CapabilityStatement-us-core-server.json"), serverSelections(t, p[2], "CapabilityStatement-c4bb.json")...)
		set, err := definitions.LoadPackagesWith(definitions.Options{Select: sels}, p...)
		if err != nil {
			t.Fatalf("must not fail the load: %v", err)
		}
		for _, typ := range []string{"Patient", "Practitioner", "RelatedPerson"} {
			c, ok := find(set.Conflicts(), typ, "_id")
			if !ok || c.Rule != searchindex.ConflictUnresolved || paramURL(set, typ, "_id") != "" {
				t.Errorf("%s _id: %+v", typ, c)
			}
			n := 0
			for _, r := range set.Selections() {
				if r.Type == typ && !r.Applied && strings.Contains(r.Diagnostic, "same code") {
					n++
				}
			}
			if n < 2 {
				t.Errorf("%s: %d selections with a same-code diagnostic, want at least 2", typ, n)
			}
		}
	})
}

// El oráculo independiente (scripts/oracle_conflicts.py, sin definitions)
// calcula los conflictos del núcleo de las tres versiones y de R4 con US Core,
// CARIN BB y mCODE; tienen que coincidir con Conflicts().
func TestConflictsMatchIndependentOracle(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not found")
	}
	cases := []struct {
		name string
		pkgs []string
	}{
		{"R4", []string{"hl7.fhir.r4.core-4.0.1"}},
		{"R4B", []string{"hl7.fhir.r4b.core-4.3.0"}},
		{"R5", []string{"hl7.fhir.r5.core-5.0.0"}},
		{"R4 + US Core", []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0"}},
		{"R4 + CARIN BB", []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.carin-bb-2.0.0"}},
		{"R4 + mCODE", []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.mcode-4.0.0"}},
		{"R4 + US Core + CARIN BB", []string{"hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0", "hl7.fhir.us.carin-bb-2.0.0"}},
		{"R5 + extensions", []string{"hl7.fhir.r5.core-5.0.0", "hl7.fhir.uv.extensions.r5-5.2.0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := pkgFiles(t, c.pkgs...)
			out, err := exec.Command("python3", append([]string{"-I", filepath.Join("..", "scripts", "oracle_conflicts.py")}, files...)...).Output()
			if err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					t.Fatalf("oracle: %v\n%s", err, ee.Stderr)
				}
				t.Fatal(err)
			}
			var want []searchindex.Conflict
			if err := json.Unmarshal(out, &want); err != nil {
				t.Fatal(err)
			}
			set, err := definitions.LoadPackages(files...)
			if err != nil {
				t.Fatal(err)
			}
			got := set.Conflicts()
			if len(want) == 0 {
				t.Fatal("the oracle found no conflicts")
			}
			if len(got) != len(want) {
				t.Errorf("%d conflicts, the oracle found %d", len(got), len(want))
			}
			for i := 0; i < len(got) && i < len(want); i++ {
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Fatalf("conflict %d:\n got  %+v\n want %+v", i, got[i], want[i])
				}
			}
		})
	}
}

// Metamórfico con packages reales: el orden de las guías y el de los archivos
// dentro de un package no cambian nada.
func TestResolutionMetamorphicRealPackages(t *testing.T) {
	p := pkgFiles(t, "hl7.fhir.r4.core-4.0.1", "hl7.fhir.us.core-6.1.0", "hl7.fhir.us.carin-bb-2.0.0", "hl7.fhir.us.mcode-4.0.0")
	base, err := definitions.LoadPackages(p...)
	if err != nil {
		t.Fatal(err)
	}
	reversed := filepath.Join(t.TempDir(), "us-core-reversed.tgz")
	reverseTgz(t, p[1], reversed)
	for name, files := range map[string][]string{
		"guides in another order":   {p[0], p[3], p[2], p[1]},
		"files of US Core reversed": {p[0], reversed, p[2], p[3]},
		"both":                      {p[0], p[2], reversed, p[3]},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := definitions.LoadPackages(files...)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Conflicts(), base.Conflicts()) {
				t.Error("Conflicts changed")
			}
			for _, typ := range []string{"Observation", "Patient", "ExplanationOfBenefit", "Condition"} {
				if !reflect.DeepEqual(got.SearchParameters(typ), base.SearchParameters(typ)) {
					t.Errorf("SearchParameters(%s) changed", typ)
				}
			}
		})
	}
}

// reverseTgz reescribe un package con sus entradas en orden inverso.
func reverseTgz(t *testing.T, src, dst string) {
	t.Helper()
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	type entry struct {
		h   *tar.Header
		raw []byte
	}
	var entries []entry
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(tr)
		entries = append(entries, entry{h, raw})
	}
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	gw := gzip.NewWriter(out)
	tw := tar.NewWriter(gw)
	for i := len(entries) - 1; i >= 0; i-- {
		if err := tw.WriteHeader(entries[i].h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entries[i].raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
}
