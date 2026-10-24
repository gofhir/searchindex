package datebounds_test

import (
	"archive/zip"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gofhir/searchindex/datebounds"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone %s unavailable: %v", name, err)
	}
	return loc
}

func utc(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }

// Los valores esperados salen de las reglas de cada zona, no de time.Date:
//   - Chile: el horario de verano empieza el primer domingo de septiembre a
//     las 24:00 del sábado (pasa a 01:00, -03) y termina el primer domingo de
//     abril a las 24:00 (vuelve a 23:00 del sábado, -04);
//   - Cuba: empieza el segundo domingo de marzo a las 00:00 (pasa a 01:00, -04)
//     y termina el primer domingo de noviembre a la 01:00 (vuelve a 00:00, -05):
//     la medianoche se repite;
//   - Samoa saltó del 29-12-2011 23:59:59 (-10) al 31-12-2011 00:00 (+14): el 30
//     no existe;
//   - Goose Bay terminaba el horario de verano a las 00:01 locales, volviendo a
//     las 23:01 del día anterior (-03 → -04 en 2010; -02 → -04 en 1988, el año
//     del doble horario de verano): la fecha local retrocede y el día queda en
//     dos tramos;
//   - Guam volvió de +11 a +10 a las 00:01 del 26-01-1969, igual que Goose Bay.
func TestLocalDayBounds(t *testing.T) {
	santiago := zone(t, "America/Santiago")
	havana := zone(t, "America/Havana")
	apia := zone(t, "Pacific/Apia")
	gooseBay := zone(t, "America/Goose_Bay")
	guam := zone(t, "Pacific/Guam")
	for _, c := range []struct {
		name        string
		y           int
		m           time.Month
		d           int
		loc         *time.Location
		start, next time.Time
	}{
		{"nil is UTC", 2026, 8, 3, nil, utc(2026, 8, 3, 0), utc(2026, 8, 4, 0)},
		{"UTC", 2026, 8, 3, time.UTC, utc(2026, 8, 3, 0), utc(2026, 8, 4, 0)},
		// server, date_location_test.go: el día local de Santiago empieza a las 04:00Z.
		{"Santiago winter", 2026, 8, 3, santiago, utc(2026, 8, 3, 4), utc(2026, 8, 4, 4)},
		// Sábado 05-09-2026: termina en la medianoche que no existe.
		{"Santiago day before the gap", 2026, 9, 5, santiago, utc(2026, 9, 5, 4), utc(2026, 9, 6, 4)},
		// Domingo 06-09-2026: sin 00:00, empieza a la 01:00 -03 y dura 23 h
		// (server: el DST a medianoche hacía indexar el 06 como el 05).
		{"Santiago gap at midnight", 2026, 9, 6, santiago, utc(2026, 9, 6, 4), utc(2026, 9, 7, 3)},
		// Sábado 04-04-2026: dura 25 h, hasta las 00:00 -04 del domingo.
		{"Santiago 25 h day", 2026, 4, 4, santiago, utc(2026, 4, 4, 3), utc(2026, 4, 5, 4)},
		// Domingo 09-03-2025: sin 00:00, empieza a la 01:00 -04 y dura 23 h.
		{"Havana gap at midnight", 2025, 3, 9, havana, utc(2025, 3, 9, 5), utc(2025, 3, 10, 4)},
		// Domingo 02-11-2025: la medianoche se repite; el día empieza en la
		// primera (-04) y dura 25 h.
		{"Havana repeated midnight", 2025, 11, 2, havana, utc(2025, 11, 2, 4), utc(2025, 11, 3, 5)},
		{"Apia day before the skip", 2011, 12, 29, apia, utc(2011, 12, 29, 10), utc(2011, 12, 30, 10)},
		// El 30-12-2011 no existe en Apia: intervalo vacío.
		{"Apia day that does not exist", 2011, 12, 30, apia, utc(2011, 12, 30, 10), utc(2011, 12, 30, 10)},
		{"Apia day after the skip", 2011, 12, 31, apia, utc(2011, 12, 30, 10), utc(2011, 12, 31, 10)},
		// 06-11-2010: de las 00:00 -03 hasta las 00:00 -04 del 07, porque las
		// 23:01–24:00 -04 del 06 vienen después de la medianoche -03.
		{"Goose Bay day before the date goes back", 2010, 11, 6, gooseBay, utc(2010, 11, 6, 3), utc(2010, 11, 7, 4)},
		// 07-11-2010: el minuto 00:00–00:01 -03 (03:00Z) y luego desde las 00:00
		// -04: la envolvente empieza a las 03:00Z y se solapa con el día anterior.
		{"Goose Bay day that starts twice", 2010, 11, 7, gooseBay, utc(2010, 11, 7, 3), utc(2010, 11, 8, 4)},
		{"Goose Bay double DST", 1988, 10, 30, gooseBay, utc(1988, 10, 30, 2), utc(1988, 10, 31, 4)},
		// 26-01-1969: desde las 00:00 +11 (13:00Z del 25) hasta las 24:00 +10.
		{"Guam day that starts twice", 1969, 1, 26, guam, utc(1969, 1, 25, 13), utc(1969, 1, 26, 14)},
	} {
		t.Run(c.name, func(t *testing.T) {
			start, next, err := datebounds.LocalDayBounds(c.y, c.m, c.d, c.loc)
			if err != nil {
				t.Fatal(err)
			}
			if !start.Equal(c.start) || !next.Equal(c.next) {
				t.Errorf("LocalDayBounds(%d-%02d-%02d) = [%s, %s), want [%s, %s)", c.y, c.m, c.d,
					start.UTC().Format(time.RFC3339), next.UTC().Format(time.RFC3339),
					c.start.Format(time.RFC3339), c.next.Format(time.RFC3339))
			}
		})
	}
}

// TestLocalDaysCoverTheirDate: en zonas con DST a medianoche, medianoche
// repetida, offsets de 30 y 45 minutos, un día saltado y fechas que
// retroceden, cada día empieza y termina dentro de su fecha local, no deja
// huecos con el siguiente (este termina donde aquel empieza o después, y aquel
// no empieza antes que este), dura lo de un día salvo donde la fecha
// retrocede, y solo un día que no existe queda vacío.
func TestLocalDaysCoverTheirDate(t *testing.T) {
	for _, name := range []string{"UTC", "America/Santiago", "America/Havana", "Pacific/Apia", "Europe/Madrid", "Asia/Kathmandu", "Australia/Lord_Howe", "Pacific/Kiritimati", "America/Goose_Bay", "America/St_Johns"} {
		loc := zone(t, name)
		d := time.Date(2005, 1, 1, 12, 0, 0, 0, time.UTC)
		for d.Year() < 2028 {
			start, end, err := datebounds.LocalDayBounds(d.Year(), d.Month(), d.Day(), loc)
			n := d.AddDate(0, 0, 1)
			following, _, errNext := datebounds.LocalDayBounds(n.Year(), n.Month(), n.Day(), loc)
			// Con una tzdata «slim», golang/go#81583 alcanza años recientes:
			// solo vale donde ZoneBounds viola su contrato (ronda 2, Fable).
			if err != nil || errNext != nil {
				if (err == nil || zoneBoundsDefect(d.Year(), d.Month(), d.Day(), loc)) && (errNext == nil || zoneBoundsDefect(n.Year(), n.Month(), n.Day(), loc)) {
					d = n
					continue
				}
				t.Fatalf("%s %s: %v, %v", name, d.Format(time.DateOnly), err, errNext)
			}
			want := d.Format(time.DateOnly)
			switch {
			case end.Before(following) || following.Before(start):
				t.Fatalf("%s %s: [%s, %s), next day starts %s", name, want, start, end, following)
			case start.Equal(end):
				if start.In(loc).Format(time.DateOnly) == want {
					t.Fatalf("%s %s: empty, but the day exists", name, want)
				}
			case start.In(loc).Format(time.DateOnly) != want || end.Add(-time.Second).In(loc).Format(time.DateOnly) != want:
				t.Fatalf("%s %s: [%s, %s) leaves its local date", name, want, start.In(loc), end.In(loc))
			}
			if hours := end.Sub(start).Hours(); !start.Equal(end) && (hours < 22 || hours > 27) {
				t.Fatalf("%s %s: a day of %v h", name, want, hours)
			}
			d = n
		}
	}
}

// TestLocalDayBoundsMatchBruteForce: cada día vecino a una transición de
// tzdata que cambia la fecha local coincide con la envolvente que da recorrer
// sus instantes de minuto en minuto y afinar los bordes al segundo, sin
// tramos ni ZoneBounds. Cubre todas las zonas que nombra la tzdata de Go,
// desde 1850 hasta 2100, cargadas con time.LoadLocation (la tzdata del
// sistema si existe, si no la de Go). Un día sin límites por golang/go#81583
// se cuenta aparte, y solo vale si ZoneBounds viola su contrato en su ventana.
func TestLocalDayBoundsMatchBruteForce(t *testing.T) {
	names := tzdataZones(t)
	from, to := time.Date(1850, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	days, backwards, defects := 0, 0, 0
	for _, name := range names {
		loc, err := time.LoadLocation(name)
		if err != nil {
			continue
		}
		checked := map[string]bool{}
		for at := from; at.Before(to); {
			_, end := at.In(loc).ZoneBounds()
			if end.IsZero() || !end.Before(to) {
				break
			}
			// golang/go#81583: un fin que no avanza; se sigue al día siguiente,
			// no se abandona la zona (ronda 2, Fable).
			if !end.After(at) {
				at = at.Add(24 * time.Hour)
				continue
			}
			before, after := end.Add(-time.Second).In(loc), end.In(loc)
			if before.Format(time.DateOnly) != after.Format(time.DateOnly) {
				if after.Format(time.DateOnly) < before.Format(time.DateOnly) {
					backwards++
				}
				for _, l := range []time.Time{before, after} {
					day := l.Format(time.DateOnly)
					if checked[day] {
						continue
					}
					checked[day] = true
					days++
					y, m, d := l.Date()
					start, stop, err := datebounds.LocalDayBounds(y, m, d, loc)
					if errors.Is(err, datebounds.ErrZoneBounds) && zoneBoundsDefect(y, m, d, loc) {
						defects++
						continue
					}
					ws, we, ok := bruteDay(y, m, d, loc)
					if !ok || !start.Equal(ws) || !stop.Equal(we) {
						t.Errorf("%s %s: [%s, %s), brute force [%s, %s) (%v)", name, day,
							start.UTC().Format(time.RFC3339), stop.UTC().Format(time.RFC3339),
							ws.UTC().Format(time.RFC3339), we.UTC().Format(time.RFC3339), ok)
					}
				}
			}
			at = end
		}
	}
	// La copia de tzdata tiene que traer las transiciones que motivaron el
	// cambio (Goose Bay, Terranova, Guam, Arizona, Alaska en 1867).
	if backwards < 50 {
		t.Fatalf("only %d transitions where the local date goes back in %d zones", backwards, len(names))
	}
	t.Logf("%d zones, %d days, %d transitions where the date goes back, %d days lost to golang/go#81583", len(names), days, backwards, defects)
}

// zoneBoundsDefect: ZoneBounds viola su contrato en algún instante de la
// ventana del día (golang/go#81583): devuelve un fin que no es posterior.
func zoneBoundsDefect(y int, m time.Month, d int, loc *time.Location) bool {
	mid := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	for t := mid.Add(-24 * time.Hour); t.Before(mid.Add(48 * time.Hour)); t = t.Add(time.Hour) {
		if _, end := t.In(loc).ZoneBounds(); !end.IsZero() && !end.After(t) {
			return true
		}
	}
	return false
}

// TestZoneBoundsDefect: pérdida conocida por golang/go#81583. En America/Chicago,
// la regla del pie del TZif rige después de 2037, y desde el 31-12-2040 (un año
// bisiesto) ZoneBounds da un fin anterior al instante. El día no tiene límites
// y se devuelve ErrZoneBounds. Con la corrección de Go 1.28, el día es el de
// la regla: 31-12-2040 00:00 CST (-06) hasta el 01-01-2041 00:00 CST.
func TestZoneBoundsDefect(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	start, end, err := datebounds.LocalDayBounds(2040, 12, 31, chicago)
	switch {
	case zoneBoundsDefect(2040, 12, 31, chicago):
		if !errors.Is(err, datebounds.ErrZoneBounds) {
			t.Fatalf("ZoneBounds is defective here, but LocalDayBounds = [%s, %s), %v", start, end, err)
		}
	case err != nil || !start.Equal(utc(2040, 12, 31, 6)) || !end.Equal(utc(2041, 1, 1, 6)):
		t.Fatalf("LocalDayBounds = [%s, %s), %v", start.UTC(), end.UTC(), err)
	}
}

// TestZoneBoundsDefectEdges fija el borde de la pérdida (ronda 3, Fable): en
// America/Chicago, con el defecto de golang/go#81583, solo el 30-12-2040, el
// 31-12-2040 y el 01-01-2041 quedan sin límites; el 29-12 y el 02-01 los
// tienen (00:00 CST, -06, a 00:00 CST). Con Go corregido, los cinco días los
// tienen. Un cambio que agrande o achique la pérdida hace fallar el test.
func TestZoneBoundsDefectEdges(t *testing.T) {
	chicago := zone(t, "America/Chicago")
	defective := zoneBoundsDefect(2040, 12, 31, chicago)
	for _, c := range []struct {
		y    int
		m    time.Month
		d    int
		lost bool
	}{
		{2040, 12, 29, false},
		{2040, 12, 30, true},
		{2040, 12, 31, true},
		{2041, 1, 1, true},
		{2041, 1, 2, false},
	} {
		start, end, err := datebounds.LocalDayBounds(c.y, c.m, c.d, chicago)
		if c.lost && defective {
			if !errors.Is(err, datebounds.ErrZoneBounds) {
				t.Errorf("%d-%02d-%02d: [%s, %s), %v; want ErrZoneBounds", c.y, c.m, c.d, start.UTC(), end.UTC(), err)
			}
			continue
		}
		ny, nm, nd := datebounds.NextCalendarDay(c.y, c.m, c.d)
		if err != nil || !start.Equal(utc(c.y, c.m, c.d, 6)) || !end.Equal(utc(ny, nm, nd, 6)) {
			t.Errorf("%d-%02d-%02d: [%s, %s), %v", c.y, c.m, c.d, start.UTC(), end.UTC(), err)
		}
	}
}

// bruteDay es la envolvente de los instantes con fecha local y-m-d, de minuto
// en minuto en una ventana de 24 h a cada lado y con los bordes al segundo.
func bruteDay(y int, m time.Month, d int, loc *time.Location) (start, end time.Time, ok bool) {
	want := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	is := func(t time.Time) bool {
		ly, lm, ld := t.In(loc).Date()
		return ly == y && lm == m && ld == d
	}
	var first, last time.Time
	for t := want.Add(-24 * time.Hour); t.Before(want.Add(48 * time.Hour)); t = t.Add(time.Minute) {
		if is(t) {
			if !ok {
				first = t
			}
			last, ok = t, true
		}
	}
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	start = first
	for s := first.Add(-time.Minute + time.Second); s.Before(first); s = s.Add(time.Second) {
		if is(s) {
			start = s
			break
		}
	}
	end = last.Add(time.Second)
	for end.Before(last.Add(time.Minute)) && is(end) {
		end = end.Add(time.Second)
	}
	return start, end, true
}

// tzdataZones son los nombres de zona de la tzdata que trae Go. Solo los
// nombres: cada zona se carga con time.LoadLocation.
func tzdataZones(t *testing.T) []string {
	t.Helper()
	r, err := zip.OpenReader(filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip"))
	if err != nil {
		t.Skipf("Go tzdata unavailable: %v", err)
	}
	defer r.Close()
	var names []string
	for _, f := range r.File {
		if !strings.HasSuffix(f.Name, "/") {
			names = append(names, f.Name)
		}
	}
	return names
}

func TestNextCalendarDay(t *testing.T) {
	for _, c := range []struct {
		y  int
		m  time.Month
		d  int
		wy int
		wm time.Month
		wd int
	}{
		{2024, 2, 28, 2024, 2, 29},
		{2023, 2, 28, 2023, 3, 1},
		{2024, 12, 31, 2025, 1, 1},
		{1, 1, 1, 1, 1, 2},
		{9999, 12, 31, 10000, 1, 1},
	} {
		if y, m, d := datebounds.NextCalendarDay(c.y, c.m, c.d); y != c.wy || m != c.wm || d != c.wd {
			t.Errorf("NextCalendarDay(%d-%02d-%02d) = %d-%02d-%02d", c.y, c.m, c.d, y, m, d)
		}
	}
}

// server, extractor_date_test.go: el año y el mes van desde el primer instante
// de su primer día hasta el último de su último día.
func TestLocalDaysBounds(t *testing.T) {
	santiago := zone(t, "America/Santiago")
	phoenix := zone(t, "America/Phoenix")
	for _, c := range []struct {
		name          string
		y1            int
		m1            time.Month
		d1            int
		y2            int
		m2            time.Month
		d2            int
		loc           *time.Location
		start, finish time.Time
	}{
		{"year 2024 in UTC", 2024, 1, 1, 2024, 12, 31, nil, utc(2024, 1, 1, 0), utc(2025, 1, 1, 0)},
		// Septiembre de 2026 en Santiago: desde el 01-09 a las 00:00 -04 hasta
		// el 01-10 a las 00:00 -03 (ya en horario de verano).
		{"September 2026 in Santiago", 2026, 9, 1, 2026, 9, 30, santiago, utc(2026, 9, 1, 4), utc(2026, 10, 1, 3)},
		// Arizona dejó el horario de guerra (-06) a las 00:01 del 01-01-1944
		// y volvió a las 23:01 -07 del 31-12-1943: 1943 termina a las 24:00
		// -07, una hora después de que empieza 1944 (00:00 -06).
		{"1943 in Phoenix", 1943, 1, 1, 1943, 12, 31, phoenix, utc(1943, 1, 1, 6), utc(1944, 1, 1, 7)},
		{"1944 in Phoenix", 1944, 1, 1, 1944, 12, 31, phoenix, utc(1944, 1, 1, 6), utc(1945, 1, 1, 7)},
	} {
		start, finish, err := datebounds.LocalDaysBounds(c.y1, c.m1, c.d1, c.y2, c.m2, c.d2, c.loc)
		if err != nil || !start.Equal(c.start) || !finish.Equal(c.finish) {
			t.Errorf("%s = [%s, %s), %v; want [%s, %s)", c.name, start.UTC(), finish.UTC(), err, c.start, c.finish)
		}
	}
}
