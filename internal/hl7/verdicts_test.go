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
		{Key: "Patient/Patient_x1", Hash: "h2", Judgement: Judgement{Class: ClassInvalid, Incomplete: true}, Errors: []string{"b", "divergence:a", "b"}},
		{Key: "Account/Account", Hash: "h1", Judgement: Judgement{Class: ClassValid}},
	}
	return h, lines
}

// TestVerdictsRoundTrip: el archivo de veredictos es determinista (claves e
// identidades ordenadas, sin duplicados) y se lee igual que se escribió
// (plan 001c §3.4).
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
		"Account/Account":    {Key: "Account/Account", Hash: "h1", Judgement: Judgement{Class: ClassValid}},
		"Patient/Patient_x1": {Key: "Patient/Patient_x1", Hash: "h2", Judgement: Judgement{Class: ClassInvalid, Incomplete: true}, Errors: []string{"b", "divergence:a"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines:\n got %+v\nwant %+v", got, want)
	}
}

// TestReadVerdictsRejects: un archivo sin cabecera, con una clave repetida,
// desordenado o con una clase desconocida no se lee (falla, no se ignora).
func TestReadVerdictsRejects(t *testing.T) {
	header := `{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","policy":"x","protocol":"q"}}`
	line := func(key, class string) string {
		return `{"key":"` + key + `","hash":"h","class":"` + class + `","incomplete":false}`
	}
	bad := map[string][]string{
		"no header":     {line("A/A", "valid")},
		"empty":         {},
		"duplicate key": {header, line("A/A", "valid"), line("A/A", "valid")},
		"unsorted":      {header, line("B/B", "valid"), line("A/A", "valid")},
		"unknown class": {header, line("A/A", "maybe")},
		"no hash":       {header, `{"key":"A/A","class":"valid"}`},
		"two headers":   {header, header},
		// Fable R2-1: la cabecera necesita su versión y su política.
		"header without policy":  {`{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","protocol":"q"}}`, line("A/A", "valid")},
		"header without version": {`{"header":{"jar":"j","env":"e","packages":"p","policy":"x","protocol":"q"}}`, line("A/A", "valid")},
		// Ronda 2 del code review del 001c-2 (Fable 3); ronda 3 (Codex 1): sin
		// protocol en la cabecera de los demás casos, todos se rechazaban por eso.
		"header without protocol": {`{"header":{"jar":"j","env":"e","fhirVersion":"4.0.1","packages":"p","policy":"x"}}`, line("A/A", "valid")},
		// Fable H2: la clase tiene que concordar con las identidades.
		"valid with a real error":         {header, `{"key":"A/A","hash":"h","class":"valid","incomplete":false,"errors":["X"]}`},
		"invalid without a real error":    {header, `{"key":"A/A","hash":"h","class":"invalid","incomplete":true,"errors":["divergence:X"]}`},
		"incomplete without a divergence": {header, `{"key":"A/A","hash":"h","class":"invalid","incomplete":true,"errors":["X"]}`},
		"divergence not marked":           {header, `{"key":"A/A","hash":"h","class":"valid","incomplete":false,"errors":["divergence:X"]}`},
		"no-verdict with errors":          {header, `{"key":"A/A","hash":"h","class":"no-verdict","incomplete":false,"errors":["X"]}`},
	}
	for name, ls := range bad {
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
		if _, _, err := ReadVerdicts(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
