package definitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
)

// Este archivo es el único de definitions que lee estructuras FHIR (los
// SearchParameter y los ValueSet de un fhirpkg.Context y el modelo de tipos):
// los nombres del vocabulario de FHIR que necesita viven aquí, como en el
// cargador de packages que reemplaza. La precedencia entre SearchParameter no
// está aquí: es de fhirpkg (ADR-003 de fhirpkg) y solo se traduce.
const (
	// typeSearchParameter y typeValueSet son los tipos de recurso que se piden a
	// Context.Resolve.
	typeSearchParameter = "SearchParameter"
	typeValueSet        = "ValueSet"
	// typeComposite es SearchParameter.type de un composite (sus componentes
	// entran al catálogo).
	typeComposite = "composite"
	// bindingRequired es ElementDefinition.binding.strength required.
	bindingRequired = "required"
	// choiceSuffix cierra el nombre de un elemento con varios tipos en un
	// snapshot (ElementDefinition.path, «value[x]»).
	choiceSuffix = "[x]"
)

// FromContext arma las definiciones desde un fhirpkg.Context: los
// SearchParameter de cada tipo con la precedencia de fhirpkg, sus conflictos,
// el catálogo por URL, las rutas repetibles y los bindings. Es DataFromContext
// más la lectura de ese Data, así que FromContext(c) y Load(Encode(
// DataFromContext(c))) dan conjuntos iguales (Set.Equal).
//
// La selección de un SearchParameter por tipo se da al construir el Context
// (fhirpkg.WithSelection) y sus diagnósticos están en Context.Selections: aquí
// no se reinterpreta.
//
// Falla si el catálogo efectivo trae dos definiciones distintas de la misma URL
// (p. ej. dos versiones): la identidad aquí es la URL. Es un límite
// documentado, no un caso que se resuelva en silencio.
func FromContext(c *fhirpkg.Context) (*Set, error) {
	d, err := DataFromContext(c)
	if err != nil {
		return nil, err
	}
	return fromData(d)
}

// DataFromContext arma el Data de un fhirpkg.Context.
func DataFromContext(c *fhirpkg.Context) (*Data, error) {
	if c == nil {
		return nil, errors.New("definitions: nil Context")
	}
	b := &builder{c: c, byURL: map[string]searchindex.SearchParameter{}}
	d := &Data{
		Format:         dataFormat,
		FHIRVersion:    c.Model().FHIRVersion(),
		Params:         map[string][]string{},
		ArrayPaths:     map[string][]string{},
		BindingSystems: map[string]string{},
	}
	d.ResourceTypes = c.ResourceTypes()
	sort.Strings(d.ResourceTypes)
	types := slices.Concat(c.ResourceTypes(), c.AbstractResourceTypes())
	sort.Strings(types)
	packages := map[string]bool{}
	for _, t := range types {
		sps := c.SearchParameters(t)
		urls := make([]string, 0, len(sps))
		for _, sp := range sps {
			if err := b.add(sp.Raw, sp.Package, packages); err != nil {
				return nil, fmt.Errorf("definitions: %s: %w", t, err)
			}
			urls = append(urls, sp.URL)
		}
		d.Params[t] = urls
	}
	conflicts, err := b.conflicts(c.Conflicts(), packages)
	if err != nil {
		return nil, err
	}
	d.Conflicts = conflicts
	if err := b.closeComponents(packages); err != nil {
		return nil, err
	}
	d.SearchParameters = make([]searchindex.SearchParameter, 0, len(b.byURL))
	for _, sp := range b.byURL {
		d.SearchParameters = append(d.SearchParameters, sp)
	}
	sort.Slice(d.SearchParameters, func(i, j int) bool { return d.SearchParameters[i].URL < d.SearchParameters[j].URL })
	for p := range packages {
		d.Packages = append(d.Packages, p)
	}
	sort.Strings(d.Packages)
	b.walkModel(d)
	fp, err := d.ComputeFingerprint()
	if err != nil {
		return nil, err
	}
	d.Fingerprint = fp
	return d, nil
}

// builder junta el catálogo de SearchParameter por URL.
type builder struct {
	c     *fhirpkg.Context
	byURL map[string]searchindex.SearchParameter
}

// add lee un SearchParameter y lo agrega al catálogo. Dos definiciones
// distintas de una misma URL son un error.
func (b *builder) add(raw []byte, pkg string, packages map[string]bool) error {
	var sp searchindex.SearchParameter
	if err := json.Unmarshal(raw, &sp); err != nil {
		return fmt.Errorf("SearchParameter %s: %w", pkg, err)
	}
	if prev, ok := b.byURL[sp.URL]; ok {
		if prev.Version != sp.Version {
			return fmt.Errorf("SearchParameter %s has two versions in the effective catalog (%q and %q): searchindex identifies a definition by its URL", sp.URL, prev.Version, sp.Version)
		}
		if !sameDefinition(prev, sp) {
			return fmt.Errorf("SearchParameter %s has two different definitions of version %q in the effective catalog: searchindex identifies a definition by its URL", sp.URL, sp.Version)
		}
		return nil
	}
	b.byURL[sp.URL] = sp
	packages[pkg] = true
	return nil
}

func sameDefinition(a, b searchindex.SearchParameter) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// canonicalOf es la URL de una candidata, con su |versión si la declara.
func canonicalOf(url, version string) string {
	if version == "" {
		return url
	}
	return url + "|" + version
}

// conflicts traduce los conflictos de código de fhirpkg y agrega las candidatas
// al catálogo, cada una por su URL (y versión).
func (b *builder) conflicts(in []fhirpkg.Conflict, packages map[string]bool) ([]searchindex.Conflict, error) {
	var out []searchindex.Conflict
	for _, cf := range in {
		if cf.Kind != fhirpkg.KindSearchParameter {
			continue
		}
		rule, err := translateStep(cf.DecidedBy)
		if err != nil {
			return nil, fmt.Errorf("definitions: conflict (%s, %s): %w", cf.ResourceType, cf.Key, err)
		}
		c := searchindex.Conflict{ResourceType: cf.ResourceType, Code: cf.Key, Rule: rule}
		for i, cd := range cf.Candidates {
			c.URLs = append(c.URLs, cd.URL)
			if i == cf.Winner {
				c.Winner = cd.URL
			}
			if have, ok := b.byURL[cd.URL]; ok && have.Version == cd.Version {
				continue
			}
			res, err := b.c.Resolve(typeSearchParameter, canonicalOf(cd.URL, cd.Version))
			if errors.Is(err, fhirpkg.ErrUnresolved) {
				// Un canónico sin resolver (varias definiciones que ningún paso
				// separa) no tiene una definición que agregar: el conflicto lo
				// lista por su URL y su código queda sin resolver.
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("definitions: conflict (%s, %s): candidate %s: %w", cf.ResourceType, cf.Key, cd.URL, err)
			}
			if err := b.add(res.Resource.Raw, res.Package, packages); err != nil {
				return nil, fmt.Errorf("definitions: conflict (%s, %s): %w", cf.ResourceType, cf.Key, err)
			}
		}
		sort.Strings(c.URLs)
		c.URLs = slices.Compact(c.URLs)
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool { return conflictLess(out[i], out[j]) })
	return out, nil
}

// translateStep traduce el paso que decidió un conflicto de fhirpkg a la regla
// de searchindex, uno a uno. Un paso desconocido es un error: no hay valor por
// defecto.
func translateStep(s fhirpkg.Step) (string, error) {
	switch s {
	case fhirpkg.StepSelected:
		return searchindex.ConflictSelection, nil
	case fhirpkg.StepNotExperimental:
		return searchindex.ConflictExperimental, nil
	case fhirpkg.StepClosestBase:
		return searchindex.ConflictClosestBase, nil
	case fhirpkg.StepCore:
		return searchindex.ConflictCore, nil
	case fhirpkg.StepUnresolved:
		return searchindex.ConflictUnresolved, nil
	}
	return "", fmt.Errorf("unknown decision step %q", s)
}

// closeComponents agrega al catálogo el cierre transitivo de los componentes
// de los composites, cada uno resuelto tal como está escrito (con |versión si
// la trae). Un componente que no existe, o que no se resuelve, no es un error:
// el composite queda en el catálogo y el extractor lo informa en Unsupported
// («definition not found»).
func (b *builder) closeComponents(packages map[string]bool) error {
	queue := make([]searchindex.SearchParameter, 0, len(b.byURL))
	for _, sp := range b.byURL {
		queue = append(queue, sp)
	}
	sort.Slice(queue, func(i, j int) bool { return queue[i].URL < queue[j].URL })
	var skipped []string // referencias que el Context no resuelve
	for len(queue) > 0 {
		sp := queue[0]
		queue = queue[1:]
		if sp.Type != typeComposite {
			continue
		}
		for _, comp := range sp.Components {
			res, err := b.c.Resolve(typeSearchParameter, comp.Definition)
			if errors.Is(err, fhirpkg.ErrNotFound) || errors.Is(err, fhirpkg.ErrUnresolved) {
				skipped = append(skipped, comp.Definition)
				continue
			}
			if err != nil {
				return fmt.Errorf("definitions: composite %s: component %s: %w", sp.URL, comp.Definition, err)
			}
			// Un recurso contenido (URL#id) no tiene URL propia y el Set identifica
			// por URL: no entra al catálogo y el extractor lo informa como
			// componente no encontrado (references.html#contained; fuera de alcance).
			if res.Fragment != "" || strings.Contains(comp.Definition, "#") {
				continue
			}
			before := len(b.byURL)
			if err := b.add(res.Resource.Raw, res.Package, packages); err != nil {
				return fmt.Errorf("definitions: composite %s: %w", sp.URL, err)
			}
			if len(b.byURL) > before {
				var added searchindex.SearchParameter
				if err := json.Unmarshal(res.Resource.Raw, &added); err != nil {
					return err
				}
				queue = append(queue, added)
			}
		}
	}
	// Una referencia que el Context no resuelve (dos versiones sin ganadora, o
	// ausente) no puede resolver en el Set por otra definición de la misma URL
	// que entró por otra vía: sería elegir en silencio (plan 009, D6 y D4).
	for _, ref := range skipped {
		url, version, versioned := strings.Cut(ref, "|")
		if have, ok := b.byURL[url]; ok && (!versioned || version == have.Version) {
			return fmt.Errorf("definitions: component %s does not resolve in the Context, but the catalog has %s version %q: searchindex identifies a definition by its URL", ref, url, have.Version)
		}
	}
	return nil
}

// walkModel saca de Context.Model las rutas repetibles de los tipos de recurso
// y los sistemas de los bindings required. El recorrido parte de cada tipo con
// Model.ChildElements, que da los nombres del snapshot (con [x] en los
// choices), y no entra en un elemento con contentReference: igual que los
// datos que reemplaza, solo tiene las rutas del snapshot. Binding se consulta
// con la ruta tal cual y Cardinality con el nombre sin [x].
func (b *builder) walkModel(d *Data) {
	m := b.c.Model()
	valueSets := map[string]string{} // ValueSet canónico → su único sistema ("" si no tiene uno)
	resources := map[string]bool{}
	for _, t := range slices.Concat(b.c.ResourceTypes(), b.c.AbstractResourceTypes()) {
		resources[t] = true
	}
	for _, t := range m.Types() {
		isResource := resources[t]
		var visit func(path string, redirected bool)
		visit = func(path string, redirected bool) {
			plain := strings.TrimSuffix(path, choiceSuffix)
			if _, max, ok := m.Cardinality(plain); ok && isResource && max != 0 && max != 1 {
				d.ArrayPaths[t] = append(d.ArrayPaths[t], plain)
			}
			// Un elemento con contentReference no declara binding propio (eld-5).
			if strength, vs, ok := m.Binding(path); ok && !redirected && strength == bindingRequired && vs != "" {
				system, seen := valueSets[vs]
				if !seen {
					system = b.singleSystem(vs)
					valueSets[vs] = system
				}
				if system != "" {
					d.BindingSystems[path] = system
				}
			}
			if redirected {
				return
			}
			for _, child := range m.ChildElements(path) {
				cp := path + "." + child
				visit(cp, m.ResolvePath(cp) != cp)
			}
		}
		visit(t, false)
	}
	for t := range d.ArrayPaths {
		sort.Strings(d.ArrayPaths[t])
	}
}

// singleSystem es el único sistema de un ValueSet cuyas inclusiones son todas
// de un mismo sistema, sin importar otros ValueSet (plan 003, D2). Un ValueSet
// que importa otro, mezcla sistemas o no se resuelve no tiene uno solo ("").
func (b *builder) singleSystem(canonical string) string {
	res, err := b.c.Resolve(typeValueSet, canonical)
	if err != nil {
		return ""
	}
	var vs struct {
		Compose struct {
			Include []struct {
				System   string   `json:"system"`
				ValueSet []string `json:"valueSet"`
			} `json:"include"`
		} `json:"compose"`
	}
	if json.Unmarshal(res.Resource.Raw, &vs) != nil {
		return ""
	}
	system := ""
	for _, inc := range vs.Compose.Include {
		if inc.System == "" || len(inc.ValueSet) > 0 || (system != "" && inc.System != system) {
			return ""
		}
		system = inc.System
	}
	return system
}
