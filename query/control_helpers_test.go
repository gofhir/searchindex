package query_test

import (
	"slices"

	"github.com/gofhir/searchindex/query"
)

// controlCount es cuántos parámetros de la entrada terminaron en Control o en
// _contained / _containedType: no tienen posición, y con Filters, Unknown y
// Errors suman la entrada entera (plan 011b, D8).
func controlCount(q query.Query) int {
	n := len(q.Control)
	if q.Contained != "" {
		n++
	}
	if q.ContainedType != "" {
		n++
	}
	// Un _sort con claves válidas es un solo parámetro; si también tiene una
	// clave desconocida, ese parámetro ya está contado en Unknown (fase B).
	pos := map[int]bool{}
	for _, k := range q.Sort {
		pos[k.Pos] = true
	}
	for p := range pos {
		if !slices.ContainsFunc(q.Unknown, func(u query.Unknown) bool { return u.Key == "_sort" && u.Pos == p }) {
			n++
		}
	}
	return n
}
