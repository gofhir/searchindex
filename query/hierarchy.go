package query

// :above y :below sobre una referencia que apunta a una jerarquía estricta
// (plan 011b, D7; ADR-013): R4 §3.1.1.4.14, R5 §3.2.1.5.5.1.1 y §3.2.1.6.3. La
// relación sale de la extensión structuredefinition-hierarchy del elemento del
// tipo destino (searchindex.HierarchyProvider); ningún tipo ni elemento está
// escrito aquí.

import (
	"fmt"
	"slices"

	"github.com/gofhir/searchindex"
)

// hierarchiesOf son las jerarquías de los tipos destino del parámetro que se
// pueden recorrer (con el parámetro del elemento). Un destino sin jerarquía no
// aporta; sin ninguna, `:above` y `:below` no existen para ese parámetro
// (ErrInvalidModifier: un Patient.link circular no es una jerarquía). Una
// Definitions que no las publica da ErrUnsupportedModifier: no las adivina.
func (p *parser) hierarchiesOf(sp searchindex.SearchParameter) ([]searchindex.Hierarchy, error) {
	prov, ok := p.defs.(searchindex.HierarchyProvider)
	if !ok || !prov.HierarchiesRead() {
		return nil, fmt.Errorf("%w: the definitions do not publish hierarchies (load them with definitions.FromSet or the embedded data)", ErrUnsupportedModifier)
	}
	var out []searchindex.Hierarchy
	for _, t := range sp.Targets {
		for _, h := range prov.Hierarchies(t) {
			if h.Param != "" {
				out = append(out, h)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no target type of %s is a strict hierarchy", ErrInvalidModifier, sp.Code)
	}
	return out, nil
}

// hierarchyKey identifica el conjunto de un valor en un filtro: el modificador y
// el valor (el puntero es estable mientras dure el Match).
type hierarchyKey struct {
	mod string
	v   *searchindex.ReferenceValue
}

// hierarchySet es el conjunto de recursos (tipo/id) de un recorrido, o por qué
// no se pudo completar. pinned lleva la versión de cada nodo (tipo/id/versión;
// con la versión vacía, el nodo no tiene una conocida): una consulta versionada
// no casa con una entrada que nombra otra versión del mismo recurso.
type hierarchySet struct {
	members map[string]bool
	pinned  map[string]bool
	err     error
}

func newHierarchySet() *hierarchySet {
	return &hierarchySet{members: map[string]bool{}, pinned: map[string]bool{}}
}

// add suma un nodo del recorrido.
func (s *hierarchySet) add(typ, id, version string) {
	s.members[typ+"/"+id] = true
	s.pinned[typ+"/"+id+"/"+version] = true
}

// has dice si la entrada (tipo, id y la versión que nombra) está en el
// conjunto. Con una consulta versionada, una entrada que nombra una versión solo
// casa con el nodo de esa versión (o con uno sin versión conocida); una que no
// la nombra casa con el recurso, como siempre.
func (s *hierarchySet) has(typ, id, version string, versioned bool) bool {
	if versioned && version != "" {
		return s.pinned[typ+"/"+id+"/"+version] || s.pinned[typ+"/"+id+"/"]
	}
	return s.members[typ+"/"+id]
}

// hierarchical juzga una entrada contra un valor de :above o :below sobre una
// referencia con jerarquía. Un valor que no es de este servidor (una URL
// externa, un canonical) no tiene jerarquía que recorrer: casa por la regla de
// su forma (el canonical de :below, la igualdad literal).
func (m *matcher) hierarchical(f Filter, e searchindex.Reference, v Value) (bool, error) {
	if v.Reference == nil {
		return false, nil
	}
	q := v.Reference.Reference
	ql, qLocal := m.local(q)
	isHierarchyType := func(t string) bool {
		return slices.ContainsFunc(f.Hierarchy, func(h searchindex.Hierarchy) bool { return h.ResourceType == t })
	}
	// Una URL absoluta de este servidor cuyo tipo no es una jerarquía del
	// parámetro es un canonical (`:below` de la fase A), no un recurso.
	if !qLocal || q.Kind == searchindex.KindAbsolute && !isHierarchyType(ql.typ) {
		return m.reference(f.Modifier, "", e, v), nil
	}
	if e.Kind == searchindex.KindContained && e.ID != "" {
		return m.hierarchicalContained(f, e, v, map[string]bool{})
	}
	el, ok := m.entryLocator(e)
	// Un valor de solo id (`subject:below=7`) se busca solo entre los tipos que
	// tienen la jerarquía: la igualdad con otro tipo (`Patient/7`) no cuenta.
	if !ok || !isHierarchyType(el.typ) {
		return false, nil
	}
	qRelative := q.Kind != searchindex.KindAbsolute
	// La coincidencia exacta cuenta en las dos direcciones.
	if m.sameResource(ql, qRelative, el, "") {
		return true, nil
	}
	if ql.typ != "" && ql.typ != el.typ {
		return false, nil
	}
	set := m.hierarchySetOf(f, v.Reference, ql)
	versioned := ql.version != ""
	if set.err != nil {
		if set.has(el.typ, el.id, el.version, versioned) {
			return true, nil
		}
		return false, set.err
	}
	return set.has(el.typ, el.id, el.version, versioned), nil
}

// hierarchicalContained juzga una entrada `#id`: un recurso contenido, que se
// resuelve como en las cadenas (ADR-012) y cuyas aristas de jerarquía se siguen
// hacia arriba, por otros contenidos, por el contenedor o por recursos del
// servidor. Un contenido no tiene identidad en el servidor: con `:above` no es
// ancestro de nadie. seen corta los ciclos entre contenidos.
func (m *matcher) hierarchicalContained(f Filter, e searchindex.Reference, v Value, seen map[string]bool) (bool, error) {
	if f.Modifier != modBelow || seen[e.ID] {
		return false, nil
	}
	seen[e.ID] = true
	t, ok, err := m.followContained(e)
	if err != nil || !ok {
		return false, err
	}
	var incomplete error
	for _, h := range edgesOf(f.Hierarchy, t.typ) {
		if err := t.m.complete(h.Param); err != nil {
			incomplete = err
		}
		for _, pe := range t.m.res.Index.References[h.Param] {
			var hit bool
			var err error
			if pe.Kind == searchindex.KindContained && pe.ID != "" {
				hit, err = m.hierarchicalContained(f, pe, v, seen)
			} else if loc, ok := m.entryLocator(pe); ok && loc.typ == t.typ {
				// El padre es del mismo tipo que el hijo (como en el recorrido hacia arriba).
				hit, err = m.hierarchical(f, pe, v)
			}
			if err != nil {
				incomplete = err
			} else if hit {
				return true, nil
			}
		}
	}
	return false, incomplete
}

// hierarchySetOf calcula, una vez por valor, el conjunto de las entradas que
// casan: los descendientes del valor con :below, sus ancestros con :above.
func (m *matcher) hierarchySetOf(f Filter, v *searchindex.ReferenceValue, ql locator) *hierarchySet {
	k := hierarchyKey{f.Modifier, v}
	if s, ok := m.hcache[k]; ok {
		return s
	}
	if m.hcache == nil {
		m.hcache = map[hierarchyKey]*hierarchySet{}
	}
	var roots []string
	for _, h := range f.Hierarchy {
		if (ql.typ == "" || ql.typ == h.ResourceType) && !slices.Contains(roots, h.ResourceType) {
			roots = append(roots, h.ResourceType)
		}
	}
	var s *hierarchySet
	if m.cfg.resources == nil {
		s = &hierarchySet{err: fmt.Errorf("%w: %s on %s", ErrNoResources, f.Key, ql.id)}
	} else if f.Modifier == modBelow {
		s = m.descendants(f, roots, ql.id, ql.version)
	} else {
		s = m.ancestors(f, roots, ql)
	}
	m.hcache[k] = s
	return s
}

// hierarchyNode es un recurso del recorrido: tipo, id y versión (la clave de la
// detección de ciclos).
type hierarchyNode struct{ typ, id, ver string }

// edgesOf son las jerarquías de un tipo.
func edgesOf(hs []searchindex.Hierarchy, typ string) []searchindex.Hierarchy {
	var out []searchindex.Hierarchy
	for _, h := range hs {
		if h.ResourceType == typ {
			out = append(out, h)
		}
	}
	return out
}

// descendants recorre hacia abajo: por niveles, con una consulta inversa por
// parámetro y nivel (`Referencing` hacia los hijos). El conjunto incluye la
// raíz. Con una versión en la consulta (version) solo valen las aristas que no
// nombran versión o que nombran la del recurso al que apuntan (R5
// §3.2.1.7.8.1: «resolving the version named in the reference»). Si el tope se alcanza sin terminar, err es ErrIndeterminate y members
// trae lo que se alcanzó (un true seguro sigue valiendo).
func (m *matcher) descendants(f Filter, types []string, id, version string) *hierarchySet {
	iterations, maxNodes := m.cfg.limits()
	set := newHierarchySet()
	visited := map[hierarchyNode]bool{}
	var frontier []hierarchyNode
	for _, t := range types {
		set.add(t, id, version)
		n := hierarchyNode{t, id, version}
		visited[n] = true
		frontier = append(frontier, n)
	}
	var incomplete error
	for level := 0; len(frontier) > 0; level++ {
		if level > iterations || len(visited) > maxNodes {
			set.err = fmt.Errorf("%w: %s: the hierarchy of %s exceeds the limit (%d levels, %d resources)", ErrIndeterminate, f.Key, id, iterations, maxNodes)
			return set
		}
		var reqs []ReferencingRequest
		var targets []hierarchyNode // el recurso al que apunta cada solicitud
		for _, n := range frontier {
			for _, h := range edgesOf(f.Hierarchy, n.typ) {
				reqs = append(reqs, ReferencingRequest{ResourceType: n.typ, Param: h.Param, TargetType: n.typ, TargetID: n.id})
				targets = append(targets, n)
			}
		}
		rs, err := referencingMany(m.cfg.ctx, m.cfg.resources, reqs, m.base)
		if err != nil {
			set.err = err
			return set
		}
		var next []hierarchyNode
		for i, r := range rs {
			if r.Incomplete {
				incomplete = fmt.Errorf("%w: %s: the hierarchy parameter of other resources may be incomplete", ErrIndeterminate, f.Key)
			}
			for _, e := range r.edges() {
				if version != "" && e.Version != "" && targets[i].ver != "" && e.Version != targets[i].ver {
					continue // nombra otra versión del recurso al que apunta
				}
				n := hierarchyNode{e.From.Type, e.From.ID, e.From.Version}
				if visited[n] {
					continue // un ciclo o un recurso alcanzado por dos caminos
				}
				visited[n] = true
				set.add(n.typ, n.id, n.ver)
				next = append(next, n)
			}
		}
		slices.SortFunc(next, func(a, b hierarchyNode) int { return compareNodes(a, b) })
		frontier = next
	}
	set.err = incomplete
	return set
}

func compareNodes(a, b hierarchyNode) int {
	return compareIdentified(Identified{Type: a.typ, ID: a.id, Version: a.ver}, Identified{Type: b.typ, ID: b.id, Version: b.ver})
}

// hop es un paso del recorrido hacia arriba: lo que se pide y si sale de una
// arista (el padre que nombra una referencia) o es la raíz de la consulta.
type hop struct {
	GetRequest
	edge bool
}

// ancestors recorre hacia arriba: por niveles, con un Get por padre (en lote).
// El conjunto incluye la raíz. Un padre es la referencia local al mismo tipo en
// el parámetro de la jerarquía; una referencia que nombra una versión se pide
// con ella. Con una versión en la consulta, una arista que nombra una versión
// que el servidor no tiene no vale (R5 §3.2.1.7.8.1: «resolving the version
// named in the reference»): no se sigue la actual en su lugar.
func (m *matcher) ancestors(f Filter, types []string, ql locator) *hierarchySet {
	iterations, maxNodes := m.cfg.limits()
	set := newHierarchySet()
	visited := map[hierarchyNode]bool{}
	var frontier []hop
	for _, t := range types {
		set.add(t, ql.id, ql.version)
		frontier = append(frontier, hop{GetRequest: GetRequest{Type: t, ID: ql.id, Version: ql.version}})
	}
	var incomplete error
	for level := 0; len(frontier) > 0; level++ {
		if level > iterations || len(visited) > maxNodes {
			set.err = fmt.Errorf("%w: %s: the hierarchy of %s exceeds the limit (%d levels, %d resources)", ErrIndeterminate, f.Key, ql.id, iterations, maxNodes)
			return set
		}
		frontier = dedupe(frontier)
		reqs := make([]GetRequest, len(frontier))
		for i, h := range frontier {
			reqs[i] = h.GetRequest
		}
		found, err := getMany(m.cfg.ctx, m.cfg.resources, reqs)
		if err != nil {
			set.err = err
			return set
		}
		var next []hop
		for i, fd := range found {
			if !fd.Exists {
				if ql.version != "" && frontier[i].edge && frontier[i].Version != "" {
					continue // el padre que nombra la arista, con esa versión, no existe
				}
				set.add(frontier[i].Type, frontier[i].ID, frontier[i].Version)
				continue
			}
			if fd.Fallback {
				m.note(Note{Kind: NoteVersionFallback, Key: f.Key, Type: frontier[i].Type, ID: frontier[i].ID, Version: frontier[i].Version})
				if ql.version != "" && frontier[i].edge && frontier[i].Version != "" {
					continue // la versión que nombra la arista no existe
				}
			}
			r := fd.Resource
			// Con el respaldo (la versión actual por una que no existe) el nodo
			// conserva la versión que se nombró: no se fija la del respaldo.
			pinned := r.Version
			if fd.Fallback {
				pinned = frontier[i].Version
			}
			set.add(frontier[i].Type, frontier[i].ID, pinned)
			n := hierarchyNode{r.Type, r.ID, r.Version}
			if visited[n] {
				continue
			}
			visited[n] = true
			sub := &matcher{res: r.Result, base: m.base}
			for _, h := range edgesOf(f.Hierarchy, r.Type) {
				if sub.complete(h.Param) != nil {
					incomplete = fmt.Errorf("%w: %s: %s of %s/%s may be incomplete", ErrIndeterminate, f.Key, h.Param, r.Type, r.ID)
				}
				for _, e := range r.Result.Index.References[h.Param] {
					loc, ok := m.local(e)
					if !ok || loc.typ != r.Type {
						continue
					}
					next = append(next, hop{GetRequest: GetRequest{Type: loc.typ, ID: loc.id, Version: loc.version}, edge: true})
				}
			}
		}
		slices.SortFunc(next, func(a, b hop) int {
			return compareIdentified(Identified{Type: a.Type, ID: a.ID, Version: a.Version}, Identified{Type: b.Type, ID: b.ID, Version: b.Version})
		})
		frontier = next
	}
	set.err = incomplete
	return set
}
