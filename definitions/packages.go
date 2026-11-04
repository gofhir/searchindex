package definitions

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/gofhir/searchindex"
)

// Data son las definiciones extraídas de uno o más packages FHIR, en el
// formato que se embebe (comprimido) y que lee Load.
type Data struct {
	FHIRVersion      string                        `json:"fhirVersion"`
	Packages         []string                      `json:"packages"`
	SearchParameters []searchindex.SearchParameter `json:"searchParameters"`
	// ArrayPaths: tipo de recurso → rutas con ElementDefinition.max distinto de 0 y 1.
	ArrayPaths map[string][]string `json:"arrayPaths"`
	// BaseTypes: tipo de recurso → tipo base según StructureDefinition.baseDefinition.
	BaseTypes map[string]string `json:"baseTypes"`
	// BindingSystems: ruta de un elemento de un recurso o tipo de dato → el
	// único sistema de códigos del ValueSet de su binding required (plan 003,
	// D2). Solo las rutas cuyo ValueSet incluye un solo sistema completo.
	BindingSystems map[string]string `json:"bindingSystems"`
	// Experimental: las URL de los SearchParameter con experimental true
	// (plan 006, R1). Ausente cuenta como no experimental.
	Experimental []string `json:"experimental,omitempty"`
	// Abstract: los tipos de recurso con StructureDefinition.abstract true
	// (Resource no figura en BaseTypes; DomainResource y, en R5, CanonicalResource
	// y MetadataResource). Un tipo concreto es uno de BaseTypes que no está aquí
	// (plan 006: la unidad de un conflicto es el tipo concreto).
	Abstract []string `json:"abstract,omitempty"`
	// Overrides: las URL de SearchParameter repetidas entre packages y la
	// decisión de cada una (plan 005, §3.4). No se embebe: los datos embebidos
	// salen del núcleo, que no repite URL.
	Overrides []Override `json:"overrides,omitempty"`
}

// Override es la decisión sobre una URL de SearchParameter que aparece en
// más de un package.
type Override struct {
	URL     string `json:"url"`
	Kept    string `json:"kept"`    // package (nombre@versión) cuya definición queda
	Dropped string `json:"dropped"` // package cuya definición se descarta
	// Step: qué paso de la cascada decidió: "identical", "status" o "version".
	Step string `json:"step"`
}

// LoadPackages carga en tiempo de ejecución las definiciones de uno o más
// packages NPM de FHIR (.tgz): el núcleo primero y luego guías de
// implementación. Todos deben ser de la misma serie FHIR que el primero, y una
// URL de SearchParameter repetida se decide con una cascada (status, versión) o
// es error: ver ReadPackages.
func LoadPackages(paths ...string) (*Set, error) {
	d, err := ReadPackages(paths...)
	if err != nil {
		return nil, err
	}
	return fromData(d, nil)
}

// ReadPackages extrae las definiciones de los packages sin construir el Set
// (lo usa cmd/gendefs para generar los datos embebidos).
//
// El primer package es el núcleo y fija la versión FHIR: su fhirVersions o, si
// no la declara (los núcleos de R4), su propia versión. Cada package posterior
// debe ser de la misma serie (mayor.menor) o error; uno sin fhirVersions solo
// se acepta si es de la familia del núcleo (hl7.fhir.r4.* con la misma versión).
//
// Una URL de SearchParameter repetida se decide con todos los candidatos a la
// vez, sin depender del orden de los packages (plan 005, §3.4): los idénticos
// cuentan como uno; entre los de mayor status (active, draft, el resto) gana la
// mayor version semver; es error que empaten dos distintos o que una versión
// no sea semver y difieran. Cada descartado queda en Data.Overrides.
func ReadPackages(paths ...string) (*Data, error) {
	if len(paths) == 0 {
		return nil, errors.New("definitions: no package")
	}
	d := &Data{ArrayPaths: map[string][]string{}, BaseTypes: map[string]string{}, BindingSystems: map[string]string{}}
	byURL := map[string][]candidate{}
	var core *manifestInfo
	// Un binding de una guía puede apuntar a un ValueSet del núcleo, así que
	// se resuelven después de leer todos los packages.
	b := bindings{required: map[string]string{}, systems: map[string]string{}}
	for i, p := range paths {
		m, cands, err := readPackage(p, d, &b)
		if err != nil {
			return nil, fmt.Errorf("definitions: %s: %w", p, err)
		}
		if core == nil {
			if m.fhirVersion() == "" {
				return nil, fmt.Errorf("definitions: %s: the first package must be a core package or declare fhirVersions", p)
			}
			core = m
			d.FHIRVersion = m.fhirVersion()
		} else if err := core.accepts(m); err != nil {
			return nil, fmt.Errorf("definitions: %s: %w", p, err)
		}
		d.Packages = append(d.Packages, m.id())
		for _, c := range cands {
			c.pkg = m.id()
			c.first = i == 0
			byURL[c.sp.URL] = append(byURL[c.sp.URL], c)
		}
	}
	// La cascada se aplica después de reunir los candidatos de todos los
	// packages, así que no depende del orden en que se leyeron.
	urls := make([]string, 0, len(byURL))
	for u := range byURL {
		urls = append(urls, u)
	}
	sort.Strings(urls)
	chosen := make([]candidate, 0, len(urls))
	for _, u := range urls {
		winner, overrides, err := resolveURL(u, byURL[u])
		if err != nil {
			return nil, fmt.Errorf("definitions: %w", err)
		}
		chosen = append(chosen, winner)
		d.Overrides = append(d.Overrides, overrides...)
	}
	for _, c := range chosen {
		d.SearchParameters = append(d.SearchParameters, c.sp)
		if c.experimental {
			d.Experimental = append(d.Experimental, c.sp.URL)
		}
	}
	sort.Strings(d.Experimental)
	for elementPath, vs := range b.required {
		if system, ok := b.systems[vs]; ok && system != "" {
			d.BindingSystems[elementPath] = system
		}
	}
	sort.Slice(d.SearchParameters, func(i, j int) bool { return d.SearchParameters[i].URL < d.SearchParameters[j].URL })
	for t := range d.ArrayPaths {
		sort.Strings(d.ArrayPaths[t])
	}
	sort.Strings(d.Abstract)
	d.Abstract = slices.Compact(d.Abstract)
	return d, nil
}

// Encode escribe los datos en el formato embebido (JSON con gzip).
func (d *Data) Encode(w io.Writer) error {
	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(gz).Encode(d); err != nil {
		return err
	}
	return gz.Close()
}

type structureDefinition struct {
	Kind           string `json:"kind"`
	Derivation     string `json:"derivation"`
	Abstract       bool   `json:"abstract"`
	Type           string `json:"type"`
	BaseDefinition string `json:"baseDefinition"`
	Snapshot       struct {
		Element []struct {
			Path    string `json:"path"`
			Max     string `json:"max"`
			Binding struct {
				Strength string `json:"strength"`
				ValueSet string `json:"valueSet"`
			} `json:"binding"`
		} `json:"element"`
	} `json:"snapshot"`
}

type valueSet struct {
	URL     string `json:"url"`
	Compose struct {
		Include []struct {
			System   string   `json:"system"`
			ValueSet []string `json:"valueSet"`
		} `json:"include"`
	} `json:"compose"`
}

// bindings acumula, entre packages, los bindings required y los ValueSet con
// un solo sistema.
type bindings struct {
	required map[string]string // ruta → URL del ValueSet, sin |versión
	systems  map[string]string // URL del ValueSet → su único sistema; "" si no tiene uno solo
}

// singleSystem: el sistema de un ValueSet cuyas inclusiones son todas de un
// mismo sistema, sin importar otros ValueSet. Un ValueSet que importa otro o
// mezcla sistemas no tiene uno solo.
func singleSystem(vs valueSet) string {
	system := ""
	for _, inc := range vs.Compose.Include {
		if inc.System == "" || len(inc.ValueSet) > 0 || (system != "" && inc.System != system) {
			return ""
		}
		system = inc.System
	}
	return system
}

// candidate es un SearchParameter leído de un package, con lo que la cascada
// de URL repetidas necesita y el SearchParameter no guarda.
type candidate struct {
	sp     searchindex.SearchParameter
	status string
	pkg    string
	first  bool // viene del primer package de la lista (el núcleo)
	// experimental: SearchParameter.experimental; ausente es falso (R5
	// meaningWhenMissing). Es la entrada de R1, ADR-009.
	experimental bool
}

// readPackage agrega al Data las rutas repetibles y los tipos base del
// package, a b sus bindings y ValueSet, y devuelve su manifiesto y sus
// SearchParameter.
func readPackage(file string, d *Data, b *bindings) (*manifestInfo, []candidate, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, nil, err
	}
	tr := tar.NewReader(gz)
	var mf *manifestInfo
	var cands []candidate
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		// Solo los recursos del primer nivel del package (no examples/ ni other/).
		if h.Typeflag != tar.TypeReg || path.Dir(h.Name) != "package" || !strings.HasSuffix(h.Name, ".json") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			return nil, nil, err
		}
		if path.Base(h.Name) == "package.json" {
			mf, err = manifest(raw)
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		var head struct {
			ResourceType string `json:"resourceType"`
		}
		if json.Unmarshal(raw, &head) != nil {
			continue
		}
		switch head.ResourceType {
		case "SearchParameter":
			var sp struct {
				searchindex.SearchParameter
				Status       string `json:"status"`
				Experimental bool   `json:"experimental"`
			}
			if err := json.Unmarshal(raw, &sp); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", h.Name, err)
			}
			if sp.Code == "" {
				continue
			}
			cands = append(cands, candidate{sp: sp.SearchParameter, status: sp.Status, experimental: sp.Experimental})
		case "ValueSet":
			var vs valueSet
			if err := json.Unmarshal(raw, &vs); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", h.Name, err)
			}
			if _, ok := b.systems[vs.URL]; vs.URL != "" && !ok {
				b.systems[vs.URL] = singleSystem(vs)
			}
		case "StructureDefinition":
			var sd structureDefinition
			if err := json.Unmarshal(raw, &sd); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", h.Name, err)
			}
			if sd.Derivation != "specialization" || (sd.Kind != "resource" && sd.Kind != "complex-type") {
				continue
			}
			for _, el := range sd.Snapshot.Element {
				if el.Binding.Strength == "required" && el.Binding.ValueSet != "" {
					url, _, _ := strings.Cut(el.Binding.ValueSet, "|")
					b.required[el.Path] = url
				}
			}
			if sd.Kind != "resource" {
				continue
			}
			if sd.BaseDefinition != "" {
				d.BaseTypes[sd.Type] = path.Base(sd.BaseDefinition)
			}
			if sd.Abstract {
				d.Abstract = append(d.Abstract, sd.Type)
			}
			for _, el := range sd.Snapshot.Element {
				if el.Max != "" && el.Max != "0" && el.Max != "1" {
					d.ArrayPaths[sd.Type] = append(d.ArrayPaths[sd.Type], el.Path)
				}
			}
		}
	}
	if mf == nil {
		return nil, nil, errors.New("no package.json")
	}
	return mf, cands, nil
}

// manifestInfo es lo que se usa de package.json.
type manifestInfo struct {
	name         string
	version      string
	fhirVersions []string
}

// id es nombre@versión.
func (m *manifestInfo) id() string { return m.name + "@" + m.version }

// isCore informa si es un package del núcleo de una versión (hl7.fhir.rN.core).
func (m *manifestInfo) isCore() bool {
	return coreName.MatchString(m.name)
}

var coreName = regexp.MustCompile(`^hl7\.fhir\.r\d+[a-z]*\.core$`)

// fhirVersion es la versión FHIR del núcleo: su primera fhirVersions o, como
// excepción documentada, su propia versión si es un package del núcleo que no
// la declara (los de R4 no declaran fhirVersions). Vacía si no se puede saber.
func (m *manifestInfo) fhirVersion() string {
	switch {
	case len(m.fhirVersions) > 0:
		return m.fhirVersions[0]
	case m.isCore():
		return m.version
	}
	return ""
}

// series es mayor.menor de una versión (4.0.0 y 4.0.1 son la misma serie).
func series(v string) string {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return v
	}
	return parts[0] + "." + parts[1]
}

// accepts informa si el package o es compatible con el núcleo m.
func (m *manifestInfo) accepts(o *manifestInfo) error {
	want := series(m.fhirVersion())
	if len(o.fhirVersions) > 0 {
		for _, v := range o.fhirVersions {
			if series(v) == want {
				return nil
			}
		}
		return fmt.Errorf("%s is for FHIR %s, the core %s is %s", o.id(), strings.Join(o.fhirVersions, ", "), m.id(), m.fhirVersion())
	}
	// Sin fhirVersions: solo la familia del núcleo, p. ej. hl7.fhir.r4.examples
	// con hl7.fhir.r4.core y la misma versión.
	if m.isCore() {
		if family := strings.TrimSuffix(m.name, "core"); strings.HasPrefix(o.name, family) && o.version == m.version {
			return nil
		}
	}
	return fmt.Errorf("%s does not declare fhirVersions and is not of the family of the core %s", o.id(), m.id())
}

// manifest lee package.json.
func manifest(raw []byte) (*manifestInfo, error) {
	var m struct {
		Name         string   `json:"name"`
		Version      string   `json:"version"`
		FHIRVersions []string `json:"fhirVersions"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &manifestInfo{name: m.Name, version: m.Version, fhirVersions: m.FHIRVersions}, nil
}

// statusRank ordena el status de una definición: active, draft, el resto.
func statusRank(s string) int {
	switch s {
	case "active":
		return 2
	case "draft":
		return 1
	}
	return 0
}

// resolveURL decide entre todas las definiciones de una URL, de forma
// independiente del orden de los packages: la cascada de LINEAMIENTOS.md §4.2
// sin el publicador ni lastUpdated (plan 005, §3.4). Los idénticos (misma
// definición leída y mismo status) cuentan como uno; entre los de máximo status
// gana la mayor versión semver; es error que dos distintos empaten en versión o
// que alguna versión no sea semver. Devuelve un Override por cada descartado.
func resolveURL(url string, cands []candidate) (candidate, []Override, error) {
	// El núcleo (primero en la lista) va antes y, entre el resto, el menor id:
	// el representante de un grupo idéntico es el más temprano, y el resultado
	// no depende del orden de las guías entre sí.
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].first != cands[j].first {
			return cands[i].first
		}
		return cands[i].pkg < cands[j].pkg
	})
	type group struct {
		rep    candidate
		others []string // packages con una definición idéntica a rep (rep es el más temprano)
	}
	var groups []*group
next:
	for _, c := range cands {
		for _, g := range groups {
			if g.rep.status == c.status && g.rep.experimental == c.experimental && reflect.DeepEqual(g.rep.sp, c.sp) {
				g.others = append(g.others, c.pkg)
				continue next
			}
		}
		groups = append(groups, &group{rep: c})
	}
	maxRank := 0
	for _, g := range groups {
		maxRank = max(maxRank, statusRank(g.rep.status))
	}
	var top []*group
	for _, g := range groups {
		if statusRank(g.rep.status) == maxRank {
			top = append(top, g)
		}
	}
	win := top[0]
	if len(top) > 1 {
		same := true
		for _, g := range top {
			same = same && g.rep.sp.Version == top[0].rep.sp.Version
		}
		if same {
			return candidate{}, nil, fmt.Errorf("SearchParameter %s in %s and %s: different content, same status and version %q", url, top[0].rep.pkg, top[1].rep.pkg, top[0].rep.sp.Version)
		}
		for _, g := range top {
			if _, ok := compareSemver(g.rep.sp.Version, g.rep.sp.Version); !ok {
				return candidate{}, nil, fmt.Errorf("SearchParameter %s in %s and %s: same status, different content and version %q is not semver (not both semver)", url, top[0].rep.pkg, g.rep.pkg, g.rep.sp.Version)
			}
		}
		win = top[0]
		for _, g := range top[1:] {
			if c, _ := compareSemver(g.rep.sp.Version, win.rep.sp.Version); c > 0 {
				win = g
			}
		}
		for _, g := range top {
			if g == win {
				continue
			}
			if c, _ := compareSemver(g.rep.sp.Version, win.rep.sp.Version); c == 0 {
				return candidate{}, nil, fmt.Errorf("SearchParameter %s in %s and %s: different content, same status and version %q", url, win.rep.pkg, g.rep.pkg, win.rep.sp.Version)
			}
		}
	}
	var overrides []Override
	drop := func(pkg, step string) {
		overrides = append(overrides, Override{URL: url, Kept: win.rep.pkg, Dropped: pkg, Step: step})
	}
	for _, g := range groups {
		step := "status"
		if statusRank(g.rep.status) == maxRank {
			step = "version"
		}
		if g != win {
			drop(g.rep.pkg, step)
		}
		for _, o := range g.others {
			if g == win {
				drop(o, "identical")
			} else {
				drop(o, step)
			}
		}
	}
	sort.Slice(overrides, func(i, j int) bool {
		if overrides[i].Dropped != overrides[j].Dropped {
			return overrides[i].Dropped < overrides[j].Dropped
		}
		return overrides[i].Step < overrides[j].Step
	})
	return win.rep, overrides, nil
}

// Identificadores de SemVer 2.0.0: los numéricos no llevan ceros a la izquierda
// (tampoco en el prerelease); los de build sí pueden.
const (
	semverNum = `0|[1-9][0-9]*`
	semverPre = `(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)`
)

var semverRE = regexp.MustCompile(`^(` + semverNum + `)\.(` + semverNum + `)\.(` + semverNum + `)(?:-(` + semverPre + `(?:\.` + semverPre + `)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// compareNum compara enteros decimales sin ceros a la izquierda y de cualquier
// longitud: primero la longitud y luego lexicográficamente.
func compareNum(a, b string) int {
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func isNumeric(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// compareSemver compara dos versiones semver 2.0.0 estrictas, con la
// precedencia de la sección 11; ok es falso si alguna no lo es. Los metadatos
// de build no cuentan.
func compareSemver(a, b string) (c int, ok bool) {
	ma, mb := semverRE.FindStringSubmatch(a), semverRE.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return 0, false
	}
	for i := 1; i <= 3; i++ {
		if c := compareNum(ma[i], mb[i]); c != 0 {
			return c, true
		}
	}
	pa, pb := ma[4], mb[4]
	switch {
	case pa == pb:
		return 0, true
	case pa == "":
		return 1, true
	case pb == "":
		return -1, true
	}
	ia, ib := strings.Split(pa, "."), strings.Split(pb, ".")
	for i := 0; i < len(ia) && i < len(ib); i++ {
		if ia[i] == ib[i] {
			continue
		}
		na, nb := isNumeric(ia[i]), isNumeric(ib[i])
		switch {
		case na && nb:
			return compareNum(ia[i], ib[i]), true
		case na:
			return -1, true
		case nb:
			return 1, true
		}
		return strings.Compare(ia[i], ib[i]), true
	}
	return cmp.Compare(len(ia), len(ib)), true
}
