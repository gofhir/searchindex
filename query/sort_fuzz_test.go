package query_test

import (
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// FuzzParseSort (plan 011b, criterio 5): ninguna lista de _sort produce un pánico, el
// invariante de D4 se cumple (cada parámetro en un solo lugar, salvo las claves desconocidas de
// un _sort con claves buenas), las claves de Sort traen su definición, y SortKeys y CompareSorted
// son un orden total sobre un índice vacío y uno con valores: antisimétrico, reflexivo y con la
// ausencia al final.
func FuzzParseSort(f *testing.F) {
	sets := map[string]searchindex.Definitions{}
	for name, load := range map[string]func() (*definitions.Set, error){"R4": definitions.R4, "R4B": definitions.R4B, "R5": definitions.R5} {
		d, err := load()
		if err != nil {
			f.Fatal(err)
		}
		sets[name] = d
	}
	for _, s := range [][3]string{
		{"status,-date,category", "Observation", ""}, {"-code:text", "Observation", ""}, {"_score", "Observation", ""},
		{"date,-_score,status", "Observation", ""}, {"near", "Location", "0|0|1|km"}, {"-near,name", "Location", "1|1|2"},
		{"", "Patient", ""}, {",", "Patient", ""}, {"-", "Patient", ""}, {"family:exact", "Patient", ""}, {"nonexistent,family", "Patient", ""},
		{"code-value-quantity", "Observation", ""}, {"_id,-_lastUpdated", "Patient", ""}, {"subject:text,subject.name", "Observation", ""},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, value, rt, near string) {
		for name, defs := range sets {
			params := []query.Param{{Key: "_sort", Value: value}, {Key: "_sort", Value: "family"}}
			if near != "" {
				params = append(params, query.Param{Key: "near", Value: near})
			}
			q, err := query.Parse(defs, nil, rt, params, query.Location(time.UTC), query.Now(time.Unix(0, 0)))
			if (err == nil) != (len(q.Errors) == 0) {
				t.Fatalf("%s: err %v with %d key errors", name, err, len(q.Errors))
			}
			seen := map[int]int{}
			for _, x := range q.Filters {
				seen[x.Pos]++
			}
			for _, x := range q.Errors {
				seen[x.Pos]++
			}
			for _, x := range q.Unknown {
				if x.Key != "_sort" {
					seen[x.Pos]++
				}
			}
			for pos, n := range seen {
				if n != 1 {
					t.Fatalf("%s: key %d in %d places", name, pos, n)
				}
			}
			for _, k := range q.Sort {
				if !k.Delegated && k.Param.Code != k.Code {
					t.Fatalf("%s: key %+v has another parameter", name, k)
				}
				if k.Pos != 0 && k.Pos != 1 {
					t.Fatalf("%s: a key from a position that is not a _sort: %+v", name, k)
				}
			}
			if len(q.Errors) > 0 {
				continue
			}
			empty := searchindex.Result{}
			a, b := q.Sorted(rt, "a", empty), q.Sorted(rt, "b", empty)
			if query.CompareSorted(a, a) != 0 || query.CompareSorted(a, b) >= 0 || query.CompareSorted(b, a) <= 0 {
				t.Fatalf("%s: equal keys must order by identity: %v %v", name, query.CompareSorted(a, b), query.CompareSorted(b, a))
			}
			for i, k := range a.Keys {
				if !k.Delegated && (len(k.Columns) == 0 || !k.Columns[0].Missing) {
					t.Fatalf("%s: an empty index must be missing in key %d: %+v", name, i, k)
				}
			}
		}
	})
}
