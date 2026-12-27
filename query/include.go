package query

// _include y _revinclude (plan 011b, D1 y D2; ADR-013): Parse lee las
// directivas y Include las evalúa sobre una página de coincidencias. R4 y R4B
// §3.1.1.5.4, R5 §3.2.1.7.8.1. Excepción a la regla 5 con la ADR-013: las
// palabras `_include`, `_revinclude`, `iterate` y `*`.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gofhir/searchindex"
)

// Las palabras de las directivas de inclusión.
const (
	paramInclude    = "_include"
	paramRevInclude = "_revinclude"
	// modIterate es el único modificador de _include y _revinclude (R4
	// §3.1.1.5.4: «if (and only if) the modifier :iterate is included»);
	// `:recurse` no está en la especificación.
	modIterate = "iterate"
	// includeWildcard es el `*` del nombre del parámetro (R4 §3.1.1.5.4) y del
	// valor completo (R5 §3.2.1.7.8.1).
	includeWildcard = "*"
)

// IncludeSpec es un `_include` o `_revinclude` (el tipo se llama así porque
// Include es la función que lo evalúa).
type IncludeSpec struct {
	// Pos es la posición del parámetro en la entrada y Key su clave
	// (`_include:iterate`).
	Pos int
	Key string
	// Rev es `_revinclude`; Iterate, el modificador `:iterate`.
	Rev, Iterate bool
	// Source es el tipo origen de la unión; vacío con el `*` solo de R5 (todos
	// los tipos). Code es el parámetro, o `*`. Target es el tipo destino que
	// filtra, vacío si no se dio.
	Source, Code, Target string
	// Params son los parámetros de referencia que se siguen, por tipo origen
	// (con `*`, todos los de referencia del tipo; sin iterate, solo los que
	// pueden alcanzar al tipo buscado).
	Params map[string][]searchindex.SearchParameter
	// CanonicalTypes son los tipos de recurso canónicos de la versión
	// (searchindex.CanonicalResourceTypes), ordenados; vacío si las
	// definiciones no lo dicen, y entonces un canonical no se sigue (Note).
	CanonicalTypes []string
}

// include lee un valor de `_include` o `_revinclude` (D1).
func (p *parser) include(q *Query, pos int, prm Param) error {
	code, mod, hasMod := cutKey(prm.Key)
	spec := IncludeSpec{Pos: pos, Key: prm.Key, Rev: code == paramRevInclude}
	if hasMod {
		if mod != modIterate {
			return fmt.Errorf("%w: :%s on %s (only :%s)", ErrInvalidModifier, mod, code, modIterate)
		}
		spec.Iterate = true
	}
	parts := strings.Split(prm.Value, ":")
	for _, part := range parts {
		if part == "" {
			return fmt.Errorf("%w: %s=%q has an empty part (Source:parameter[:Target])", ErrInvalidValue, code, prm.Value)
		}
	}
	switch len(parts) {
	case 1:
		if parts[0] != includeWildcard || !matchRulesByFamily[p.fam].includeWildcard {
			return fmt.Errorf("%w: %s=%q (Source:parameter[:Target])", ErrInvalidValue, code, prm.Value)
		}
		spec.Code = includeWildcard
	case 2, 3:
		spec.Source, spec.Code = parts[0], parts[1]
		if len(parts) == 3 {
			spec.Target = parts[2]
		}
	default:
		return fmt.Errorf("%w: %s=%q (Source:parameter[:Target])", ErrInvalidValue, code, prm.Value)
	}
	if err := p.includeParams(&spec, q.ResourceType); err != nil {
		return err
	}
	if types, ok := searchindex.CanonicalResourceTypes(p.defs); ok {
		spec.CanonicalTypes = slices.Sorted(slices.Values(types))
	}
	q.Includes = append(q.Includes, spec)
	return nil
}

// referenceParams son los parámetros de referencia de un tipo que se pueden
// seguir: con expresión y que el extractor indexa.
func (p *parser) referenceParams(rt string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range p.params(rt) {
		if sp.Type == tReference && p.supported(sp) == nil {
			out = append(out, ownedSP(sp))
		}
	}
	return out
}

// includeParams llena spec.Params y valida la directiva contra el tipo buscado.
func (p *parser) includeParams(spec *IncludeSpec, searched string) error {
	key := spec.Key
	sources := []string{spec.Source}
	if spec.Source == "" {
		// El `*` solo de R5: todos los tipos con parámetros de referencia; sin
		// iterate, solo los que la regla de abajo deja alcanzar. Un `_include`
		// sin iterate parte del tipo buscado y no los necesita.
		sources = nil
		if spec.Rev || spec.Iterate {
			var err error
			if sources, err = p.referencingTypes(); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrUnsupportedParameter, key, err)
			}
		}
	} else if len(p.params(spec.Source)) == 0 {
		return fmt.Errorf("%w: %s: %q has no search parameters in this FHIR version", ErrInvalidValue, key, spec.Source)
	}
	if !spec.Iterate {
		// Sin :iterate la unión parte de las coincidencias: el origen de un
		// _include y el destino de un _revinclude son el tipo buscado; si no,
		// nunca incluiría nada, y eso es un error, no un silencio (D1).
		if !spec.Rev && spec.Source != "" && spec.Source != searched {
			return fmt.Errorf("%w: %s: the source %s is not the searched type %s (use :%s)", ErrInvalidValue, key, spec.Source, searched, modIterate)
		}
		if !spec.Rev {
			sources = []string{searched}
		}
		if spec.Rev && spec.Target != "" && spec.Target != searched && !p.canonicalType(searched) {
			return fmt.Errorf("%w: %s: the target %s is not the searched type %s (use :%s)", ErrInvalidValue, key, spec.Target, searched, modIterate)
		}
	}
	spec.Params = map[string][]searchindex.SearchParameter{}
	var found bool
	for _, src := range sources {
		var ps []searchindex.SearchParameter
		if spec.Code == includeWildcard {
			ps = p.referenceParams(src)
		} else {
			sp, ok := p.find2(src, spec.Code)
			switch {
			case !ok:
				return fmt.Errorf("%w: %s: %s has no search parameter %q", ErrInvalidValue, key, src, spec.Code)
			case sp.Type != tReference:
				return fmt.Errorf("%w: %s: %s.%s is a %s parameter, it must be a reference", ErrInvalidValue, key, src, spec.Code, sp.Type)
			}
			if err := p.supported(sp); err != nil {
				return err
			}
			ps = []searchindex.SearchParameter{sp}
		}
		var keep []searchindex.SearchParameter
		for _, sp := range ps {
			// D4: un canonical con fragmento nombra un hijo contenido en la página,
			// y el parámetro y `:Target` miran a ese hijo, no a la página.
			frag := spec.Rev && !spec.Iterate && p.fragmentChild(sp, searched, spec.Target)
			if spec.Rev && !spec.Iterate && spec.Target != "" && spec.Target != searched && !frag {
				if spec.Code != includeWildcard {
					return fmt.Errorf("%w: %s: the target %s is not the searched type %s (use :%s)", ErrInvalidValue, key, spec.Target, searched, modIterate)
				}
				continue
			}
			if spec.Target != "" && len(sp.Targets) > 0 && !slices.Contains(sp.Targets, spec.Target) {
				if spec.Code != includeWildcard {
					return fmt.Errorf("%w: %s: %s is not a target type of %s.%s", ErrInvalidValue, key, spec.Target, src, sp.Code)
				}
				continue
			}
			if spec.Rev && !spec.Iterate && len(sp.Targets) > 0 && !slices.Contains(sp.Targets, searched) && !frag {
				if spec.Code != includeWildcard && spec.Source != "" {
					return fmt.Errorf("%w: %s: %s.%s does not reference the searched type %s (use :%s)", ErrInvalidValue, key, src, sp.Code, searched, modIterate)
				}
				continue
			}
			keep = append(keep, sp)
		}
		if len(keep) > 0 {
			spec.Params[src] = keep
			found = true
		}
	}
	if !found {
		return fmt.Errorf("%w: %s: no reference parameter to follow", ErrInvalidValue, key)
	}
	return nil
}

// canonicalType dice si rt es un tipo canónico de la versión.
func (p *parser) canonicalType(rt string) bool {
	types, ok := searchindex.CanonicalResourceTypes(p.defs)
	return ok && slices.Contains(types, rt)
}

// fragmentChild dice si el parámetro sp puede nombrar, con un canonical con
// fragmento (`url|v#frag`, R4 §2.3.0.6, R5 §2.1.3.0.8), un hijo contenido en una
// página de tipo canónico: el hijo es de un tipo canónico que sp declara (todos
// si no declara ninguno) y que `:Target` deja.
func (p *parser) fragmentChild(sp searchindex.SearchParameter, searched, target string) bool {
	if !p.canonicalType(searched) {
		return false
	}
	if target != "" {
		return p.canonicalType(target) && (len(sp.Targets) == 0 || slices.Contains(sp.Targets, target))
	}
	if len(sp.Targets) == 0 {
		return true
	}
	return slices.ContainsFunc(sp.Targets, p.canonicalType)
}

// canonicalTargets son los tipos que pueden ser el destino de una referencia
// canonical por el parámetro sp: los canónicos de la versión que sp declara
// como `target` (todos si no declara ninguno) y que `:Target` deja.
func (s IncludeSpec) canonicalTargets(sp searchindex.SearchParameter) []string {
	var out []string
	for _, t := range s.CanonicalTypes {
		if len(sp.Targets) > 0 && !slices.Contains(sp.Targets, t) || s.Target != "" && t != s.Target {
			continue
		}
		out = append(out, t)
	}
	return out
}

// childTargets son los tipos que puede tener el hijo contenido de un canonical
// con fragmento: los `target` del parámetro que `:Target` deja; vacío si no hay
// restricción.
// ok es falso si `:Target` no es un destino del parámetro: ningún hijo vale.
func (s IncludeSpec) childTargets(sp searchindex.SearchParameter) (types []string, ok bool) {
	switch {
	case len(sp.Targets) == 0 && s.Target == "":
		return nil, true
	case len(sp.Targets) == 0:
		return []string{s.Target}, true
	case s.Target == "":
		return sp.Targets, true
	}
	return []string{s.Target}, slices.Contains(sp.Targets, s.Target)
}

// find2 busca el código en los parámetros de un tipo.
func (p *parser) find2(rt, code string) (searchindex.SearchParameter, bool) {
	for _, sp := range p.params(rt) {
		if sp.Code == code {
			return ownedSP(sp), true
		}
	}
	return searchindex.SearchParameter{}, false
}

// referencingTypes son los tipos de recurso concretos que tienen algún
// parámetro de referencia, ordenados. Se enumeran los tipos concretos y se les
// pregunta por sus parámetros efectivos (heredados de Resource y
// DomainResource incluidos): los `base` que un parámetro declara no bastan, un
// tipo como Binary hereda `_profile` sin declarar ninguno.
func (p *parser) referencingTypes() ([]string, error) {
	prov, ok := p.defs.(searchindex.ResourceTypesProvider)
	if !ok {
		return nil, errors.New("the definitions do not list the resource types")
	}
	var out []string
	for _, t := range prov.ResourceTypes() {
		if len(p.referenceParams(t)) > 0 {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out, nil
}

// --- Include ---------------------------------------------------------------

// Los topes por defecto de Include y de los recorridos de jerarquía (ADR-013):
// niveles de iteración después del de las coincidencias y recursos incluidos
// (o visitados). La especificación deja la profundidad al servidor («It is at
// the server's discretion how deep to iteratively evaluate the inclusions»).
const (
	defaultIncludeIterations = 16
	defaultIncludeResources  = 1000
)

// WithIncludeLimit fija los topes de Include y de los recorridos de jerarquía
// de Match: iteraciones es cuántos niveles se recorren después del de las
// coincidencias y recursos cuántos se incluyen o se visitan. Un valor negativo
// es cero.
func WithIncludeLimit(iterations, resources int) MatchOption {
	return func(c *matchConfig) {
		c.incIter, c.incRes, c.hasIncLimit = max(iterations, 0), max(resources, 0), true
	}
}

func (c *matchConfig) limits() (iterations, resources int) {
	if c.hasIncLimit {
		return c.incIter, c.incRes
	}
	return defaultIncludeIterations, defaultIncludeResources
}

// incKey identifica un recurso incluido: tipo, id y versión.
// Un contenido de la página (D8) tiene el id vacío (no tiene identidad en el
// servidor): su clave no choca con la de un recurso incluido, que siempre lo
// tiene, así que un `#p` y un `Patient/p` son claves distintas.
type incKey struct{ typ, id, ver string }

func keyOf(r Identified) incKey { return incKey{r.Type, r.ID, r.Version} }

func compareIdentified(a, b Identified) int {
	return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.ID, b.ID), cmp.Compare(a.Version, b.Version))
}

// Include devuelve los recursos que las directivas `_include` y `_revinclude`
// de q agregan a la página de coincidencias (plan 011b, D2): sin repetir ni
// las coincidencias ni entre sí, por niveles (el 1 es lo que sale de las
// coincidencias y cada `:iterate` repite sobre el nivel anterior), y dentro de
// cada nivel ordenados por tipo, id y versión. page ya está filtrada, ordenada
// y paginada (R5 §3.2.1.7: se incluye por página). Necesita WithResources;
// WithNotes recibe NoteVersionFallback, NoteCanonicalNotResolved y
// NoteIncludeTruncated; WithIncludeLimit fija los topes.
//
// Se omiten sin error las referencias que no existen, las externas y las
// contenidas (R4 §3.1.1.5.4: «the resource is omitted, and no error is
// returned»); un error de Resources sí se devuelve. Todo ocurre contra el
// mismo snapshot que la página: es contrato de quien implementa Resources.
func Include(ctx context.Context, q Query, page []Identified, opts ...MatchOption) ([]Identified, error) {
	if len(q.Errors) > 0 {
		return nil, fmt.Errorf("%w: %d parameters failed to parse", ErrInvalidQuery, len(q.Errors))
	}
	fam, err := familyOf(q.FHIRVersion)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidQuery, err)
	}
	if len(q.Includes) == 0 || len(page) == 0 {
		return nil, nil
	}
	m := &matcher{base: q.Base, rules: matchRulesByFamily[fam]}
	for _, o := range opts {
		o(&m.cfg)
	}
	m.cfg.ctx = ctx
	if m.cfg.resources == nil {
		return nil, ErrNoResources
	}
	iterations, maxResources := m.cfg.limits()
	seen := map[incKey]bool{}
	noVersion := map[[2]string]bool{}
	for _, r := range page {
		seen[keyOf(r)] = true
		if r.Version == "" {
			noVersion[[2]string{r.Type, r.ID}] = true
		}
	}
	isSeen := func(r Identified) bool { return seen[keyOf(r)] || noVersion[[2]string{r.Type, r.ID}] }
	var out []Identified
	frontier := slices.Clone(page)
	for level := 0; len(frontier) > 0; level++ {
		var specs []IncludeSpec
		for _, s := range q.Includes {
			if level == 0 || s.Iterate {
				specs = append(specs, s)
			}
		}
		if len(specs) == 0 {
			break
		}
		cands, err := m.includeLevel(specs, frontier)
		if err != nil {
			return nil, err
		}
		next := cands[:0]
		for _, c := range cands {
			if !isSeen(c) {
				next = append(next, c)
			}
		}
		if len(next) == 0 {
			break
		}
		if level > iterations {
			// El nivel que sigue al último permitido todavía trae recursos:
			// no se incluyen y se avisa.
			m.note(Note{Kind: NoteIncludeTruncated, Key: paramInclude, Level: level + 1})
			break
		}
		truncated := false
		if room := maxResources - len(out); len(next) > room {
			// El tope se aplica al terminar el nivel, después de deduplicar y
			// ordenar: lo que entra es lo primero por (tipo, id, versión).
			next = next[:room]
			truncated = true
			m.note(Note{Kind: NoteIncludeTruncated, Key: paramInclude, Level: level + 1})
		}
		for _, c := range next {
			seen[keyOf(c)] = true
		}
		out = append(out, next...)
		if truncated {
			break
		}
		frontier = next
	}
	return out, nil
}

// batchGroup junta las solicitudes de un (directiva, tipo, parámetro) en una
// sola llamada por nivel.
type batchGroup struct {
	gets []GetRequest
	// frags son los contenidos de otros recursos que nombran las referencias
	// `Tipo/id#hijo` (R5 §2.1.3.0.12).
	frags []fragGet
	refs  []refReq
	// canon y rcanon son las solicitudes de canonical, directas e inversas.
	canon  []canonReq
	rcanon []rcanonReq
	key    string
}

// fragGet es la lectura del contenedor de una referencia `Tipo/id#hijo`: solo se
// incluye si contiene frag de un tipo de child (los destinos del parámetro y de
// `:Target`; vacío: cualquiera).
type fragGet struct {
	req   GetRequest
	frag  string
	child []string
}

// rcanonReq es una solicitud inversa de canonical con el recurso de la página
// al que apunta: un referente con fragmento (`url|v#frag`) solo lo es si ese
// recurso contiene frag de un tipo de child (los destinos del parámetro y de
// `:Target`; vacío: cualquiera).
//
// fragOnly: el tipo de la página no es destino del parámetro (o de `:Target`):
// solo cuentan las referencias con fragmento, cuyo hijo sí lo es.
type rcanonReq struct {
	req      CanonicalReferrersRequest
	target   Identified
	child    []string
	fragOnly bool
}

// canonReq es una solicitud de canonical de `_include`. Con un fragmento
// (`url|v#frag`) el destino es el contenido frag del recurso `url|v`: el
// contenedor puede ser de cualquier tipo canónico (Types son todos) y solo vale
// si de verdad contiene un recurso con ese id cuyo tipo es uno de child
// (los destinos del parámetro y de `:Target`; vacío: cualquiera).
type canonReq struct {
	CanonicalRequest
	frag  string
	child []string
}

// refReq es una consulta inversa con la versión del recurso al que apunta: quien
// nombra otra versión se descarta (R5 §3.2.1.7.8.1).
type refReq struct {
	req ReferencingRequest
	ver string
}

// includeLevel calcula los candidatos de un nivel: las uniones de cada
// directiva sobre cada recurso de la frontera, deduplicados y ordenados.
func (m *matcher) includeLevel(specs []IncludeSpec, frontier []Identified) ([]Identified, error) {
	cands := map[incKey]Identified{}
	canonical, hasCanonical := m.cfg.resources.(Canonicals)
	partial := m.rules.partialCanonicalVersion
	notified := map[string]bool{}
	notifyCanonical := func(key, url, version string) {
		if k := key + "\x00" + url + "\x00" + version; !notified[k] {
			notified[k] = true
			m.note(Note{Kind: NoteCanonicalNotResolved, Key: key, URL: url, Version: version})
		}
	}
	for _, s := range specs {
		groups := map[string]*batchGroup{}
		var order []string
		group := func(typ, code string) *batchGroup {
			k := typ + "\x00" + code
			g := groups[k]
			if g == nil {
				g = &batchGroup{key: s.Key}
				groups[k] = g
				order = append(order, k)
			}
			return g
		}
		for _, r := range frontier {
			if s.Rev && r.Contained != nil {
				// Un contenido no tiene identidad en el servidor: ningún otro
				// recurso lo referencia (solo su contenedor, por `#id`).
				continue
			}
			if !s.Rev {
				for _, sp := range s.Params[r.Type] {
					g := group(r.Type, sp.Code)
					for _, e := range r.Result.Index.References[sp.Code] {
						switch e.Kind {
						case searchindex.KindContained:
							// `#id` es un hermano, parte del contenedor, que ya está en el
							// resultado. `#` es el contenedor: R5 references §2.1.3.0.12
							// («For a resource that references the container, the
							// reference is "#"»); desde un contenido de la página es un
							// recurso del servidor, que se incluye.
							if c := r.Contained; e.ID == "" && c != nil && (s.Target == "" || c.ContainerType == s.Target) {
								g.gets = append(g.gets, GetRequest{Type: c.ContainerType, ID: c.ContainerID, Version: c.ContainerVersion})
							}
							continue
						case searchindex.KindCanonical:
							url, version, frag := e.CanonicalParts()
							if url == "" {
								continue // un fragmento solo: un contenido
							}
							if !hasCanonical || len(s.CanonicalTypes) == 0 {
								notifyCanonical(s.Key, url, version)
								continue
							}
							if frag != "" {
								// R4 §2.3.0.6, R5 §2.1.3.0.8: el destino es el hijo
								// contenido, de un tipo que el parámetro declara; el
								// contenedor es de cualquier tipo canónico.
								if child, ok := s.childTargets(sp); ok {
									g.canon = append(g.canon, canonReq{
										CanonicalRequest: CanonicalRequest{URL: url, Version: version, Partial: partial, Types: s.CanonicalTypes},
										frag:             frag, child: child})
								}
								continue
							}
							// El destino es un tipo que el parámetro declara y que es
							// canónico en esta versión; sin ninguno, no hay nada que
							// buscar (R4 §3.1.1.4.13: los `target` del parámetro).
							if types := s.canonicalTargets(sp); len(types) > 0 {
								g.canon = append(g.canon, canonReq{CanonicalRequest: CanonicalRequest{URL: url, Version: version, Partial: partial, Types: types}})
							}
							continue
						}
						loc, ok := m.local(e)
						if !ok {
							continue
						}
						// R5 §2.1.3.0.12: un contenido de la página no referencia a su
						// contenedor por la forma calificada.
						if c := r.Contained; c != nil && m.rules.qualifiedContained && loc.typ == c.ContainerType && loc.id == c.ContainerID {
							continue
						}
						if loc.frag != "" {
							// `Tipo/id#hijo`: el destino es el hijo, de un tipo del parámetro y
							// de `:Target`; se incluye el contenedor (ADR-012) si lo tiene.
							// Reference.type lo decide sin leer; si no, se lee al incluir.
							if child, ok := s.childTargets(sp); ok && (e.TargetType == "" || len(child) == 0 || slices.Contains(child, e.TargetType)) {
								g.frags = append(g.frags, fragGet{req: GetRequest{Type: loc.typ, ID: loc.id, Version: loc.version}, frag: loc.frag, child: child})
							}
							continue
						}
						if s.Target != "" && loc.typ != s.Target {
							continue
						}
						g.gets = append(g.gets, GetRequest{Type: loc.typ, ID: loc.id, Version: loc.version})
					}
				}
				continue
			}
			for src, ps := range s.Params {
				for _, sp := range ps {
					// El tipo de la página es destino del parámetro y de `:Target`
					// (R4 §3.1.1.4.13). Si no lo es, un canonical con fragmento puede
					// seguir apuntando al hijo contenido en ella (R4 §2.3.0.6, R5
					// §2.1.3.0.8): entonces el parámetro y `:Target` miran al hijo y
					// solo valen las aristas con fragmento (plan 012, D4).
					direct := (len(sp.Targets) == 0 || slices.Contains(sp.Targets, r.Type)) && (s.Target == "" || r.Type == s.Target)
					url, version := canonicalOf(r)
					canonical := url != "" && hasCanonical && slices.Contains(s.CanonicalTypes, r.Type)
					// Sin Canonicals, el referente de un hijo de la página (D4) no se
					// puede buscar: se avisa, no se omite en silencio.
					if !direct && !hasCanonical && url != "" && slices.Contains(s.CanonicalTypes, r.Type) && len(s.canonicalTargets(sp)) > 0 {
						notifyCanonical(s.Key, url, version)
					}
					if !direct && !canonical {
						continue
					}
					g := group(src, sp.Code)
					if direct {
						g.refs = append(g.refs, refReq{ReferencingRequest{ResourceType: src, Param: sp.Code, TargetType: r.Type, TargetID: r.ID}, r.Version})
						// Un tipo que no es canónico (la `url` de un Device es una
						// dirección) no tiene identidad canónica que buscar.
						if url != "" && (!hasCanonical || len(s.CanonicalTypes) == 0) {
							notifyCanonical(s.Key, url, version)
						}
					}
					if canonical {
						// `:Target` que el parámetro no declara no pasa `Parse`; sin hijo
						// posible no hay nada que buscar.
						child, ok := s.childTargets(sp)
						if !ok {
							continue
						}
						g.rcanon = append(g.rcanon, rcanonReq{
							req:    CanonicalReferrersRequest{ResourceType: src, Param: sp.Code, URL: url, Version: version, Partial: partial},
							target: r, child: child, fragOnly: !direct})
					}
				}
			}
		}
		slices.Sort(order)
		for _, k := range order {
			g := groups[k]
			if err := m.runGroup(g, s, cands, canonical); err != nil {
				return nil, err
			}
		}
	}
	out := make([]Identified, 0, len(cands))
	for _, c := range cands {
		out = append(out, c)
	}
	slices.SortFunc(out, compareIdentified)
	return out, nil
}

// runGroup hace las llamadas por lote de un grupo y suma sus resultados.
func (m *matcher) runGroup(g *batchGroup, s IncludeSpec, cands map[incKey]Identified, canonical Canonicals) error {
	ctx := m.cfg.ctx
	g.gets = dedupe(g.gets)
	found, err := getMany(ctx, m.cfg.resources, g.gets)
	if err != nil {
		return err
	}
	for i, f := range found {
		if !f.Exists {
			continue
		}
		if f.Fallback {
			// R5 §3.2.1.7.8.1: «Servers SHOULD resolve _include and _revinclude
			// requests for version-specific references by resolving the version
			// named»; sin ella, la actual con un aviso (R4 §3.1.1.4.13).
			m.note(Note{Kind: NoteVersionFallback, Key: g.key, Type: g.gets[i].Type, ID: g.gets[i].ID, Version: g.gets[i].Version})
		}
		cands[keyOf(f.Resource)] = f.Resource
	}
	g.frags = dedupeBy(g.frags, func(f fragGet) string { return fmt.Sprintf("%v|%q|%q", f.req, f.frag, f.child) })
	if len(g.frags) > 0 {
		reqs := make([]GetRequest, len(g.frags))
		for i, f := range g.frags {
			reqs[i] = f.req
		}
		uniq := dedupe(reqs) // reutiliza reqs: solo uniq se lee desde aquí
		got, err := getMany(ctx, m.cfg.resources, uniq)
		if err != nil {
			return err
		}
		byReq := make(map[GetRequest]Found, len(uniq))
		for i, r := range uniq {
			byReq[r] = got[i]
		}
		for _, f := range g.frags {
			fd := byReq[f.req]
			if !fd.Exists {
				continue
			}
			if fd.Fallback {
				m.note(Note{Kind: NoteVersionFallback, Key: g.key, Type: f.req.Type, ID: f.req.ID, Version: f.req.Version})
			}
			if ch, ok := fd.Resource.Result.Contained[f.frag]; ok && (len(f.child) == 0 || slices.Contains(f.child, ch.Type)) {
				cands[keyOf(fd.Resource)] = fd.Resource
			}
		}
	}
	if canonical != nil {
		g.canon = dedupeBy(g.canon, canonicalRequestKey)
		reqs := make([]CanonicalRequest, len(g.canon))
		for i, c := range g.canon {
			reqs[i] = c.CanonicalRequest
		}
		byURL, err := byCanonicalMany(ctx, canonical, reqs)
		if err != nil {
			return err
		}
		for i, rs := range byURL {
			c := g.canon[i]
			for _, r := range rs {
				// Solo los tipos pedidos: lo que Canonicals devuelva de otro tipo
				// no es el destino.
				if !slices.Contains(c.Types, r.Type) {
					continue
				}
				if c.frag != "" {
					// Un `url|v#frag` apunta al contenido frag del recurso
					// `url|v`: se incluye el contenedor, si lo tiene.
					if !r.Result.ContainedIndexed {
						m.note(Note{Kind: NoteCanonicalNotResolved, Key: g.key, URL: c.URL, Version: c.Version})
						continue
					}
					if ch, ok := r.Result.Contained[c.frag]; !ok || len(c.child) > 0 && !slices.Contains(c.child, ch.Type) {
						continue
					}
				}
				cands[keyOf(r)] = r
			}
		}
		g.rcanon = dedupeBy(g.rcanon, func(c rcanonReq) string {
			return fmt.Sprintf("%v|%v|%q|%v", c.req, keyOf(c.target), c.child, c.fragOnly)
		})
		var rreqs []CanonicalReferrersRequest
		rindex := map[CanonicalReferrersRequest]int{}
		for _, c := range g.rcanon {
			if _, ok := rindex[c.req]; !ok {
				rindex[c.req] = len(rreqs)
				rreqs = append(rreqs, c.req)
			}
		}
		rcs, err := referencingCanonicalMany(ctx, canonical, rreqs)
		if err != nil {
			return err
		}
		for _, c := range g.rcanon {
			for _, e := range rcs[rindex[c.req]].edges() {
				frags, plain := []string{e.Fragment}, false
				if e.Fragment == "" {
					// Una arista sin fragmento es ambigua: puede venir de `Edges` nil
					// (sintetizada) o de un backend que no lo llena. Se verifica con
					// las referencias del parámetro en el índice del referente.
					// Sin una referencia en el índice que nombre esa URL y versión, no
					// se admite.
					frags, plain = canonicalEdgeFragments(e.From, c.req)
				}
				if plain && !c.fragOnly {
					cands[keyOf(e.From)] = e.From
					continue
				}
				// `url|v#frag` apunta al hijo frag del recurso de la página: solo es
				// su referente si lo contiene, de un tipo del parámetro y de
				// `:Target` (R4 §2.3.0.6, R5 §2.1.3.0.8).
				for _, f := range frags {
					if f == "" {
						continue
					}
					if !c.target.Result.ContainedIndexed {
						m.note(Note{Kind: NoteCanonicalNotResolved, Key: g.key, URL: c.req.URL, Version: c.req.Version})
						break
					}
					if ch, ok := c.target.Result.Contained[f]; ok && (len(c.child) == 0 || slices.Contains(c.child, ch.Type)) {
						cands[keyOf(e.From)] = e.From
						break
					}
				}
			}
		}
	}
	g.refs = dedupe(g.refs)
	var calls []ReferencingRequest
	index := map[ReferencingRequest]int{}
	for _, r := range g.refs {
		if _, ok := index[r.req]; !ok {
			index[r.req] = len(calls)
			calls = append(calls, r.req)
		}
	}
	rs, err := referencingMany(ctx, m.cfg.resources, calls, m.base)
	if err != nil {
		return err
	}
	for _, r := range g.refs {
		for _, e := range rs[index[r.req]].edges() {
			if e.Version != "" && r.ver != "" && e.Version != r.ver {
				continue // nombra otra versión del recurso
			}
			cands[keyOf(e.From)] = e.From
		}
	}
	return nil
}

// canonicalEdgeFragments lee, del índice de un referente, las referencias
// canonical de la solicitud (las que casan con la URL y la versión pedidas):
// los fragmentos de las que nombran un hijo, y si alguna es sin fragmento
// (plain).
func canonicalEdgeFragments(from Identified, req CanonicalReferrersRequest) (frags []string, plain bool) {
	for _, e := range from.Result.Index.References[req.Param] {
		if e.Kind != searchindex.KindCanonical {
			continue
		}
		eu, ev, frag := e.CanonicalParts()
		if !canonicalVersionMatches(eu, ev, req.URL, req.Version, req.Partial) {
			continue
		}
		if frag == "" {
			plain = true
		} else {
			frags = append(frags, frag)
		}
	}
	return frags, plain
}

// canonicalVersionMatches dice si una referencia canonical (url y versión) es
// del recurso `url|version`: una referencia con versión no apunta a un recurso
// sin ella, y con `partial` (R5) la versión parcial cubre a la completa.
func canonicalVersionMatches(eu, ev, url, version string, partial bool) bool {
	return eu == url && (ev == "" || version != "" && (ev == version || partial && searchindex.CanonicalVersionCovers(ev, version)))
}

// canonicalOf es la URL y la versión de negocio de un recurso canónico, leídas
// de su índice; vacías si no tiene.
func canonicalOf(r Identified) (url, version string) {
	if us := r.Result.Index.URIs[searchindex.CanonicalURLCode]; len(us) > 0 {
		url = us[0]
	}
	if vs := r.Result.Index.Tokens[searchindex.CanonicalVersionCode]; len(vs) > 0 {
		version = vs[0].Code
	}
	return url, version
}

// canonicalRequestKey identifica una solicitud de canonical: los tipos son
// parte de ella.
func canonicalRequestKey(r canonReq) string {
	return fmt.Sprintf("%q|%q|%t|%q|%q|%q", r.URL, r.Version, r.Partial, r.Types, r.frag, r.child)
}

// dedupeBy quita las solicitudes con la misma clave, conservando el orden.
func dedupeBy[T any](in []T, key func(T) string) []T {
	seen := make(map[string]bool, len(in))
	out := in[:0]
	for _, x := range in {
		if k := key(x); !seen[k] {
			seen[k] = true
			out = append(out, x)
		}
	}
	return out
}

// dedupe quita las solicitudes repetidas, conservando el orden.
func dedupe[T comparable](in []T) []T {
	seen := make(map[T]bool, len(in))
	out := in[:0]
	for _, x := range in {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
