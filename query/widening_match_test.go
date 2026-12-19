package query_test

import (
	"errors"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// TestNoSilentWideningMatch (plan 010, criterio 7, parte de Match): una
// extracción incompleta nunca da true ni false; una ausencia conocida sí.
//
// R4 §3.1.1.4.18 y R5 §3.2.1.5.5.9: :missing=true casa con un elemento que solo
// trae extensiones. La clase de la advertencia (D2 y D8) decide: incomplete es
// ErrIndeterminate para todo filtro del parámetro, no-value una ausencia
// conocida, note no cambia nada.
func TestNoSilentWideningMatch(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		with := []query.MatchOption{query.WithTerminology(&fakeTerminology{})}
		// Resultados hechos a mano: un Result es un valor plano, y una advertencia incomplete de un token no se
		// puede provocar con un recurso válido.
		result := func(kind searchindex.WarningKind, tokens ...searchindex.Token) searchindex.Result {
			r := searchindex.Result{Index: searchindex.Index{Tokens: map[string][]searchindex.Token{}}}
			if len(tokens) > 0 {
				r.Index.Tokens["language"] = tokens
			}
			if kind != "" {
				r.Warnings = []searchindex.Warning{{Param: "language", Reason: "r", Kind: kind}}
			}
			return r
		}
		en := searchindex.Token{System: langSystem, Code: "en", Kind: "code"}
		filters := [][]string{
			{"language:missing", "true"}, {"language:missing", "false"}, {"language", langSystem + "|en"}, {"language", langSystem + "|fr"},
			{"language:not", langSystem + "|en"}, {"language:not", langSystem + "|fr"}, {"language:in", langSetURL}, {"language:not-in", langSetURL},
			{"language:below", langSystem + "|en"}, {"language:text", "en"}, {"language:of-type", "a|b|c"},
		}
		for _, kv := range filters {
			for _, tokens := range [][]searchindex.Token{nil, {en}} {
				// incomplete, con o sin entradas: nunca true ni false.
				got, err := e.matchWith(t, result(searchindex.WarningIncomplete, tokens...), "Patient", nil, with, kv...)
				if !errors.Is(err, query.ErrIndeterminate) || got {
					t.Errorf("incomplete %v with %d entries: %v, %v; want ErrIndeterminate", kv, len(tokens), got, err)
				}
				// note y no-value no cambian el resultado de lo que no tiene advertencia.
				plain, perr := e.matchWith(t, result("", tokens...), "Patient", nil, with, kv...)
				for _, kind := range []searchindex.WarningKind{searchindex.WarningNote, searchindex.WarningNoValue} {
					got, err := e.matchWith(t, result(kind, tokens...), "Patient", nil, with, kv...)
					if (err != nil) != (perr != nil) || got != plain {
						t.Errorf("%s %v with %d entries: %v, %v; without a warning %v, %v", kind, kv, len(tokens), got, err, plain, perr)
					}
				}
			}
		}
		// Un filtro falso con certeza gana a uno indeterminado: el AND ya es falso.
		got, err := e.matchWith(t, result(searchindex.WarningIncomplete, en), "Patient", nil, with, "language", langSystem+"|en", "_id", "x")
		if err != nil || got {
			t.Errorf("a definite false and an indeterminate filter: %v, %v", got, err)
		}
		// Y uno indeterminado con otro verdadero sigue siendo indeterminado.
		r := result(searchindex.WarningIncomplete, en)
		r.Index.Tokens["_id"] = []searchindex.Token{{Code: "x"}}
		if got, err := e.matchWith(t, r, "Patient", nil, with, "language", langSystem+"|en", "_id", "x"); !errors.Is(err, query.ErrIndeterminate) || got {
			t.Errorf("a true and an indeterminate filter: %v, %v", got, err)
		}
		// Un parámetro sin la advertencia no se ve afectado por la de otro.
		r = result(searchindex.WarningIncomplete, en)
		r.Index.Tokens["_id"] = []searchindex.Token{{Code: "x"}}
		if got, err := e.matchWith(t, r, "Patient", nil, with, "_id", "x"); err != nil || !got {
			t.Errorf("a warning of another parameter: %v, %v", got, err)
		}

		// R4 §3.1.1.4.18 y R5 §3.2.1.5.5.9: un _birthDate con solo una extensión es una ausencia conocida.
		ext := patient(`"_birthDate":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]}`)
		e.want(t, "birthdate:missing=true with only an extension", true, "Patient", ext, "birthdate:missing", "true")
		e.want(t, "birthdate:missing=false with only an extension", false, "Patient", ext, "birthdate:missing", "false")
		// Una fecha que no se pudo leer se perdió: no es ausencia.
		bad := patient(`"birthDate":"2020-13-45"`)
		for _, kv := range [][]string{{"birthdate:missing", "true"}, {"birthdate:missing", "false"}, {"birthdate", "2020-01-01"}} {
			if got, err := e.match(t, "Patient", bad, kv...); !errors.Is(err, query.ErrIndeterminate) || got {
				t.Errorf("unreadable birthDate %v: %v, %v; want ErrIndeterminate", kv, got, err)
			}
		}
		// La envolvente de un Timing sin un event ilegible: ni un positivo es seguro (D8).
		timing := obsDate("effectiveTiming", `{"event":["2020-01-15","bad"]}`)
		if got, err := e.match(t, "Observation", timing, "date", "2020-01-15"); !errors.Is(err, query.ErrIndeterminate) || got {
			t.Errorf("Timing with an unreadable event: %v, %v; want ErrIndeterminate", got, err)
		}
		// Una cantidad con un comparator que no se sabe leer (ad, R5): indeterminado, no ignorado.
		ad := obsQty(`{"value":5,"comparator":"ad","unit":"mg","system":"` + ucumURL + `","code":"mg"}`)
		if got, err := e.match(t, "Observation", ad, "value-quantity", "5"); !errors.Is(err, query.ErrIndeterminate) || got {
			t.Errorf("quantity with comparator ad: %v, %v; want ErrIndeterminate", got, err)
		}

		// Una Query con errores de Parse no se evalúa.
		q, perr := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: "bogus"}})
		if perr == nil {
			t.Fatal("Parse accepted bogus")
		}
		if got, err := query.Match(searchindex.Result{}, q); !errors.Is(err, query.ErrInvalidQuery) || got {
			t.Errorf("Query with errors: %v, %v", got, err)
		}
		// Un OR con un valor que casa no depende del fallo de otro; sin ninguno que case, el error sale.
		if got, err := e.matchWith(t, result("", en), "Patient", nil, with, "language", langSystem+"|en"); err != nil || !got {
			t.Errorf("plain token: %v, %v", got, err)
		}
	})
}
