package searchindex_test

import (
	"fmt"
	"strings"

	"github.com/gofhir/fhirpath"

	"github.com/gofhir/searchindex"
)

// La relación de composición (plan 004 §7.3 A). Un composite es, por cada
// elemento de su expresión, la tupla de sus componentes, cada uno evaluado
// sobre el elemento y leído con el tipo de su definition (R4 search.html
// §3.1.1.4.17, R5 §3.2.1.5.16). La relación compara el composite con otro
// camino de producción: por cada elemento i y componente c, Extract con un
// parámetro simple sintético del tipo de la definition y la expresión
// (E)[i].select(c). No prueba la lectura de los valores ni la selección de
// fhirpath, que tienen sus propias referencias (§7.2): prueba la composición,
// con igualdad exacta de cada Value.

// syntheticDefs son las definiciones de la versión real con solo los
// parámetros sintéticos: FHIRVersion, IsArrayElement y BindingSystem son los
// de la versión (P7-1), y sin composites, New no revisa nada.
type syntheticDefs struct {
	searchindex.Definitions
	params []searchindex.SearchParameter
}

// Conflicts: los parámetros sintéticos no tienen conflictos (plan 006); los de la
// versión real no deben llegar a Unsupported de este Extractor.
func (d syntheticDefs) Conflicts() []searchindex.Conflict { return nil }

func (d syntheticDefs) SearchParameters(string) []searchindex.SearchParameter { return d.params }
func (d syntheticDefs) AllSearchParameters() []searchindex.SearchParameter    { return nil }
func (d syntheticDefs) SearchParameterByURL(string) (searchindex.SearchParameter, bool) {
	return searchindex.SearchParameter{}, false
}

// composition calcula la relación con la misma configuración que el
// Extractor que se prueba (modelo y QuantityCanonicalizer).
type composition struct {
	defs  searchindex.Definitions
	model fhirpath.Model
	canon searchindex.QuantityCanonicalizer
	// extractors: por expresión, cantidad de resultados y selecciones
	// ("#count", el que cuenta los resultados).
	extractors map[string]*searchindex.Extractor
}

func newComposition(defs searchindex.Definitions, model fhirpath.Model, canon searchindex.QuantityCanonicalizer) *composition {
	return &composition{defs: defs, model: model, canon: canon, extractors: map[string]*searchindex.Extractor{}}
}

// extract corre Extract con los parámetros sintéticos. Una expresión que no
// compila (Unsupported sin tipo de valor) o que no evalúa es un error: el
// esperado no puede quedar vacío en silencio (plan 004 §7.7, P7-1). Un valor
// de un tipo que la regla no admite sí es Unsupported con su tipo, y no forma
// tupla, como en el composite.
func (c *composition) extract(key, resourceType string, res []byte, params []searchindex.SearchParameter) (searchindex.Index, error) {
	e := c.extractors[key]
	if e == nil {
		var err error
		e, err = searchindex.New(searchindex.Config{Definitions: syntheticDefs{c.defs, params}, Model: c.model,
			Quantities: c.canon, CacheSize: len(params)})
		if err != nil {
			return searchindex.Index{}, err
		}
		c.extractors[key] = e
	}
	r, err := e.Extract(resourceType, res, nil)
	if err != nil {
		return searchindex.Index{}, err
	}
	for _, u := range e.Unsupported() {
		if u.ValueType == "" {
			return searchindex.Index{}, fmt.Errorf("synthetic parameter %s: %s", u.URL, u.Reason)
		}
	}
	for _, w := range r.Warnings {
		if strings.HasPrefix(w.Reason, "evaluation error") {
			return searchindex.Index{}, fmt.Errorf("synthetic parameter %s: %s", w.Param, w.Reason)
		}
	}
	return r.Index, nil
}

// elementValues: por elemento de la expresión del composite y por
// componente, los valores del parámetro simple sintético. comps son las
// definitions resueltas de los componentes.
func (c *composition) elementValues(resourceType string, res []byte, sp searchindex.SearchParameter, comps []searchindex.SearchParameter) ([][][]searchindex.Value, error) {
	sels := make([]string, len(comps))
	types := make([]string, len(comps))
	for ci, comp := range sp.Components {
		sels[ci], types[ci] = comp.Expression, comps[ci].Type
	}
	return c.results(resourceType, res, sp.Expression, sels, types)
}

// results: por resultado k de expr, y por cada sels[s], los valores del
// parámetro simple sintético de tipo types[s] con la expresión
// (expr)[k].select(sels[s]).
func (c *composition) results(resourceType string, res []byte, expr string, sels, types []string) ([][][]searchindex.Value, error) {
	base := []string{resourceType}
	// La cantidad de resultados, con las mismas opciones de producción.
	ix, err := c.extract(expr+"#count", resourceType, res, []searchindex.SearchParameter{
		{Code: "n", Type: "number", Expression: "(" + expr + ").count()", Base: base}})
	if err != nil {
		return nil, err
	}
	if len(ix.Numbers["n"]) != 1 {
		return nil, fmt.Errorf("the result count gave %d values", len(ix.Numbers["n"]))
	}
	n := int(ix.Numbers["n"][0].Value.IntPart())
	if n == 0 {
		return nil, nil
	}
	params := make([]searchindex.SearchParameter, 0, n*len(sels))
	for k := range n {
		for s, sel := range sels {
			params = append(params, searchindex.SearchParameter{Code: syntheticCode(k, s), Type: types[s],
				Expression: fmt.Sprintf("(%s)[%d].select(%s)", expr, k, sel), Base: base})
		}
	}
	ix, err = c.extract(fmt.Sprintf("%s#%d#%q#%q", expr, n, sels, types), resourceType, res, params)
	if err != nil {
		return nil, err
	}
	out := make([][][]searchindex.Value, n)
	for k := range n {
		out[k] = make([][]searchindex.Value, len(sels))
		for s := range sels {
			out[k][s] = indexValues(ix, syntheticCode(k, s))
		}
	}
	return out, nil
}

func syntheticCode(i, c int) string { return fmt.Sprintf("e%dc%d", i, c) }

// indexValues: los valores de un parámetro simple, como valores de
// componente.
func indexValues(ix searchindex.Index, code string) []searchindex.Value {
	var out []searchindex.Value
	for _, t := range ix.Tokens[code] {
		out = append(out, searchindex.Value{Token: &t})
	}
	for _, s := range ix.Strings[code] {
		out = append(out, searchindex.Value{String: &s})
	}
	for _, u := range ix.URIs[code] {
		out = append(out, searchindex.Value{URI: &u})
	}
	for _, r := range ix.References[code] {
		out = append(out, searchindex.Value{Reference: &r})
	}
	for _, d := range ix.Dates[code] {
		out = append(out, searchindex.Value{Date: &d})
	}
	for _, n := range ix.Numbers[code] {
		out = append(out, searchindex.Value{Number: &n})
	}
	for _, q := range ix.Quantities[code] {
		out = append(out, searchindex.Value{Quantity: &q})
	}
	return out
}

// expectedTuples: la tupla de cada elemento con valores en todos sus
// componentes.
func expectedTuples(values [][][]searchindex.Value) []searchindex.Composite {
	var out []searchindex.Composite
	for _, el := range values {
		complete := true
		for _, vs := range el {
			complete = complete && len(vs) > 0
		}
		if complete {
			out = append(out, searchindex.Composite{Components: el})
		}
	}
	return out
}

// checkComposition: el composite es igual, como multiconjunto y con cada
// Value completo, a las tuplas de la relación, y cada valor tiene una forma
// válida (plan 004 §7.7, P7-6).
func checkComposition(values [][][]searchindex.Value, got []searchindex.Composite) []string {
	var problems []string
	for _, c := range got {
		for ci, vs := range c.Components {
			for _, v := range vs {
				if p := valueShapeProblem(v); p != "" {
					problems = append(problems, fmt.Sprintf("component %d: %s", ci+1, p))
				}
			}
		}
	}
	var gotKeys, wantKeys []string
	for _, c := range got {
		gotKeys = append(gotKeys, keyOfComposite(c))
	}
	for _, c := range expectedTuples(values) {
		wantKeys = append(wantKeys, keyOfComposite(c))
	}
	extra, missing := multisetDiff(gotKeys, wantKeys)
	for _, k := range extra {
		problems = append(problems, "tuple not in the composition relation: "+k)
	}
	for _, k := range missing {
		problems = append(problems, "tuple of the composition relation missing: "+k)
	}
	return problems
}

// valueShapeProblem: un Value tiene exactamente una variante, y una cantidad
// cumple los invariantes de index.go (un Range sin Value ni Comparator).
func valueShapeProblem(v searchindex.Value) string {
	n := 0
	for _, set := range []bool{v.Token != nil, v.String != nil, v.URI != nil, v.Reference != nil, v.Date != nil, v.Number != nil, v.Quantity != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return fmt.Sprintf("a value with %d variants", n)
	}
	return quantityShapeProblem(v.Quantity)
}

func quantityShapeProblem(q *searchindex.Quantity) string {
	if q == nil || !q.Range {
		return ""
	}
	if !q.Value.IsZero() || q.Value.Exponent() != 0 || q.Comparator != "" {
		return fmt.Sprintf("a range with value %s and comparator %q", q.Value, q.Comparator)
	}
	return ""
}
