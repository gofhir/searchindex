package query

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/gofhir/searchindex"
)

// Los otros recursos que Match necesita para seguir una cadena, un _has o un
// compartimento (plan 011a, D4; ADR-012). Entran por una interfaz, como la
// terminología en el 010: la librería no sabe de almacenamiento.

// Errores de Match de la 011a, distinguibles con errors.Is.
var (
	// ErrNoResources: el recorrido necesita salir del recurso (una cadena hacia
	// otro recurso del servidor, un _has sobre un destino del servidor o la
	// regla de los enlazados) y no hay WithResources. Nunca se confunde con un
	// false. Un recorrido que solo pasa por contenidos no lo necesita.
	ErrNoResources = errors.New("query: the query needs other resources (WithResources)")
	// ErrNoIdentity: un _has, un compartimento o un {def} necesitan saber quién
	// es el recurso juzgado (Identity), y la identidad no se deduce del índice.
	ErrNoIdentity = errors.New("query: the query needs the identity of the resource (Identity)")
)

// Resources son los otros recursos del servidor.
type Resources interface {
	// Get devuelve el recurso resourceType/id de este servidor; version vacía es
	// la actual. Si se pidió una versión y no la tiene, devuelve la actual con
	// Fallback.
	Get(ctx context.Context, resourceType, id, version string) (Found, error)
	// Referencing devuelve las versiones actuales de los recursos de
	// resourceType cuyo param referencia a targetType/targetID, en forma relativa
	// o absoluta con alguna de las bases. Incomplete dice si alguno de ese tipo
	// tiene una advertencia incomplete en param: su ausencia en la lista no es
	// segura.
	Referencing(ctx context.Context, resourceType, param, targetType, targetID string, base []string) (Referrers, error)
}

// Identified es un recurso de este servidor con su identidad y su índice.
type Identified struct {
	Type, ID, Version string
	Result            searchindex.Result
}

// Found es la respuesta de Resources.Get.
type Found struct {
	Exists   bool
	Resource Identified // con Version, la versión devuelta
	Fallback bool       // se pidió otra versión y no la había: es la actual
}

// Referrers es la respuesta de Resources.Referencing.
type Referrers struct {
	Resources  []Identified
	Incomplete bool
}

// NoteKind es la clase de una Note.
type NoteKind string

// NoteVersionFallback: una referencia versionada se juzgó contra la versión
// actual porque Resources no tiene la pedida (R4 §3.1.1.4.13: «Where a search
// does not act on the referenced version, search results SHOULD contain a
// OperationOutcome with a warning»).
const NoteVersionFallback NoteKind = "version-fallback"

// Note es un aviso de Match que no cambia su resultado: el núcleo decide si
// emite el OperationOutcome.
type Note struct {
	Kind NoteKind
	// Key es la clave del parámetro de la consulta que seguía la referencia.
	Key string
	// Type, ID y Version son la referencia que no se pudo seguir como estaba
	// escrita (Version es la que no existe).
	Type, ID, Version string
}

// MemoryResources es la implementación en memoria de Resources, con versiones.
// La usan los tests y los oráculos; el núcleo sobre PostgreSQL traduce la
// consulta a SQL y no la necesita para buscar (plan 011a, D4). Es seguro para
// uso concurrente.
type MemoryResources struct {
	mu     sync.RWMutex
	byType map[string]map[string][]Identified // tipo → id → versiones, la última es la actual
}

// NewMemoryResources crea un MemoryResources vacío.
func NewMemoryResources() *MemoryResources {
	return &MemoryResources{byType: map[string]map[string][]Identified{}}
}

// Add guarda una versión de un recurso. La última que se agrega de un mismo
// tipo e id es la actual; una versión repetida reemplaza a la anterior.
func (m *MemoryResources) Add(r Identified) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := m.byType[r.Type]
	if ids == nil {
		ids = map[string][]Identified{}
		m.byType[r.Type] = ids
	}
	vs := ids[r.ID]
	for i := range vs {
		if vs[i].Version == r.Version {
			vs[i] = r
			ids[r.ID] = vs
			return
		}
	}
	ids[r.ID] = append(vs, r)
}

// Get implementa Resources.
func (m *MemoryResources) Get(_ context.Context, resourceType, id, version string) (Found, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	vs := m.byType[resourceType][id]
	if len(vs) == 0 {
		return Found{}, nil
	}
	cur := vs[len(vs)-1]
	if version == "" {
		return Found{Exists: true, Resource: cur}, nil
	}
	for _, v := range vs {
		if v.Version == version {
			return Found{Exists: true, Resource: v}, nil
		}
	}
	return Found{Exists: true, Resource: cur, Fallback: true}, nil
}

// Referencing implementa Resources: recorre las versiones actuales del tipo.
// Una referencia versionada cuenta como referencia al recurso: la búsqueda
// inversa es sobre versiones actuales y no distingue la versión que se refiere.
func (m *MemoryResources) Referencing(_ context.Context, resourceType, param, targetType, targetID string, base []string) (Referrers, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt := &matcher{base: base}
	var out Referrers
	ids := make([]string, 0, len(m.byType[resourceType]))
	for id := range m.byType[resourceType] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		vs := m.byType[resourceType][id]
		cur := vs[len(vs)-1]
		mt.res = cur.Result
		if mt.complete(param) != nil {
			out.Incomplete = true
		}
		for _, e := range cur.Result.Index.References[param] {
			if l, ok := mt.local(e); ok && l.typ == targetType && l.id == targetID {
				out.Resources = append(out.Resources, cur)
				break
			}
		}
	}
	return out, nil
}
