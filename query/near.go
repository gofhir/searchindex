package query

// near (plan 011b, D5; ADR-013): R4 §3.1.1.4.21 y Location §8.7.5.1, R5
// §3.2.1.5.15 y Location §8.7.6.1.1. Excepción a la regla 5 con la ADR-013: el
// formato `latitud|longitud|distancia|unidades`, el km por defecto y el radio
// medio de la Tierra.

import (
	"fmt"
	"math"
	"regexp"
	"sync"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query/escape"
	"github.com/gofhir/searchindex/ucum"
)

const (
	// earthRadiusMeters es el radio medio de la Tierra de la IUGG (R1 =
	// (2a+b)/3 = 6 371 008,8 m sobre WGS84). La especificación no define el
	// algoritmo de distancia («geographic point to point, or path via road»,
	// R5): distancia sobre la esfera, con un error máximo de ~0,5 % contra el
	// elipsoide (ADR-013).
	earthRadiusMeters = 6371008.8
	// nearToleranceMeters es el redondeo que se admite sobre el radio: −180° y
	// +180° en el ecuador daban 1,56×10⁻⁹ m con haversine. Solo con radio mayor
	// que cero; con 5×10⁻⁹° de longitud la diferencia ya es 0,556 mm, así que
	// no sustituye a la igualdad del radio cero.
	nearToleranceMeters = 0.001
	// defaultNearUnit es la unidad cuando no se escribe: «If no units are
	// specified, then the default is kilometers» (R4 §3.1.1.4.21).
	defaultNearUnit = "km"
	// nearLengthUnit es la unidad base UCUM de la longitud.
	nearLengthUnit = "m"
)

// NearValue es un valor de `near`: un punto y un radio (WGS84).
type NearValue struct {
	Latitude, Longitude decimal.Decimal
	// Radius son los metros: la distancia pedida convertida desde sus unidades
	// UCUM, o la de WithNearDefault. Cero es igualdad geográfica.
	Radius float64
	// Defaulted: el valor no traía distancia y se usó la de WithNearDefault.
	Defaulted bool
}

// WithNearDefault da la distancia, en metros, de un `near` escrito sin ella: la
// especificación deja ese caso «at the server's discretion» y las unidades «are
// irrelevant». Sin esta opción, un `near` sin distancia es ErrInvalidValue: la
// librería no esconde un número (el legacy usaba 5 km). Cero y los negativos no
// son una distancia por defecto válida: el valor da ErrInvalidValue.
func WithNearDefault(meters float64) ParseOption {
	return func(c *parseConfig) { c.nearDefault, c.hasNearDefault = meters, true }
}

var nearNumber = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

var (
	lengthOnce sync.Once
	lengthConv *ucum.Canonicalizer
	lengthErr  error
)

func lengthConverter() (*ucum.Canonicalizer, error) {
	lengthOnce.Do(func() { lengthConv, lengthErr = ucum.New() })
	return lengthConv, lengthErr
}

// metersOf convierte una distancia en unidades UCUM de longitud a metros.
func metersOf(d decimal.Decimal, unit string) (float64, error) {
	conv, err := lengthConverter()
	if err != nil {
		return 0, fmt.Errorf("query: UCUM: %w", err)
	}
	c, ok := conv.Canonical(d, unit)
	if !ok || c.Code != nearLengthUnit {
		return 0, fmt.Errorf("%w: %q is not a UCUM unit of length", ErrInvalidValue, unit)
	}
	f, _ := c.Value.Float64()
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("%w: the distance is out of range", ErrInvalidValue)
	}
	return f, nil
}

// near lee un valor `latitud|longitud[|distancia[|unidades]]`. La descripción
// pone la latitud primero; el ejemplo de la especificación parece invertido
// (ADR-013): se sigue la descripción.
func (p *parser) near(raw string) (Value, error) {
	parts := escape.SplitPipe(raw, -1)
	if len(parts) < 2 || len(parts) > 4 {
		return Value{}, fmt.Errorf("%w: near %q is latitude|longitude[|distance[|units]]", ErrInvalidValue, raw)
	}
	lat, err := nearCoordinate(parts[0], "latitude")
	if err != nil {
		return Value{}, err
	}
	lon, err := nearCoordinate(parts[1], "longitude")
	if err != nil {
		return Value{}, err
	}
	if !searchindex.ValidCoordinates(lat, lon) {
		return Value{}, fmt.Errorf("%w: near %q: latitude must be in [-90, 90] and longitude in [-180, 180]", ErrInvalidValue, raw)
	}
	nv := &NearValue{Latitude: lat, Longitude: lon}
	if len(parts) == 2 || parts[2] == "" {
		// Sin distancia las unidades son irrelevantes y se ignoran.
		if !p.cfg.hasNearDefault {
			return Value{}, fmt.Errorf("%w: near %q has no distance and the parser has no default (WithNearDefault)", ErrInvalidValue, raw)
		}
		if p.cfg.nearDefault <= 0 || math.IsNaN(p.cfg.nearDefault) || math.IsInf(p.cfg.nearDefault, 0) {
			return Value{}, fmt.Errorf("%w: the default near distance must be positive", ErrInvalidValue)
		}
		nv.Radius, nv.Defaulted = p.cfg.nearDefault, true
		return Value{Near: nv}, nil
	}
	if !nearNumber.MatchString(parts[2]) {
		return Value{}, fmt.Errorf("%w: near %q: %q is not a decimal distance", ErrInvalidValue, raw, parts[2])
	}
	dist, err := decimal.NewFromString(parts[2])
	if err != nil {
		return Value{}, fmt.Errorf("%w: near %q: %v", ErrInvalidValue, raw, err)
	}
	if dist.IsNegative() {
		return Value{}, fmt.Errorf("%w: near %q: the distance is negative", ErrInvalidValue, raw)
	}
	unit := defaultNearUnit
	if len(parts) == 4 && parts[3] != "" {
		unit = parts[3]
	}
	if nv.Radius, err = metersOf(dist, unit); err != nil {
		return Value{}, err
	}
	return Value{Near: nv}, nil
}

func nearCoordinate(s, what string) (decimal.Decimal, error) {
	if !nearNumber.MatchString(s) {
		return decimal.Decimal{}, fmt.Errorf("%w: near: %q is not a decimal %s", ErrInvalidValue, s, what)
	}
	return decimal.NewFromString(s)
}

// greatCircle es la distancia en metros sobre la esfera de radio
// earthRadiusMeters: el ángulo central por la fórmula de Vincenty para la
// esfera, con atan2 (sin acos ni asin, que pierden cifras cerca de 0 y de π: con
// asin, 179,999999° sobre el ecuador se desvía 11 cm). No hay un valor que
// acotar: atan2 existe siempre, también en pares exactamente antípodas.
func greatCircle(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	p1, p2, dl := lat1*rad, lat2*rad, (lon2-lon1)*rad
	sinDl, cosDl := math.Sincos(dl)
	sin1, cos1 := math.Sincos(p1)
	sin2, cos2 := math.Sincos(p2)
	y := math.Hypot(cos2*sinDl, cos1*sin2-sin1*cos2*cosDl)
	x := sin1*sin2 + cos1*cos2*cosDl
	return earthRadiusMeters * math.Atan2(y, x)
}

// samePoint: igualdad geográfica, la de radio cero. Los dos polos son el mismo
// punto con cualquier longitud, y −180° y +180° también (sin tolerancia).
func samePoint(a searchindex.Coordinates, b *NearValue) bool {
	if !a.Latitude.Equal(b.Latitude) {
		return false
	}
	if a.Latitude.Abs().Equal(decimal.NewFromInt(90)) {
		return true
	}
	if a.Longitude.Equal(b.Longitude) {
		return true
	}
	return a.Longitude.Abs().Equal(decimal.NewFromInt(180)) && b.Longitude.Abs().Equal(decimal.NewFromInt(180))
}

func float(d decimal.Decimal) float64 { f, _ := d.Float64(); return f }

// nearMatches: la posición del recurso está a distancia ≤ la pedida (más la
// tolerancia, solo con radio mayor que cero).
func nearMatches(c searchindex.Coordinates, v *NearValue) bool {
	if v.Radius == 0 {
		return samePoint(c, v)
	}
	d := greatCircle(float(c.Latitude), float(c.Longitude), float(v.Latitude), float(v.Longitude))
	return d <= v.Radius+nearToleranceMeters
}

// NearDistance es la distancia mínima, en metros, entre las posiciones válidas
// del recurso y los puntos del primer filtro `near` de la consulta (`near=A,B`:
// la menor a cualquiera de los dos). Es lo que el servidor pone en la
// extensión location-distance y la clave de `_sort=near`. ok es falso si la
// consulta no tiene `near` o el recurso no tiene una posición válida: las
// posiciones fuera de rango no cuentan (plan 011b, D5).
func NearDistance(r searchindex.Result, q Query) (meters float64, ok bool) {
	// Con varios `near` (AND) es el mínimo sobre todos los filtros, así que
	// permutarlos no cambia el resultado.
	for _, f := range q.Filters {
		if f.Chain != nil || f.Has != nil || f.Missing != nil || !searchindex.IsNearParameter(f.Param) {
			continue
		}
		for _, c := range r.Index.Coordinates[f.Code] {
			if !searchindex.ValidCoordinates(c.Latitude, c.Longitude) {
				continue
			}
			for _, v := range f.Values {
				if v.Near == nil {
					continue
				}
				d := greatCircle(float(c.Latitude), float(c.Longitude), float(v.Near.Latitude), float(v.Near.Longitude))
				if !ok || d < meters {
					meters, ok = d, true
				}
			}
		}
	}
	return meters, ok
}

// NoteCoordinatesOutOfRange: el recurso tiene una posición fuera del rango de
// WGS84; no casa con `near` (plan 011b, D5). El mismo aviso con un índice
// escrito antes o después de que Extract advirtiera el rango.
const NoteCoordinatesOutOfRange NoteKind = "coordinates-out-of-range"

// nearEntries: las posiciones del parámetro, sin las que están fuera de rango
// (cada una da un Note).
func (m *matcher) nearEntries(f Filter) []searchindex.Coordinates {
	var out []searchindex.Coordinates
	for _, c := range m.res.Index.Coordinates[f.Code] {
		if !searchindex.ValidCoordinates(c.Latitude, c.Longitude) {
			m.note(Note{Kind: NoteCoordinatesOutOfRange, Key: f.Key})
			continue
		}
		out = append(out, c)
	}
	return out
}
