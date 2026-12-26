package query_test

import (
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// FuzzParseInclude (plan 011b, criterio 5): ningún _include ni _revinclude produce
// un pánico; cada parámetro de la entrada termina en Includes o en Errors, solo en
// uno y con su posición; cada directiva leída trae su origen, sus parámetros de
// referencia y, sin :iterate, un origen o un destino que es el tipo buscado.
func FuzzParseInclude(f *testing.F) {
	sets := map[string]searchindex.Definitions{}
	for name, load := range map[string]func() (*definitions.Set, error){"R4": definitions.R4, "R4B": definitions.R4B, "R5": definitions.R5} {
		d, err := load()
		if err != nil {
			f.Fatal(err)
		}
		sets[name] = d
	}
	for _, s := range [][4]string{
		{"_include", "Observation:patient", "Observation", ""}, {"_include:iterate", "Patient:link", "Observation", ""},
		{"_revinclude", "Provenance:target", "Observation", ""}, {"_include", "*", "Observation", ""},
		{"_include", "Observation:*:Patient", "Observation", ""}, {"_include:recurse", "Observation:patient", "Observation", ""},
		{"_include", "", "Patient", ""}, {"_include", "::", "Patient", ""}, {"_revinclude:iterate", "*", "Patient", ""},
		{"_include", "Nope:x", "Patient", ""}, {"_include", "Observation:code", "Observation", "x"},
	} {
		f.Add(s[0], s[1], s[2], s[3])
	}
	f.Fuzz(func(t *testing.T, key, value, rt, extra string) {
		for name, defs := range sets {
			params := []query.Param{{Key: key, Value: value}, {Key: "_include", Value: "Patient:general-practitioner"}}
			if extra != "" {
				params = append(params, query.Param{Key: extra, Value: value})
			}
			q, err := query.Parse(defs, nil, rt, params, query.Location(time.UTC), query.Now(time.Unix(0, 0)))
			if (err == nil) != (len(q.Errors) == 0) {
				t.Fatalf("%s: err %v with %d errors", name, err, len(q.Errors))
			}
			seen := map[int]int{}
			for _, x := range q.Filters {
				seen[x.Pos]++
			}
			for _, x := range q.Errors {
				seen[x.Pos]++
			}
			for _, x := range q.Unknown {
				seen[x.Pos]++
			}
			for _, x := range q.Includes {
				seen[x.Pos]++
				if len(x.Params) == 0 {
					t.Fatalf("%s: %+v without parameters", name, x)
				}
				for src, ps := range x.Params {
					for _, sp := range ps {
						if sp.Type != "reference" || sp.Expression == "" {
							t.Fatalf("%s: %s.%s is not a followable reference", name, src, sp.Code)
						}
					}
				}
				if !x.Iterate && !x.Rev && x.Source != "" && x.Source != rt {
					t.Fatalf("%s: %+v includes from another type without :iterate", name, x)
				}
			}
			for pos, n := range seen {
				if n > 1 {
					t.Fatalf("%s: parameter %d in %d places", name, pos, n)
				}
			}
		}
	})
}
