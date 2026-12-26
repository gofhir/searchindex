package query_test

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Los casos de `_sort` (plan 011b, D3 y D4; ADR-013). R4 y R4B §3.1.1.5.1, R5
// §3.2.1.7.1: «a comma-separated list of sort rules in priority order … Each
// item … is a search parameter, optionally with a '-' prefix. The prefix
// indicates decreasing order». Cada esperado está escrito a mano desde ese
// texto: «the sort is based on the item in the set of multiple parameters that
// comes earliest in the specified sort order» (R4), «sorting SHOULD be
// performed on a case-insensitive basis. Accents may either be ignored…» y «the
// search parameter MAY include the text modifier» (R5, token y reference).

// sorted extrae cada recurso, arma la consulta y devuelve los ids en el orden
// de CompareSorted. resources son JSON con "id".
func (e *env) sortedIDs(t testing.TB, rt string, resources []string, kv ...string) []string {
	t.Helper()
	q := e.parseQ(t, rt, nil, kv...)
	var items []query.Sorted
	for _, js := range resources {
		id := idOf(js)
		items = append(items, q.Sorted(rt, id, e.extract(t, rt, js)))
	}
	slices.SortFunc(items, query.CompareSorted)
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func idOf(js string) string {
	const mark = `"id":"`
	i := strings.Index(js, mark)
	rest := js[i+len(mark):]
	return rest[:strings.Index(rest, `"`)]
}

func wantOrder(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: order %v, want %v", name, got, want)
	}
}

// R4 §3.1.1.5.1: «GET [base]/Observation?_sort=status,-date,category».
func TestSpecSortParse(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "_count", "5", "_sort", "status,-date,category")
		if err != nil {
			t.Fatal(err)
		}
		type k struct {
			code string
			desc bool
		}
		var got []k
		for _, s := range q.Sort {
			got = append(got, k{s.Code, s.Desc})
			if s.Pos != 1 || s.Param.Code != s.Code || s.Delegated || s.Text {
				t.Errorf("%+v", s)
			}
		}
		if !reflect.DeepEqual(got, []k{{"status", false}, {"date", true}, {"category", false}}) {
			t.Errorf("Sort %v: priority order, '-' for decreasing", got)
		}
		if len(q.Filters) != 0 || len(q.Unknown) != 0 || len(q.Control) != 1 {
			t.Errorf("only _count is a control parameter: %+v", q)
		}
	})
}

// «To sort by relevance, use _score»: es una clave delegada que conserva su
// posición (plan 011b, D3); sin parámetro, sin columnas.
func TestSpecSortScoreKeepsItsPosition(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q, err := parse(t, defs, "Observation", "_sort", "date,-_score,status")
		if err != nil || len(q.Sort) != 3 {
			t.Fatalf("%v %+v", err, q.Sort)
		}
		if q.Sort[1].Code != "_score" || !q.Sort[1].Delegated || !q.Sort[1].Desc || q.Sort[0].Delegated || q.Sort[2].Delegated {
			t.Errorf("%+v", q.Sort)
		}
		res := e.extract(t, "Observation", `{"resourceType":"Observation","id":"a","status":"final"}`)
		keys := q.SortKeys(res)
		if len(keys) != 3 || !keys[1].Delegated || len(keys[1].Columns) != 0 || keys[0].Delegated || len(keys[0].Columns) == 0 {
			t.Errorf("keys %+v", keys)
		}
		// La clave delegada no desempata: la puntuación es del servidor. Mismo
		// date (ausente), y el status decide.
		a := q.Sorted("Observation", "a", e.extract(t, "Observation", `{"resourceType":"Observation","id":"a","status":"preliminary"}`))
		b := q.Sorted("Observation", "b", e.extract(t, "Observation", `{"resourceType":"Observation","id":"b","status":"final"}`))
		if query.CompareSorted(a, b) <= 0 {
			t.Error("_score must not decide; status 'preliminary' sorts after 'final'")
		}
	})
}

func TestSpecSortInvalid(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			name string
			kv   []string
			rt   string
			want error
		}{
			// R4 §3.1.1.5.1 da una sola lista separada por comas: repetirlo es un error (plan 011b, D3).
			{"empty value", []string{"_sort", ""}, "Patient", query.ErrInvalidValue},
			{"empty key", []string{"_sort", "family,,given"}, "Patient", query.ErrInvalidValue},
			{"only a minus", []string{"_sort", "-"}, "Patient", query.ErrInvalidValue},
			{"a modifier on _sort", []string{"_sort:desc", "family"}, "Patient", query.ErrInvalidModifier},
			{"a modifier on _score", []string{"_sort", "_score:text"}, "Patient", query.ErrInvalidModifier},
			{"a modifier that is not text", []string{"_sort", "family:exact"}, "Patient", query.ErrInvalidModifier},
			{"missing on a key", []string{"_sort", "family:missing"}, "Patient", query.ErrInvalidModifier},
			// composite y special que no es near no se ordenan.
			{"composite", []string{"_sort", "code-value-quantity"}, "Observation", query.ErrUnsupportedParameter},
			{"special", []string{"_sort", "_query"}, "Patient", query.ErrUnsupportedParameter},
			// _sort=near necesita el punto de referencia (R5 Location §8.7.6.1.1).
			{"near without near", []string{"_sort", "near"}, "Location", query.ErrInvalidValue},
			{"near with another parameter", []string{"_sort", "-near", "name", "x"}, "Location", query.ErrInvalidValue},
		} {
			q, err := parse(t, defs, c.rt, c.kv...)
			if !errors.Is(err, c.want) || len(q.Errors) != 1 || len(q.Sort) != 0 {
				t.Errorf("%s: %v (%d errors, %d keys), want %v and nothing in Sort", c.name, err, len(q.Errors), len(q.Sort), c.want)
			}
			if _, err := query.Match(searchindex.Result{}, q); !errors.Is(err, query.ErrInvalidQuery) {
				t.Errorf("%s: a Query with errors must not be matchable: %v", c.name, err)
			}
		}
	})
}

// R4 y R4B §3.1.1.9 y R5 §3.2.1.11: _sort «can repeat for inner sort orders»; §3.1.1.5.1 y §3.2.1.7.1:
// «a comma-separated list of sort rules in priority order». Las dos frases valen: `_sort=a&_sort=-b`
// es `_sort=a,-b`, y una clave repetida es una clave más.
func TestSpecSortRepeatedConcatenates(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		type k struct {
			code string
			desc bool
		}
		keys := func(q query.Query) (out []k) {
			for _, s := range q.Sort {
				out = append(out, k{s.Code, s.Desc})
			}
			return
		}
		rep, err := parse(t, defs, "Patient", "_sort", "family", "_sort", "-given,birthdate", "_sort", "family")
		if err != nil {
			t.Fatal(err)
		}
		one, err := parse(t, defs, "Patient", "_sort", "family,-given,birthdate,family")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(keys(rep), keys(one)) || len(rep.Sort) != 4 {
			t.Errorf("%v vs %v", keys(rep), keys(one))
		}
		if rep.Sort[0].Pos != 0 || rep.Sort[1].Pos != 1 || rep.Sort[3].Pos != 2 {
			t.Errorf("each key keeps the position of its parameter: %+v", rep.Sort)
		}
		// Un error en un _sort deja solo a ese parámetro en el error.
		q, err := parse(t, defs, "Patient", "_sort", "family", "_sort", "family:exact")
		if !errors.Is(err, query.ErrInvalidModifier) || len(q.Sort) != 1 || len(q.Errors) != 1 || q.Errors[0].Pos != 1 {
			t.Errorf("%v %+v", err, q.Sort)
		}
	})
}

// «optionally with a '-' prefix»: `near` va con y sin él, y el punto de `near`
// puede venir antes o después en la entrada.
func TestSpecSortNearNeedsNearInAnyOrder(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, kv := range [][]string{
			{"near", "10|20|5|km", "_sort", "near"},
			{"_sort", "-near", "near", "10|20|5|km"},
			{"_sort", "name,near", "near", "10|20|5|km", "name", "x"},
		} {
			q, err := parse(t, defs, "Location", kv...)
			if err != nil || len(q.Sort) == 0 {
				t.Errorf("%v: %v %+v", kv, err, q.Sort)
			}
		}
	})
}

// Un parámetro desconocido va a Unknown, como en un filtro; las claves buenas se conservan.
func TestSpecSortUnknownKeys(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Patient", "_sort", "family,-nonexistent,given")
		if err != nil || len(q.Unknown) != 1 || len(q.Sort) != 2 || q.Sort[0].Code != "family" || q.Sort[1].Code != "given" {
			t.Fatalf("%v %+v %+v", err, q.Unknown, q.Sort)
		}
		u := q.Unknown[0]
		if u.Pos != 0 || u.Key != "_sort" || u.Code != "nonexistent" || u.Value != "-nonexistent" {
			t.Errorf("%+v", u)
		}
		// Solo desconocidas: Sort vacío y la clave en Unknown.
		q, err = parse(t, defs, "Patient", "_sort", "nonexistent")
		if err != nil || len(q.Sort) != 0 || len(q.Unknown) != 1 {
			t.Errorf("%v %+v %+v", err, q.Unknown, q.Sort)
		}
		// Un error de otra clave deja el parámetro entero en el error.
		q, err = parse(t, defs, "Observation", "_sort", "nonexistent,code-value-quantity")
		if !errors.Is(err, query.ErrUnsupportedParameter) || len(q.Unknown) != 0 || len(q.Sort) != 0 {
			t.Errorf("%v %+v %+v", err, q.Unknown, q.Sort)
		}
	})
}

// R5 §3.2.1.7.1: «When sorting on search parameters of reference and token
// types, the search parameter MAY include the text modifier». R4 y R4B no lo dicen.
func TestSpecSortTextModifier(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			rt, key string
			ok      bool // en R5
		}{
			{"Observation", "code:text", true}, {"Observation", "-code:text", true},
			{"Observation", "subject:text", true}, {"Observation", "status:text", true},
			{"Patient", "family:text", false}, {"Observation", "date:text", false},
			{"Observation", "value-quantity:text", false}, {"ValueSet", "url:text", false},
		} {
			q, err := parse(t, defs, c.rt, "_sort", c.key)
			switch {
			case v.family == "R5" && c.ok:
				if err != nil || len(q.Sort) != 1 || !q.Sort[0].Text || q.Sort[0].Desc != strings.HasPrefix(c.key, "-") {
					t.Errorf("%s %s: %v %+v", v.name, c.key, err, q.Sort)
				}
			default:
				if !errors.Is(err, query.ErrInvalidModifier) {
					t.Errorf("%s %s: %v, want ErrInvalidModifier", v.name, c.key, err)
				}
			}
		}
	})
}

// «sorting SHOULD be performed on a case-insensitive basis. Accents may either be ignored…»:
// la normalización de string (sin mayúsculas ni acentos); a igual clave, el id.
func TestSpecSortString(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		pt := func(id, body string) string {
			return fmt.Sprintf(`{"resourceType":"Patient","id":%q%s}`, id, body)
		}
		rs := []string{
			pt("p1", `,"name":[{"family":"Zed"}]`),
			pt("p2", `,"name":[{"family":"Álvarez"}]`),
			pt("p3", `,"name":[{"family":"bravo"}]`),
			pt("p4", ``),
			pt("p5", `,"name":[{"family":"alvarez"}]`),
		}
		// Ascendente: alvarez (p2, p5 empatan: el id), bravo, zed; la ausencia al final.
		wantOrder(t, "family", e.sortedIDs(t, "Patient", rs, "_sort", "family"), "p2", "p5", "p3", "p1", "p4")
		// Descendente: el empate sigue por id ascendente y la ausencia sigue al final.
		wantOrder(t, "-family", e.sortedIDs(t, "Patient", rs, "_sort", "-family"), "p1", "p3", "p2", "p5", "p4")
	})
}

// R4 §3.1.1.5.1: con varios valores, «the item … that comes earliest in the
// specified sort order»: el mínimo en ascendente y el máximo en descendente.
func TestSpecSortMultipleValues(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		pt := func(id string, given ...string) string {
			return fmt.Sprintf(`{"resourceType":"Patient","id":%q,"name":[{"given":[%s]}]}`, id, `"`+strings.Join(given, `","`)+`"`)
		}
		rs := []string{pt("p1", "Ann", "Zoe"), pt("p2", "Bob"), pt("p3", "Cat")}
		wantOrder(t, "given", e.sortedIDs(t, "Patient", rs, "_sort", "given"), "p1", "p2", "p3")
		wantOrder(t, "-given", e.sortedIDs(t, "Patient", rs, "_sort", "-given"), "p1", "p3", "p2")
	})
}

// Varias claves en orden de prioridad: la primera decide y la segunda desempata.
func TestSpecSortPriority(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		pt := func(id, gender, born string) string {
			return fmt.Sprintf(`{"resourceType":"Patient","id":%q,"gender":%q,"birthDate":%q}`, id, gender, born)
		}
		rs := []string{pt("p1", "male", "1990-01-01"), pt("p2", "female", "1980-05-05"), pt("p3", "male", "2000-02-02"), pt("p4", "female", "1970-03-03")}
		// R4 §3.1.1.5.1: _sort=status,-date,category.
		wantOrder(t, "gender,-birthdate", e.sortedIDs(t, "Patient", rs, "_sort", "gender,-birthdate"), "p2", "p4", "p3", "p1")
		wantOrder(t, "-gender,birthdate", e.sortedIDs(t, "Patient", rs, "_sort", "-gender,birthdate"), "p1", "p3", "p4", "p2")
		// Con `_score` en medio (delegada) el orden del resto no cambia.
		wantOrder(t, "gender,_score,-birthdate", e.sortedIDs(t, "Patient", rs, "_sort", "gender,_score,-birthdate"), "p2", "p4", "p3", "p1")
	})
}

// Un Period: ascendente por su Start y descendente por su End; un extremo abierto es
// −∞ o +∞ y no ausente (plan 011b, D4; R5 §3.2.1.7.1: «most reference
// implementations search by the start of the period»). Sin valor, al final.
func TestSpecSortDatePeriods(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		field := "period" // R5 lo renombró actualPeriod
		if v.family == "R5" {
			field = "actualPeriod"
		}
		enc := func(id, period string) string {
			return fmt.Sprintf(`{"resourceType":"Encounter","id":%q,"status":"completed"%s}`, id, strings.ReplaceAll(period, "PERIOD", field))
		}
		rs := []string{
			enc("e1", `,"PERIOD":{"start":"2024-01-01","end":"2024-12-31"}`),
			enc("e2", `,"PERIOD":{"start":"2024-06-01"}`),
			enc("e3", `,"PERIOD":{"end":"2023-12-31"}`),
			enc("e4", ``),
		}
		// Start ascendente: −∞ (e3), 2024-01-01, 2024-06-01; e4 al final.
		wantOrder(t, "date", e.sortedIDs(t, "Encounter", rs, "_sort", "date"), "e3", "e1", "e2", "e4")
		// End descendente: +∞ (e2), 2025-01-01 (el fin exclusivo de e1), 2024-01-01 (e3); e4 al final.
		wantOrder(t, "-date", e.sortedIDs(t, "Encounter", rs, "_sort", "-date"), "e2", "e1", "e3", "e4")
	})
}

// Fechas de distinta precisión: `2024` es [2024-01-01, 2025-01-01) y `2024-06` es
// [2024-06-01, 2024-07-01): el primero gana en las dos direcciones (Start y End menor/mayor),
// de modo que invertir la dirección no invierte el orden (plan 011b, §4, hallazgo 7).
func TestSpecSortDatePrecisions(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		pt := func(id, born string) string {
			return fmt.Sprintf(`{"resourceType":"Patient","id":%q,"birthDate":%q}`, id, born)
		}
		rs := []string{pt("b", "2024-06"), pt("a", "2024"), pt("c", "2024-06-15")}
		wantOrder(t, "birthdate", e.sortedIDs(t, "Patient", rs, "_sort", "birthdate"), "a", "b", "c")
		// End: 2025-01-01 (a), 2024-06-16 (c), 2024-07-01 (b).
		wantOrder(t, "-birthdate", e.sortedIDs(t, "Patient", rs, "_sort", "-birthdate"), "a", "b", "c")
	})
}

// Token: (system, code); un código sin sistema va antes que el mismo con sistema (cadena vacía).
func TestSpecSortToken(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		ob := func(id, system, code string) string {
			return fmt.Sprintf(`{"resourceType":"Observation","id":%q,"status":"final","code":{"coding":[{"system":%q,"code":%q}]}}`, id, system, code)
		}
		rs := []string{ob("o1", "http://b", "1"), ob("o2", "http://a", "2"), ob("o3", "http://a", "10"), ob("o4", "", "9")}
		// Texto binario: «10» antes que «2»; el sistema vacío antes que cualquier otro.
		wantOrder(t, "code", e.sortedIDs(t, "Observation", rs, "_sort", "code"), "o4", "o3", "o2", "o1")
		wantOrder(t, "-code", e.sortedIDs(t, "Observation", rs, "_sort", "-code"), "o1", "o2", "o3", "o4")
	})
}

// R5 §3.2.1.7.1: `_sort=code:text` ordena por el texto o el display; sin ninguno, ausente.
func TestSpecSortTokenText(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if v.family != "R5" {
			t.Skip(":text on _sort is R5 only")
		}
		e := envFor(t, v, defs)
		ob := func(id, code string) string {
			return fmt.Sprintf(`{"resourceType":"Observation","id":%q,"status":"final","code":%s}`, id, code)
		}
		rs := []string{
			ob("o1", `{"coding":[{"system":"http://x","code":"1","display":"Zinc"}]}`),
			ob("o2", `{"coding":[{"system":"http://x","code":"2","display":"árbol"}]}`),
			ob("o3", `{"coding":[{"system":"http://x","code":"3"}],"text":"Mercury"}`),
			ob("o4", `{"coding":[{"system":"http://x","code":"0"}]}`),
		}
		wantOrder(t, "code:text", e.sortedIDs(t, "Observation", rs, "_sort", "code:text"), "o2", "o3", "o1", "o4")
		wantOrder(t, "-code:text", e.sortedIDs(t, "Observation", rs, "_sort", "-code:text"), "o1", "o3", "o2", "o4")
	})
}

// Reference: `Tipo/id`; con :text (R5), el display.
func TestSpecSortReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		ob := func(id, subject string) string {
			return fmt.Sprintf(`{"resourceType":"Observation","id":%q,"status":"final","code":{"text":"x"}%s}`, id, subject)
		}
		rs := []string{
			ob("o1", `,"subject":{"reference":"Patient/b","display":"Beta"}`),
			ob("o2", `,"subject":{"reference":"Patient/a","display":"Zeta"}`),
			ob("o3", `,"subject":{"display":"Alfa"}`),
			ob("o4", ``),
		}
		// Sin :text, una referencia con solo display no tiene referencia: ausente.
		wantOrder(t, "subject", e.sortedIDs(t, "Observation", rs, "_sort", "subject"), "o2", "o1", "o3", "o4")
		wantOrder(t, "-subject", e.sortedIDs(t, "Observation", rs, "_sort", "-subject"), "o1", "o2", "o3", "o4")
		if v.family == "R5" {
			wantOrder(t, "subject:text", e.sortedIDs(t, "Observation", rs, "_sort", "subject:text"), "o3", "o1", "o2", "o4")
		}
	})
}

// number: el valor decimal; uri: el texto.
func TestSpecSortNumberAndURI(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		ra := func(id, p string) string {
			return fmt.Sprintf(`{"resourceType":"RiskAssessment","id":%q,"status":"final","subject":{"reference":"Patient/p"},"prediction":[{"probabilityDecimal":%s}]}`, id, p)
		}
		rs := []string{ra("r1", "0.2"), ra("r2", "0.05"), ra("r3", "0.20"), ra("r4", "1")}
		wantOrder(t, "probability", e.sortedIDs(t, "RiskAssessment", rs, "_sort", "probability"), "r2", "r1", "r3", "r4")
		wantOrder(t, "-probability", e.sortedIDs(t, "RiskAssessment", rs, "_sort", "-probability"), "r4", "r1", "r3", "r2")
		vs := func(id, url string) string {
			return fmt.Sprintf(`{"resourceType":"ValueSet","id":%q,"status":"active","url":%q}`, id, url)
		}
		us := []string{vs("v1", "http://x/b"), vs("v2", "http://x/B"), vs("v3", "http://x/a"), `{"resourceType":"ValueSet","id":"v4","status":"active"}`}
		// uri no se normaliza: binario, y las mayúsculas van antes (B < a < b).
		wantOrder(t, "url", e.sortedIDs(t, "ValueSet", us, "_sort", "url"), "v2", "v3", "v1", "v4")
	})
}

// quantity: (unidad canónica o código, valor). 5 mg y 10 mg son 0.005 g y 0.01 g: la forma
// canónica UCUM las pone antes de 1 g (R4 §3.1.1.4.11, «the search processor may choose to
// perform a search based on canonical units»).
func TestSpecSortQuantity(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		oq := func(id, q string) string {
			return fmt.Sprintf(`{"resourceType":"Observation","id":%q,"status":"final","code":{"text":"x"}%s}`, id, q)
		}
		ucum := "http://unitsofmeasure.org"
		qty := func(v, c string) string {
			return fmt.Sprintf(`,"valueQuantity":{"value":%s,"system":%q,"code":%q}`, v, ucum, c)
		}
		rs := []string{oq("q1", qty("1", "g")), oq("q2", qty("5", "mg")), oq("q3", qty("10", "mg")), oq("q4", "")}
		wantOrder(t, "canonical", e.sortedIDs(t, "Observation", rs, "_sort", "value-quantity"), "q2", "q3", "q1", "q4")
		wantOrder(t, "-canonical", e.sortedIDs(t, "Observation", rs, "_sort", "-value-quantity"), "q1", "q3", "q2", "q4")
	})
}

// Un Range: ascendente por su mínimo y descendente por su máximo: con [1,100] y 2, el
// Range gana en las dos direcciones (plan 011b, §4, hallazgo 7). Un comparador se ordena por
// su valor.
func TestSpecSortQuantityRangeAndComparator(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		ucum := "http://unitsofmeasure.org"
		oq := func(id, q string) string {
			return fmt.Sprintf(`{"resourceType":"Observation","id":%q,"status":"final","code":{"text":"x"},%s}`, id, q)
		}
		// Un SampledData es el Range [min, max] de data × factor + origin (plan 003, D3): aquí [1, 100] mV.
		rng := oq("r", fmt.Sprintf(`"valueSampledData":{"origin":{"value":0,"system":%q,"code":"mV"},"period":1,"dimensions":1,"data":"1 100 50"}`, ucum))
		two := oq("t", fmt.Sprintf(`"valueQuantity":{"value":2,"system":%q,"code":"mV"}`, ucum))
		wantOrder(t, "range first asc", e.sortedIDs(t, "Observation", []string{two, rng}, "_sort", "value-quantity"), "r", "t")
		wantOrder(t, "range first desc", e.sortedIDs(t, "Observation", []string{two, rng}, "_sort", "-value-quantity"), "r", "t")
		// «<5» se ordena por su valor, 5.
		lt := oq("l", fmt.Sprintf(`"valueQuantity":{"comparator":"<","value":5,"system":%q,"code":"mV"}`, ucum))
		four := oq("f", fmt.Sprintf(`"valueQuantity":{"value":4,"system":%q,"code":"mV"}`, ucum))
		six := oq("s", fmt.Sprintf(`"valueQuantity":{"value":6,"system":%q,"code":"mV"}`, ucum))
		wantOrder(t, "comparator", e.sortedIDs(t, "Observation", []string{six, lt, four}, "_sort", "value-quantity"), "f", "l", "s")
	})
}

// `near`: la clave es la distancia mínima a los puntos de la consulta (R5 Location §8.7.6.1.1),
// en las dos direcciones. En el ecuador la distancia crece con la diferencia de longitud
// (el esperado no sale de haversine); sin posición, al final. Una posición fuera de rango no cuenta.
func TestSpecSortNear(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		loc := func(id, pos string) string {
			return fmt.Sprintf(`{"resourceType":"Location","id":%q%s}`, id, pos)
		}
		at := func(lon string) string { return fmt.Sprintf(`,"position":{"latitude":0,"longitude":%s}`, lon) }
		rs := []string{loc("l1", at("1")), loc("l2", at("0.5")), loc("l3", at("-2")), loc("l4", ""), loc("l5", at("200"))}
		wantOrder(t, "near", e.sortedIDs(t, "Location", rs, "_sort", "near", "near", "0|0|500|km"), "l2", "l1", "l3", "l4", "l5")
		wantOrder(t, "-near", e.sortedIDs(t, "Location", rs, "_sort", "-near", "near", "0|0|500|km"), "l3", "l1", "l2", "l4", "l5")
		// Con dos puntos, la distancia al más cercano: l3 (-2) está a 0 de B.
		wantOrder(t, "two points", e.sortedIDs(t, "Location", rs, "_sort", "near", "near", "0|0|500|km,0|-2|500|km"), "l3", "l2", "l1", "l4", "l5")
		// Una posición fuera de rango da un Note.
		var notes []query.Note
		q := e.parseQ(t, "Location", nil, "_sort", "near", "near", "0|0|500|km")
		q.SortKeys(e.extract(t, "Location", rs[4]), query.WithNotes(func(n query.Note) { notes = append(notes, n) }))
		if len(notes) != 1 || notes[0].Kind != query.NoteCoordinatesOutOfRange {
			t.Errorf("notes %+v", notes)
		}
	})
}

// El orden es total: a igual clave, el tipo y el id, también en descendente (la paginación estable).
func TestSpecSortTotalOrder(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Patient", nil, "_sort", "-family")
		res := e.extract(t, "Patient", `{"resourceType":"Patient","name":[{"family":"X"}]}`)
		a, b := q.Sorted("Patient", "a", res), q.Sorted("Patient", "b", res)
		if query.CompareSorted(a, b) >= 0 || query.CompareSorted(b, a) <= 0 || query.CompareSorted(a, a) != 0 {
			t.Error("equal keys order by id ascending, in both directions")
		}
		x, y := q.Sorted("Account", "z", res), q.Sorted("Patient", "a", res)
		if query.CompareSorted(x, y) >= 0 {
			t.Error("the type decides before the id")
		}
		// Sin _sort, solo la identidad.
		none := e.parseQ(t, "Patient", nil)
		if query.CompareSorted(none.Sorted("Patient", "a", res), none.Sorted("Patient", "b", res)) >= 0 {
			t.Error("without _sort the order is the identity")
		}
	})
}

// La clave publicada: columnas tipadas con la ausencia como columna booleana previa, siempre de
// la misma forma para el mismo parámetro (plan 011b, D4), con ±∞ como valores propios.
func TestSpecSortKeyColumns(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		shape := func(cs []query.Column) []query.ColumnKind {
			var out []query.ColumnKind
			for _, c := range cs {
				out = append(out, c.Kind)
			}
			return out
		}
		q := e.parseQ(t, "Observation", nil, "_sort", "code,-date,value-quantity,status,subject,value-quantity")
		full := e.extract(t, "Observation", `{"resourceType":"Observation","status":"final","code":{"coding":[{"system":"http://x","code":"c"}]},`+
			`"effectivePeriod":{"start":"2024-01-01"},"subject":{"reference":"Patient/a"},"valueQuantity":{"value":3,"unit":"mg"}}`)
		empty := e.extract(t, "Observation", `{"resourceType":"Observation","status":"final","code":{"text":"x"}}`)
		kf, ke := q.SortKeys(full), q.SortKeys(empty)
		for i := range kf {
			if !reflect.DeepEqual(shape(kf[i].Columns), shape(ke[i].Columns)) {
				t.Errorf("key %d: the shape changes with a missing value: %v vs %v", i, shape(kf[i].Columns), shape(ke[i].Columns))
			}
			if kf[i].Columns[0].Kind != query.ColumnMissing || kf[i].Columns[0].Missing {
				t.Errorf("key %d: present value, first column is the missing flag, false: %+v", i, kf[i].Columns[0])
			}
		}
		if !ke[0].Columns[0].Missing || ke[1].Columns[0].Kind != query.ColumnMissing || !ke[1].Columns[0].Missing {
			t.Errorf("a missing value sets the flag: %+v %+v", ke[0], ke[1])
		}
		// code = (system, code); date = un instante; value-quantity = (unidad, valor): sin forma
		// canónica, el código o la unidad.
		wantShapes := [][]query.ColumnKind{
			{query.ColumnMissing, query.ColumnText, query.ColumnText},
			{query.ColumnMissing, query.ColumnInstant},
			{query.ColumnMissing, query.ColumnText, query.ColumnNumber},
		}
		for i, w := range wantShapes {
			if !reflect.DeepEqual(shape(kf[i].Columns), w) {
				t.Errorf("key %d shape %v, want %v", i, shape(kf[i].Columns), w)
			}
		}
		if !kf[1].Desc || kf[0].Desc {
			t.Error("the direction travels with each key")
		}
		if kf[0].Columns[1].Text != "http://x" || kf[0].Columns[2].Text != "c" {
			t.Errorf("token columns %+v", kf[0].Columns)
		}
		if got := kf[1].Columns[1]; got.Inf != 1 {
			t.Errorf("an open end is +∞ when descending, not a missing value: %+v", got)
		}
		if got := kf[2].Columns; got[1].Text != "mg" || !got[2].Number.Equal(decimal.NewFromInt(3)) {
			t.Errorf("quantity columns %+v", got)
		}
	})
}

// Un valor incomplete se ordena con lo que hay y da un Note (plan 011b, D4).
func TestSpecSortIncompleteGivesANote(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Patient", nil, "_sort", "family,-given")
		res := searchindex.Result{
			Index:    searchindex.Index{Strings: map[string][]searchindex.String{"family": {{Exact: "A", Normalized: "a"}}}},
			Warnings: []searchindex.Warning{{Param: "given", Kind: searchindex.WarningIncomplete}, {Param: "family", Kind: searchindex.WarningNote}},
		}
		var notes []query.Note
		keys := q.SortKeys(res, query.WithNotes(func(n query.Note) { notes = append(notes, n) }))
		if len(notes) != 1 || notes[0].Kind != query.NoteSortIncomplete || notes[0].Key != "-given" {
			t.Errorf("notes %+v", notes)
		}
		if keys[0].Columns[0].Missing || !keys[1].Columns[0].Missing {
			t.Errorf("it sorts with what there is: %+v", keys)
		}
	})
}

// Un Range con un extremo que falta: −∞ o +∞ con la unidad del otro extremo, no ausente (plan
// 011b, D4, hallazgo 8 de la ronda 3). Sin forma canónica, la unidad es el código o, sin él, la unidad.
func TestSpecSortQuantityOpenRange(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Observation", nil, "_sort", "value-quantity")
		qd := e.parseQ(t, "Observation", nil, "_sort", "-value-quantity")
		mg := func(n int64) *searchindex.Quantity {
			return &searchindex.Quantity{Value: decimal.NewFromInt(n), Code: "mg"}
		}
		res := func(qs ...searchindex.Quantity) searchindex.Result {
			return searchindex.Result{Index: searchindex.Index{Quantities: map[string][]searchindex.Quantity{"value-quantity": qs}}}
		}
		openLow := res(searchindex.Quantity{Range: true, High: mg(5)}) // (−∞, 5] mg
		openHigh := res(searchindex.Quantity{Range: true, Low: mg(5)}) // [5, +∞) mg
		point := res(searchindex.Quantity{Value: decimal.NewFromInt(1), Code: "mg"})
		unitOnly := res(searchindex.Quantity{Value: decimal.NewFromInt(1), Unit: "zz"})
		order := func(q query.Query, rs map[string]searchindex.Result) []string {
			var items []query.Sorted
			for id, r := range rs {
				items = append(items, q.Sorted("Observation", id, r))
			}
			slices.SortFunc(items, query.CompareSorted)
			var out []string
			for _, it := range items {
				out = append(out, it.ID)
			}
			return out
		}
		rs := map[string]searchindex.Result{"low": openLow, "high": openHigh, "point": point, "unit": unitOnly}
		// Ascendente: el mínimo; (−∞, 5] mg es −∞ mg, antes que 1 mg; [5, ∞) mg es 5 mg.
		wantOrder(t, "asc", order(q, rs), "low", "point", "high", "unit")
		// Descendente: el máximo; [5, ∞) mg es +∞ mg, después 5 mg de (−∞, 5], 1 mg; «zz» solo por su unidad.
		wantOrder(t, "desc", order(qd, rs), "unit", "high", "low", "point")
	})
}

// Puntos puestos a distancias conocidas del origen con la fórmula del punto de destino (R5 Location
// §8.7.6.1.1: la distancia al punto de `near`): el esperado es el orden de construcción, no una
// haversine. Rumbos al azar, incluidos los que cruzan el antimeridiano y los polos.
func TestSpecSortNearGeneratedDistances(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		rng := rand.New(rand.NewSource(11))
		for _, origin := range [][2]float64{{0, 0}, {45, 179.5}, {-89.9, 10}, {60, -120}} {
			type pt struct {
				id string
				d  float64
			}
			var pts []pt
			used := map[int]bool{}
			var resources []string
			for len(pts) < 200 {
				d := 1000 + rng.Float64()*19_000_000 // 1 km a 19 000 km
				if used[int(d/10)] {
					continue
				}
				used[int(d/10)] = true
				theta := rng.Float64() * 2 * math.Pi
				delta := d / testEarthRadius
				la0, lo0 := origin[0]*math.Pi/180, origin[1]*math.Pi/180
				la := math.Asin(math.Sin(la0)*math.Cos(delta) + math.Cos(la0)*math.Sin(delta)*math.Cos(theta))
				lo := lo0 + math.Atan2(math.Sin(theta)*math.Sin(delta)*math.Cos(la0), math.Cos(delta)-math.Sin(la0)*math.Sin(la))
				lon := math.Mod(lo*180/math.Pi+540, 360) - 180
				id := fmt.Sprintf("l%03d", len(pts))
				pts = append(pts, pt{id, d})
				resources = append(resources, fmt.Sprintf(`{"resourceType":"Location","id":%q,"position":{"latitude":%.12f,"longitude":%.12f}}`, id, la*180/math.Pi, lon))
			}
			want := make([]string, len(pts))
			sorted := slices.Clone(pts)
			slices.SortFunc(sorted, func(a, b pt) int { return int(a.d - b.d) })
			for i, p := range sorted {
				want[i] = p.id
			}
			point := fmt.Sprintf("%.12f|%.12f|20000|km", origin[0], origin[1])
			wantOrder(t, fmt.Sprint(origin), e.sortedIDs(t, "Location", resources, "_sort", "near", "near", point), want...)
			slices.Reverse(want)
			wantOrder(t, fmt.Sprint(origin, " desc"), e.sortedIDs(t, "Location", resources, "_sort", "-near", "near", point), want...)
		}
	})
}

// Un extremo abierto es −∞ o +∞ como valor propio de la columna, no una fecha cualquiera ni ausente
// (plan 011b, D4): un Period sin start, ascendente, es −∞; sin end, descendente, +∞.
func TestSpecSortDateOpenEndpointsAreInfinities(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		field := "period"
		if v.family == "R5" {
			field = "actualPeriod"
		}
		open := func(period string) searchindex.Result {
			return e.extract(t, "Encounter", fmt.Sprintf(`{"resourceType":"Encounter","status":"completed","%s":%s}`, field, period))
		}
		asc := e.parseQ(t, "Encounter", nil, "_sort", "date")
		desc := e.parseQ(t, "Encounter", nil, "_sort", "-date")
		noStart, noEnd := open(`{"end":"2023-12-31"}`), open(`{"start":"2024-06-01"}`)
		if c := asc.SortKeys(noStart)[0].Columns; c[0].Missing || c[1].Kind != query.ColumnInstant || c[1].Inf != -1 {
			t.Errorf("a Period without start, ascending: %+v", c)
		}
		if c := desc.SortKeys(noEnd)[0].Columns; c[0].Missing || c[1].Kind != query.ColumnInstant || c[1].Inf != 1 {
			t.Errorf("a Period without end, descending: %+v", c)
		}
		// El otro extremo, cerrado, es un instante: Start ascendente y End descendente.
		if c := asc.SortKeys(noEnd)[0].Columns; c[1].Inf != 0 || c[1].Time.IsZero() {
			t.Errorf("a Period without end, ascending, is its start: %+v", c)
		}
		if c := desc.SortKeys(noStart)[0].Columns; c[1].Inf != 0 || c[1].Time.IsZero() {
			t.Errorf("a Period without start, descending, is its end: %+v", c)
		}
	})
}

// El texto de orden de una referencia canonical sale de CanonicalParts,
// reconstruido de forma canónica `url[|versión][#fragmento]` (references.html,
// «Canonical Reference and Fragments»): un Result escrito antes del 011b
// (fragmento dentro de URL o de Version) y uno nuevo dan la misma clave, y un
// fragmento solo (`#q`) no queda ausente (hallazgo 4 de la ronda 1).
func TestSpecSortCanonicalTextIsTheSameInOldAndNewResults(t *testing.T) {
	const u = "http://example.org/Questionnaire/q"
	forms := []struct {
		name     string
		want     string
		old, new searchindex.Reference
	}{
		{"fragment only", "#q",
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: "#q"},
			searchindex.Reference{Kind: searchindex.KindCanonical, Fragment: "q"}},
		{"url and fragment", u + "#x",
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u + "#x"},
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Fragment: "x"}},
		{"url, version and fragment", u + "|v#x",
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Version: "v#x"},
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Version: "v", Fragment: "x"}},
		{"url and version", u + "|2",
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Version: "2"},
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u, Version: "2"}},
		{"url", u,
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u},
			searchindex.Reference{Kind: searchindex.KindCanonical, URL: u}},
	}
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "QuestionnaireResponse", nil, "_sort", "questionnaire")
		base := e.extract(t, "QuestionnaireResponse", `{"resourceType":"QuestionnaireResponse","id":"r","status":"completed"}`)
		with := func(r searchindex.Reference) searchindex.Result {
			res := base
			res.Index.References = map[string][]searchindex.Reference{"questionnaire": {r}}
			return res
		}
		for _, f := range forms {
			for label, r := range map[string]searchindex.Reference{"old": f.old, "new": f.new} {
				keys := q.SortKeys(with(r))
				if len(keys) != 1 || len(keys[0].Columns) != 2 || keys[0].Columns[0].Missing {
					t.Errorf("%s (%s): %+v is missing", f.name, label, keys)
					continue
				}
				if got := keys[0].Columns[1].Text; got != f.want {
					t.Errorf("%s (%s): text %q, want %q", f.name, label, got, f.want)
				}
			}
		}
	})
}
