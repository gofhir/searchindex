package searchindex

// Aritmética de fechas del plan 002 (ADR-008): de un valor leído por fhirpath
// al intervalo que cubre según su precisión. Sin nombres FHIR: la regla de
// cada tipo está en adr001.go.

import (
	"time"

	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/searchindex/datebounds"
)

// moment es un valor de fecha tal como se escribió: sus campos de calendario,
// su precisión y su offset, si lo trae.
type moment struct {
	year, month, day         int
	hour, minute, second, ms int
	precision                Precision
	hasZone                  bool
	offsetMinutes            int
}

// momentOf lee un valor de fecha de fhirpath; ok es false si no es uno.
// fhirpath guarda la fracción en milisegundos (FHIRPath N1), así que esa es la
// mayor precisión (ADR-008).
func momentOf(v types.Value) (moment, bool) {
	switch d := v.(type) {
	case types.Date:
		m := moment{year: d.Year(), month: d.Month(), day: d.Day()}
		switch d.Precision() {
		case types.YearPrecision:
			m.precision = PrecisionYear
		case types.MonthPrecision:
			m.precision = PrecisionMonth
		default:
			m.precision = PrecisionDay
		}
		return m, true
	case types.DateTime:
		m := moment{
			year: d.Year(), month: d.Month(), day: d.Day(),
			hour: d.Hour(), minute: d.Minute(), second: d.Second(), ms: d.Millisecond(),
			hasZone: d.HasTZ(), offsetMinutes: d.TZOffset(),
		}
		switch d.Precision() {
		case types.DTYearPrecision:
			m.precision = PrecisionYear
		case types.DTMonthPrecision:
			m.precision = PrecisionMonth
		case types.DTDayPrecision:
			m.precision = PrecisionDay
		case types.DTHourPrecision:
			m.precision = PrecisionHour
		case types.DTMinutePrecision:
			m.precision = PrecisionMinute
		case types.DTSecondPrecision:
			m.precision = PrecisionSecond
		default:
			m.precision = PrecisionMillisecond
		}
		return m, true
	}
	return moment{}, false
}

func (m moment) hasTime() bool { return m.precision >= PrecisionHour }

// zone es la zona en que se lee el momento: su offset escrito o, sin él, loc.
func (m moment) zone(loc *time.Location) *time.Location {
	if m.hasZone {
		return time.FixedZone("", m.offsetMinutes*60)
	}
	if loc == nil {
		return time.UTC
	}
	return loc
}

// span es el resultado de expandir un momento.
type span struct {
	start, end time.Time
	// noDay: el día no existe en la zona (Pacific/Apia, 30-12-2011); el
	// intervalo queda vacío.
	noDay bool
	// noTime: la hora local no existe en la zona (salto de DST); no hay
	// intervalo.
	noTime bool
	// zoneErr: la base de zonas de Go no da los límites del día
	// (datebounds.ErrZoneBounds); no hay intervalo.
	zoneErr bool
}

// expand da el intervalo [start, end) del momento leído en loc. Un día, mes o
// año va de su primer instante local al último (datebounds). Con hora,
// el ancho es el de su precisión; sin zona, la hora se lee en loc, y si se
// repite (fin del DST) el intervalo cubre sus dos lecturas.
func (m moment) expand(loc *time.Location) span {
	z := m.zone(loc)
	month, day := max(m.month, 1), max(m.day, 1)
	var start, end time.Time
	var err error
	switch m.precision {
	case PrecisionYear:
		start, end, err = datebounds.LocalDaysBounds(m.year, 1, 1, m.year, 12, 31, z)
	case PrecisionMonth:
		// El día 0 del mes siguiente es el último de este.
		last := time.Date(m.year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
		start, end, err = datebounds.LocalDaysBounds(m.year, time.Month(month), 1, m.year, time.Month(month), last, z)
	case PrecisionDay:
		start, end, err = datebounds.LocalDayBounds(m.year, time.Month(month), day, z)
	default:
		// El segundo 60 se normaliza al siguiente (datatypes.html: los segundos
		// intercalares se manejan «gracefully»).
		wall := time.Date(m.year, time.Month(month), day, m.hour, m.minute, m.second, m.ms*int(time.Millisecond), time.UTC)
		readings := wallReadings(wall, z)
		if len(readings) == 0 {
			return span{noTime: true}
		}
		start, end = readings[0], readings[0]
		for _, r := range readings[1:] {
			start, end = earliest(start, r), latest(end, r)
		}
		end = end.Add(m.width())
	}
	if err != nil {
		return span{zoneErr: true}
	}
	s := span{start: start.UTC(), end: end.UTC()}
	s.noDay = !s.start.Before(s.end)
	return s
}

// width es el ancho de un momento con hora.
func (m moment) width() time.Duration {
	switch m.precision {
	case PrecisionHour:
		return time.Hour
	case PrecisionMinute:
		return time.Minute
	case PrecisionSecond:
		return time.Second
	}
	return time.Millisecond
}

// wallReadings son los instantes cuya hora local en z es wall (escrita como
// UTC): ninguno si cae en un salto, dos si se repite. Se prueban
// los offsets de z un día antes, en y un día después de wall, que cubren
// cualquier transición cercana.
func wallReadings(wall time.Time, z *time.Location) []time.Time {
	var out []time.Time
	for _, probe := range []time.Time{wall.Add(-24 * time.Hour), wall, wall.Add(24 * time.Hour)} {
		_, offset := probe.In(z).Zone()
		u := wall.Add(-time.Duration(offset) * time.Second)
		if !sameWall(u.In(z), wall) {
			continue
		}
		dup := false
		for _, o := range out {
			dup = dup || o.Equal(u)
		}
		if !dup {
			out = append(out, u)
		}
	}
	return out
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func sameWall(local, wall time.Time) bool {
	y, mo, d := local.Date()
	h, mi, s := local.Clock()
	return time.Date(y, mo, d, h, mi, s, local.Nanosecond(), time.UTC).Equal(wall)
}

// hull es la envolvente de varios intervalos, con sus límites abiertos.
func hull(ranges []DateRange) DateRange {
	out := ranges[0]
	for _, r := range ranges[1:] {
		if r.OpenStart || (!out.OpenStart && r.Start.Before(out.Start)) {
			out.Start, out.OpenStart = r.Start, r.OpenStart
		}
		if r.OpenEnd || (!out.OpenEnd && r.End.After(out.End)) {
			out.End, out.OpenEnd = r.End, r.OpenEnd
		}
	}
	out.Precision = PrecisionNone
	return out
}
