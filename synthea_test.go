package searchindex_test

// Volumen con Synthea (datos sintéticos, plan 001 §4): SEARCHINDEX_SYNTHEA
// apunta a un directorio de Bundles transaction R4 generados por Synthea. Sin
// la variable se omite. Exige cero errores y que ninguna advertencia de valor
// sin entradas tenga contenido buscable (el mismo oráculo de examples_test.go).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestSyntheaVolume(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_SYNTHEA")
	if dir == "" {
		t.Skip("SEARCHINDEX_SYNTHEA no definido")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("sin Bundles en %s (%v)", dir, err)
	}
	v := versions[0]
	defs, _ := v.defs()
	e := newExtractor(t, v)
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
			for _, w := range res.Warnings {
				warnings[head.ResourceType+"."+w.Param+": "+warningKind(w.Reason)]++
				if strings.HasSuffix(w.Reason, "no aportó ninguna entrada") && hasSearchableContent(paramTypeOf(defs, head.ResourceType, w.Param), w.Value) {
					t.Errorf("%s %s: valor con contenido buscable sin entradas: %s", head.ResourceType, w.Param, w.Value)
				}
			}
		}
	}
	elapsed := time.Since(start)
	t.Logf("%d Bundles, %d recursos, %d valores, %v (%.0f µs por recurso)", len(files), resources, values, elapsed.Round(time.Millisecond), float64(elapsed.Microseconds())/float64(resources))
	keys := make([]string, 0, len(warnings))
	for k := range warnings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("  advertencia %s × %d", k, warnings[k])
	}
}
