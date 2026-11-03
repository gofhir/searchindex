package searchindex_test

// Escribe los recursos generados a un directorio para que otros repos los usen
// como corpus (gofhir/fhirpkg, plan 004 D3: la paridad del normalizador en R4B
// y R5, donde Synthea no tiene exportador). Solo corre con GEN_CORPUS_OUT; sin
// ella se omite y no cambia nada de make check.
//
//	GEN_CORPUS_OUT=dir SEARCHINDEX_PACKAGES=.cache/packages go test -run TestWriteGeneratedCorpus .
//
// Escribe <dir>/<versión>/<tipo>__<variante>.json con los mismos recursos que
// generatedInstances (la población del oráculo y de los veredictos de HL7), de
// forma determinista: mismos packages, mismos bytes.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteGeneratedCorpus(t *testing.T) {
	out := os.Getenv("GEN_CORPUS_OUT")
	if out == "" {
		t.Skip("GEN_CORPUS_OUT not set")
	}
	dir := packagesDir(t)
	for _, v := range versions {
		vdir := filepath.Join(out, v.name)
		if err := os.RemoveAll(vdir); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(vdir, 0o755); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, in := range generatedInstances(t, dir, v) {
			name := strings.ReplaceAll(in.key(), "/", "__") + ".json"
			if err := os.WriteFile(filepath.Join(vdir, name), in.JSON(), 0o644); err != nil {
				t.Fatal(err)
			}
			n++
		}
		t.Logf("%s: %d generated resources in %s", v.name, n, vdir)
	}
}
