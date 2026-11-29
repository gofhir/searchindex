package searchindex

// El intervalo de un valor de fecha ya descompuesto (plan 008): la misma
// aritmética de la ADR-008 que usa Extract, expuesta para quien interpreta una
// consulta y ya tiene los campos del valor. La gramática del texto no está
// aquí: es de quien lee la consulta.

import (
	"errors"
	"fmt"
	"time"
)

// Errores de DateValue.Range, distinguibles con errors.Is.
var (
	// ErrInvalidDateValue: campos fuera de rango, una precisión no admitida, o
	// campos más finos que la precisión con un valor distinto de cero.
	ErrInvalidDateValue = errors.New("searchindex: invalid date value")
	// ErrNoLocalTime: la hora local no existe en la zona (salto de DST), o el
	// valor tiene hora y su día no existe en la zona.
	ErrNoLocalTime = errors.New("searchindex: local time does not exist in the zone")
	// ErrNoLocalDay: el día, mes o año no existe en la zona (Pacific/Apia,
	// 30-12-2011).
	ErrNoLocalDay = errors.New("searchindex: day does not exist in the zone")
	// ErrZoneData: la base de zonas de Go no da los límites del día
	// (golang/go#81583, ADR-008). No es un defecto de la entrada: el
	// consumidor responde con un error del servidor, no del cliente.
	ErrZoneData = errors.New("searchindex: zone data gives no bounds for this day")
)

// DateValue es un valor de fecha ya descompuesto: sus campos de calendario, su
// precisión y, si lo trae, su offset. Los campos más finos que la precisión
// valen cero.
//
// Precision admite Year, Month, Day, Hour, Minute, Second y Millisecond. Hour y
// Minute no bastan para los primitivos dateTime e instant (ADR-008). En una
// consulta, la hora con minutos y sin segundos es válida, pero la hora sola no:
// la búsqueda exige los minutos si hay hora (R4 search.html §3.1.1.4.7), y
// rechazarla es de quien valida la gramática. Range no es un validador FHIR.
type DateValue struct {
	Year, Month, Day                  int
	Hour, Minute, Second, Millisecond int
	Precision                         Precision
	// HasZone indica que el valor trae su offset; sin él, se lee en la zona de
	// Range.
	HasZone bool
	// OffsetMinutes es el offset en minutos, entre -840 y +840; cero si
	// HasZone es falso.
	OffsetMinutes int
}

// Range da el intervalo [Start, End) del valor según la ADR-008, en UTC y con
// la misma aritmética que usa Extract. Un valor sin zona se lee en loc (UTC si
// es nil).
//
// Primero se valida la entrada (ErrInvalidDateValue). Después, con precisión de
// año, mes o día, un día que no existe en la zona da ErrNoLocalDay; con hora,
// la misma fecha da ErrNoLocalTime, porque lo que no existe es la hora local.
// ErrZoneData es una falla de la base de zonas. Con error, el DateRange es el
// cero.
//
// Límites de la salida: el año 0001 en UTC empieza en time.Time{}, y el 9999
// termina en el año 10000. 9999-12-31T23:59:60Z es válido y su intervalo
// termina después del año 10000.
func (v DateValue) Range(loc *time.Location) (DateRange, error) {
	if err := v.validate(); err != nil {
		return DateRange{}, err
	}
	m := moment{
		year: v.Year, month: v.Month, day: v.Day,
		hour: v.Hour, minute: v.Minute, second: v.Second, ms: v.Millisecond,
		precision: v.Precision, hasZone: v.HasZone, offsetMinutes: v.OffsetMinutes,
	}
	// Con hora, expand da noTime también para el día que no existe (no hay
	// lectura de esa hora local); noDay solo se da con día, mes o año.
	s := m.expand(loc)
	switch {
	case s.zoneErr:
		return DateRange{}, ErrZoneData
	case s.noTime:
		return DateRange{}, ErrNoLocalTime
	case s.noDay:
		return DateRange{}, ErrNoLocalDay
	}
	return DateRange{Start: s.start, End: s.end, Precision: v.Precision}, nil
}

// validate comprueba los campos hasta la precisión (calendario proléptico
// gregoriano, sin normalizar), que los más finos valgan cero y el offset.
func (v DateValue) validate() error {
	bad := func(field string, val int) error {
		return fmt.Errorf("%w: %s %d", ErrInvalidDateValue, field, val)
	}
	if v.Precision < PrecisionYear || v.Precision > PrecisionMillisecond {
		return bad("precision", int(v.Precision))
	}
	if v.Year < 1 || v.Year > 9999 {
		return bad("year", v.Year)
	}
	// Los campos de cada precisión, de lo grueso a lo fino. Hasta la
	// precisión, en rango; después, cero.
	fields := []struct {
		name     string
		val      int
		min, max int
		p        Precision
	}{
		{"month", v.Month, 1, 12, PrecisionMonth},
		{"day", v.Day, 1, 31, PrecisionDay},
		{"hour", v.Hour, 0, 23, PrecisionHour},
		{"minute", v.Minute, 0, 59, PrecisionMinute},
		{"second", v.Second, 0, 60, PrecisionSecond},
		{"millisecond", v.Millisecond, 0, 999, PrecisionMillisecond},
	}
	for _, f := range fields {
		switch {
		case v.Precision < f.p && f.val != 0:
			return fmt.Errorf("%w: %s %d is finer than the precision", ErrInvalidDateValue, f.name, f.val)
		case v.Precision >= f.p && (f.val < f.min || f.val > f.max):
			return bad(f.name, f.val)
		}
	}
	// Sin normalizar: el 31-02 no es el 03-03.
	if v.Precision >= PrecisionDay && time.Date(v.Year, time.Month(v.Month), v.Day, 0, 0, 0, 0, time.UTC).Day() != v.Day {
		return bad("day", v.Day)
	}
	if v.HasZone {
		if v.OffsetMinutes < -14*60 || v.OffsetMinutes > 14*60 {
			return bad("offset", v.OffsetMinutes)
		}
	} else if v.OffsetMinutes != 0 {
		return bad("offset without a zone", v.OffsetMinutes)
	}
	return nil
}
