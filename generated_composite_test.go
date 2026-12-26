package searchindex_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"
	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/internal/gen"
)

// El oráculo de composites y near sobre los generados (plan 004 §2.3,
// criterio 1, y §3, 4). Producción evalúa cada componente con el elemento
// como foco en una variable. El oráculo toma otro camino: para el elemento i,
// evalúa (E)[i].select(componente) sobre el recurso, y las entradas de cada
// valor salen de la tabla del oráculo de los parámetros simples, con el tipo
// de la definition del componente (R5 §3.2.1.5.16). fhirpath no da la
// ubicación de un primitivo, así que asignar valores de una evaluación global
// a su elemento no es posible.
//
// La selección es de fhirpath, como en producción; las hojas de gen la
// controlan (plan 004 §6.2, R1-4, decisión del usuario): cada valor tiene que
// estar bajo su elemento, y cada hoja de gen bajo el elemento, en un camino
// que el componente lee en algún elemento, tiene que estar en su tupla. Un
// valor que fhirpath pierde o cruza en un elemento queda visible.

// compositeKeyOf serializa un composite: por componente, las claves de sus
// valores ordenadas, en el orden de los componentes.
func compositeKeyOf(components [][]string) string {
	out := make([][]string, len(components))
	for i, c := range components {
		out[i] = slices.Clone(c)
		sort.Strings(out[i])
	}
	return entryKey(out)
}

// valueEntry es la clave de un valor de componente, la misma que su tipo
// tiene como parámetro simple.
func valueEntry(v searchindex.Value) string {
	if p := valueShapeProblem(v); p != "" {
		return "invalid: " + p
	}
	switch {
	case v.Token != nil:
		return entryKey(*v.Token)
	case v.String != nil:
		return entryKey(*v.String)
	case v.URI != nil:
		return entryKey(*v.URI)
	case v.Reference != nil:
		return entryKey(*v.Reference)
	case v.Date != nil:
		return entryKey(*v.Date)
	case v.Number != nil:
		return keyOfNumber(*v.Number)
	case v.Quantity != nil:
		return keyOfQuantity(*v.Quantity)
	}
	return "invalid: empty value"
}

func keyOfComposite(c searchindex.Composite) string {
	components := make([][]string, len(c.Components))
	for i, vals := range c.Components {
		for _, v := range vals {
			components[i] = append(components[i], valueEntry(v))
		}
	}
	return compositeKeyOf(components)
}

type coordinatesKey struct{ Latitude, Longitude string }

func keyOfCoordinates(c searchindex.Coordinates) string {
	return entryKey(coordinatesKey{exactDecimal(c.Latitude), exactDecimal(c.Longitude)})
}

// compositeExpectation: lo que el oráculo espera de un composite en una
// instancia.
type compositeExpectation struct {
	entries []string
	// warnings son los motivos esperados: los de la regla de cada valor y los
	// de un valor que la regla del componente no admite o que no aportó nada.
	warnings []string
	invalid  string
}

// oracleComponentTypes: los tipos de componente con regla, los de los
// parámetros simples (search-param-type).
var oracleComponentTypes = map[string]bool{"token": true, "string": true, "uri": true, "reference": true, "date": true, "number": true, "quantity": true}

// expectedComposite calcula las entradas de un composite. ok es false si el
// composite no se puede extraer (un componente sin definición o sin regla): no
// espera entradas.
func (run oracleRun) expectedComposite(lv leaves, doc *fhirpath.Document, sp searchindex.SearchParameter) (compositeExpectation, bool) {
	var x compositeExpectation
	compTypes := make([]string, len(sp.Components))
	for i, c := range sp.Components {
		csp, ok := run.defs.SearchParameterByURL(c.Definition)
		if !ok || !oracleComponentTypes[csp.Type] {
			return x, false
		}
		compTypes[i] = csp.Type
	}
	opts := []fhirpath.EvalOption{fhirpath.WithModel(run.v.model), fhirpath.WithResolver(run.res)}
	eval := func(expr string) (types.Collection, error) {
		e, err := run.cache.Get(expr)
		if err != nil {
			return nil, err
		}
		return doc.EvaluateWithOptions(e, opts...)
	}
	elements, err := eval(sp.Expression)
	if err != nil {
		x.invalid = "composite expression: " + err.Error()
		return x, true
	}
	tuples := make([][][]string, len(elements))
	// valueLocs: por elemento y componente, las ubicaciones de sus valores;
	// paths: por componente, los caminos que su expresión lee, sin evaluarla.
	valueLocs := make([][][]string, len(elements))
	paths := make([][]componentPath, len(sp.Components))
	for ci, c := range sp.Components {
		paths[ci] = componentPaths(c.Expression)
	}
	elementLocs := make([]string, len(elements))
	for i, el := range elements {
		if o, ok := el.(*types.ObjectValue); ok {
			elementLocs[i] = o.Location()
		}
	}
	for i := range elements {
		tuples[i] = make([][]string, len(sp.Components))
		valueLocs[i] = make([][]string, len(sp.Components))
		for ci, c := range sp.Components {
			vals, err := eval(fmt.Sprintf("(%s)[%d].select(%s)", sp.Expression, i, c.Expression))
			if err != nil {
				x.invalid = fmt.Sprintf("element %d, component %d: %v", i, ci+1, err)
				return x, true
			}
			// Un componente con %resource lee fuera de su elemento (plan 004
			// §1.5.6): no se controla por ubicación.
			located := elementLocs[i] != "" && !strings.Contains(c.Expression, "%resource")
			for _, val := range vals {
				if located {
					locs := lv.locationsUnder(val, elementLocs[i])
					if len(locs) == 0 {
						x.invalid = fmt.Sprintf("element %d (%s), component %d: value %q is not under its element in gen's leaves", i, elementLocs[i], ci+1, val.String())
						return x, true
					}
					valueLocs[i][ci] = append(valueLocs[i][ci], locs...)
				}
				var e expectation
				if o, ok := val.(*types.ObjectValue); ok {
					e = lv.expected(compTypes[ci], val, o.Location(), run.v.model.IsResource)
				} else if _, isBool := val.(types.Boolean); isBool {
					e = lv.expected(compTypes[ci], val, "", run.v.model.IsResource)
				} else if e, _ = lv.primitive(compTypes[ci], val, run.v.model.IsResource); len(lv.withValue(val.String())) == 0 {
					e.invalid = fmt.Sprintf("component %d: value %q is not a generated leaf", ci+1, val.String())
				}
				if e.invalid != "" {
					x.invalid = e.invalid
					return x, true
				}
				switch {
				case e.unsupported:
					x.warnings = append(x.warnings, fmt.Sprintf("composite component %d: value type %s not supported for %s", ci+1, val.Type(), compTypes[ci]))
				case e.warning:
					x.warnings = append(x.warnings, fmt.Sprintf("composite component %d: a value of type %s produced no entries", ci+1, val.Type()))
				}
				x.warnings = append(x.warnings, e.reasons...)
				tuples[i][ci] = append(tuples[i][ci], e.entries...)
			}
		}
	}
	if !run.skipLeafControls {
		if problem := lv.missedLeaves(elementLocs, valueLocs, paths); problem != "" {
			x.invalid = problem
			return x, true
		}
		if problem := lv.missedElements(sp.Expression, elementLocs, paths); problem != "" {
			x.invalid = problem
			return x, true
		}
	}
	for _, t := range tuples {
		if !slices.ContainsFunc(t, func(c []string) bool { return len(c) == 0 }) {
			x.entries = append(x.entries, compositeKeyOf(t))
		}
	}
	return x, true
}

var leafIndex = regexp.MustCompile(`\[\d+\]`)

func under(loc, prefix string) bool {
	return loc == prefix || strings.HasPrefix(loc, prefix+".") || strings.HasPrefix(loc, prefix+"[")
}

// locationsUnder: dónde puso gen el valor, bajo el elemento. Un objeto trae
// su ubicación; un primitivo, la de las hojas con su texto.
func (lv leaves) locationsUnder(val types.Value, element string) []string {
	if o, ok := val.(*types.ObjectValue); ok {
		if under(o.Location(), element) && lv.hasUnder(o.Location()) {
			return []string{o.Location()}
		}
		return nil
	}
	// Como en primitive: si fhirpath da el tipo, descarta las hojas de otro
	// tipo con el mismo texto (un integer 1 y un code 1).
	var out, typed []string
	for _, n := range lv.withValue(val.String()) {
		if under(n.Location, element) {
			out = append(out, n.Location)
			if n.Type == kindOf(val.Type()) {
				typed = append(typed, n.Location)
			}
		}
	}
	if len(typed) > 0 {
		return typed
	}
	return out
}

// componentPath es una rama de la expresión de un componente leída sin
// evaluarla: los elementos del camino y el tipo que filtra (as(T), ofType(T)
// o «as T»), o ninguno.
type componentPath struct {
	segments []string
	typ      string
}

var typeFilter = regexp.MustCompile(`^(.*)\.(?:as|ofType)\((\w+)\)$`)

// selectionLosses: ramas de componente que fhirpath no selecciona aunque una
// lectura de la especificación diga que leen. No se controlan por las hojas de
// gen, y el diferencial y el alcance las muestran (plan 004 §1.5.9:
// value.as(DateTime) da vacío sobre un dateTime). Es una decisión de fhirpath,
// no un defecto: as() de un primitivo FHIR por un tipo System responde como
// is() en todas las versiones, igual que fhirpath.js y el validador de HL7
// (gofhir/fhirpath#241, cerrado sin cambio, y #259; anexo A del plan 004).
var selectionLosses = map[string]bool{"value.as(DateTime)": true}

// componentPaths lee las ramas de la expresión de un componente. Una rama
// con %resource lee fuera del elemento (plan 004 §1.5.6), y una con otra
// función no tiene un camino estático: esas no se controlan.
func componentPaths(expr string) []componentPath {
	paths, _ := componentBranches(expr)
	return paths
}

// componentBranches: las ramas con camino estático, y las que no se
// controlan con su motivo (plan 004 §7.7, P7-2).
func componentBranches(expr string) (paths []componentPath, skipped []string) {
	for _, b := range strings.Split(expr, "|") {
		b = strings.TrimSpace(b)
		for strings.HasPrefix(b, "(") && strings.HasSuffix(b, ")") {
			b = strings.TrimSpace(b[1 : len(b)-1])
		}
		switch {
		case selectionLosses[b]:
			skipped = append(skipped, b+": known selection loss")
			continue
		case strings.Contains(b, "%"):
			skipped = append(skipped, b+": reads a variable")
			continue
		}
		branch := b
		typ := ""
		if i := strings.Index(b, " as "); i >= 0 {
			b, typ = b[:i], strings.TrimSpace(b[i+4:])
		} else if m := typeFilter.FindStringSubmatch(b); m != nil {
			b, typ = m[1], m[2]
		}
		if strings.ContainsAny(b, "() ") {
			skipped = append(skipped, branch+": no static path")
			continue
		}
		paths = append(paths, componentPath{segments: strings.Split(b, "."), typ: typ})
	}
	return paths, skipped
}

// reads: el camino rel (relativo al elemento, con índices) está bajo la rama.
// El último elemento puede ser un choice: value lee valueQuantity si el tipo
// filtrado es Quantity, o cualquier valueX si no hay filtro. Si no es choice
// y la rama filtra un tipo, typeAt da el tipo declarado del prefijo de rel de
// n elementos; un tipo desconocido no se controla.
func (p componentPath) reads(rel string, typeAt func(n int) string) bool {
	segs := strings.Split(leafIndex.ReplaceAllString(rel, ""), ".")
	n := len(p.segments)
	if len(segs) < n || !slices.Equal(segs[:n-1], p.segments[:n-1]) {
		return false
	}
	last, name := segs[n-1], p.segments[n-1]
	switch {
	case last == name && p.typ == "":
		return true
	case last == name:
		return typeAt != nil && strings.EqualFold(typeAt(n), p.typ)
	case !strings.HasPrefix(last, name) || len(last) == len(name):
		return false
	case p.typ != "":
		return strings.EqualFold(last[len(name):], p.typ) && unicode.IsUpper(rune(last[len(name)]))
	}
	return unicode.IsUpper(rune(last[len(name)]))
}

// expectedElements: las ubicaciones de los elementos que la expresión del
// composite selecciona según las hojas de gen, leída sin evaluarla. Cada rama
// es un camino desde el recurso; una rama con funciones o variables no tiene
// camino estático, y entonces ok es false y no se controla (plan 004 §6.4,
// R2-3).
func (lv leaves) expectedElements(expr string) (locs []string, ok bool) {
	seen := map[string]bool{}
	branches := componentPaths(expr)
	if len(branches) != len(strings.Split(expr, "|")) {
		return nil, false
	}
	for _, p := range branches {
		if p.typ != "" {
			return nil, false
		}
		n := len(p.segments)
		for _, node := range lv.nodes {
			segs := strings.Split(node.Location, ".")
			if len(segs) < n || !slices.Equal(strings.Split(leafIndex.ReplaceAllString(strings.Join(segs[:n], "."), ""), "."), p.segments) {
				continue
			}
			if loc := strings.Join(segs[:n], "."); !seen[loc] {
				seen[loc] = true
				locs = append(locs, loc)
			}
		}
	}
	return locs, true
}

// missedElements compara los elementos que fhirpath seleccionó con los que la
// expresión del composite selecciona según las hojas de gen.
//
// Sin unión, cada elemento esperado con una hoja que algún componente lee
// tiene que estar seleccionado: un defecto compartido que pierde el elemento
// entero deja las dos tuplas vacías, y las hojas lo delatan (R2-3).
//
// Con unión (|), FHIRPath elimina los duplicados con = (N1 §6.5.1): los
// esperados se agrupan en clases con la tabla de §6.1.1 (elementsEqual), y
// cada clase tiene exactamente un elemento seleccionado, el que sea, porque
// cuál sobrevive depende del orden (anexo B; plan 004 §7.7, P7-3). En los dos
// casos, ningún elemento seleccionado está fuera de los esperados.
func (lv leaves) missedElements(expr string, elementLocs []string, paths [][]componentPath) string {
	expected, ok := lv.expectedElements(expr)
	if !ok {
		return ""
	}
	for _, el := range elementLocs {
		if el != "" && !slices.Contains(expected, el) {
			return fmt.Sprintf("element %s: the composite expression selected it, and gen's leaves give no such element", el)
		}
	}
	if strings.Contains(expr, "|") {
		var classes [][]string
		for _, el := range expected {
			i := slices.IndexFunc(classes, func(c []string) bool { return elementsEqual(lv.subtree(c[0]), lv.subtree(el)) })
			if i < 0 {
				classes = append(classes, []string{el})
			} else {
				classes[i] = append(classes[i], el)
			}
		}
		for _, c := range classes {
			n := 0
			for _, el := range elementLocs {
				if slices.Contains(c, el) {
					n++
				}
			}
			if n != 1 {
				return fmt.Sprintf("elements %v are equal by FHIRPath = (N1 §6.1.1), and the union selected %d of them, not 1", c, n)
			}
		}
		return ""
	}
	for _, el := range expected {
		if slices.Contains(elementLocs, el) {
			continue
		}
		for _, node := range lv.nodes {
			if !under(node.Location, el) || node.Location == el {
				continue
			}
			rel := strings.TrimPrefix(strings.TrimPrefix(node.Location, el), ".")
			for ci, ps := range paths {
				if slices.ContainsFunc(ps, func(p componentPath) bool { return p.reads(rel, nil) }) {
					return fmt.Sprintf("element %s: gen's leaf %s is read by component %d, and the composite expression did not select the element", el, node.Location, ci+1)
				}
			}
		}
	}
	return ""
}

// missedLeaves: una hoja de gen bajo el elemento i, en un camino que la
// expresión del componente lee, que no está bajo ninguno de los valores que
// fhirpath seleccionó para el componente en i.
func (lv leaves) missedLeaves(elementLocs []string, valueLocs [][][]string, paths [][]componentPath) string {
	for i, el := range elementLocs {
		if el == "" {
			continue
		}
		for _, n := range lv.nodes {
			if !under(n.Location, el) || n.Location == el {
				continue
			}
			rel := strings.TrimPrefix(strings.TrimPrefix(n.Location, el), ".")
			var typeAt func(int) string
			if lv.typeOf != nil {
				typeAt = func(k int) string {
					return lv.typeOf(el + "." + strings.Join(strings.Split(rel, ".")[:k], "."))
				}
			}
			for ci, ps := range paths {
				if slices.ContainsFunc(ps, func(p componentPath) bool { return p.reads(rel, typeAt) }) &&
					!slices.ContainsFunc(valueLocs[i][ci], func(l string) bool { return under(n.Location, l) }) {
					return fmt.Sprintf("element %d (%s), component %d: gen's leaf %s is on a path the component reads but not in its tuple", i, el, ci+1, n.Location)
				}
			}
		}
	}
	return ""
}

// Los motivos de las advertencias de near, escritos aparte de la librería, y su
// clase: una posición sin latitud o sin longitud no se puede leer (incomplete);
// una fuera del rango de WGS84 no tiene nada perdido (no-value; plan 011b, D5).
const (
	oracleReasonIncomplete = "position without latitude or longitude"
	oracleReasonOutOfRange = "position out of range (latitude -90..90, longitude -180..180)"
)

// oracleWGS84Range: la latitud va de -90 a 90 y la longitud de -180 a 180
// (R4 §3.1.1.4.21, «using the WGS84 datum»), con los límites incluidos y
// escritos aquí con big.Rat, sin la función de la librería.
func oracleWGS84Range(lat, lon decimal.Decimal) bool {
	in := func(d decimal.Decimal, limit int64) bool {
		r := d.Rat()
		return r.Cmp(big.NewRat(-limit, 1)) >= 0 && r.Cmp(big.NewRat(limit, 1)) <= 0
	}
	return in(lat, 90) && in(lon, 180)
}

// expectedCoordinates: near sobre Location.position, desde las hojas de gen.
// reason es la advertencia que espera la posición, vacía si ninguna.
func expectedCoordinates(lv leaves, loc string) (entries []string, reason string) {
	lat, lon := lv.get(loc+".latitude"), lv.get(loc+".longitude")
	if lat == "" || lon == "" {
		return nil, oracleReasonIncomplete
	}
	la, err1 := oracleDecimal(lat)
	lo, err2 := oracleDecimal(lon)
	if err1 != nil || err2 != nil {
		return []string{"invalid coordinates " + lat + " " + lon}, ""
	}
	entry := entryKey(coordinatesKey{exactDecimal(la), exactDecimal(lo)})
	if !oracleWGS84Range(la, lo) {
		return []string{entry}, oracleReasonOutOfRange
	}
	return []string{entry}, ""
}

// checkCompositeOrSpecial compara el Index de un composite o de un special con
// el oráculo. Devuelve las advertencias esperadas: cuántas por valor sin
// entradas y los demás motivos.
func (run oracleRun) checkCompositeOrSpecial(in gen.Instance, lv leaves, doc *fhirpath.Document, sp searchindex.SearchParameter, ix searchindex.Index) (int, []string) {
	st, fail := run.st, run.fail
	n := valuesOf(ix, sp.Code)
	st.params[sp.URL] += n
	if n > 0 {
		h := st.digests[sp.URL]
		if h == nil {
			h = sha256.New()
			st.digests[sp.URL] = h
		}
		b, _ := json.Marshal(digestOf(in.Name, ix, sp.Code))
		h.Write(b)
	}
	got := actualEntries(ix, sp.Code)
	st.entries += len(got)
	var want, reasons []string
	empties := 0
	if sp.Type == "composite" {
		x, ok := run.expectedComposite(lv, doc, sp)
		if !ok {
			if !unsupportedFor(run.e, sp.URL, "") {
				fail("%s %s: the oracle cannot extract the composite, and the extractor does not report it as Unsupported", in.Name, sp.Code)
			}
			if len(got) > 0 {
				fail("%s %s: an unsupported composite has %d entries", in.Name, sp.Code, len(got))
			}
			return 0, nil
		}
		if x.invalid != "" {
			fail("%s %s: oracle: %s", in.Name, sp.Code, x.invalid)
			return 0, nil
		}
		want = x.entries
		for _, w := range x.warnings {
			if strings.HasSuffix(w, "produced no entries") {
				empties++
			} else {
				reasons = append(reasons, w)
			}
		}
	} else {
		expr, err := run.cache.Get(sp.Expression)
		if err != nil {
			fail("%s %s: expression does not compile: %v", in.Name, sp.Code, err)
			return 0, nil
		}
		col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(run.v.model), fhirpath.WithResolver(run.res))
		if err != nil {
			fail("%s %s: unexpected evaluation error: %v", in.Name, sp.Code, err)
			return 0, nil
		}
		for _, val := range col {
			o, ok := val.(*types.ObjectValue)
			// near busca sobre Location.position (descripción de
			// Location-near); los demás special no se indexan (plan 004, D3).
			if !ok || o.Location() != "Location.position" {
				if !unsupportedFor(run.e, sp.URL, val.Type()) {
					fail("%s %s: special value %s is not near, and the extractor does not report it as Unsupported", in.Name, sp.Code, val.Type())
				}
				continue
			}
			entries, reason := expectedCoordinates(lv, o.Location())
			if reason != "" {
				reasons = append(reasons, reason)
			}
			want = append(want, entries...)
		}
	}
	if extra, missing := multisetDiff(got, want); len(extra) > 0 || len(missing) > 0 {
		fail("%s %s: index differs from the expected one:\n    extra   %v\n    missing %v", in.Name, sp.Code, extra, missing)
	}
	return empties, reasons
}
