package searchindex_test

import (
	"strings"
	"testing"

	"github.com/gofhir/fhirpath/types"
	"github.com/gofhir/searchindex/internal/gen"
)

// TestOracleAmbiguousValue (plan 001d §4): un resultado primitivo cuyo valor
// está en varias hojas se acepta solo si todas dan la misma expectativa
// completa. Desde C5 un display es el concept.display, y puede ser igual a
// un código: v3-GTSAbbreviation#TID tiene display «TID». Como token, un code
// y un string no dan la misma entrada; el oráculo no elige uno, salvo que el
// tipo FHIR del valor diga cuál es.
func TestOracleAmbiguousValue(t *testing.T) {
	notResource := func(string) bool { return false }
	conflict := newLeaves([]gen.Node{
		{Location: "Basic.code.coding[0].code", Type: "code", Value: "TID"},
		{Location: "Basic.code.coding[0].display", Type: "string", Value: "TID"},
	})
	// Un tipo que no es el de ninguna hoja no descarta ninguna: quedan las
	// dos, con expectativas distintas.
	x, n := conflict.primitive("token", types.NewStringWithFHIRType("TID", "id"), notResource)
	if n != 2 || !strings.Contains(x.invalid, "ambiguous") {
		t.Errorf("code and display both TID, value typed id: %d candidates, invalid %q; want 2 and an ambiguity", n, x.invalid)
	}
	// Con el modelo, fhirpath da el tipo FHIR del valor: el candidato de ese
	// tipo es la hoja, sin ambigüedad.
	x, n = conflict.primitive("token", types.NewStringWithFHIRType("TID", "code"), notResource)
	if n != 1 || x.invalid != "" || len(x.entries) != 1 || !strings.Contains(x.entries[0], `"Kind":"code"`) {
		t.Errorf("TID typed code: %d candidates, %+v; want the code leaf alone", n, x)
	}
	x, n = conflict.primitive("token", types.NewStringWithFHIRType("TID", "string"), notResource)
	if n != 1 || x.invalid != "" || len(x.entries) != 1 || !strings.Contains(x.entries[0], `"Kind":"string"`) {
		t.Errorf("TID typed string: %d candidates, %+v; want the display leaf alone", n, x)
	}
	same := newLeaves([]gen.Node{
		{Location: "Basic.a.code", Type: "code", Value: "active"},
		{Location: "Basic.b.code", Type: "code", Value: "active"},
	})
	x, n = same.primitive("token", types.NewString("active"), notResource)
	if n != 2 || x.invalid != "" || len(x.entries) != 1 {
		t.Errorf("two codes «active»: %d candidates, %+v; want 2 and one entry", n, x)
	}
	none := newLeaves(nil)
	if _, n := none.primitive("token", types.NewString("x"), notResource); n != 0 {
		t.Errorf("a value in no leaf has %d candidates", n)
	}
}
