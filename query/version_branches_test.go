package query_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Ninguna diferencia entre R4, R4B y R5 está escrita como código (regla 5 del
// repo: la versión es un dato): el código de producción de query no compara la
// familia de versión; la diferencia es un campo de matchRules o una fila de la
// tabla de rules.go (hallazgo 8 de la ronda 1 del code review). Los dos
// archivos de datos quedan fuera: son donde viven las tablas.
func TestNoVersionFamilyBranchesInProductionCode(t *testing.T) {
	branch := regexp.MustCompile(`\b(?:fam|family)\s*[=!]=|[=!]=\s*family[A-Z0-9]|switch\s+[\w.]*\b(?:fam|family)\b|case\s+family[A-Z0-9]`)
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	scanned := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "rules.go" || f == "matchrules.go" {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		for i, line := range strings.Split(string(raw), "\n") {
			if c := strings.Index(line, "//"); c >= 0 {
				line = line[:c]
			}
			if branch.MatchString(line) {
				t.Errorf("%s:%d: a version family is compared in code, put the difference in matchRules: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if scanned < 10 {
		t.Fatalf("only %d sources scanned", scanned)
	}
}
