package query

import (
	"errors"
	"fmt"
	"slices"

	"github.com/gofhir/searchindex"
)

// Cadenas, _has, recursos contenidos y compartimentos en Match (plan 011a, D4 a
// D7; ADR-012).

// identity es la identidad del recurso juzgado. contained marca un recurso
// contenido: no tiene identidad en el servidor, solo un id local (D6).
type identity struct {
	typ, id   string
	contained bool
}

// container es el recurso que contiene a otros (o el que se juzga, si no es un
// contenido): su índice trae los contenidos y es contra él que se resuelve `#id`.
type container struct {
	typ  string
	res  searchindex.Result
	self *identity
	// version es la versión de res, si se conoce.
	version string
}

// Identity es la identidad del recurso que se juzga. La da quien llama: no se
// deduce del índice, porque leer `_id` sería escribir un código de FHIR en el
// código y un error de extracción no puede pasar por una identidad ausente. Sin
// ella, un _has o un compartimento dan ErrNoIdentity (D4).
func Identity(resourceType, id string) MatchOption {
	return func(c *matchConfig) {
		if resourceType == "" || id == "" {
			// Una identidad a medias no es una identidad: dejaría casar un
			// `{def}` o una búsqueda inversa con un recurso que no es ninguno.
			c.ident = nil
			return
		}
		c.ident = &identity{typ: resourceType, id: id}
	}
}

// WithResources entrega los otros recursos del servidor. Sin ellos, un
// recorrido que necesita salir del recurso da ErrNoResources (D4).
func WithResources(r Resources) MatchOption { return func(c *matchConfig) { c.resources = r } }

// WithNotes recibe los avisos que no cambian el resultado, como el fallback
// de una referencia versionada (D5).
func WithNotes(f func(Note)) MatchOption { return func(c *matchConfig) { c.notes = f } }

func (m *matcher) note(n Note) {
	if m.cfg.notes != nil {
		m.cfg.notes(n)
	}
}

// sub es el matcher de otro recurso, con la misma configuración y reglas.
func (m *matcher) sub(res searchindex.Result, self *identity, c *container) *matcher {
	return &matcher{res: res, base: m.base, rules: m.rules, cfg: m.cfg, self: self, container: c, current: m.current, hmemo: m.memo()}
}

// eval juzga un filtro anidado: primero lo que Match juzga de todos los filtros
// de la consulta, contra las entradas de este recurso.
func (m *matcher) eval(f Filter) (bool, error) {
	if err := m.validate(f); err != nil {
		return false, err
	}
	return m.filter(f)
}

// target es un recurso al que lleva una referencia.
type target struct {
	typ string
	m   *matcher
}

// follow lleva una referencia del índice a su destino. ok es falso si no hay
// destino que juzgar: una referencia externa, lógica o colgante, o a un tipo que
// la cadena no busca (tipos son los destinos de la cadena). Es un error si el
// recorrido necesita algo que no hay (ErrNoResources) o no se puede responder
// (ErrIndeterminate, un Result sin contenidos indexados).
func (m *matcher) follow(key string, e searchindex.Reference, wanted func(typ string) bool) (target, bool, error) {
	if e.Kind == searchindex.KindContained {
		return m.followContained(e)
	}
	if frag, ok := canonicalContained(e); ok {
		// «Canonical references may include a fragment when the reference is to
		// a contained resource» (references.html, R4 y R5): Extract la guarda
		// como canonical, y se sigue como un contenido. Un canonical por URL
		// hacia un recurso del servidor no se sigue (ADR-012).
		return m.followContained(searchindex.Reference{Kind: searchindex.KindContained, ID: frag})
	}
	loc, ok := m.local(e)
	if !ok || m.invalidQualified(loc) {
		return target{}, false, nil
	}
	if loc.frag != "" {
		return m.followFragment(key, e, loc, wanted)
	}
	if !wanted(loc.typ) {
		return target{}, false, nil
	}
	if m.cfg.resources == nil {
		return target{}, false, fmt.Errorf("%w: %s/%s", ErrNoResources, loc.typ, loc.id)
	}
	version := loc.version
	if m.current {
		// La pertenencia a un compartimento solo mira versiones actuales (D7).
		version = ""
	}
	found, err := m.cfg.resources.Get(m.cfg.ctx, loc.typ, loc.id, version)
	if err != nil {
		return target{}, false, err
	}
	if !found.Exists {
		return target{}, false, nil
	}
	if found.Fallback {
		m.note(Note{Kind: NoteVersionFallback, Key: key, Type: loc.typ, ID: loc.id, Version: version})
	}
	r := found.Resource
	self := &identity{typ: r.Type, id: r.ID}
	return target{typ: r.Type, m: m.sub(r.Result, self, &container{typ: r.Type, res: r.Result, self: self, version: r.Version})}, true, nil
}

// invalidQualified dice si loc es una referencia calificada de un contenido a su
// propio contenedor (o a un hermano suyo por el contenedor): R5 references
// §2.1.3.0.12 pide `#` o `#id` y «it's never possible to point to the container
// or a contained resource within it by absolute or versioned reference»; no se
// resuelve (plan 012, D3).
func (m *matcher) invalidQualified(loc locator) bool {
	c := m.container
	return m.rules.qualifiedContained && m.self != nil && m.self.contained &&
		c != nil && c.self != nil && loc.typ == c.typ && loc.id == c.self.id
}

// followFragment lleva `Tipo/id#hijo` (R5 references §2.1.3.0.12) al contenido
// hijo: lee el contenedor (con la versión que nombra, si la nombra) y sigue al
// hijo, como una cadena sigue a un contenido (ADR-012).
func (m *matcher) followFragment(key string, e searchindex.Reference, loc locator, wanted func(typ string) bool) (target, bool, error) {
	if e.TargetType != "" && !wanted(e.TargetType) {
		return target{}, false, nil
	}
	if m.cfg.resources == nil {
		return target{}, false, fmt.Errorf("%w: %s/%s#%s", ErrNoResources, loc.typ, loc.id, loc.frag)
	}
	version := loc.version
	if m.current {
		version = ""
	}
	found, err := m.cfg.resources.Get(m.cfg.ctx, loc.typ, loc.id, version)
	if err != nil {
		return target{}, false, err
	}
	if !found.Exists {
		return target{}, false, nil
	}
	if found.Fallback {
		m.note(Note{Kind: NoteVersionFallback, Key: key, Type: loc.typ, ID: loc.id, Version: version})
	}
	r := found.Resource
	if !r.Result.ContainedIndexed {
		return target{}, false, fmt.Errorf("%w: the Result of %s/%s was indexed without its contained resources, #%s cannot be followed", ErrIndeterminate, loc.typ, loc.id, loc.frag)
	}
	ce, ok := r.Result.Contained[loc.frag]
	if !ok || !wanted(ce.Type) {
		return target{}, false, nil // colgante, o de un tipo que la cadena no busca
	}
	c := &container{typ: r.Type, res: r.Result, self: &identity{typ: r.Type, id: r.ID}, version: r.Version}
	return target{typ: ce.Type, m: m.sub(searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, &identity{typ: ce.Type, id: loc.frag, contained: true}, c)}, true, nil
}

// followContained resuelve `#id` dentro del recurso que contiene (D5b): `#` es
// el contenedor y `#x` un hermano (R5 §2.1.3.0.10). Un Result sin contenidos
// indexados no prueba que no los haya: es indeterminado, nunca un false.
func (m *matcher) followContained(e searchindex.Reference) (target, bool, error) {
	c := m.container
	if e.ID == "" {
		return target{typ: c.typ, m: m.sub(c.res, c.self, c)}, true, nil
	}
	if !c.res.ContainedIndexed {
		return target{}, false, fmt.Errorf("%w: the Result was indexed without its contained resources, #%s cannot be followed", ErrIndeterminate, e.ID)
	}
	ce, ok := c.res.Contained[e.ID]
	if !ok {
		return target{}, false, nil // una referencia colgante
	}
	return target{typ: ce.Type, m: m.sub(searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, &identity{typ: ce.Type, id: e.ID, contained: true}, c)}, true, nil
}

// chain juzga una cadena (D5): casa si alguna entrada de la referencia apunta a
// un recurso, de un tipo de los destinos, que casa con lo que sigue.
func (m *matcher) chain(f Filter) (bool, error) {
	incomplete := m.complete(f.Code)
	wanted := func(typ string) bool {
		return slices.ContainsFunc(f.Chain.Targets, func(t ChainTarget) bool { return t.ResourceType == typ })
	}
	var errs []error
	for _, e := range m.res.Index.References[f.Code] {
		t, ok, err := m.follow(f.Key, e, wanted)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !ok {
			continue
		}
		for _, ct := range f.Chain.Targets {
			if ct.ResourceType != t.typ {
				continue
			}
			ok, err := t.m.eval(ct.Next)
			if err != nil {
				errs = append(errs, err)
			} else if ok {
				return true, nil // un true seguro gana
			}
		}
	}
	// Un false es falso si el índice de la referencia está completo y nada de lo
	// que se siguió fue indeterminado.
	if incomplete != nil {
		return false, incomplete
	}
	return false, errors.Join(errs...)
}

// has juzga un _has (D6): el recurso casa si algún recurso de Type, que lo
// referencia por Param, casa con lo que sigue.
func (m *matcher) has(f Filter) (bool, error) {
	h := f.Has
	if m.self != nil && m.self.contained {
		return m.hasInContainer(f)
	}
	if m.self == nil {
		return false, fmt.Errorf("%w: %s", ErrNoIdentity, f.Key)
	}
	if m.cfg.resources == nil {
		return false, fmt.Errorf("%w: %s", ErrNoResources, f.Key)
	}
	refs, err := m.cfg.resources.Referencing(m.cfg.ctx, h.ResourceType, h.Param.Code, m.self.typ, m.self.id, m.base)
	if err != nil {
		return false, err
	}
	var errs []error
	for _, x := range refs.Resources {
		xs := &identity{typ: x.Type, id: x.ID}
		sub := m.sub(x.Result, xs, &container{typ: x.Type, res: x.Result, self: xs, version: x.Version})
		ok, err := sub.eval(h.Next)
		if err != nil {
			errs = append(errs, err)
		} else if ok {
			return true, nil
		}
	}
	if refs.Incomplete {
		errs = append(errs, fmt.Errorf("%w: %s.%s of other resources may be incomplete", ErrIndeterminate, h.ResourceType, h.Param.Code))
	}
	return false, errors.Join(errs...)
}

// hasInContainer juzga un _has sobre un recurso contenido: un contenido no tiene
// identidad en el servidor, y `Type/id` sería otro recurso. Solo cuentan las
// referencias dentro del mismo contenedor, el contenedor y sus hermanos (R5
// §2.1.3.0.10), sin llamar a Resources (D6).
func (m *matcher) hasInContainer(f Filter) (bool, error) {
	h, c := f.Has, m.container
	if !c.res.ContainedIndexed {
		return false, fmt.Errorf("%w: the Result was indexed without its contained resources", ErrIndeterminate)
	}
	type candidate struct {
		res  searchindex.Result
		self *identity
	}
	// El contenedor primero y sus contenidos por id, el propio incluido (puede
	// referirse a sí mismo): el orden de un mapa no es estable, y el resultado y
	// los errores no deben depender de él.
	var cands []candidate
	if c.typ == h.ResourceType {
		cands = append(cands, candidate{c.res, c.self})
	}
	var ids []string
	for id, ce := range c.res.Contained {
		if ce.Type == h.ResourceType {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		ce := c.res.Contained[id]
		cands = append(cands, candidate{searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, &identity{typ: ce.Type, id: id, contained: true}})
	}
	// Los contenidos sin id también pueden referirse al juzgado (D8).
	var positions []int
	for pos, ce := range c.res.ContainedAt {
		if ce.Type == h.ResourceType {
			positions = append(positions, pos)
		}
	}
	slices.Sort(positions)
	for _, pos := range positions {
		ce := c.res.ContainedAt[pos]
		cands = append(cands, candidate{searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, &identity{typ: ce.Type, contained: true}})
	}
	var errs []error
	if !c.res.ContainedByPosition {
		// Un contenido sin id, que un Result anterior no indexó, podría ser el
		// referente: un true lo prueba, un false no (D8).
		errs = append(errs, fmt.Errorf("%w: the Result was indexed without its contained resources by position", ErrIndeterminate))
	}
	for _, x := range cands {
		sub := m.sub(x.res, x.self, c)
		refersToSelf := false
		for _, e := range x.res.Index.References[h.Param.Code] {
			// La misma arista que sigue la cadena directa (follow): un
			// canonical con fragmento a un contenido también es una referencia
			// (references.html, R4 y R5).
			// Un contenido sin id no se puede referir: `#` es el contenedor.
			if m.self.id != "" && (e.Kind == searchindex.KindContained && e.ID == m.self.id ||
				canonicalContainedIs(e, m.self.id)) {
				refersToSelf = true
				break
			}
		}
		if err := sub.complete(h.Param.Code); err != nil {
			errs = append(errs, err)
		}
		if !refersToSelf {
			continue
		}
		ok, err := sub.eval(h.Next)
		if err != nil {
			errs = append(errs, err)
		} else if ok {
			return true, nil
		}
	}
	return false, errors.Join(errs...)
}

// --- compartimentos (D7) -----------------------------------------------------

// compartment juzga la pertenencia del recurso al compartimento (D7). Solo con
// versiones actuales.
func (m *matcher) compartment(c *Compartment) (bool, error) {
	if m.self == nil {
		return false, fmt.Errorf("%w: a compartment", ErrNoIdentity)
	}
	cur := m.sub(m.res, m.self, m.container)
	cur.current = true
	ok, err := cur.inCompartment(c, c.ID)
	if ok || !cur.rules.linkedPatients || c.Def.URL != searchindex.PatientCompartmentURL {
		return ok, err
	}
	// Los enlazados (R4 y R4B): un recurso pertenece también al compartimento de
	// C/id si está en el de algún C/x cuyo recurso actual referencia a C/id por
	// el param de la propia fila de C. Un solo nivel (D7).
	var errs []error
	if err != nil {
		errs = append(errs, err)
	}
	if cur.cfg.resources == nil {
		return false, errors.Join(append(errs, fmt.Errorf("%w: the linked patients of %s/%s", ErrNoResources, c.Def.Code, c.ID))...)
	}
	for _, link := range c.Def.Params[c.Def.Code] {
		if link == searchindex.CompartmentSelf {
			continue
		}
		refs, rerr := cur.cfg.resources.Referencing(cur.cfg.ctx, c.Def.Code, link, c.Def.Code, c.ID, cur.base)
		if rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		if refs.Incomplete {
			errs = append(errs, fmt.Errorf("%w: %s.%s of other resources may be incomplete", ErrIndeterminate, c.Def.Code, link))
		}
		for _, x := range refs.Resources {
			ok, err := cur.inCompartment(c, x.ID)
			if err != nil {
				errs = append(errs, err)
			} else if ok {
				return true, nil
			}
		}
	}
	return false, errors.Join(errs...)
}

// inCompartment es la pertenencia directa al compartimento de C/id: `{def}`
// con la identidad C/id, o algún param que referencia a C/id.
func (m *matcher) inCompartment(c *Compartment, id string) (bool, error) {
	// Un contenido `#p` no es `Patient/p`: no tiene identidad en el servidor
	// (plan 011b, D8).
	if c.Self && !m.self.contained && m.self.typ == c.Def.Code && m.self.id == id {
		return true, nil
	}
	var errs []error
	for _, f := range c.Filters {
		if id != c.ID {
			rf, err := retarget(f, c.Def.Code+"/"+id)
			if err != nil {
				return false, err
			}
			f = rf
		}
		ok, err := m.eval(f)
		if err != nil {
			errs = append(errs, err)
		} else if ok {
			return true, nil
		}
	}
	return false, errors.Join(errs...)
}

// retarget copia un filtro de compartimento cambiando la referencia que busca
// su último eslabón.
func retarget(f Filter, ref string) (Filter, error) {
	if f.Chain != nil {
		ts := make([]ChainTarget, len(f.Chain.Targets))
		for i, t := range f.Chain.Targets {
			next, err := retarget(t.Next, ref)
			if err != nil {
				return Filter{}, err
			}
			ts[i] = ChainTarget{ResourceType: t.ResourceType, Next: next}
		}
		f.Chain = &Chain{Targets: ts}
		return f, nil
	}
	rv, err := searchindex.ParseReferenceValue(ref, isTypeName)
	if err != nil {
		return Filter{}, fmt.Errorf("%w: %v", ErrInvalidQuery, err)
	}
	f.Values = []Value{{Reference: &rv}}
	return f, nil
}

// canonicalContained: un canonical que es solo un fragmento (`#q`) apunta a un
// contenido. El fragmento está en su campo desde la 011b y dentro de URL antes
// (CanonicalParts).
func canonicalContained(e searchindex.Reference) (id string, ok bool) {
	if e.Kind != searchindex.KindCanonical {
		return "", false
	}
	url, version, fragment := e.CanonicalParts()
	if url != "" || version != "" || fragment == "" {
		return "", false
	}
	return fragment, true
}

func canonicalContainedIs(e searchindex.Reference, id string) bool {
	frag, ok := canonicalContained(e)
	return ok && frag == id
}
