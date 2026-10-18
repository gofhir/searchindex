package searchindex_test

// Gobierno de los ADR (NUCLEO.md §3, «ADRs que se cumplen»): cada ADR de
// docs/adr declara su estado y una sección «Verificación» con los tests o
// comandos que lo verifican, y cada test que nombra existe en el repo. Un ADR
// «Aceptado» sin verificación existente hace fallar make check; un ADR solo
// puede declararse Aceptado si CI corre esa verificación en verde.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	// Los ADR se escriben en español (carta §3): estos literales buscan sus
	// encabezados y estados, no son textos del código.
	adrStatus = regexp.MustCompile(`(?m)^\*\*Estado:\*\*\s*(Propuesto|Aceptado|Reemplazado|Rechazado)\b`)
	adrTest   = regexp.MustCompile("`?((?:Test|Fuzz|Benchmark)[A-Z][A-Za-z0-9_]*)\\*?`?")
	adrTarget = regexp.MustCompile("`make ([a-z-]+)`")
	makeRule  = regexp.MustCompile(`(?m)^([a-z-]+):`)
	goFunc    = regexp.MustCompile(`(?m)^func ((?:Test|Fuzz|Benchmark)[A-Za-z0-9_]+)\(`)
)

func TestADRsHaveVerification(t *testing.T) {
	adrs, err := filepath.Glob(filepath.Join("docs", "adr", "*.md"))
	if err != nil || len(adrs) == 0 {
		t.Fatalf("no ADR in docs/adr (%v)", err)
	}
	// Los tests de todo el repo, a cualquier profundidad (internal/gen está a
	// dos niveles), sin los packages descargados ni git.
	funcs := map[string]bool{}
	err = filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".cache" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range goFunc.FindAllStringSubmatch(string(b), -1) {
			funcs[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mk, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	targets := map[string]bool{}
	for _, m := range makeRule.FindAllStringSubmatch(string(mk), -1) {
		targets[m[1]] = true
	}
	for _, f := range adrs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		name := filepath.Base(f)
		st := adrStatus.FindStringSubmatch(text)
		if st == nil {
			t.Errorf("%s: missing **Estado:** (Propuesto, Aceptado, Reemplazado or Rechazado)", name)
			continue
		}
		_, verif, ok := strings.Cut(text, "## Verificación")
		if !ok {
			t.Errorf("%s: missing «## Verificación» section", name)
			continue
		}
		var named int
		for _, m := range adrTest.FindAllStringSubmatch(verif, -1) {
			named++
			// TestOfficialExamples* nombra una familia: basta con un prefijo existente.
			if !funcs[m[1]] && !hasPrefix(funcs, m[1]) {
				t.Errorf("%s: verification names %s, which does not exist", name, m[1])
			}
		}
		for _, m := range adrTarget.FindAllStringSubmatch(verif, -1) {
			named++
			if !targets[m[1]] {
				t.Errorf("%s: verification names make %s, which is not in the Makefile", name, m[1])
			}
		}
		if named == 0 {
			t.Errorf("%s (%s): verification names no test or target", name, st[1])
		}
	}
}

func hasPrefix(funcs map[string]bool, prefix string) bool {
	for f := range funcs {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}
