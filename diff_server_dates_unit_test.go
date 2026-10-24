package searchindex_test

// Casos a mano de compareDates (plan 002 §11.3): por clase, uno positivo y al
// menos uno negativo, y el emparejamiento (duplicar, perder, permutar,
// ignorar End o la precisión). Los valores de server salen de su código en
// 35459972 (extractor.go:852-1157): un valor con hora es un punto, un día va
// hasta el siguiente menos 1 ns y un Period abierto lleva los centinelas
// 1000-01-01T00:00:00Z y 9999-12-31T23:59:59Z. Los de searchindex, de R4
// search.html §3.1.1.4.7 y la ADR-008, en UTC.

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
)

func tm(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

// od es un valor de server: DateEnd inclusivo.
func od(start, end, precision string) oldDate {
	return oldDate{Param: "x", Start: start, End: end, Precision: precision}
}

func dr(start, end string, p searchindex.Precision) searchindex.DateRange {
	r := searchindex.DateRange{Precision: p}
	if start == "" {
		r.OpenStart = true
	} else {
		r.Start = tm(start)
	}
	if end == "" {
		r.OpenEnd = true
	} else {
		r.End = tm(end)
	}
	return r
}

const (
	dayEnd15     = "2020-01-15T23:59:59.999999999Z"
	sentinel1000 = "1000-01-01T00:00:00Z"
	sentinel9999 = "9999-12-31T23:59:59Z"
)

// year10000: el fin del año 9999; RFC 3339 no escribe años de cinco cifras.
var year10000 = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)

func TestDiffDateClasses(t *testing.T) {
	plain := searchindex.SearchParameter{Code: "x", Type: "date", Expression: "Observation.effective"}
	perElement := searchindex.SearchParameter{Code: "x", Type: "date", Expression: "Observation.component.where(code.exists()).effective"}
	dates := func(old []oldDate, got ...searchindex.DateRange) func(cmpCtx) {
		return func(c cmpCtx) { compareDates(c, old, got) }
	}
	day15 := dr("2020-01-15T00:00:00Z", "2020-01-16T00:00:00Z", searchindex.PrecisionDay)
	oldDay15 := od("2020-01-15T00:00:00Z", dayEnd15, "YMD")
	at := "2020-01-15T10:30:00Z"
	at2 := "2020-01-15T11:00:00Z"
	for _, tc := range []struct {
		name    string
		sp      searchindex.SearchParameter
		f       func(cmpCtx)
		raw     []string
		classes []string // nil: el caso no se explica
	}{
		// Igual: Start, End = DateEnd + 1 ns y la precisión.
		{"day equal", plain, dates([]oldDate{oldDay15}, day15), []string{`"2020-01-15"`}, []string{}},
		{"day End off by 1 ns", plain, dates([]oldDate{oldDay15}, dr("2020-01-15T00:00:00Z", "2020-01-16T00:00:00.000000001Z", searchindex.PrecisionDay)), []string{`"2020-01-15"`}, nil},
		{"day with another precision", plain, dates([]oldDate{oldDay15}, dr("2020-01-15T00:00:00Z", "2020-01-16T00:00:00Z", searchindex.PrecisionMonth)), []string{`"2020-01-15"`}, nil},
		{"server precision YM for a day", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", dayEnd15, "YM")}, day15), []string{`"2020-01-15"`}, nil},
		{"Period of days equal", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", "2020-01-20T23:59:59.999999999Z", "YMD")}, dr("2020-01-15T00:00:00Z", "2020-01-21T00:00:00Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15","end":"2020-01-20"}`}, []string{}},
		{"Period precision not its start's", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", "2020-01-20T23:59:59.999999999Z", "YM")}, dr("2020-01-15T00:00:00Z", "2020-01-21T00:00:00Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15","end":"2020-01-20"}`}, nil},
		{"Period equal without its raw object", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", "2020-01-20T23:59:59.999999999Z", "YMD")}, dr("2020-01-15T00:00:00Z", "2020-01-21T00:00:00Z", searchindex.PrecisionNone)), []string{`"2020-01-15"`}, nil},

		// C1: server da un punto; searchindex, el ancho de la precisión.
		{"C1 second", plain, dates([]oldDate{od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)), []string{`"` + at + `"`}, []string{classDateTimedEnd}},
		{"C1 millisecond", plain, dates([]oldDate{od("2020-01-15T10:30:00.123Z", "2020-01-15T10:30:00.123Z", "YMDT")}, dr("2020-01-15T10:30:00.123Z", "2020-01-15T10:30:00.124Z", searchindex.PrecisionMillisecond)), []string{`"2020-01-15T10:30:00.123Z"`}, []string{classDateTimedEnd}},
		{"C1 with the millisecond width on a second", plain, dates([]oldDate{od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:00.001Z", searchindex.PrecisionSecond)), []string{`"` + at + `"`}, nil},
		{"C1 with another precision", plain, dates([]oldDate{od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionMillisecond)), []string{`"` + at + `"`}, nil},
		{"C1 without a time in raw", plain, dates([]oldDate{od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)), []string{`"2020-01-15"`}, nil},
		{"C1 in a Period end", plain, dates([]oldDate{od(at, at2, "YMDT")}, dr(at, "2020-01-15T11:00:01Z", searchindex.PrecisionNone)), []string{`{"start":"` + at + `","end":"` + at2 + `"}`}, []string{classDateTimedEnd}},
		{"C1 in a Period with another start", plain, dates([]oldDate{od(at, at2, "YMDT")}, dr("2020-01-15T10:30:01Z", "2020-01-15T11:00:01Z", searchindex.PrecisionNone)), []string{`{"start":"` + at + `","end":"` + at2 + `"}`}, nil},

		// C2: centinela contra límite abierto; los años reales 1000 y 9999
		// son controles cerrados.
		{"C2 open end", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", sentinel9999, "YMD")}, dr("2020-01-15T00:00:00Z", "", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15"}`}, []string{classDateSentinel}},
		{"C2 open start", plain, dates([]oldDate{od(sentinel1000, dayEnd15, "YMD")}, dr("", "2020-01-16T00:00:00Z", searchindex.PrecisionNone)), []string{`{"end":"2020-01-15"}`}, []string{classDateSentinel}},
		{"C2 open end with another sentinel", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", "9999-12-31T23:59:59.999999999Z", "YMD")}, dr("2020-01-15T00:00:00Z", "", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15"}`}, nil},
		{"C2 open end with another start", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", sentinel9999, "YMD")}, dr("2020-01-16T00:00:00Z", "", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15"}`}, nil},
		{"C2 open end while raw has it", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", sentinel9999, "YMD")}, dr("2020-01-15T00:00:00Z", "", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15","end":"9999"}`}, nil},
		{"year 9999 closed", plain, dates([]oldDate{od("2020-01-01T00:00:00Z", "9999-12-31T23:59:59.999999999Z", "Y")}, searchindex.DateRange{Start: tm("2020-01-01T00:00:00Z"), End: year10000}), []string{`{"start":"2020","end":"9999"}`}, []string{}},
		{"year 1000 closed", plain, dates([]oldDate{od(sentinel1000, "2020-12-31T23:59:59.999999999Z", "Y")}, dr(sentinel1000, "2021-01-01T00:00:00Z", searchindex.PrecisionNone)), []string{`{"start":"1000","end":"2020"}`}, []string{}},
		{"year 1000 left open", plain, dates([]oldDate{od(sentinel1000, "2020-12-31T23:59:59.999999999Z", "Y")}, dr("", "2021-01-01T00:00:00Z", searchindex.PrecisionNone)), []string{`{"start":"1000","end":"2020"}`}, nil},

		// C3: el centinela descarta un Period con un solo límite.
		{"C3 end before 1000", plain, dates(nil, dr("", "0999-06-02T00:00:00Z", searchindex.PrecisionNone)), []string{`{"end":"0999-06-01"}`}, []string{classDateSentinelDrop}},
		{"C3 start after the upper sentinel", plain, dates(nil, dr("9999-12-31T23:59:59.5Z", "", searchindex.PrecisionNone)), []string{`{"start":"9999-12-31T23:59:59.500Z"}`}, []string{classDateSentinelDrop}},
		{"C3 claimed for an end server keeps", plain, dates(nil, dr("", "1500-06-02T00:00:00Z", searchindex.PrecisionNone)), []string{`{"end":"1500-06-01"}`}, nil},

		// C4: Timing, recalculado entero.
		{"C4 events", plain, dates(nil, dr("2020-01-15T00:00:00Z", "2020-01-20T10:00:01Z", searchindex.PrecisionNone)), []string{`{"event":["2020-01-15","2020-01-20T10:00:00Z"]}`}, []string{classDateTiming}},
		{"C4 open boundsPeriod", plain, dates(nil, dr("2020-01-10T00:00:00Z", "", searchindex.PrecisionNone)), []string{`{"event":["2020-01-15"],"repeat":{"boundsPeriod":{"start":"2020-01-10"}}}`}, []string{classDateTiming}},
		{"C4 unreadable event in the middle", plain, dates(nil, dr("2020-01-15T00:00:00Z", "2020-01-21T00:00:00Z", searchindex.PrecisionNone)), []string{`{"event":["2020-01-15","nope","2020-01-20"]}`}, []string{classDateTiming}},
		{"C4 hull without the event width", plain, dates(nil, dr("2020-01-15T00:00:00Z", "2020-01-20T10:00:00Z", searchindex.PrecisionNone)), []string{`{"event":["2020-01-15","2020-01-20T10:00:00Z"]}`}, nil},
		{"C4 hull that ignores boundsPeriod", plain, dates(nil, dr("2020-01-15T00:00:00Z", "2020-01-16T00:00:00Z", searchindex.PrecisionNone)), []string{`{"event":["2020-01-15"],"repeat":{"boundsPeriod":{"start":"2020-01-10"}}}`}, nil},

		// C5: invertido por menos del ancho.
		{"C5", plain, dates(nil, dr("2020-01-15T10:30:00.5Z", "2020-01-15T10:30:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15T10:30:00.500Z","end":"2020-01-15T10:30:00Z"}`}, []string{classDateInverted}},
		{"C5 inverted by more than the width", plain, dates(nil, dr("2020-01-15T10:30:02Z", "2020-01-15T10:30:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15T10:30:02Z","end":"2020-01-15T10:30:00Z"}`}, nil},

		// C6: el límite sin zona se lee en el offset del otro.
		{"C6 end without zone", plain, dates([]oldDate{od("2020-01-15T05:00:00Z", "2020-01-15T12:00:00Z", "YMDT")}, dr("2020-01-15T05:00:00Z", "2020-01-15T07:00:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15T10:00:00+05:00","end":"2020-01-15T12:00:00"}`}, []string{classDateTimedEnd, classDateMixedZone}},
		{"C6 end read in UTC", plain, dates([]oldDate{od("2020-01-15T05:00:00Z", "2020-01-15T12:00:00Z", "YMDT")}, dr("2020-01-15T05:00:00Z", "2020-01-15T12:00:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15T10:00:00+05:00","end":"2020-01-15T12:00:00"}`}, nil},
		// Ronda 2, Fable R2-2: con «Z», leer en el offset del otro límite es
		// leer en UTC, como server; no hay zona mixta que explicar.
		{"C6 with Z is no mixed zone", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", "2020-01-16T10:00:00Z", "YMD")}, dr("2020-01-15T00:00:00Z", "2020-01-16T10:00:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15","end":"2020-01-16T10:00:00Z"}`}, []string{classDateTimedEnd}},
		{"C6 start day without zone", plain, dates([]oldDate{od("2020-01-15T00:00:00Z", "2020-01-16T05:00:00Z", "YMD")}, dr("2020-01-14T19:00:00Z", "2020-01-16T05:00:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15","end":"2020-01-16T10:00:00+05:00"}`}, []string{classDateTimedEnd, classDateMixedZone}},

		// C7: la evaluación por elemento de server pierde lo que raw trae.
		{"C7", perElement, dates(nil, day15), []string{`"2020-01-15"`}, []string{classDatePerElement}},
		{"C7 without the trigger", plain, dates(nil, day15), []string{`"2020-01-15"`}, nil},
		{"C7 with a value raw does not have", perElement, dates(nil, day15), []string{`"2020-01-16"`}, nil},

		// Emparejamiento.
		// Un valor de raw sin lado de server (Timing, C7) tampoco justifica dos
		// intervalos.
		{"Timing used twice", plain, dates(nil, dr("2020-01-15T00:00:00Z", "2020-01-16T00:00:00Z", searchindex.PrecisionNone), dr("2020-01-15T00:00:00Z", "2020-01-16T00:00:00Z", searchindex.PrecisionNone)), []string{`{"event":["2020-01-15"]}`}, nil},
		{"C7 raw used twice", perElement, dates(nil, day15, day15), []string{`"2020-01-15"`}, nil},
		// Ronda 1, Fable F4: los bordes de la inversión. server conserva un
		// Period con los dos límites en el mismo instante (upper no es
		// anterior a lower), y searchindex le da el ancho del segundo.
		{"Period equal instants", plain, dates([]oldDate{od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15T10:30:00Z","end":"2020-01-15T10:30:00Z"}`}, []string{classDateTimedEnd}},
		// Invertido por exactamente el ancho: End(end) == Start(start), y los
		// dos lados lo descartan. Un intervalo vacío no se explica.
		{"inverted by exactly the width", plain, dates(nil, dr("2020-01-15T10:30:01Z", "2020-01-15T10:30:01Z", searchindex.PrecisionNone)), []string{`{"start":"2020-01-15T10:30:01Z","end":"2020-01-15T10:30:00Z"}`}, nil},
		{"inverted by exactly the width, nothing on either side", plain, dates(nil), []string{`{"start":"2020-01-15T10:30:01Z","end":"2020-01-15T10:30:00Z"}`}, []string{}},
		// Ronda 1, Fable F8: C7 no cambia la clase de un Timing, que server
		// tampoco lee. Dos valores C7, para que las tres clases sean tres
		// diferencias y no una con dos clases.
		{"C7 with a Timing", perElement, dates(nil, day15, dr("2020-01-16T00:00:00Z", "2020-01-17T00:00:00Z", searchindex.PrecisionDay), dr("2020-01-20T00:00:00Z", "2020-01-21T00:00:00Z", searchindex.PrecisionNone)), []string{`"2020-01-15"`, `"2020-01-16"`, `{"event":["2020-01-20"]}`}, []string{classDatePerElement, classDatePerElement, classDateTiming}},
		{"raw used twice", plain, dates([]oldDate{od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond), dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)), []string{`"` + at + `"`}, nil},
		{"searchindex loses one", plain, dates([]oldDate{od(at, at, "YMDT"), od(at2, at2, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)), []string{`"` + at + `"`, `"` + at2 + `"`}, nil},
		{"permuted ends", plain, dates([]oldDate{od(at, at, "YMDT"), od(at2, at2, "YMDT")}, dr(at, "2020-01-15T11:00:01Z", searchindex.PrecisionSecond), dr(at2, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)), []string{`"` + at + `"`, `"` + at2 + `"`}, nil},
		{"two equal values", plain, dates([]oldDate{od(at, at, "YMDT"), od(at, at, "YMDT")}, dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond), dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)), []string{`"` + at + `"`, `"` + at + `"`}, []string{classDateTimedEnd, classDateTimedEnd}},
		{"equal pair lost on one side", plain, dates([]oldDate{oldDay15, oldDay15}, day15), []string{`"2020-01-15"`, `"2020-01-15"`}, nil},
		{"server value without a pair", plain, dates([]oldDate{oldDay15, od("2020-01-16T00:00:00Z", "2020-01-16T23:59:59.999999999Z", "YMD")}, day15), []string{`"2020-01-15"`}, nil},
	} {
		d := diffOf(tc.f, tc.sp, tc.raw...)
		if (tc.classes == nil) != (len(d.unexplained) > 0) {
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
			continue
		}
		if tc.classes == nil {
			continue
		}
		var got []string
		for class, n := range d.classes {
			for range n {
				got = append(got, class)
			}
		}
		want := slices.Clone(tc.classes)
		if len(want) == 2 && want[0] != want[1] {
			// Una diferencia con dos clases cuenta una vez, con las dos.
			want = []string{dateClasses(want...)}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: classes %v, want %v", tc.name, got, want)
		}
	}
}

// Las clases que agregó la primera corrida del diferencial (plan 002 §11.7):
// la rama de la unión que pierde server, el string que server lee como fecha
// y la expresión distinta de server.
func TestDiffDateClassesFromTheFirstRun(t *testing.T) {
	union := searchindex.SearchParameter{Code: "x", Type: "date", URL: "u", Expression: "MedicationRequest.dosageInstruction.timing.event | (MedicationRequest.dosageInstruction.timing.repeat.bounds.ofType(Period))"}
	plain := searchindex.SearchParameter{Code: "x", Type: "date", URL: "u", Expression: "CarePlan.activity.detail.scheduled"}
	day1 := dr("2020-01-01T00:00:00Z", "2020-01-02T00:00:00Z", searchindex.PrecisionDay)
	oldDay1 := od("2020-01-01T00:00:00Z", "2020-01-01T23:59:59.999999999Z", "YMD")
	period := dr("2020-01-01T00:00:00Z", "2020-01-11T00:00:00Z", searchindex.PrecisionNone)
	stamp := "2011-06-27T09:30:10+01:00"
	oldStamp := od("2011-06-27T08:30:10Z", "2011-06-27T08:30:10Z", "YMDT")
	for _, tc := range []struct {
		name        string
		sp          searchindex.SearchParameter
		old         []oldDate
		got         []searchindex.DateRange
		raw         []string
		expression  string // la de server; vacía: la misma
		unsupported bool   // searchindex reportó un string en Unsupported
		class       string // vacía: el caso no se explica
	}{
		{"union branch lost", union, []oldDate{oldDay1}, []searchindex.DateRange{day1, period}, []string{`"2020-01-01"`, `{"start":"2020-01-01","end":"2020-01-10"}`}, "", false, classDateUnionLoss},
		{"union branch lost without the trigger", plain, []oldDate{oldDay1}, []searchindex.DateRange{day1, period}, []string{`"2020-01-01"`, `{"start":"2020-01-01","end":"2020-01-10"}`}, "", false, ""},
		{"union branch lost with another Period", union, []oldDate{oldDay1}, []searchindex.DateRange{day1, period}, []string{`"2020-01-01"`, `{"start":"2020-01-01","end":"2020-01-11"}`}, "", false, ""},
		{"string read as a date", plain, []oldDate{oldStamp}, nil, []string{`"` + stamp + `"`}, "", true, classDateString},
		{"string without Unsupported", plain, []oldDate{oldStamp}, nil, []string{`"` + stamp + `"`}, "", false, ""},
		{"string read as another date", plain, []oldDate{oldStamp}, nil, []string{`"2011-06-27T09:30:11+01:00"`}, "", true, ""},
		{"another expression in server", plain, nil, []searchindex.DateRange{period}, nil, "CodeSystem.extension('x').value", false, classDateDefinition},
	} {
		d := newDiffCount()
		c := cmpCtx{d: d, where: "x", sp: tc.sp, raw: rawEval{Count: len(tc.raw), Values: tc.raw, Expression: tc.expression}}
		if tc.unsupported {
			// El modelo tipa string cada valor de raw.
			c.unsupportedType = func(typ string) bool { return typ == "string" }
			c.modelStrings = func() map[string]int { return rawPrimitives(c) }
		}
		compareDates(c, tc.old, tc.got)
		if (tc.class == "") != (len(d.unexplained) > 0) || (tc.class != "" && d.classes[tc.class] != 1) {
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
		}
	}
}

// La unión de FHIRPath da una vez un valor que server repite por elemento
// (MedicationRequest con 13 dosageInstruction y el mismo event).
func TestDiffDateUnionRepeat(t *testing.T) {
	union := searchindex.SearchParameter{Code: "x", Type: "date", Expression: "MedicationRequest.dosageInstruction.timing.event | (MedicationRequest.dosageInstruction.timing.repeat.bounds.ofType(Period))"}
	plain := searchindex.SearchParameter{Code: "x", Type: "date", Expression: "MedicationRequest.dosageInstruction.timing.event"}
	at := "2020-01-15T10:30:00Z"
	point := od(at, at, "YMDT")
	got := dr(at, "2020-01-15T10:30:01Z", searchindex.PrecisionSecond)
	for _, tc := range []struct {
		name  string
		sp    searchindex.SearchParameter
		old   []oldDate
		raw   []string
		class map[string]int // nil: el caso no se explica
	}{
		{"three copies, one in raw", union, []oldDate{point, point, point}, []string{`"` + at + `"`}, map[string]int{classDateUnionRepeat: 2, classDateTimedEnd: 1}},
		{"without a union", plain, []oldDate{point, point, point}, []string{`"` + at + `"`}, nil},
		{"a copy raw does not have", union, []oldDate{point, od("2020-01-15T10:31:00Z", "2020-01-15T10:31:00Z", "YMDT")}, []string{`"` + at + `"`}, nil},
	} {
		d := diffOf(func(c cmpCtx) { compareDates(c, tc.old, []searchindex.DateRange{got}) }, tc.sp, tc.raw...)
		if (tc.class == nil) != (len(d.unexplained) > 0) || (tc.class != nil && !maps.Equal(d.classes, tc.class)) {
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
		}
	}
}

// Ronda 1 del review del 002b (plan 002 §11.11).
func TestDiffDateRound1(t *testing.T) {
	union := searchindex.SearchParameter{Code: "x", Type: "date", Expression: "MedicationRequest.dosageInstruction.timing.event | (MedicationRequest.dosageInstruction.timing.repeat.bounds.ofType(Period))"}
	plain := searchindex.SearchParameter{Code: "x", Type: "date", Expression: "Observation.effective"}
	day := func(d string) searchindex.DateRange {
		s := tm(d + "T00:00:00Z")
		return searchindex.DateRange{Start: s, End: s.AddDate(0, 0, 1), Precision: searchindex.PrecisionDay}
	}
	oldDay := func(d string) oldDate {
		s := tm(d + "T00:00:00Z")
		return od(d+"T00:00:00Z", s.AddDate(0, 0, 1).Add(-time.Nanosecond).Format(time.RFC3339Nano), "YMD")
	}
	for _, tc := range []struct {
		name string
		sp   searchindex.SearchParameter
		old  []oldDate
		got  []searchindex.DateRange
		raw  []string
		ok   bool
	}{
		// Codex 1: el valor de raw de un par igual no justifica otro intervalo.
		{"equal pair raw reused", union, []oldDate{oldDay("2020-01-15")}, []searchindex.DateRange{day("2020-01-15"), day("2020-01-15")}, []string{`"2020-01-15"`, `"2020-02-01"`}, false},
		// Codex 2: un día que no existe no es una prueba (time.Date lo
		// normaliza al 01-03); el extractor no lo indexa.
		{"Timing with a day that does not exist", plain, nil, []searchindex.DateRange{dr("2020-03-01T00:00:00Z", "2020-03-02T00:00:00Z", searchindex.PrecisionNone)}, []string{`{"event":["2020-02-30"]}`}, false},
		// Codex 2: el layout de server rechaza el segundo 60: server no da nada.
		{"leap second is no server point", plain, []oldDate{od("2017-01-01T00:00:00Z", "2017-01-01T00:00:00Z", "YMDT")}, []searchindex.DateRange{dr("2017-01-01T00:00:00Z", "2017-01-01T00:00:01Z", searchindex.PrecisionSecond)}, []string{`"2016-12-31T23:59:60Z"`}, false},
		// Codex 2: la hora 24 tampoco es una prueba (time.Date la normaliza
		// al día siguiente); ni fhirpath ni el layout de server la leen.
		{"hour 24 is no proof", plain, []oldDate{od("2020-01-16T00:00:00Z", "2020-01-16T00:00:00Z", "YMDT")}, []searchindex.DateRange{dr("2020-01-16T00:00:00Z", "2020-01-16T00:00:01Z", searchindex.PrecisionSecond)}, []string{`"2020-01-15T24:00:00Z"`}, false},
		// Codex 4: C6 sola, con un end de día que server lee en UTC.
		{"C6 alone", plain, []oldDate{od("2020-01-15T05:00:00Z", dayEnd15, "YMDT")}, []searchindex.DateRange{dr("2020-01-15T05:00:00Z", "2020-01-15T19:00:00Z", searchindex.PrecisionNone)}, []string{`{"start":"2020-01-15T10:00:00+05:00","end":"2020-01-15"}`}, true},
	} {
		d := diffOf(func(c cmpCtx) { compareDates(c, tc.old, tc.got) }, tc.sp, tc.raw...)
		if tc.ok != (len(d.unexplained) == 0) {
			t.Errorf("%s: classes %v, unexplained %v", tc.name, d.classes, d.unexplained)
		}
	}
	if _, err := oracleDate("2020-02-30"); err == nil {
		t.Error("oracleDate accepts 2020-02-30, a day that does not exist")
	}
}

// Ronda 2 del review del 002b (plan 002 §11.12).
func TestDiffDateRound2(t *testing.T) {
	// Fable R2-1: Unsupported se agrupa por URL, y clinical-date es una URL
	// para muchos recursos. Un string de Procedure.performed no explica un
	// dateTime de Observation.effective que searchindex perdió: la clase
	// exige que el modelo tipe string ese valor.
	sp := searchindex.SearchParameter{Code: "date", URL: "http://hl7.org/fhir/SearchParameter/clinical-date", Type: "date", Expression: "Observation.effective"}
	stamp := "2020-01-15T10:30:00Z"
	old := []oldDate{od(stamp, stamp, "YMDT"), od(stamp, stamp, "YMDT")}
	for _, tc := range []struct {
		name        string
		unsupported string // el tipo que searchindex reportó en Unsupported
		strings     map[string]int
		raw         []string
		old         []oldDate
		unexplained int
	}{
		{"dateTime with a string elsewhere", "string", map[string]int{}, []string{`"` + stamp + `"`}, old[:1], 1},
		{"string typed by the model", "string", map[string]int{stamp: 1}, []string{`"` + stamp + `"`}, old[:1], 0},
		{"one string explains one value", "string", map[string]int{stamp: 1}, []string{`"` + stamp + `"`, `"` + stamp + `"`}, old, 1},
		// La prueba del modelo sola no basta: searchindex tiene que haber
		// reportado el string en Unsupported.
		{"string typed by the model, not reported", "", map[string]int{stamp: 1}, []string{`"` + stamp + `"`}, old[:1], 1},
	} {
		d := newDiffCount()
		c := cmpCtx{d: d, where: "x", sp: sp, raw: rawEval{Count: len(tc.raw), Values: tc.raw},
			unsupportedType: func(typ string) bool { return typ == tc.unsupported },
			modelStrings:    func() map[string]int { return tc.strings }}
		compareDates(c, tc.old, nil)
		if len(d.unexplained) != tc.unexplained {
			t.Errorf("%s: %d unexplained, want %d (classes %v)", tc.name, len(d.unexplained), tc.unexplained, d.classes)
		}
	}
}

// modelStringsOf cuenta solo los valores que el modelo tipa string, en las
// tres versiones (Condition.onset[x] admite dateTime y string en R4, R4B y
// R5).
func TestModelStringsOf(t *testing.T) {
	for _, v := range versions {
		res := []byte(`{"resourceType":"Condition","subject":{"reference":"Patient/1"},"onsetString":"2020-01-15T10:30:00Z"}`)
		if got := modelStringsOf(v.model, res, "Condition.onset"); got["2020-01-15T10:30:00Z"] != 1 || len(got) != 1 {
			t.Errorf("%s onsetString: %v", v.name, got)
		}
		res = []byte(`{"resourceType":"Condition","subject":{"reference":"Patient/1"},"onsetDateTime":"2020-01-15T10:30:00Z"}`)
		if got := modelStringsOf(v.model, res, "Condition.onset"); len(got) != 0 {
			t.Errorf("%s onsetDateTime: %v", v.name, got)
		}
	}
}
