package searchindex_test

// TestRoundTrip (plan 010, criterio 4): cada valor del índice, escrito como
// consulta por un formateador que NO usa el parser (ni searchindex.Parse*, ni
// query.Parse para armar el valor), tiene que casar con su recurso. Es un test
// de acuerdo entre la escritura y la lectura, no de corrección: el esperado
// es siempre «casa», y lo que comprueba es que Extract, Parse y Match
// entienden igual el mismo valor.
//
// Solo aplica a las formas que tienen un `eq` equivalente: un Period o un
// Timing (PrecisionNone), una cantidad con comparator o un Range, y una fecha
// con hora o minuto sin segundos (formas que FHIR no admite) no se pueden
// escribir como un valor de consulta que case por igualdad, y se cuentan como
// «sin forma de consulta». Necesita los packages (make check-packages).

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// rtQuery es una consulta escrita desde un valor del índice.
type rtQuery struct {
	mod, form, value string
}

// roundTripDate escribe un DateRange con la precisión con que se escribió el
// valor (R4 §3.1.1.4.7). ok es false si no hay forma: PrecisionNone (Period y
// Timing, con límites de precisiones distintas), hora y minuto (formas que
// FHIR no admite) y la fracción, que solo R5 admite en una consulta (ADR-008).
func roundTripDate(version string, d searchindex.DateRange) (string, bool) {
	t := d.Start.UTC()
	if d.OpenStart || d.OpenEnd || t.Year() < 1 || t.Year() > 9998 {
		return "", false
	}
	switch d.Precision {
	case searchindex.PrecisionYear:
		return dateText(t, "year"), true
	case searchindex.PrecisionMonth:
		return dateText(t, "month"), true
	case searchindex.PrecisionDay:
		return dateText(t, "day"), true
	case searchindex.PrecisionSecond:
		return dateText(t, "second"), true
	case searchindex.PrecisionMillisecond:
		if version != "R5" {
			return "", false
		}
		return fmt.Sprintf("%s.%03dZ", strings.TrimSuffix(dateText(t, "second"), "Z"), t.Nanosecond()/1_000_000), true
	}
	return "", false
}

// roundTripQueries escribe todas las consultas de un parámetro y cuenta las
// entradas que no tienen forma.
func roundTripQueries(version string, ix searchindex.Index, sp searchindex.SearchParameter) (qs []rtQuery, noForm int) {
	code := sp.Code
	switch sp.Type {
	case "token":
		for _, tk := range ix.Tokens[code] {
			switch {
			case tk.System != "" && tk.Code != "":
				qs = append(qs, rtQuery{"", "system|code", escQ(tk.System) + "|" + escQ(tk.Code)})
			case tk.System != "":
				qs = append(qs, rtQuery{"", "system|", escQ(tk.System) + "|"})
			case tk.Code != "":
				qs = append(qs, rtQuery{"", "code", escQ(tk.Code)})
			default:
				noForm++ // solo display o text: no hay código que escribir
			}
		}
	case "string":
		for _, s := range ix.Strings[code] {
			if oracleNormalize(s.Exact) == "" {
				noForm++
				continue
			}
			qs = append(qs, rtQuery{"", "text", escQ(s.Exact)}, rtQuery{":exact", "exact", escQ(s.Exact)})
		}
	case "uri":
		for _, u := range ix.URIs[code] {
			qs = append(qs, rtQuery{"", "uri", escQ(u)})
		}
	case "reference":
		for _, r := range ix.References[code] {
			switch {
			case (r.Kind == searchindex.KindRelative || r.Kind == searchindex.KindResource) && r.ID != "" && r.Type != "":
				text := r.Type + "/" + r.ID
				if r.Version != "" {
					text += "/_history/" + r.Version
				}
				qs = append(qs, rtQuery{"", "Type/id", text})
			case r.Kind == searchindex.KindAbsolute || r.Kind == searchindex.KindURN || r.Kind == searchindex.KindCanonical:
				text := escQ(r.URL)
				if r.Kind == searchindex.KindCanonical && r.Version != "" {
					text += "|" + escQ(r.Version)
				}
				if r.Fragment != "" {
					text += "#" + r.Fragment
				}
				qs = append(qs, rtQuery{"", "url", text})
			case r.IdentifierValue != "":
				text := escQ(r.IdentifierValue)
				if r.IdentifierSystem != "" {
					text = escQ(r.IdentifierSystem) + "|" + text
				}
				qs = append(qs, rtQuery{":identifier", "identifier", text})
			default:
				noForm++ // contained, solo display o sin forma legible
			}
		}
	case "date":
		for _, d := range ix.Dates[code] {
			if text, ok := roundTripDate(version, d); ok {
				qs = append(qs, rtQuery{"", "date", text})
			} else {
				noForm++
			}
		}
	case "number":
		for _, n := range ix.Numbers[code] {
			qs = append(qs, rtQuery{"", "number", decText(n.Value)})
		}
	case "quantity":
		for _, q := range ix.Quantities[code] {
			if q.Comparator != "" || q.Range {
				noForm++
				continue
			}
			text := decText(q.Value)
			qs = append(qs, rtQuery{"", "number", text})
			if q.System != "" && q.Code != "" {
				qs = append(qs, rtQuery{"", "number|system|code", text + "|" + escQ(q.System) + "|" + escQ(q.Code)})
			}
		}
	case "composite":
		for _, c := range ix.Composites[code] {
			parts := make([]string, len(c.Components))
			ok := true
			for i, vals := range c.Components {
				if len(vals) == 0 {
					ok = false
					break
				}
				if parts[i], _, ok = roundTripComponent(version, vals[0]); !ok {
					break
				}
			}
			if ok {
				qs = append(qs, rtQuery{"", "components", strings.Join(parts, "$")})
			} else {
				noForm++
			}
		}
	}
	return qs, noForm
}

// roundTripComponent escribe un valor de componente.
func roundTripComponent(version string, v searchindex.Value) (string, string, bool) {
	switch {
	case v.Token != nil:
		t := v.Token
		switch {
		case t.System != "" && t.Code != "":
			return escQ(t.System) + "|" + escQ(t.Code), "token", true
		case t.Code != "":
			return escQ(t.Code), "token", true
		}
	case v.String != nil:
		if oracleNormalize(v.String.Exact) != "" {
			return escQ(v.String.Exact), "string", true
		}
	case v.URI != nil:
		return escQ(*v.URI), "uri", true
	case v.Date != nil:
		if text, ok := roundTripDate(version, *v.Date); ok {
			return text, "date", true
		}
	case v.Number != nil:
		return decText(v.Number.Value), "number", true
	case v.Quantity != nil:
		q := v.Quantity
		if q.Comparator != "" || q.Range {
			return "", "", false
		}
		text := decText(q.Value)
		if q.System != "" && q.Code != "" {
			text += "|" + escQ(q.System) + "|" + escQ(q.Code)
		}
		return text, "quantity", true
	}
	return "", "", false
}

type roundTripStats struct {
	resources, entries, queries, noForm, indeterminate int
	byType                                             map[string]int
}

func TestRoundTrip(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			set, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			defs := &memoDefs{Definitions: set, byType: map[string][]searchindex.SearchParameter{}}
			x := newExtractor(t, v)
			st := &roundTripStats{byType: map[string]int{}}
			fails := 0
			now := query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))
			run := func(name, rt string, raw []byte) {
				res, err := x.Extract(rt, raw, nil)
				if err != nil {
					t.Errorf("%s: %v", name, err)
					return
				}
				st.resources++
				for _, sp := range defs.SearchParameters(rt) {
					if !slices.Contains(oracleTypes, sp.Type) || valuesOf(res.Index, sp.Code) == 0 {
						continue
					}
					st.entries += valuesOf(res.Index, sp.Code)
					qs, noForm := roundTripQueries(v.name, res.Index, sp)
					st.noForm += noForm
					incomplete := slices.ContainsFunc(res.Warnings, func(w searchindex.Warning) bool {
						return w.Param == sp.Code && w.Kind != searchindex.WarningNoValue && w.Kind != searchindex.WarningNote
					})
					for _, q := range qs {
						st.queries++
						st.byType[sp.Type]++
						params := []query.Param{{Key: sp.Code + q.mod, Value: q.value}}
						pq, err := query.Parse(defs, x.Unsupported(), rt, params, query.Location(time.UTC), now)
						if err != nil {
							if fails++; fails <= 30 {
								t.Errorf("%s %s %v (%s) does not parse: %v", name, rt, params, q.form, err)
							}
							continue
						}
						ok, err := query.Match(res, pq)
						switch {
						case errors.Is(err, query.ErrIndeterminate) && incomplete:
							st.indeterminate++
						case err != nil || !ok:
							if fails++; fails <= 30 {
								t.Errorf("%s %s %v (%s) does not match its own resource: %v, %v", name, rt, params, q.form, ok, err)
							}
						}
					}
				}
			}
			for _, src := range matchOracleSources(t, dir, v) {
				inputs := src.load()
				for _, in := range inputs {
					run(in.name, in.rt, in.raw)
				}
				inputs = nil
				runtime.GC()
			}
			types := make([]string, 0, len(st.byType))
			for k := range st.byType {
				types = append(types, k)
			}
			sort.Strings(types)
			var b strings.Builder
			for _, k := range types {
				fmt.Fprintf(&b, " %s=%d", k, st.byType[k])
			}
			t.Logf("%s: %d resources, %d index entries, %d queries (%d entries have no eq form, %d indeterminate with an incomplete warning); by type:%s",
				v.name, st.resources, st.entries, st.queries, st.noForm, st.indeterminate, b.String())
			for _, typ := range oracleTypes {
				if st.byType[typ] < 50 {
					t.Errorf("%s %s: only %d round-trip queries", v.name, typ, st.byType[typ])
				}
			}
		})
	}
}
