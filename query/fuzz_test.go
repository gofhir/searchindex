package query_test

import (
	"errors"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// FuzzParse (plan 010, criterio 6): ninguna entrada produce un pánico y el
// invariante de D4 se cumple siempre: cada clave está en un solo lugar.
func FuzzParse(f *testing.F) {
	sets := map[string]searchindex.Definitions{}
	for name, load := range map[string]func() (*definitions.Set, error){"R4": definitions.R4, "R4B": definitions.R4B, "R5": definitions.R5} {
		d, err := load()
		if err != nil {
			f.Fatal(err)
		}
		sets[name] = d
	}
	seeds := [][3]string{
		{"birthdate", "ge2020-01-01", "Patient"}, {"family:exact", `a\,b`, "Patient"}, {"code", "http://loinc.org|1234-5,|x,y|", "Observation"},
		{"value-quantity", "5.4|http://unitsofmeasure.org|mg", "Observation"}, {"subject:Patient", "123", "Observation"},
		{"code-value-quantity", "a|b$ge5||mg", "Observation"}, {"birthdate:missing", "true", "Patient"}, {"x.y", "z", "Patient"},
		{"_has:Observation:patient:code", "x", "Patient"}, {"probability", "1e2", "RiskAssessment"}, {"birthdate", "2013-01-14T10:00:05.5Z", "Patient"},
		{"", "", "Patient"}, {":", ":", "Patient"},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, key, value, rt string) {
		for name, defs := range sets {
			params := []query.Param{{Key: key, Value: value}, {Key: "family", Value: value}, {Key: key + "2", Value: key}}
			q, err := query.Parse(defs, nil, rt, params, query.Location(time.UTC), query.Now(time.Unix(0, 0)))
			seen := map[int]int{}
			for _, x := range q.Filters {
				seen[x.Pos]++
			}
			for _, x := range q.Unknown {
				seen[x.Pos]++
			}
			for _, x := range q.Errors {
				seen[x.Pos]++
			}
			if len(seen)+controlCount(q) != len(params) {
				t.Fatalf("%s: %d of %d keys accounted for", name, len(seen), len(params))
			}
			for pos, n := range seen {
				if n != 1 {
					t.Fatalf("%s: key %d in %d places", name, pos, n)
				}
			}
			if (err == nil) != (len(q.Errors) == 0) {
				t.Fatalf("%s: err %v with %d key errors", name, err, len(q.Errors))
			}
			for _, e := range q.Errors {
				var ke query.KeyError
				if !errors.As(e, &ke) {
					t.Fatalf("%s: %v is not a KeyError", name, e)
				}
			}
		}
	})
}

func BenchmarkParse(b *testing.B) {
	loads := []struct {
		name string
		load func() (*definitions.Set, error)
	}{{"R4", definitions.R4}, {"R4B", definitions.R4B}, {"R5", definitions.R5}}
	for _, l := range loads {
		defs, err := l.load()
		if err != nil {
			b.Fatal(err)
		}
		one := []query.Param{{Key: "birthdate", Value: "ge2015-08-12"}}
		five := []query.Param{
			{Key: "family:exact", Value: "Smith,Jones,Perez"}, {Key: "birthdate", Value: "ge2015,lt2020-05,2016-02-03"},
			{Key: "gender", Value: "http://hl7.org/fhir/administrative-gender|male,female,other"},
			{Key: "identifier", Value: "http://a|1,http://b|2,http://c|3"}, {Key: "general-practitioner:Practitioner", Value: "1,2,3"},
		}
		for _, c := range []struct {
			name string
			ps   []query.Param
		}{{"one filter", one}, {"five filters with OR of three", five}} {
			b.Run(l.name+"/"+c.name, func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if _, err := query.Parse(defs, nil, "Patient", c.ps, query.Location(time.UTC), query.Now(time.Unix(0, 0))); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// BenchmarkMatch (plan 010, criterio 9): el costo de Match, con la consulta ya
// leída y el recurso ya extraído, por versión y en procesos separados (make
// bench). La construcción del fake de terminología, el parseo (BenchmarkParse)
// y el match se miden por separado; la carga es fija y reproducible: el
// recurso de abajo, una consulta de un filtro, una de cinco filtros con OR de
// tres valores y una con terminología (que informa las llamadas por operación).
func BenchmarkMatch(b *testing.B) {
	const resource = `{"resourceType":"Patient","gender":"female","birthDate":"2016-02-03","name":[{"family":"Perez","given":["Evelyn"]}],
		"identifier":[{"system":"http://b","value":"2"}],"managingOrganization":{"reference":"Organization/9"},
		"communication":[{"language":{"coding":[{"system":"urn:ietf:bcp:47","code":"en-GB"}]}}]}`
	for _, v := range vers {
		defs, err := v.defs()
		if err != nil {
			b.Fatal(err)
		}
		e := envFor(b, v, defs)
		res := e.extract(b, "Patient", resource)
		queries := []struct {
			name string
			kv   []string
		}{
			{"one filter", []string{"birthdate", "ge2015-08-12"}},
			{"five filters with OR of three", []string{
				"family:exact", "Smith,Jones,Perez", "birthdate", "ge2015,lt2020-05,2016-02-03", "gender", "male,female,other",
				"identifier", "http://a|1,http://b|2,http://c|3", "organization:Organization", "9,10,11"}},
		}
		for _, c := range queries {
			q := e.parseQ(b, "Patient", nil, c.kv...)
			b.Run(v.name+"/"+c.name, func(b *testing.B) {
				b.ReportAllocs()
				hits := 0
				for i := 0; i < b.N; i++ {
					ok, err := query.Match(res, q)
					if err != nil {
						b.Fatal(err)
					}
					if ok {
						hits++
					}
				}
				b.ReportMetric(float64(hits)/float64(b.N), "hits/op")
			})
		}
		q := e.parseQ(b, "Patient", nil, "language:below", langSystem+"|en,"+langSystem+"|fr", "language:in", langSetURL)
		b.Run(v.name+"/terminology fake construction", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = query.WithTerminology(&fakeTerminology{})
			}
		})
		b.Run(v.name+"/terminology", func(b *testing.B) {
			b.ReportAllocs()
			term := &fakeTerminology{}
			for i := 0; i < b.N; i++ {
				if _, err := query.Match(res, q, query.WithTerminology(term)); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(term.inCalls+term.subsumeCall)/float64(b.N), "terminology-calls/op")
		})
	}
}

// fuzzResources son los recursos de FuzzMatch: formas variadas de cada tipo de
// parámetro (token, string, date, number, quantity, reference, uri y composite)
// y uno con una advertencia incomplete (una fecha ilegible).
var fuzzResources = []struct{ rt, json string }{
	{"Patient", `{"resourceType":"Patient","gender":"female","birthDate":"2016-02-03","name":[{"family":"Perez","given":["Evelyn"]}],
		"identifier":[{"system":"http://b","value":"2","type":{"text":"MRN"}}],"managingOrganization":{"reference":"Organization/9","display":"Org"},
		"communication":[{"language":{"coding":[{"system":"urn:ietf:bcp:47","code":"en-GB"}]}}],"telecom":[{"system":"phone","value":"555"}]}`},
	{"Patient", `{"resourceType":"Patient","birthDate":"2020-13-45","_gender":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]}}`},
	{"Observation", `{"resourceType":"Observation","status":"final","code":{"coding":[{"system":"http://loinc.org","code":"2160-0","display":"Creatinine"}],"text":"Creat"},
		"subject":{"reference":"Patient/123/_history/2"},"valueQuantity":{"value":5.40,"comparator":"<","unit":"mg","system":"http://unitsofmeasure.org","code":"mg"},
		"effectivePeriod":{"start":"2020-01-02"},"component":[{"code":{"coding":[{"system":"s","code":"c"}]},"valueQuantity":{"value":3,"unit":"mg"}}]}`},
	{"RiskAssessment", `{"resourceType":"RiskAssessment","status":"final","subject":{"reference":"Patient/1"},"prediction":[{"probabilityDecimal":0.50}]}`},
	{"ValueSet", `{"resourceType":"ValueSet","status":"active","url":"http://example.org/vs","version":"1.0","name":"Vs"}`},
	{"Encounter", `{"resourceType":"Encounter","status":"finished","class":{"code":"x"},"period":{"start":"2020-01-02","end":"2020-01-03"}}`},
}

// FuzzMatch (plan 010, criterio 6): nunca un pánico; para toda consulta que
// Parse lee sin error, Match da un bool o un error que envuelve
// ErrIndeterminate, ErrNoTerminology, ErrInvalidQuery o el de la terminología.
func FuzzMatch(f *testing.F) {
	for _, s := range [][4]string{
		{"gender", "male", "", "0"}, {"birthdate", "ge2015-08-12", "", "0"}, {"family:exact", `Perez`, "", "0"}, {"code", "http://loinc.org|2160-0", "", "2"},
		{"value-quantity", "lt5.4|http://unitsofmeasure.org|mg", "", "2"}, {"subject:Patient", "123", "", "2"}, {"organization", "Organization/9", "", "0"},
		{"probability", "1e2", "", "3"}, {"gender:not", "male,female", "", "0"}, {"birthdate:missing", "true", "", "1"}, {"language:below", "urn:ietf:bcp:47|en", "", "0"},
		{"component-code-value-quantity", "s|c$3", "", "2"}, {"date", "2020-01-02T10:00:00Z", "", "5"}, {"url", "http://example.org/vs", "", "4"},
		{"identifier:of-type", "a|b|c", "", "0"}, {"gender", "", "x", "0"},
	} {
		f.Add(s[0], s[1], s[2], s[3])
	}
	f.Fuzz(func(t *testing.T, key, value, key2, resource string) {
		idx := 0
		for _, c := range resource {
			idx = idx*10 + int(c-'0')
			if idx >= len(fuzzResources) {
				idx = len(fuzzResources) - 1
				break
			}
		}
		if idx < 0 {
			idx = 0
		}
		in := fuzzResources[idx]
		for _, v := range vers {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := envFor(t, v, defs)
			res, err := e.x.Extract(in.rt, []byte(in.json), time.UTC)
			if err != nil {
				continue // el recurso de una versión puede no ser válido en otra
			}
			params := []query.Param{{Key: key, Value: value}}
			if key2 != "" {
				params = append(params, query.Param{Key: key2, Value: value})
			}
			q, err := query.Parse(defs, e.x.Unsupported(), in.rt, params, query.Location(time.UTC), query.Now(time.Unix(0, 0)))
			if err != nil {
				continue
			}
			for _, opts := range [][]query.MatchOption{nil, {query.WithTerminology(&fakeTerminology{}), query.WithQuantities(e.ucum)}} {
				_, err := query.Match(res, q, opts...)
				if err != nil && !errors.Is(err, query.ErrIndeterminate) && !errors.Is(err, query.ErrNoTerminology) && !errors.Is(err, query.ErrInvalidQuery) {
					t.Fatalf("%s %s %v: Match error %v does not wrap ErrIndeterminate, ErrNoTerminology or ErrInvalidQuery", v.name, in.rt, params, err)
				}
			}
		}
	})
}
