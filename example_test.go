package searchindex_test

import (
	"errors"
	"fmt"
	"log"
	"time"

	r4 "github.com/gofhir/models/r4/v2"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/ucum"
)

// ExampleExtractor_Extract extrae los valores de búsqueda de un Observation
// de R4, con la zona horaria del tenant para la fecha sin zona.
func ExampleExtractor_Extract() {
	defs, err := definitions.R4()
	if err != nil {
		log.Fatal(err)
	}
	canon, err := ucum.New()
	if err != nil {
		log.Fatal(err)
	}
	x, err := searchindex.New(searchindex.Config{
		Definitions: defs,
		Model:       r4.FHIRPathModel(),
		Quantities:  canon,
	})
	if err != nil {
		log.Fatal(err)
	}

	observation := []byte(`{
		"resourceType": "Observation",
		"id": "obs-1",
		"status": "final",
		"code": {"coding": [{"system": "http://loinc.org", "code": "2160-0"}]},
		"subject": {"reference": "Patient/123"},
		"effectiveDateTime": "2026-03-10",
		"valueQuantity": {"value": 5, "unit": "mg", "system": "http://unitsofmeasure.org", "code": "mg"}
	}`)

	// La zona del tenant: las fechas sin zona horaria se leen en ella.
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		log.Fatal(err)
	}
	res, err := x.Extract("Observation", observation, loc)
	if err != nil {
		log.Fatal(err)
	}

	code := res.Index.Tokens["code"][0]
	fmt.Println("code:", code.System, code.Code)
	subject := res.Index.References["subject"][0]
	fmt.Println("subject:", subject.Kind, subject.Type, subject.ID)
	date := res.Index.Dates["date"][0]
	fmt.Println("date:", date.Start.Format(time.RFC3339), date.End.Format(time.RFC3339))
	q := res.Index.Quantities["value-quantity"][0]
	fmt.Println("value-quantity:", q.Canonical.Value, q.Canonical.Code)
	// Una fecha sin hora no lleva zona (datatypes.html#dateTime): su día se lee
	// en la zona del tenant. Un dato con problemas dejaría aquí su advertencia.
	for _, w := range res.Warnings {
		fmt.Println("warning:", w.Param, w.Reason)
	}
	// Output:
	// code: http://loinc.org 2160-0
	// subject: relative Patient 123
	// date: 2026-03-10T03:00:00Z 2026-03-11T03:00:00Z
	// value-quantity: 0.005 g
}

// ExampleDateValue_Range da el intervalo de un valor de fecha ya descompuesto,
// con el mismo cálculo que usa Extract. El 06-09-2026 Santiago pasa de las
// 24:00 a la 01:00 y su día empieza a las 01:00 (-03): dura 23 horas.
func ExampleDateValue_Range() {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		log.Fatal(err)
	}
	day := searchindex.DateValue{Year: 2026, Month: 9, Day: 6, Precision: searchindex.PrecisionDay}
	r, err := day.Range(santiago)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(r.Start.Format(time.RFC3339), r.End.Format(time.RFC3339))

	// Esa medianoche no existe: la hora local no tiene intervalo.
	midnight := searchindex.DateValue{Year: 2026, Month: 9, Day: 6, Hour: 0, Minute: 30, Precision: searchindex.PrecisionMinute}
	_, err = midnight.Range(santiago)
	fmt.Println(errors.Is(err, searchindex.ErrNoLocalTime))
	// Output:
	// 2026-09-06T04:00:00Z 2026-09-07T03:00:00Z
	// true
}
