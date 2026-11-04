package searchindex_test

// Sustitución de formas (plan 002 §4.3 y §11.4): las hojas date, dateTime e
// instant de los generados que alcanza una expresión date se reemplazan por
// cada forma de la tabla, y por pares de límites en un Period. Se toma una
// hoja por estrato: recurso, tipo y contexto (primitiva, start o end de un
// Period, event de un Timing).
//
// Cada hoja se ubica primero con una sonda: un valor único que, evaluado con
// las expresiones, muestra qué resultados la contienen (la hoja misma o el
// Period o Timing que la trae). Con la forma, cada uno de esos resultados
// cambia su lectura de la del oráculo con la sonda a la del oráculo con la
// forma, y nada más cambia: ni las otras entradas ni las otras advertencias.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex"
)

// substitutionForms: la tabla de formas de la ADR-008 (dateForms), más la
// fracción de 10 dígitos, un segundo intercalar real (31-12-2016) y un offset
// negativo (§11.4).
func substitutionForms() []string {
	var out []string
	for _, f := range dateForms {
		out = append(out, f.text)
	}
	return append(out, "2020-01-15T10:30:00.1234567891Z", "2016-12-31T23:59:60Z", "2020-01-15T10:30:00-03:00")
}

// periodPairs: start y end de un Period con precisiones y zonas distintas,
// invertidos por menos del ancho y por más.
var periodPairs = [][2]string{
	{"2020-01-15T10:30:00+05:30", "2020-01-15T12:00:00"},
	{"2020-01-15T10:30:00", "2020-01-15T10:30:00+05:00"},
	{"2020-01-15", "2020-01-16T10:00:00-03:00"},
	{"2020", "2020-01"},
	{"2020-01-15T10:30:00.500Z", "2020-01-15T10:30:00Z"},
	{"2020-01-16", "2020-01-15"},
	{"2020-01-16", "2020-01-15T23:00:00+05:00"},
}

// dateOnly: las definiciones con solo los parámetros date, para extraer solo
// lo que la sustitución compara (§11.4, costo).
type dateOnly struct{ searchindex.Definitions }

// Conflicts: estas definiciones filtran los parámetros y no tienen conflictos propios
// (plan 006).
func (dateOnly) Conflicts() []searchindex.Conflict { return nil }

func (d dateOnly) SearchParameters(resourceType string) []searchindex.SearchParameter {
	return slices.DeleteFunc(d.Definitions.SearchParameters(resourceType), func(sp searchindex.SearchParameter) bool { return sp.Type != "date" })
}

// leafPath: los pasos JSON de una ubicación («X.a[0].b» → a, 0, b), sin el
// tipo de recurso.
func leafPath(loc string) []any {
	var out []any
	for _, seg := range strings.Split(loc, ".")[1:] {
		name, idx, ok := strings.Cut(seg, "[")
		out = append(out, name)
		if ok {
			i, _ := strconv.Atoi(strings.TrimSuffix(idx, "]"))
			out = append(out, i)
		}
	}
	return out
}

var indexPattern = regexp.MustCompile(`\[\d+\]`)

// setLeaf reemplaza el valor en loc y devuelve el anterior.
func setLeaf(res map[string]any, loc, value string) string {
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
	var old any
	switch s := path[len(path)-1].(type) {
	case string:
		m := cur.(map[string]any)
		old, m[s] = m[s], value
	case int:
		a := cur.([]any)
		old, a[s] = a[s], value
	}
	return old.(string)
}

func parentLoc(loc string) (string, string) {
	i := strings.LastIndex(loc, ".")
	return loc[:i], loc[i+1:]
}

// leafContext: primitiva, Period.start, Period.end o Timing.event.
func leafContext(gi generatedInstance, loc string) string {
	parent, last := parentLoc(loc)
	switch typ := gi.typeOf(parent); {
	case typ == "Period" && (last == "start" || last == "end"):
		return "Period." + last
	case typ == "Timing" && strings.HasPrefix(last, "event["):
		return "Timing.event"
	}
	return "primitive"
}

// probeFor: un valor único por hoja y tipo, válido para el tipo.
func probeFor(typ string, i int) string {
	if typ == "instant" {
		return fmt.Sprintf("19%02d-03-04T05:06:07Z", 70+i)
	}
	return fmt.Sprintf("19%02d-03-04", 70+i)
}

// container: un resultado de la expresión que contiene una hoja sustituida.
type container struct {
	loc, typ  string
	primitive bool
}

// containerOracle: las entradas y las advertencias del oráculo para un
// resultado, con las hojas de la instancia y los valores sustituidos.
func containerOracle(lv leaves, values map[string]string, c container) (entries, reasons []string, invalid string) {
	if c.primitive {
		v := values[c.loc]
		r, err := oracleDate(v)
		if err != nil {
			return nil, []string{wantUnparseable}, ""
		}
		return []string{entryKey(r)}, oracleDateReasons(c.typ, v), ""
	}
	// Solo cambian los valores: las ubicaciones, que recorren indices y
	// hasUnder, son las mismas.
	at := maps.Clone(lv.at)
	for loc, v := range values {
		n := at[loc]
		n.Value = v
		at[loc] = n
	}
	var e expectation
	leaves{at: at, nodes: lv.nodes}.expectedDate(&e, c.typ, c.loc, func(x any) { e.entries = append(e.entries, entryKey(x)) })
	return e.entries, e.reasons, e.invalid
}

// subtract quita de xs cada elemento de ys; ok es false si alguno falta.
func subtract(xs, ys []string) ([]string, bool) {
	out := slices.Clone(xs)
	for _, y := range ys {
		i := slices.Index(out, y)
		if i < 0 {
			return out, false
		}
		out = slices.Delete(out, i, i+1)
	}
	return out, true
}

func sameMultiset(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestDateFormSubstitution(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e, err := searchindex.New(searchindex.Config{Definitions: dateOnly{defs}, Model: v.model})
			if err != nil {
				t.Fatal(err)
			}
			res := testResolver{isResource: v.model.IsResource}
			cache := fhirpath.NewExpressionCache(4096)
			var failures []string
			fail := func(f string, args ...any) {
				if len(failures) < 30 {
					failures = append(failures, fmt.Sprintf(f, args...))
				}
			}
			strata := map[string]bool{}
			// unreached: las rutas, sin índices, que ya se sondearon y ninguna
			// expresión date alcanza; no se vuelven a sondear.
			unreached := map[string]bool{}
			substitutions, compared := 0, 0
			for _, gi := range generatedInstances(t, dir, v) {
				var params []searchindex.SearchParameter
				for _, sp := range defs.SearchParameters(gi.resourceType) {
					if sp.Type == "date" && sp.Expression != "" {
						params = append(params, sp)
					}
				}
				lv := newLeaves(gi.Nodes)
				for _, leaf := range gi.Nodes {
					if !dateTypes[leaf.Type] {
						continue
					}
					ctx := leafContext(gi, leaf.Location)
					key := gi.resourceType + " " + leaf.Type + " " + ctx
					path := gi.resourceType + " " + indexPattern.ReplaceAllString(leaf.Location, "")
					if strata[key] || unreached[path] {
						continue
					}
					cases := [][][2]string{} // cada caso: pares ubicación-valor
					for _, f := range substitutionForms() {
						cases = append(cases, [][2]string{{leaf.Location, f}})
					}
					endLoc := ""
					if ctx == "Period.start" {
						parent, _ := parentLoc(leaf.Location)
						endLoc = parent + ".end"
						if _, ok := lv.at[endLoc]; ok {
							for _, p := range periodPairs {
								cases = append(cases, [][2]string{{leaf.Location, p[0]}, {endLoc, p[1]}})
							}
						} else {
							endLoc = ""
						}
					}
					// La sonda: cada hoja que alguna sustitución toca, con un
					// valor único.
					probes := map[string]string{leaf.Location: probeFor(leaf.Type, 0)}
					if endLoc != "" {
						probes[endLoc] = probeFor(lv.at[endLoc].Type, 1)
					}
					originals := map[string]string{}
					for loc, p := range probes {
						originals[loc] = setLeaf(gi.Resource, loc, p)
					}
					probeJSON := gi.JSON()
					base, err := e.Extract(gi.resourceType, probeJSON, nil)
					if err != nil {
						t.Fatal(err)
					}
					doc, err := fhirpath.NewDocument(probeJSON)
					if err != nil {
						t.Fatal(err)
					}
					// Los resultados de cada parámetro que contienen una hoja
					// sondeada.
					containers := map[string][]container{}
					for _, sp := range params {
						expr, err := cache.Get(sp.Expression)
						if err != nil {
							t.Fatal(err)
						}
						col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(v.model), fhirpath.WithResolver(res))
						if err != nil {
							continue // R5 «as» sobre listas: sin entradas en los dos lados
						}
						for _, val := range col {
							if o, ok := val.(*types.ObjectValue); ok {
								for loc := range probes {
									if strings.HasPrefix(loc, o.Location()+".") {
										containers[sp.Code] = append(containers[sp.Code], container{loc: o.Location(), typ: val.Type()})
										break
									}
								}
								continue
							}
							for loc, p := range probes {
								if val.String() == p {
									containers[sp.Code] = append(containers[sp.Code], container{loc: loc, typ: lv.at[loc].Type, primitive: true})
								}
							}
						}
					}
					if len(containers) == 0 {
						for loc, o := range originals {
							setLeaf(gi.Resource, loc, o)
						}
						unreached[path] = true
						continue // ninguna expresión date alcanza la hoja
					}
					strata[key] = true
					// El oráculo con la sonda, una vez por resultado.
					type reading struct {
						entries, reasons []string
						invalid          string
					}
					probed := map[string][]reading{}
					for code, cont := range containers {
						for _, c := range cont {
							en, re, in := containerOracle(lv, probes, c)
							probed[code] = append(probed[code], reading{en, re, in})
						}
					}
					for _, cs := range cases {
						// La sonda es única en el recurso: el caso es el JSON
						// sondeado con la sonda reemplazada, sin volver a
						// serializar.
						values := maps.Clone(probes)
						caseJSON := probeJSON
						for _, sub := range cs {
							values[sub[0]] = sub[1]
							q, _ := json.Marshal(probes[sub[0]])
							if bytes.Count(probeJSON, q) != 1 {
								t.Fatalf("%s: probe %s is not unique", gi.Name, q)
							}
							v, _ := json.Marshal(sub[1])
							caseJSON = bytes.Replace(caseJSON, q, v, 1)
						}
						got, err := e.Extract(gi.resourceType, caseJSON, nil)
						if err != nil {
							t.Fatal(err)
						}
						substitutions++
						// Todos los parámetros date: los que no contienen la
						// hoja no cambian (ronda 1 del review, Codex 3).
						for _, sp := range params {
							code, cont := sp.Code, containers[sp.Code]
							wantEntries, wantReasons := actualEntries(base.Index, code), warningsOf(base, code)
							ok := true
							for i, c := range cont {
								be, br, bi := probed[code][i].entries, probed[code][i].reasons, probed[code][i].invalid
								ne, nr, ni := containerOracle(lv, values, c)
								if bi != "" || ni != "" {
									fail("%s %s %v: oracle: %s%s", gi.Name, code, cs, bi, ni)
									ok = false
									continue
								}
								var okE, okR bool
								wantEntries, okE = subtract(wantEntries, be)
								wantReasons, okR = subtract(wantReasons, br)
								if !okE || !okR {
									fail("%s %s: with the probe, the index differs from the oracle for %s: entries %v reasons %v", gi.Name, code, c.loc, be, br)
									ok = false
								}
								wantEntries = append(wantEntries, ne...)
								wantReasons = append(wantReasons, nr...)
							}
							if !ok {
								continue
							}
							compared++
							if g := actualEntries(got.Index, code); !sameMultiset(g, wantEntries) {
								extra, missing := multisetDiff(g, wantEntries)
								fail("%s %s %v: index differs from the oracle:\n    extra   %v\n    missing %v", gi.Name, code, cs, extra, missing)
							}
							if g := warningsOf(got, code); !sameMultiset(g, wantReasons) {
								fail("%s %s %v: warnings %q, the oracle expects %q", gi.Name, code, cs, g, wantReasons)
							}
						}
					}
					for loc, o := range originals {
						setLeaf(gi.Resource, loc, o)
					}
				}
			}
			// Las rutas sin alcance se cuentan: si crecen sin que cambie gen,
			// una expresión dejó de alcanzar sus hojas (ronda 1, Fable F7).
			t.Logf("%s: %d strata, %d unreached paths, %d substitutions, %d parameter comparisons", v.name, len(strata), len(unreached), substitutions, compared)
			if len(failures) > 0 {
				t.Errorf("%d+ failures; first ones:\n  %s", len(failures), strings.Join(failures, "\n  "))
			}
		})
	}
}

// warningsOf: los motivos de las advertencias de un parámetro.
func warningsOf(r searchindex.Result, code string) []string {
	var out []string
	for _, w := range r.Warnings {
		if w.Param == code {
			out = append(out, w.Reason)
		}
	}
	return out
}
