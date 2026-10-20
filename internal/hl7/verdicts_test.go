package hl7

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sampleVerdicts() (Header, []Line) {
	h := Header{Jar: "jarsha", Env: "envsha", FHIRVersion: "4.0.1", Packages: "[hl7.fhir.r4.core#4.0.1]", Policy: "policysha", Protocol: Protocol}
	lines := []Line{
		{Key: "Patient/Patient_x1", Hash: "h2", Judgement: Judgement{Class: ClassInvalid, Incomplete: true}, Errors: []ErrorAt{
			{ID: "b", At: []string{"Patient.b[1]"}}, {ID: "divergence:a", At: []string{"Patient.a"}}, {ID: "b", At: []string{"Patient.b[1]", "Patient.b[0]"}},
		}},
		{Key: "Account/Account", Hash: "h1", Judgement: Judgement{Class: ClassValid}},
	}
	return h, lines
}

// TestVerdictsRoundTrip: el archivo de veredictos es determinista (claves,
// identidades y ubicaciones ordenadas, sin duplicados; una identidad
// repetida junta sus ubicaciones) y se lee igual que se escribió (plan 001c
// §3.4; plan 001d §3.2).
func TestVerdictsRoundTrip(t *testing.T) {
	h, lines := sampleVerdicts()
	dir := t.TempDir()
	p1, p2 := filepath.Join(dir, "a.jsonl"), filepath.Join(dir, "b.jsonl")
	if err := WriteVerdicts(p1, h, lines); err != nil {
		t.Fatal(err)
	}
	// El mismo contenido en otro orden escribe los mismos bytes.
	if err := WriteVerdicts(p2, h, []Line{lines[1], lines[0]}); err != nil {
		t.Fatal(err)
	}
	b1, _ := os.ReadFile(p1)
	b2, _ := os.ReadFile(p2)
	if string(b1) != string(b2) {
		t.Fatalf("not deterministic:\n%s\n%s", b1, b2)
	}
	gh, got, err := ReadVerdicts(p1)
	if err != nil {
		t.Fatal(err)
	}
	if gh != h {
		t.Errorf("header: got %+v, want %+v", gh, h)
	}
	want := map[string]Line{
		"Account/Account": {Key: "Account/Account", Hash: "h1", Judgement: Judgement{Class: ClassValid}},
		"Patient/Patient_x1": {Key: "Patient/Patient_x1", Hash: "h2", Judgement: Judgement{Class: ClassInvalid, Incomplete: true}, Errors: []ErrorAt{
			{ID: "b", At: []string{"Patient.b[0]", "Patient.b[1]"}}, {ID: "divergence:a", At: []string{"Patient.a"}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines:\n got %+v\nwant %+v", got, want)
	}
}

// TestReadVerdictsRejects: un archivo sin cabecera, con una clave repetida,
// desordenado, con una clase desconocida o con errores sin ubicación no se
// lee (falla, no se ignora). Cada caso exige su motivo: si no, un caso que
// rompe dos reglas a la vez prueba solo una (001c-2, ronda 3).
func TestReadVerdictsRejects(t *testing.T) {
	header := `{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","policy":"x","protocol":"q"}}`
	line := func(key, class string) string {
		return `{"key":"` + key + `","hash":"h","class":"` + class + `","incomplete":false}`
	}
	errLine := func(class string, incomplete bool, errors string) string {
		inc := "false"
		if incomplete {
			inc = "true"
		}
		return `{"key":"A/A","hash":"h","class":"` + class + `","incomplete":` + inc + `,"errors":` + errors + `}`
	}
	bad := map[string]struct {
		lines []string
		want  string
	}{
		"no header":     {[]string{line("A/A", "valid")}, "is not a header"},
		"empty":         {[]string{}, "empty"},
		"duplicate key": {[]string{header, line("A/A", "valid"), line("A/A", "valid")}, "repeated or out of order"},
		"unsorted":      {[]string{header, line("B/B", "valid"), line("A/A", "valid")}, "repeated or out of order"},
		"unknown class": {[]string{header, line("A/A", "maybe")}, "unknown class"},
		"no hash":       {[]string{header, `{"key":"A/A","class":"valid"}`}, "key and hash are required"},
		"two headers":   {[]string{header, header}, `unknown field "header"`},
		// Fable R2-1: la cabecera necesita su versión y su política.
		"header without policy":  {[]string{`{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","protocol":"q"}}`, line("A/A", "valid")}, "is not a header"},
		"header without version": {[]string{`{"header":{"jar":"j","env":"e","packages":"p","policy":"x","protocol":"q"}}`, line("A/A", "valid")}, "is not a header"},
		// Ronda 2 del code review del 001c-2 (Fable 3); ronda 3 (Codex 1).
		"header without protocol": {[]string{`{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","policy":"x"}}`, line("A/A", "valid")}, "is not a header"},
		// Fable H2: la clase tiene que concordar con las identidades.
		"valid with a real error":         {[]string{header, errLine("valid", false, `[{"id":"X","at":["A.a"]}]`)}, "class valid with 1 unexplained"},
		"invalid without a real error":    {[]string{header, errLine("invalid", true, `[{"id":"divergence:X","at":["A.a"]}]`)}, "class invalid with 0 unexplained"},
		"incomplete without a divergence": {[]string{header, errLine("invalid", true, `[{"id":"X","at":["A.a"]}]`)}, "incomplete=true with 0"},
		"divergence not marked":           {[]string{header, errLine("valid", false, `[{"id":"divergence:X","at":["A.a"]}]`)}, "incomplete=false with 1"},
		"no-verdict with errors":          {[]string{header, `{"key":"A/A","hash":"h","class":"no-verdict","incomplete":false,"errors":[{"id":"X","at":["A.a"]}]}`}, "no-verdict line has errors"},
		// Plan 001d: una excepción explicada sigue sin errores.
		"explained no-verdict with errors": {[]string{header, `{"key":"A/A","hash":"h","class":"no-verdict","incomplete":true,"errors":[{"id":"X","at":["A.a"]}]}`}, "no-verdict line has errors"},
		// Plan 001d §3.2: cada identidad con sus ubicaciones; el formato viejo
		// (identidades sueltas) no se lee.
		"old format":             {[]string{header, errLine("invalid", false, `["X"]`)}, "cannot unmarshal"},
		"identity without at":    {[]string{header, errLine("invalid", false, `[{"id":"X"}]`)}, "X has no location"},
		"identity with empty at": {[]string{header, errLine("invalid", false, `[{"id":"X","at":[]}]`)}, "X has no location"},
		"empty identity":         {[]string{header, errLine("invalid", false, `[{"id":"","at":["A.a"]}]`)}, "empty identity"},
		"unsorted identities":    {[]string{header, errLine("invalid", false, `[{"id":"Y","at":["A.a"]},{"id":"X","at":["A.a"]}]`)}, "repeated or out of order"},
		"repeated identity":      {[]string{header, errLine("invalid", false, `[{"id":"X","at":["A.a"]},{"id":"X","at":["A.b"]}]`)}, "repeated or out of order"},
		"unsorted locations":     {[]string{header, errLine("invalid", false, `[{"id":"X","at":["A.b","A.a"]}]`)}, "the locations of X are repeated or out of order"},
		"unknown error field":    {[]string{header, errLine("invalid", false, `[{"id":"X","at":["A.a"],"n":1}]`)}, `unknown field "n"`},
	}
	for name, c := range bad {
		ls := c.lines
		p := filepath.Join(t.TempDir(), "v.jsonl")
		// Sin líneas, el archivo queda de cero bytes: un salto de línea solo lo
		// rechazaría la cabecera, no el archivo vacío (ronda final, Codex 1).
		body := ""
		if len(ls) > 0 {
			body = strings.Join(ls, "\n") + "\n"
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := ReadVerdicts(p)
		switch {
		case err == nil:
			t.Errorf("%s: accepted", name)
		case !strings.Contains(err.Error(), c.want):
			t.Errorf("%s: rejected for another reason: %v (want %q)", name, err, c.want)
		}
	}
}

// TestReadVerdictsAcceptsExplainedNoVerdict: una línea sin veredicto cuya
// excepción explica una divergencia declarada lleva incomplete y ningún error
// (ADR-004 §1 y §3, plan 001d).
func TestReadVerdictsAcceptsExplainedNoVerdict(t *testing.T) {
	p := filepath.Join(t.TempDir(), "v.jsonl")
	body := `{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","policy":"x","protocol":"q"}}` + "\n" +
		`{"key":"A/A","hash":"h","class":"no-verdict","incomplete":true}` + "\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, lines, err := ReadVerdicts(p)
	if err != nil {
		t.Fatal(err)
	}
	if l := lines["A/A"]; l.Class != ClassNoVerdict || !l.Incomplete {
		t.Errorf("got %+v", l)
	}
}
