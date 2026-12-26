package searchindex_test

// Oráculo de completitud de ida y vuelta por fuente (plan 004 §8.2, con P8-1
// y P8-2). No depende de server: evalúa cada expresión con el modelo de la
// versión (fhirpath.WithModel), conserva el tipo de cada resultado y exige,
// para los parámetros token, string, uri y reference:
//
//   - ida: cada fuente que la especificación indexa tiene un valor propio,
//     distinto de los de las demás fuentes (tokenRequired, refRequired,
//     primRequired y stringNodes, emparejamiento bipartito);
//   - vuelta: cada valor de searchindex sale de una fuente válida, distinta de
//     la de los demás valores, y con todos sus campos (para string, el
//     Normalized sale de oracleNormalize sobre Exact).
//
// Un resultado cuyo tipo la tabla de indexableTypes deja fuera no aporta
// fuentes, pero tiene que figurar en Unsupported o en una advertencia.
// Una advertencia solo excusa una fuente que la comprobación propia del test
// da por inválida (la gramática de referencias). Unsupported nunca excusa un
// tipo que la tabla admite: un Unsupported espurio no puede borrar valores.
//
// Circularidad declarada: la evaluación de FHIRPath es la misma de
// producción. El oráculo prueba la conversión de cada resultado a valores,
// no el motor.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex"
)

// indexableTypes: los tipos de dato que admite cada tipo de SearchParameter,
// de R4 search.html §3.1.1.4.8 (string), §3.1.1.4.9 (uri), §3.1.1.4.10
// (token) y §3.1.1.4.12-13 (reference), independiente de adr001.go. Los
// subtipos (code, url, canonical, id…) se reconocen con el modelo. Un
// elemento de tipo Resource también se busca como reference (§3.1.1.4.12).
var indexableTypes = map[string][]string{
	"string":    {"string", "HumanName", "Address"},
	"uri":       {"uri"},
	"token":     {"code", "boolean", "string", "uri", "Coding", "CodeableConcept", "CodeableReference", "Identifier", "ContactPoint"},
	"reference": {"Reference", "canonical", "uri", "CodeableReference"},
}

// fhirTypeName: el nombre FHIR de un tipo de sistema de FHIRPath
// (System.String, System.Boolean), que el modelo da a Resource.id en R4.
func fhirTypeName(t string) string {
	switch t {
	case types.TypeNameString:
		return "string"
	case types.TypeNameBoolean:
		return "boolean"
	}
	return t
}

// isCanonicalType: el modelo da a typ el tipo canonical o un subtipo suyo.
func isCanonicalType(model fhirpath.Model, typ string) bool {
	t := fhirTypeName(typ)
	return t == "canonical" || model.IsSubtype(t, "canonical")
}

// indexableFor: la especificación indexa un resultado de tipo typ en un
// parámetro de tipo paramType.
func indexableFor(model fhirpath.Model, paramType, typ string) bool {
	typ = fhirTypeName(typ)
	for _, t := range indexableTypes[paramType] {
		if typ == t || model.IsSubtype(typ, t) {
			return true
		}
	}
	return paramType == "reference" && model.IsResource(typ)
}

// srcResult es un resultado de la expresión, con el tipo del modelo.
type srcResult struct {
	typ       string
	text      string // como lo escribe Warning.Value
	json      string // para recorrer sus objetos
	valueless bool   // un primitivo escrito sin valor: no aporta nada
}

// specResolver resuelve las referencias con la gramática de la ADR-002
// escrita en el test (readReference), no con la de producción.
type specResolver struct{ isResource func(string) bool }

func (r specResolver) Resolve(_ context.Context, ref string) ([]byte, error) {
	p := readReference(ref, "", r.isResource)
	if p.Type == "" {
		return nil, fmt.Errorf("no type: %s", ref)
	}
	return []byte(fmt.Sprintf(`{"resourceType":%q,"id":%q}`, p.Type, p.ID)), nil
}

// evalSources evalúa la expresión con el modelo y conserva cada resultado con
// su tipo.
func evalSources(model fhirpath.Model, doc *fhirpath.Document, expr *fhirpath.Expression) ([]srcResult, error) {
	col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(model), fhirpath.WithResolver(specResolver{model.IsResource}))
	if err != nil {
		return nil, err
	}
	out := make([]srcResult, 0, len(col))
	for _, v := range col {
		r := srcResult{typ: v.Type(), valueless: types.IsValueless(v)}
		if o, ok := types.ElementOf(v); ok {
			r.text = string(o.Data())
		} else {
			r.text = v.String()
		}
		switch x := v.(type) {
		case *types.ObjectValue:
			r.json = r.text
		case types.String:
			r.json = jsonText(x.Value())
		case types.Boolean:
			r.json = jsonText(x.Bool())
		default:
			// Un número u otro primitivo: texto, para que ninguna regla de
			// raw lo lea como boolean o string (R9-2); su tipo lo decide.
			r.json = jsonText(v.String())
		}
		out = append(out, r)
	}
	return out, nil
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// srcCase es un par recurso-parámetro con lo que searchindex produjo.
type srcCase struct {
	sp       searchindex.SearchParameter
	model    fhirpath.Model
	results  []srcResult
	evalFail bool
	index    searchindex.Index
	warnings []searchindex.Warning // los del parámetro
	// reported: searchindex reportó en Unsupported un valor de ese tipo para
	// el parámetro.
	reported func(typ string) bool
	// stats cuenta lo que el oráculo comprobó (nil: no cuenta).
	stats *srcStats
}

// srcStats: cuántas fuentes exigidas y cuántos valores comprobó el oráculo.
type srcStats struct{ sources, rows, excused int }

// unpaired: los a a los que no se puede asignar un b distinto, con un
// emparejamiento bipartito máximo (caminos de aumento): una asignación golosa
// puede dar el único b de un a a otro que tenía más.
func unpaired[A, B any](as []A, bs []B, ok func(A, B) bool) []A {
	owner := make([]int, len(bs))
	for i := range owner {
		owner[i] = -1
	}
	var try func(a int, seen []bool) bool
	try = func(a int, seen []bool) bool {
		for i, b := range bs {
			if seen[i] || !ok(as[a], b) {
				continue
			}
			seen[i] = true
			if owner[i] < 0 || try(owner[i], seen) {
				owner[i] = a
				return true
			}
		}
		return false
	}
	var out []A
	for a := range as {
		if !try(a, make([]bool, len(bs))) {
			out = append(out, as[a])
		}
	}
	return out
}

// roundTrip: la ida (cada fuente de want tiene un valor distinto) y la vuelta
// (cada valor tiene una fuente distinta entre las válidas).
func roundTrip[T any](what string, valid, want []rawNode, rows []T, matches func(rawNode, T) bool) []string {
	var out []string
	for _, n := range unpaired(want, rows, matches) {
		out = append(out, fmt.Sprintf("source %s gives no %s", nodeText(n), what))
	}
	for _, r := range unpaired(rows, valid, func(r T, n rawNode) bool { return matches(n, r) }) {
		out = append(out, fmt.Sprintf("%s %+v has no distinct valid source", what, r))
	}
	return out
}

// stringRowMatches: el string es el texto del nodo y su Normalized sale del
// oráculo de normalización (§3.1.1.4.8), no de la producción (P8-1).
func stringRowMatches(o rawNode, s searchindex.String) bool {
	return o.prim != nil && *o.prim == s.Exact && s.Normalized == oracleNormalize(s.Exact)
}

// invalidSource: la comprobación propia del test dice que la fuente no es
// válida para su tipo de parámetro: una referencia literal que no cumple la
// gramática de references.html §2.3.0.2 (ADR-002). Solo ella puede quedar
// excusada por una advertencia (P8-2).
func invalidSource(c srcCase, n rawNode) bool {
	if c.sp.Type != "reference" {
		return false
	}
	text, rtype := "", ""
	switch {
	case n.prim != nil:
		if n.canonical {
			return false
		}
		text = *n.prim
	default:
		ref, ok := n.obj["reference"].(string)
		if !ok {
			return false
		}
		text, rtype = ref, str(n.obj, "type")
	}
	return readReferenceFor(text, rtype, c.model.IsResource, modelIsR5(c.model)).Kind == searchindex.KindUnknown
}

// completenessProblems aplica el oráculo a un par recurso-parámetro y devuelve cada
// fuente sin valor y cada valor sin fuente.
func completenessProblems(c srcCase) []string {
	code := c.sp.Code
	rows := len(c.index.Tokens[code]) + len(c.index.Strings[code]) + len(c.index.URIs[code]) + len(c.index.References[code])
	if c.evalFail {
		// Un error de evaluación no tiene fuentes: searchindex no indexa
		// nada y lo advierte.
		if rows > 0 || len(c.warnings) == 0 {
			return []string{fmt.Sprintf("the evaluation fails: %d values and %d warnings", rows, len(c.warnings))}
		}
		return nil
	}
	jsons := make([]string, len(c.results))
	for i, r := range c.results {
		jsons[i] = r.json
	}
	var nodes []rawNode
	if c.sp.Type == "string" {
		nodes = stringNodes(jsons)
	} else {
		nodes = rawNodesFor(jsons, c.model)
	}
	warned := func(i int) bool {
		return slices.ContainsFunc(c.warnings, func(w searchindex.Warning) bool { return w.Value == c.results[i].text })
	}
	var out []string
	for i, r := range c.results {
		if !indexableFor(c.model, c.sp.Type, r.typ) && !(c.reported != nil && c.reported(r.typ)) && !warned(i) {
			out = append(out, fmt.Sprintf("a value of type %s is neither indexable for %s nor reported: %s", r.typ, c.sp.Type, r.text))
		}
	}
	var valid, want []rawNode
	for _, n := range nodes {
		r := c.results[n.result]
		if r.valueless || !indexableFor(c.model, c.sp.Type, r.typ) {
			continue
		}
		n.typ = r.typ
		n.canonical = isCanonicalType(c.model, r.typ)
		valid = append(valid, n)
		required := false
		switch c.sp.Type {
		case "token":
			required = tokenRequired(n)
		case "string":
			required = true
		case "uri":
			required = primRequired(n)
		case "reference":
			required = refRequired(n)
		}
		if required && !(invalidSource(c, n) && warned(n.result)) {
			want = append(want, n)
		}
	}
	if c.stats != nil {
		c.stats.sources += len(want)
		c.stats.rows += rows
		c.stats.excused += len(valid) - len(want)
	}
	switch c.sp.Type {
	case "token":
		out = append(out, roundTrip("token", valid, want, c.index.Tokens[code], tokenMatches)...)
	case "string":
		out = append(out, roundTrip("string", valid, want, c.index.Strings[code], stringRowMatches)...)
	case "uri":
		out = append(out, roundTrip("uri", valid, want, c.index.URIs[code], uriMatches)...)
	case "reference":
		out = append(out, roundTrip("reference", valid, want, c.index.References[code], refMatches)...)
	}
	return out
}

// sourceParam: los tipos de parámetro que el oráculo recorre.
func sourceParam(sp searchindex.SearchParameter) bool {
	return sp.Expression != "" && len(indexableTypes[sp.Type]) > 0
}

// unsupportedOf: los tipos de valor que searchindex reportó en Unsupported
// para la URL.
func unsupportedOf(e *searchindex.Extractor, url string) map[string]bool {
	out := map[string]bool{}
	for _, u := range e.Unsupported() {
		if u.URL == url {
			out[u.ValueType] = true
		}
	}
	return out
}

// TestSourceCompleteness: el oráculo sobre los ejemplos oficiales y los
// generados de R4, R4B y R5.
func TestSourceCompleteness(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			cache := fhirpath.NewExpressionCache(2048)
			// Cada fuente se carga cuando le toca, y se suelta al terminar: no
			// conviven los ejemplos y los generados en memoria.
			for _, src := range []struct {
				name string
				load func() []example
			}{
				{"examples", func() []example { return readExamples(t, filepath.Join(dir, examplePackages[v.name])) }},
				{"generated", func() []example { return generatedInputs(t, dir, v) }},
			} {
				inputs := src.load()
				var pairs, problems int
				stats := &srcStats{}
				for _, ex := range inputs {
					res, err := e.Extract(ex.resourceType, ex.raw, nil)
					if err != nil {
						t.Errorf("%s: %v", ex.name, err)
						continue
					}
					doc, err := fhirpath.NewDocument(ex.raw)
					if err != nil {
						t.Errorf("%s: %v", ex.name, err)
						continue
					}
					var unsupported map[string]map[string]bool
					for _, sp := range defs.SearchParameters(ex.resourceType) {
						if !sourceParam(sp) {
							continue
						}
						expr, err := cache.Get(sp.Expression)
						if err != nil {
							continue // la definición no compila: Unsupported
						}
						results, err := evalSources(v.model, doc, expr)
						c := srcCase{stats: stats, sp: sp, model: v.model, results: results, evalFail: err != nil, index: res.Index,
							warnings: filter(res.Warnings, func(w searchindex.Warning) bool { return w.Param == sp.Code })}
						c.reported = func(typ string) bool {
							if unsupported == nil {
								unsupported = map[string]map[string]bool{}
							}
							if unsupported[sp.URL] == nil {
								unsupported[sp.URL] = unsupportedOf(e, sp.URL)
							}
							return unsupported[sp.URL][typ]
						}
						pairs++
						for _, p := range completenessProblems(c) {
							problems++
							if problems <= 40 {
								t.Errorf("%s %s %s: %s", src.name, ex.name, sp.Code, p)
							}
						}
					}
				}
				t.Logf("%s %s: %d resources, %d parameter pairs, %d sources, %d values, %d valid sources not required, %d problems", v.name, src.name, len(inputs), pairs, stats.sources, stats.rows, stats.excused, problems)
			}
		})
	}
}
