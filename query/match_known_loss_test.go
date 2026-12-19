package query_test

import (
	"testing"

	"github.com/gofhir/searchindex"
)

// TestCodeImplicitSystemKnownLoss documenta la pérdida conocida D12 (plan 010,
// §6.11; gofhir/fhirpath#283): el token de un elemento `code` no lleva sistema
// en el índice (ADR-001), así que `gender=http://hl7.org/fhir/administrative-gender|male`
// no casa con un Patient masculino, aunque R4 §3.1.1.4.10 y R5 §3.2.1.5.13
// (tabla de token, fila `code`: «(implicit) … the system is defined in the
// value set») dicen que el sistema es el del value set.
//
// Se afirma la pérdida de hoy, en las tres versiones. Cuando fhirpath#283 se
// resuelva y Extract complete el sistema desde el binding required, el caso
// de «con sistema» tiene que pasar a casar: entonces este test cambia a
// `true` y el oráculo de Match (TestMatchOracle, match_oracle_test.go) deja
// de excluir las consultas con sistema sobre un elemento code.
func TestCodeImplicitSystemKnownLoss(t *testing.T) {
	const genderSystem = "http://hl7.org/fhir/administrative-gender"
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		male := patient(`"gender":"male"`)
		for _, c := range []struct {
			name  string
			value string
			want  bool // lo que pasa hoy
		}{
			{"the code alone matches", "male", true},
			{"another code does not", "female", false},
			// La pérdida: debería casar (el sistema implícito del value set).
			{"system|code: KNOWN LOSS, must flip to true with fhirpath#283", genderSystem + "|male", false},
			{"system|: KNOWN LOSS, must flip to true with fhirpath#283", genderSystem + "|", false},
			// |code pide «sin sistema»: hoy casa; con #283 dejará de casar.
			{"|code: must flip to false with fhirpath#283", "|male", true},
		} {
			got, err := e.match(t, "Patient", male, "gender", c.value)
			if err != nil || got != c.want {
				t.Errorf("%s: gender=%s = %v, %v; want %v, nil", c.name, c.value, got, err, c.want)
			}
		}
	})
}
