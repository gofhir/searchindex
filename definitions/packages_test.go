package definitions_test

import (
	"os"
	"path/filepath"
	"reflect"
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
		t.Skip("SEARCHINDEX_PACKAGES no definido; correr make check-packages")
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
				t.Fatalf("se esperaba un package %s en %s, hay %d", c.pattern, dir, len(files))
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
				t.Errorf("versión: embebida %q, package %q", embedded.FHIRVersion(), runtime.FHIRVersion())
			}
			if !reflect.DeepEqual(embedded.Packages(), runtime.Packages()) {
				t.Errorf("packages: embebidos %v, cargados %v", embedded.Packages(), runtime.Packages())
			}
			if !embedded.Equal(runtime) {
				t.Error("las definiciones embebidas difieren de las del package: regenerar con scripts/gendefs.sh")
			}
		})
	}
}
