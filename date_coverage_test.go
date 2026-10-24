package searchindex_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/internal/gen"
)

// dateRuleTypes: los tipos con semántica de fecha en R4 search.html
// §3.1.1.4.7, copiados deliberadamente de la ADR-001 (plan 002 §2.4).
var dateRuleTypes = map[string]bool{"date": true, "dateTime": true, "instant": true, "Period": true, "Timing": true}

// expectedDateUnsupported: por versión, los pares parámetro–tipo de valor que
// una expresión date puede dar y que la §3.1.1.4.7 no define, escritos a mano
// con su elemento. Todos van a Unsupported con su ValueType (plan 002 §2.2).
//
// R5 no tiene ninguno: sus expresiones filtran por tipo
// (Procedure.occurrence.ofType(dateTime) | …).
var expectedDateUnsupported = map[string]map[string][]string{
	"R4": {
		// CarePlan.activity.detail.scheduled[x]: Timing | Period | string.
		"http://hl7.org/fhir/SearchParameter/CarePlan-activity-date": {"string"},
		// Procedure.performed[x]: dateTime | Period | string | Age | Range;
		// Immunization.occurrence[x]: dateTime | string.
		"http://hl7.org/fhir/SearchParameter/clinical-date": {"Age", "Range", "string"},
	},
	"R4B": {
		"http://hl7.org/fhir/SearchParameter/CarePlan-activity-date": {"string"},
		// R4B filtra Immunization.occurrence as dateTime; queda Procedure.performed[x].
		"http://hl7.org/fhir/SearchParameter/clinical-date": {"Age", "Range", "string"},
	},
}

// TestDateParamTypesCovered (plan 002 §2.4, hallazgo F9 y ronda 1 del review):
// los tipos que puede dar cada expresión date salen del modelo: cada rama de
// la expresión se resuelve con las StructureDefinition (gen.ElementTypes) y
// su filtro de tipo. Evaluar las expresiones sobre los generados tiene que
// dar exactamente esos tipos: si gen deja de recorrer un tipo de un [x], el
// test falla. Cada tipo tiene regla o está en expectedDateUnsupported, y el
// extractor reporta exactamente esos pares como Unsupported.
func TestDateParamTypesCovered(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			g := loadGen(t, dir, v)
			model := map[string]map[string]bool{} // URL → tipos según el modelo
			for _, rt := range g.ResourceTypes() {
				for _, sp := range defs.SearchParameters(rt) {
					if sp.Type != "date" || sp.Expression == "" {
						continue
					}
					types, err := modelTypes(g, v.model, rt, sp.Expression)
					if err != nil {
						t.Fatalf("%s on %s: %v", sp.URL, rt, err)
					}
					if model[sp.URL] == nil {
						model[sp.URL] = map[string]bool{}
					}
					for _, typ := range types {
						model[sp.URL][typ] = true
					}
				}
			}
			cache := fhirpath.NewExpressionCache(4096)
			res := testResolver{isResource: v.model.IsResource}
			seen := map[string]map[string]bool{} // URL → tipos
			for _, gi := range generatedInstances(t, dir, v) {
				raw := gi.JSON()
				if _, err := e.Extract(gi.resourceType, raw, nil); err != nil {
					t.Fatalf("%s: %v", gi.Name, err)
				}
				doc, err := fhirpath.NewDocument(raw)
				if err != nil {
					t.Fatal(err)
				}
				for _, sp := range defs.SearchParameters(gi.resourceType) {
					if sp.Type != "date" || sp.Expression == "" {
						continue
					}
					expr, err := cache.Get(sp.Expression)
					if err != nil {
						t.Fatal(err)
					}
					col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(v.model), fhirpath.WithResolver(res))
					if err != nil {
						continue // R5 «as» sobre listas: ya lo cubre TestGeneratedResources
					}
					for _, val := range col {
						if seen[sp.URL] == nil {
							seen[sp.URL] = map[string]bool{}
						}
						seen[sp.URL][val.Type()] = true
					}
				}
			}
			want := expectedDateUnsupported[v.name]
			var problems []string
			for url, types := range model {
				for typ := range types {
					if !seen[url][typ] {
						problems = append(problems, fmt.Sprintf("%s: the model allows %s, but no generated resource gives it", url, typ))
					}
				}
			}
			for url, types := range seen {
				for typ := range types {
					if !model[url][typ] {
						problems = append(problems, fmt.Sprintf("%s: a generated resource gives %s, which the model does not allow", url, typ))
					}
				}
			}
			for url, types := range seen {
				for typ := range types {
					if !dateRuleTypes[typ] && !contains(want[url], typ) {
						problems = append(problems, fmt.Sprintf("%s: type %s has no date rule and is not in expectedDateUnsupported", url, typ))
					}
				}
			}
			for url, types := range want {
				for _, typ := range types {
					if !seen[url][typ] {
						problems = append(problems, fmt.Sprintf("%s: expectedDateUnsupported lists %s, but no expression gives it: remove it", url, typ))
					}
				}
			}
			for _, u := range e.Unsupported() {
				if u.ParamType != "date" {
					continue
				}
				if !contains(want[u.URL], u.ValueType) {
					problems = append(problems, fmt.Sprintf("%s: Unsupported %q (%s) not expected", u.URL, u.ValueType, u.Reason))
				}
			}
			for url, types := range want {
				for _, typ := range types {
					if !unsupportedFor(e, url, typ) {
						problems = append(problems, fmt.Sprintf("%s: the extractor does not report %s as Unsupported", url, typ))
					}
				}
			}
			sort.Strings(problems)
			if len(problems) > 0 {
				t.Errorf("%d problems:\n  %s", len(problems), strings.Join(problems, "\n  "))
			}
		})
	}
}

// modelTypes: los tipos que la expresión puede dar sobre rt, según el modelo.
// Entiende la forma de las expresiones date de los packages: ramas unidas con
// «|», paréntesis, «.first()», y filtros «as T», «.as(T)» y «.ofType(T)» sobre
// una ruta de elementos. Una rama con la ruta de otro recurso no aplica; una
// sin recurso («start», en R5 clinical-date) se resuelve sobre rt. Otra
// sintaxis es un error: el test la tiene que aprender.
func modelTypes(g *gen.Generator, m fhirpath.Model, rt, expr string) ([]string, error) {
	var out []string
	for _, b := range splitUnion(expr) {
		b = strings.TrimSpace(b)
		b = strings.TrimSuffix(b, ".first()")
		if strings.HasPrefix(b, "(") && strings.HasSuffix(b, ")") && len(splitUnion(b[1:len(b)-1])) > 1 {
			sub, err := modelTypes(g, m, rt, b[1:len(b)-1])
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
			continue
		}
		if strings.HasPrefix(b, "(") && strings.HasSuffix(b, ")") {
			b = b[1 : len(b)-1]
		}
		f := branchForm.FindStringSubmatch(b)
		if f == nil {
			return nil, fmt.Errorf("branch %q: unknown syntax", b)
		}
		path, filter := f[1], f[2]+f[3]+f[4]
		root, rest, _ := strings.Cut(path, ".")
		bare := !unicode.IsUpper(rune(root[0]))
		switch {
		case bare:
			path = rt + "." + path
		case root == rt:
		case m.IsSubtype(rt, root):
			// Resource.meta.lastUpdated: la rama de un supertipo aplica a rt.
			path = rt + "." + rest
		default:
			continue
		}
		types := g.ElementTypes(path)
		if types == nil && bare {
			continue // la rama sin recurso es de otro tipo de recurso
		}
		if types == nil {
			return nil, fmt.Errorf("branch %q: %s does not resolve", b, path)
		}
		for _, typ := range types {
			if filter == "" || typ == filter {
				out = append(out, typ)
			}
		}
	}
	return out, nil
}

// branchForm: una ruta de elementos con un filtro de tipo opcional.
var branchForm = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]*(?:\.[a-z][A-Za-z0-9]*)*)(?: as ([A-Za-z]+)|\.as\(([A-Za-z]+)\)|\.ofType\(([A-Za-z]+)\))?$`)

// splitUnion separa las ramas de «|» que no están entre paréntesis.
func splitUnion(expr string) []string {
	var out []string
	depth, from := 0, 0
	for i, r := range expr {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case '|':
			if depth == 0 {
				out = append(out, expr[from:i])
				from = i + 1
			}
		}
	}
	return append(out, expr[from:])
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// silentDateDrops: los parámetros date de un recurso que perdieron un valor
// sin decirlo (plan 002 §3.2). Cada valor de la colección evaluada termina en
// un DateRange, una advertencia o Unsupported. Los valores se agrupan por su
// JSON: dos valores idénticos reciben el mismo trato, así que un grupo de c
// valores tiene un múltiplo de c advertencias, y o todos producen o ninguno.
// Un grupo sin advertencias produce c entradas; uno advertido, c o ninguna
// (una forma inválida o una hora sin zona producen y advierten). El número de
// entradas tiene que ser una de esas sumas (ronda 1: con un conjunto por valor,
// dos valores idénticos advertidos ocultaban la pérdida de uno). Solo detecta
// pérdidas, no valores mal calculados: eso lo hacen los oráculos
// independientes.
func silentDateDrops(e interface {
	Unsupported() []searchindex.Unsupported
}, defs interface {
	SearchParameters(string) []searchindex.SearchParameter
}, model fhirpath.Model, cache *fhirpath.ExpressionCache, rt string, raw []byte, r searchindex.Result) ([]string, error) {
	doc, err := fhirpath.NewDocument(raw)
	if err != nil {
		return nil, err
	}
	unsupported := map[[2]string]bool{}
	for _, u := range e.Unsupported() {
		unsupported[[2]string{u.URL, u.ValueType}] = true
	}
	warned := map[string]map[string]int{} // Param → Value → advertencias
	for _, w := range r.Warnings {
		if warned[w.Param] == nil {
			warned[w.Param] = map[string]int{}
		}
		warned[w.Param][w.Value]++
	}
	var out []string
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Type != "date" || sp.Expression == "" {
			continue
		}
		expr, err := cache.Get(sp.Expression)
		if err != nil {
			return nil, err
		}
		col, err := doc.EvaluateWithOptions(expr, fhirpath.WithModel(model), fhirpath.WithResolver(testResolver{isResource: model.IsResource}))
		if err != nil {
			if len(warned[sp.Code]) == 0 {
				out = append(out, sp.Code+": evaluation error without a warning")
			}
			continue
		}
		groups := map[string]int{} // Value → valores con ese JSON
		for _, v := range col {
			if !unsupported[[2]string{sp.URL, v.Type()}] {
				groups[rawJSON(v)]++
			}
		}
		// reachable[k]: k entradas es posible.
		reachable := []bool{true}
		for raw, c := range groups {
			w := warned[sp.Code][raw]
			if w%c != 0 {
				out = append(out, fmt.Sprintf("%s: %d identical values %s with %d warnings", sp.Code, c, raw, w))
			}
			next := make([]bool, len(reachable)+c)
			for k, ok := range reachable {
				if ok {
					next[k+c] = true
					next[k] = next[k] || w > 0
				}
			}
			reachable = next
		}
		if n := len(r.Index.Dates[sp.Code]); n >= len(reachable) || !reachable[n] {
			out = append(out, fmt.Sprintf("%s: %d ranges, not a possible count for values %v and warnings %v", sp.Code, n, groups, warned[sp.Code]))
		}
	}
	return out, nil
}

// rawJSON es el JSON de un valor, como Warning.Value.
func rawJSON(v types.Value) string {
	if o, ok := types.ElementOf(v); ok {
		return string(o.Data())
	}
	return v.String()
}

// TestNoDateValueDropped: ningún valor de un parámetro date se pierde en
// silencio, sobre los ejemplos oficiales y los generados de las tres versiones
// (Synthea lo corre TestSyntheaVolume).
func TestNoDateValueDropped(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			cache := fhirpath.NewExpressionCache(4096)
			check := func(name, rt string, raw []byte) {
				r, err := e.Extract(rt, raw, nil)
				if err != nil {
					t.Errorf("%s: %v", name, err)
					return
				}
				drops, err := silentDateDrops(e, defs, v.model, cache, rt, raw, r)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				for _, d := range drops {
					t.Errorf("%s %s", name, d)
				}
			}
			n := 0
			for _, ex := range readExamples(t, filepath.Join(dir, examplePackages[v.name])) {
				check(ex.name, ex.resourceType, ex.raw)
				n++
			}
			for _, gi := range generatedInstances(t, dir, v) {
				check(gi.Name, gi.resourceType, gi.JSON())
				n++
			}
			t.Logf("%s: %d resources", v.name, n)
		})
	}
}

// TestSilentDateDropsSeesIdenticalValues: el oráculo de pérdidas detecta que
// falte una de dos entradas de valores idénticos y advertidos (ronda 1, Codex
// y Fable). Dos Composition.event.period con una hora sin zona producen dos
// entradas y dos advertencias; quitar una entrada tiene que reportarse.
func TestSilentDateDropsSeesIdenticalValues(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			cache := fhirpath.NewExpressionCache(16)
			raw := []byte(`{"resourceType":"Composition","event":[{"period":{"start":"2020-01-15T10:00:00"}},{"period":{"start":"2020-01-15T10:00:00"}}]}`)
			r, err := e.Extract("Composition", raw, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(r.Index.Dates["period"]); got != 2 {
				t.Fatalf("period: %d ranges, want 2 (warnings %v)", got, r.Warnings)
			}
			if drops, err := silentDateDrops(e, defs, v.model, cache, "Composition", raw, r); err != nil || len(drops) > 0 {
				t.Fatalf("complete result reported: %v %v", drops, err)
			}
			r.Index.Dates["period"] = r.Index.Dates["period"][:1]
			if drops, err := silentDateDrops(e, defs, v.model, cache, "Composition", raw, r); err != nil || !containsPrefix(drops, "period:") {
				t.Fatalf("a dropped range was not reported: %v %v", drops, err)
			}
		})
	}
}

func containsPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// dateForms: la tabla de formas de la ADR-008, escrita a mano desde la prosa de
// datatypes.html: date es año, año-mes o día; dateTime agrega la hora con
// segundos y zona («If hours and minutes are specified, a timezone offset
// SHALL be populated»); instant exige segundos y zona. Las precisiones de hora
// y de minuto no están en ningún tipo.
var dateForms = []struct {
	text  string
	valid map[string]bool // por tipo, según la prosa
	// noZone: hora sin zona. En dateTime es su propio motivo (wantNoZone), no
	// una forma inválida; en date e instant, las dos cosas.
	noZone bool
}{
	{"2020", map[string]bool{"date": true, "dateTime": true}, false},
	{"2020-01", map[string]bool{"date": true, "dateTime": true}, false},
	{"2020-01-15", map[string]bool{"date": true, "dateTime": true}, false},
	{"2020-01-15T10Z", map[string]bool{}, false},
	{"2020-01-15T10:30Z", map[string]bool{}, false},
	{"2020-01-15T10:30:00Z", map[string]bool{"dateTime": true, "instant": true}, false},
	{"2020-01-15T10:30:00.123Z", map[string]bool{"dateTime": true, "instant": true}, false},
	{"2020-01-15T10:30:00+05:30", map[string]bool{"dateTime": true, "instant": true}, false},
	{"2020-01-15T10:30:00", map[string]bool{}, true},
}

// regexDiverges: donde la regex del package difiere de la prosa, a sabiendas
// (plan 002 §1.1): la de dateTime de R5 deja la zona opcional.
var regexDiverges = map[string]map[string]bool{
	"R5": {"dateTime 2020-01-15T10:30:00": true},
}

// TestDateFormsMatchRegex verifica la tabla de formas de la ADR-008 contra la
// regex de cada tipo en el core de cada versión, y que el extractor advierta
// exactamente las formas que la tabla da por inválidas.
func TestDateFormsMatchRegex(t *testing.T) {
	dir := packagesDir(t)
	elements := map[string]struct{ resource, param string }{
		"date":     {`{"resourceType":"Patient","birthDate":%q}`, "birthdate"},
		"dateTime": {`{"resourceType":"Observation","effectiveDateTime":%q}`, "date"},
		"instant":  {`{"resourceType":"Observation","effectiveInstant":%q}`, "date"},
	}
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			core := filepath.Join(dir, corePackages[v.name])
			for _, typ := range []string{"date", "dateTime", "instant"} {
				raw := packageResource(t, core, "StructureDefinition", "http://hl7.org/fhir/StructureDefinition/"+typ)
				rx := regexp.MustCompile("^(?:" + primitiveRegex(t, raw, typ) + ")$")
				for _, f := range dateForms {
					valid := f.valid[typ]
					if got := rx.MatchString(f.text); got != valid && !regexDiverges[v.name][typ+" "+f.text] {
						t.Errorf("%s %q: the %s regex says valid=%v, the ADR-008 table %v", typ, f.text, v.name, got, valid)
					}
					el := elements[typ]
					r := extract(t, e, fmt.Sprintf(el.resource, f.text))
					var want, got []string
					if !valid && !(typ == "dateTime" && f.noZone) {
						want = append(want, wantInvalidForm)
					}
					if f.noZone {
						want = append(want, wantNoZone)
					}
					for _, w := range r.Warnings {
						if w.Param == el.param {
							got = append(got, w.Reason)
						}
					}
					sort.Strings(want)
					sort.Strings(got)
					if !slices.Equal(got, want) {
						t.Errorf("%s %q: valid=%v, warnings %q, want %q", typ, f.text, valid, got, want)
					}
					if len(r.Index.Dates[el.param]) != 1 {
						t.Errorf("%s %q: %d ranges, want 1 (an invalid form is indexed with its precision)", typ, f.text, len(r.Index.Dates[el.param]))
					}
				}
			}
		})
	}
}

// primitiveRegex: la regex de <tipo>.value en la StructureDefinition
// (extensión structuredefinition-regex).
func primitiveRegex(t *testing.T, raw []byte, typ string) string {
	t.Helper()
	var sd struct {
		Snapshot struct {
			Element []struct {
				Path string
				Type []struct {
					Extension []struct{ URL, ValueString string }
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &sd); err != nil {
		t.Fatal(err)
	}
	for _, e := range sd.Snapshot.Element {
		if e.Path != typ+".value" {
			continue
		}
		for _, ty := range e.Type {
			for _, x := range ty.Extension {
				if x.URL == "http://hl7.org/fhir/StructureDefinition/regex" {
					return x.ValueString
				}
			}
		}
	}
	t.Fatalf("%s: no regex", typ)
	return ""
}
