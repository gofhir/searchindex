package searchindex_test

// Sustitución de valores y unidades (plan 003 §2.2, criterio 2). gen escribe
// siempre 1.5 en un decimal y unidades inventadas, así que los generados no
// ejercitan la escala ni UCUM. Aquí, en cada instancia generada:
//
//   - cada hoja decimal toma una forma de la lista, con escalas y exponentes
//     distintos;
//   - cada cantidad con code toma un código del ValueSet ucum-common del
//     package, con el sistema de UCUM y la unidad igual al código; los dos
//     límites de un Range comparten código, para ejercitar la unidad común;
//   - cada SampledData.data toma valores legibles, con E, U y L.
//
// La instancia sustituida pasa por el mismo oráculo que los generados. Con
// el canonicalizador, cada entrada lleva la forma canónica de su valor y su
// código, y nada más cambia.

import (
	"encoding/json"
	"fmt"
	"hash"
	"hash/fnv"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/internal/gen"
	"github.com/gofhir/searchindex/ucum"
)

// decimalForms: la prosa de §3.1.1.4.6 (2.0, 100, 1.00e2, 5.40e-3, 0.010),
// el cero, negativos y un valor de muchas cifras.
var decimalForms = []string{"2.0", "100", "1.00e2", "5.40e-3", "0.010", "0", "-1.5", "-0.25e1", "123456789.123456789", "37"}

const substitutedData = "1 E 2.50 -3 U L 1.0e1"

// substitutedDataFor: en R5 data admite códigos («decimal values or codes»),
// así que lleva uno que no es un valor.
func substitutedDataFor(v version) string {
	if v.name == "R5" {
		return substitutedData + " ARTIFACT"
	}
	return substitutedData
}

// ucumCommonCodes: los códigos del ValueSet ucum-common del package núcleo.
func ucumCommonCodes(t testing.TB, core string) []string {
	t.Helper()
	var vs struct {
		Compose struct {
			Include []struct {
				Concept []struct{ Code string }
			}
		}
	}
	if err := json.Unmarshal(packageResource(t, core, "ValueSet", "http://hl7.org/fhir/ValueSet/ucum-common"), &vs); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, inc := range vs.Compose.Include {
		for _, c := range inc.Concept {
			out = append(out, c.Code)
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: ucum-common has no codes", core)
	}
	return out
}

func pick[T any](list []T, key string) T {
	h := fnv.New32a()
	h.Write([]byte(key))
	return list[int(h.Sum32()%uint32(len(list)))]
}

// setValue reemplaza el valor JSON en loc.
func setValue(res map[string]any, loc string, value any) {
	path := leafPath(loc)
	var cur any = res
	for _, step := range path[:len(path)-1] {
		switch s := step.(type) {
		case string:
			cur = cur.(map[string]any)[s]
		case int:
			cur = cur.([]any)[s]
		}
	}
	switch s := path[len(path)-1].(type) {
	case string:
		cur.(map[string]any)[s] = value
	case int:
		cur.([]any)[s] = value
	}
}

type substitutionStats struct {
	decimals, codes, data int
}

// substitute devuelve una copia de la instancia con los valores sustituidos.
func substitute(t *testing.T, gi generatedInstance, codes []string, data string, st *substitutionStats) generatedInstance {
	t.Helper()
	doc, err := decodeNumbers(gi.JSON())
	if err != nil {
		t.Fatal(err)
	}
	res := doc.(map[string]any)
	nodes := append([]gen.Node(nil), gi.Nodes...)
	at := map[string]int{}
	for i, n := range nodes {
		at[n.Location] = i
	}
	set := func(loc, text string, value any) bool {
		i, ok := at[loc]
		if !ok {
			return false
		}
		nodes[i].Value = text
		setValue(res, loc, value)
		return true
	}
	for _, n := range gi.Nodes {
		if n.Type == "decimal" {
			form := pick(decimalForms, gi.Name+n.Location)
			set(n.Location, form, json.Number(form))
			st.decimals++
			continue
		}
		// gen.TypeOf recorre la StructureDefinition: solo para las hojas que
		// pueden ser de una cantidad (ronda 1 del review, Fable 4).
		parent, last := parentLoc(n.Location)
		if last != "code" && last != "data" {
			continue
		}
		ptyp := gi.typeOf(parent)
		switch {
		case last == "code" && oracleQuantityTypes[ptyp]:
			// Los límites de un Range comparten código.
			key := parent
			if grand, _ := parentLoc(parent); gi.typeOf(grand) == "Range" {
				key = grand
			}
			code := pick(codes, gi.Name+key)
			set(n.Location, code, code)
			if !set(parent+".system", ucumSystemURL, ucumSystemURL) {
				continue
			}
			set(parent+".unit", code, code)
			st.codes++
		case last == "data" && ptyp == "SampledData":
			set(n.Location, data, data)
			st.data++
		}
	}
	out := gi
	out.Instance = gen.Instance{Name: gi.Name, Resource: res, Nodes: nodes}
	return out
}

const ucumSystemURL = "http://unitsofmeasure.org"

// numericOnly: las definiciones con solo los parámetros number y quantity,
// para extraer solo lo que la sustitución cambia.
type numericOnly struct{ searchindex.Definitions }

// Conflicts: estas definiciones filtran los parámetros y no tienen conflictos propios
// (plan 006).
func (numericOnly) Conflicts() []searchindex.Conflict { return nil }

func (d numericOnly) SearchParameters(resourceType string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range d.Definitions.SearchParameters(resourceType) {
		if sp.Type == "number" || sp.Type == "quantity" {
			out = append(out, sp)
		}
	}
	return out
}

func TestQuantitySubstitution(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			set, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			defs := numericOnly{set}
			codes := ucumCommonCodes(t, filepath.Join(dir, corePackages[v.name]))
			plain, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model})
			if err != nil {
				t.Fatal(err)
			}
			c, err := ucum.New()
			if err != nil {
				t.Fatal(err)
			}
			withCanon, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, Quantities: c})
			if err != nil {
				t.Fatal(err)
			}
			st := generatedStats{params: map[string]int{}, digests: map[string]hash.Hash{}}
			var failures []string
			fail := func(f string, args ...any) {
				if len(failures) < 30 {
					failures = append(failures, fmt.Sprintf(f, args...))
				}
			}
			run := oracleRun{st: &st, fail: fail, e: plain, defs: defs, v: v, res: testResolver{isResource: v.model.IsResource}, cache: fhirpath.NewExpressionCache(4096)}
			var sub substitutionStats
			canonical, sharedUnit := 0, 0
			for _, gi := range generatedInstances(t, dir, v) {
				si := substitute(t, gi, codes, substitutedDataFor(v), &sub)
				run.check(t, si)
				raw := si.JSON()
				a, errA := plain.Extract(si.resourceType, raw, nil)
				b, errB := withCanon.Extract(si.resourceType, raw, nil)
				if errA != nil || errB != nil {
					fail("%s: %v %v", si.Name, errA, errB)
					continue
				}
				for code, qs := range b.Index.Quantities {
					for i, q := range qs {
						for _, x := range []*searchindex.Quantity{&q, q.Low, q.High} {
							if x == nil || x.Range {
								continue
							}
							var want *searchindex.CanonicalQuantity
							if x.System == ucumSystemURL && x.Code != "" {
								if cq, ok := c.Canonical(x.Value, x.Code); ok {
									want = &cq
								}
							}
							if !reflect.DeepEqual(x.Canonical, want) {
								fail("%s %s[%d]: canonical %+v, want %+v", si.Name, code, i, x.Canonical, want)
							}
							if x.Canonical != nil {
								canonical++
							}
							x.Canonical = nil
						}
						if q.Range && q.Low != nil && q.High != nil && q.Code != "" {
							sharedUnit++
						}
						qs[i] = q
					}
				}
				// Sin el canónico, el Index es el mismo.
				if !reflect.DeepEqual(a.Index, b.Index) {
					fail("%s: the canonicalizer changed more than Quantity.Canonical", si.Name)
				}
			}
			t.Logf("%s: %d instances, %d entries compared; substituted %d decimals, %d UCUM codes, %d SampledData; %d canonical forms, %d Range with a shared unit",
				v.name, st.instances, st.entries, sub.decimals, sub.codes, sub.data, canonical, sharedUnit)
			if len(failures) > 0 {
				t.Errorf("%d+ failures; first ones:\n  %s", len(failures), strings.Join(failures, "\n  "))
			}
			if sub.decimals < 100 || sub.codes < 100 || canonical < 100 || sharedUnit == 0 || sub.data == 0 {
				t.Errorf("the substitution exercises too little: %+v, %d canonical, %d shared unit", sub, canonical, sharedUnit)
			}
		})
	}
}
