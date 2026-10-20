package gen

// Expansión de ValueSet desde los packages cargados, según las reglas de
// composición de la especificación (ADR-006: R4 y R4B valueset.html §4.9.5,
// R5 §4.9.6): los include se suman; dentro de un include se aplican todos sus
// criterios (el system con sus concept, y cada valueSet); los exclude quitan
// códigos. Todo código expandido es miembro del ValueSet: lo que gen no puede
// decidir (un filter) se deja fuera, no se adivina.

import (
	"sort"
	"strings"
)

type coded struct{ system, version, code string }

func (c coded) key() string { return c.system + canonicalSep + c.code }

// splitCanonical separa «url|versión».
func splitCanonical(ref string) (string, string) {
	url, version, _ := strings.Cut(ref, canonicalSep)
	return url, version
}

// valueSetAt: la definición de una URL en una versión, o la que gana si la
// versión no se pide, es «*» o no está cargada.
func (g *Generator) valueSetAt(url, version string) *valueSet {
	all := g.valueSets[url]
	if len(all) == 0 {
		return nil
	}
	if version != "" && version != versionAny {
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].Version == version {
				return all[i]
			}
		}
	}
	return all[len(all)-1]
}

// codeSystemAt: como valueSetAt, y dice si la versión pedida no estaba.
func (g *Generator) codeSystemAt(url, version string) (*codeSystem, bool) {
	all := g.codeSystems[url]
	if len(all) == 0 {
		return nil, false
	}
	if version != "" && version != versionAny {
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].Version == version {
				return all[i], false
			}
		}
		return all[len(all)-1], true
	}
	return all[len(all)-1], false
}

// display: el concept.display de un código en el CodeSystem que resuelve
// C4 para system y versión, y ese CodeSystem como «url|versión». Vacío si el
// CodeSystem no está cargado o el concepto no tiene display.
func (g *Generator) display(system, version, code string) (display, of string) {
	cs, _ := g.codeSystemAt(system, version)
	if cs == nil || cs.displays[code] == "" {
		return "", ""
	}
	return cs.displays[code], cs.URL + canonicalSep + cs.Version
}

// versionFallbacks recorre los include y exclude de cada versión cargada de
// los ValueSet, y los bindings de las StructureDefinition, y lista las versiones pedidas que
// no están cargadas.
func (g *Generator) versionFallbacks() []VersionFallback {
	var out []VersionFallback
	seen := map[VersionFallback]bool{}
	add := func(f VersionFallback) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	// Todas las versiones cargadas, no solo la que gana: un binding o un
	// include puede pedir una que no gana (hallazgo 4 de Codex, ronda 2).
	for url, all := range g.valueSets {
		for _, vs := range all {
			if vs.Compose == nil {
				continue
			}
			for _, r := range append(append([]composeRule(nil), vs.Compose.Include...), vs.Compose.Exclude...) {
				if r.System != "" && r.Version != "" {
					if cs, fellBack := g.codeSystemAt(r.System, r.Version); fellBack {
						add(VersionFallback{From: url + canonicalSep + vs.Version, System: r.System, Wanted: r.Version, Used: cs.Version})
					}
				}
				for _, ref := range r.ValueSet {
					u, v := splitCanonical(ref)
					if v == "" || v == versionAny {
						continue
					}
					if sub := g.valueSetAt(u, v); sub != nil && sub.Version != v {
						add(VersionFallback{From: url + canonicalSep + vs.Version, System: u, Wanted: v, Used: sub.Version})
					}
				}
			}
		}
	}
	for _, sd := range g.sds {
		for _, e := range sd.Snapshot.Element {
			if e.Binding == nil {
				continue
			}
			u, v := splitCanonical(e.Binding.ValueSet)
			if v == "" || v == versionAny {
				continue
			}
			if vs := g.valueSetAt(u, v); vs != nil && vs.Version != v {
				add(VersionFallback{From: sd.URL, System: u, Wanted: v, Used: vs.Version})
			}
		}
	}
	sortFallbacks(out)
	return out
}

func sortFallbacks(fs []VersionFallback) {
	sort.Slice(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.System != b.System {
			return a.System < b.System
		}
		return a.Wanted < b.Wanted
	})
}

// enumerate llena enumerated desde los ValueSet que ganan (plan 001d §2.2).
func (g *Generator) enumerate() {
	urls := make([]string, 0, len(g.valueSets))
	for url := range g.valueSets {
		urls = append(urls, url)
	}
	sort.Strings(urls)
	g.enumerated = map[string][]string{}
	seen := map[string]bool{}
	for _, url := range urls {
		vs := g.valueSetAt(url, "")
		if vs.Compose == nil {
			continue
		}
		byCode := map[string][]string{} // system → códigos de este ValueSet
		for _, inc := range vs.Compose.Include {
			if inc.System == "" || inc.Version != "" {
				continue
			}
			for _, c := range inc.Concept {
				byCode[inc.System] = append(byCode[inc.System], c.Code)
			}
		}
		for system, codes := range byCode {
			sort.Strings(codes)
			for _, c := range codes {
				if key := system + canonicalSep + c; !seen[key] {
					seen[key] = true
					g.enumerated[system] = append(g.enumerated[system], c)
				}
			}
		}
	}
}

// wholeSystem: el include pide todos los códigos del system (valueset.html
// §4.9.5 en R4 y R4B, §4.9.6 en R5).
func wholeSystem(r composeRule) bool {
	return r.System != "" && len(r.Concept) == 0 && len(r.Filter) == 0 && len(r.ValueSet) == 0 && r.Version == ""
}

// expand: los códigos del binding del elemento, hasta maxListItems. Vacío si
// el ValueSet no se puede expandir desde los packages.
func (g *Generator) expand(e element) []coded {
	if e.Binding == nil || e.Binding.ValueSet == "" {
		return nil
	}
	out := g.expandAll(e.Binding.ValueSet)
	if len(out) > maxListItems {
		out = out[:maxListItems]
	}
	return out
}

// expandAll: la expansión completa de un ValueSet («url» o «url|versión»),
// sin repetidos y en el orden de sus include.
// La expansión se guarda por referencia: los packages no cambian después de
// Load, y cada elemento con binding la pide.
func (g *Generator) expandAll(ref string) []coded {
	g.expandMu.Lock()
	defer g.expandMu.Unlock()
	if out, ok := g.expanded[ref]; ok {
		return out
	}
	out, _ := g.expandRef(ref, map[string]bool{})
	if g.expanded == nil {
		g.expanded = map[string][]coded{}
	}
	g.expanded[ref] = out
	return out
}

// expandInclude: lo que aporta el include i del ValueSet que gana para url,
// antes de aplicar los exclude (para los tests de composición).
func (g *Generator) expandInclude(url string, i int) []coded {
	vs := g.valueSetAt(url, "")
	if vs == nil || vs.Compose == nil || i >= len(vs.Compose.Include) {
		return nil
	}
	codes, _ := g.rule(vs.Compose.Include[i], map[string]bool{vs.URL + canonicalSep + vs.Version: true})
	return codes
}

// partial: los systems en que una expansión puede no tener todos sus
// miembros; anySystem dice que puede faltar cualquiera (un ValueSet sin
// definición o un ciclo). Como exclude, la resta conservadora (ADR-006) quita
// esos systems enteros: lo que gen no sabe que se excluye no se queda.
type partial map[string]bool

const anySystem = ""

func (p partial) add(q partial) partial {
	if len(q) == 0 {
		return p
	}
	if p == nil {
		p = partial{}
	}
	for k := range q {
		p[k] = true
	}
	return p
}

func (p partial) covers(system string) bool { return p[anySystem] || p[system] }

// expandRef evita los ciclos con visiting, las definiciones («url|versión»
// resuelta) que se están expandiendo: dos versiones de una URL son
// definiciones distintas (hallazgo 3 de Codex, ronda 2 del code review).
// Devuelve, además, dónde la expansión es parcial.
func (g *Generator) expandRef(ref string, visiting map[string]bool) ([]coded, partial) {
	url, version := splitCanonical(ref)
	vs := g.valueSetAt(url, version)
	if vs == nil || vs.Compose == nil {
		return nil, partial{anySystem: true}
	}
	id := vs.URL + canonicalSep + vs.Version
	if visiting[id] {
		return nil, partial{anySystem: true}
	}
	visiting[id] = true
	defer delete(visiting, id)
	var out []coded
	var part partial
	seen := map[string]bool{}
	for _, inc := range vs.Compose.Include {
		codes, p := g.rule(inc, visiting)
		part = part.add(p)
		for _, c := range codes {
			if !seen[c.key()] {
				seen[c.key()] = true
				out = append(out, c)
			}
		}
	}
	for _, ex := range vs.Compose.Exclude {
		codes, p := g.rule(ex, visiting)
		// Quitar de más deja fuera miembros: la expansión queda parcial ahí.
		part = part.add(p)
		drop := map[string]bool{}
		for _, c := range codes {
			drop[c.key()] = true
		}
		kept := out[:0]
		for _, c := range out {
			if drop[c.key()] || p.covers(c.system) {
				continue
			}
			kept = append(kept, c)
		}
		out = kept
	}
	return out, part
}

// rule: los códigos que selecciona un include o un exclude, y dónde la regla
// no se pudo evaluar del todo (un filter, un system sin definición o un
// valueSet parcial).
func (g *Generator) rule(r composeRule, visiting map[string]bool) (codes []coded, part partial) {
	if r.System != "" {
		switch {
		case len(r.Filter) > 0:
			return nil, partial{r.System: true}
		case len(r.Concept) > 0:
			version := r.Version
			if cs, _ := g.codeSystemAt(r.System, r.Version); cs != nil {
				version = cs.Version
			}
			for _, c := range r.Concept {
				codes = append(codes, coded{r.System, version, c.Code})
			}
		default:
			cs, _ := g.codeSystemAt(r.System, r.Version)
			if cs == nil && wholeSystem(r) {
				// Sin el CodeSystem, los códigos que otros ValueSet enumeran
				// (C6). Como exclude, la regla sigue sin evaluarse del todo.
				for _, c := range g.enumerated[r.System] {
					codes = append(codes, coded{system: r.System, code: c})
				}
				return codes, partial{r.System: true}
			}
			if cs == nil || cs.Content != contentComplete {
				return nil, partial{r.System: true}
			}
			for _, c := range cs.codes {
				codes = append(codes, coded{r.System, cs.Version, c})
			}
		}
	}
	// Dentro de la regla, cada valueSet interseca (§4.9.5): sin system, el
	// primero da los candidatos y los demás los filtran.
	for i, ref := range r.ValueSet {
		sub, p := g.expandRef(ref, visiting)
		if r.System != "" && len(p) > 0 {
			// La intersección con un valueSet parcial queda parcial en el
			// system de la regla.
			p = partial{r.System: true}
		}
		part = part.add(p)
		if r.System == "" && i == 0 {
			codes = sub
			continue
		}
		in := make(map[string]bool, len(sub))
		for _, c := range sub {
			in[c.key()] = true
		}
		kept := codes[:0]
		for _, c := range codes {
			if in[c.key()] {
				kept = append(kept, c)
			}
		}
		codes = kept
	}
	return codes, part
}
