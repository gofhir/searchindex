//go:build hl7

package searchindex_test

// El criterio de salida 1 del plan 001d-2 (C6): en las variantes sanas, HL7 no
// reporta errores de perfil de tipo ni de Attachment. Las variantes que rompen
// a propósito (_edges, _forms, _unsourced*) no cuentan.

import (
	"strings"
	"testing"

	"github.com/gofhir/searchindex/internal/hl7"
)

// breaksOnPurpose: la variante se genera inválida a propósito (plan 001d §1.2).
func breaksOnPurpose(key string) bool {
	return strings.HasSuffix(key, "_edges") || strings.HasSuffix(key, "_forms") || strings.Contains(key, "_unsourced")
}

// profileOrAttachmentError: las clases de error que el 001d-2 elimina.
func profileOrAttachmentError(id string) bool {
	return strings.HasSuffix(id, "/SimpleQuantity#sqty-1") ||
		id == "Validation_VAL_Profile_Maximum" || id == "Validation_VAL_Profile_Minimum" ||
		strings.HasPrefix(id, "TYPE_SPECIFIC_CHECKS_DT_ATT_")
}

func TestNoProfileOrAttachmentErrors(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			_, lines, err := hl7.ReadVerdicts(verdictsPath(v))
			if err != nil {
				t.Fatalf("%v (run make hl7)", err)
			}
			sane, bad := 0, 0
			for key, l := range lines {
				if breaksOnPurpose(key) {
					continue
				}
				sane++
				for _, e := range l.Errors {
					if profileOrAttachmentError(e.ID) {
						if bad++; bad <= 10 {
							t.Errorf("%s: %s at %v", key, e.ID, e.At)
						}
					}
				}
			}
			if sane == 0 {
				t.Fatal("no sane variant has a verdict")
			}
			if bad > 0 {
				t.Errorf("%d profile or Attachment errors in %d sane variants", bad, sane)
			}
		})
	}
}
