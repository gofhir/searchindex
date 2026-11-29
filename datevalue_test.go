package searchindex_test

// Plan 008: el intervalo de un valor de fecha ya descompuesto (DateValue.Range).
// Los valores esperados escritos a mano salen de R4 search.html §3.1.1.4.7 (R5
// §3.2.1.5.7), de la ADR-008 y de las reglas de cada zona en tzdata (las mismas
// que citan los tests de datebounds), no de correr el código.

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
)

// Constructores de valores: la precisión sale del constructor, los campos más
// finos valen cero.
func dvYear(y int) searchindex.DateValue {
	return searchindex.DateValue{Year: y, Precision: searchindex.PrecisionYear}
}

func dvMonth(y, m int) searchindex.DateValue {
	return searchindex.DateValue{Year: y, Month: m, Precision: searchindex.PrecisionMonth}
}

func dvDay(y, m, d int) searchindex.DateValue {
	return searchindex.DateValue{Year: y, Month: m, Day: d, Precision: searchindex.PrecisionDay}
}

func dvTime(p searchindex.Precision, y, mo, d, h, mi, s, ms int) searchindex.DateValue {
	return searchindex.DateValue{Year: y, Month: mo, Day: d, Hour: h, Minute: mi, Second: s, Millisecond: ms, Precision: p}
}

// zoned le pone offset al valor.
func zoned(v searchindex.DateValue, offsetMinutes int) searchindex.DateValue {
	v.HasZone, v.OffsetMinutes = true, offsetMinutes
	return v
}

// rangeCase es un valor, la zona de la llamada y el intervalo esperado
// (RFC 3339), con la fuente del esperado en su nombre o comentario.
type rangeCase struct {
	name       string
	v          searchindex.DateValue
	loc        string // "" es nil
	start, end string
	prec       searchindex.Precision
}

func locOf(t *testing.T, name string) *time.Location {
	if name == "" {
		return nil
	}
	return zone(t, name)
}

// instant lee un instante RFC 3339, también con año de cinco cifras
// («10000-01-01T00:00:00Z»), que time.Parse no lee.
func instant(t *testing.T, s string) time.Time {
	t.Helper()
	if rest, ok := strings.CutPrefix(s, "10000-"); ok {
		v, err := time.Parse(time.RFC3339Nano, "9999-"+rest)
		if err != nil {
			t.Fatal(err)
		}
		return time.Date(10000, v.Month(), v.Day(), v.Hour(), v.Minute(), v.Second(), v.Nanosecond(), time.UTC)
	}
	return at(t, s)
}

func runRangeCases(t *testing.T, cases []rangeCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.v.Range(locOf(t, c.loc))
			if err != nil {
				t.Fatalf("Range(%+v): %v", c.v, err)
			}
			want := closed(instant(t, c.start), instant(t, c.end), c.prec)
			if !got.Start.Equal(want.Start) || !got.End.Equal(want.End) || got.OpenStart || got.OpenEnd || got.Precision != want.Precision {
				t.Errorf("Range(%+v) = %s, want %s", c.v, show(got), show(want))
			}
		})
	}
}

// Test 2: casos de la especificación.
func TestDateValueSpecCases(t *testing.T) {
	runRangeCases(t, []rangeCase{
		// R4 §3.1.1.4.7: «2013-01-10» cubre de las 00:00 del 10 a antes de las 00:00 del 11.
		{"day", dvDay(2013, 1, 10), "", "2013-01-10T00:00:00Z", "2013-01-11T00:00:00Z", searchindex.PrecisionDay},
		{"month", dvMonth(2013, 1), "", "2013-01-01T00:00:00Z", "2013-02-01T00:00:00Z", searchindex.PrecisionMonth},
		{"year", dvYear(2013), "", "2013-01-01T00:00:00Z", "2014-01-01T00:00:00Z", searchindex.PrecisionYear},
		// §3.1.1.4.7: «Time can consist of hours and minutes with no seconds»: un minuto (ADR-008).
		{"hour and minute without seconds",
			zoned(dvTime(searchindex.PrecisionMinute, 2013, 1, 10, 10, 30, 0, 0), 0),
			"", "2013-01-10T10:30:00Z", "2013-01-10T10:31:00Z", searchindex.PrecisionMinute},
		// datatypes.html: el segundo 60 es el segundo que sigue a 23:59:59 (ADR-008).
		{"leap second",
			zoned(dvTime(searchindex.PrecisionSecond, 2016, 12, 31, 23, 59, 60, 0), 0),
			"", "2017-01-01T00:00:00Z", "2017-01-01T00:00:01Z", searchindex.PrecisionSecond},
		// Un valor con zona ignora loc (ADR-008, Zonas): 10:30 +05:30 son las 05:00Z.
		{"zone given ignores loc",
			zoned(dvTime(searchindex.PrecisionSecond, 2013, 1, 10, 10, 30, 0, 0), 330),
			"America/Santiago", "2013-01-10T05:00:00Z", "2013-01-10T05:00:01Z", searchindex.PrecisionSecond},
		// Sin zona se lee en loc: Santiago está en -03 en enero (horario de verano).
		{"no zone reads loc",
			dvTime(searchindex.PrecisionSecond, 2013, 1, 10, 10, 30, 0, 0),
			"America/Santiago", "2013-01-10T13:30:00Z", "2013-01-10T13:30:01Z", searchindex.PrecisionSecond},
	})
}

// Test 2b: esperados externos por precisión, escritos a mano. Son los que
// tienen que fallar cuando se inyecta un defecto en la aritmética compartida.
func TestDateValuePrecisionsAndOffsets(t *testing.T) {
	runRangeCases(t, []rangeCase{
		// Año bisiesto: febrero de 2020 tiene 29 días (calendario gregoriano).
		{"month of a leap year", dvMonth(2020, 2), "", "2020-02-01T00:00:00Z", "2020-03-01T00:00:00Z", searchindex.PrecisionMonth},
		{"december", dvMonth(2020, 12), "", "2020-12-01T00:00:00Z", "2021-01-01T00:00:00Z", searchindex.PrecisionMonth},
		{"hour", zoned(dvTime(searchindex.PrecisionHour, 2020, 1, 15, 10, 0, 0, 0), 0),
			"", "2020-01-15T10:00:00Z", "2020-01-15T11:00:00Z", searchindex.PrecisionHour},
		{"minute", zoned(dvTime(searchindex.PrecisionMinute, 2020, 1, 15, 10, 30, 0, 0), 0),
			"", "2020-01-15T10:30:00Z", "2020-01-15T10:31:00Z", searchindex.PrecisionMinute},
		{"second", zoned(dvTime(searchindex.PrecisionSecond, 2020, 1, 15, 10, 30, 45, 0), 0),
			"", "2020-01-15T10:30:45Z", "2020-01-15T10:30:46Z", searchindex.PrecisionSecond},
		// ADR-008: una fracción dura un milisegundo.
		{"millisecond", zoned(dvTime(searchindex.PrecisionMillisecond, 2020, 1, 15, 10, 30, 45, 123), 0),
			"", "2020-01-15T10:30:45.123Z", "2020-01-15T10:30:45.124Z", searchindex.PrecisionMillisecond},
		{"millisecond 999 carries", zoned(dvTime(searchindex.PrecisionMillisecond, 2020, 1, 15, 23, 59, 59, 999), 0),
			"", "2020-01-15T23:59:59.999Z", "2020-01-16T00:00:00Z", searchindex.PrecisionMillisecond},
		// Offsets: UTC = local - offset. +14:00 (Kiritimati) y -12:00 son los extremos.
		{"offset +14:00", zoned(dvTime(searchindex.PrecisionSecond, 2020, 1, 15, 10, 0, 0, 0), 14*60),
			"", "2020-01-14T20:00:00Z", "2020-01-14T20:00:01Z", searchindex.PrecisionSecond},
		{"offset -12:00", zoned(dvTime(searchindex.PrecisionSecond, 2020, 1, 15, 10, 0, 0, 0), -12*60),
			"", "2020-01-15T22:00:00Z", "2020-01-15T22:00:01Z", searchindex.PrecisionSecond},
		{"offset +05:30", zoned(dvTime(searchindex.PrecisionSecond, 2020, 1, 15, 10, 30, 0, 0), 330),
			"", "2020-01-15T05:00:00Z", "2020-01-15T05:00:01Z", searchindex.PrecisionSecond},
		{"offset -03:30 (Terranova)", zoned(dvTime(searchindex.PrecisionMillisecond, 2020, 1, 15, 10, 0, 0, 500), -210),
			"", "2020-01-15T13:30:00.5Z", "2020-01-15T13:30:00.501Z", searchindex.PrecisionMillisecond},
		// Un día con offset: de su 00:00 local a la 00:00 del siguiente.
		{"day with offset +05:30", zoned(dvDay(2020, 1, 15), 330),
			"", "2020-01-14T18:30:00Z", "2020-01-15T18:30:00Z", searchindex.PrecisionDay},
		{"day with offset -05:00", zoned(dvDay(2020, 1, 15), -300),
			"", "2020-01-15T05:00:00Z", "2020-01-16T05:00:00Z", searchindex.PrecisionDay},
		{"year with offset -05:00", zoned(dvYear(2020), -300),
			"", "2020-01-01T05:00:00Z", "2021-01-01T05:00:00Z", searchindex.PrecisionYear},
		// Una hora local que se repite (Santiago, 04-04-2026: 24:00 -03 pasa a
		// 23:00 -04, tzdata Chile): 23:30 ocurre a las 02:30Z (-03) y a las
		// 03:30Z (-04); el intervalo cubre las dos lecturas.
		{"repeated local time", dvTime(searchindex.PrecisionMinute, 2026, 4, 4, 23, 30, 0, 0),
			"America/Santiago", "2026-04-05T02:30:00Z", "2026-04-05T03:31:00Z", searchindex.PrecisionMinute},
		{"repeated local second", dvTime(searchindex.PrecisionSecond, 2026, 4, 4, 23, 30, 0, 0),
			"America/Santiago", "2026-04-05T02:30:00Z", "2026-04-05T03:30:01Z", searchindex.PrecisionSecond},
		// Havana, 02-11-2025: la 01:00 -04 vuelve a 00:00 -05; 00:30 ocurre a las 04:30Z y a las 05:30Z.
		{"repeated local time in Havana", dvTime(searchindex.PrecisionMinute, 2025, 11, 2, 0, 30, 0, 0),
			"America/Havana", "2025-11-02T04:30:00Z", "2025-11-02T05:31:00Z", searchindex.PrecisionMinute},
	})
	for _, c := range []struct {
		name string
		v    searchindex.DateValue
		loc  string
	}{
		// Santiago, 06-09-2026: 24:00 -04 pasa a 01:00 -03, así que 00:30 no existe.
		{"local time that does not exist", dvTime(searchindex.PrecisionMinute, 2026, 9, 6, 0, 30, 0, 0), "America/Santiago"},
		{"local hour that does not exist", dvTime(searchindex.PrecisionHour, 2026, 9, 6, 0, 0, 0, 0), "America/Santiago"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.v.Range(locOf(t, c.loc)); !errors.Is(err, searchindex.ErrNoLocalTime) {
				t.Errorf("Range = %v, want ErrNoLocalTime", err)
			}
		})
	}
}

// Test 3: las zonas de datebounds a través de Range, con sus esperados
// escritos a mano (los de TestLocalDayBounds, de tzdata).
func TestDateValueZones(t *testing.T) {
	runRangeCases(t, []rangeCase{
		// Santiago, 06-09-2026: sin 00:00; empieza a la 01:00 -03 y dura 23 h.
		{"Santiago gap at midnight", dvDay(2026, 9, 6), "America/Santiago", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z", searchindex.PrecisionDay},
		// Santiago, 04-04-2026: dura 25 h.
		{"Santiago 25 h day", dvDay(2026, 4, 4), "America/Santiago", "2026-04-04T03:00:00Z", "2026-04-05T04:00:00Z", searchindex.PrecisionDay},
		// Havana, 02-11-2025: la medianoche se repite; el día empieza en la primera (-04).
		{"Havana repeated midnight", dvDay(2025, 11, 2), "America/Havana", "2025-11-02T04:00:00Z", "2025-11-03T05:00:00Z", searchindex.PrecisionDay},
		{"Apia day before the skip", dvDay(2011, 12, 29), "Pacific/Apia", "2011-12-29T10:00:00Z", "2011-12-30T10:00:00Z", searchindex.PrecisionDay},
		{"Apia day after the skip", dvDay(2011, 12, 31), "Pacific/Apia", "2011-12-30T10:00:00Z", "2011-12-31T10:00:00Z", searchindex.PrecisionDay},
		// Apia, diciembre de 2011: el mes existe, con 30 días de 24 h menos el
		// salto; de la 00:00 -10 del 01 a la 00:00 +14 del 01-01-2012.
		{"Apia month with the skipped day", dvMonth(2011, 12), "Pacific/Apia", "2011-12-01T10:00:00Z", "2011-12-31T10:00:00Z", searchindex.PrecisionMonth},
		// Phoenix, 1943: Arizona volvió de -06 a -07 a las 00:01 del 01-01-1944;
		// 1943 termina a las 24:00 -07 del 31-12, después del inicio de 1944.
		{"Phoenix year overlapping the next", dvYear(1943), "America/Phoenix", "1943-01-01T06:00:00Z", "1944-01-01T07:00:00Z", searchindex.PrecisionYear},
		// Goose Bay, 07-11-2010: el día empieza dos veces (00:00 -03, 03:00Z).
		{"Goose Bay day that starts twice", dvDay(2010, 11, 7), "America/Goose_Bay", "2010-11-07T03:00:00Z", "2010-11-08T04:00:00Z", searchindex.PrecisionDay},
	})
}

// Test 4: validación, cada campo en su borde y uno fuera.
func TestDateValueValidation(t *testing.T) {
	sec := searchindex.PrecisionSecond
	ms := searchindex.PrecisionMillisecond
	valid := []struct {
		name string
		v    searchindex.DateValue
	}{
		// Los bordes de la gramática de dateTime (datatypes.html): año 1 a 9999.
		{"year 1", dvYear(1)},
		{"year 9999", dvYear(9999)},
		{"month 1", dvMonth(2020, 1)},
		{"month 12", dvMonth(2020, 12)},
		{"day 31 of a 31-day month", dvDay(2020, 1, 31)},
		{"day 29 of a leap February", dvDay(2020, 2, 29)},
		{"day 30 of a 30-day month", dvDay(2020, 4, 30)},
		{"February 29 of a century leap year", dvDay(2000, 2, 29)},
		{"hour 0", dvTime(searchindex.PrecisionHour, 2020, 1, 1, 0, 0, 0, 0)},
		{"hour 23", dvTime(searchindex.PrecisionHour, 2020, 1, 1, 23, 0, 0, 0)},
		{"minute 59", dvTime(searchindex.PrecisionMinute, 2020, 1, 1, 0, 59, 0, 0)},
		{"second 59", dvTime(sec, 2020, 1, 1, 0, 0, 59, 0)},
		{"second 60", dvTime(sec, 2020, 1, 1, 0, 0, 60, 0)},
		{"millisecond 999", dvTime(ms, 2020, 1, 1, 0, 0, 0, 999)},
		{"offset +14:00", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), 840)},
		{"offset -14:00", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), -840)},
		{"offset 0 with zone", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), 0)},
	}
	for _, c := range valid {
		t.Run("valid "+c.name, func(t *testing.T) {
			if _, err := c.v.Range(nil); err != nil {
				t.Errorf("Range(%+v) = %v", c.v, err)
			}
		})
	}
	invalid := []struct {
		name string
		v    searchindex.DateValue
	}{
		{"precision none", searchindex.DateValue{Year: 2020}},
		// Con los campos válidos, para que solo la precisión lo invalide.
		{"precision beyond millisecond", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Precision: searchindex.PrecisionMillisecond + 1}},
		{"negative precision", searchindex.DateValue{Year: 2020, Precision: -1}},
		{"year 0", dvYear(0)},
		{"year 10000", dvYear(10000)},
		{"year negative", dvYear(-1)},
		{"month 0", dvMonth(2020, 0)},
		{"month 13", dvMonth(2020, 13)},
		{"day 0", dvDay(2020, 1, 0)},
		{"day 32", dvDay(2020, 1, 32)},
		// El calendario no se normaliza: el 31-02 no es el 03-03.
		{"February 31", dvDay(2020, 2, 31)},
		{"February 30", dvDay(2020, 2, 30)},
		{"February 29 of a common year", dvDay(2021, 2, 29)},
		{"February 29 of a non-leap century", dvDay(1900, 2, 29)},
		{"April 31", dvDay(2020, 4, 31)},
		{"hour -1", dvTime(searchindex.PrecisionHour, 2020, 1, 1, -1, 0, 0, 0)},
		{"hour 24", dvTime(searchindex.PrecisionHour, 2020, 1, 1, 24, 0, 0, 0)},
		{"minute 60", dvTime(searchindex.PrecisionMinute, 2020, 1, 1, 0, 60, 0, 0)},
		{"minute -1", dvTime(searchindex.PrecisionMinute, 2020, 1, 1, 0, -1, 0, 0)},
		{"second 61", dvTime(sec, 2020, 1, 1, 0, 0, 61, 0)},
		{"second -1", dvTime(sec, 2020, 1, 1, 0, 0, -1, 0)},
		{"millisecond 1000", dvTime(ms, 2020, 1, 1, 0, 0, 0, 1000)},
		{"millisecond -1", dvTime(ms, 2020, 1, 1, 0, 0, 0, -1)},
		{"offset +14:01", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), 841)},
		{"offset +15:00", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), 900)},
		{"offset -14:01", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), -841)},
		{"offset -15:00", zoned(dvTime(sec, 2020, 1, 1, 0, 0, 0, 0), -900)},
		{"offset without zone", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Precision: searchindex.PrecisionDay, OffsetMinutes: 60}},
		{"negative offset without zone", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Precision: searchindex.PrecisionDay, OffsetMinutes: -60}},
		// Campos más finos que la precisión, con valor distinto de cero.
		{"month with year precision", searchindex.DateValue{Year: 2020, Month: 1, Precision: searchindex.PrecisionYear}},
		{"day with year precision", searchindex.DateValue{Year: 2020, Day: 1, Precision: searchindex.PrecisionYear}},
		{"day with month precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Precision: searchindex.PrecisionMonth}},
		{"hour with day precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Hour: 1, Precision: searchindex.PrecisionDay}},
		{"minute with hour precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Minute: 1, Precision: searchindex.PrecisionHour}},
		{"second with minute precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Second: 1, Precision: searchindex.PrecisionMinute}},
		{"millisecond with second precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Millisecond: 1, Precision: sec}},
		// Los mismos, negativos: «distinto de cero» no es «positivo» (plan 008 §1.2).
		{"negative month with year precision", searchindex.DateValue{Year: 2020, Month: -1, Precision: searchindex.PrecisionYear}},
		{"negative day with month precision", searchindex.DateValue{Year: 2020, Month: 1, Day: -1, Precision: searchindex.PrecisionMonth}},
		{"negative hour with day precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Hour: -1, Precision: searchindex.PrecisionDay}},
		{"negative minute with hour precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Minute: -1, Precision: searchindex.PrecisionHour}},
		{"negative second with minute precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Second: -1, Precision: searchindex.PrecisionMinute}},
		{"negative millisecond with second precision", searchindex.DateValue{Year: 2020, Month: 1, Day: 1, Millisecond: -1, Precision: sec}},
	}
	for _, c := range invalid {
		t.Run("invalid "+c.name, func(t *testing.T) {
			got, err := c.v.Range(nil)
			if !errors.Is(err, searchindex.ErrInvalidDateValue) {
				t.Errorf("Range(%+v) = %s, %v, want ErrInvalidDateValue", c.v, show(got), err)
			}
			if got != (searchindex.DateRange{}) {
				t.Errorf("Range(%+v) with an error returned %s, want the zero DateRange", c.v, show(got))
			}
		})
	}
	// Los campos por debajo de la precisión no se exigen: momentOf da mes y
	// día 0 para «2020», y aquí el año solo ya es un valor (plan 008 §1.2).
	if _, err := dvYear(2020).Range(nil); err != nil {
		t.Errorf("year-only value: %v", err)
	}
}

// Test 4b: los límites de la salida.
func TestDateValueOutputLimits(t *testing.T) {
	runRangeCases(t, []rangeCase{
		// El año 0001 en UTC empieza en el valor cero de time.Time.
		{"year 1", dvYear(1), "", "0001-01-01T00:00:00Z", "0002-01-01T00:00:00Z", searchindex.PrecisionYear},
		// El 9999 termina en el año 10000.
		{"year 9999", dvYear(9999), "", "9999-01-01T00:00:00Z", "10000-01-01T00:00:00Z", searchindex.PrecisionYear},
		{"day 9999-12-31", dvDay(9999, 12, 31), "", "9999-12-31T00:00:00Z", "10000-01-01T00:00:00Z", searchindex.PrecisionDay},
		// 9999-12-31T23:59:60Z es válido aquí: el segundo que sigue a 23:59:59.
		{"leap second at the end of 9999",
			zoned(dvTime(searchindex.PrecisionSecond, 9999, 12, 31, 23, 59, 60, 0), 0),
			"", "10000-01-01T00:00:00Z", "10000-01-01T00:00:01Z", searchindex.PrecisionSecond},
	})
	got, err := dvYear(1).Range(nil)
	if err != nil || !got.Start.Equal(time.Time{}) {
		t.Errorf("year 1 starts at %v (%v), want time.Time{}", got.Start, err)
	}
}

// Test 4b: cada error con errors.Is, la clasificación por precisión y el
// DateRange cero con error.
func TestDateValueErrors(t *testing.T) {
	sentinels := []error{searchindex.ErrInvalidDateValue, searchindex.ErrNoLocalTime, searchindex.ErrNoLocalDay, searchindex.ErrZoneData}
	cases := []struct {
		name string
		v    searchindex.DateValue
		loc  string
		want error
	}{
		{"invalid", dvMonth(2020, 13), "", searchindex.ErrInvalidDateValue},
		// Pacific/Apia, 30-12-2011: el día no existe. Con precisión de día,
		// mes o año, lo que falta es el día; con hora, la hora local.
		{"Apia day", dvDay(2011, 12, 30), "Pacific/Apia", searchindex.ErrNoLocalDay},
		{"Apia hour", dvTime(searchindex.PrecisionHour, 2011, 12, 30, 12, 0, 0, 0), "Pacific/Apia", searchindex.ErrNoLocalTime},
		{"Apia minute", dvTime(searchindex.PrecisionMinute, 2011, 12, 30, 12, 0, 0, 0), "Pacific/Apia", searchindex.ErrNoLocalTime},
		{"Apia second", dvTime(searchindex.PrecisionSecond, 2011, 12, 30, 12, 0, 0, 0), "Pacific/Apia", searchindex.ErrNoLocalTime},
		{"Apia millisecond", dvTime(searchindex.PrecisionMillisecond, 2011, 12, 30, 12, 0, 0, 5), "Pacific/Apia", searchindex.ErrNoLocalTime},
		{"gap in Santiago", dvTime(searchindex.PrecisionSecond, 2026, 9, 6, 0, 30, 0, 0), "America/Santiago", searchindex.ErrNoLocalTime},
		// La validación va antes que la zona: el 30-12-2011 con el mes 13 es inválido.
		{"validation precedes the zone", dvDay(2011, 13, 30), "Pacific/Apia", searchindex.ErrInvalidDateValue},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.v.Range(locOf(t, c.loc))
			for _, s := range sentinels {
				if errors.Is(err, s) != (s == c.want) {
					t.Errorf("Range = %s, %v: errors.Is(err, %v) = %v", show(got), err, s, !(s == c.want))
				}
			}
			if got != (searchindex.DateRange{}) {
				t.Errorf("with an error Range returned %s, want the zero DateRange", show(got))
			}
		})
	}
	// Un valor con zona no pasa por el día que no existe en loc: el mismo
	// día con offset se lee en el offset.
	if got, err := zoned(dvDay(2011, 12, 30), -600).Range(locOf(t, "Pacific/Apia")); err != nil || got.Start.IsZero() {
		t.Errorf("30-12-2011 with its own offset = %s, %v, want a range", show(got), err)
	}
	t.Run("zone data", func(t *testing.T) {
		// Chicago, 2040-12-31: el defecto de golang/go#81583 (como
		// TestZoneDataDefectIsReported); con Go corregido, el día es el de la regla.
		chicago := zone(t, "America/Chicago")
		defective := false
		mid := time.Date(2040, 12, 31, 0, 0, 0, 0, time.UTC)
		for at := mid.Add(-24 * time.Hour); at.Before(mid.Add(48 * time.Hour)); at = at.Add(time.Hour) {
			if _, end := at.In(chicago).ZoneBounds(); !end.IsZero() && !end.After(at) {
				defective = true
			}
		}
		got, err := dvDay(2040, 12, 31).Range(chicago)
		if defective {
			if !errors.Is(err, searchindex.ErrZoneData) || got != (searchindex.DateRange{}) {
				t.Errorf("Range = %s, %v, want ErrZoneData and the zero DateRange", show(got), err)
			}
			// ErrZoneData no es ErrInvalidDateValue: el consumidor responde 500, no 400.
			if errors.Is(err, searchindex.ErrInvalidDateValue) {
				t.Error("ErrZoneData must not be ErrInvalidDateValue")
			}
			// El borde (TestZoneBoundsDefectEdges): el 29-12 sí tiene límites.
			if _, err := dvDay(2040, 12, 29).Range(chicago); err != nil {
				t.Errorf("2040-12-29 in Chicago: %v", err)
			}
			return
		}
		if err != nil || !got.Start.Equal(at(t, "2040-12-31T06:00:00Z")) || !got.End.Equal(at(t, "2041-01-01T06:00:00Z")) {
			t.Errorf("Range = %s, %v, want [2040-12-31T06:00:00Z, 2041-01-01T06:00:00Z)", show(got), err)
		}
	})
}

// --- Test 1: equivalencia con Extract (el adaptador) -------------------------

var dateTextPattern = regexp.MustCompile(`^(\d{4})(?:-(\d\d)(?:-(\d\d)(?:T(\d\d)(?::(\d\d)(?::(\d\d)(?:\.(\d+))?)?)?(Z|[+-]\d\d:\d\d)?)?)?)?$`)

// dateValueOf lee un texto con un lector propio del test (no momentOf): la
// gramática de dateTime de datatypes.html, con precisión desde la izquierda. ok
// es falso si el texto no es de esa forma; los campos pueden estar fuera de
// rango, y eso lo juzga Range.
func dateValueOf(text string) (searchindex.DateValue, bool) {
	m := dateTextPattern.FindStringSubmatch(text)
	if m == nil {
		return searchindex.DateValue{}, false
	}
	var v searchindex.DateValue
	num := func(s string) int {
		n, _ := strconv.Atoi(s)
		return n
	}
	v.Year, v.Precision = num(m[1]), searchindex.PrecisionYear
	for i, step := range []struct {
		p   searchindex.Precision
		set func(int)
	}{
		{searchindex.PrecisionMonth, func(n int) { v.Month = n }},
		{searchindex.PrecisionDay, func(n int) { v.Day = n }},
		{searchindex.PrecisionHour, func(n int) { v.Hour = n }},
		{searchindex.PrecisionMinute, func(n int) { v.Minute = n }},
		{searchindex.PrecisionSecond, func(n int) { v.Second = n }},
	} {
		if m[i+2] == "" {
			break
		}
		v.Precision = step.p
		step.set(num(m[i+2]))
	}
	if m[7] != "" {
		v.Precision = searchindex.PrecisionMillisecond
		v.Millisecond = num((m[7] + "00")[:3])
	}
	if z := m[8]; z != "" {
		v.HasZone = true
		if z != "Z" {
			sign := 1
			if z[0] == '-' {
				sign = -1
			}
			v.OffsetMinutes = sign * (num(z[1:3])*60 + num(z[4:6]))
		}
	}
	return v, true
}

// extractedRange corre Extract sobre el texto y lo traduce al error que Range
// tiene que dar, o al intervalo.
func extractedRange(t *testing.T, e *searchindex.Extractor, text string, loc *time.Location) (searchindex.DateRange, error, bool) {
	t.Helper()
	res, err := e.Extract("Observation", []byte(obs("effectiveDateTime", strconv.Quote(text))), loc)
	if err != nil {
		t.Fatalf("Extract(%q): %v", text, err)
	}
	for _, w := range res.Warnings {
		switch w.Reason {
		case wantNoLocalTime:
			return searchindex.DateRange{}, searchindex.ErrNoLocalTime, true
		case wantNoLocalDay:
			return searchindex.DateRange{}, searchindex.ErrNoLocalDay, true
		case wantZoneData:
			return searchindex.DateRange{}, searchindex.ErrZoneData, true
		case wantUnparseable:
			return searchindex.DateRange{}, searchindex.ErrInvalidDateValue, true
		}
	}
	got := res.Index.Dates["date"]
	if len(got) != 1 {
		t.Fatalf("Extract(%q) gave %d ranges and warnings %v", text, len(got), res.Warnings)
	}
	return got[0], nil, true
}

// checkEquivalent compara, para un texto y una zona, lo que da Extract con lo
// que da Range del valor leído con el lector del test. false si el texto no
// está en el dominio común.
func checkEquivalent(t *testing.T, e *searchindex.Extractor, text string, loc *time.Location) bool {
	t.Helper()
	v, ok := dateValueOf(text)
	if !ok {
		return false
	}
	want, wantErr, _ := extractedRange(t, e, text, loc)
	got, err := v.Range(loc)
	switch {
	case wantErr != nil:
		if !errors.Is(err, wantErr) {
			t.Errorf("%q in %v: Extract rejects it (%v), Range = %s, %v", text, loc, wantErr, show(got), err)
		}
	case err != nil:
		t.Errorf("%q in %v: Extract gives %s, Range fails: %v", text, loc, show(want), err)
	case !got.Start.Equal(want.Start) || !got.End.Equal(want.End) || got.OpenStart != want.OpenStart ||
		got.OpenEnd != want.OpenEnd || got.Precision != want.Precision:
		t.Errorf("%q in %v: Extract gives %s, Range %s", text, loc, show(want), show(got))
	}
	return true
}

var equivalenceZones = []string{"", "America/Santiago", "America/Havana", "Pacific/Apia"}

// extraDateTexts: formas de borde que los corpus no traen: el día que no
// existe en Apia, una hora que no existe y una que se repite, el segundo
// intercalar, los extremos del año y fechas fuera del calendario.
var extraDateTexts = []string{
	"2011-12-30", "2011-12-30T10:00:00", "2011-12-30T10:00:00Z", "2011-12", "2011",
	"2026-09-06", "2026-09-06T00:30:00", "2026-04-04", "2026-04-04T23:30:00", "2026-04-04T23:30:00.250",
	"2025-11-02", "2025-11-02T00:30:00",
	"2016-12-31T23:59:60Z", "0001", "0001-01-01", "9999", "9999-12-31T23:59:59Z",
	"2020-02-30", "2020-13", "2020-01-15T24:00:00Z", "0000", "2021-02-29", "2020-01-15T10:30:00+14:00",
	"2020-01-15T10:30:00-12:00", "2020-01-15T10:30:00.1234567891Z", "2040-12-31", "2040-12-30",
	"2020-01-15T10:30", "2020-01-15T10",
}

// datesInVerdicts: los textos de date-forms/*, la muestra de formas y pares de
// Period que juzga HL7.
func datesInVerdicts(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join("testdata", "hl7", "date-forms-*.jsonl"))
	if len(files) == 0 {
		t.Fatal("no testdata/hl7/date-forms-*.jsonl")
	}
	seen := map[string]bool{}
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var row struct{ Key string }
			if json.Unmarshal(sc.Bytes(), &row) != nil || !strings.HasPrefix(row.Key, "date-forms/") {
				continue
			}
			parts := strings.Split(row.Key, "/")
			for _, p := range parts[2:] {
				seen[p] = true
			}
		}
		f.Close()
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Test 1: comprueba el adaptador (dateTime → DateValue → Range contra
// Extract), no la aritmética: las dos rutas terminan en expand. La aritmética
// la comprueban los esperados escritos a mano.
func TestDateValueMatchesExtract(t *testing.T) {
	texts := slices.Clone(extraDateTexts)
	for _, f := range dateForms {
		texts = append(texts, f.text)
	}
	texts = append(texts, substitutionForms()...)
	for _, p := range periodPairs {
		texts = append(texts, p[0], p[1])
	}
	texts = append(texts, datesInVerdicts(t)...)
	slices.Sort(texts)
	texts = slices.Compact(texts)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			checked := 0
			for _, z := range equivalenceZones {
				loc := locOf(t, z)
				for _, text := range texts {
					if checkEquivalent(t, e, text, loc) {
						checked++
					}
				}
			}
			t.Logf("%s: %d texts x %d zones, %d compared", v.name, len(texts), len(equivalenceZones), checked)
			if checked == 0 {
				t.Fatal("nothing compared")
			}
		})
	}
}

// walkStrings reúne las cadenas de un JSON que son de la forma de una fecha.
func walkStrings(x any, out map[string]bool) {
	switch x := x.(type) {
	case string:
		if dateTextPattern.MatchString(x) {
			out[x] = true
		}
	case []any:
		for _, e := range x {
			walkStrings(e, out)
		}
	case map[string]any:
		for _, e := range x {
			walkStrings(e, out)
		}
	}
}

// TestDateValueMatchesExtractOfficialExamples: lo mismo con cada valor de
// forma de fecha de los ejemplos oficiales de HL7 de cada versión (necesita
// SEARCHINDEX_PACKAGES).
func TestDateValueMatchesExtractOfficialExamples(t *testing.T) {
	dir := packagesDir(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			e := newExtractor(t, v)
			set := map[string]bool{}
			for _, ex := range readExamples(t, filepath.Join(dir, examplePackages[v.name])) {
				var doc any
				if json.Unmarshal(ex.raw, &doc) == nil {
					walkStrings(doc, set)
				}
			}
			texts := make([]string, 0, len(set))
			for s := range set {
				texts = append(texts, s)
			}
			sort.Strings(texts)
			// Las zonas con DST, y UTC, sobre cada valor único.
			zones := []*time.Location{nil, zone(t, "America/Santiago"), zone(t, "America/Havana"), zone(t, "Pacific/Apia")}
			compared := 0
			for _, loc := range zones {
				for _, text := range texts {
					if checkEquivalent(t, e, text, loc) {
						compared++
					}
				}
			}
			t.Logf("%s: %d distinct date-shaped values, %d comparisons", v.name, len(texts), compared)
		})
	}
}

// --- Test 4c: Extract no cambia ------------------------------------------------

// La validación nueva vive solo en Range (plan 008 §1.1): Extract sigue con
// sus pérdidas conocidas, sus advertencias y el día que no existe como límite
// de un Period.
func TestDateValueExtractUnchanged(t *testing.T) {
	apia := zone(t, "Pacific/Apia")
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		// 1. Pérdida conocida de fhirpath: «2020T10:30:00Z» se indexa sin
		// advertencia, aunque Range no lo recibiría (no es un DateValue).
		r := extract(t, e, obs("effectiveDateTime", `"2020T10:30:00Z"`))
		if len(r.Index.Dates["date"]) != 1 || len(r.Warnings) != 0 {
			t.Errorf("2020T10:30:00Z: %v, warnings %v, want one range and no warnings (known loss)", r.Index.Dates["date"], r.Warnings)
		}
		// 2. Las advertencias de forma inválida siguen: se indexa con su precisión.
		r = extract(t, e, obs("effectiveDateTime", `"2020-01-15T10:30Z"`))
		if len(r.Index.Dates["date"]) != 1 || len(r.Warnings) != 1 || r.Warnings[0].Reason != wantInvalidForm {
			t.Errorf("2020-01-15T10:30Z: %v, warnings %v, want one range and %q", r.Index.Dates["date"], r.Warnings, wantInvalidForm)
		}
		// 3. Un Period con un límite en el día que no existe (Apia, 30-12-2011):
		// empieza el día siguiente, a las 10:00Z, y termina al fin del 31.
		res, err := e.Extract("Observation", []byte(obs("effectivePeriod", `{"start":"2011-12-30","end":"2011-12-31"}`)), apia)
		if err != nil {
			t.Fatal(err)
		}
		want := closed(at(t, "2011-12-30T10:00:00Z"), at(t, "2011-12-31T10:00:00Z"), searchindex.PrecisionNone)
		got := res.Index.Dates["date"]
		if len(got) != 1 || show(got[0]) != show(want) || len(res.Warnings) != 0 {
			t.Errorf("Period from the day that does not exist: %v, warnings %v, want %s", got, res.Warnings, show(want))
		}
		// Y el primitivo en ese día sigue sin entrada y con su advertencia.
		res, err = e.Extract("Observation", []byte(obs("effectiveDateTime", `"2011-12-30"`)), apia)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Index.Dates["date"]) != 0 || len(res.Warnings) != 1 || res.Warnings[0].Reason != wantNoLocalDay {
			t.Errorf("2011-12-30 in Apia: %v, warnings %v, want no range and %q", res.Index.Dates["date"], res.Warnings, wantNoLocalDay)
		}
	})
}

// --- Test 5: fuzzing ----------------------------------------------------------

// FuzzDateValueRange: ningún pánico; con error, el DateRange es el cero y el
// error es uno de los cuatro; sin error, Start < End; y un valor con zona no
// depende de loc.
func FuzzDateValueRange(f *testing.F) {
	for _, s := range [][]int{
		{2013, 1, 10, 0, 0, 0, 0, 3, 0, 0},
		{2013, 1, 10, 10, 30, 0, 0, 5, 1, 330},
		{2016, 12, 31, 23, 59, 60, 0, 6, 1, 0},
		{2011, 12, 30, 12, 0, 0, 0, 5, 0, 0},
		{2011, 12, 30, 0, 0, 0, 0, 3, 0, 0},
		{2026, 4, 4, 23, 30, 0, 0, 5, 0, 0},
		{2040, 12, 31, 0, 0, 0, 0, 3, 0, 0},
		{9999, 12, 31, 23, 59, 60, 999, 7, 1, 840},
		{1, 1, 1, 0, 0, 0, 0, 1, 1, -840},
		{2020, 2, 30, 0, 0, 0, 0, 3, 0, 0},
		{2020, 13, 1, 0, 0, 0, 0, 2, 0, 900},
	} {
		f.Add(s[0], s[1], s[2], s[3], s[4], s[5], s[6], s[7], s[8], s[9])
	}
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		f.Skip(err)
	}
	apia, _ := time.LoadLocation("Pacific/Apia")
	sentinels := []error{searchindex.ErrInvalidDateValue, searchindex.ErrNoLocalTime, searchindex.ErrNoLocalDay, searchindex.ErrZoneData}
	f.Fuzz(func(t *testing.T, y, mo, d, h, mi, s, ms, prec, zoneFlag, offset int) {
		v := searchindex.DateValue{
			Year: y, Month: mo, Day: d, Hour: h, Minute: mi, Second: s, Millisecond: ms,
			Precision: searchindex.Precision(prec), HasZone: zoneFlag != 0, OffsetMinutes: offset,
		}
		var results []searchindex.DateRange
		for _, loc := range []*time.Location{nil, time.UTC, santiago, apia} {
			r, err := v.Range(loc)
			if err != nil {
				if r != (searchindex.DateRange{}) {
					t.Fatalf("%+v: error %v with a non-zero range %s", v, err, show(r))
				}
				if !slices.ContainsFunc(sentinels, func(s error) bool { return errors.Is(err, s) }) {
					t.Fatalf("%+v: %v is not one of the contract's errors", v, err)
				}
				continue
			}
			if !r.Start.Before(r.End) {
				t.Fatalf("%+v: empty or inverted range %s without an error", v, show(r))
			}
			if r.OpenStart || r.OpenEnd || r.Precision != v.Precision {
				t.Fatalf("%+v: %s: open bound or a different precision", v, show(r))
			}
			if v.HasZone {
				results = append(results, r)
			}
		}
		// Con zona, loc no importa (y sin ella, ninguna zona da error de zona).
		for _, r := range results[min(1, len(results)):] {
			if r != results[0] && (!r.Start.Equal(results[0].Start) || !r.End.Equal(results[0].End)) {
				t.Fatalf("%+v: a value with a zone depends on loc: %s and %s", v, show(r), show(results[0]))
			}
		}
		if v.HasZone && len(results) != 0 && len(results) != 4 {
			t.Fatalf("%+v: a value with a zone fails in some zones only", v)
		}
	})
}
