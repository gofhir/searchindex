package query

// :above y :below sobre una referencia que apunta a una jerarquía estricta
// (plan 011b, D7; ADR-013): R4 §3.1.1.4.14, R5 §3.2.1.5.5.1.1 y §3.2.1.6.3. La
// relación sale de la extensión structuredefinition-hierarchy del elemento del
// tipo destino (searchindex.HierarchyProvider); ningún tipo ni elemento está
// escrito aquí.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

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

// hierarchySet es el conjunto de recursos (tipo/id) que alcanza una subida, o
// por qué no se pudo completar. pinned lleva la versión de cada nodo
// (tipo/id/versión; con la versión vacía, el nodo no tiene una conocida): una
// consulta versionada no casa con un nodo que es otra versión del mismo recurso.
type hierarchySet struct {
	members map[string]bool
	pinned  map[string]bool
	err     error
}

func newHierarchySet() *hierarchySet {
	return &hierarchySet{members: map[string]bool{}, pinned: map[string]bool{}}
}

// add suma un nodo del recorrido.
func (s *hierarchySet) add(typ, id, version, frag string) {
	k := nodeKey(typ, id, frag)
	s.members[k] = true
	s.pinned[k+"/"+version] = true
}

// nodeKey identifica un nodo: un recurso del servidor, o su contenido `frag`
// (`Tipo/id#frag`, R5 §2.1.3.0.12; typ e id son los del contenedor).
func nodeKey(typ, id, frag string) string {
	if frag == "" {
		return typ + "/" + id
	}
	return typ + "/" + id + "#" + frag
}

// has dice si el recurso (tipo, id y la versión que nombra) está en el conjunto.
// Con una consulta versionada, un nombre con versión solo casa con el nodo de
// esa versión (o con uno sin versión conocida); sin versión casa con el recurso,
// como siempre.
func (s *hierarchySet) has(typ, id, version, frag string, versioned bool) bool {
	k := nodeKey(typ, id, frag)
	if versioned && version != "" {
		return s.pinned[k+"/"+version] || s.pinned[k+"/"]
	}
	return s.members[k]
}

// hierarchical juzga una entrada contra un valor de :above o :below sobre una
// referencia con jerarquía (plan 012, D1+D2; ADR-014): siempre se sube con
// Resources.Get, nunca se baja con la consulta inversa. Con `:below` se sube
// desde la entrada y se busca el valor; con `:above` se sube desde el valor y se
// busca la entrada (R4 §3.1.1.4.14, R5 §3.2.1.6.3: la relación es transitiva).
// Un valor que no es de este servidor (una URL externa, un canonical) no tiene
// jerarquía que recorrer: casa por la regla de su forma.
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
	// Con fragmento, ql.typ es el del contenedor y el tipo que cuenta es el del
	// hijo (plan 012, D3): no es un canonical aunque el contenedor no sea de una
	// jerarquía.
	if !qLocal || q.Kind == searchindex.KindAbsolute && ql.frag == "" && !isHierarchyType(ql.typ) {
		return m.reference(f.Modifier, "", e, v), nil
	}
	versioned := ql.version != ""
	if e.Kind == searchindex.KindContained && e.ID != "" {
		// Un contenido no tiene identidad en el servidor: con `:above` no es
		// ancestro de nadie; con `:below` se sube desde él.
		if f.Modifier != modBelow {
			return false, nil
		}
		return m.hierarchicalContained(f, e, ql, versioned)
	}
	el, ok := m.entryLocator(e)
	if !ok {
		return false, nil
	}
	// El tipo que juzga la jerarquía: el de la entrada, o el del hijo si nombra un
	// contenido de otro recurso (Reference.type, la restricción del parámetro, o
	// leyendo el contenedor).
	etyp := el.typ
	if el.frag != "" {
		t, err := m.childType(f, e, el)
		if err != nil {
			return false, err
		}
		etyp = t
	}
	// Un valor de solo id (`subject:below=7`) se busca solo entre los tipos que
	// tienen la jerarquía: la igualdad con otro tipo (`Patient/7`) no cuenta.
	if !isHierarchyType(etyp) {
		return false, nil
	}
	qRelative := q.Kind != searchindex.KindAbsolute
	// La coincidencia exacta cuenta en las dos direcciones, sin leer nada más.
	if m.sameResource(ql, qRelative, el, "") {
		return true, nil
	}
	if ql.frag == "" && ql.typ != "" && ql.typ != etyp {
		return false, nil
	}
	// Un camino sigue un solo parámetro de jerarquía: con varios (CarePlan), cada
	// uno por separado (ADR-014). Un camino probado gana.
	var errs []error
	for _, h := range edgesOf(f.Hierarchy, etyp) {
		var set *hierarchySet
		var typ, id, version, frag string
		if f.Modifier == modBelow {
			set = m.climb(f, h, hop{typ: el.typ, id: el.id, version: el.version, frag: el.frag}, versioned)
			typ, id, version, frag = etyp, ql.id, ql.version, ql.frag
			if ql.frag != "" {
				typ = ql.typ
			}
		} else {
			start := hop{typ: el.typ, id: ql.id, version: ql.version, root: true}
			if ql.frag != "" {
				start = hop{typ: ql.typ, id: ql.id, version: ql.version, frag: ql.frag, root: true}
			}
			set = m.climb(f, h, start, versioned)
			typ, id, version, frag = el.typ, el.id, el.version, el.frag
		}
		if set.has(typ, id, version, frag, versioned) {
			return true, nil
		}
		if set.err != nil {
			errs = append(errs, set.err)
		}
	}
	return false, errors.Join(errs...)
}

// hierarchicalContained juzga una entrada `#id` con `:below`: se resuelve como
// en las cadenas (ADR-012) y se sube desde el contenido, por otros contenidos del
// mismo contenedor y por recursos del servidor.
func (m *matcher) hierarchicalContained(f Filter, e searchindex.Reference, ql locator, versioned bool) (bool, error) {
	c := m.container
	if !c.res.ContainedIndexed {
		return false, fmt.Errorf("%w: the Result was indexed without its contained resources, #%s cannot be followed", ErrIndeterminate, e.ID)
	}
	ce, ok := c.res.Contained[e.ID]
	if !ok {
		return false, nil // una referencia colgante
	}
	sc := &hierarchyScope{res: &c.res, key: "@", typ: c.typ}
	if c.self != nil && !c.self.contained && c.self.id != "" {
		sc.id, sc.known = c.self.id, true
	}
	var errs []error
	for _, h := range edgesOf(f.Hierarchy, ce.Type) {
		if ql.frag == "" && ql.typ != "" && ql.typ != h.ResourceType {
			continue
		}
		set := m.climb(f, h, hop{typ: ce.Type, scope: sc, cid: e.ID}, versioned)
		lt := h.ResourceType
		if ql.frag != "" {
			lt = ql.typ
		}
		if set.has(lt, ql.id, ql.version, ql.frag, versioned) {
			return true, nil
		}
		if set.err != nil {
			errs = append(errs, set.err)
		}
	}
	return false, errors.Join(errs...)
}

// childType es el tipo del hijo que nombra una entrada `Tipo/id#hijo`: lo decide
// Reference.type; si no, la restricción del parámetro cuando es un solo destino;
// si no, se lee el contenedor (plan 012, D3).
func (m *matcher) childType(f Filter, e searchindex.Reference, el locator) (string, error) {
	if e.TargetType != "" {
		return e.TargetType, nil
	}
	if ts := f.Param.Targets; len(ts) == 1 {
		return ts[0], nil
	}
	if m.cfg.resources == nil {
		return "", fmt.Errorf("%w: %s on %s/%s#%s", ErrNoResources, f.Key, el.typ, el.id, el.frag)
	}
	got, err := m.getMemo([]GetRequest{{Type: el.typ, ID: el.id, Version: el.version}})
	if err != nil {
		return "", err
	}
	if !got[0].Exists {
		return "", fmt.Errorf("%w: %s: %s/%s does not exist, so the type of #%s is unknown", ErrIndeterminate, f.Key, el.typ, el.id, el.frag)
	}
	r := got[0].Resource.Result
	if !r.ContainedIndexed {
		return "", fmt.Errorf("%w: %s: the Result of %s/%s was indexed without its contained resources", ErrIndeterminate, f.Key, el.typ, el.id)
	}
	// Un hijo que no está es una referencia colgante: sin tipo, no es de la jerarquía.
	return r.Contained[el.frag].Type, nil
}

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

// hierarchyScope es el contenedor en el que se resuelve un `#id`: el Result del
// recurso que contiene, y su identidad si se conoce (para una arista `#` desde
// un contenido hacia su contenedor).
type hierarchyScope struct {
	res     *searchindex.Result
	key     string // identifica al contenedor en la detección de ciclos
	typ, id string
	ver     string
	known   bool // typ, id y ver son los de un recurso del servidor
}

// hop es un paso de la subida: un recurso del servidor (typ, id, version: lo que
// se pide con Get) o un contenido (scope y cid). root marca la raíz de la
// consulta (`:above`); los demás pasos salen de datos (la entrada y las
// aristas de los recursos).
type hop struct {
	typ, id, version string
	frag             string // el contenido de typ/id que nombra una referencia `Tipo/id#frag`
	scope            *hierarchyScope
	cid              string
	root             bool
}

func (h hop) key() string {
	if h.scope != nil {
		return "1|" + h.scope.key + "|" + h.cid
	}
	return "0|" + h.typ + "|" + h.id + "|" + h.version + "|" + h.frag
}

// hierarchyMemo guarda, dentro de un Match, lo ya leído: cada recurso por (tipo,
// id, versión pedida) y cada subida por su punto de partida (plan 012: dos
// entradas con ancestros comunes leen cada ancestro una vez).
type hierarchyMemo struct {
	gets  map[GetRequest]Found
	climb map[climbKey]*hierarchySet
}

type climbKey struct {
	typ, param, id, version, frag string
	root, versioned               bool
}

func (m *matcher) memo() *hierarchyMemo {
	if m.hmemo == nil {
		m.hmemo = &hierarchyMemo{gets: map[GetRequest]Found{}, climb: map[climbKey]*hierarchySet{}}
	}
	return m.hmemo
}

// getMemo es getMany con memoria.
func (m *matcher) getMemo(reqs []GetRequest) ([]Found, error) {
	memo := m.memo()
	out := make([]Found, len(reqs))
	var missing []GetRequest
	var at []int
	for i, r := range reqs {
		if f, ok := memo.gets[r]; ok {
			out[i] = f
			continue
		}
		missing = append(missing, r)
		at = append(at, i)
	}
	got, err := getMany(m.cfg.ctx, m.cfg.resources, missing)
	if err != nil {
		return nil, err
	}
	for j, f := range got {
		memo.gets[missing[j]] = f
		out[at[j]] = f
	}
	return out, nil
}

// climb sube por el parámetro h de la jerarquía desde start y devuelve los
// recursos del servidor que alcanza (el punto de partida incluido), o por qué no
// pudo completarse. Los pasos son por niveles (un lote de Get por nivel) con
// los topes de Include (16 niveles y 1000 nodos) y detección de ciclos por tipo,
// id y versión; los contenidos cuentan como un salto y como nodo, y nunca son
// miembros (no tienen identidad en el servidor).
//
// Qué se hace con lo que no se puede leer (ADR-014):
//   - una arista sin versión se resuelve contra la versión actual del padre;
//   - una arista que nombra una versión se lee con ella; si el servidor no la
//     tiene y la consulta es versionada, no se sigue (R5 §3.2.1.7.8.1); sin
//     versión en la consulta, se sigue la actual con NoteVersionFallback;
//   - un padre que no existe se nombra (es miembro) pero no se pueden leer sus
//     padres: sin un camino probado, indeterminado;
//   - la raíz de la consulta con una versión que no existe no se lee en su
//     lugar la actual: indeterminado (no se leen los padres de otra versión);
//   - una advertencia incomplete en el parámetro de un nodo del camino:
//     indeterminado si ningún camino se probó;
//   - un tope alcanzado: indeterminado, y lo alcanzado antes sigue valiendo.
func (m *matcher) climb(f Filter, h searchindex.Hierarchy, start hop, versioned bool) *hierarchySet {
	key := climbKey{h.ResourceType, h.Param, start.id, start.version, start.frag, start.root, versioned}
	if start.scope == nil {
		if s, ok := m.memo().climb[key]; ok {
			return s
		}
	}
	s := m.climbNew(f, h, start, versioned)
	if start.scope == nil {
		m.memo().climb[key] = s
	}
	return s
}

func (m *matcher) climbNew(f Filter, h searchindex.Hierarchy, start hop, versioned bool) *hierarchySet {
	iterations, maxNodes := m.cfg.limits()
	set := newHierarchySet()
	visited := map[string]bool{}
	var incomplete error
	incompletef := func(format string, args ...any) {
		incomplete = fmt.Errorf("%w: %s: "+format, append([]any{ErrIndeterminate, f.Key}, args...)...)
	}
	frontier := []hop{start}
	for level := 0; len(frontier) > 0; level++ {
		if level > iterations || len(visited) > maxNodes {
			set.err = fmt.Errorf("%w: %s: the hierarchy exceeds the limit (%d levels, %d resources)", ErrIndeterminate, f.Key, iterations, maxNodes)
			return set
		}
		if len(frontier) > 1 {
			frontier = dedupeHops(frontier)
		}
		var reqs []GetRequest
		for _, hp := range frontier {
			if hp.scope == nil {
				reqs = append(reqs, GetRequest{Type: hp.typ, ID: hp.id, Version: hp.version})
			}
		}
		if len(reqs) > 0 && m.cfg.resources == nil {
			set.err = fmt.Errorf("%w: %s on %s/%s", ErrNoResources, f.Key, reqs[0].Type, reqs[0].ID)
			return set
		}
		found, err := m.getMemo(reqs)
		if err != nil {
			set.err = err
			return set
		}
		var next []hop
		// expand sigue las aristas del parámetro de un nodo ya leído.
		expand := func(res searchindex.Result, sc *hierarchyScope, inContained bool) {
			sub := &matcher{res: res, base: m.base}
			if err := sub.complete(h.Param); err != nil {
				incompletef("%s may be incomplete", h.Param)
			}
			for _, e := range res.Index.References[h.Param] {
				switch {
				case e.Kind == searchindex.KindContained && e.ID != "":
					next = append(next, hop{typ: h.ResourceType, scope: sc, cid: e.ID})
				case e.Kind == searchindex.KindContained:
					// `#` es el contenedor: para un recurso del servidor es él mismo (un
					// ciclo); para un contenido es su contenedor.
					if !inContained {
						continue
					}
					if !sc.known || sc.typ != h.ResourceType {
						if !sc.known {
							incompletef("the container of a contained resource has no identity")
						}
						continue
					}
					next = append(next, hop{typ: sc.typ, id: sc.id, version: sc.ver})
				default:
					loc, ok := m.local(e)
					if !ok {
						continue
					}
					// R5 §2.1.3.0.12: un contenido que referencia a su contenedor o a un
					// hermano debe escribir `#`/`#id`; la forma calificada es inválida y
					// no se resuelve.
					if inContained && m.rules.qualifiedContained && sc.known && loc.typ == sc.typ && loc.id == sc.id {
						continue
					}
					if loc.frag != "" {
						// El hijo contenido de otro recurso: el tipo del contenedor no
						// cuenta. Reference.type lo decide si está; si no, al leerlo.
						if e.TargetType != "" && e.TargetType != h.ResourceType {
							continue
						}
						next = append(next, hop{typ: loc.typ, id: loc.id, version: loc.version, frag: loc.frag})
						continue
					}
					if loc.typ != h.ResourceType {
						continue
					}
					next = append(next, hop{typ: loc.typ, id: loc.id, version: loc.version})
				}
			}
		}
		fi := 0
		for _, hp := range frontier {
			if hp.scope != nil {
				sc := hp.scope
				if !sc.res.ContainedIndexed {
					incompletef("the Result was indexed without its contained resources, #%s cannot be followed", hp.cid)
					continue
				}
				ce, ok := sc.res.Contained[hp.cid]
				if !ok || ce.Type != h.ResourceType {
					continue // colgante, o de otro tipo: no es de la jerarquía
				}
				n := sc.key + "#" + hp.cid
				if visited[n] {
					continue
				}
				visited[n] = true
				expand(searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, sc, true)
				continue
			}
			fd := found[fi]
			fi++
			if !fd.Exists {
				if !hp.root && versioned && hp.version != "" {
					continue // la versión que nombra no se resuelve (R5 §3.2.1.7.8.1)
				}
				set.add(hp.typ, hp.id, hp.version, hp.frag)
				if !hp.root {
					incompletef("%s/%s does not exist, so what is above it is unknown", hp.typ, hp.id)
				}
				continue
			}
			if fd.Fallback {
				m.note(Note{Kind: NoteVersionFallback, Key: f.Key, Type: hp.typ, ID: hp.id, Version: hp.version})
				if hp.root {
					set.add(hp.typ, hp.id, hp.version, hp.frag)
					incompletef("version %s of %s/%s does not exist, so what is above it is unknown", hp.version, hp.typ, hp.id)
					continue
				}
				if versioned && hp.version != "" {
					continue
				}
			}
			r := fd.Resource
			// Con el respaldo (la versión actual por una que no existe) el nodo
			// conserva la versión que se nombró: no se fija la del respaldo.
			pinned := r.Version
			if fd.Fallback {
				pinned = hp.version
			}
			n := "0|" + r.Type + "|" + r.ID + "|" + r.Version
			res := r.Result
			sc := &hierarchyScope{res: &res, key: n, typ: r.Type, id: r.ID, ver: r.Version, known: true}
			if hp.frag != "" {
				// `Tipo/id#frag`: el nodo es el contenido, que es de la jerarquía si su
				// tipo lo es (el del contenedor no cuenta).
				if !res.ContainedIndexed {
					incompletef("the Result of %s/%s was indexed without its contained resources, #%s cannot be followed", r.Type, r.ID, hp.frag)
					continue
				}
				ce, ok := res.Contained[hp.frag]
				if !ok || ce.Type != h.ResourceType {
					continue // colgante, o de otro tipo
				}
				set.add(hp.typ, hp.id, pinned, hp.frag)
				cn := n + "#" + hp.frag
				if visited[cn] {
					continue
				}
				visited[cn] = true
				expand(searchindex.Result{Index: ce.Index, Warnings: ce.Warnings}, sc, true)
				continue
			}
			set.add(hp.typ, hp.id, pinned, "")
			if visited[n] {
				continue
			}
			visited[n] = true
			expand(res, sc, false)
		}
		if len(next) > 1 {
			sortHops(next)
		}
		frontier = next
	}
	set.err = incomplete
	return set
}

// sortHops ordena los pasos de un nivel por su clave (el orden de las notas y
// de las lecturas no depende del orden de las referencias).
func sortHops(hs []hop) {
	type keyed struct {
		k string
		h hop
	}
	ks := make([]keyed, len(hs))
	for i, h := range hs {
		ks[i] = keyed{h.key(), h}
	}
	slices.SortFunc(ks, func(a, b keyed) int { return strings.Compare(a.k, b.k) })
	for i := range ks {
		hs[i] = ks[i].h
	}
}

// dedupeHops quita los pasos repetidos de un nivel, conservando la raíz si un
// mismo paso aparece como raíz y como dato.
func dedupeHops(hs []hop) []hop {
	seen := map[string]bool{}
	out := hs[:0:0]
	for _, h := range hs {
		k := h.key()
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, h)
	}
	return out
}
