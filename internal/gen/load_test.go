package gen

// Tests de C4 del plan 001d: qué packages carga gen, con qué precedencia,
// procedencia y versión, y la expansión de ValueSet según las reglas de
// composición (ADR-006; R4 valueset.html §4.9.5, R5 §4.9.6). Los valores
// esperados salen de leer los packages en el test o de las expansiones
// oficiales de HL7 (hl7.fhir.*.expansions), nunca de correr gen.

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// genPackages es una entrada de testdata/gen-packages.json.
type genPackages struct {
	FHIRVersion string   `json:"fhirVersion"`
	Core        string   `json:"core"`
	Terminology []string `json:"terminology"`
}

// expansionPackages: la expansión oficial de HL7 de cada versión (ADR-006).
var expansionPackages = map[string]string{
	"4.0.1": "hl7.fhir.r4.expansions-4.0.1.tgz",
	"4.3.0": "hl7.fhir.r4b.expansions-4.3.0.tgz",
	"5.0.0": "hl7.fhir.r5.expansions-5.0.0.tgz",
}

func readGenPackages(t *testing.T) []genPackages {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "gen-packages.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out []genPackages
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 {
		t.Fatalf("gen-packages.json lists %d FHIR versions, want R4, R4B and R5", len(out))
	}
	return out
}

func packagesDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	return dir
}

// loadGen carga gen con los packages declarados para una versión.
func loadGen(t *testing.T, dir string, p genPackages) *Generator {
	t.Helper()
	g, err := loadCore(t, dir, p.Core)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// pkgResource es un recurso de nivel superior de un package, leído por el test.
type pkgResource struct {
	ResourceType string          `json:"resourceType"`
	URL          string          `json:"url"`
	Version      string          `json:"version"`
	Raw          json.RawMessage `json:"-"`
	compose      *testCompose    // ValueSet.compose, en lo que readPackage guarda
	// displays: CodeSystem.concept aplanado, código → display ("" si el
	// concepto no tiene; un string FHIR nunca es vacío).
	displays map[string]string
}

// readCache guarda cada package leído: varios tests recorren los mismos.
var readCache sync.Map

type readResult struct {
	id  string
	res []pkgResource
}

// readPackage devuelve el «nombre#versión» de un package y sus recursos de
// nivel superior, sin pasar por gen. De los ValueSet conserva la
// composición y de los CodeSystem los displays, que es lo único que los
// tests vuelven a leer.
func readPackage(t *testing.T, file string) (string, []pkgResource) {
	t.Helper()
	if r, ok := readCache.Load(file); ok {
		return r.(readResult).id, r.(readResult).res
	}
	id, res := readPackageFrom(t, file, false)
	// Se guarda la composición decodificada y se suelta el JSON.
	for i := range res {
		if res[i].Raw == nil {
			continue
		}
		switch res[i].ResourceType {
		case resourceValueSet:
			res[i].compose = &testCompose{}
			if err := json.Unmarshal(res[i].Raw, res[i].compose); err != nil {
				t.Fatal(err)
			}
		case resourceCodeSystem:
			res[i].displays = testDisplays(t, res[i].Raw)
		}
		res[i].Raw = nil
	}
	readCache.Store(file, readResult{id, res})
	return id, res
}

// packageID lee solo package.json.
func packageID(t *testing.T, file string) string {
	t.Helper()
	id, _ := readPackageFrom(t, file, true)
	return id
}

func readPackageFrom(t *testing.T, file string, onlyID bool) (string, []pkgResource) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var id string
	var out []pkgResource
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if path.Dir(h.Name) != "package" || (onlyID && path.Base(h.Name) != "package.json") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if path.Base(h.Name) == "package.json" {
			var m struct{ Name, Version string }
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			id = m.Name + "#" + m.Version
			if onlyID {
				break
			}
			continue
		}
		var r pkgResource
		if json.Unmarshal(raw, &r) != nil || r.ResourceType == "" {
			continue
		}
		if r.ResourceType == resourceValueSet || r.ResourceType == resourceCodeSystem {
			r.Raw = raw
		}
		out = append(out, r)
	}
	if id == "" {
		t.Fatalf("%s has no package/package.json", file)
	}
	return id, out
}

// TestGenPackagesArePinned: cada package que gen carga está fijado por
// SHA-256 (principio 1 de la carta: solo packages oficiales verificados).
func TestGenPackagesArePinned(t *testing.T) {
	pinned := map[string]bool{}
	for _, list := range []string{"packages.sha256", "hl7-packages.sha256"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", list))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if f := strings.Fields(line); len(f) == 2 {
				pinned[f[1]] = true
			}
		}
	}
	for _, p := range readGenPackages(t) {
		for _, f := range append([]string{p.Core}, p.Terminology...) {
			if !pinned[f] {
				t.Errorf("%s: %s is not pinned by SHA-256", p.FHIRVersion, f)
			}
		}
	}
	for v, f := range expansionPackages {
		if !pinned[f] {
			t.Errorf("%s: the reference expansion %s is not pinned", v, f)
		}
	}
}

// TestLoadPrecedence: ante una URL repetida entre el core y terminología,
// gana el package posterior (plan 001d §2.1). El número de URL pisadas se
// cuenta leyendo los packages en el test; cada una conserva su procedencia.
func TestLoadPrecedence(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			coreID, core := readPackage(t, filepath.Join(dir, p.Core))
			coreURLs := map[string]bool{}
			for _, r := range core {
				if r.ResourceType == resourceCodeSystem || r.ResourceType == resourceValueSet {
					coreURLs[r.ResourceType+" "+r.URL] = true
				}
			}
			want := map[string]string{} // tipo y URL → package que gana
			for _, f := range p.Terminology {
				id, res := readPackage(t, filepath.Join(dir, f))
				for _, r := range res {
					key := r.ResourceType + " " + r.URL
					if (r.ResourceType == resourceCodeSystem || r.ResourceType == resourceValueSet) && coreURLs[key] {
						want[key] = id
					}
				}
			}
			got := map[string]string{}
			for _, o := range g.Overrides() {
				if o.Replaced != coreID {
					t.Errorf("%s %s: replaced %s, want the core %s", o.Type, o.URL, o.Replaced, coreID)
				}
				got[o.Type+" "+o.URL] = o.Kept
			}
			if len(got) != len(want) {
				t.Errorf("%d overrides, want %d counted from the packages", len(got), len(want))
			}
			for key, id := range want {
				if got[key] != id {
					t.Errorf("%s: kept %q, want %q", key, got[key], id)
				}
			}
			// Una URL sin versión resuelve a la definición que ganó.
			for key, id := range want {
				typ, url, _ := strings.Cut(key, " ")
				if from := g.provenance(typ, url); from != id {
					t.Errorf("%s resolves to %q, want %q", key, from, id)
				}
				break
			}
		})
	}
}

// TestTerminologyDefinesNoTypes: de terminología gen solo lee ValueSet y
// CodeSystem; sus StructureDefinition (ext-mif-*) no son tipos del modelo.
func TestTerminologyDefinesNoTypes(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			coreID := packageID(t, filepath.Join(dir, p.Core))
			for key, sd := range g.sds {
				if sd.from != coreID {
					t.Errorf("%s comes from %s, not the core", key, sd.from)
				}
			}
		})
	}
}

// TestVersionedIncludeFallsBack: un include que fija una versión que no está
// cargada se resuelve con la cargada y queda registrado, como hacen el
// validador y el publicador de HL7 (plan 001d §2.1; la especificación lo deja
// a criterio del servidor, R4 valueset.html §4.9.5). Caso: task-code en R4
// fija 3.6.0 y el package trae otra versión.
func TestVersionedIncludeFallsBack(t *testing.T) {
	dir := packagesDir(t)
	p := readGenPackages(t)[0]
	const vsURL, csURL, pinnedVersion = "http://hl7.org/fhir/ValueSet/task-code", "http://hl7.org/fhir/CodeSystem/task-code", "3.6.0"
	_, core := readPackage(t, filepath.Join(dir, p.Core))
	loaded := ""
	for _, r := range core {
		if r.ResourceType == resourceCodeSystem && r.URL == csURL {
			loaded = r.Version
		}
	}
	if loaded == "" || loaded == pinnedVersion {
		t.Fatalf("precondition: the R4 core has task-code in version %q, want one other than %s", loaded, pinnedVersion)
	}
	g := loadGen(t, dir, p)
	codes := g.expandAll(vsURL)
	if len(codes) == 0 {
		t.Fatal("task-code did not expand with the loaded version")
	}
	for _, c := range codes {
		if c.system != csURL || c.version != loaded {
			t.Errorf("code %+v does not come from %s|%s", c, csURL, loaded)
		}
	}
	found := false
	for _, f := range g.VersionFallbacks() {
		if strings.HasPrefix(f.From, vsURL+canonicalSep) && f.System == csURL && f.Wanted == pinnedVersion && f.Used == loaded {
			found = true
		}
	}
	if !found {
		t.Errorf("the fallback %s|%s → %s is not recorded: %+v", csURL, pinnedVersion, loaded, g.VersionFallbacks())
	}
}

// TestExpansionWithinOfficialExpansion (ADR-006): con solo el core cargado,
// cada código que gen expande para un ValueSet está en su expansión oficial
// de HL7. Las expansiones marcadas limitedExpansion están truncadas y no
// sirven de referencia. Informa qué fracción de la oficial alcanza gen.
func TestExpansionWithinOfficialExpansion(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g, err := Load(filepath.Join(dir, p.Core))
			if err != nil {
				t.Fatal(err)
			}
			// Sin caché: solo este test lee las expansiones, y pesan.
			_, official := readPackageFrom(t, filepath.Join(dir, expansionPackages[p.FHIRVersion]), false)
			var compared, reached, total, outside int
			done := map[string]bool{} // el package repite archivos sin extensión
			officialByURL := map[string][]byte{}
			for _, r := range official {
				if r.ResourceType != resourceValueSet || done[r.URL] {
					continue
				}
				done[r.URL] = true
				officialByURL[r.URL] = r.Raw
				// Una expansión vacía y no limitada también es referencia:
				// todo código que gen ponga en ella está fuera (hallazgo 4 de
				// Codex, ronda 1 del code review).
				members, limited := officialMembers(t, r.Raw)
				if limited {
					continue
				}
				got := g.expandAll(r.URL)
				if len(got) == 0 {
					continue
				}
				compared++
				total += len(members)
				for _, c := range got {
					if members[c.system+"|"+c.code] {
						reached++
						continue
					}
					outside++
					if outside <= 20 {
						t.Errorf("%s: gen expands %s#%s, which the official expansion does not have", r.URL, c.system, c.code)
					}
				}
			}
			if compared == 0 {
				t.Fatal("no ValueSet compared against the official expansion")
			}
			t.Logf("%d ValueSets compared; gen reaches %d of %d official codes (%.1f%%); %d outside", compared, reached, total, 100*float64(reached)/float64(total), outside)

			// Con la terminología encima, la que gen usa, un código fuera de
			// la expansión oficial solo se explica porque su CodeSystem o el
			// ValueSet sale de un package posterior al core, que lo agrega o
			// lo redefine (plan 001d §2.1, como el validador). Hallazgo 3 de
			// Fable, ronda 1 del code review.
			gt, err := loadCoreFresh(t, dir, p.Core)
			if err != nil {
				t.Fatal(err)
			}
			// later: la definición se leyó de un package que no es el core. Una
			// procedencia vacía (CodeSystem no cargado) no explica nada
			// (hallazgo 1 de Codex, ronda 2 del code review).
			later := func(from, core string) bool { return from != "" && from != core }
			explained, unexplained := 0, 0
			for url := range done {
				core := g.provenance(resourceValueSet, url)
				r := officialByURL[url]
				members, limited := officialMembers(t, r)
				if limited {
					continue
				}
				for _, c := range gt.expandAll(url) {
					switch {
					case members[c.system+"|"+c.code]:
					case later(gt.provenance(resourceCodeSystem, c.system), core) || later(gt.provenance(resourceValueSet, url), core):
						explained++
					default:
						unexplained++
						if unexplained <= 20 {
							t.Errorf("%s with terminology: gen expands %s#%s, outside the official expansion though its definitions come from the core", url, c.system, c.code)
						}
					}
				}
			}
			t.Logf("with terminology: %d codes outside the official expansion, all from a definition a later package adds or overrides", explained)
		})
	}
}

// officialMembers aplana expansion.contains (anidado) en «system|code».
func officialMembers(t *testing.T, raw []byte) (map[string]bool, bool) {
	t.Helper()
	type entry struct {
		System   string  `json:"system"`
		Code     string  `json:"code"`
		Contains []entry `json:"contains"`
	}
	var vs struct {
		Expansion struct {
			Parameter []struct {
				Name string `json:"name"`
			} `json:"parameter"`
			Contains []entry `json:"contains"`
		} `json:"expansion"`
	}
	if err := json.Unmarshal(raw, &vs); err != nil {
		t.Fatal(err)
	}
	for _, p := range vs.Expansion.Parameter {
		if p.Name == "limitedExpansion" {
			return nil, true
		}
	}
	out := map[string]bool{}
	var walk func([]entry)
	walk = func(es []entry) {
		for _, e := range es {
			if e.Code != "" {
				out[e.System+"|"+e.Code] = true
			}
			walk(e.Contains)
		}
	}
	walk(vs.Expansion.Contains)
	return out, false
}

// testCompose es lo que el test lee de un ValueSet para sus casos de composición.
type testCompose struct {
	Compose struct {
		Include []testRule `json:"include"`
		Exclude []testRule `json:"exclude"`
	} `json:"compose"`
}

type testRule struct {
	System   string                  `json:"system"`
	Version  string                  `json:"version"`
	ValueSet []string                `json:"valueSet"`
	Concept  []struct{ Code string } `json:"concept"`
	Filter   []json.RawMessage       `json:"filter"`
}

// TestExcludeIsApplied (ADR-006): un código que un exclude enumera nunca
// está en la expansión. Recorre todos los ValueSet cargados con exclude de
// conceptos; exige haber ejercitado al menos uno con expansión no vacía.
func TestExcludeIsApplied(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			exercised := 0
			for _, f := range append([]string{p.Core}, p.Terminology...) {
				_, res := readPackage(t, filepath.Join(dir, f))
				for _, r := range res {
					if r.ResourceType != resourceValueSet || g.provenance(resourceValueSet, r.URL) == "" {
						continue
					}
					c := r.compose
					excluded := map[string]bool{}
					for _, ex := range c.Compose.Exclude {
						for _, cc := range ex.Concept {
							excluded[ex.System+"|"+cc.Code] = true
						}
					}
					if len(excluded) == 0 {
						continue
					}
					got := g.expandAll(r.URL)
					if len(got) > 0 {
						exercised++
					}
					for _, code := range got {
						if excluded[code.system+"|"+code.code] {
							t.Errorf("%s: %s#%s is excluded but expanded", r.URL, code.system, code.code)
						}
					}
				}
			}
			if exercised == 0 {
				t.Error("no ValueSet with an exclude of concepts expanded: the rule was not exercised")
			}
		})
	}
}

// TestIncludeIntersectsItsValueSets (ADR-006; R5 valueset.html §4.9.6):
// dentro de un include, un código entra si lo selecciona el system y está en
// todos los valueSet del include. Recorre todos los include con valueSet;
// cada código expandido por un include con system y valueSet tiene que estar
// en la expansión de cada uno de esos valueSet. Exige haberlo ejercitado.
func TestIncludeIntersectsItsValueSets(t *testing.T) {
	dir := packagesDir(t)
	exercised := 0
	for _, p := range readGenPackages(t) {
		g := loadGen(t, dir, p)
		for _, f := range append([]string{p.Core}, p.Terminology...) {
			_, res := readPackage(t, filepath.Join(dir, f))
			for _, r := range res {
				if r.ResourceType != resourceValueSet {
					continue
				}
				c := r.compose
				for i, inc := range c.Compose.Include {
					if len(inc.ValueSet) == 0 {
						continue
					}
					got := g.expandInclude(r.URL, i)
					if len(got) == 0 {
						continue
					}
					exercised++
					for _, sub := range inc.ValueSet {
						in := map[string]bool{}
						for _, s := range g.expandAll(sub) {
							in[s.system+"|"+s.code] = true
						}
						for _, code := range got {
							if !in[code.system+"|"+code.code] {
								t.Errorf("%s %s include[%d]: %s#%s is not in %s", p.FHIRVersion, r.URL, i, code.system, code.code, sub)
							}
						}
					}
				}
			}
		}
	}
	if exercised == 0 {
		t.Error("no include with valueSet expanded: the rule was not exercised")
	}
}

// TestIncludeOfValueSetsOnlyIntersects (ADR-006; R4 valueset.html §4.9.5,
// «valueSet(s) only: Codes are 'selected' for inclusion if they are in all
// the referenced value sets»): action-participant-role de R4 incluye, en un
// solo include, practitioner-role y relatedperson-relationshiptype, que no
// comparten códigos. La expansión es vacía, como en la oficial de HL7
// (hl7.fhir.r4.expansions, 0 códigos), aunque la definición del elemento en
// R4 diga «unión». Cada ValueSet por separado sí se expande.
func TestIncludeOfValueSetsOnlyIntersects(t *testing.T) {
	dir := packagesDir(t)
	g := loadGen(t, dir, readGenPackages(t)[0])
	const vs = "http://hl7.org/fhir/ValueSet/action-participant-role"
	for _, sub := range []string{"http://hl7.org/fhir/ValueSet/practitioner-role", "http://hl7.org/fhir/ValueSet/relatedperson-relationshiptype"} {
		if len(g.expandAll(sub)) == 0 {
			t.Fatalf("precondition: %s does not expand", sub)
		}
	}
	if got := g.expandAll(vs); len(got) != 0 {
		t.Errorf("%s expands %d codes, want none: the include intersects its value sets", vs, len(got))
	}
}

// loaded guarda un Generator por core: cargar terminología cuesta, y ningún
// test modifica el generador.
var loaded sync.Map

// loadCore carga gen para un core con los packages de terminología que
// gen-packages.json le declara, una vez por core.
func loadCore(t *testing.T, dir, core string) (*Generator, error) {
	t.Helper()
	if g, ok := loaded.Load(dir + core); ok {
		return g.(*Generator), nil
	}
	g, err := loadCoreFresh(t, dir, core)
	if err == nil {
		loaded.Store(dir+core, g)
	}
	return g, err
}

// loadCoreFresh carga sin compartir: TestDeterministic compara dos cargas
// independientes.
func loadCoreFresh(t *testing.T, dir, core string) (*Generator, error) {
	t.Helper()
	for _, p := range readGenPackages(t) {
		if p.Core == core {
			var term []string
			for _, f := range p.Terminology {
				term = append(term, filepath.Join(dir, f))
			}
			return Load(filepath.Join(dir, core), term...)
		}
	}
	t.Fatalf("gen-packages.json does not declare %s", core)
	return nil, nil
}

// TestExcludeOfAPartialValueSet (ADR-006; valueset.html §4.9.5 en R4 y R4B,
// §4.9.6 en R5: compose.exclude quita del resultado los códigos del
// valueSet que nombra). Si gen no puede expandir del todo ese valueSet (un
// filter), no sabe qué códigos quita: la resta conservadora saca todo su
// system, también cuando el filtro está anidado en un include.valueSet.
// Hallazgo 1 de Codex en la ronda 1 del code review.
func TestExcludeOfAPartialValueSet(t *testing.T) {
	const system = "http://gen.test/cs"
	filter := []json.RawMessage{json.RawMessage(`{"property":"concept","op":"is-a","value":"b"}`)}
	vs := func(url string, c compose) *valueSet { return &valueSet{URL: url, Compose: &c} }
	ab := composeRule{System: system, Concept: []composeConcept{{Code: "a"}, {Code: "b"}}}
	cases := []struct {
		name string
		sets []*valueSet
	}{
		{"exclude of a filtered value set", []*valueSet{
			vs("http://gen.test/sub", compose{Include: []composeRule{{System: system, Filter: filter}}}),
		}},
		{"exclude of a value set with a known and a filtered include", []*valueSet{
			vs("http://gen.test/sub", compose{Include: []composeRule{{System: system, Concept: []composeConcept{{Code: "a"}}}, {System: system, Filter: filter}}}),
		}},
		// El exclude propio del valueSet también lo deja parcial (hallazgo 2
		// de Fable, ronda 2 del code review).
		{"exclude of a value set whose own exclude is filtered", []*valueSet{
			vs("http://gen.test/sub", compose{Include: []composeRule{ab}, Exclude: []composeRule{{System: system, Filter: filter}}}),
		}},
		{"exclude of a value set that includes a filtered one", []*valueSet{
			vs("http://gen.test/sub", compose{Include: []composeRule{{ValueSet: []string{"http://gen.test/inner"}}}}),
			vs("http://gen.test/inner", compose{Include: []composeRule{{System: system, Filter: filter}}}),
		}},
	}
	for _, c := range cases {
		g := &Generator{valueSets: map[string][]*valueSet{}, codeSystems: map[string][]*codeSystem{}}
		outer := vs("http://gen.test/outer", compose{Include: []composeRule{ab}, Exclude: []composeRule{{ValueSet: []string{"http://gen.test/sub"}}}})
		for _, v := range append(c.sets, outer) {
			g.valueSets[v.URL] = []*valueSet{v}
		}
		if got := g.expandAll(outer.URL); len(got) > 0 {
			t.Errorf("%s: the outer value set keeps %+v, which the exclude may remove", c.name, got)
		}
	}
	// Un exclude directo con filter quita su system (hallazgo 4 de Fable).
	g := &Generator{valueSets: map[string][]*valueSet{}, codeSystems: map[string][]*codeSystem{}}
	direct := vs("http://gen.test/outer", compose{Include: []composeRule{ab}, Exclude: []composeRule{{System: system, Filter: filter}}})
	g.valueSets[direct.URL] = []*valueSet{direct}
	if got := g.expandAll(direct.URL); len(got) > 0 {
		t.Errorf("a filtered exclude keeps %+v", got)
	}
	// Control: un exclude de un valueSet que gen expande del todo quita solo
	// sus códigos.
	g = &Generator{valueSets: map[string][]*valueSet{}, codeSystems: map[string][]*codeSystem{}}
	for _, v := range []*valueSet{
		vs("http://gen.test/sub", compose{Include: []composeRule{{System: system, Concept: []composeConcept{{Code: "a"}}}}}),
		vs("http://gen.test/outer", compose{Include: []composeRule{ab}, Exclude: []composeRule{{ValueSet: []string{"http://gen.test/sub"}}}}),
	} {
		g.valueSets[v.URL] = []*valueSet{v}
	}
	if got := g.expandAll("http://gen.test/outer"); len(got) != 1 || got[0].code != "b" {
		t.Errorf("a complete exclude removes only its codes: got %+v, want b", got)
	}
}

// TestBindingVersionFallbackIsRecorded (plan 001d §2.1): un binding que pide
// un ValueSet en una versión no cargada se resuelve con la cargada, y la
// sustitución queda registrada, como la de un include. En R4 y R4B el core
// pide v3-NullFlavor en la versión del core, y hl7.terminology 7.4.0 trae la
// 3.0.0. Hallazgo 3 de Codex en la ronda 1 del code review.
func TestBindingVersionFallbackIsRecorded(t *testing.T) {
	const vsURL = "http://gen.test/ValueSet/vs"
	sd := &structureDefinition{URL: "http://gen.test/StructureDefinition/T", Type: "T"}
	sd.Snapshot.Element = []element{{ID: "T.code", Path: "T.code"}}
	sd.Snapshot.Element[0].Binding = &struct {
		Strength string `json:"strength"`
		ValueSet string `json:"valueSet"`
	}{Strength: bindingRequired, ValueSet: vsURL + canonicalSep + "9.9"}
	g := &Generator{sds: map[string]*structureDefinition{sd.Type: sd}, valueSets: map[string][]*valueSet{vsURL: {{URL: vsURL, Version: "1.0"}}}}
	want := VersionFallback{From: sd.URL, System: vsURL, Wanted: "9.9", Used: "1.0"}
	if got := g.versionFallbacks(); len(got) != 1 || got[0] != want {
		t.Errorf("fallbacks = %+v, want [%+v]", got, want)
	}

	const nullFlavor = "http://terminology.hl7.org/ValueSet/v3-NullFlavor"
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		if p.FHIRVersion == "5.0.0" {
			continue // el core R5 no pide una versión de v3-NullFlavor que falte
		}
		g, err := loadCoreFresh(t, dir, p.Core)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range g.VersionFallbacks() {
			if f.System == nullFlavor && f.Wanted == p.FHIRVersion && f.Used == g.valueSetAt(nullFlavor, "").Version {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: the binding fallback %s|%s is not recorded", p.FHIRVersion, nullFlavor, p.FHIRVersion)
		}
	}
}

// TestNoDefinitionRepeatsInAPackage: dentro de un package ninguna
// StructureDefinition, ValueSet o CodeSystem repite URL y versión, así que el
// orden en que Load lee sus archivos no cambia qué definición gana; entre
// packages manda la precedencia declarada (TestLoadPrecedence). Es la
// propiedad del metamórfico del plan 001d §4 (hallazgo 7 de Fable, ronda 1).
func TestNoDefinitionRepeatsInAPackage(t *testing.T) {
	dir := packagesDir(t)
	files := map[string]bool{}
	for _, p := range readGenPackages(t) {
		files[p.Core] = true
		for _, f := range p.Terminology {
			files[f] = true
		}
	}
	for file := range files {
		seen := map[string]int{}
		packageEntries(t, filepath.Join(dir, file), "", func(raw []byte) {
			var r struct {
				ResourceType, URL, Version string
			}
			if json.Unmarshal(raw, &r) != nil || r.URL == "" {
				return
			}
			switch r.ResourceType {
			case resourceStructure, resourceValueSet, resourceCodeSystem:
				seen[r.ResourceType+" "+r.URL+canonicalSep+r.Version]++
			}
		})
		if len(seen) == 0 {
			t.Errorf("%s: no definitions read", file)
		}
		for k, n := range seen {
			if n > 1 {
				t.Errorf("%s: %s appears %d times", file, k, n)
			}
		}
	}
}

// TestExcludeOfAnotherVersionIsNoCycle (ADR-006): A|2 incluye a y b y excluye
// A|1, que enumera a. Dos versiones de una URL son definiciones distintas: la
// resta da b, no un ciclo que vacía la expansión (hallazgo 3 de Codex, ronda 2
// del code review).
func TestExcludeOfAnotherVersionIsNoCycle(t *testing.T) {
	const system, url = "http://gen.test/cs", "http://gen.test/A"
	v1 := &valueSet{URL: url, Version: "1", Compose: &compose{Include: []composeRule{{System: system, Concept: []composeConcept{{Code: "a"}}}}}}
	v2 := &valueSet{URL: url, Version: "2", Compose: &compose{
		Include: []composeRule{{System: system, Concept: []composeConcept{{Code: "a"}, {Code: "b"}}}},
		Exclude: []composeRule{{ValueSet: []string{url + canonicalSep + "1"}}},
	}}
	g := &Generator{valueSets: map[string][]*valueSet{url: {v1, v2}}, codeSystems: map[string][]*codeSystem{}}
	if got := g.expandAll(url); len(got) != 1 || got[0].code != "b" {
		t.Errorf("A|2 = %+v, want b", got)
	}
	// Un ciclo real (A|2 se excluye a sí misma) sigue sin expandirse.
	v2.Compose.Exclude = []composeRule{{ValueSet: []string{url + canonicalSep + "2"}}}
	g = &Generator{valueSets: map[string][]*valueSet{url: {v1, v2}}, codeSystems: map[string][]*codeSystem{}}
	if got := g.expandAll(url); len(got) != 0 {
		t.Errorf("a value set that excludes itself = %+v, want nothing", got)
	}
}

// TestFallbackOfANonWinningVersionIsRecorded: A|1 y A|2 están cargadas; solo
// A|1, que no gana, pide un CodeSystem en una versión ausente. Un binding a
// A|1 la usa, así que la sustitución queda registrada (hallazgo 4 de Codex,
// ronda 2 del code review).
func TestFallbackOfANonWinningVersionIsRecorded(t *testing.T) {
	const url, cs = "http://gen.test/A", "http://gen.test/cs"
	v1 := &valueSet{URL: url, Version: "1", Compose: &compose{Include: []composeRule{{System: cs, Version: "9", Concept: []composeConcept{{Code: "a"}}}}}}
	v2 := &valueSet{URL: url, Version: "2", Compose: &compose{Include: []composeRule{{System: cs, Concept: []composeConcept{{Code: "a"}}}}}}
	g := &Generator{valueSets: map[string][]*valueSet{url: {v1, v2}}, codeSystems: map[string][]*codeSystem{cs: {{URL: cs, Version: "1"}}}}
	want := VersionFallback{From: url + canonicalSep + "1", System: cs, Wanted: "9", Used: "1"}
	if got := g.versionFallbacks(); len(got) != 1 || got[0] != want {
		t.Errorf("fallbacks = %+v, want [%+v]", got, want)
	}
}
