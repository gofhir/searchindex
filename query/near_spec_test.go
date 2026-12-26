package query_test

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Los casos de `near` (plan 011b, D5; ADR-013). R4 §3.1.1.4.21 y Location
// §8.7.5.1; R5 §3.2.1.5.15 y Location §8.7.6.1.1: «[latitude]|[longitude]|
// [distance]|[units]» (WGS84), «if the units are omitted, then kms should be
// assumed», «if the distance is omitted, then the server can use its own
// discretion … (and units are irrelevant)». Cada esperado sale de la
// geometría escrita aparte (fórmula de destino, distancia sobre el ecuador),
// no de correr haversine.

const testEarthRadius = 6371008.8 // el radio medio IUGG de la ADR-013

func location(lat, lon string) string {
	return fmt.Sprintf(`{"resourceType":"Location","position":{"longitude":%s,"latitude":%s}}`, lon, lat)
}

func parseNear(defs searchindex.Definitions, popts []query.ParseOption, value string) (query.Query, error) {
	return query.Parse(defs, nil, "Location", []query.Param{{Key: "near", Value: value}}, popts...)
}

func nearValue(t *testing.T, defs searchindex.Definitions, popts []query.ParseOption, value string) *query.NearValue {
	t.Helper()
	q, err := parseNear(defs, popts, value)
	if err != nil || len(q.Filters) != 1 || len(q.Filters[0].Values) != 1 || q.Filters[0].Values[0].Near == nil {
		t.Fatalf("near=%s: %v %+v", value, err, q)
	}
	return q.Filters[0].Values[0].Near
}

func closeTo(got, want, rel float64) bool { return math.Abs(got-want) <= rel*math.Abs(want) }

// R4 §3.1.1.4.21: latitud, longitud, distancia y unidades; sin unidades, km.
func TestSpecNearParse(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range []struct {
			in       string
			lat, lon string
			meters   float64
		}{
			// El ejemplo de la especificación: -83.694810|42.256500|11.20|km (sigue la
			// descripción, latitud primero: el ejemplo parece invertido, ADR-013).
			{"-83.694810|42.256500|11.20|km", "-83.69481", "42.2565", 11200},
			{"10|20|5", "10", "20", 5000},                       // sin unidades: km
			{"10|20|5|", "10", "20", 5000},                      // unidades vacías: km
			{"10|20|5|m", "10", "20", 5},                        // metros
			{"10|20|250|cm", "10", "20", 2.5},                   // otra unidad UCUM de longitud
			{"10|20|1|[ft_i]", "10", "20", 0.3048},              // 1 ft = 12 × 2.54 cm
			{"10|20|1|[mi_i]", "10", "20", 1609.344},            // 5280 ft
			{"10|20|0.5|km", "10", "20", 500},                   // decimales
			{"+10|-20|1|km", "10", "-20", 1000},                 // signos
			{"90|180|1|km", "90", "180", 1000},                  // los límites son válidos
			{"-90|-180|1|km", "-90", "-180", 1000},              // los dos
			{"10|20|0", "10", "20", 0},                          // cero: igualdad geográfica
			{`10|20|1\|km`, "", "", -1},                         // un «|» escapado no separa: «1|km» no es un decimal
			{"10|20|1|[mi_us]", "10", "20", 6336000.0 / 3937.0}, // 5280 ft_us de 1200/3937 m
		} {
			if c.meters < 0 {
				if _, err := parseNear(defs, nil, c.in); !errors.Is(err, query.ErrInvalidValue) {
					t.Errorf("near=%s: %v, want ErrInvalidValue", c.in, err)
				}
				continue
			}
			nv := nearValue(t, defs, nil, c.in)
			if !nv.Latitude.Equal(decimal.RequireFromString(c.lat)) || !nv.Longitude.Equal(decimal.RequireFromString(c.lon)) {
				t.Errorf("near=%s: point (%s, %s), want (%s, %s)", c.in, nv.Latitude, nv.Longitude, c.lat, c.lon)
			}
			if c.meters == 0 && nv.Radius != 0 || c.meters != 0 && !closeTo(nv.Radius, c.meters, 1e-12) {
				t.Errorf("near=%s: radius %v m, want %v", c.in, nv.Radius, c.meters)
			}
		}
	})
}

// R5 §3.2.1.5.15: «SHALL support the unit string 'km'» y «SHOULD support
// '[mi_us]'»; otras son opcionales: la librería acepta cualquier unidad UCUM de
// longitud y rechaza el resto («might return … 400»).
func TestSpecNearInvalid(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, bad := range []string{
			"", "x", "10", "10|20|5|km|extra", // forma
			"91|20|1|km", "-91|20|1|km", "10|181|1|km", "10|-181|1|km", // WGS84
			"a|20|1|km", "10|b|1|km", "10|20|c|km", "|20|1|km", "10||1|km", // decimales
			"10|20|-1|km", "10|20|-0.5|m", // distancia negativa
			"10|20|1e3|km", "10|20|1,5|km", "10|20|NaN|km", "10|20|Inf|km", "10|20|0x10|km", // no es un decimal
			"10|20|1|s", "10|20|1|kg", "10|20|1|m2", "10|20|1|Cel", "10|20|1|km/h", // otra dimensión
			"10|20|1|furlong", "10|20|1|mi", "10|20|1|%", "10|20|1|[nope]", // unidad desconocida
			"ge10|20|1|km", "10|ge20|1|km", // un prefijo no existe en near
			"10|20", // sin distancia y sin WithNearDefault
		} {
			q, err := parseNear(defs, nil, bad)
			if !errors.Is(err, query.ErrInvalidValue) || len(q.Filters) != 0 || len(q.Errors) != 1 {
				t.Errorf("near=%q: %v, %d filters, %d errors; want ErrInvalidValue", bad, err, len(q.Filters), len(q.Errors))
			}
		}
	})
}

// R4 §3.1.1.4.21: «The general modifiers and comparators do not apply» a near.
func TestSpecNearNoModifiers(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, mod := range []string{"missing", "exact", "contains", "not", "above", "below", "text", "identifier", "in", "Location", "x"} {
			_, err := query.Parse(defs, nil, "Location", []query.Param{{Key: "near:" + mod, Value: "10|20|1|km"}})
			if !errors.Is(err, query.ErrInvalidModifier) {
				t.Errorf("near:%s: %v, want ErrInvalidModifier", mod, err)
			}
		}
	})
}

// R4 §3.1.1.4.21: sin distancia, «the server can use its own discretion … (and
// units are irrelevant)». La librería no esconde un número: sin
// WithNearDefault es ErrInvalidValue; con ella, los metros dados y las
// unidades se ignoran, también las inválidas.
func TestSpecNearDefaultDistance(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		def := []query.ParseOption{query.WithNearDefault(5000)}
		for _, in := range []string{"10|20", "10|20|", "10|20||km", "10|20||[mi_us]", "10|20||no-such-unit"} {
			nv := nearValue(t, defs, def, in)
			if nv.Radius != 5000 || !nv.Defaulted {
				t.Errorf("near=%s: %+v, want the default 5000 m", in, nv)
			}
			if _, err := parseNear(defs, nil, in); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("near=%s without a default: %v, want ErrInvalidValue", in, err)
			}
		}
		// Con distancia, el valor manda sobre el defecto.
		if nv := nearValue(t, defs, def, "10|20|2|km"); nv.Radius != 2000 || nv.Defaulted {
			t.Errorf("explicit distance: %+v", nv)
		}
		// Un defecto que no es una distancia da error en el valor que lo usa.
		for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1)} {
			if _, err := parseNear(defs, []query.ParseOption{query.WithNearDefault(bad)}, "10|20"); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("default %v: %v, want ErrInvalidValue", bad, err)
			}
		}
	})
}

// destination es el punto a la distancia y el rumbo dados desde (lat, lon),
// por la fórmula de destino de la esfera: independiente de haversine.
func destination(lat, lon, bearingDeg, meters float64) (float64, float64) {
	const rad = math.Pi / 180
	d := meters / testEarthRadius
	p1, l1, th := lat*rad, lon*rad, bearingDeg*rad
	p2 := math.Asin(math.Sin(p1)*math.Cos(d) + math.Cos(p1)*math.Sin(d)*math.Cos(th))
	l2 := l1 + math.Atan2(math.Sin(th)*math.Sin(d)*math.Cos(p1), math.Cos(d)-math.Sin(p1)*math.Sin(p2))
	out := math.Mod(l2/rad+540, 360) - 180
	return p2 / rad, out
}

// R4 §3.1.1.4.21: la posición del recurso «is near to, or within a specified
// distance of» el punto. Puntos generados a distancias conocidas del punto
// pedido, a ±1,5 m del borde del radio, en todos los rumbos y cerca de los
// polos y del antimeridiano.
func TestSpecNearDistanceBorders(t *testing.T) {
	starts := [][2]float64{{0, 0}, {45, 10}, {-33.45, -70.65}, {80, 170}, {-89.9, 0}, {10, 179.9995}, {-10, -179.9995}, {89.99, 45}}
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, radiusKm := range []float64{1, 25} {
			for _, s := range starts {
				q := e.parseQ(t, "Location", nil, "near", fmt.Sprintf("%.9f|%.9f|%v|km", s[0], s[1], radiusKm))
				for bearing := 0.0; bearing < 360; bearing += 45 {
					for _, c := range []struct {
						off float64
						in  bool
					}{{-1.5, true}, {1.5, false}, {-500, true}, {500, false}} {
						lat, lon := destination(s[0], s[1], bearing, radiusKm*1000+c.off)
						res := e.extract(t, "Location", location(fmt.Sprintf("%.9f", lat), fmt.Sprintf("%.9f", lon)))
						got, err := query.Match(res, q)
						if err != nil || got != c.in {
							t.Errorf("start %v bearing %v radius %v km offset %v m: (%.9f, %.9f) = %v, %v; want %v", s, bearing, radiusKm, c.off, lat, lon, got, err, c.in)
						}
					}
				}
			}
		}
	})
}

// Sobre el ecuador un grado de longitud mide R·π/180: la distancia exacta de
// dos puntos del ecuador, sin trigonometría.
func TestSpecNearEquatorArc(t *testing.T) {
	arc := func(deg float64) float64 { return testEarthRadius * deg * math.Pi / 180 }
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		res := e.extract(t, "Location", location("0", "0"))
		for _, c := range []struct {
			deg    float64
			meters float64
			want   bool
		}{
			{0.01, arc(0.01) + 1, true}, {0.01, arc(0.01) - 1, false},
			{-0.5, arc(0.5) + 1, true}, {-0.5, arc(0.5) - 1, false},
			{90, arc(90) + 1, true}, {90, arc(90) - 1, false}, // un cuarto de la circunferencia
			{179, arc(179) + 1, true},
		} {
			q := e.parseQ(t, "Location", nil, "near", fmt.Sprintf("0|%v|%.6f|m", c.deg, c.meters))
			got, err := query.Match(res, q)
			if err != nil || got != c.want {
				t.Errorf("0° to %v°: radius %.3f m = %v, %v; want %v", c.deg, c.meters, got, err, c.want)
			}
		}
	})
}

// El mismo radio en unidades distintas casa lo mismo: 1 km, 1000 m y
// 100000 cm; 1 [mi_i] son 1609,344 m.
func TestSpecNearUnitsAreEquivalent(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		lat, lon := destination(10, 20, 30, 999)
		in := e.extract(t, "Location", location(fmt.Sprintf("%.9f", lat), fmt.Sprintf("%.9f", lon)))
		lat, lon = destination(10, 20, 30, 1001)
		out := e.extract(t, "Location", location(fmt.Sprintf("%.9f", lat), fmt.Sprintf("%.9f", lon)))
		for _, d := range []string{"1|km", "1000|m", "100000|cm", "1", "1.0|km"} {
			q := e.parseQ(t, "Location", nil, "near", "10|20|"+d)
			if got, err := query.Match(in, q); err != nil || !got {
				t.Errorf("%s: 999 m = %v, %v", d, got, err)
			}
			if got, err := query.Match(out, q); err != nil || got {
				t.Errorf("%s: 1001 m = %v, %v", d, got, err)
			}
		}
		lat, lon = destination(10, 20, 100, 1609.0)
		mile := e.extract(t, "Location", location(fmt.Sprintf("%.9f", lat), fmt.Sprintf("%.9f", lon)))
		lat, lon = destination(10, 20, 100, 1610.0)
		beyond := e.extract(t, "Location", location(fmt.Sprintf("%.9f", lat), fmt.Sprintf("%.9f", lon)))
		for _, u := range []string{"[mi_i]", "[mi_us]"} {
			q := e.parseQ(t, "Location", nil, "near", "10|20|1|"+u)
			if got, err := query.Match(mile, q); err != nil || !got {
				t.Errorf("1 %s: 1609 m = %v, %v", u, got, err)
			}
			if got, err := query.Match(beyond, q); err != nil || got {
				t.Errorf("1 %s: 1610 m = %v, %v", u, got, err)
			}
		}
	})
}

// Distancia cero: igualdad geográfica, sin tolerancia. Los dos polos con
// cualquier longitud son el mismo punto, y −180° y +180° también; 5×10⁻⁹° de
// longitud (0,556 mm en el ecuador) ya es otro punto.
func TestSpecNearZeroRadiusIsGeographicEquality(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, c := range []struct {
			resLat, resLon, qLat, qLon string
			want                       bool
			why                        string
		}{
			{"10", "20", "10", "20", true, "the same point"},
			{"10.0", "20.00", "10", "20", true, "the scale of the text does not matter"},
			{"10", "20.000000001", "10", "20", false, "a billionth of a degree is another point"},
			{"0", "0.000000005", "0", "0", false, "0.556 mm is another point at radius 0"},
			{"90", "33", "90", "-120", true, "the north pole has every longitude"},
			{"-90", "33", "-90", "0", true, "the south pole has every longitude"},
			{"90", "0", "-90", "0", false, "the two poles are different"},
			{"89.999999999", "0", "90", "0", false, "near the pole is not the pole"},
			{"0", "180", "0", "-180", true, "-180 and +180 are the same meridian"},
			{"45", "-180", "45", "180", true, "-180 and +180 at any latitude"},
			{"0", "179.999999999", "0", "-180", false, "not the antimeridian"},
			{"-0", "0", "0", "-0", true, "negative zero"},
		} {
			q := e.parseQ(t, "Location", nil, "near", c.qLat+"|"+c.qLon+"|0")
			got, err := query.Match(e.extract(t, "Location", location(c.resLat, c.resLon)), q)
			if err != nil || got != c.want {
				t.Errorf("(%s, %s) near (%s, %s) radius 0 = %v, %v; want %v (%s)", c.resLat, c.resLon, c.qLat, c.qLon, got, err, c.want, c.why)
			}
		}
	})
}

// Con radio mayor que cero hay 1 mm de tolerancia para el redondeo: −180° y
// +180° en el ecuador dan 1,56×10⁻⁹ m en haversine y tienen que casar con un
// radio de un milímetro.
func TestSpecNearToleranceOnlyWithRadius(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		antimeridian := e.extract(t, "Location", location("0", "180"))
		for _, in := range []string{"0|-180|1|mm", "0|-180|0.001|m", "0|-180|1|m"} {
			if got, err := query.Match(antimeridian, e.parseQ(t, "Location", nil, "near", in)); err != nil || !got {
				t.Errorf("near=%s on +180: %v, %v", in, got, err)
			}
		}
		// El borde con tolerancia: 0,9 mm sobre el radio de 1 mm sigue dentro; 2 mm, fuera.
		res := e.extract(t, "Location", location("0", fmt.Sprintf("%.12f", 1.9e-3/testEarthRadius*180/math.Pi)))
		if got, err := query.Match(res, e.parseQ(t, "Location", nil, "near", "0|0|1|mm")); err != nil || !got {
			t.Errorf("1.9 mm with a radius of 1 mm (+1 mm tolerance): %v, %v", got, err)
		}
		res = e.extract(t, "Location", location("0", fmt.Sprintf("%.12f", 2.1e-3/testEarthRadius*180/math.Pi)))
		if got, err := query.Match(res, e.parseQ(t, "Location", nil, "near", "0|0|1|mm")); err != nil || got {
			t.Errorf("2.1 mm with a radius of 1 mm: %v, %v", got, err)
		}
		// Radio cero: ni la tolerancia ni el redondeo.
		if got, err := query.Match(e.extract(t, "Location", location("0", "0.000000005")), e.parseQ(t, "Location", nil, "near", "0|0|0")); err != nil || got {
			t.Errorf("radius 0 with a 0.556 mm difference: %v, %v", got, err)
		}
	})
}

// Los puntos antipodales y los casi antipodales no dan NaN: el seno cuadrado se
// acota a [0, 1] (la mitad de la circunferencia es π·R).
func TestSpecNearAntipodes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		half := math.Pi * testEarthRadius
		for _, c := range [][2]string{{"0", "180"}, {"45", "-170"}, {"-33.45", "109.35"}, {"90", "0"},
			// En coma flotante el seno cuadrado de estos pares exactamente
			// antípodas es 1 + 2,2×10⁻¹⁶: sin acotarlo, asin no tiene resultado.
			{"-84", "-179"}, {"-84", "-174"}} {
			res := e.extract(t, "Location", location(c[0], c[1]))
			// El antípoda de (lat, lon) es (-lat, lon±180).
			var qlat, qlon float64
			fmt.Sscan(c[0], &qlat)
			fmt.Sscan(c[1], &qlon)
			qlat, qlon = -qlat, qlon-180
			if qlon < -180 {
				qlon += 360
			}
			far := e.parseQ(t, "Location", nil, "near", fmt.Sprintf("%.9f|%.9f|%.3f|m", qlat, qlon, half-1))
			if got, err := query.Match(res, far); err != nil || got {
				t.Errorf("antipode of (%s, %s) inside half a circumference - 1 m: %v, %v", c[0], c[1], got, err)
			}
			whole := e.parseQ(t, "Location", nil, "near", fmt.Sprintf("%.9f|%.9f|%.3f|m", qlat, qlon, half+1))
			if got, err := query.Match(res, whole); err != nil || !got {
				t.Errorf("antipode of (%s, %s) inside half a circumference + 1 m: %v, %v", c[0], c[1], got, err)
			}
		}
	})
}

// R4 §8.7.5.1: «Where multiple near positions are included, the distance to the
// closest» (R5 §8.7.6.1.1). Varios valores son un OR; NearDistance es la
// distancia mínima a cualquiera de los puntos.
func TestSpecNearSeveralPoints(t *testing.T) {
	arc := func(deg float64) float64 { return testEarthRadius * deg * math.Pi / 180 }
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		res := e.extract(t, "Location", location("0", "0"))
		// 0,01° al este (1111,95 m) y 0,05° al oeste (5559,75 m); radios de 1 km.
		q := e.parseQ(t, "Location", nil, "near", "0|0.001|0.5|km,0|-0.05|1|km,0|50|5|km")
		if len(q.Filters[0].Values) != 3 {
			t.Fatalf("values: %d", len(q.Filters[0].Values))
		}
		// Casa con el primero: 0,001° son 111,2 m.
		if got, err := query.Match(res, q); err != nil || !got {
			t.Errorf("the first point: %v, %v", got, err)
		}
		none := e.parseQ(t, "Location", nil, "near", "0|-0.05|1|km,0|50|5|km")
		if got, err := query.Match(res, none); err != nil || got {
			t.Errorf("no point is near: %v, %v", got, err)
		}
		// Dos near con AND (el mismo parámetro repetido): los dos tienen que casar.
		both := e.parseQ(t, "Location", nil, "near", "0|0.001|0.5|km", "near", "0|-0.05|1|km")
		if got, err := query.Match(res, both); err != nil || got {
			t.Errorf("AND of a near and a far point: %v, %v", got, err)
		}
		d, ok := query.NearDistance(res, e.parseQ(t, "Location", nil, "near", "0|0.01|1|km,0|-0.05|1|km,0|-0.002|1|km"))
		if !ok || !closeTo(d, arc(0.002), 1e-9) {
			t.Errorf("NearDistance = %v, %v; want the closest point, %v m", d, ok, arc(0.002))
		}
	})
}

// NearDistance: la distancia mínima entre las posiciones del recurso y los
// puntos pedidos, para la extensión location-distance del servidor.
func TestSpecNearDistance(t *testing.T) {
	arc := func(deg float64) float64 { return testEarthRadius * deg * math.Pi / 180 }
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Location", nil, "near", "0|0.5|1000|km")
		res := e.extract(t, "Location", location("0", "0"))
		if d, ok := query.NearDistance(res, q); !ok || !closeTo(d, arc(0.5), 1e-9) {
			t.Errorf("distance %v, %v; want %v", d, ok, arc(0.5))
		}
		// Sin posición, sin distancia.
		if _, ok := query.NearDistance(e.extract(t, "Location", `{"resourceType":"Location"}`), q); ok {
			t.Error("a Location without position has no distance")
		}
		// Sin un near en la consulta, tampoco.
		if _, ok := query.NearDistance(res, e.parseQ(t, "Location", nil, "name", "x")); ok {
			t.Error("a query without near has no distance")
		}
		// Una posición fuera de rango no cuenta.
		if _, ok := query.NearDistance(e.extract(t, "Location", location("95", "0")), q); ok {
			t.Error("an out-of-range position has no distance")
		}
		// Latitud y longitud son simétricas: la distancia es la misma de ida y vuelta.
		a := e.extract(t, "Location", location("12.5", "-70.25"))
		d1, _ := query.NearDistance(a, e.parseQ(t, "Location", nil, "near", "-33.4|70.6|1|km"))
		b := e.extract(t, "Location", location("-33.4", "70.6"))
		d2, _ := query.NearDistance(b, e.parseQ(t, "Location", nil, "near", "12.5|-70.25|1|km"))
		if d1 == 0 || d1 != d2 {
			t.Errorf("distance is not symmetric: %v and %v", d1, d2)
		}
	})
}

// Una posición fuera del rango de WGS84 no casa y da un Note, con el índice
// que Extract escribe hoy (con una advertencia no-value) y con un Result viejo,
// sin ella (plan 011b, D5).
func TestSpecNearOutOfRangeDoesNotMatch(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, c := range [][2]string{{"91", "0"}, {"-90.000001", "0"}, {"0", "180.5"}, {"0", "-181"}, {"1000", "1000"}} {
			fresh := e.extract(t, "Location", location(c[0], c[1]))
			warned := false
			for _, w := range fresh.Warnings {
				warned = warned || w.Kind == searchindex.WarningNoValue
			}
			if !warned {
				t.Errorf("(%s, %s): Extract gave no no-value warning: %+v", c[0], c[1], fresh.Warnings)
			}
			old := fresh
			old.Warnings = nil // un Result escrito antes de la 011b
			for name, res := range map[string]searchindex.Result{"new index": fresh, "old index": old} {
				var notes []query.Note
				q := e.parseQ(t, "Location", nil, "near", "0|0|20000|km")
				got, err := query.Match(res, q, query.WithNotes(func(n query.Note) { notes = append(notes, n) }))
				if err != nil || got {
					t.Errorf("%s (%s, %s): %v, %v; an out-of-range position never matches, not even in a 20 000 km radius", name, c[0], c[1], got, err)
				}
				if len(notes) != 1 || notes[0].Kind != query.NoteCoordinatesOutOfRange || notes[0].Key != "near" {
					t.Errorf("%s (%s, %s): notes %+v, want one coordinates-out-of-range", name, c[0], c[1], notes)
				}
			}
		}
		// Una posición válida junto a una que no: la válida casa, la otra da el Note.
		res := e.extract(t, "Location", location("0", "0"))
		res.Index.Coordinates["near"] = append(res.Index.Coordinates["near"], searchindex.Coordinates{Latitude: decimal.NewFromInt(95)})
		var notes []query.Note
		got, err := query.Match(res, e.parseQ(t, "Location", nil, "near", "0|0|1|km"), query.WithNotes(func(n query.Note) { notes = append(notes, n) }))
		if err != nil || !got || len(notes) != 1 {
			t.Errorf("a valid and an invalid position: %v, %v, notes %v", got, err, notes)
		}
	})
}

// El recurso sin posición no casa, y near:missing no existe (sin
// modificadores); un Result con una posición incompleta (sin latitud o sin
// longitud) es indeterminado: no se sabe dónde está.
func TestSpecNearWithoutPosition(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		q := e.parseQ(t, "Location", nil, "near", "0|0|20000|km")
		if got, err := query.Match(e.extract(t, "Location", `{"resourceType":"Location"}`), q); err != nil || got {
			t.Errorf("Location without position: %v, %v", got, err)
		}
		// Latitud sin longitud: el índice no tiene la posición y avisa «incomplete».
		res := e.extract(t, "Location", `{"resourceType":"Location","position":{"latitude":1}}`)
		if _, err := query.Match(res, q); !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("a position without longitude: %v, want ErrIndeterminate", err)
		}
	})
}

// near encadenado: Encounter?location.near=… (R4 §3.1.1.4.15, la cadena sobre
// la referencia a Location): near es la hoja de la cadena.
func TestSpecNearChained(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "Location", "near-1", "1", res("Location", "near-1", `"position":{"longitude":-70.65,"latitude":-33.45}`))
		w.add(t, "Location", "far-1", "1", res("Location", "far-1", `"position":{"longitude":2.35,"latitude":48.85}`))
		enc := func(loc string) string {
			return res("Encounter", "e1", `"status":"in-progress","class":{"code":"IMP"},"location":[{"location":{"reference":"Location/`+loc+`"}}]`)
		}
		w.want(t, "within 10 km", true, "Encounter", "e1", enc("near-1"), "location.near", "-33.46|-70.66|10|km")
		w.want(t, "too far", false, "Encounter", "e1", enc("far-1"), "location.near", "-33.46|-70.66|10|km")
		w.want(t, "typed", true, "Encounter", "e1", enc("near-1"), "location:Location.near", "-33.46|-70.66|10|km")
		w.want(t, "a dangling location", false, "Encounter", "e1", enc("missing"), "location.near", "-33.46|-70.66|10|km")
		// Los errores de valor de la hoja son errores de Parse.
		if _, err := query.Parse(defs, nil, "Encounter", []query.Param{{Key: "location.near", Value: "x"}}); !errors.Is(err, query.ErrInvalidValue) {
			t.Errorf("chained near with a bad value: %v", err)
		}
	})
}

// Es un parámetro special como cualquier otro: un OR entre valores y un AND
// con otros filtros del mismo recurso.
func TestSpecNearCombinesWithOtherFilters(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		js := `{"resourceType":"Location","name":"Clinic","status":"active","position":{"longitude":-70.65,"latitude":-33.45}}`
		e.want(t, "near and name", true, "Location", js, "near", "-33.46|-70.66|10|km", "name", "Clin")
		e.want(t, "near and a failing name", false, "Location", js, "near", "-33.46|-70.66|10|km", "name", "Hospital")
		e.want(t, "a failing near and a name", false, "Location", js, "near", "48.85|2.35|10|km", "name", "Clin")
		e.want(t, "an OR of a far and a near", true, "Location", js, "near", "48.85|2.35|10|km,-33.46|-70.66|10|km")
	})
}

// R4 §3.1.1.4.21 y R5 §3.2.1.5.15: «geographic point to point» sobre WGS84. Cerca
// del antípoda la distancia es el arco exacto sobre la esfera de la ADR-013:
// de (0, 0) a (0, 179,999999) es R·Δλ (sobre el ecuador el arco es el ángulo
// por el radio), 20 015 114,331 m. Un radio a 1 cm por encima del arco exacto
// tiene que casar y uno a 1 cm por debajo, no (hallazgo 3 de la ronda 1 del
// code review): la forma con asin se equivoca 11 cm cerca de π.
func TestSpecNearAntipodalArcIsExact(t *testing.T) {
	exact := testEarthRadius * 179.999999 * math.Pi / 180
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		res := e.extract(t, "Location", location("0", "0"))
		for _, c := range []struct {
			delta float64
			want  bool
		}{{0.01, true}, {-0.01, false}} {
			q := e.parseQ(t, "Location", nil, "near", fmt.Sprintf("0|179.999999|%.3f|m", exact+c.delta))
			if got, err := query.Match(res, q); err != nil || got != c.want {
				t.Errorf("radius exact%+.2f m: %v, %v; want %v", c.delta, got, err, c.want)
			}
		}
		q := e.parseQ(t, "Location", nil, "near", "0|179.999999|1|km")
		if d, ok := query.NearDistance(res, q); !ok || math.Abs(d-exact) > 0.005 {
			t.Errorf("NearDistance = %.4f, %v; want %.4f within 5 mm", d, ok, exact)
		}
	})
}

// R4 §8.7.5.1 y R5 §8.7.6.1.1: la distancia de un recurso es la mínima a las
// posiciones pedidas; con varios `near` (AND) es el mínimo sobre todos los
// filtros, no la del primero (hallazgo 6 de la ronda 1). Metamórfico: permutar
// los filtros no cambia el resultado, que es el del punto más cercano.
func TestSpecNearDistanceIsMinimumOverAllFiltersAndPermutations(t *testing.T) {
	arc := func(deg float64) float64 { return testEarthRadius * deg * math.Pi / 180 }
	points := []string{"0|0.01|10|km", "0|0.002|10|km", "0|-0.05|10|km", "0|0.5|10|km"}
	want := arc(0.002)
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		res := e.extract(t, "Location", location("0", "0"))
		var perm func(rest, done []string)
		n := 0
		perm = func(rest, done []string) {
			if len(rest) == 0 {
				var kv []string
				for _, p := range done {
					kv = append(kv, "near", p)
				}
				q := e.parseQ(t, "Location", nil, kv...)
				d, ok := query.NearDistance(res, q)
				if !ok || !closeTo(d, want, 1e-9) {
					t.Errorf("order %v: NearDistance = %v, %v; want %v", done, d, ok, want)
				}
				n++
				return
			}
			for i := range rest {
				next := append(append([]string{}, rest[:i]...), rest[i+1:]...)
				perm(next, append(append([]string{}, done...), rest[i]))
			}
		}
		perm(points, nil)
		if n != 24 {
			t.Fatalf("%d permutations", n)
		}
	})
}
