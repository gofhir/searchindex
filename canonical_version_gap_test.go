package searchindex_test

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/searchindex"
)

// Plan 012, D5 (ADR-014): qué tipos canónicos tienen el elemento `version` y no
// tienen un SearchParameter núcleo `version` con ese tipo en `base`. Se mide en los
// packages núcleo oficiales (R4 4.0.1, R4B 4.3.0, R5 5.0.0), no a mano: la versión
// de negocio de un canonical sale del parámetro `version` del índice (R4 §3.1.1.4.13,
// R5 references §2.1.3.0.7), y un tipo sin ese parámetro no puede resolver
// `url|versión`. El resultado se fija aquí y se informa a HL7 (plan 012 §8.6).
// versionGap es lo medido: los tipos canónicos con el elemento y sin el parámetro.
var versionGap = map[string][]string{
	"R4":  nil,
	"R4B": nil,
	"R5":  {"ObservationDefinition", "SpecimenDefinition", "TestPlan"},
}

// coreVersionFacts lee de un package núcleo los tipos con el elemento `<T>.version`
// y los tipos que un SearchParameter con código `version` declara en `base`.
func coreVersionFacts(t testing.TB, file string) (withElement, withParameter map[string]bool) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	withElement, withParameter = map[string]bool{}, map[string]bool{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		base := path.Base(h.Name)
		if path.Dir(h.Name) != "package" || !strings.HasSuffix(base, ".json") {
			continue
		}
		isSD, isSP := strings.HasPrefix(base, "StructureDefinition-"), strings.HasPrefix(base, "SearchParameter-")
		if !isSD && !isSP {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			ResourceType string
			Kind         string
			Derivation   string
			Name         string
			Code         string
			Base         []string
			Snapshot     struct{ Element []struct{ ID string } }
		}
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		switch {
		case isSP && r.ResourceType == "SearchParameter" && r.Code == "version":
			for _, b := range r.Base {
				withParameter[b] = true
			}
		case isSD && r.ResourceType == "StructureDefinition" && r.Kind == "resource" && r.Derivation == "specialization":
			for _, e := range r.Snapshot.Element {
				if e.ID == r.Name+".version" {
					withElement[r.Name] = true
				}
			}
		}
	}
	return withElement, withParameter
}

func TestSpecCanonicalVersionParameterGap(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			set, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			canon, ok := searchindex.CanonicalResourceTypes(set)
			if !ok {
				t.Fatal("no canonical types")
			}
			withElement, withParameter := coreVersionFacts(t, filepath.Join(dir, corePackages[v.name]))
			if len(withElement) < 25 || len(withParameter) < 20 {
				t.Fatalf("read %d types with the element and %d with the parameter: the package was not read", len(withElement), len(withParameter))
			}
			var gap, noElement []string
			for _, ty := range canon {
				switch {
				case !withElement[ty]:
					noElement = append(noElement, ty)
				case !withParameter[ty]:
					gap = append(gap, ty)
				}
			}
			slices.Sort(gap)
			t.Logf("%s: %d canonical types; %d with `version` and no SearchParameter: %v; without the element: %v", v.name, len(canon), len(gap), gap, noElement)
			if !slices.Equal(gap, versionGap[v.name]) {
				t.Errorf("%s: types with the element and no parameter %v, want %v (update plan 012 §8.6 and the HL7 observation)", v.name, gap, versionGap[v.name])
			}
			// El parámetro se declara por tipo en `base`: el del R5 `TestPlan` no existe.
			if v.name == "R5" && !slices.Contains(gap, "TestPlan") {
				t.Errorf("R5: TestPlan has the element and no parameter (ADR-013)")
			}
		})
	}
}
