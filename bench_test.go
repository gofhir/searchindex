package searchindex_test

import (
	"path/filepath"
	"testing"
)

// BenchmarkExtractOfficialExamples: Extract sobre todos los ejemplos oficiales
// R4 (necesita SEARCHINDEX_PACKAGES). Una iteración es un ejemplo. Sirve para
// comparar versiones de dependencias; correr varias rondas alternadas, porque
// el ruido de la máquina entre corridas es de ±15 %.
func BenchmarkExtractOfficialExamples(b *testing.B) {
	dir := packagesDir(b)
	exs := readExamples(b, filepath.Join(dir, examplePackages["R4"]))
	e := newExtractor(b, versions[0])
	for _, ex := range exs { // calienta la caché de expresiones
		_, _ = e.Extract(ex.resourceType, ex.raw, nil)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ex := exs[i%len(exs)]
		_, _ = e.Extract(ex.resourceType, ex.raw, nil)
	}
}
