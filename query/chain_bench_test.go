package query_test

import (
	"testing"

	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// BenchmarkParseChainWide mide el costo de leer una cadena con muchos destinos
// (plan 011a, §6.7 hallazgo 12): `entity._has:AuditEvent:entity:_id` en AuditEvent
// busca los parámetros de 145 tipos, y cada destino vuelve a leer los suyos.
func BenchmarkParseChainWide(b *testing.B) {
	defs, err := definitions.R4()
	if err != nil {
		b.Fatal(err)
	}
	params := []query.Param{{Key: "entity._has:AuditEvent:entity:_id", Value: "audit"}}
	b.ReportAllocs()
	for b.Loop() {
		q, err := query.Parse(defs, nil, "AuditEvent", params)
		if err != nil || len(q.Filters[0].Chain.Targets) != 145 {
			b.Fatalf("unexpected result: %v", err)
		}
	}
}
