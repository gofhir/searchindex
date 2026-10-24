// Package datebounds calcula los límites de los días del calendario local.
// Los usan la extracción de fechas de searchindex y, al migrar server, sus
// query builders: escritura y lectura tienen que derivar los mismos límites
// (docs/DESIGN.md §4, plan 002).
//
// Tomado de gofhir/server (internal/storage/index/extractor.go) y mejorado
// (plan 002 §1.3 y ronda 1 del review): un día es la envolvente de los
// instantes cuya fecha local es ese día, calculada tramo por tramo de offset.
// Cubre la medianoche repetida (America/Havana), el día que no existe
// (Pacific/Apia, 30-12-2011) y la fecha local que retrocede (America/Goose_Bay
// hasta 2010, Pacific/Guam en 1969), que server resolvía mal.
package datebounds

import (
	"errors"
	"time"
)

// ErrZoneBounds: time.Time.ZoneBounds devolvió un tramo que termina antes del
// instante consultado, y el recorrido de tramos no puede avanzar. Pasa con la
// regla del pie del TZif al final de un año bisiesto: el 30-12, el 31-12 y el
// 01-01 siguiente quedan sin límites (golang/go#81583, corregido en Go 1.28
// sin backport). Con una tzdata «fat», como la de Go, después de 2037; con una
// «slim», desde años recientes, por eso la ADR-008 exige una «fat» hasta Go
// 1.28. Los límites no se adivinan.
var ErrZoneBounds = errors.New("datebounds: time.ZoneBounds returned a zone that ends before the instant (golang/go#81583)")

// searchWindow amplía el día nominal en UTC hacia ambos lados: un instante
// con fecha local d está a menos de su offset de la medianoche UTC de d, y
// ningún offset de tzdata llega a 24 h (el mayor, el LMT de Manila, es de
// 15:56).
const searchWindow = 24 * time.Hour

// LocalDayBounds es el intervalo semiabierto [start, end) del día y-m-d de loc
// (UTC si loc es nil): desde el primer instante cuya fecha local es ese día
// hasta el último, inclusive.
//
// time.Date normaliza una hora local que no existe en vez de avisar: con el
// DST a medianoche de Chile, time.Date(2026, 9, 6, 0, 0, 0, 0, Santiago) da el
// 05-09 a las 23:00 -04, otro día. Por eso el día se busca por su fecha local.
//
// Donde la fecha local retrocede (Goose Bay: de las 00:01 -03 a las 23:01 -04
// del día anterior), los instantes de un día no son contiguos y el día
// siguiente puede empezar antes de que termine este: el intervalo es su
// envolvente, y los días vecinos se solapan.
//
// Un día que no existe en loc da un intervalo vacío, [s, s), con s el inicio
// del siguiente día que existe.
func LocalDayBounds(y int, m time.Month, d int, loc *time.Location) (start, end time.Time, err error) {
	start, end, ok, err := dayHull(y, m, d, loc)
	for !ok && err == nil {
		y, m, d = NextCalendarDay(y, m, d)
		start, _, ok, err = dayHull(y, m, d, loc)
		end = start
	}
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start, end, nil
}

// LocalDaysBounds es el intervalo semiabierto desde el primer instante del día
// y1-m1-d1 hasta el último del día y2-m2-d2, inclusive: un año o un mes. La
// fecha local nunca retrocede más de un día, así que el primer día da el
// inicio y el último, el fin.
func LocalDaysBounds(y1 int, m1 time.Month, d1, y2 int, m2 time.Month, d2 int, loc *time.Location) (start, end time.Time, err error) {
	if start, _, err = LocalDayBounds(y1, m1, d1, loc); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if _, end, err = LocalDayBounds(y2, m2, d2, loc); err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start, end, nil
}

// dayHull recorre los tramos de offset constante alrededor del día: en un
// tramo [a, b) con offset o, los instantes con fecha local y-m-d son
// [medianoche - o, medianoche siguiente - o) ∩ [a, b). ok es false si ningún
// tramo tiene ese día.
func dayHull(y int, m time.Month, d int, loc *time.Location) (start, end time.Time, ok bool, err error) {
	if loc == nil {
		loc = time.UTC
	}
	midnight := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	ny, nm, nd := NextCalendarDay(y, m, d)
	next := time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC)
	to := next.Add(searchWindow)
	for t := midnight.Add(-searchWindow); t.Before(to); {
		local := t.In(loc)
		_, offset := local.Zone()
		_, segEnd := local.ZoneBounds()
		switch {
		case segEnd.IsZero() || segEnd.After(to):
			segEnd = to
		case !segEnd.After(t):
			return time.Time{}, time.Time{}, false, ErrZoneBounds
		}
		shift := time.Duration(offset) * time.Second
		a, b := later(t, midnight.Add(-shift)), earlier(segEnd, next.Add(-shift))
		if a.Before(b) {
			if !ok || a.Before(start) {
				start = a
			}
			if !ok || b.After(end) {
				end = b
			}
			ok = true
		}
		t = segEnd
	}
	return start.In(loc), end.In(loc), ok, nil
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// NextCalendarDay avanza y-m-d un día. La aritmética corre en UTC, así que
// ningún salto u hora repetida del offset local interfiere.
func NextCalendarDay(y int, m time.Month, d int) (year int, month time.Month, day int) {
	t := time.Date(y, m, d, 12, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
	return t.Year(), t.Month(), t.Day()
}
