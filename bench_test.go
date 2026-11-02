package searchindex_test

import (
	"fmt"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

// benchModel da el modelo FHIRPath con el que corren los benchmarks de
// extracción. Es una variable para que otro modelo (el dinámico de fhirpkg,
// tajada 3 del núcleo) corra los mismos benchmarks sin tocarlos: basta
// reemplazarla en un archivo de test aparte.
var benchModel = func(v version) fhirpath.Model { return v.model }

// benchExtractor arma el Extractor de una versión como lo haría el núcleo: con
// el modelo de benchModel y el canonicalizador UCUM.
func benchExtractor(b testing.TB, v version) *searchindex.Extractor {
	b.Helper()
	defs, err := v.defs()
	if err != nil {
		b.Fatal(err)
	}
	canon, err := ucum.New()
	if err != nil {
		b.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: benchModel(v), Quantities: canon})
	if err != nil {
		b.Fatal(err)
	}
	return e
}

// warm hace una pasada completa: compila las expresiones, que Extract
// guarda en caché.
func warm(e *searchindex.Extractor, exs []example) {
	for _, ex := range exs {
		_, _ = e.Extract(ex.resourceType, ex.raw, nil)
	}
}

func officialExamples(b testing.TB, v version) []example {
	b.Helper()
	return readExamples(b, filepath.Join(packagesDir(b), examplePackages[v.name]))
}

func extractLoop(b *testing.B, e *searchindex.Extractor, exs []example) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ex := exs[i%len(exs)]
		_, _ = e.Extract(ex.resourceType, ex.raw, nil)
	}
}

// BenchmarkExtractOfficialExamples: Extract sobre todos los ejemplos oficiales
// R4 (necesita SEARCHINDEX_PACKAGES). Una iteración es un ejemplo. Conserva su
// nombre porque es el criterio de aceptación del modelo dinámico de fhirpkg
// (LINEAMIENTOS.md §5). Sirve para comparar versiones de dependencias; correr
// varias rondas alternadas, porque el ruido de la máquina entre corridas es de
// ±15 %. make bench las reparte en procesos nuevos y da la mediana.
func BenchmarkExtractOfficialExamples(b *testing.B) {
	exs := officialExamples(b, versions[0])
	e := benchExtractor(b, versions[0])
	warm(e, exs)
	extractLoop(b, e, exs)
}

// BenchmarkExtract: lo mismo que BenchmarkExtractOfficialExamples, en R4, R4B
// y R5.
func BenchmarkExtract(b *testing.B) {
	for _, v := range versions {
		b.Run(v.name, func(b *testing.B) {
			exs := officialExamples(b, v)
			e := benchExtractor(b, v)
			warm(e, exs)
			extractLoop(b, e, exs)
		})
	}
}

// sizeBuckets reparte los ejemplos, ordenados por su tamaño en bytes, en
// cuatro cuartiles, y agrega el más grande: lo que alarga el FOR UPDATE de
// una escritura (LINEAMIENTOS.md §7) es el recurso grande.
func sizeBuckets(exs []example) []struct {
	name string
	exs  []example
} {
	sorted := append([]example(nil), exs...)
	sort.SliceStable(sorted, func(i, j int) bool { return len(sorted[i].raw) < len(sorted[j].raw) })
	var out []struct {
		name string
		exs  []example
	}
	n := len(sorted)
	for q := range 4 {
		part := sorted[q*n/4 : (q+1)*n/4]
		if len(part) > 0 {
			out = append(out, struct {
				name string
				exs  []example
			}{fmt.Sprintf("q%d", q+1), part})
		}
	}
	out = append(out, struct {
		name string
		exs  []example
	}{"largest", sorted[n-1:]})
	return out
}

// BenchmarkExtractBySize: Extract por cuartil de tamaño de los ejemplos
// oficiales, y el más grande de cada versión. SetBytes da el tamaño medio.
func BenchmarkExtractBySize(b *testing.B) {
	for _, v := range versions {
		b.Run(v.name, func(b *testing.B) {
			all := officialExamples(b, v)
			e := benchExtractor(b, v)
			warm(e, all)
			for _, bucket := range sizeBuckets(all) {
				b.Run(bucket.name, func(b *testing.B) {
					var total int
					for _, ex := range bucket.exs {
						total += len(ex.raw)
					}
					b.SetBytes(int64(total / len(bucket.exs)))
					extractLoop(b, e, bucket.exs)
				})
			}
		})
	}
}

// BenchmarkExtractParallel: RunParallel con el mismo Extractor, para ver si la
// caché de expresiones o el mapa de Unsupported serializan. Comparar el
// ns/op con el de BenchmarkExtract: con GOMAXPROCS goroutines, un Extractor
// que no serializa baja ns/op cerca de GOMAXPROCS veces.
func BenchmarkExtractParallel(b *testing.B) {
	for _, v := range versions {
		b.Run(v.name, func(b *testing.B) {
			exs := officialExamples(b, v)
			e := benchExtractor(b, v)
			warm(e, exs)
			var next atomic.Int64
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := int(next.Add(1)) * 7919 // cada goroutine empieza en otro ejemplo
				for pb.Next() {
					ex := exs[i%len(exs)]
					_, _ = e.Extract(ex.resourceType, ex.raw, nil)
					i++
				}
			})
		})
	}
}
