package definitions

import "github.com/gofhir/fhirpkg"

// TranslateStep expone translateStep a los tests externos.
func TranslateStep(s fhirpkg.Step) (string, error) { return translateStep(s) }

// TranslateStepError traduce un paso que no existe.
func TranslateStepError(s string) error {
	_, err := translateStep(fhirpkg.Step(s))
	return err
}
