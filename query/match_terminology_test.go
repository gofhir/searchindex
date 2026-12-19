package query_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

func lang(code string) string {
	return patient(`"communication":[{"language":{"coding":[{"system":"` + langSystem + `","code":"` + code + `"}]}}]`)
}

// R4 §3.1.1.4.10 y R5 §3.2.1.5.5: :in, :not-in, :above y :below son de la terminología (D9): con el fake
// casan o no; sin la interfaz dan ErrNoTerminology, nunca un true ni un false.
func TestSpecMatchTerminology(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		term := &fakeTerminology{}
		with := []query.MatchOption{query.WithTerminology(term)}
		const other = "http://example.org/fhir/ValueSet/other"
		cases := []struct {
			name, res, key, value string
			ok                    bool
		}{
			{"in", lang("en-GB"), "language:in", langSetURL, true}, {"in, not a member", lang("de"), "language:in", langSetURL, false},
			{"in, other set", lang("en-GB"), "language:in", other, false},
			{"not-in, a member", lang("en-GB"), "language:not-in", langSetURL, false}, {"not-in, not a member", lang("de"), "language:not-in", langSetURL, true},
			{"not-in without a value", patient(`"active":true`), "language:not-in", langSetURL, true},
			{"below the child", lang("en-GB"), "language:below", langSystem + "|en", true}, {"below itself", lang("en"), "language:below", langSystem + "|en", true},
			{"below, not a child", lang("fr"), "language:below", langSystem + "|en", false}, {"below, the parent is not below", lang("en"), "language:below", langSystem + "|en-GB", false},
			{"above the parent", lang("en"), "language:above", langSystem + "|en-GB", true}, {"above itself", lang("en-GB"), "language:above", langSystem + "|en-GB", true},
			{"above, not a parent", lang("fr"), "language:above", langSystem + "|en-GB", false},
			{"below other system", lang("en-GB"), "language:below", "http://example.org/other|en", false},
		}
		for _, k := range cases {
			res := e.extract(t, "Patient", k.res)
			got, err := e.matchWith(t, res, "Patient", nil, with, k.key, k.value)
			if err != nil || got != k.ok {
				t.Errorf("%s: %s=%s = %v, %v; want %v", k.name, k.key, k.value, got, err, k.ok)
			}
			// Sin la interfaz: ErrNoTerminology, también donde con ella hubiera sido false.
			if got, err := e.matchWith(t, res, "Patient", nil, nil, k.key, k.value); !errors.Is(err, query.ErrNoTerminology) || got {
				t.Errorf("%s without Terminology: %v, %v; want ErrNoTerminology", k.name, got, err)
			}
		}
		// Un fallo de la terminología es el error de Match, no un false.
		boom := errors.New("terminology down")
		res := e.extract(t, "Patient", lang("en-GB"))
		for _, key := range []string{"language:in", "language:not-in", "language:below", "language:above"} {
			value := langSetURL
			if key == "language:below" || key == "language:above" {
				value = langSystem + "|fr"
			}
			got, err := e.matchWith(t, res, "Patient", nil, []query.MatchOption{query.WithTerminology(&fakeTerminology{err: boom})}, key, value)
			if !errors.Is(err, boom) || got {
				t.Errorf("%s with a failing terminology: %v, %v", key, got, err)
			}
		}
		// Si otro valor del OR casa, el fallo no importa; si ninguno casa, sí.
		got, err := e.matchWith(t, e.extract(t, "Patient", lang("en")), "Patient", nil, with, "language:below", langSystem+"|en,"+langSystem+"|fr")
		if err != nil || !got {
			t.Errorf("or with a match: %v, %v", got, err)
		}
		// Un ValueSet que falla en un OR: si otro valor casa, el resultado es true; si no, el error.
		const down = "http://example.org/fhir/ValueSet/down"
		partial := []query.MatchOption{query.WithTerminology(&fakeTerminology{failFor: down})}
		if got, err := e.matchWith(t, res, "Patient", nil, partial, "language:in", down+","+langSetURL); err != nil || !got {
			t.Errorf("or with one value set down and one matching: %v, %v", got, err)
		}
		if got, err := e.matchWith(t, res, "Patient", nil, partial, "language:in", down); err == nil || got {
			t.Errorf("or with only the value set down: %v, %v", got, err)
		}
		// El contexto llega a la terminología.
		type ctxKey struct{}
		ctx := context.WithValue(context.Background(), ctxKey{}, "x")
		var seen any
		spy := spyTerminology{fn: func(ctx context.Context) { seen = ctx.Value(ctxKey{}) }}
		if _, err := e.matchWith(t, res, "Patient", nil, []query.MatchOption{query.WithTerminology(spy), query.WithContext(ctx)}, "language:in", langSetURL); err != nil || seen != "x" {
			t.Errorf("context not passed: %v, %v", seen, err)
		}
		// Sin entradas no se llama a la terminología.
		before := term.inCalls
		if _, err := e.matchWith(t, e.extract(t, "Patient", patient(`"active":true`)), "Patient", nil, with, "language:in", langSetURL); err != nil || term.inCalls != before {
			t.Errorf("calls without entries: %v", term.inCalls-before)
		}
	})
}

type spyTerminology struct{ fn func(context.Context) }

func (s spyTerminology) InValueSet(ctx context.Context, _, _, _ string) (bool, error) {
	s.fn(ctx)
	return true, nil
}
func (s spyTerminology) Subsumes(ctx context.Context, _, _, _ string) (bool, error) {
	s.fn(ctx)
	return true, nil
}

// R4/R4B §3.1.1.4.10: «:not-in» solo «tests whether the coding is not in the specified value set»; el texto del
// conjunto es el de :not. Con un OR rige la regla general (R4 §3.1.1.5, R5 §3.2.1.5.4): una coma es «cualquiera de
// los valores». language:not-in=A,B casa si el código está fuera de A o fuera de B, en las tres versiones.
func TestSpecMatchNotInOR(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		with := []query.MatchOption{query.WithTerminology(&fakeTerminology{})}
		const other = "http://example.org/fhir/ValueSet/other" // vacío en el fake
		for _, k := range []struct {
			name, res, value string
			ok               bool
		}{
			{"in A, outside B: outside one is enough", lang("en"), langSetURL + "," + other, true},
			{"outside A, outside B", lang("de"), langSetURL + "," + other, true},
			{"in A, in A", lang("en"), langSetURL + "," + langSetURL, false},
			{"no value: outside both", patient(`"active":true`), langSetURL + "," + other, true},
			{"single value, in the set", lang("en"), langSetURL, false},
			// El orden de los valores no cambia el OR: una implementación que solo
			// mira el último valor falla con el que sale del conjunto primero.
			{"outside first, in last", lang("en"), other + "," + langSetURL, true},
			{"outside first, outside last", lang("de"), other + "," + other, true},
			{"in first, in last", lang("en"), langSetURL + "," + langSetURL, false},
		} {
			got, err := e.matchWith(t, e.extract(t, "Patient", k.res), "Patient", nil, with, "language:not-in", k.value)
			if err != nil || got != k.ok {
				t.Errorf("%s: language:not-in=%s = %v, %v; want %v", k.name, k.value, got, err, k.ok)
			}
		}
	})
}

// R5 §3.2.1.5.5.7 y §3.2.1.5.5.11: «only tokens targeting value sets are allowed (e.g., a boolean token parameter
// target is not allowed)». R4 y R4B no lo restringen. Un token de código sigue admitido en las tres.
func TestSpecMatchInOnBooleanToken(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		with := []query.MatchOption{query.WithTerminology(&fakeTerminology{})}
		res := e.extract(t, "Patient", patient(`"active":true`))
		for _, key := range []string{"active:in", "active:not-in"} {
			_, err := e.matchWith(t, res, "Patient", nil, with, key, langSetURL)
			if v.family == "R5" {
				if !errors.Is(err, query.ErrInvalidQuery) {
					t.Errorf("%s: %v; want ErrInvalidQuery", key, err)
				}
			} else if err != nil {
				t.Errorf("%s: %v; want no error in R4 and R4B", key, err)
			}
		}
		if _, err := e.matchWith(t, e.extract(t, "Patient", lang("en")), "Patient", nil, with, "language:in", langSetURL); err != nil {
			t.Errorf("language:in on a code token: %v", err)
		}
	})
}

// R5 §3.2.1.5.5.7 y §3.2.1.5.5.11: «only tokens targeting value sets are allowed» (boolean es solo el ejemplo).
// De los tipos de la tabla de §3.2.1.5.13, Identifier, ContactPoint, boolean, id, uri y string no apuntan a un
// value set; Coding, CodeableConcept y code sí. R4 y R4B no lo restringen.
func TestSpecMatchInNeedsValueSet(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		with := []query.MatchOption{query.WithTerminology(&fakeTerminology{})}
		for _, k := range []struct {
			name, rt, res, param string
			reject               bool
		}{
			{"Identifier", "Patient", patient(`"identifier":[{"system":"http://acme.org/mrn","value":"123"}]`), "identifier", true},
			{"ContactPoint", "Patient", patient(`"telecom":[{"system":"phone","value":"555"}]`), "telecom", true},
			{"boolean", "Patient", patient(`"active":true`), "active", true},
			{"code", "Patient", patient(`"gender":"female"`), "gender", false},
			{"CodeableConcept", "Observation", obsCode(`{"coding":[{"system":"http://loinc.org","code":"1"}]}`), "code", false},
		} {
			for _, mod := range []string{":in", ":not-in"} {
				got, err := e.matchWith(t, e.extract(t, k.rt, k.res), k.rt, nil, with, k.param+mod, langSetURL)
				invalid := errors.Is(err, query.ErrInvalidQuery)
				if invalid != (k.reject && v.family == "R5") || (!invalid && err != nil) {
					t.Errorf("%s%s on %s: %v, %v; rejected in R5 only: %v", k.param, mod, k.name, got, err, k.reject)
				}
			}
		}
		// Sin entradas no se puede juzgar el tipo: no se rechaza (límite de ADR-010).
		if _, err := e.matchWith(t, e.extract(t, "Patient", patient(`"gender":"male"`)), "Patient", nil, with, "active:in", langSetURL); err != nil {
			t.Errorf("no entries: %v; want no error", err)
		}
	})
}

// La validez de la consulta no depende del orden de los filtros ni del cortocircuito del AND: «active:in» es
// inválido en R5 (§3.2.1.5.5.7) aunque otro filtro ya sea falso, y «active=|true» lo es en las tres versiones
// (R4 §3.1.1.4.10, R5 §3.2.1.5.13).
func TestSpecMatchInvalidQueryIsOrderIndependent(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		with := []query.MatchOption{query.WithTerminology(&fakeTerminology{})}
		res := e.extract(t, "Patient", patient(`"active":true,"gender":"male"`))
		for _, tc := range []struct {
			name    string
			kv      []string
			invalid bool
		}{
			{"in, then a false filter", []string{"active:in", langSetURL, "gender", "female"}, v.family == "R5"},
			{"a false filter, then in", []string{"gender", "female", "active:in", langSetURL}, v.family == "R5"},
			{"not-in, then a false filter", []string{"active:not-in", langSetURL, "gender", "female"}, v.family == "R5"},
			{"pipe, then a false filter", []string{"active", "|true", "gender", "female"}, true},
			{"a false filter, then pipe", []string{"gender", "female", "active", "|true"}, true},
		} {
			got, err := e.matchWith(t, res, "Patient", nil, with, tc.kv...)
			if invalid := errors.Is(err, query.ErrInvalidQuery); invalid != tc.invalid || (tc.invalid && got) {
				t.Errorf("%s: %v, %v; invalid: %v", tc.name, got, err, tc.invalid)
			}
		}
	})
}

// R4 §3.1.1.4.10: «For token parameters on elements of type ContactPoint, uri, or boolean, the presence of the
// pipe symbol SHALL NOT be used - only the [parameter]=[code] form is allowed»; R5 §3.2.1.5.13 le suma id.
// Identifier, Coding y code admiten la forma con sistema.
func TestSpecMatchPipeForbidden(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		idPipe := v.family == "R5"
		for _, tc := range []struct {
			name, res, param, value string
			invalid                 bool
		}{
			{"boolean |code", patient(`"active":true`), "active", "|true", true},
			{"boolean system|code", patient(`"active":true`), "active", "http://terminology.hl7.org/CodeSystem/special-values|true", true},
			{"boolean system|", patient(`"active":true`), "active", "http://terminology.hl7.org/CodeSystem/special-values|", true},
			{"boolean code", patient(`"active":true`), "active", "true", false},
			{"ContactPoint system|code", patient(`"telecom":[{"system":"phone","value":"555"}]`), "telecom", "phone|555", true},
			{"ContactPoint code", patient(`"telecom":[{"system":"phone","value":"555"}]`), "telecom", "555", false},
			{"id |code", patient(`"id":"x1"`), "_id", "|x1", idPipe},
			{"id system|code", patient(`"id":"x1"`), "_id", "http://acme.org|x1", idPipe},
			{"id code", patient(`"id":"x1"`), "_id", "x1", false},
			{"Identifier system|value", patient(`"identifier":[{"system":"http://acme.org/mrn","value":"123"}]`), "identifier", "http://acme.org/mrn|123", false},
			{"code |code", patient(`"gender":"female"`), "gender", "|female", false},
			{"CodeableConcept system|code", obsCode(`{"coding":[{"system":"http://loinc.org","code":"1"}]}`), "code", "http://loinc.org|1", false},
		} {
			rt := "Patient"
			if tc.param == "code" {
				rt = "Observation"
			}
			got, err := e.matchWith(t, e.extract(t, rt, tc.res), rt, nil, nil, tc.param, tc.value)
			if invalid := errors.Is(err, query.ErrInvalidQuery); invalid != tc.invalid || (err != nil && !invalid) || (tc.invalid && got) {
				t.Errorf("%s: %s=%s: %v, %v; invalid: %v", tc.name, tc.param, tc.value, got, err, tc.invalid)
			}
		}
	})
}
