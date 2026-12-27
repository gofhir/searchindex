package query

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gofhir/searchindex"
)

// Búsqueda de los recursos contenidos (plan 011b, D8; ADR-013): R4 §3.1.1.5.5
// y R5 §3.2.1.7.8.4, «_contained: false (default): Do not search and return
// contained resources; true: search and return only contained resources;
// both». MatchContained juzga a los contenidos; Match, a los recursos que no lo
// son, y con `_contained=true` no devuelve ninguno («only contained
// resources»).

// ContainedRef localiza a un recurso contenido: su contenedor (tipo, id y
// versión, los del servidor) y el hijo dentro de él, por su id local o, si no
// tiene, por su posición en el arreglo `contained`. Dos contenedores con el
// mismo `#p` son dos referencias distintas: el contenido no tiene identidad en
// el servidor, solo la de su contenedor y su lugar en él.
type ContainedRef struct {
	ContainerType, ContainerID, ContainerVersion string
	// ID es el id local del hijo (el de `#id`). Vacío si el hijo no tiene id y se
	// localiza por Position.
	ID string
	// Position es el lugar del hijo en `contained`, desde 0. Solo vale sin ID.
	Position int
}

// ByPosition dice que el hijo no tiene id y se localiza por su posición.
func (c ContainedRef) ByPosition() bool { return c.ID == "" }

// compareContainedRef ordena los contenedores y, dentro de uno, los hijos con id
// (por id) antes que los que no lo tienen (por posición).
func compareContainedRef(a, b *ContainedRef) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Or(
		cmp.Compare(a.ContainerType, b.ContainerType),
		cmp.Compare(a.ContainerID, b.ContainerID),
		cmp.Compare(a.ContainerVersion, b.ContainerVersion),
		cmp.Compare(boolInt(a.ByPosition()), boolInt(b.ByPosition())),
		cmp.Compare(a.ID, b.ID),
		cmp.Compare(a.Position, b.Position),
	)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ContainedMatch es un recurso contenido que casa con la consulta.
type ContainedMatch struct {
	ContainedRef
	// Type es el tipo del recurso contenido (el tipo buscado).
	Type string
	// Result es el índice del contenido, para ordenarlo (SortedContained) y para
	// que Include lea sus referencias.
	Result searchindex.Result
}

// Identified es el contenido como elemento de una página para Include: su
// referencia lo distingue de un recurso del servidor con el mismo tipo e id
// (el contenido `#p` no es `Patient/p`).
func (c ContainedMatch) Identified() Identified {
	ref := c.ContainedRef
	return Identified{Type: c.Type, Result: c.Result, Contained: &ref}
}

// IdentityVersion es la versión del recurso juzgado (o del contenedor, en
// MatchContained, que la devuelve en ContainedRef.ContainerVersion). Con ella, una
// subida de jerarquía que llega a ese recurso sabe qué versión es; sin ella, no
// casa con una consulta que pide una.
func IdentityVersion(version string) MatchOption {
	return func(c *matchConfig) { c.identVersion = version }
}

// MatchContained juzga cada recurso contenido del tipo buscado de r, el Result
// de su contenedor, y devuelve los que casan, en un orden determinista (los
// que tienen id, por id; luego los que no, por posición). r es el contenedor:
// su identidad (tipo e id) la da Identity (obligatoria: sin ella dos
// contenedores no se distinguen, ErrNoIdentity) y su versión IdentityVersion.
// Las demás opciones son las de Match.
//
// Sin `_contained` o con `false` no se busca nada: nil. `_containedType` no
// cambia qué casa; es del servidor, que devuelve el contenedor o el contenido.
//
// Cada contenido se juzga con su contenedor como contexto: `#` es el
// contenedor y `#x` un hermano, en cadenas, `_has` y compartimentos (un
// contenido `#p` no es `Patient/p` para `{def}`). Nunca es recursivo: un
// contenido no contiene (dom-2).
//
// Un Result sin ContainedByPosition (escrito antes de esta versión) no prueba
// que no haya contenidos sin id: ErrIndeterminate, no un falso negativo. Si un
// contenido no se puede juzgar, se devuelven los que casan con seguridad y un
// error con los de los demás (los errores de Match).
func MatchContained(r searchindex.Result, q Query, opts ...MatchOption) ([]ContainedMatch, error) {
	if len(q.Errors) > 0 {
		return nil, fmt.Errorf("%w: %d parameters failed to parse", ErrInvalidQuery, len(q.Errors))
	}
	fam, err := familyOf(q.FHIRVersion)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidQuery, err)
	}
	if q.Contained != ContainedTrue && q.Contained != ContainedBoth {
		return nil, nil
	}
	m := &matcher{base: q.Base, rules: matchRulesByFamily[fam]}
	for _, o := range opts {
		o(&m.cfg)
	}
	if m.cfg.ctx == nil {
		m.cfg.ctx = context.Background()
	}
	if m.cfg.ident == nil {
		return nil, fmt.Errorf("%w: the container of the contained resources", ErrNoIdentity)
	}
	if !r.ContainedByPosition {
		return nil, fmt.Errorf("%w: the Result was indexed without its contained resources by position; index it again", ErrIndeterminate)
	}
	ctr := &container{typ: m.cfg.ident.typ, res: r, self: &identity{typ: m.cfg.ident.typ, id: m.cfg.ident.id}, version: m.cfg.identVersion}
	ref := ContainedRef{ContainerType: ctr.typ, ContainerID: ctr.self.id, ContainerVersion: m.cfg.identVersion}

	type child struct {
		ref ContainedRef
		cr  searchindex.ContainedResource
	}
	var children []child
	ids := make([]string, 0, len(r.Contained))
	for id, cr := range r.Contained {
		if cr.Type == q.ResourceType {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		c := ref
		c.ID = id
		children = append(children, child{c, r.Contained[id]})
	}
	positions := make([]int, 0, len(r.ContainedAt))
	for pos, cr := range r.ContainedAt {
		if cr.Type == q.ResourceType {
			positions = append(positions, pos)
		}
	}
	slices.Sort(positions)
	for _, pos := range positions {
		c := ref
		c.Position = pos
		children = append(children, child{c, r.ContainedAt[pos]})
	}

	var errs []error
	var out []ContainedMatch
	for _, ch := range children {
		res := searchindex.Result{Index: ch.cr.Index, Warnings: ch.cr.Warnings}
		self := &identity{typ: ch.cr.Type, id: ch.ref.ID, contained: true}
		ok, err := m.sub(res, self, ctr).judge(q)
		switch {
		case err != nil:
			errs = append(errs, err)
		case ok:
			out = append(out, ContainedMatch{ContainedRef: ch.ref, Type: ch.cr.Type, Result: res})
		}
	}
	return out, errors.Join(errs...)
}

// judge es el cuerpo de Match: los filtros con AND y el compartimento, contra el
// recurso de este matcher.
func (m *matcher) judge(q Query) (bool, error) {
	for _, f := range q.Filters {
		if err := m.validate(f); err != nil {
			return false, err
		}
	}
	var errs []error
	for _, f := range q.Filters {
		ok, err := m.filter(f)
		switch {
		case err != nil:
			errs = append(errs, err)
		case !ok:
			return false, nil
		}
	}
	if q.Compartment != nil {
		ok, err := m.compartment(q.Compartment)
		switch {
		case err != nil:
			errs = append(errs, err)
		case !ok:
			return false, nil
		}
	}
	if len(errs) > 0 {
		return false, errors.Join(errs...)
	}
	return true, nil
}

// SortedContained arma la clave de orden de un contenido: la identidad que
// desempata es su ContainedRef (dos contenedores con el mismo `#p` son
// resultados distintos), no un tipo y un id del servidor.
func (q Query) SortedContained(c ContainedMatch, opts ...MatchOption) Sorted {
	ref := c.ContainedRef
	return Sorted{Type: c.Type, Contained: &ref, Keys: q.SortKeys(c.Result, opts...)}
}
