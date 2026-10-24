package searchindex_test

// Volumen con Synthea (datos sintéticos, plan 001 §4): SEARCHINDEX_SYNTHEA
// apunta a un directorio de Bundles transaction R4 generados por Synthea. Sin
// la variable se omite. Exige cero errores, que ninguna advertencia de valor
// sin entradas tenga contenido buscable (el mismo oráculo de examples_test.go)
// y, como Synthea escribe fechas válidas, que ninguna fecha advierta salvo un
// Timing sin límites absolutos (plan 002 §3).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/fhirpath"
)

func TestSyntheaVolume(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_SYNTHEA")
	if dir == "" {
		t.Skip("SEARCHINDEX_SYNTHEA not set")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Bundles in %s (%v)", dir, err)
	}
	v := versions[0]
	defs, _ := v.defs()
	e := newExtractor(t, v)
	cache := fhirpath.NewExpressionCache(4096)
	var resources, values int
	warnings := map[string]int{}
	start := time.Now()
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var b struct {
			Entry []struct {
				Resource json.RawMessage `json:"resource"`
			} `json:"entry"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, entry := range b.Entry {
			var head struct{ ResourceType string }
			if json.Unmarshal(entry.Resource, &head) != nil {
				continue
			}
			res, err := e.Extract(head.ResourceType, entry.Resource, nil)
			if err != nil {
				t.Errorf("%s %s: %v", filepath.Base(f), head.ResourceType, err)
				continue
			}
			resources++
			drops, err := silentDateDrops(e, defs, v.model, cache, head.ResourceType, entry.Resource, res)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range drops {
				t.Errorf("%s %s", head.ResourceType, d)
			}
			for code := range res.Index.Tokens {
				values += len(res.Index.Tokens[code])
			}
			for code := range res.Index.Strings {
				values += len(res.Index.Strings[code])
			}
			for code := range res.Index.URIs {
				values += len(res.Index.URIs[code])
			}
			for code := range res.Index.References {
				values += len(res.Index.References[code])
			}
			for code := range res.Index.Dates {
				values += len(res.Index.Dates[code])
			}
			for _, w := range res.Warnings {
				warnings[head.ResourceType+"."+w.Param+": "+warningKind(w.Reason)]++
				paramType := paramTypeOf(defs, head.ResourceType, w.Param)
				if strings.HasSuffix(w.Reason, "produced no entries") && hasSearchableContent(paramType, w.Value) {
					t.Errorf("%s %s: value with searchable content and no entries: %s", head.ResourceType, w.Param, w.Value)
				}
				if paramType == "date" && w.Reason != "Timing has no absolute bounds" {
					t.Errorf("%s %s: date warning %q on %s", head.ResourceType, w.Param, w.Reason, w.Value)
				}
			}
		}
	}
	elapsed := time.Since(start)
	t.Logf("%d Bundles, %d resources, %d values, %v (%.0f µs per resource)", len(files), resources, values, elapsed.Round(time.Millisecond), float64(elapsed.Microseconds())/float64(resources))
	keys := make([]string, 0, len(warnings))
	for k := range warnings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("  warning %s x %d", k, warnings[k])
	}
}
