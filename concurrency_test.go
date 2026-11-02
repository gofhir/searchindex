package searchindex_test

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

// concurrencyResources ejercitan el estado compartido de un Extractor
// (plan 005, §3.3): la caché de expresiones, resolve() (referencias relativas
// y contenidas), el canonicalizador de ucum/, las escrituras de Unsupported y
// las fechas sin zona, que dependen de loc. Escritos a mano, válidos en R4,
// R4B y R5, para correr sin packages.
var concurrencyResources = []struct{ resourceType, json string }{
	{"Observation", `{"resourceType":"Observation","id":"o1","status":"final",
		"contained":[{"resourceType":"Patient","id":"c1","name":[{"family":"Contained"}]}],
		"subject":{"reference":"#c1"},
		"performer":[{"reference":"Practitioner/pr1"},{"reference":"Organization/org1"}],
		"code":{"coding":[{"system":"http://loinc.org","code":"2339-0","display":"Glucose"},{"system":"http://example.org","code":"x"}],"text":"glucose"},
		"identifier":[{"system":"http://example.org/ids","value":"abc"}],
		"effectiveDateTime":"2024-03-10T01:30:00",
		"valueQuantity":{"value":5.4,"unit":"mg/dL","system":"http://unitsofmeasure.org","code":"mg/dL"},
		"component":[{"code":{"coding":[{"system":"http://loinc.org","code":"8480-6"}]},"valueQuantity":{"value":120,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}},
			{"code":{"coding":[{"system":"http://loinc.org","code":"8462-4"}]},"valueQuantity":{"value":80,"system":"http://unitsofmeasure.org","code":"mm[Hg]"}}]}`},
	{"Observation", `{"resourceType":"Observation","id":"o2","status":"final","code":{"text":"t"},
		"subject":{"reference":"Patient/p1/_history/2"},
		"effectivePeriod":{"start":"2024-11-03","end":"2024-11-04T00:30:00"},
		"valueQuantity":{"value":98.6,"system":"http://unitsofmeasure.org","code":"[degF]"}}`},
	{"Patient", `{"resourceType":"Patient","id":"p1","birthDate":"1970-01-01",
		"name":[{"family":"Ñandú","given":["José","Ana"]}],
		"telecom":[{"system":"phone","value":"555-1234"}],
		"address":[{"city":"Santiago","line":["Av. 1"]}],
		"managingOrganization":{"reference":"http://example.org/fhir/Organization/o9"}}`},
	{"Patient", `{"resourceType":"Patient","id":"p2","birthDate":"2020-13-45","name":[{"text":"Bad Date"}],
		"generalPractitioner":[{"reference":"Practitioner/pr2"},{"reference":"urn:uuid:53fefa32-fcbb-4ff8-8a92-55ee120877b7"}]}`},
	// El valor de tipo string de un parámetro date: queda en Unsupported.
	{"Immunization", `{"resourceType":"Immunization","id":"i1","status":"completed","occurrenceString":"daily",
		"patient":{"reference":"Patient/p1"},"vaccineCode":{"coding":[{"system":"http://hl7.org/fhir/sid/cvx","code":"140"}]}}`},
	// Tipos que la §3.1.1.4.7 no define para date (R4 y R4B): otras dos
	// escrituras de Unsupported. En R5 las escribe el id del recurso (`_in`).
	{"CarePlan", `{"resourceType":"CarePlan","id":"cp1","status":"active","intent":"plan","subject":{"reference":"Patient/p1"},
		"activity":[{"detail":{"status":"in-progress","scheduledString":"daily"}}]}`},
	{"Procedure", `{"resourceType":"Procedure","id":"pr1","status":"completed","subject":{"reference":"Patient/p1"},
		"performedAge":{"value":40,"unit":"a","system":"http://unitsofmeasure.org","code":"a"}}`},
	{"Encounter", `{"resourceType":"Encounter","id":"e1","status":"finished","class":{"system":"http://terminology.hl7.org/CodeSystem/v3-ActCode","code":"AMB"},
		"subject":{"reference":"Patient/p1"},"period":{"start":"2024-03-10T01:30:00"}}`},
}

// concurrencyZones: zonas con y sin DST a medianoche, y la nil (UTC).
func concurrencyZones(t *testing.T) []*time.Location {
	t.Helper()
	zones := []*time.Location{nil}
	for _, name := range []string{"America/Santiago", "Asia/Kolkata", "Pacific/Auckland", "America/Sao_Paulo"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		zones = append(zones, loc)
	}
	return zones
}

type extractOutcome struct {
	result searchindex.Result
	err    string
}

// TestExtractIsConcurrent: muchas goroutines sobre un Extractor compartido,
// con la caché de expresiones fría, dan el mismo Result que la corrida
// secuencial con un Extractor nuevo, y Unsupported() también. Con -race
// (make check) detecta una escritura sin lock en el estado compartido.
func TestExtractIsConcurrent(t *testing.T) {
	zones := concurrencyZones(t)
	canon, err := ucum.New()
	if err != nil {
		t.Fatal(err)
	}
	type job struct {
		res  int
		zone int
	}
	var jobs []job
	for r := range concurrencyResources {
		for z := range zones {
			jobs = append(jobs, job{r, z})
		}
	}
	run := func(e *searchindex.Extractor, j job) extractOutcome {
		res, err := e.Extract(concurrencyResources[j.res].resourceType, []byte(concurrencyResources[j.res].json), zones[j.zone])
		o := extractOutcome{result: res}
		if err != nil {
			o.err = err.Error()
		}
		return o
	}
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			newOne := func() *searchindex.Extractor {
				e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: v.model, Quantities: canon})
				if err != nil {
					t.Fatal(err)
				}
				return e
			}
			seq := newOne()
			want := make([]extractOutcome, len(jobs))
			for i, j := range jobs {
				want[i] = run(seq, j)
				if want[i].err != "" {
					t.Fatalf("sequential run of resource %d failed: %s", j.res, want[i].err)
				}
			}
			wantUnsupported := seq.Unsupported()
			if len(wantUnsupported) <= len(newOne().Unsupported()) {
				t.Fatal("extracting the resources adds no Unsupported entries: the test would not exercise their lock")
			}
			var indexed int
			for _, w := range want {
				indexed += len(w.result.Index.Tokens) + len(w.result.Index.References) + len(w.result.Index.Dates) + len(w.result.Index.Quantities)
			}
			if indexed == 0 {
				t.Fatal("the resources produce no entries")
			}

			const workers, rounds = 8, 3
			shared := newOne()
			start := make(chan struct{})
			stop := make(chan struct{})
			var wg, readers sync.WaitGroup
			errs := make(chan string, workers*rounds*len(jobs))
			for w := range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					for round := range rounds {
						// Cada goroutine recorre los trabajos en otro orden.
						for k := range jobs {
							i := (k*(2*w+1) + w*7 + round) % len(jobs)
							if got := run(shared, jobs[i]); !reflect.DeepEqual(got, want[i]) {
								errs <- fmt.Sprintf("worker %d: resource %d, zone %d: result differs from the sequential run", w, jobs[i].res, jobs[i].zone)
							}
						}
					}
				}()
			}
			for range 2 {
				readers.Add(1)
				go func() {
					defer readers.Done()
					<-start
					for {
						select {
						case <-stop:
							return
						default:
							_ = shared.Unsupported()
						}
					}
				}()
			}
			close(start)
			wg.Wait()
			close(stop)
			readers.Wait()
			close(errs)
			for e := range errs {
				t.Error(e)
			}
			if got := shared.Unsupported(); !reflect.DeepEqual(got, wantUnsupported) {
				t.Errorf("Unsupported() after the concurrent run: %d entries, want %d", len(got), len(wantUnsupported))
			}
		})
	}
}
