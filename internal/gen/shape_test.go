package gen

// Tests de C10 del plan 001d. ele-1 (element.html, «All FHIR elements must
// have a @value or children») prohíbe un objeto solo con Element.id, que es
// lo que deja el corte de profundidad. Narrative.div tiene min 1
// (narrative.html): una Narrative generada lleva su div.

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestNoObjectOnlyWithID: ningún objeto de un recurso generado queda vacío o
// solo con id, en las tres versiones.
func TestNoObjectOnlyWithID(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			bad := 0
			var walk func(string, any)
			walk = func(loc string, v any) {
				switch x := v.(type) {
				case map[string]any:
					if _, resource := x[keyResourceType]; !resource {
						if _, hasID := x[keyID]; len(x) == 0 || (len(x) == 1 && hasID) {
							if bad++; bad <= 5 {
								t.Errorf("%s: object with no child but id", loc)
							}
						}
					}
					for k, c := range x {
						walk(loc+"."+k, c)
					}
				case []any:
					for i, c := range x {
						walk(loc+"["+strconv.Itoa(i)+"]", c)
					}
				}
			}
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					walk(in.Name, in.Resource)
				}
			}
			if bad > 0 {
				t.Errorf("%d objects with no child but id", bad)
			}
		})
	}
}

// TestNarrativeHasDiv: cada Narrative que gen escribe lleva div, y el div es
// un div de XHTML con su namespace (narrative.html). Las rutas de tipo
// Narrative se toman de las definiciones de cada recurso.
func TestNarrativeHasDiv(t *testing.T) {
	dir := packagesDir(t)
	index := regexp.MustCompile(`\[[0-9]+\]`)
	xhtml := regexp.MustCompile(`^<div xmlns="http://www\.w3\.org/1999/xhtml">[^<]*\S[^<]*</div>$`)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			seen := 0
			for _, rt := range g.ResourceTypes() {
				narrative := map[string]bool{}
				for _, e := range g.sds[rt].Snapshot.Element {
					for _, ty := range e.Type {
						if ty.Code == "Narrative" {
							narrative[e.Path] = true
						}
					}
				}
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					written, div := map[string]bool{}, map[string]string{}
					for _, n := range in.Nodes {
						for loc := n.Location; ; {
							i := lastDot(loc)
							if i < 0 {
								break
							}
							parent := loc[:i]
							if narrative[index.ReplaceAllString(parent, "")] {
								written[parent] = true
								if loc[i+1:] == "div" && loc == n.Location {
									div[parent] = n.Value
								}
							}
							loc = parent
						}
					}
					for loc := range written {
						seen++
						if !xhtml.MatchString(div[loc]) {
							t.Errorf("%s %s: Narrative with div %q", in.Name, loc, div[loc])
						}
					}
				}
			}
			if seen == 0 {
				t.Error("no Narrative written")
			}
			t.Logf("%d Narratives checked", seen)
		})
	}
}

func lastDot(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '.' {
			return i
		}
	}
	return -1
}

// TestListsDoNotRepeatCodes (C11): ninguna lista repite un código. Se
// comparan los codings de un mismo elemento, los ítems de una lista de
// CodeableConcept y los code que se repiten (Meta_RES_Security_Duplicate del
// validador; plan 001b H6).
func TestListsDoNotRepeatCodes(t *testing.T) {
	dir := packagesDir(t)
	codingList := regexp.MustCompile(`^(.*)\[[0-9]+\]$`)
	// Los ítems de una lista de CodeableConcept se comparan por su primer
	// coding: el coding[1] de un ítem puede ser el coding[0] de otro.
	conceptList := regexp.MustCompile(`^(.*)\[[0-9]+\]\.` + keyCoding + `\[0\]$`)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			lists := 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					at := map[string]Node{}
					for _, n := range in.Nodes {
						at[n.Location] = n
					}
					seen := map[string]map[string]string{} // lista → código → ubicación
					add := func(list, code, loc string) {
						if seen[list] == nil {
							seen[list] = map[string]string{}
							lists++
						}
						if other, dup := seen[list][code]; dup {
							t.Errorf("%s: %s repeats %s (%s and %s)", in.Name, list, code, other, loc)
						}
						seen[list][code] = loc
					}
					for _, n := range in.Nodes {
						if n.Type != typeCode {
							continue
						}
						base, isCoding := strings.CutSuffix(n.Location, "."+keyCode)
						if sys, ok := at[base+"."+keySystem]; isCoding && ok {
							if _, quantity := at[base+"."+keyValue]; quantity {
								continue
							}
							code := sys.Value + "|" + n.Value
							if m := codingList.FindStringSubmatch(base); m != nil {
								add(m[1], code, n.Location)
							}
							if m := conceptList.FindStringSubmatch(base); m != nil {
								add(m[1], code, n.Location)
							}
							continue
						}
						if m := codingList.FindStringSubmatch(n.Location); m != nil {
							add(m[1], n.Value, n.Location)
						}
					}
				}
			}
			if lists == 0 {
				t.Error("no list of codes checked")
			}
		})
	}
}

// TestContainedHaveTheirMandatoryElements (C12): cada recurso contenido de
// la variante de formas lleva los elementos de primer nivel con min ≥ 1 de
// su StructureDefinition, su id, y una referencia «#id» que lo apunta
// (references.html, contained: dom-3). No lleva meta (dom-4 y dom-5).
func TestContainedHaveTheirMandatoryElements(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			checked, withMandatory := 0, 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					contained, _ := in.Resource[keyContained].([]any)
					if len(contained) == 0 {
						continue
					}
					raw := string(in.JSON())
					for _, c := range contained {
						res := c.(map[string]any)
						typ, _ := res[keyResourceType].(string)
						id, _ := res[keyID].(string)
						checked++
						if id == "" || !strings.Contains(raw, `"#`+id+`"`) {
							t.Errorf("%s: contained %s %q is not referenced as #id", in.Name, typ, id)
						}
						if _, meta := res["meta"]; meta {
							t.Errorf("%s: contained %s has meta", in.Name, typ)
						}
						sd := g.sds[typ]
						if sd == nil {
							t.Fatalf("%s: contained of unknown type %q", in.Name, typ)
						}
						mandatory := 0
						for _, e := range sd.Snapshot.Element {
							if e.Min < 1 || e.SliceName != "" || strings.Count(e.Path, ".") != 1 {
								continue
							}
							mandatory++
							name := e.name()
							found := false
							for k := range res {
								if k == name || (strings.HasSuffix(name, "[x]") && strings.HasPrefix(k, strings.TrimSuffix(name, "[x]"))) {
									found = true
								}
							}
							if !found {
								t.Errorf("%s: contained %s lacks %s (min %d)", in.Name, typ, e.Path, e.Min)
							}
						}
						if mandatory > 0 {
							withMandatory++
						}
					}
				}
			}
			if checked == 0 || withMandatory == 0 {
				t.Errorf("%d contained checked, %d with mandatory elements: both must be exercised", checked, withMandatory)
			}
			t.Logf("%d contained checked, %d with mandatory elements", checked, withMandatory)
		})
	}
}

// TestMandatoryChildrenWritten: todo objeto que gen escribe lleva sus hijos
// con min ≥ 1 (profiling.html, cardinalidad; Validation_VAL_Profile_Minimum
// del validador). Recorre el JSON junto a la definición del recurso y de cada
// tipo. Cuenta aparte los obligatorios que gen no sabe construir (extensiones,
// recursos embebidos), sin fallar por ellos.
func TestMandatoryChildrenWritten(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			b := &builder{g: g}
			missing, skipped := 0, 0
			var check func(name string, sd *structureDefinition, path string, obj map[string]any, loc string)
			check = func(name string, sd *structureDefinition, path string, obj map[string]any, loc string) {
				for _, e := range sd.children(path) {
					key, typ := e.name(), ""
					var val any
					if strings.HasSuffix(key, "[x]") {
						prefix := strings.TrimSuffix(key, "[x]")
						for k, v := range obj {
							if strings.HasPrefix(k, prefix) && len(k) > len(prefix) && k[len(prefix)] >= 'A' && k[len(prefix)] <= 'Z' {
								key, val = k, v
								for _, ty := range e.Type {
									if strings.EqualFold(ty.Code, k[len(prefix):]) {
										typ = ty.Code
									}
								}
							}
						}
					} else {
						val = obj[key]
						if len(e.Type) > 0 {
							typ = e.Type[0].Code
						}
					}
					if val == nil {
						if e.Min >= 1 {
							if skippedEverywhere[e.name()] || len(b.buildable(e)) == 0 && e.ContentReference == "" {
								skipped++
							} else if missing++; missing <= 10 {
								t.Errorf("%s %s: lacks %s (min %d)", name, loc, e.Path, e.Min)
							}
						}
						continue
					}
					items := []any{val}
					if list, ok := val.([]any); ok {
						items = list
					}
					for i, it := range items {
						child, ok := it.(map[string]any)
						if !ok {
							continue
						}
						at := loc + "." + key + "[" + strconv.Itoa(i) + "]"
						switch {
						case e.ContentReference != "":
							check(name, sd, e.contentPath(), child, at)
						case typ == typeBackbone || typ == typeElement:
							check(name, sd, e.Path, child, at)
						default:
							if tsd, ok := g.sds[fhirType(elementType{Code: typ})]; ok && tsd.Kind != kindResource {
								check(name, tsd, tsd.Type, child, at)
							}
						}
					}
				}
			}
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					check(in.Name, g.sds[rt], rt, in.Resource, rt)
					contained, _ := in.Resource[keyContained].([]any)
					for k, c := range contained {
						res := c.(map[string]any)
						typ := res[keyResourceType].(string)
						check(in.Name, g.sds[typ], typ, res, rt+".contained["+strconv.Itoa(k)+"]")
					}
				}
			}
			if missing > 0 {
				t.Errorf("%d mandatory children missing", missing)
			}
			t.Logf("%d mandatory children gen does not build", skipped)
		})
	}
}

// TestContainedOnlyWhereDefined (C12): gen escribe contained, y referencias
// locales «#id», solo en recursos cuya StructureDefinition define
// <tipo>.contained (DomainResource, resource.html §2.36; Bundle y Parameters
// derivan de Resource y no lo tienen). El snapshot se lee del package, sin gen.
func TestContainedOnlyWhereDefined(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			defines := map[string]bool{} // tipo → define <tipo>.contained
			packageEntries(t, filepath.Join(dir, p.Core), "StructureDefinition-", func(raw []byte) {
				for _, e := range rawSnapshot(t, raw) {
					if typ, ok := strings.CutSuffix(e.Path, "."+keyContained); ok && !strings.Contains(typ, ".") {
						defines[typ] = true
					}
				}
			})
			checked, without := 0, 0
			for _, rt := range g.ResourceTypes() {
				defines := defines[rt]
				if !defines {
					without++
				}
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					raw := string(in.JSON())
					_, has := in.Resource[keyContained]
					if !defines && (has || strings.Contains(raw, `"#`+containedIDPfx)) {
						t.Errorf("%s: %s does not define contained, but gen writes it or a local reference", in.Name, rt)
					}
					if has {
						checked++
					}
				}
			}
			if without == 0 || checked == 0 {
				t.Fatalf("%d resource types without contained, %d instances with it: the test checks nothing", without, checked)
			}
		})
	}
}
