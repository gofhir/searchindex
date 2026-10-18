// Tests copiados de go-fhir-mutator internal/verdict/verdict_test.go (commit f39eafa):
// TestNear y TestNormalizeHL7.
package verdict

import (
	"testing"
)

func TestNear(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"Patient.gender", "Patient.gender", true},
		{"Patient.link[0]", "Patient.link[0].type", true},               // missing child, reported on its parent
		{"Patient.name[0].use", "Patient.name[0].use.coding", true},     // within two segments
		{"Patient", "Patient.name[0].period.start", false},              // too far up
		{"Patient.name[0].use", "Patient.name[1].use", false},           // other list item
		{"Observation.value[x]", "Observation.valueQuantity", true},     // HL7 names the choice
		{"Observation.valueQuantity", "Observation.valueString", false}, // other type
		{"Patient.gender", "Patient.birthDate", false},
		{"MolecularSequence.quality[0].roc.precision", "MolecularSequence.quality[0].roc.precision[0]", true}, // HL7 omits the item index
		{"MolecularSequence.quality.roc", "MolecularSequence.quality[1].roc", false},                          // not a wildcard mid-path
		{"Patient", "Patient.name[0]", false},                                                                 // the root is no one's near parent
		{"Patient.contact[0]", "Patient.contact[0].name.family", false},                                       // two levels is not near
	}
	for _, tt := range tests {
		if got := Near(tt.a, tt.b); got != tt.want {
			t.Errorf("Near(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := Near(tt.b, tt.a); got != tt.want {
			t.Errorf("Near(%q, %q) = %v, want %v (not symmetric)", tt.b, tt.a, got, tt.want)
		}
	}
}

func TestNormalizeHL7(t *testing.T) {
	tests := map[string]string{
		"Observation.value.ofType(Quantity)":                       "Observation.valueQuantity",
		"Observation.value.ofType(FHIR.Quantity)":                  "Observation.valueQuantity",
		"Bundle.entry[1].resource/*MeasureReport/x*/.extension[0]": "Bundle.entry[1].resource.extension[0]",
		"Patient.extension[0].extension[1][url='c']":               "Patient.extension[0].extension[1]",
	}
	for in, want := range tests {
		if got := NormalizeHL7(in); got != want {
			t.Errorf("NormalizeHL7(%q) = %q, want %q", in, got, want)
		}
	}
}
