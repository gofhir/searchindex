package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	// Contained, si no es nil, dice que es un recurso contenido (la coincidencia
	// de MatchContained): Type es el suyo, ID y Version quedan vacíos (no tiene
	// identidad en el servidor) y Contained lo localiza por su contenedor y su
	// lugar en él (plan 011b, D8). Include lo trata como una coincidencia más
	// de la página; nunca es un recurso incluido.
	Contained *ContainedRef
}

// Found es la respuesta de Resources.Get.
type Found struct {
	Exists   bool
	Resource Identified // con Version, la versión devuelta
	Fallback bool       // se pidió otra versión y no la había: es la actual
}

// Referrers es la respuesta de Resources.Referencing.
type Referrers struct {
	// Resources son los referentes, uno por recurso.
	Resources []Identified
	// Edges son las referencias, una por referencia (un recurso que referencia
	// dos veces aparece dos veces), con la versión que nombra (plan 011b, D2):
	// `_revinclude` descarta la que nombra otra versión que la del recurso de
	// la página. Una implementación que no las llena (nil) dice que no
	// distingue la versión nombrada: cada recurso de Resources cuenta como una
	// referencia sin versión.
	Edges      []Edge
	Incomplete bool
}

// Edge es una referencia de un recurso a otro: quién la escribe y la versión
// que nombra (vacía si no nombra ninguna). Fragment es el fragmento de un
// canonical (`url|v#frag`: el hijo contenido del destino); vacío en las demás
// referencias, y en una implementación que no lo informa. Una arista de
// canonical sin fragmento se verifica contra el índice del referente.
type Edge struct {
	From     Identified
	Version  string
	Fragment string
}

// edges devuelve las referencias de un Referrers, con la regla de Edges nil.
func (r Referrers) edges() []Edge {
	if r.Edges != nil {
		return r.Edges
	}
	out := make([]Edge, len(r.Resources))
	for i, x := range r.Resources {
		out[i] = Edge{From: x}
	}
	return out
}

// GetRequest pide una versión de un recurso (Resources.Get).
type GetRequest struct{ Type, ID, Version string }

// ReferencingRequest es una consulta de Resources.Referencing.
type ReferencingRequest struct{ ResourceType, Param, TargetType, TargetID string }

// BatchResources son las operaciones por lote de Resources (plan 011b, D2):
// una llamada por nivel y por parámetro en lugar de una por recurso, que en un
// servidor sobre SQL es un viaje. Es una interfaz opcional; getMany y
// referencingMany adaptan a quien no la implementa. Cada resultado queda en la
// posición de su solicitud.
type BatchResources interface {
	GetMany(ctx context.Context, reqs []GetRequest) ([]Found, error)
	ReferencingMany(ctx context.Context, reqs []ReferencingRequest, base []string) ([]Referrers, error)
}

// Canonicals es la interfaz opcional de Resources que resuelve las referencias
// a un canonical (plan 011b, D2; R5 references §2.1.3.0.7: «SHOULD first try to
// resolve the reference using the canonical reference»). Sin ella, `_include`
// no sigue un canonical: lo omite con un Note, nunca en silencio.
type Canonicals interface {
	// ByCanonical devuelve las versiones actuales de los recursos de este
	// servidor con esa URL (`url`) y versión: version vacía son todas; con
	// versión, la igual y, con partial, las que cubre
	// (searchindex.CanonicalVersionCovers). Pueden ser varias.
	//
	// types son los únicos tipos de recurso que se devuelven: sin fragmento,
	// los `target` del parámetro (o el `:Target` de la directiva) que son
	// canónicos en esta versión de FHIR; con un fragmento (`url|v#frag`) el
	// destino es el hijo contenido y lo que se pide es su contenedor, que puede
	// ser de cualquier tipo canónico: types son todos los canónicos, y Include
	// comprueba después que el contenedor tenga el hijo. Quien implementa devuelve solo
	// recursos de esos tipos (un `Device` con `url` igual no es el canonical
	// de un Questionnaire, aunque el parámetro `url` coincida; en SQL es un
	// `type IN (…)`); types vacío no restringe. Include vuelve a filtrar lo
	// que recibe por los mismos tipos: una implementación que los ignora no
	// cambia el resultado, solo lo encarece.
	ByCanonical(ctx context.Context, url, version string, partial bool, types []string) ([]Identified, error)
	// ReferencingCanonical devuelve los recursos de resourceType cuyo param es
	// una referencia canónica al recurso de esa URL y versión: una referencia
	// sin versión, o con una versión que la cubre (igual, o con partial la
	// parcial), cuenta. Edges lleva la versión y el fragmento que cada una nombra;
	// con un fragmento el destino es el hijo contenido, y Include comprueba que
	// el recurso de la página lo tenga.
	ReferencingCanonical(ctx context.Context, resourceType, param, url, version string, partial bool) (Referrers, error)
}

// CanonicalRequest es una consulta de Canonicals.ByCanonical.
type CanonicalRequest struct {
	URL, Version string
	Partial      bool
	// Types son los tipos admitidos como destino (ver Canonicals.ByCanonical).
	Types []string
}

// CanonicalReferrersRequest es una consulta de Canonicals.ReferencingCanonical.
type CanonicalReferrersRequest struct {
	ResourceType, Param, URL, Version string
	Partial                           bool
}

// BatchCanonicals son las operaciones por lote de Canonicals, opcionales como
// BatchResources.
type BatchCanonicals interface {
	ByCanonicalMany(ctx context.Context, reqs []CanonicalRequest) ([][]Identified, error)
	ReferencingCanonicalMany(ctx context.Context, reqs []CanonicalReferrersRequest) ([]Referrers, error)
}

// getMany usa GetMany si Resources lo implementa y, si no, una Get por solicitud.
func getMany(ctx context.Context, r Resources, reqs []GetRequest) ([]Found, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	if b, ok := r.(BatchResources); ok {
		out, err := b.GetMany(ctx, reqs)
		if err == nil && len(out) != len(reqs) {
			return nil, fmt.Errorf("query: GetMany returned %d results for %d requests", len(out), len(reqs))
		}
		return out, err
	}
	out := make([]Found, len(reqs))
	for i, q := range reqs {
		f, err := r.Get(ctx, q.Type, q.ID, q.Version)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

// referencingMany usa ReferencingMany si Resources lo implementa y, si no, una
// Referencing por solicitud.
func referencingMany(ctx context.Context, r Resources, reqs []ReferencingRequest, base []string) ([]Referrers, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	if b, ok := r.(BatchResources); ok {
		out, err := b.ReferencingMany(ctx, reqs, base)
		if err == nil && len(out) != len(reqs) {
			return nil, fmt.Errorf("query: ReferencingMany returned %d results for %d requests", len(out), len(reqs))
		}
		return out, err
	}
	out := make([]Referrers, len(reqs))
	for i, q := range reqs {
		f, err := r.Referencing(ctx, q.ResourceType, q.Param, q.TargetType, q.TargetID, base)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

// byCanonicalMany y referencingCanonicalMany: lo mismo para Canonicals.
func byCanonicalMany(ctx context.Context, c Canonicals, reqs []CanonicalRequest) ([][]Identified, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	if b, ok := c.(BatchCanonicals); ok {
		out, err := b.ByCanonicalMany(ctx, reqs)
		if err == nil && len(out) != len(reqs) {
			return nil, fmt.Errorf("query: ByCanonicalMany returned %d results for %d requests", len(out), len(reqs))
		}
		return out, err
	}
	out := make([][]Identified, len(reqs))
	for i, q := range reqs {
		f, err := c.ByCanonical(ctx, q.URL, q.Version, q.Partial, q.Types)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

func referencingCanonicalMany(ctx context.Context, c Canonicals, reqs []CanonicalReferrersRequest) ([]Referrers, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	if b, ok := c.(BatchCanonicals); ok {
		out, err := b.ReferencingCanonicalMany(ctx, reqs)
		if err == nil && len(out) != len(reqs) {
			return nil, fmt.Errorf("query: ReferencingCanonicalMany returned %d results for %d requests", len(out), len(reqs))
		}
		return out, err
	}
	out := make([]Referrers, len(reqs))
	for i, q := range reqs {
		f, err := c.ReferencingCanonical(ctx, q.ResourceType, q.Param, q.URL, q.Version, q.Partial)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

// NoteKind es la clase de una Note.
type NoteKind string

// NoteVersionFallback: una referencia versionada se juzgó contra la versión
// actual porque Resources no tiene la pedida (R4 §3.1.1.4.13: «Where a search
// does not act on the referenced version, search results SHOULD contain a
// OperationOutcome with a warning»).
const NoteVersionFallback NoteKind = "version-fallback"

// NoteCanonicalNotResolved: `_include` o `_revinclude` encontró una referencia
// canónica y Resources no implementa Canonicals: no se siguió. Nunca se omite
// en silencio (plan 011b, D2).
const NoteCanonicalNotResolved NoteKind = "canonical-not-resolved"

// NoteIncludeTruncated: Include se detuvo en el tope de iteraciones o de
// recursos (WithIncludeLimit) y faltan recursos por incluir; no es un corte
// silencioso (plan 011b, D2).
const NoteIncludeTruncated NoteKind = "include-truncated"

// Note es un aviso de Match que no cambia su resultado: el núcleo decide si
// emite el OperationOutcome.
type Note struct {
	Kind NoteKind
	// Key es la clave del parámetro de la consulta que seguía la referencia.
	Key string
	// Type, ID y Version son la referencia que no se pudo seguir como estaba
	// escrita (Version es la que no existe).
	Type, ID, Version string
	// URL es el canonical que no se pudo resolver (NoteCanonicalNotResolved).
	URL string
	// Level es el nivel de lo que no entró por el tope (NoteIncludeTruncated):
	// 0 son las coincidencias, 1 lo que sale de ellas, 2 la primera iteración.
	Level int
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

// Referencing implementa Resources: recorre las versiones actuales del tipo y
// devuelve una arista por referencia, con la versión que nombra (plan 011b,
// D2); Resources trae cada referente una sola vez.
func (m *MemoryResources) Referencing(_ context.Context, resourceType, param, targetType, targetID string, base []string) (Referrers, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt := &matcher{base: base}
	var out Referrers
	out.Edges = []Edge{}
	for _, cur := range m.currentsLocked(resourceType) {
		mt.res = cur.Result
		if mt.complete(param) != nil {
			out.Incomplete = true
		}
		listed := false
		for _, e := range cur.Result.Index.References[param] {
			// `Tipo/id#hijo` nombra al contenido, no al recurso: Referencing no lo
			// devuelve (pérdida conocida de `_revinclude`, ADR-013).
			if l, ok := mt.local(e); ok && l.frag == "" && l.typ == targetType && l.id == targetID {
				if !listed {
					out.Resources = append(out.Resources, cur)
					listed = true
				}
				out.Edges = append(out.Edges, Edge{From: cur, Version: l.version})
			}
		}
	}
	return out, nil
}

// currentsLocked son las versiones actuales de un tipo, por id.
func (m *MemoryResources) currentsLocked(resourceType string) []Identified {
	ids := make([]string, 0, len(m.byType[resourceType]))
	for id := range m.byType[resourceType] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Identified, len(ids))
	for i, id := range ids {
		vs := m.byType[resourceType][id]
		out[i] = vs[len(vs)-1]
	}
	return out
}

// ByCanonical implementa Canonicals: el recurso es canónico si su índice tiene
// la URL en el parámetro de la URL y su tipo es uno de types (vacío: todos); la
// versión se lee del parámetro de la versión (searchindex.CanonicalURLCode y
// CanonicalVersionCode).
func (m *MemoryResources) ByCanonical(_ context.Context, url, version string, partial bool, types []string) ([]Identified, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Identified
	all := make([]string, 0, len(m.byType))
	for t := range m.byType {
		if len(types) == 0 || slices.Contains(types, t) {
			all = append(all, t)
		}
	}
	sort.Strings(all)
	for _, t := range all {
		for _, cur := range m.currentsLocked(t) {
			if canonicalIdentity(cur, url, version, partial) {
				out = append(out, cur)
			}
		}
	}
	return out, nil
}

// canonicalIdentity: la URL del recurso es url y su versión la que pide version.
func canonicalIdentity(r Identified, url, version string, partial bool) bool {
	hasURL := false
	for _, u := range r.Result.Index.URIs[searchindex.CanonicalURLCode] {
		if u == url {
			hasURL = true
		}
	}
	if !hasURL {
		return false
	}
	if version == "" {
		return true
	}
	for _, t := range r.Result.Index.Tokens[searchindex.CanonicalVersionCode] {
		if t.Code == version || partial && searchindex.CanonicalVersionCovers(version, t.Code) {
			return true
		}
	}
	return false
}

// ReferencingCanonical implementa Canonicals.
func (m *MemoryResources) ReferencingCanonical(_ context.Context, resourceType, param, url, version string, partial bool) (Referrers, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := Referrers{Edges: []Edge{}}
	for _, cur := range m.currentsLocked(resourceType) {
		listed := false
		for _, e := range cur.Result.Index.References[param] {
			if e.Kind != searchindex.KindCanonical {
				continue
			}
			eu, ev, frag := e.CanonicalParts()
			// Una referencia con versión no apunta a un recurso sin ella.
			if !canonicalVersionMatches(eu, ev, url, version, partial) {
				continue
			}
			if !listed {
				out.Resources = append(out.Resources, cur)
				listed = true
			}
			out.Edges = append(out.Edges, Edge{From: cur, Version: ev, Fragment: frag})
		}
	}
	return out, nil
}

var _ Canonicals = (*MemoryResources)(nil)
