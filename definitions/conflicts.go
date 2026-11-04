package definitions

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/gofhir/searchindex"
)

// Selection es la elección de un SearchParameter para un tipo de recurso: un
// par (tipo, url) como lo da CapabilityStatement.rest.resource.searchParam.definition.
// El núcleo junta los de todos los CapabilityStatement de servidor del
// deployment (plan 006 §2.3).
type Selection struct {
	Type   string
	URL    string // canonical; con |versión solo resuelve si la versión coincide
	Source string // de dónde sale (p. ej. el id del CapabilityStatement); solo para los diagnósticos
}

// Options son las opciones de LoadPackagesWith.
type Options struct {
	// Select gana a todas las reglas (ADR-009). Una selección inválida no hace
	// fallar la carga: queda en Set.Selections con su diagnóstico.
	Select []Selection
}

// SelectionResult es el resultado de una Selection: si se aplicó y, si no, por
// qué.
type SelectionResult struct {
	Selection
	Applied    bool
	Diagnostic string // vacío si se aplicó
}

// LoadPackagesWith es LoadPackages con opciones: la selección del llamador
// para los (tipo, código) con varias definiciones (ADR-009).
func LoadPackagesWith(opts Options, paths ...string) (*Set, error) {
	d, err := ReadPackages(paths...)
	if err != nil {
		return nil, err
	}
	return fromData(d, opts.Select)
}

// Conflicts implementa searchindex.Definitions: cada (tipo concreto, código)
// con más de una URL candidata, ordenado por tipo y código.
func (s *Set) Conflicts() []searchindex.Conflict {
	out := make([]searchindex.Conflict, len(s.conflicts))
	for i, c := range s.conflicts {
		c.URLs = slices.Clone(c.URLs)
		out[i] = c
	}
	return out
}

// Selections lista el resultado de cada Selection, ordenado por (Type, URL,
// Source): no depende del orden en que se pasaron.
func (s *Set) Selections() []SelectionResult { return slices.Clone(s.selections) }

// concreteTypes son los tipos de recurso no abstractos: los de baseDefinition
// que StructureDefinition.abstract no marca (Resource, sin baseDefinition, no
// está en bases).
func concreteTypes(bases map[string]string, abstract []string) []string {
	var out []string
	for t := range bases {
		if !slices.Contains(abstract, t) {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// candidate de un (tipo, código): un SearchParameter y su distancia en la
// cadena baseDefinition (0: el tipo mismo).
type resolvedCandidate struct {
	sp    searchindex.SearchParameter
	level int
}

// selectionFor guarda, por tipo y código, la URL elegida o que la elección es
// ambigua (dos URL distintas para el mismo par).
type selectionFor struct {
	url       string
	ambiguous bool
}

// resolveSelections valida las selecciones y devuelve el resultado de cada una
// y, por (tipo, código), la URL elegida.
func (s *Set) resolveSelections(sel []Selection) ([]SelectionResult, map[string]map[string]*selectionFor) {
	results := make([]SelectionResult, len(sel))
	chosen := map[string]map[string]*selectionFor{}
	concrete := map[string]bool{}
	for _, t := range s.concrete {
		concrete[t] = true
	}
	type valid struct {
		idx  int
		code string
		url  string
	}
	var ok []valid
	for i, x := range sel {
		results[i] = SelectionResult{Selection: x}
		sp, found := s.SearchParameterByURL(x.URL)
		switch {
		case !found:
			results[i].Diagnostic = "SearchParameter not found"
		case !concrete[x.Type]:
			results[i].Diagnostic = fmt.Sprintf("%q is not a resource type of FHIR %s", x.Type, s.version)
		case !slices.ContainsFunc(s.baseChain(x.Type), func(b string) bool { return slices.Contains(sp.Base, b) }):
			results[i].Diagnostic = fmt.Sprintf("SearchParameter does not apply to %s (base %s)", x.Type, strings.Join(sp.Base, ", "))
		default:
			ok = append(ok, valid{i, sp.Code, sp.URL})
		}
	}
	for _, v := range ok {
		t := sel[v.idx].Type
		if chosen[t] == nil {
			chosen[t] = map[string]*selectionFor{}
		}
		c := chosen[t][v.code]
		switch {
		case c == nil:
			chosen[t][v.code] = &selectionFor{url: v.url}
		case c.url != v.url:
			c.ambiguous = true
		}
	}
	for _, v := range ok {
		t := sel[v.idx].Type
		if chosen[t][v.code].ambiguous {
			var others []string
			for _, w := range ok {
				if sel[w.idx].Type == t && w.code == v.code && w.url != v.url {
					others = append(others, sourceOf(sel[w.idx]))
				}
			}
			sort.Strings(others)
			results[v.idx].Diagnostic = fmt.Sprintf("another SearchParameter is selected for the same code %q of %s (%s): the code stays unresolved", v.code, t, strings.Join(slices.Compact(others), ", "))
		} else {
			results[v.idx].Applied = true
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i].Selection, results[j].Selection
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.URL != b.URL {
			return a.URL < b.URL
		}
		return a.Source < b.Source
	})
	return results, chosen
}

func sourceOf(s Selection) string {
	if s.Source != "" {
		return s.Source
	}
	return s.URL
}

// resolveType calcula los SearchParameter de un tipo y sus conflictos con la
// precedencia de la ADR-009: selección del llamador, R1 (experimental), R0 (el
// más cercano en la cadena baseDefinition) y, si ninguna decide, sin resolver.
// Los parámetros salen en el orden en que aparece cada código al recorrer la
// cadena (el tipo, luego sus bases), el mismo de siempre.
func (s *Set) resolveType(t string, chosen map[string]*selectionFor) ([]searchindex.SearchParameter, []searchindex.Conflict) {
	byCode := map[string][]resolvedCandidate{}
	var order []string
	seen := map[string]bool{}
	for level, base := range s.baseChain(t) {
		for _, sp := range s.byBase[base] {
			if seen[sp.URL] {
				continue
			}
			seen[sp.URL] = true
			if _, ok := byCode[sp.Code]; !ok {
				order = append(order, sp.Code)
			}
			byCode[sp.Code] = append(byCode[sp.Code], resolvedCandidate{sp, level})
		}
	}
	var params []searchindex.SearchParameter
	var conflicts []searchindex.Conflict
	for _, code := range order {
		cands := byCode[code]
		if len(cands) == 1 {
			params = append(params, cands[0].sp)
			continue
		}
		win, rule := s.decide(cands, chosen[code])
		c := searchindex.Conflict{ResourceType: t, Code: code, Rule: rule}
		for _, cd := range cands {
			c.URLs = append(c.URLs, cd.sp.URL)
		}
		sort.Strings(c.URLs)
		if win != nil {
			c.Winner = win.sp.URL
			params = append(params, win.sp)
		}
		conflicts = append(conflicts, c)
	}
	return params, conflicts
}

// decide aplica las reglas a las candidatas de un (tipo, código). Devuelve nil
// y ConflictUnresolved si ninguna decide.
func (s *Set) decide(cands []resolvedCandidate, sel *selectionFor) (*resolvedCandidate, string) {
	if sel != nil {
		if sel.ambiguous {
			return nil, searchindex.ConflictUnresolved
		}
		for i := range cands {
			if cands[i].sp.URL == sel.url {
				return &cands[i], searchindex.ConflictSelection
			}
		}
	}
	// R1: los experimental: true pierden contra los que no lo son. Si todos son
	// experimentales, R1 no decide. Ausente cuenta como no experimental.
	rest := make([]resolvedCandidate, 0, len(cands))
	for _, c := range cands {
		if !s.experimental[c.sp.URL] {
			rest = append(rest, c)
		}
	}
	if len(rest) == 0 {
		rest = cands
	}
	if len(rest) == 1 {
		return &rest[0], searchindex.ConflictExperimental
	}
	// R0: el más cercano en la cadena. Dos del mismo nivel no los decide.
	near := rest[0].level
	for _, c := range rest {
		near = min(near, c.level)
	}
	var at []int
	for i, c := range rest {
		if c.level == near {
			at = append(at, i)
		}
	}
	if len(at) == 1 {
		return &rest[at[0]], searchindex.ConflictClosestBase
	}
	return nil, searchindex.ConflictUnresolved
}
