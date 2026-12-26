package query

import (
	"math"
	"testing"
)

// greatCircle sobre pares exactamente antípodas (R4 §3.1.1.4.21, «geographic
// point to point»): la distancia es media circunferencia, nunca NaN (con
// haversine el seno cuadrado salía de redondeo 2,2×10⁻¹⁶ por encima de 1 y asin
// no tenía resultado; ADR-013).
func TestSpecNearGreatCircleAntipodesAreNeverNaN(t *testing.T) {
	half := math.Pi * earthRadiusMeters
	n := 0
	for lat := -89.0; lat <= 89; lat++ {
		for lon := -179.0; lon <= 179; lon++ {
			qlon := lon + 180
			if qlon > 180 {
				qlon -= 360
			}
			d := greatCircle(lat, lon, -lat, qlon)
			if math.IsNaN(d) || math.Abs(d-half) > 1 {
				t.Fatalf("(%v, %v) to its antipode: %v, want half a circumference (%v)", lat, lon, d, half)
			}
			n++
		}
	}
	if n < 30000 {
		t.Fatalf("only %d pairs", n)
	}
}
