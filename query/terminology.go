package query

import (
	"context"
	"errors"
)

// Errores de Match, distinguibles con errors.Is. Son los únicos que Match
// devuelve, junto con los de la terminología (plan 010, D8 y D9).
var (
	// ErrIndeterminate: el Index del parámetro puede estar incompleto (una
	// Warning de clase incomplete): ni un true ni un false son seguros.
	ErrIndeterminate = errors.New("query: the index of this parameter may be incomplete")
	// ErrNoTerminology: :in, :not-in, :above o :below sin la interfaz
	// Terminology (MatchOption WithTerminology).
	ErrNoTerminology = errors.New("query: terminology modifier needs a Terminology")
	// ErrInvalidQuery: la Query no se puede evaluar: trae errores de Parse o
	// no es de una versión conocida.
	ErrInvalidQuery = errors.New("query: invalid query")
)

// Terminology es la terminología que Match necesita para :in, :not-in, :above
// y :below de token (plan 010, D9). La implementa quien tenga los CodeSystem y
// ValueSet; este paquete no los carga.
type Terminology interface {
	// InValueSet dice si el código del sistema es miembro del ValueSet, dado
	// por su URL (R4 §3.1.1.4.10, :in).
	InValueSet(ctx context.Context, valueSet, system, code string) (bool, error)
	// Subsumes dice si ancestor subsume a code en el sistema, incluido el caso
	// ancestor == code (R4 §3.1.1.4.10, :above y :below).
	Subsumes(ctx context.Context, system, ancestor, code string) (bool, error)
}
