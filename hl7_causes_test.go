//go:build hl7

package searchindex_test

// El criterio de salida del plan 001d (§3.3) y su informe (C8). Las clases de
// error que el 001d elimina se buscan en testdata/hl7, uniendo cada ubicación
// con el nodo de gen que la produjo. TestHL7Causes cuenta lo que queda y lo
// compara con la corrida base del 001c-2.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gofhir/searchindex/internal/gen"
	"github.com/gofhir/searchindex/internal/hl7"
)

// forbiddenRule es una clase de error que el 001d elimina. when decide, con
// los nodos de gen o con la ubicación, si un error de la clase en esa
// ubicación es de los que el 001d promete quitar; nil: todos lo son.
type forbiddenRule struct {
	name string
	id   *regexp.Regexp
	when func(nodes nodeIndex, loc string) bool
	// onNodes: when mira los nodos de gen; una ubicación sin nodos no se
	// puede juzgar.
	onNodes bool
}

// forbiddenRules: plan 001d §3.3, en su orden.
var forbiddenRules = []forbiddenRule{
	{"C2 canonical on example.org", regexp.MustCompile(`^TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE$`), nil, false},
	{"C1 Resource.id grammar", regexp.MustCompile(`^Resource_RES_ID_Malformed_Chars$`), nil, false},
	{"C3 invented version on a real coding", regexp.MustCompile(`^(VALUESET_VALUE_MISMATCH|UNKNOWN_CODESYSTEM_VERSION|divergence:Unexpected internal condition - unsupported code system could be supported\? \(url = \{0\}\))$`), boundCoding, true},
	{"C5 display on a loaded code system", regexp.MustCompile(`^(Display_Name_for__.*|NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR)$`), boundCoding, true},
	{"C4 code missing in the loaded version", regexp.MustCompile(`^Unknown_Code_in_Version$`), nil, false},
	{"C6 R5 invalid display language", regexp.MustCompile(`^INVALID_DISPLAY_NAME$`), nil, false},
	{"C4/C6 code from a resolved expansion", regexp.MustCompile(`^Terminology_TX_NoValid_(16|1_CC)$`), boundCoding, true},
	{"C7 ContactPoint.use", regexp.MustCompile(`^UNABLE_TO_INFER_CODESYSTEM$`), contactPointUseCoded, true},
	{"C10 ele-1", regexp.MustCompile(`^http://hl7\.org/fhir/StructureDefinition/Element#ele-1$`), nil, false},
	{"C11 repeated security labels", regexp.MustCompile(`^Meta_RES_Security_Duplicate$`), nil, false},
	{"C12 contained minimum", regexp.MustCompile(`^Validation_VAL_Profile_Minimum$`), func(_ nodeIndex, loc string) bool {
		return strings.Contains(loc, ".contained[")
	}, false},
}

// nodeIndex son los nodos de una instancia por ubicación, y el tipo FHIR de
// cada ubicación.
type nodeIndex struct {
	nodes  map[string]gen.Node
	typeOf func(loc string) string
}

func indexNodes(in generatedInstance) nodeIndex {
	ix := nodeIndex{nodes: make(map[string]gen.Node, len(in.Nodes)), typeOf: in.typeOf}
	for _, n := range in.Nodes {
		ix.nodes[n.Location] = n
	}
	return ix
}

// under: los nodos en loc o debajo.
func (ix nodeIndex) under(loc string) []gen.Node {
	var out []gen.Node
	for l, n := range ix.nodes {
		if l == loc || strings.HasPrefix(l, loc+".") || strings.HasPrefix(l, loc+"[") {
			out = append(out, n)
		}
	}
	return out
}

// codesAt: los nodos que juzgan un error en loc, y si loc se puede juzgar.
// Una hoja de un Coding (el tipo del padre sale de las StructureDefinition,
// no de la ruta) se juzga por el code de ese Coding; cualquier otra hoja, por
// sí misma; fuera de una hoja (un CodeableConcept, un Coding), cuentan sus
// descendientes. Leer el padre de la ruta confundía un Coding con cualquier
// elemento con una hoja code, system o version (rondas 2 y 3 del code
// review: Observation.code, ConceptMap.group.element.code,
// ContactPoint.system, compose.include.version).
func (ix nodeIndex) codesAt(loc string) (nodes []gen.Node, judged bool) {
	n, leaf := ix.nodes[loc]
	if !leaf {
		nodes = ix.under(loc)
		return nodes, len(nodes) > 0
	}
	if i := strings.LastIndexByte(loc, '.'); i > 0 && ix.typeOf(loc[:i]) == codingType {
		if c, ok := ix.nodes[loc[:i]+".code"]; ok {
			return []gen.Node{c}, true
		}
		// Un Coding sin code (los bordes de la ADR-001) no se puede juzgar
		// por su código: sale como sin juzgar, no en silencio (Fable, ronda 4).
		return nil, false
	}
	return []gen.Node{n}, true
}

// codingType es el tipo FHIR Coding (datatypes.html#Coding).
const codingType = "Coding"

func judgedAt(ix nodeIndex, loc string) bool {
	_, judged := ix.codesAt(loc)
	return judged
}

// boundCoding: el coding (o el code) de la ubicación tiene un código que gen
// tomó de la expansión de su binding (§3.3: «un nodo cuyo código»). Un coding
// sin code (los bordes de la ADR-001 en _edges) o con el code de relleno no
// cuenta, aunque su system salga del binding; un borde con un código real sí.
// C3, C4 y C5 se juzgan así, por el código y no por la marca del display: un
// display de relleno sobre un código real también cuenta (hallazgo 2 de
// Fable, ronda 1 del code review).
func boundCoding(ix nodeIndex, loc string) bool {
	nodes, _ := ix.codesAt(loc)
	for _, n := range nodes {
		if n.FromBinding && n.Binding != "" && n.Type == "code" {
			return true
		}
	}
	return false
}

// contactPointUse es el binding de ContactPoint.use, igual en R4, R4B y R5.
const contactPointUse = "http://hl7.org/fhir/ValueSet/contact-point-use"

// contactPointUseCoded: C7 (§3.3) promete el use del borde de ContactPoint,
// salga o no su valor del binding: un use inventado también cuenta
// (hallazgo 2 de Fable, ronda 1 del code review).
func contactPointUseCoded(ix nodeIndex, loc string) bool {
	n, ok := ix.nodes[loc]
	return ok && n.Edge == gen.EdgeContactPointNoValue && strings.HasSuffix(loc, ".use")
}

// forbiddenIn: las violaciones del §3.3 en las líneas de una versión, y los
// errores de una clase condicional cuya ubicación no lleva a ningún nodo (no
// se pueden juzgar).
func forbiddenIn(ins []generatedInstance, lines map[string]hl7.Line) (hits map[string][]string, unjudged []string) {
	hits = map[string][]string{}
	byKey := make(map[string]generatedInstance, len(ins))
	for _, in := range ins {
		byKey[in.key()] = in
	}
	for key, l := range lines {
		var ix *nodeIndex
		for _, e := range l.Errors {
			for _, r := range forbiddenRules {
				if !r.id.MatchString(e.ID) {
					continue
				}
				for _, loc := range e.At {
					if r.when == nil {
						hits[r.name] = append(hits[r.name], key+" "+loc)
						continue
					}
					if ix == nil {
						x := indexNodes(byKey[key])
						ix = &x
					}
					switch {
					case r.onNodes && !judgedAt(*ix, loc):
						unjudged = append(unjudged, fmt.Sprintf("%s %s at %s", key, e.ID, loc))
					case r.when(*ix, loc):
						hits[r.name] = append(hits[r.name], key+" "+loc)
					}
				}
			}
		}
	}
	return hits, unjudged
}

// checkForbidden (plan 001d §3.3): ninguna instancia tiene un error de las
// clases que el 001d elimina. Lo llama TestHL7Verdicts, también sin Java.
func checkForbidden(t *testing.T, v version, ins []generatedInstance, lines map[string]hl7.Line) {
	t.Helper()
	hits, unjudged := forbiddenIn(ins, lines)
	for _, r := range forbiddenRules {
		if h := hits[r.name]; len(h) > 0 {
			sort.Strings(h)
			t.Errorf("%s: %d errors of %q, e.g. %v", v.name, len(h), r.name, h[:min(3, len(h))])
		}
	}
	if len(unjudged) > 0 {
		sort.Strings(unjudged)
		t.Errorf("%s: %d errors whose location leads to no gen node, e.g. %v", v.name, len(unjudged), unjudged[:min(3, len(unjudged))])
	}
}

// TestForbiddenRulesJudgeLocations: las reglas condicionales con nodos
// escritos a mano (un coding del binding, uno de relleno y un display de un
// CodeSystem), para que una regla que acepta todo o nada no pase en
// silencio.
func TestForbiddenRulesJudgeLocations(t *testing.T) {
	ins := []generatedInstance{{resourceType: "Basic", Instance: gen.Instance{Name: "Basic", Nodes: []gen.Node{
		{Location: "Basic.code.coding[0].system", Type: "uri", FromBinding: true, Binding: "http://x/vs"},
		{Location: "Basic.code.coding[0].code", Type: "code", FromBinding: true, Binding: "http://x/vs"},
		{Location: "Basic.code.coding[0].version", Type: "string"},
		{Location: "Basic.edge.coding[0].system", Type: "uri", FromBinding: true, Binding: "http://x/vs", Edge: "coding-no-code"},
		{Location: "Basic.telecom[0].use", Type: "code", FromBinding: true, Binding: contactPointUse + "|4.0.1", Edge: "contactpoint-no-value"},
		{Location: "Basic.code.coding[0].display", DisplayOf: "http://x/cs|1"},
		{Location: "Basic.code.coding[1].system"},
		{Location: "Basic.code.coding[1].code"},
		{Location: "Basic.code.coding[1].version"},
		{Location: "Basic.real.coding[0].code", Type: "code", FromBinding: true, Binding: "http://x/vs"},
		{Location: "Basic.real.coding[0].display"},
		{Location: "Basic.telecom[1].use", Type: "code", Edge: "contactpoint-no-value"},
		{Location: "Basic.telecom[2].system", Type: "code", Edge: "contactpoint-no-value"},
		{Location: "Basic.obs.status", Type: "code", FromBinding: true, Binding: "http://x/status"},
		{Location: "Basic.obs.code.coding[0].system", Type: "uri"},
		{Location: "Basic.obs.code.coding[0].code", Type: "code"},
		{Location: "Basic.map.code", Type: "code"},
		{Location: "Basic.qty.system", Type: "uri"},
		{Location: "Basic.qty.code", Type: "code", FromBinding: true, Binding: "http://x/units"},
		{Location: "Basic.cp[0].system", Type: "code"},
		{Location: "Basic.cp[0].use", Type: "code", FromBinding: true, Binding: "http://x/use"},
		{Location: "Basic.compose.include[0].version", Type: "string"},
		{Location: "Basic.compose.include[0].concept[0].designation[0].language", Type: "code", FromBinding: true, Binding: "http://x/lang"},
		{Location: "Basic.map.target[0].equivalence", Type: "code", FromBinding: true, Binding: "http://x/equivalence"},
		{Location: "Basic.identifier[0].use", Type: "code", FromBinding: true, Binding: "http://x/identifier-use"},
		{Location: "Basic.edgecode.coding[0].code", Type: "code", FromBinding: true, Binding: "http://x/vs", Edge: "edge-with-a-code"},
	}},
		// Los tipos de las ubicaciones del recurso a mano: qué padres son un
		// Coding (lo demás no lo es).
		typeOf: func(loc string) string {
			switch loc {
			case "Basic.code.coding[0]", "Basic.code.coding[1]", "Basic.edge.coding[0]", "Basic.real.coding[0]",
				"Basic.obs.code.coding[0]", "Basic.edgecode.coding[0]":
				return codingType
			}
			return ""
		}}}
	line := func(id string, at ...string) map[string]hl7.Line {
		return map[string]hl7.Line{"Basic/Basic": {Key: "Basic/Basic", Errors: []hl7.ErrorAt{{ID: id, At: at}}}}
	}
	cases := []struct {
		name     string
		lines    map[string]hl7.Line
		rule     string
		unjudged int
	}{
		{"version on the bound coding", line("UNKNOWN_CODESYSTEM_VERSION", "Basic.code.coding[0].version"), "C3 invented version on a real coding", 0},
		{"version on the filler coding", line("UNKNOWN_CODESYSTEM_VERSION", "Basic.code.coding[1].version"), "", 0},
		{"leaf of a coding without code", line("UNKNOWN_CODESYSTEM_VERSION", "Basic.edge.coding[0].system"), "", 1},
		{"display of a concept", line("Display_Name_for__should_be_one_of__instead_of", "Basic.code.coding[0].display"), "C5 display on a loaded code system", 0},
		{"display of a filler", line("NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR", "Basic.code.coding[1]"), "", 0},
		{"filler display on a real code", line("Display_Name_for__should_be_one_of__instead_of", "Basic.real.coding[0].display"), "C5 display on a loaded code system", 0},
		{"no node there", line("Terminology_TX_NoValid_16", "Basic.other"), "", 1},
		{"edge coding without code", line("Terminology_TX_NoValid_1_CC", "Basic.edge"), "", 0},
		{"filler code", line("Terminology_TX_NoValid_1_CC", "Basic.code.coding[1]"), "", 0},
		{"bound code", line("Terminology_TX_NoValid_1_CC", "Basic.code"), "C4/C6 code from a resolved expansion", 0},
		{"infer outside ContactPoint.use", line("UNABLE_TO_INFER_CODESYSTEM", "Basic.code.coding[0]"), "", 0},
		{"infer on ContactPoint.use", line("UNABLE_TO_INFER_CODESYSTEM", "Basic.telecom[0].use"), "C7 ContactPoint.use", 0},
		{"infer on an invented ContactPoint.use", line("UNABLE_TO_INFER_CODESYSTEM", "Basic.telecom[1].use"), "C7 ContactPoint.use", 0},
		{"infer on another ContactPoint leaf", line("UNABLE_TO_INFER_CODESYSTEM", "Basic.telecom[2].system"), "", 0},
		{"infer on a use outside ContactPoint", line("UNABLE_TO_INFER_CODESYSTEM", "Basic.identifier[0].use"), "", 0},
		{"filler coding in an element named code", line("Terminology_TX_NoValid_16", "Basic.obs.code"), "", 0},
		{"filler code leaf in an element named code", line("Terminology_TX_NoValid_16", "Basic.obs.code.coding[0].code"), "", 0},
		{"primitive code beside a bound sibling", line("Terminology_TX_NoValid_16", "Basic.map.code"), "", 0},
		{"Quantity system beside a bound code", line("Terminology_TX_NoValid_16", "Basic.qty.system"), "", 0},
		// Los casos de Fable en la ronda 3: hojas que no son de un Coding.
		{"filler system beside a bound use", line("Terminology_TX_NoValid_16", "Basic.cp[0].system"), "", 0},
		{"version of a compose include", line("UNKNOWN_CODESYSTEM_VERSION", "Basic.compose.include[0].version"), "", 0},
		{"edge with a bound code", line("Terminology_TX_NoValid_16", "Basic.edgecode"), "C4/C6 code from a resolved expansion", 0},
		{"always forbidden", line("TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE", "Basic.other"), "C2 canonical on example.org", 0},
		{"minimum outside contained", line("Validation_VAL_Profile_Minimum", "Basic.code"), "", 0},
		{"minimum inside contained", line("Validation_VAL_Profile_Minimum", "Basic.contained[0]"), "C12 contained minimum", 0},
	}
	for _, c := range cases {
		hits, unjudged := forbiddenIn(ins, c.lines)
		total := 0
		for _, h := range hits {
			total += len(h)
		}
		switch {
		case c.rule == "" && total > 0:
			t.Errorf("%s: forbidden %v", c.name, hits)
		case c.rule != "" && (total != 1 || len(hits[c.rule]) != 1):
			t.Errorf("%s: hits %v, want one of %q", c.name, hits, c.rule)
		case len(unjudged) != c.unjudged:
			t.Errorf("%s: %d unjudged, want %d", c.name, len(unjudged), c.unjudged)
		}
	}
}

// baselineCommit: la corrida de veredictos del 001c-2, contra la que C8 y el
// §3.4 comparan.
const baselineCommit = "00e798e"

// baselineLine: lo que C8 lee de un veredicto de la corrida base, que tiene
// el formato anterior (identidades sin ubicaciones).
type baselineLine struct {
	Key   string    `json:"key"`
	Hash  string    `json:"hash"`
	Class hl7.Class `json:"class"`
}

func readBaseline(t *testing.T, v version) (hl7.Header, map[string]baselineLine) {
	t.Helper()
	out, err := exec.Command("git", "show", baselineCommit+":"+filepath.ToSlash(verdictsPath(v))).Output()
	if err != nil {
		t.Fatalf("git show %s: %v (TestHL7Causes needs the repository history)", baselineCommit, err)
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 1<<16), 1<<24)
	var h hl7.Header
	lines := map[string]baselineLine{}
	for n := 0; sc.Scan(); n++ {
		if n == 0 {
			var w struct{ Header hl7.Header }
			if err := json.Unmarshal(sc.Bytes(), &w); err != nil {
				t.Fatal(err)
			}
			h = w.Header
			continue
		}
		var l baselineLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		lines[l.Key] = l
	}
	return h, lines
}

// TestHL7Causes (C8, make hl7-causes): por versión, las causas que quedan
// (identidad y ruta sin índices, contadas por clave Tipo/Variante), las
// transiciones de clase por clave respecto de la corrida base, la
// proyección (las claves base cuyos errores eran todos de clases del §3.3) y
// el criterio §3.4: ninguna clave queda sin veredicto si en la base lo
// tenía. Las cifras van a make evidence por t.Logf.
func TestHL7Causes(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Fatal("SEARCHINDEX_PACKAGES not set: run make hl7-causes")
	}
	index := regexp.MustCompile(`\[[0-9]+\]`)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			h, lines, err := hl7.ReadVerdicts(verdictsPath(v))
			if err != nil {
				t.Fatalf("%v (run make hl7)", err)
			}
			bh, base := readBaseline(t, v)
			if bh.Jar != h.Jar || bh.Env != h.Env || bh.Packages != h.Packages {
				t.Fatalf("the baseline was judged in another environment: jar %s/%s, env %s/%s", bh.Jar, h.Jar, bh.Env, h.Env)
			}
			// Las causas: identidad y ruta sin índices, por clave.
			causes := map[string]map[string]bool{}
			for key, l := range lines {
				for _, e := range l.Errors {
					for _, loc := range e.At {
						c := e.ID + " @ " + index.ReplaceAllString(loc, "")
						if causes[c] == nil {
							causes[c] = map[string]bool{}
						}
						causes[c][key] = true
					}
				}
			}
			type cause struct {
				name string
				keys int
			}
			var cs []cause
			for c, ks := range causes {
				cs = append(cs, cause{c, len(ks)})
			}
			sort.Slice(cs, func(i, j int) bool {
				if cs[i].keys != cs[j].keys {
					return cs[i].keys > cs[j].keys
				}
				return cs[i].name < cs[j].name
			})
			for _, c := range cs[:min(40, len(cs))] {
				t.Logf("%s cause: %4d keys  %s", v.name, c.keys, c.name)
			}
			// Transiciones de clase y el criterio §3.4.
			trans := map[string]int{}
			var newNoVerdict []string
			for key, l := range lines {
				b, ok := base[key]
				from := "new key"
				if ok {
					from = string(b.Class)
				}
				trans[from+" -> "+string(l.Class)]++
				// Una excepción que explica una divergencia declarada (ADR-004)
				// es un defecto del validador, no una pérdida de gen.
				if l.Class == hl7.ClassNoVerdict && !l.Incomplete && (!ok || b.Class != hl7.ClassNoVerdict) {
					newNoVerdict = append(newNoVerdict, key)
				}
			}
			for key, b := range base {
				if _, ok := lines[key]; !ok {
					trans[string(b.Class)+" -> gone"]++
				}
			}
			var ts []string
			for k, n := range trans {
				ts = append(ts, fmt.Sprintf("%s %d", k, n))
			}
			sort.Strings(ts)
			t.Logf("%s transitions from %s: %s", v.name, baselineCommit, strings.Join(ts, ", "))
			if len(newNoVerdict) > 0 {
				sort.Strings(newNoVerdict)
				t.Errorf("%s: %d keys without verdict that had one in %s (plan §3.4), e.g. %v", v.name, len(newNoVerdict), baselineCommit, newNoVerdict[:min(5, len(newNoVerdict))])
			}
			projectBaseline(t, v, h, base, lines)
		})
	}
}

// projectBaseline: la proyección del plan §1.1, recalculada. Una clave base
// inválida cuyos errores (leídos de la caché, por su hash y su ambiente)
// eran todos de clases del §3.3 queda proyectada como válida; se compara con
// lo que la corrida real dio. Las reglas condicionales se aplican por clase,
// porque los nodos de la corrida base ya no existen.
func projectBaseline(t *testing.T, v version, h hl7.Header, base map[string]baselineLine, lines map[string]hl7.Line) {
	t.Helper()
	cacheDir := filepath.Join(".cache", "hl7")
	jarID, err := hl7.JarID(filepath.Join(cacheDir, "validator_cli.jar"))
	if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.Abs(filepath.Join(cacheDir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := hl7.OpenCache(hl7.CachePath(cacheDir, jarID, h.FHIRVersion, home), nil)
	if err != nil {
		t.Fatal(err)
	}
	valid, projected, confirmed, missing := 0, 0, 0, 0
	for key, b := range base {
		if b.Class == hl7.ClassValid {
			valid++
			continue
		}
		if b.Class != hl7.ClassInvalid {
			continue
		}
		issues, _, ok := c.Recorded(h.Packages, b.Hash)
		if !ok {
			missing++
			continue
		}
		removed := true
		for _, i := range issues {
			if i.Severity != "error" && i.Severity != "fatal" {
				continue
			}
			id := hl7.Identity(i)
			match := false
			for _, r := range forbiddenRules {
				match = match || r.id.MatchString(id) || r.id.MatchString("divergence:"+id)
			}
			removed = removed && match
		}
		if removed {
			projected++
			if l, ok := lines[key]; ok && l.Class == hl7.ClassValid {
				confirmed++
			}
		}
	}
	if missing > 0 {
		t.Errorf("%s: %d baseline verdicts are not in the cache: the projection would be partial", v.name, missing)
	}
	now := 0
	for _, l := range lines {
		if l.Class == hl7.ClassValid {
			now++
		}
	}
	t.Logf("%s projection: %d valid in %s, %d projected by class to become valid, %d of them valid now; %d valid of %d now",
		v.name, valid, baselineCommit, projected, confirmed, now, len(lines))
}
