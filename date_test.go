package searchindex_test

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
)

// Casos escritos a mano del plan 002 §4.1. Los límites esperados se calculan
// a mano desde la regla de R4 search.html §3.1.1.4.7 (R5 §3.2.1.5.8, mismo
// texto), datatypes.html y la ADR-008, no ejecutando el extractor.

// at lee un instante esperado escrito en RFC 3339.
func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone %s unavailable: %v", name, err)
	}
	return loc
}

func closed(start, end time.Time, p searchindex.Precision) searchindex.DateRange {
	return searchindex.DateRange{Start: start, End: end, Precision: p}
}

type dateCase struct {
	name  string
	res   string
	param string
	loc   *time.Location
	want  []searchindex.DateRange
	// warns son los Reason exactos de las advertencias del parámetro, en
	// cualquier orden; vacío exige que no tenga ninguna.
	warns []string
}

// Los motivos de las advertencias de la ADR-008, copiados a propósito: son
// parte del contrato y el dorado los cuenta.
const (
	wantUnparseable   = "unparseable date value"
	wantInvalidForm   = "date value not valid for its type (ADR-008)"
	wantNoZone        = "dateTime with a time but no time zone, read in the call's zone"
	wantNoLocalTime   = "local time does not exist in the call's zone"
	wantNoLocalDay    = "day does not exist in the call's zone"
	wantZoneData      = "Go time zone data gives no bounds for this day (golang/go#81583)"
	wantPeriodNoBound = "Period without start or end"
	wantPeriodInverse = "Period ends before it starts"
	wantTimingNoBound = "Timing has no absolute bounds"
)

func extractIn(t *testing.T, e *searchindex.Extractor, resource string, loc *time.Location) searchindex.Result {
	t.Helper()
	rt := resource[strings.Index(resource, `"resourceType":"`)+16:]
	rt = rt[:strings.Index(rt, `"`)]
	res, err := e.Extract(rt, []byte(resource), loc)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	return res
}

func checkDates(t *testing.T, e *searchindex.Extractor, c dateCase) {
	t.Helper()
	param := c.param
	if param == "" {
		param = "date"
	}
	r := extractIn(t, e, c.res, c.loc)
	got := r.Index.Dates[param]
	if len(got) != len(c.want) {
		t.Fatalf("%s: %d ranges %v, want %d %v (warnings %v)", c.name, len(got), got, len(c.want), c.want, r.Warnings)
	}
	for i, w := range c.want {
		g := got[i]
		if !g.Start.Equal(w.Start) || !g.End.Equal(w.End) || g.OpenStart != w.OpenStart || g.OpenEnd != w.OpenEnd || g.Precision != w.Precision {
			t.Errorf("%s: range %d = %s, want %s", c.name, i, show(g), show(w))
		}
		for _, b := range []time.Time{g.Start, g.End} {
			if b.Location() != time.UTC {
				t.Errorf("%s: bound %s is not in UTC", c.name, b)
			}
		}
		// Un límite abierto es el valor cero; lo contrario no vale: el
		// 0001-01-01T00:00:00Z cerrado también es el valor cero de time.Time.
		if (g.OpenStart && !g.Start.IsZero()) || (g.OpenEnd && !g.End.IsZero()) {
			t.Errorf("%s: an open bound must be the zero time: %s", c.name, show(g))
		}
	}
	var warnings []string
	for _, w := range r.Warnings {
		if w.Param == param {
			warnings = append(warnings, w.Reason)
		}
	}
	want := append([]string(nil), c.warns...)
	sort.Strings(warnings)
	sort.Strings(want)
	if !slices.Equal(warnings, want) {
		t.Errorf("%s: warnings %q, want %q", c.name, warnings, want)
	}
}

func show(d searchindex.DateRange) string {
	b := func(t time.Time, open bool) string {
		if open {
			return "open"
		}
		return t.UTC().Format(time.RFC3339Nano)
	}
	return "[" + b(d.Start, d.OpenStart) + ", " + b(d.End, d.OpenEnd) + ") " + d.Precision.String()
}

func obs(field, value string) string {
	return `{"resourceType":"Observation","` + field + `":` + value + `}`
}

func runDateCases(t *testing.T, cases func(t *testing.T) []dateCase) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, c := range cases(t) {
			checkDates(t, e, c)
		}
	})
}

// --- date y dateTime: el intervalo de su precisión ----------------------

// R4 search.html §3.1.1.4.7: «the search parameter is interpreted as an
// interval… the date 2013-01-10 covers the whole day» y el valor del recurso
// también tiene precisión implícita. Sin zona, en loc (UTC si es nil).
func TestDatePrecisionIntervals(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		y := searchindex.PrecisionYear
		return []dateCase{
			{name: "spec example day", res: obs("effectiveDateTime", `"2013-01-10"`),
				want: []searchindex.DateRange{closed(at(t, "2013-01-10T00:00:00Z"), at(t, "2013-01-11T00:00:00Z"), searchindex.PrecisionDay)}},
			{name: "year", res: obs("effectiveDateTime", `"2013"`),
				want: []searchindex.DateRange{closed(at(t, "2013-01-01T00:00:00Z"), at(t, "2014-01-01T00:00:00Z"), y)}},
			{name: "month", res: obs("effectiveDateTime", `"2013-02"`),
				want: []searchindex.DateRange{closed(at(t, "2013-02-01T00:00:00Z"), at(t, "2013-03-01T00:00:00Z"), searchindex.PrecisionMonth)}},
			{name: "leap February", res: obs("effectiveDateTime", `"2024-02"`),
				want: []searchindex.DateRange{closed(at(t, "2024-02-01T00:00:00Z"), at(t, "2024-03-01T00:00:00Z"), searchindex.PrecisionMonth)}},
			{name: "date type", res: `{"resourceType":"Patient","birthDate":"1976-02-05"}`, param: "birthdate",
				want: []searchindex.DateRange{closed(at(t, "1976-02-05T00:00:00Z"), at(t, "1976-02-06T00:00:00Z"), searchindex.PrecisionDay)}},
			{name: "date type year", res: `{"resourceType":"Patient","birthDate":"1976"}`, param: "birthdate",
				want: []searchindex.DateRange{closed(at(t, "1976-01-01T00:00:00Z"), at(t, "1977-01-01T00:00:00Z"), y)}},
			// Año 0001: el menor que admite la regex de date y dateTime.
			{name: "year 0001", res: obs("effectiveDateTime", `"0001"`),
				want: []searchindex.DateRange{closed(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2, 1, 1, 0, 0, 0, 0, time.UTC), y)}},
			{name: "year 9999", res: obs("effectiveDateTime", `"9999"`),
				want: []searchindex.DateRange{closed(time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), y)}},
		}
	})
}

// Con hora: el segundo escrito, o el milisegundo si hay fracción (FHIRPath N1
// llega al milisegundo; R5 §3.2.1.5.8: «fractional seconds MAY be ignored»;
// ADR-008). Con zona: ese offset.
func TestDateTimeWithTime(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		s, ms := searchindex.PrecisionSecond, searchindex.PrecisionMillisecond
		one := func(start, end string, p searchindex.Precision) []searchindex.DateRange {
			return []searchindex.DateRange{closed(at(t, start), at(t, end), p)}
		}
		return []dateCase{
			{name: "Z", res: obs("effectiveDateTime", `"2013-01-10T10:30:00Z"`), want: one("2013-01-10T10:30:00Z", "2013-01-10T10:30:01Z", s)},
			{name: "offset", res: obs("effectiveDateTime", `"2013-01-10T10:30:00+05:30"`), want: one("2013-01-10T05:00:00Z", "2013-01-10T05:00:01Z", s)},
			{name: "offset crosses the day", res: obs("effectiveDateTime", `"2013-01-10T23:59:59.999-03:00"`), want: one("2013-01-11T02:59:59.999Z", "2013-01-11T03:00:00Z", ms)},
			{name: "+14:00", res: obs("effectiveDateTime", `"2020-01-01T00:00:00+14:00"`), want: one("2019-12-31T10:00:00Z", "2019-12-31T10:00:01Z", s)},
			{name: "-12:00", res: obs("effectiveDateTime", `"2020-12-31T23:59:59-12:00"`), want: one("2021-01-01T11:59:59Z", "2021-01-01T12:00:00Z", s)},
			{name: "1 fraction digit", res: obs("effectiveDateTime", `"2013-01-10T10:30:00.1Z"`), want: one("2013-01-10T10:30:00.100Z", "2013-01-10T10:30:00.101Z", ms)},
			{name: "3 fraction digits", res: obs("effectiveDateTime", `"2013-01-10T10:30:00.123Z"`), want: one("2013-01-10T10:30:00.123Z", "2013-01-10T10:30:00.124Z", ms)},
			{name: "9 fraction digits", res: obs("effectiveDateTime", `"2013-01-10T10:30:00.123456789Z"`), want: one("2013-01-10T10:30:00.123Z", "2013-01-10T10:30:00.124Z", ms)},
			// R4 y R4B admiten más de 9 dígitos; R5 no (su regex), pero el valor
			// llega igual: se lee y se indexa.
			{name: "10 fraction digits", res: obs("effectiveDateTime", `"2013-01-10T10:30:00.1234567891Z"`), want: one("2013-01-10T10:30:00.123Z", "2013-01-10T10:30:00.124Z", ms)},
			// datatypes.html: el segundo intercalar se maneja «gracefully»: es el
			// segundo que sigue a 23:59:59.
			{name: "leap second", res: obs("effectiveDateTime", `"2016-12-31T23:59:60Z"`), want: one("2017-01-01T00:00:00Z", "2017-01-01T00:00:01Z", s)},
			{name: "last second", res: obs("effectiveDateTime", `"9999-12-31T23:59:59Z"`),
				want: []searchindex.DateRange{closed(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), s)}},
		}
	})
}

// instant: el intervalo de su precisión, como el dateTime (plan 002 §2.2,
// decisión del usuario del 22-10-2026). El «effective width of 0» de la
// §3.1.1.4.7 se cumple a la precisión del sistema, el milisegundo.
func TestInstant(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		return []dateCase{
			{name: "instant", res: obs("effectiveInstant", `"2013-01-10T10:30:00Z"`),
				want: []searchindex.DateRange{closed(at(t, "2013-01-10T10:30:00Z"), at(t, "2013-01-10T10:30:01Z"), searchindex.PrecisionSecond)}},
			{name: "instant with fraction", res: obs("effectiveInstant", `"2013-01-10T10:30:00.123+01:00"`),
				want: []searchindex.DateRange{closed(at(t, "2013-01-10T09:30:00.123Z"), at(t, "2013-01-10T09:30:00.124Z"), searchindex.PrecisionMillisecond)}},
		}
	})
}

// Formas que su tipo no admite (datatypes.html; tabla de la ADR-008): se
// indexan con su precisión y llevan advertencia (DESIGN §7: hh:mm).
func TestDateFormsInvalidForTheirType(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		one := func(start, end string, p searchindex.Precision) []searchindex.DateRange {
			return []searchindex.DateRange{closed(at(t, start), at(t, end), p)}
		}
		return []dateCase{
			{name: "minute precision", res: obs("effectiveDateTime", `"2013-01-10T10:30Z"`),
				want: one("2013-01-10T10:30:00Z", "2013-01-10T10:31:00Z", searchindex.PrecisionMinute), warns: []string{wantInvalidForm}},
			{name: "hour precision", res: obs("effectiveDateTime", `"2013-01-10T10Z"`),
				want: one("2013-01-10T10:00:00Z", "2013-01-10T11:00:00Z", searchindex.PrecisionHour), warns: []string{wantInvalidForm}},
			{name: "instant without time", res: obs("effectiveInstant", `"2013-01-10"`),
				want: one("2013-01-10T00:00:00Z", "2013-01-11T00:00:00Z", searchindex.PrecisionDay), warns: []string{wantInvalidForm}},
			{name: "date with time", res: `{"resourceType":"Patient","birthDate":"2013-01-10T10:30:00Z"}`, param: "birthdate",
				want: one("2013-01-10T10:30:00Z", "2013-01-10T10:30:01Z", searchindex.PrecisionSecond), warns: []string{wantInvalidForm}},
			// datatypes.html: instant «SHALL» llevar zona. Inválido para su tipo,
			// y además una hora sin zona que se lee en loc (ronda 1, Fable).
			{name: "instant without zone", res: obs("effectiveInstant", `"2013-01-10T10:30:00"`),
				want: one("2013-01-10T10:30:00Z", "2013-01-10T10:30:01Z", searchindex.PrecisionSecond), warns: []string{wantInvalidForm, wantNoZone}},
		}
	})
}

// Valores que no se pueden leer: fuera del calendario, año 0000 (la regex lo
// rechaza), un día con offset o texto libre. Sin entrada y con advertencia.
func TestUnparseableDates(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		var out []dateCase
		for _, v := range []string{"2020-02-30", "2020-02-30T10:00:00Z", "0000", "2020-01-15+02:00", "daily", "2020-13", "2020-01-15T25:00:00Z"} {
			out = append(out, dateCase{name: v, res: obs("effectiveDateTime", `"`+v+`"`), warns: []string{wantUnparseable}})
		}
		out = append(out, dateCase{name: "date 2021-02-29", res: `{"resourceType":"Patient","birthDate":"2021-02-29"}`, param: "birthdate", warns: []string{wantUnparseable}})
		return out
	})
}

// --- zonas -----------------------------------------------------------------

// Sin zona, la fecha se lee en loc (R4 search.html §3.1.1.4.7: «where possible,
// the system should correct for time zones»; DESIGN R4: zona por llamada), con
// los días de datebounds.
func TestDatesInTheCallZone(t *testing.T) {
	santiago := zone(t, "America/Santiago")
	apia := zone(t, "Pacific/Apia")
	madrid := zone(t, "Europe/Madrid")
	gooseBay := zone(t, "America/Goose_Bay")
	phoenix := zone(t, "America/Phoenix")
	runDateCases(t, func(t *testing.T) []dateCase {
		one := func(start, end string, p searchindex.Precision) []searchindex.DateRange {
			return []searchindex.DateRange{closed(at(t, start), at(t, end), p)}
		}
		return []dateCase{
			{name: "UTC explicit", loc: time.UTC, res: obs("effectiveDateTime", `"2013-01-10"`), want: one("2013-01-10T00:00:00Z", "2013-01-11T00:00:00Z", searchindex.PrecisionDay)},
			// Enero es horario de verano en Chile (-03).
			{name: "Santiago summer day", loc: santiago, res: obs("effectiveDateTime", `"2013-01-10"`), want: one("2013-01-10T03:00:00Z", "2013-01-11T03:00:00Z", searchindex.PrecisionDay)},
			{name: "Santiago year", loc: santiago, res: obs("effectiveDateTime", `"2026"`), want: one("2026-01-01T03:00:00Z", "2027-01-01T03:00:00Z", searchindex.PrecisionYear)},
			// server: el 06-09-2026 no tiene medianoche en Santiago (23 h).
			{name: "Santiago DST at midnight", loc: santiago, res: `{"resourceType":"Patient","birthDate":"2026-09-06"}`, param: "birthdate",
				want: one("2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z", searchindex.PrecisionDay)},
			{name: "Santiago 25 h day", loc: santiago, res: `{"resourceType":"Patient","birthDate":"2026-04-04"}`, param: "birthdate",
				want: one("2026-04-04T03:00:00Z", "2026-04-05T04:00:00Z", searchindex.PrecisionDay)},
			// Un offset escrito gana sobre loc.
			{name: "offset wins over loc", loc: santiago, res: obs("effectiveDateTime", `"2013-01-10T10:30:00Z"`), want: one("2013-01-10T10:30:00Z", "2013-01-10T10:30:01Z", searchindex.PrecisionSecond)},
			// datatypes.html: con hora, la zona es obligatoria («SHALL»). Se lee
			// en loc y se advierte.
			{name: "time without zone", res: obs("effectiveDateTime", `"2013-01-10T10:30:00"`),
				want: one("2013-01-10T10:30:00Z", "2013-01-10T10:30:01Z", searchindex.PrecisionSecond), warns: []string{wantNoZone}},
			{name: "time without zone in Santiago", loc: santiago, res: obs("effectiveDateTime", `"2013-01-10T10:30:00"`),
				want: one("2013-01-10T13:30:00Z", "2013-01-10T13:30:01Z", searchindex.PrecisionSecond), warns: []string{wantNoZone}},
			// 00:30 del 06-09-2026 no existe en Santiago: sin entrada.
			{name: "local time that does not exist", loc: santiago, res: obs("effectiveDateTime", `"2026-09-06T00:30:00"`), warns: []string{wantNoZone, wantNoLocalTime}},
			// 23:30 del 04-04-2026 ocurre dos veces en Santiago (-03 y -04): la
			// envolvente de las dos lecturas.
			{name: "repeated local time", loc: santiago, res: obs("effectiveDateTime", `"2026-04-04T23:30:00"`),
				want: one("2026-04-05T02:30:00Z", "2026-04-05T03:30:01Z", searchindex.PrecisionSecond), warns: []string{wantNoZone}},
			// El 30-12-2011 no existe en Apia.
			{name: "day that does not exist", loc: apia, res: obs("effectiveDateTime", `"2011-12-30"`), warns: []string{wantNoLocalDay}},
			// Madrid vuelve de +02 a +01 a las 03:00 del 25-10-2026: las 02:30
			// ocurren a las 00:30Z y a las 01:30Z. La primera lectura usa el
			// offset de un día antes (ronda 1, Fable).
			{name: "repeated local time in Madrid", loc: madrid, res: obs("effectiveDateTime", `"2026-10-25T02:30:00"`),
				want: one("2026-10-25T00:30:00Z", "2026-10-25T01:30:01Z", searchindex.PrecisionSecond), warns: []string{wantNoZone}},
			// Goose Bay volvió de -03 a -04 a las 00:01 del 07-11-2010, a las
			// 23:01 del 06: el 07 empieza a las 00:00 -03 y termina a las 24:00
			// -04 (ronda 1, Codex).
			{name: "local date that goes back", loc: gooseBay, res: obs("effectiveDateTime", `"2010-11-07"`),
				want: one("2010-11-07T03:00:00Z", "2010-11-08T04:00:00Z", searchindex.PrecisionDay)},
			// Arizona volvió de -06 a -07 a las 00:01 del 01-01-1944: 1943
			// termina a las 24:00 -07 del 31-12, después del inicio de 1944.
			{name: "year whose last day overlaps the next", loc: phoenix, res: obs("effectiveDateTime", `"1943"`),
				want: one("1943-01-01T06:00:00Z", "1944-01-01T07:00:00Z", searchindex.PrecisionYear)},
		}
	})
}

// Pérdida conocida (golang/go#81583, corregido en Go 1.28): en America/Chicago,
// desde el 31-12-2040 ZoneBounds da un fin anterior al instante. El día queda
// sin entrada y con su advertencia; no se adivina. Con un Go corregido, el día
// es el de la regla: 00:00 CST (-06) a 00:00 CST.
func TestZoneDataDefectIsReported(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	// La misma ventana que recorre datebounds: 24 h a cada lado del día.
	defective := false
	mid := time.Date(2040, 12, 31, 0, 0, 0, 0, time.UTC)
	for at := mid.Add(-24 * time.Hour); at.Before(mid.Add(48 * time.Hour)); at = at.Add(time.Hour) {
		if _, end := at.In(chicago).ZoneBounds(); !end.IsZero() && !end.After(at) {
			defective = true
		}
	}
	c := dateCase{name: "2040-12-31 in Chicago", loc: chicago, res: `{"resourceType":"Patient","birthDate":"2040-12-31"}`, param: "birthdate",
		warns: []string{wantZoneData}}
	if !defective {
		c.want, c.warns = []searchindex.DateRange{closed(at(t, "2040-12-31T06:00:00Z"), at(t, "2041-01-01T06:00:00Z"), searchindex.PrecisionDay)}, nil
	}
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) { checkDates(t, e, c) })
}

// Pérdida conocida (plan 002 §10, ronda 1 del review): fhirpath v1.16.6 lee
// como DateTime formas que la regex de dateTime de datatypes.html rechaza (una
// «T» sin día completo, o sin hora). La especificación pide que no se lean:
// sin entrada y con wantUnparseable. Mientras el defecto siga en fhirpath (sin
// workaround, NUCLEO.md principio 10), el test fija lo que pasa hoy: una
// entrada con la precisión que fhirpath le da y sin advertencia. Cualquier
// cambio lo hace fallar, también la corrección, para podar la lista.
func TestFhirpathInvalidFormsKnownLoss(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, c := range []struct {
			text  string
			today searchindex.DateRange
		}{
			{"2020-01T10:30:00Z", closed(at(t, "2020-01-01T10:30:00Z"), at(t, "2020-01-01T10:30:01Z"), searchindex.PrecisionSecond)},
			{"2020T10:30:00Z", closed(at(t, "2020-01-01T10:30:00Z"), at(t, "2020-01-01T10:30:01Z"), searchindex.PrecisionSecond)},
			{"2020T", closed(at(t, "2020-01-01T00:00:00Z"), at(t, "2021-01-01T00:00:00Z"), searchindex.PrecisionYear)},
			{"2020-01T", closed(at(t, "2020-01-01T00:00:00Z"), at(t, "2020-02-01T00:00:00Z"), searchindex.PrecisionMonth)},
			{"2020-01-15T", closed(at(t, "2020-01-15T00:00:00Z"), at(t, "2020-01-16T00:00:00Z"), searchindex.PrecisionDay)},
		} {
			r := extract(t, e, obs("effectiveDateTime", `"`+c.text+`"`))
			got := r.Index.Dates["date"]
			fixed := len(got) == 0 && len(r.Warnings) == 1 && r.Warnings[0].Reason == wantUnparseable
			if fixed {
				t.Errorf("%q: fhirpath no longer reads it: remove it from the known loss (plan 002 §10)", c.text)
				continue
			}
			if len(got) != 1 || len(r.Warnings) != 0 || show(got[0]) != show(c.today) {
				t.Errorf("%q: %v %v, want the spec (no range, %q) or today's known loss %s", c.text, got, r.Warnings, wantUnparseable, show(c.today))
			}
		}
	})
}

// --- Period (R4 §3.1.1.4.7: «explicit, but either the upper or lower boundary
// may not be specified») -----------------------------------------------------

func TestPeriod(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		none := searchindex.PrecisionNone
		apia := zone(t, "Pacific/Apia")
		period := func(p string) string { return obs("effectivePeriod", p) }
		return []dateCase{
			{name: "days", res: period(`{"start":"2013-01-10","end":"2013-01-15"}`),
				want: []searchindex.DateRange{closed(at(t, "2013-01-10T00:00:00Z"), at(t, "2013-01-16T00:00:00Z"), none)}},
			// server, extractor_period_test.go: un solo intervalo.
			{name: "seconds", res: period(`{"start":"1976-02-05T23:33:18Z","end":"1976-02-06T00:33:18Z"}`),
				want: []searchindex.DateRange{closed(at(t, "1976-02-05T23:33:18Z"), at(t, "1976-02-06T00:33:19Z"), none)}},
			{name: "open end", res: period(`{"start":"2026-09-20T08:00:00Z"}`),
				want: []searchindex.DateRange{{Start: at(t, "2026-09-20T08:00:00Z"), OpenEnd: true}}},
			{name: "open start", res: period(`{"end":"2024-03"}`),
				want: []searchindex.DateRange{{End: at(t, "2024-04-01T00:00:00Z"), OpenStart: true}}},
			// Una primitiva solo con extensiones no tiene valor: ese límite falta.
			{name: "start with only an extension", res: period(`{"_start":{"extension":[{"url":"http://example.org/x","valueString":"y"}]},"end":"2024"}`),
				want: []searchindex.DateRange{{End: at(t, "2025-01-01T00:00:00Z"), OpenStart: true}}},
			{name: "same second", res: period(`{"start":"2020-01-15T10:00:00Z","end":"2020-01-15T10:00:00Z"}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-15T10:00:00Z"), at(t, "2020-01-15T10:00:01Z"), none)}},
			// R4 per-1 (start <= end) da vacío entre precisiones distintas, y HL7
			// lo rechaza (plan 002 §11.9); R5 per-1 compara lowBoundary con
			// highBoundary y lo acepta. searchindex lo indexa en las tres.
			{name: "mixed precision", res: period(`{"start":"2020-01-15T10:00:00Z","end":"2020-01-15"}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-15T10:00:00Z"), at(t, "2020-01-16T00:00:00Z"), none)}},
			// Zona mixta (ADR-008): el límite sin zona toma el offset del otro.
			{name: "mixed zone", res: period(`{"start":"2020-01-15T22:00:00-10:00","end":"2020-01-15"}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-16T08:00:00Z"), at(t, "2020-01-16T10:00:00Z"), none)}},
			{name: "mixed zone, end with offset", res: period(`{"start":"2020-01-15","end":"2020-01-15T02:00:00+09:00"}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-14T15:00:00Z"), at(t, "2020-01-14T17:00:01Z"), none)}},
			{name: "inverted", res: period(`{"start":"2024-05-01","end":"2024-04-01"}`), warns: []string{wantPeriodInverse}},
			{name: "inverted by seconds", res: period(`{"start":"2020-01-15T10:00:00Z","end":"2020-01-15T09:00:00Z"}`), warns: []string{wantPeriodInverse}},
			// H1 del plan 002 §11.9, decisión del usuario: R5 per-1 toma +14:00 y
			// -12:00 para el límite sin zona y acepta estos Periods, pero leídos
			// en la zona de la llamada, o en el offset del otro límite, terminan
			// antes de empezar. Se descartan con su advertencia.
			{name: "inverted days valid in R5", res: period(`{"start":"2020-01-16","end":"2020-01-15"}`), warns: []string{wantPeriodInverse}},
			// Un dateTime con hora y sin zona es inválido en sí mismo; el caso
			// de zona mixta válido en R5 es una fecha sin hora (aquí un día)
			// frente a un offset (ronda 1, Fable F2): en +05:00, el 16 empieza
			// a las 19:00Z del 15.
			{name: "inverted in the other offset, valid in R5", res: period(`{"start":"2020-01-16","end":"2020-01-15T23:00:00+05:00"}`), warns: []string{wantPeriodInverse}},
			{name: "no bounds", res: period(`{"id":"p1"}`), warns: []string{wantPeriodNoBound}},
			{name: "unparseable bound", res: period(`{"start":"2020-02-30","end":"2021"}`), warns: []string{wantUnparseable}},
			// ADR-008: como límite, un día que no existe vale el primer instante
			// del día siguiente, sin advertencia (ronda 1, Fable). En Apia el
			// 31-12-2011 empieza a las 10:00Z del 30, y el 05-01-2012 termina a
			// las 24:00 +14.
			{name: "start on a day that does not exist", loc: apia, res: period(`{"start":"2011-12-30","end":"2012-01-05"}`),
				want: []searchindex.DateRange{closed(at(t, "2011-12-30T10:00:00Z"), at(t, "2012-01-05T10:00:00Z"), none)}},
			{name: "end on a day that does not exist", loc: apia, res: period(`{"start":"2011-12-25","end":"2011-12-30"}`),
				want: []searchindex.DateRange{closed(at(t, "2011-12-25T10:00:00Z"), at(t, "2011-12-30T10:00:00Z"), none)}},
		}
	})
}

// --- Timing (R4 §3.1.1.4.7: «the scheduling details are ignored and only the
// outer limits matter») ------------------------------------------------------

func TestTiming(t *testing.T) {
	runDateCases(t, func(t *testing.T) []dateCase {
		none := searchindex.PrecisionNone
		timing := func(p string) string { return obs("effectiveTiming", p) }
		return []dateCase{
			{name: "events", res: timing(`{"event":["2020-01-15","2020-01-10T10:00:00Z"]}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-10T10:00:00Z"), at(t, "2020-01-16T00:00:00Z"), none)}},
			{name: "boundsPeriod", res: timing(`{"repeat":{"boundsPeriod":{"start":"2020-01-01","end":"2020-03-31"},"frequency":1,"period":1,"periodUnit":"d"}}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-01T00:00:00Z"), at(t, "2020-04-01T00:00:00Z"), none)}},
			{name: "events and boundsPeriod", res: timing(`{"event":["2020-06-01"],"repeat":{"boundsPeriod":{"start":"2020-01-01","end":"2020-03-31"}}}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-01T00:00:00Z"), at(t, "2020-06-02T00:00:00Z"), none)}},
			// Diferencia deliberada con HAPI: un boundsPeriod abierto abre la
			// envolvente aunque haya eventos.
			{name: "open boundsPeriod", res: timing(`{"event":["2020-06-01"],"repeat":{"boundsPeriod":{"start":"2020-01-01"}}}`),
				want: []searchindex.DateRange{{Start: at(t, "2020-01-01T00:00:00Z"), OpenEnd: true}}},
			{name: "invalid event", res: timing(`{"event":["2020-01-15","bad"]}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-15T00:00:00Z"), at(t, "2020-01-16T00:00:00Z"), none)}, warns: []string{wantUnparseable}},
			// El event ilegible primero o en medio tampoco corta los demás
			// (ronda 2, Fable).
			{name: "invalid event first", res: timing(`{"event":["bad","2020-01-15","2020-02-01"]}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-15T00:00:00Z"), at(t, "2020-02-02T00:00:00Z"), none)}, warns: []string{wantUnparseable}},
			{name: "invalid event in the middle", res: timing(`{"event":["2020-01-15","bad","2020-02-01"]}`),
				want: []searchindex.DateRange{closed(at(t, "2020-01-15T00:00:00Z"), at(t, "2020-02-02T00:00:00Z"), none)}, warns: []string{wantUnparseable}},
			{name: "only repeat", res: timing(`{"repeat":{"frequency":1,"period":1,"periodUnit":"d"}}`), warns: []string{wantTimingNoBound}},
			// boundsDuration y boundsRange no son límites absolutos.
			{name: "boundsDuration", res: timing(`{"repeat":{"boundsDuration":{"value":10,"unit":"d","system":"http://unitsofmeasure.org","code":"d"}}}`), warns: []string{wantTimingNoBound}},
			{name: "inverted boundsPeriod", res: timing(`{"repeat":{"boundsPeriod":{"start":"2020-02-01","end":"2020-01-01"}}}`), warns: []string{wantPeriodInverse}},
			// Un boundsPeriod sin start abre también el inicio de la envolvente
			// (ronda 1, Fable).
			{name: "boundsPeriod open at the start", res: timing(`{"event":["2020-06-01"],"repeat":{"boundsPeriod":{"end":"2020-01-01"}}}`),
				want: []searchindex.DateRange{{End: at(t, "2020-06-02T00:00:00Z"), OpenStart: true}}},
		}
	})
}

// --- tipos que la §3.1.1.4.7 no define --------------------------------------

// R4 y R4B: CarePlan.activity.detail.scheduled[x] admite string («daily»): va a
// Unsupported con su tipo, no se lee como fecha (plan 002 §1.3).
func TestDateOnStringIsUnsupported(t *testing.T) {
	for _, v := range versions[:2] {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			r := extract(t, e, `{"resourceType":"CarePlan","activity":[{"detail":{"scheduledString":"2020-01-15"}}]}`)
			if len(r.Index.Dates["activity-date"]) != 0 || hasWarning(r, "activity-date") {
				t.Errorf("a string must not be read as a date: %v %v", r.Index.Dates, r.Warnings)
			}
			if !hasUnsupported(e, "activity-date", "string") {
				t.Errorf("activity-date over string not in Unsupported: %v", e.Unsupported())
			}
		})
	}
}

// R4 y R4B: Procedure.performed[x] admite Age y Range.
func TestDateOnAgeIsUnsupported(t *testing.T) {
	for _, v := range versions[:2] {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			r := extract(t, e, `{"resourceType":"Procedure","performedAge":{"value":40,"unit":"a","system":"http://unitsofmeasure.org","code":"a"}}`)
			if len(r.Index.Dates["date"]) != 0 || !hasUnsupported(e, "date", "Age") {
				t.Errorf("Age: dates %v, unsupported %v", r.Index.Dates, e.Unsupported())
			}
		})
	}
}

// --- metamórficos (plan 002 §4.4) -------------------------------------------

// El mismo instante escrito con offsets distintos, o con la misma fracción
// rellenada con ceros, da el mismo intervalo.
func TestDateMetamorphicEquivalentForms(t *testing.T) {
	groups := [][]string{
		{"2020-01-15T10:30:00Z", "2020-01-15T16:00:00+05:30", "2020-01-15T07:30:00-03:00", "2020-01-16T00:30:00+14:00", "2020-01-14T22:30:00-12:00"},
		{"2020-01-15T10:30:00.1Z", "2020-01-15T10:30:00.10Z", "2020-01-15T10:30:00.100Z", "2020-01-15T10:30:00.1000Z", "2020-01-15T10:30:00.100000000Z", "2020-01-15T07:30:00.1-03:00"},
		{"2016-12-31T23:59:60Z", "2017-01-01T00:00:00Z", "2016-12-31T20:59:60-03:00"},
	}
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, g := range groups {
			var first []searchindex.DateRange
			for i, s := range g {
				for _, field := range []string{"effectiveDateTime", "effectiveInstant"} {
					got := extract(t, e, obs(field, `"`+s+`"`)).Index.Dates["date"]
					if i == 0 && field == "effectiveDateTime" {
						first = got
						continue
					}
					if len(got) != 1 || len(first) != 1 || !got[0].Start.Equal(first[0].Start) || !got[0].End.Equal(first[0].End) {
						t.Errorf("%s %s = %v, want the range of %s %v", field, s, got, g[0], first)
					}
				}
			}
		}
	})
}

// Sin zona, cambiar loc entre dos zonas fijas desplaza el intervalo exactamente
// en la diferencia de offset; con zona, no lo mueve. Con DST no hay un
// desplazamiento único: esos casos están en TestDatesInTheCallZone.
func TestDateMetamorphicZoneShift(t *testing.T) {
	east, west := time.FixedZone("east", 2*3600), time.FixedZone("west", -5*3600)
	zoneless := []string{
		obs("effectiveDateTime", `"2013"`), obs("effectiveDateTime", `"2013-02"`), obs("effectiveDateTime", `"2013-12-31"`),
		`{"resourceType":"Patient","birthDate":"2000-02-29"}`,
		obs("effectivePeriod", `{"start":"2013-01-10","end":"2013-03"}`),
		obs("effectiveTiming", `{"event":["2013-01-10","2014"]}`),
	}
	zoned := []string{
		obs("effectiveDateTime", `"2013-01-10T10:30:00Z"`),
		obs("effectivePeriod", `{"start":"2013-01-10T10:30:00+01:00","end":"2013-01-11T10:30:00-01:00"}`),
	}
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, res := range append(zoneless, zoned...) {
			shift := 7 * time.Hour
			if slicesContains(zoned, res) {
				shift = 0
			}
			a, b := extractIn(t, e, res, east), extractIn(t, e, res, west)
			for code, ra := range a.Index.Dates {
				rb := b.Index.Dates[code]
				if len(ra) != len(rb) || len(ra) == 0 {
					t.Fatalf("%s %s: %v and %v", res, code, ra, rb)
				}
				for i := range ra {
					if !ra[i].Start.Add(shift).Equal(rb[i].Start) || !ra[i].End.Add(shift).Equal(rb[i].End) {
						t.Errorf("%s %s: east %s, west %s, want a shift of %v", res, code, show(ra[i]), show(rb[i]), shift)
					}
				}
			}
		}
	})
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// --- fuzzing -----------------------------------------------------------------

// FuzzDateRange: ningún texto hace entrar en pánico al extractor, y cada valor
// produce intervalos con Start < End entre límites cerrados, o una
// advertencia (plan 002 §4.5).
func FuzzDateRange(f *testing.F) {
	for _, s := range []string{"2013", "2013-01", "2013-01-10", "2013-01-10T10:30:00Z", "2013-01-10T10:30:00.123456789+14:00",
		"2016-12-31T23:59:60Z", "0001", "9999-12-31T23:59:59Z", "2020-02-30", "2013-01-10T10:30", "2013-01-10T10:30:00", "daily", ""} {
		f.Add(s, "2014")
	}
	defs, err := versions[0].defs()
	if err != nil {
		f.Fatal(err)
	}
	e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: versions[0].model})
	if err != nil {
		f.Fatal(err)
	}
	santiago, _ := time.LoadLocation("America/Santiago")
	f.Fuzz(func(t *testing.T, a, b string) {
		qa, qb := strconv.Quote(a), strconv.Quote(b)
		for _, res := range []string{
			obs("effectiveDateTime", qa),
			obs("effectiveInstant", qa),
			obs("effectivePeriod", `{"start":`+qa+`,"end":`+qb+`}`),
			obs("effectiveTiming", `{"event":[`+qa+`],"repeat":{"boundsPeriod":{"end":`+qb+`}}}`),
		} {
			for _, loc := range []*time.Location{nil, santiago} {
				r, err := e.Extract("Observation", []byte(res), loc)
				if err != nil {
					continue // un texto que no es JSON válido
				}
				for _, d := range r.Index.Dates["date"] {
					if !d.OpenStart && !d.OpenEnd && !d.Start.Before(d.End) {
						t.Errorf("%s: empty or inverted range %s", res, show(d))
					}
				}
				if len(r.Index.Dates["date"]) == 0 && !hasWarning(r, "date") && a != "" {
					t.Errorf("%s: no range and no warning", res)
				}
			}
		}
	})
}
