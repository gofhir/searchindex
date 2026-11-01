package searchindex_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCompositeSelectionCoverage: por versión y composite, lo que el oráculo
// de los generados no controla con las hojas de gen (plan 004 §7.7, P7-2):
// la expresión del composite sin camino estático o con filtro de tipo (no hay
// control de elementos, expectedElements), y las ramas de componente con una
// variable, con funciones o con una pérdida conocida de selección (no hay
// control de hojas, componentPaths). La relación de composición no cubre la
// selección (§7.5), así que ahí solo queda fhirpath. El dorado
// testdata/composite-selection-coverage.json se revisa a mano: una rama nueva
// sin control falla hasta que se acepta con su motivo.
func TestCompositeSelectionCoverage(t *testing.T) {
	got := map[string]map[string][]string{}
	for _, v := range versions {
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		got[v.name] = map[string][]string{}
		for _, sp := range defs.AllSearchParameters() {
			if sp.Type != "composite" {
				continue
			}
			var out []string
			paths, skipped := componentBranches(sp.Expression)
			for _, s := range skipped {
				out = append(out, "elements: "+s)
			}
			for _, p := range paths {
				if p.typ != "" {
					out = append(out, "elements: "+strings.Join(p.segments, ".")+" filters type "+p.typ)
				}
			}
			for i, c := range sp.Components {
				_, skipped := componentBranches(c.Expression)
				for _, s := range skipped {
					out = append(out, fmt.Sprintf("component %d: %s", i+1, s))
				}
			}
			if len(out) > 0 {
				got[v.name][sp.URL] = out
			}
		}
	}
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	file := filepath.Join("testdata", "composite-selection-coverage.json")
	if os.Getenv("SEARCHINDEX_UPDATE_COVERAGE") != "" {
		if err := os.WriteFile(file, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (SEARCHINDEX_UPDATE_COVERAGE=1 creates it; review every entry)", err)
	}
	if !bytes.Equal(b, want) {
		t.Errorf("%s changed: a branch the oracle does not control appeared or disappeared; review with SEARCHINDEX_UPDATE_COVERAGE=1 and git diff", file)
	}
}
