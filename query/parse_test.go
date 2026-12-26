package query_test

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// Los casos de Parse (plan 010, 010a). Cada uno cita la sección de la
// especificación de la que sale su esperado; ninguno sale de correr Parse.

type ver struct {
	name   string
	family string // R4 (también R4B) o R5
	defs   func() (*definitions.Set, error)
}

var vers = []ver{{"R4", "R4", definitions.R4}, {"R4B", "R4", definitions.R4B}, {"R5", "R5", definitions.R5}}

func eachVersion(t *testing.T, f func(t *testing.T, v ver, defs searchindex.Definitions)) {
	for _, v := range vers {
		t.Run(v.name, func(t *testing.T) {
			d, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			f(t, v, d)
		})
	}
}

func parse(t testing.TB, defs searchindex.Definitions, rt string, kv ...string) (query.Query, error) {
	t.Helper()
	var ps []query.Param
	for i := 0; i+1 < len(kv); i += 2 {
		ps = append(ps, query.Param{Key: kv[i], Value: kv[i+1]})
	}
	return query.Parse(defs, nil, rt, ps, query.Location(time.UTC), query.Now(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)))
}

func mustOne(t *testing.T, q query.Query, err error) query.Filter {
	t.Helper()
	if err != nil || len(q.Filters) != 1 {
		t.Fatalf("filters %d, err %v, errors %v", len(q.Filters), err, q.Errors)
	}
	return q.Filters[0]
}

// R4 search.html §3.1.1.4.7: «2015-08-12» es el día completo; el rango de la
// fecha sale de DateValue.Range (ADR-008), leída en la zona del tenant.
func TestParseDateInterval(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Patient", "birthdate", "ge2015-08-12,2016")
		f := mustOne(t, q, err)
		if len(f.Values) != 2 || f.Values[0].Prefix != "ge" || f.Values[1].Prefix != "" {
			t.Fatalf("values %+v", f.Values)
		}
		r := f.Values[0].Date.Range
		if !r.Start.Equal(time.Date(2015, 8, 12, 0, 0, 0, 0, time.UTC)) || !r.End.Equal(time.Date(2015, 8, 13, 0, 0, 0, 0, time.UTC)) || r.Precision != searchindex.PrecisionDay {
			t.Errorf("day range %+v", r)
		}
		y := f.Values[1].Date.Range
		if !y.Start.Equal(time.Date(2016, 1, 1, 0, 0, 0, 0, time.UTC)) || !y.End.Equal(time.Date(2017, 1, 1, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("year range %+v", y)
		}
		// El prefijo aplica solo al valor que lo lleva (R4 §3.1.1.4.5).
	})
}

// §3.1.1.4.7: sin zona, el valor se lee en la del tenant (ADR-008).
func TestParseDateUsesTenantZone(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skip(err)
	}
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: "2016-08-12"}}, query.Location(santiago))
		f := mustOne(t, q, err)
		r := f.Values[0].Date.Range
		// Santiago en agosto de 2016 es UTC-4: el día local empieza a las 04:00Z.
		if !r.Start.Equal(time.Date(2016, 8, 12, 4, 0, 0, 0, time.UTC)) {
			t.Errorf("range %v", r)
		}
	})
}

// ap sobre una fecha (ADR-011): cada límite se aleja el 10 % de su distancia a
// ahora (R4 §3.1.1.4.5: «ap ... approximately the same»).
func TestParseDateApprox(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		now := time.Date(2026, 1, 11, 0, 0, 0, 0, time.UTC)
		q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: "ap2026-01-01"}}, query.Location(time.UTC), query.Now(now))
		f := mustOne(t, q, err)
		a := f.Values[0].Date.Approx
		// Inicio 2026-01-01 está a 10 días de ahora: 1 día antes. Fin 2026-01-02, a 9 días: 21,6 h después.
		if !a.Start.Equal(time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("approx start %v", a.Start)
		}
		if !a.End.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).Add(21*time.Hour + 36*time.Minute)) {
			t.Errorf("approx end %v", a.End)
		}
	})
}

// ap con fechas lejanas (ADR-011): el cálculo no desborda time.Duration (unos
// 292 años). Ahora = 2026-01-01T00:00:00Z.
//
// ap2500: el rango es [2500-01-01, 2501-01-01). Inicio: 14 958 000 000 s
// (173 125 días) de ahora, 10 % = 1 495 800 000 s = 17 312,5 días: 2452-08-07
// 12:00. Fin: 14 989 536 000 s (173 490 días), 10 % = 1 498 953 600 s =
// 17 349 días: 2548-07-02 00:00.
//
// ap0100: el rango es [0100-01-01, 0101-01-01). Inicio: 60 778 684 800 s hacia
// atrás (703 456 días), 10 % = 6 077 868 480 s: 0093-05-28 a.C. (año -93) 07:12.
// Fin: 60 747 148 800 s (703 091 días), 10 % = 6 074 714 880 s: 0293-07-02 04:48.
func TestParseDateApproxFarDates(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		in         string
		start, end time.Time
	}{
		{"ap2500", time.Date(2452, 8, 7, 12, 0, 0, 0, time.UTC), time.Date(2548, 7, 2, 0, 0, 0, 0, time.UTC)},
		{"ap0100", time.Date(-93, 5, 28, 7, 12, 0, 0, time.UTC), time.Date(293, 7, 2, 4, 48, 0, 0, time.UTC)},
	}
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range cases {
			q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: c.in}}, query.Location(time.UTC), query.Now(now))
			a := mustOne(t, q, err).Values[0].Date.Approx
			if !a.Start.Equal(c.start) || !a.End.Equal(c.end) {
				t.Errorf("%s: [%v, %v), want [%v, %v)", c.in, a.Start, a.End, c.start, c.end)
			}
		}
	})
}

// El intervalo de ap nunca se invierte: Start < End para cualquier año.
func TestParseDateApproxNeverInverts(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for y := 1; y <= 9999; y += 37 {
			q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: fmt.Sprintf("ap%04d", y)}}, query.Location(time.UTC), query.Now(now))
			f := mustOne(t, q, err)
			a, r := f.Values[0].Date.Approx, f.Values[0].Date.Range
			if !a.Start.Before(a.End) || a.Start.After(r.Start) || a.End.Before(r.End) {
				t.Fatalf("year %d: approx [%v, %v) vs range [%v, %v)", y, a.Start, a.End, r.Start, r.End)
			}
		}
		for _, y := range []int{1, 9999} {
			q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: fmt.Sprintf("ap%04d", y)}}, query.Location(time.UTC), query.Now(now))
			a := mustOne(t, q, err).Values[0].Date.Approx
			if !a.Start.Before(a.End) {
				t.Errorf("year %d: [%v, %v)", y, a.Start, a.End)
			}
		}
	})
}

// §3.1.1.4.7: «the minutes SHALL be present if an hour is present»; los días
// que no existen en la zona se rechazan en Parse (ADR-008), y Match no los ve.
func TestParseDateErrors(t *testing.T) {
	apia, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Skip(err)
	}
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, bad := range []string{"2015-08-12T10", "2015-02-30", "2015-8-1", "x", "ge", "2015-08-12T10:00:00.5Z,2015"} {
			q, err := parse(t, defs, "Patient", "birthdate", bad)
			if !errors.Is(err, query.ErrInvalidValue) || len(q.Errors) != 1 {
				if strings.Contains(bad, ".5Z") {
					continue // R5 admite la fracción; se cubre aparte
				}
				t.Errorf("%q: %v", bad, err)
			}
		}
		// Pacific/Apia no tuvo el 30-12-2011.
		q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: "2011-12-30"}}, query.Location(apia))
		if !errors.Is(err, searchindex.ErrNoLocalDay) || len(q.Filters) != 0 {
			t.Errorf("non-existent day: %v", err)
		}
	})
}

// R4 §3.1.1.4.7 no trata las fracciones de segundo; R5 las admite.
func TestParseDateFractionByVersion(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Patient", "birthdate", "2013-01-14T10:00:05.250Z")
		if v.family == "R5" {
			f := mustOne(t, q, err)
			r := f.Values[0].Date.Range
			if r.End.Sub(r.Start) != time.Millisecond {
				t.Errorf("range %v", r)
			}
			return
		}
		if !errors.Is(err, query.ErrInvalidValue) {
			t.Errorf("err %v", err)
		}
	})
}

// §3.1.1.4.6: el rango implícito de un número; 1e2 por versión.
func TestParseNumber(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "RiskAssessment", "probability", "gt100,1e2,ap2.0")
		f := mustOne(t, q, err)
		n := f.Values[0].Number
		if f.Values[0].Prefix != "gt" || n.Low.String() != "99.5" || n.High.String() != "100.5" {
			t.Errorf("gt100: %+v", n)
		}
		e := f.Values[1].Number
		want := [2]string{"95", "105"}
		if v.family == "R5" {
			want = [2]string{"50", "150"}
		}
		if e.Low.String() != want[0] || e.High.String() != want[1] {
			t.Errorf("1e2: [%s, %s), want %v", e.Low, e.High, want)
		}
		ap := f.Values[2].Number
		if ap.ApproxLow.String() != "1.8" || ap.ApproxHigh.String() != "2.2" {
			t.Errorf("ap2.0: [%s, %s]", ap.ApproxLow, ap.ApproxHigh)
		}
	})
}

// §3.1.1.4.11: [number]|[system]|[code] y number||code.
func TestParseQuantity(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "value-quantity", "5.4|http://unitsofmeasure.org|mg,le5.4||mg,6")
		f := mustOne(t, q, err)
		a, b, c := f.Values[0].Quantity, f.Values[1].Quantity, f.Values[2].Quantity
		if a.System != "http://unitsofmeasure.org" || a.Code != "mg" || !a.HasSystem {
			t.Errorf("a %+v", a)
		}
		if f.Values[1].Prefix != "le" || b.HasSystem || !b.HasCode || b.Code != "mg" {
			t.Errorf("b %+v", b)
		}
		if c.HasSystem || c.HasCode {
			t.Errorf("c %+v", c)
		}
	})
}

// §3.1.1.4.7 y R5 §3.2.1.5.6: «Z», «-00:00», «+00:00» y los desfases hasta
// ±14:00 se leen como instantes; un desfase sobre una fecha sin hora no existe.
func TestParseDateOffsets(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for suffix, shift := range map[string]time.Duration{"Z": 0, "-00:00": 0, "+00:00": 0, "+14:00": -14 * time.Hour, "-14:00": 14 * time.Hour} {
			q, err := parse(t, defs, "Patient", "birthdate", "2026-01-01T00:00:00"+suffix)
			d := mustOne(t, q, err).Values[0].Date
			want := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(shift)
			if !d.Range.Start.Equal(want) || !d.Range.End.Equal(want.Add(time.Second)) {
				t.Errorf("%s: %+v", suffix, d.Range)
			}
		}
		for _, raw := range []string{"2026+14:00", "2026-01+14:00", "2026-01-01+14:00", "2026-01-01-00:00", "2026-01-01T00:00-00:99"} {
			if _, err := parse(t, defs, "Patient", "birthdate", raw); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("%s: %v", raw, err)
			}
		}
	})
}

// ap sobre un instante igual a ahora: la distancia al inicio es 0 y la del fin
// es 1 s (precisión de segundo), así que el 10 % solo mueve el fin (ADR-011).
func TestParseDateApproxAtNow(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: "ap2026-01-01T00:00:00Z"}}, query.Now(now))
		d := mustOne(t, q, err).Values[0].Date
		if !d.Approx.Start.Equal(now) || !d.Approx.End.Equal(now.Add(1100*time.Millisecond)) {
			t.Errorf("ap at now: %+v", d.Approx)
		}
	})
}

// ap sobre una cantidad (ADR-011): el 10 % del número a cada lado, con el
// sistema y el código intactos; exacto con exponentes chicos y con negativos.
func TestParseQuantityApprox(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range []struct{ raw, lo, hi, sys, code string }{
			{"ap-1e-17|http://unitsofmeasure.org|mg", "-0.000000000000000011", "-0.000000000000000009", "http://unitsofmeasure.org", "mg"},
			{"ap1e-17||mg", "0.000000000000000009", "0.000000000000000011", "", "mg"},
			{"ap-50", "-55", "-45", "", ""},
			{"ap0", "0", "0", "", ""},
			{"ap100", "90", "110", "", ""},
		} {
			q, err := parse(t, defs, "Observation", "value-quantity", c.raw)
			v := mustOne(t, q, err).Values[0]
			if v.Prefix != "ap" || v.Quantity.System != c.sys || v.Quantity.Code != c.code {
				t.Errorf("%s: %+v", c.raw, v)
			}
			n := v.Quantity.Approx
			if n.ApproxLow.String() != c.lo || n.ApproxHigh.String() != c.hi {
				t.Errorf("%s: [%s,%s]", c.raw, n.ApproxLow, n.ApproxHigh)
			}
		}
	})
}

// §3.1.1.4.10: code, system|code, |code y system| (token), con escapes (§3.1.1.7).
func TestParseToken(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "code", `http://loinc.org|1234-5,|abc,http://x.org|,plain,a\,b`)
		f := mustOne(t, q, err)
		want := []searchindex.TokenValue{
			{System: "http://loinc.org", Code: "1234-5", HasSystem: true, HasCode: true},
			{Code: "abc", HasSystem: true, HasCode: true},
			{System: "http://x.org", HasSystem: true},
			{Code: "plain", HasCode: true},
			{Code: "a,b", HasCode: true},
		}
		if len(f.Values) != len(want) {
			t.Fatalf("%d values", len(f.Values))
		}
		for i, w := range want {
			if *f.Values[i].Token != w {
				t.Errorf("value %d: %+v, want %+v", i, *f.Values[i].Token, w)
			}
		}
	})
}

// §3.1.1.4.10: `code:text=headache` busca el texto; el valor se normaliza como
// el índice (§3.1.1.4.8: sin distinguir mayúsculas ni acentos).
func TestParseTokenText(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Condition", "code:text", "Headache")
		f := mustOne(t, q, err)
		if f.Modifier != "text" || f.Values[0].String.Text != "Headache" || f.Values[0].String.Normalized != "headache" {
			t.Errorf("%+v", f)
		}
	})
}

// §3.1.1.4.8: string por defecto, :exact y :contains.
func TestParseString(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, mod := range []string{"", ":exact", ":contains"} {
			q, err := parse(t, defs, "Patient", "family"+mod, "Éxito")
			f := mustOne(t, q, err)
			if f.Values[0].String.Normalized != "exito" || f.Values[0].String.Text != "Éxito" {
				t.Errorf("%s: %+v", mod, f.Values[0].String)
			}
		}
	})
}

// §3.1.1.4.12: [id], [type]/[id], URL absoluta; :[type] solo con el id; :identifier.
func TestParseReference(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "subject", "123,Patient/456,http://other.org/fhir/Patient/9")
		f := mustOne(t, q, err)
		if !f.Values[0].Reference.IDOnly || f.Values[1].Reference.Reference.Type != "Patient" || f.Values[2].Reference.Reference.Kind != searchindex.KindAbsolute {
			t.Errorf("%+v", f.Values)
		}
		// subject:Patient=123 conserva el tipo: Match restringe a Patient (06 §2.2).
		q, err = parse(t, defs, "Observation", "subject:Patient", "123")
		f = mustOne(t, q, err)
		if !f.TypeModifier || f.Modifier != "Patient" || !f.Values[0].Reference.IDOnly {
			t.Errorf("%+v", f)
		}
		q, err = parse(t, defs, "Observation", "subject:identifier", "http://hospital.org|MRN1")
		f = mustOne(t, q, err)
		if f.Values[0].Token.System != "http://hospital.org" || f.Values[0].Token.Code != "MRN1" {
			t.Errorf("%+v", f.Values[0].Token)
		}
	})
}

// §3.1.1.4.13 (R4) y §3.2.1.6.2 (R5): questionnaire:below sin versión es del
// 010; con una versión, también (011b, D6); una jerarquía circular, todavía
// un error tipado (fase C, ADR-010).
func TestParseBelowCanonical(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "QuestionnaireResponse", "questionnaire:below", "http://example.org/Questionnaire/q1")
		f := mustOne(t, q, err)
		if f.Values[0].Reference.Reference.URL != "http://example.org/Questionnaire/q1" {
			t.Errorf("%+v", f.Values[0])
		}
		q, err = parse(t, defs, "QuestionnaireResponse", "questionnaire:below", "http://example.org/Questionnaire/q1|1")
		f = mustOne(t, q, err)
		if r := f.Values[0].Reference.Reference; r.URL != "http://example.org/Questionnaire/q1" || r.Version != "1" {
			t.Errorf("partial version: %+v", r)
		}
		_, err = parse(t, defs, "QuestionnaireResponse", "questionnaire:below", "q1")
		if !errors.Is(err, query.ErrInvalidModifier) {
			t.Errorf("Questionnaire is not a hierarchy: %v", err)
		}
	})
}

// §3.1.1.4.17: los componentes separados por $, cada uno con el tipo de su
// SearchParameter y con prefijo donde el tipo lo admite (el ejemplo es el de
// la especificación: code-value-quantity).
func TestParseComposite(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		q, err := parse(t, defs, "Observation", "code-value-quantity", "http://loinc.org|12907-2$ge150|http://unitsofmeasure.org|mmol/L")
		f := mustOne(t, q, err)
		c := f.Values[0].Components
		if len(c) != 2 || c[0].Token.Code != "12907-2" || c[1].Prefix != "ge" || c[1].Quantity.Code != "mmol/L" {
			t.Errorf("%+v", c)
		}
		for _, bad := range []string{"a", "a$b$c", "http://loinc.org|1$xx"} {
			if _, err := parse(t, defs, "Observation", "code-value-quantity", bad); err == nil {
				t.Errorf("%q: %v", bad, err)
			}
		}
		// Sin modificadores (§3.1.1.4.17).
		if _, err := parse(t, defs, "Observation", "code-value-quantity:missing", "true"); !errors.Is(err, query.ErrInvalidModifier) {
			t.Errorf("composite :missing: %v", err)
		}
	})
}

// §3.1.1.4.18: :missing toma true o false; otro valor no se lee como false (06 §2.2).
func TestParseMissing(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for val, want := range map[string]bool{"true": true, "false": false} {
			q, err := parse(t, defs, "Patient", "birthdate:missing", val)
			f := mustOne(t, q, err)
			if f.Missing == nil || *f.Missing != want || len(f.Values) != 0 {
				t.Errorf("%s: %+v", val, f)
			}
		}
		for _, bad := range []string{"bogus", "", "TRUE", "true,false", "1"} {
			if _, err := parse(t, defs, "Patient", "birthdate:missing", bad); !errors.Is(err, query.ErrInvalidMissing) {
				t.Errorf("%q: %v", bad, err)
			}
		}
	})
}

// §3.1.1.7: las secuencias de escape ilegales son un error del cliente.
func TestParseEscapes(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, bad := range []string{`xx\xx`, `abc\`} {
			if _, err := parse(t, defs, "Patient", "family", bad); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("%q: %v", bad, err)
			}
		}
		q, err := parse(t, defs, "Patient", "family", `a\,b,c\$d\\e`)
		f := mustOne(t, q, err)
		if f.Values[0].String.Text != "a,b" || f.Values[1].String.Text != `c$d\e` {
			t.Errorf("%+v %+v", f.Values[0].String, f.Values[1].String)
		}
	})
}

// D4: cada clave termina en un filtro, en Unknown o en un error, y Parse las
// procesa todas aunque alguna falle.
func TestParseKeyDestinations(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		kv := []string{
			"family", "Smith", // filtro
			"nonexistent", "x", // unknown
			"birthdate:missing", "bogus", // error
			"name", "a",
			"general-practitioner.name", "x", // cadena (011a)
			"_has:Observation:patient:code", "x", // _has (011a)
			"_count", "10", // control
			"_sort", "family", // fase B: queda en Sort
			"gender:bogus", "male", // modificador
			"birthdate", "zz2020", // prefijo/valor
			"family", "Jones", // AND: un segundo filtro
		}
		q, err := parse(t, defs, "Patient", kv...)
		if err == nil {
			t.Fatal("no error")
		}
		n := len(kv) / 2
		seen := map[int]string{}
		for _, f := range q.Filters {
			seen[f.Pos] += "f"
		}
		for _, u := range q.Unknown {
			seen[u.Pos] += "u"
		}
		for _, e := range q.Errors {
			seen[e.Pos] += "e"
		}
		if len(seen)+controlCount(q) != n {
			t.Fatalf("%d of %d keys accounted for: %v", len(seen)+controlCount(q), n, seen)
		}
		for pos, s := range seen {
			if len(s) != 1 {
				t.Errorf("key %d in several places: %s", pos, s)
			}
		}
		// La cadena y el _has son filtros desde la 011a (ADR-012).
		if len(q.Filters) != 5 || len(q.Unknown) != 1 || len(q.Errors) != 3 || len(q.Control) != 1 || len(q.Sort) != 1 {
			t.Errorf("filters %d unknown %d errors %d control %d", len(q.Filters), len(q.Unknown), len(q.Errors), len(q.Control))
		}
		if q.Unknown[0].Code != "nonexistent" || q.Unknown[0].Value != "x" {
			t.Errorf("unknown %+v", q.Unknown[0])
		}
		// El error es el Join de los de cada clave (errors.Is los ve a todos).
		for _, want := range []error{query.ErrInvalidMissing, query.ErrInvalidModifier, query.ErrInvalidPrefix} {
			if !errors.Is(err, want) {
				t.Errorf("joined error does not wrap %v", want)
			}
		}
		for _, e := range q.Errors {
			var ke query.KeyError
			if !errors.As(e, &ke) || ke.Key != kv[ke.Pos*2] {
				t.Errorf("error %v is not a KeyError of its key", e)
			}
		}
	})
}

// D4: los códigos con definiciones en conflicto sin resolver son
// ErrAmbiguous, no desconocidos; un parámetro que el extractor no indexa es un
// error tipado.
func TestParseAmbiguousAndUnsupported(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		amb := conflictDefs{Definitions: defs}
		q, err := parse(t, amb, "Patient", "family", "x", "ghost", "y")
		if !errors.Is(err, query.ErrAmbiguous) || len(q.Unknown) != 1 || q.Unknown[0].Code != "ghost" {
			t.Errorf("ambiguous: %v %+v", err, q.Unknown)
		}
		// Un parámetro en Unsupported del extractor.
		un := []searchindex.Unsupported{{Param: "family", URL: paramURL(defs, "Patient", "family"), ParamType: "string", Reason: "test"}}
		_, err = query.Parse(defs, un, "Patient", []query.Param{{Key: "family", Value: "x"}})
		if !errors.Is(err, query.ErrUnsupportedParameter) {
			t.Errorf("unsupported: %v", err)
		}
		// Un valor de un tipo no admitido no es un problema del parámetro entero.
		un[0].ValueType = "Foo"
		if _, err := query.Parse(defs, un, "Patient", []query.Param{{Key: "family", Value: "x"}}); err != nil {
			t.Errorf("value-level unsupported: %v", err)
		}
		// Sin expression (_filter). near es del 011b (near_spec_test.go).
		for _, c := range []struct{ rt, key string }{{"Patient", "_filter"}} {
			// _filter tiene varias definiciones en R4B y R5: sin resolver es ambiguo.
			if _, err := parse(t, defs, c.rt, c.key, "x"); !errors.Is(err, query.ErrUnsupportedParameter) && !errors.Is(err, query.ErrAmbiguous) {
				t.Errorf("%s: %v", c.key, err)
			}
		}
	})
}

// conflictDefs hace de «ghost» un código con definiciones en conflicto sin
// resolver y quita «family» de la lista, como Definitions.SearchParameters.
type conflictDefs struct{ searchindex.Definitions }

func (c conflictDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range c.Definitions.SearchParameters(rt) {
		if sp.Code != "family" {
			out = append(out, sp)
		}
	}
	return out
}

func (c conflictDefs) Conflicts() []searchindex.Conflict {
	return []searchindex.Conflict{{ResourceType: "Patient", Code: "family", URLs: []string{"a", "b"}, Rule: searchindex.ConflictUnresolved}}
}

func paramURL(defs searchindex.Definitions, rt, code string) string {
	for _, sp := range defs.SearchParameters(rt) {
		if sp.Code == code {
			return sp.URL
		}
	}
	return ""
}

// D6 (ADR-011): el comparator del parámetro restringe los prefijos; si falta,
// no hay ninguno. Con las definiciones de un package real todo parámetro de
// fecha, número y cantidad lleva los nueve (plan 010 §1.3).
func TestParsePrefixesFromComparator(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, p := range searchindex.Prefixes {
			if _, err := parse(t, defs, "Patient", "birthdate", p+"2020"); err != nil {
				t.Errorf("prefix %s: %v", p, err)
			}
		}
		for _, bad := range []string{"xx2020", "zz5", "GE2020"} {
			if _, err := parse(t, defs, "Patient", "birthdate", bad); err == nil {
				t.Errorf("%q accepted", bad)
			}
		}
		// Un prefijo en un parámetro de otro tipo es parte del valor: string «ge»…
		q, err := parse(t, defs, "Patient", "family", "gerard")
		if f := mustOne(t, q, err); f.Values[0].String.Text != "gerard" {
			t.Errorf("%+v", f.Values[0])
		}
	})
}

// stubDefs reduce Definitions a un parámetro con el comparator que se pida.
type stubDefs struct {
	searchindex.Definitions
	sp searchindex.SearchParameter
}

func (s stubDefs) SearchParameters(string) []searchindex.SearchParameter {
	return []searchindex.SearchParameter{s.sp}
}
func (s stubDefs) Conflicts() []searchindex.Conflict { return nil }

func TestParseComparatorRestrictsAndAbsentMeansNone(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, base searchindex.Definitions) {
		mk := func(cmp []string) searchindex.Definitions {
			return stubDefs{Definitions: base, sp: searchindex.SearchParameter{URL: "http://example.org/sp", Code: "when", Type: "date", Expression: "Patient.birthDate", Base: []string{"Patient"}, Comparator: cmp}}
		}
		// «If no comparators are listed, clients should not expect servers to
		// support any comparators»: sin comparator, solo la igualdad implícita.
		d := mk(nil)
		if _, err := parse(t, d, "Patient", "when", "2020"); err != nil {
			t.Errorf("implicit eq: %v", err)
		}
		for _, p := range searchindex.Prefixes {
			if _, err := parse(t, d, "Patient", "when", p+"2020"); !errors.Is(err, query.ErrInvalidPrefix) {
				t.Errorf("no comparator, prefix %s: %v", p, err)
			}
		}
		// Con comparator [gt, lt] solo esos dos.
		d = mk([]string{"gt", "lt"})
		for _, p := range searchindex.Prefixes {
			_, err := parse(t, d, "Patient", "when", p+"2020")
			ok := p == "gt" || p == "lt"
			if ok != (err == nil) || (!ok && !errors.Is(err, query.ErrInvalidPrefix)) {
				t.Errorf("comparator [gt lt], prefix %s: %v", p, err)
			}
		}
		// Un comparator vacío es «ninguno», no «todos» (mutación del plan).
		d = mk([]string{})
		if _, err := parse(t, d, "Patient", "when", "ge2020"); !errors.Is(err, query.ErrInvalidPrefix) {
			t.Errorf("empty comparator: %v", err)
		}
	})
}

// R4 §3.1.1.4.4: «Servers must reject requests with modifiers they don't
// support». Un modificador que no es de ese tipo es ErrInvalidModifier.
func TestParseModifierErrors(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range []struct{ rt, key string }{
			{"Patient", "birthdate:exact"}, {"Patient", "family:not"}, {"Patient", "gender:contains"}, {"Observation", "subject:Foo"},
			{"Observation", "value-quantity:not"}, {"RiskAssessment", "probability:text"},
		} {
			if _, err := parse(t, defs, c.rt, c.key, "x"); !errors.Is(err, query.ErrInvalidModifier) {
				t.Errorf("%s: %v", c.key, err)
			}
		}
	})
}

// El OR dividido en dos consultas da los mismos valores (metamórfico).
func TestParseORSplitIsEquivalent(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		whole, err := parse(t, defs, "Observation", "code", "a|1,b|2,c")
		if err != nil {
			t.Fatal(err)
		}
		var parts []query.Value
		for _, v := range []string{"a|1", "b|2", "c"} {
			q, err := parse(t, defs, "Observation", "code", v)
			if err != nil {
				t.Fatal(err)
			}
			parts = append(parts, q.Filters[0].Values...)
		}
		if !reflect.DeepEqual(whole.Filters[0].Values, parts) {
			t.Errorf("OR %+v\nsplit %+v", whole.Filters[0].Values, parts)
		}
	})
}

// El orden de los parámetros no cambia lo que cada uno produce (metamórfico).
func TestParseOrderDoesNotChangeFilters(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		kv := [][2]string{{"family", "a"}, {"birthdate", "gt2020"}, {"gender", "male"}, {"name:exact", "Ana"}}
		byKey := func(kv [][2]string) map[string]query.Filter {
			var flat []string
			for _, p := range kv {
				flat = append(flat, p[0], p[1])
			}
			q, err := parse(t, defs, "Patient", flat...)
			if err != nil {
				t.Fatal(err)
			}
			m := map[string]query.Filter{}
			for _, f := range q.Filters {
				f.Pos = 0
				m[f.Key] = f
			}
			return m
		}
		a := byKey(kv)
		rev := slicesReverse(kv)
		if !reflect.DeepEqual(a, byKey(rev)) {
			t.Error("reordering the parameters changed the filters")
		}
	})
}

func slicesReverse[T any](s []T) []T {
	out := make([]T, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}

// Escapar un valor y leerlo de vuelta da el mismo valor (metamórfico, §3.1.1.7).
func TestParseEscapeRoundTrip(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, v := range []string{"plain", "a,b", "a$b", `a\b`, "a|b", ",,,", `\`, "x|y,z$w"} {
			q, err := parse(t, defs, "Patient", "family", escapeValue(v))
			f := mustOne(t, q, err)
			if len(f.Values) != 1 || f.Values[0].String.Text != v {
				t.Errorf("%q: %+v", v, f.Values)
			}
		}
	})
}

func escapeValue(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`$,|\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// R4 y R4B dan lo mismo donde la especificación no cambió (metamórfico), salvo
// el dato por versión.
func TestParseR4AndR4BAgree(t *testing.T) {
	r4, _ := definitions.R4()
	r4b, _ := definitions.R4B()
	for _, kv := range [][]string{
		{"birthdate", "ge2020-01-01,lt2021"}, {"family:contains", "x"}, {"gender", "http://hl7.org/fhir/administrative-gender|male"}, {"identifier:of-type", "s|c|v"},
		{"general-practitioner:Practitioner", "9"}, {"link:missing", "true"},
	} {
		a, errA := parse(t, r4, "Patient", kv...)
		b, errB := parse(t, r4b, "Patient", kv...)
		if (errA == nil) != (errB == nil) || !reflect.DeepEqual(valuesOf(a), valuesOf(b)) {
			t.Errorf("%v: R4 %v / R4B %v", kv, errA, errB)
		}
	}
}

func valuesOf(q query.Query) [][]query.Value {
	var out [][]query.Value
	for _, f := range q.Filters {
		out = append(out, f.Values)
	}
	return out
}

// R5 search.html §3.2.1.5.5: los modificadores de R5 no valen en R4 y al revés
// (los TU).
func TestParseR5OnlyModifiers(t *testing.T) {
	r4, _ := definitions.R4()
	r5, _ := definitions.R5()
	for _, c := range []struct{ rt, key string }{{"Observation", "code:code-text"}, {"Observation", "subject:text"}} {
		if _, err := parse(t, r4, c.rt, c.key, "x"); !errors.Is(err, query.ErrInvalidModifier) {
			t.Errorf("R4 %s: %v", c.key, err)
		}
		if _, err := parse(t, r5, c.rt, c.key, "x"); err != nil {
			t.Errorf("R5 %s: %v", c.key, err)
		}
	}
	// uri :contains es de R5.
	if _, err := parse(t, r4, "ValueSet", "url:contains", "x"); !errors.Is(err, query.ErrInvalidModifier) {
		t.Errorf("R4 url:contains: %v", err)
	}
	if _, err := parse(t, r5, "ValueSet", "url:contains", "x"); err != nil {
		t.Errorf("R5 url:contains: %v", err)
	}
}

func ExampleParse() {
	defs, _ := definitions.R4()
	q, err := query.Parse(defs, nil, "Patient", []query.Param{{Key: "birthdate", Value: "ge2015"}, {Key: "family:exact", Value: "Smith"}})
	fmt.Println(len(q.Filters), err)
	var keys []string
	for _, f := range q.Filters {
		keys = append(keys, f.Key)
	}
	sort.Strings(keys)
	fmt.Println(keys)
	// Output:
	// 2 <nil>
	// [birthdate family:exact]
}

// La opción Base guarda las URL base sin la barra final: con ellas Match decide
// que una referencia absoluta bajo la base equivale a la relativa (R4
// §3.1.1.4.12, R5 §3.2.1.5.11; plan 010, D8). Sin la opción, Base queda vacía.
func TestParseBase(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		ps := []query.Param{{Key: "subject", Value: "Patient/1"}}
		q, err := query.Parse(defs, nil, "Observation", ps, query.Base("http://a.example/fhir/", "http://b.example/fhir"))
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"http://a.example/fhir", "http://b.example/fhir"}; !reflect.DeepEqual(q.Base, want) {
			t.Errorf("base %q, want %q", q.Base, want)
		}
		q, err = query.Parse(defs, nil, "Observation", ps)
		if err != nil {
			t.Fatal(err)
		}
		if len(q.Base) != 0 {
			t.Errorf("base without the option: %q", q.Base)
		}
	})
}
