package hl7

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fileExt = `"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/operationoutcome-file","valueString":"/w/a.json"}]`

func issueJSON(severity string) string {
	return `{"severity":"` + severity + `","code":"invalid","expression":["Patient.value.ofType(Quantity)"],"details":{"text":"t"}}`
}

func readString(t *testing.T, doc string) (map[string]bool, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	_, covered, err := Read(p)
	return covered, err
}

// TestReadIsStrict: una salida del validador que no tiene la forma esperada
// es un error de lectura, nunca «cero errores» (plan 001c §3.1, hallazgo
// R2-C8). Las formas válidas salen de la salida real de validator_cli 6.10.2.
func TestReadIsStrict(t *testing.T) {
	ok := `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[` + issueJSON("error") + `,` + issueJSON("warning") + `]}}]}`
	if covered, err := readString(t, ok); err != nil || !covered["/w/a.json"] {
		t.Fatalf("well-formed output: covered=%v err=%v", covered, err)
	}
	bad := map[string]string{
		// Cada caso rompe una sola regla: con «issue»:[] lo rechazaría la regla
		// de los issues y no la del tipo (la mutación H2 lo mostró).
		"entry of another type":   `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"Patient",` + fileExt + `,"issue":[` + issueJSON("information") + `]}}]}`,
		"unknown severity":        `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[` + issueJSON("severe") + `]}}]}`,
		"missing severity":        `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[` + strings.Replace(issueJSON("x"), `"severity":"x",`, "", 1) + `]}}]}`,
		"error without text":      `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[{"severity":"error","code":"invalid","expression":["Patient"]}]}}]}`,
		"same file twice":         `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[` + issueJSON("information") + `]}},{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[` + issueJSON("information") + `]}}]}`,
		"empty bundle":            `{"resourceType":"Bundle","entry":[]}`,
		"unexpected resourceType": `{"resourceType":"Parameters"}`,
		// OperationOutcome.issue e issue.code son 1..* y 1..1 en R4, R4B y R5
		// (ronda 1 del code review, Codex 1).
		"outcome without issue":  `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `}}]}`,
		"outcome with no issues": `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[]}}]}`,
		"issue without code":     `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[{"severity":"error","expression":["Patient"],"details":{"text":"t"}}]}}]}`,
	}
	for name, doc := range bad {
		if _, err := readString(t, doc); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestReadKeepsRawLocation: la caché guarda la ubicación cruda además de la
// normalizada (plan 001c §3.1, hallazgo R1-7).
func TestReadKeepsRawLocation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "out.json")
	doc := `{"resourceType":"Bundle","entry":[{"resource":{"resourceType":"OperationOutcome",` + fileExt + `,"issue":[` + issueJSON("error") + `]}}]}`
	if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	errs, _, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	is := errs["/w/a.json"]
	if len(is) != 1 || is[0].Location != "Patient.valueQuantity" || is[0].Raw != "Patient.value.ofType(Quantity)" {
		t.Fatalf("got %+v", is)
	}
}
