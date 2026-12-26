package query_test

import (
	"context"

	"github.com/gofhir/searchindex/query"
)

// ignoresTypes es un Resources que implementa Canonicals sin respetar la
// restricción de tipos: devuelve todo recurso con la URL.
type ignoresTypes struct{ *query.MemoryResources }

func (i ignoresTypes) ByCanonical(ctx context.Context, url, version string, partial bool, _ []string) ([]query.Identified, error) {
	return i.MemoryResources.ByCanonical(ctx, url, version, partial, nil)
}

// recordsTypes guarda los tipos con que se le pide un canonical.
type recordsTypes struct {
	ignoresTypes
	types []string
}

func (r *recordsTypes) ByCanonical(ctx context.Context, url, version string, partial bool, types []string) ([]query.Identified, error) {
	r.types = append(r.types, types...)
	return r.ignoresTypes.ByCanonical(ctx, url, version, partial, types)
}
