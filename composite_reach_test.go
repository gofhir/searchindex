package searchindex_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// compositeLosses son los composites sin entradas en algún ejemplo aunque los
// parámetros simples de sus componentes tengan datos, cada uno con su motivo:
// una pérdida conocida por un defecto de la definición (plan 004 §1.5), o un
// componente cuya expresión es más estrecha que la de su definition, que el
// composite sigue (R5 §3.2.1.5.16: component.expression). Por versión y URL.
var compositeLosses = func() map[string]map[string]string {
	const sp = "http://hl7.org/fhir/SearchParameter/"
	relationship := "known loss (plan 004 §1.5.2): the component definitions are swapped; each value is warned with its component index"
	narrower := func(def, expr, extra string) string {
		return "narrower component: " + expr + " reads less than " + def + ", which also reads " + extra
	}
	common := map[string]string{
		sp + "DocumentReference-relationship":            relationship,
		sp + "Observation-component-code-value-quantity": narrower("Observation-component-value-quantity", "value.as(Quantity)", "SampledData (Observation-ekg)"),
		sp + "Observation-combo-code-value-quantity":     narrower("Observation-combo-value-quantity", "value.as(Quantity)", "SampledData (Observation-ekg)"),
	}
	r4 := map[string]string{
		sp + "Observation-code-value-date":   "known loss (plan 004 §1.5.9): value.as(DateTime) gives nothing on a dateTime: fhirpath answers as() of a FHIR primitive by a System type like is(), by design (gofhir/fhirpath#241, closed without change; #259)",
		sp + "Observation-code-value-string": narrower("Observation-value-string", "value.as(string)", "CodeableConcept.text"),
	}
	out := map[string]map[string]string{"R4": {}, "R4B": {}, "R5": {
		sp + "Device-code-value-concept": "known loss (plan 004 §1.5.8): the root is Device, and specification and version are under Device.conformsTo in R5",
	}}
	for _, v := range []string{"R4", "R4B", "R5"} {
		for k, r := range common {
			out[v][k] = r
		}
	}
	for _, v := range []string{"R4", "R4B"} {
		for k, r := range r4 {
			out[v][k] = r
		}
	}
	return out
}()

// TestCompositeReach: plan 004 §2.3, criterio 2. Por ejemplo y composite, la
// relación de composición (§7.3 A): las tuplas son exactamente las de los
// parámetros simples sintéticos por elemento. Por versión, las tuplas de la
// relación son las del dorado (P7-1). Además, si cada componente tiene datos
// según el parámetro simple de su definition (otro camino que el del
// composite, §3, 3) y el composite no tiene entradas, la URL tiene que tener
// su motivo en compositeLosses.
func TestCompositeReach(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			missing := map[string]int{}
			reached := map[string]bool{}
			comp := newComposition(defs, v.model, nil)
			// expected: tuplas de la relación por URL, para el piso (P7-1).
			expected := map[string]int{}
			for _, ex := range readExamples(t, dir+"/"+examplePackages[v.name]) {
				r, err := e.Extract(ex.resourceType, ex.raw, nil)
				if err != nil {
					continue
				}
				for _, sp := range defs.SearchParameters(ex.resourceType) {
					if sp.Type != "composite" || unsupportedFor(e, sp.URL, "") {
						continue
					}
					all := true
					comps := make([]searchindex.SearchParameter, len(sp.Components))
					for i, c := range sp.Components {
						csp, _ := defs.SearchParameterByURL(c.Definition)
						comps[i] = csp
						all = all && valuesOf(r.Index, csp.Code) > 0 && slices.Contains(csp.Base, ex.resourceType)
					}
					values, err := comp.elementValues(ex.resourceType, ex.raw, sp, comps)
					if err != nil {
						t.Errorf("%s %s: composition relation: %v", ex.name, sp.Code, err)
						continue
					}
					for _, p := range checkComposition(values, r.Index.Composites[sp.Code]) {
						t.Errorf("%s %s: %s", ex.name, sp.Code, p)
					}
					expected[sp.URL] += len(expectedTuples(values))
					if !all {
						continue
					}
					if len(r.Index.Composites[sp.Code]) > 0 {
						reached[sp.URL] = true
					} else {
						missing[sp.URL]++
					}
				}
			}
			var out []string
			for url, n := range missing {
				if _, ok := compositeLosses[v.name][url]; !ok {
					out = append(out, fmt.Sprintf("%s (%d examples)", url, n))
				}
			}
			sort.Strings(out)
			if len(out) > 0 {
				t.Errorf("%s: composites without entries whose components have data, with no known loss:\n  %s", v.name, strings.Join(out, "\n  "))
			}
			for url := range compositeLosses[v.name] {
				if missing[url] == 0 {
					t.Errorf("%s: %s is a known loss but no example shows it: remove it", v.name, url)
				}
			}
			// Piso (plan 004 §7.7, P7-1): las tuplas de la relación son las
			// del dorado de los ejemplos, que no sale de esta corrida. Una
			// relación que quedara vacía junto con producción no pasa.
			g := readGolden(t, v.name)
			for url, p := range g.Params {
				if p.Type == "composite" && expected[url] != p.Values {
					t.Errorf("%s %s: the composition relation gives %d tuples, the golden has %d", v.name, url, expected[url], p.Values)
				}
			}
			for url, n := range expected {
				if p := g.Params[url]; n > 0 && p == nil {
					t.Errorf("%s %s: the composition relation gives %d tuples, the golden has none", v.name, url, n)
				}
			}
			t.Logf("%s: %d composites with entries", v.name, len(reached))
		})
	}
}

// reverseArrays invierte el orden de todos los arreglos del recurso. Los
// arreglos paralelos de un primitivo con extensiones (given y _given) se
// invierten igual, así que siguen alineados.
func reverseArrays(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = reverseArrays(e)
		}
	case []any:
		slices.Reverse(x)
		for i := range x {
			x[i] = reverseArrays(x[i])
		}
	}
	return v
}

// compositeMultisets: por código, el multiconjunto de entradas de cada
// composite y de cada near. En un composite cuya expresión es una unión, la
// clave no lleva la escala de los decimales: la unión elimina los elementos
// iguales por = (FHIRPath §6.5), y 1.0 = 1.00, así que cuál de los dos queda
// depende del orden (Observation-decimal, plan 004 §5).
func compositeMultisets(ix searchindex.Index, union map[string]bool) map[string][]string {
	out := map[string][]string{}
	for code, cs := range ix.Composites {
		for _, c := range cs {
			k := keyOfComposite(c)
			if union[code] {
				components := make([][]string, len(c.Components))
				for i, vals := range c.Components {
					for _, v := range vals {
						components[i] = append(components[i], compositeValueKey(v))
					}
				}
				k = compositeKeyOf(components)
			}
			out[code] = append(out[code], k)
		}
		sort.Strings(out[code])
	}
	for code, cs := range ix.Coordinates {
		for _, c := range cs {
			out[code] = append(out[code], keyOfCoordinates(c))
		}
		sort.Strings(out[code])
	}
	return out
}

// TestCompositeMetamorphic: plan 004 §2.4. (a) Invertir el orden de todos los
// arreglos no cambia el multiconjunto de entradas: una entrada es un
// elemento, y ninguna expresión de composite o special de los packages núcleo
// depende del orden (sin first(), last(), índices, skip, take ni tail). (b)
// En una Observation, intercambiar los value[x] de dos componentes equivale a
// intercambiar sus code (R5 §3.2.1.5.16: los valores de un composite salen
// del mismo elemento); si mueve una tupla, el resultado difiere del original.
func TestCompositeMetamorphic(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel() // las versiones no comparten estado
			e := newExtractor(t, v)
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			union := map[string]bool{}
			for _, sp := range defs.AllSearchParameters() {
				if sp.Type == "composite" && strings.Contains(sp.Expression, "|") {
					union[sp.Code] = true
				}
			}
			// Solo los tipos con algún composite o special con expresión: en
			// los demás la relación no prueba nada y cuesta una extracción.
			relevant := func(rt string) bool {
				return slices.ContainsFunc(defs.SearchParameters(rt), func(sp searchindex.SearchParameter) bool {
					return sp.Type == "composite" || (sp.Type == "special" && sp.Expression != "")
				})
			}
			var reversed, swapped, moved int
			for _, ex := range readExamples(t, dir+"/"+examplePackages[v.name]) {
				if !relevant(ex.resourceType) {
					continue
				}
				base, err := e.Extract(ex.resourceType, ex.raw, nil)
				if err != nil {
					continue
				}
				want := compositeMultisets(base.Index, union)
				doc, err := decodeNumbers(ex.raw)
				if err != nil {
					t.Fatal(err)
				}
				rev, _ := json.Marshal(reverseArrays(doc))
				got, err := e.Extract(ex.resourceType, rev, nil)
				if err != nil {
					t.Errorf("%s: reversed arrays: %v", ex.name, err)
					continue
				}
				if g := compositeMultisets(got.Index, union); !reflect.DeepEqual(g, want) {
					t.Errorf("%s: reversing the arrays changed the composites:\n  got  %v\n  want %v", ex.name, g, want)
				}
				reversed++
				if ex.resourceType != "Observation" {
					continue
				}
				byValue, byCode, ok := swapComponents(ex.raw)
				if !ok {
					continue
				}
				a, errA := e.Extract(ex.resourceType, byValue, nil)
				b, errB := e.Extract(ex.resourceType, byCode, nil)
				if errA != nil || errB != nil {
					t.Errorf("%s: swapped components: %v %v", ex.name, errA, errB)
					continue
				}
				ma, mb := compositeMultisets(a.Index, union), compositeMultisets(b.Index, union)
				if !reflect.DeepEqual(ma, mb) {
					t.Errorf("%s: swapping the values of two components is not the same as swapping their codes:\n  values %v\n  codes  %v", ex.name, ma, mb)
				}
				swapped++
				if !reflect.DeepEqual(ma, want) {
					moved++
				}
			}
			t.Logf("%s: %d examples with reversed arrays, %d Observations with swapped components, %d of them moved a tuple", v.name, reversed, swapped, moved)
			if swapped == 0 || moved == 0 {
				t.Errorf("%s: the swap checked nothing (%d swapped, %d moved)", v.name, swapped, moved)
			}
		})
	}
}

// swapComponents: dos copias de la Observation, una con los value[x] de los
// dos primeros componentes intercambiados y otra con sus code intercambiados.
// ok es false si no hay dos componentes con code y value[x].
func swapComponents(raw []byte) (byValue, byCode []byte, ok bool) {
	var parts [2]map[string]any
	for i, swap := range []func(a, b map[string]any){
		func(a, b map[string]any) {
			va, vb := valueKeys(a), valueKeys(b)
			for _, k := range va {
				delete(a, k)
			}
			for _, k := range vb {
				delete(b, k)
			}
			for _, x := range vb {
				a[x] = parts[1][x]
			}
			for _, x := range va {
				b[x] = parts[0][x]
			}
		},
		func(a, b map[string]any) { a["code"], b["code"] = b["code"], a["code"] },
	} {
		doc, err := decodeNumbers(raw)
		if err != nil {
			return nil, nil, false
		}
		cs, _ := doc.(map[string]any)["component"].([]any)
		if len(cs) < 2 {
			return nil, nil, false
		}
		a, _ := cs[0].(map[string]any)
		b, _ := cs[1].(map[string]any)
		if a == nil || b == nil || a["code"] == nil || b["code"] == nil || len(valueKeys(a)) == 0 || len(valueKeys(b)) == 0 {
			return nil, nil, false
		}
		parts = [2]map[string]any{maps.Clone(a), maps.Clone(b)}
		swap(a, b)
		out, err := json.Marshal(doc)
		if err != nil {
			return nil, nil, false
		}
		if i == 0 {
			byValue = out
		} else {
			byCode = out
		}
	}
	return byValue, byCode, true
}

// valueKeys: las claves value[x] de un componente, con su _value[x].
func valueKeys(m map[string]any) []string {
	var out []string
	for k := range m {
		if strings.HasPrefix(k, "value") || strings.HasPrefix(k, "_value") {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// compositeValueKey es la clave de un valor de un componente sin la escala
// de sus decimales: los que la unión de una expresión deja o elimina por = no
// se distinguen por ella (FHIRPath §6.5; plan 004 §5). Un Range es una sola
// clave.
func compositeValueKey(v searchindex.Value) string {
	switch {
	case v.Token != nil:
		return "t|" + v.Token.System + "|" + v.Token.Code
	case v.String != nil:
		return "s|" + v.String.Exact
	case v.URI != nil:
		return "u|" + *v.URI
	case v.Reference != nil:
		return "r|" + v.Reference.URL
	case v.Date != nil:
		return "d|" + v.Date.Start.UTC().Format(time.RFC3339Nano)
	case v.Number != nil:
		return "n|" + float(v.Number.Value)
	case v.Quantity != nil:
		if v.Quantity.Range {
			return "q|range"
		}
		return "q|" + float(v.Quantity.Value) + "|" + v.Quantity.System + "|" + v.Quantity.Code
	}
	return "invalid"
}

// float: el decimal como float64, sin su escala.
func float(d decimal.Decimal) string {
	f, _ := d.Float64()
	return strconv.FormatFloat(f, 'g', -1, 64)
}
