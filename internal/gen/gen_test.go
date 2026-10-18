package gen

import (
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const regexExtension = "http://hl7.org/fhir/StructureDefinition/regex"

// TestPrimitiveValuesMatchRegex verifica la ADR-003: cada valor del catálogo
// de primitivos cumple la expresión regular que la StructureDefinition del
// tipo declara en <tipo>.value (extensión structuredefinition-regex), en R4,
// R4B y R5.
func TestPrimitiveValuesMatchRegex(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	for _, pkg := range corePackages {
		t.Run(pkg, func(t *testing.T) {
			g, err := Load(filepath.Join(dir, pkg))
			if err != nil {
				t.Fatal(err)
			}
			var checked int
			for key, sd := range g.sds {
				if key != sd.Type || sd.Kind != "primitive-type" {
					continue
				}
				v, ok := primitive(sd.Type, "Resource.element[0]")
				if !ok {
					continue
				}
				re := valueRegex(sd)
				if re == "" {
					continue
				}
				rx, err := regexp.Compile("^(?:" + re + ")$")
				if err != nil {
					t.Logf("%s: regex not supported by Go regexp: %v", sd.Type, err)
					continue
				}
				checked++
				if s := stringOf(v); !rx.MatchString(s) {
					t.Errorf("%s: %q does not match %s", sd.Type, s, re)
				}
			}
			if checked < 10 {
				t.Errorf("only %d primitive types checked", checked)
			}
		})
	}
}

func valueRegex(sd *structureDefinition) string {
	for _, e := range sd.Snapshot.Element {
		if e.Path != sd.Type+".value" {
			continue
		}
		for _, ty := range e.Type {
			for _, x := range ty.Extension {
				if x.URL == regexExtension {
					return x.ValueString
				}
			}
		}
	}
	return ""
}

// stringOf: el valor como se escribe en JSON, que es lo que la regex valida.
func stringOf(v any) string { return fmt.Sprint(v) }

// TestNodesResolve: cada nodo de cada instancia existe en el recurso, en su
// ubicación y con su valor. Sin esto, una ubicación mal registrada que quede
// dentro del elemento correcto pasa los oráculos de procedencia (mutación G2
// del plan 001b).
func TestNodesResolve(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	for _, pkg := range corePackages {
		t.Run(pkg, func(t *testing.T) {
			g, err := Load(filepath.Join(dir, pkg))
			if err != nil {
				t.Fatal(err)
			}
			var nodes int
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{ReferenceTypes: []string{"Patient", "Group"}})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					for _, n := range in.Nodes {
						nodes++
						v, ok := lookup(in.Resource, n.Location)
						if !ok {
							t.Fatalf("%s: node %s not found in the resource", in.Name, n.Location)
						}
						if got := fmt.Sprint(v); got != n.Value {
							t.Fatalf("%s: node %s has %q in the resource, the node says %q", in.Name, n.Location, got, n.Value)
						}
					}
				}
			}
			if nodes == 0 {
				t.Fatal("no nodes checked")
			}
		})
	}
}

var step = regexp.MustCompile(`^([A-Za-z0-9_]+)(?:\[(\d+)\])?$`)

// lookup sigue una ubicación ("Patient.name[0].given[1]") en el recurso.
func lookup(res map[string]any, loc string) (any, bool) {
	parts := strings.Split(loc, ".")
	var cur any = res
	for _, p := range parts[1:] { // parts[0] es el tipo de recurso
		m := step.FindStringSubmatch(p)
		obj, ok := cur.(map[string]any)
		if m == nil || !ok {
			return nil, false
		}
		cur, ok = obj[m[1]]
		if !ok {
			return nil, false
		}
		if m[2] != "" {
			list, ok := cur.([]any)
			i, err := strconv.Atoi(m[2])
			if !ok || err != nil || i >= len(list) {
				return nil, false
			}
			cur = list[i]
		}
	}
	return cur, true
}

var corePackages = []string{"hl7.fhir.r4.core-4.0.1.tgz", "hl7.fhir.r4b.core-4.3.0.tgz", "hl7.fhir.r5.core-5.0.0.tgz"}

// TestTextValuesUniquePerPath: dentro de una instancia, cada valor de texto
// que no es un código de un binding aparece en una sola ubicación (plan 001b
// H2, hallazgo A4 de la revisión). Los oráculos de searchindex ubican los
// resultados primitivos por su valor.
func TestTextValuesUniquePerPath(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	text := map[string]bool{typeString: true, "markdown": true, typeURI: true, "url": true, "id": true, "oid": true, "uuid": true, typeCanonical: true, typeCode: true}
	for _, pkg := range corePackages {
		t.Run(pkg, func(t *testing.T) {
			g, err := Load(filepath.Join(dir, pkg))
			if err != nil {
				t.Fatal(err)
			}
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{ReferenceTypes: []string{"Patient", "Group"}})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					seen := map[string]string{}
					for _, n := range in.Nodes {
						if n.FromBinding || !text[n.Type] {
							continue
						}
						if other, dup := seen[n.Value]; dup {
							t.Fatalf("%s: %q at %s and %s", in.Name, n.Value, other, n.Location)
						}
						seen[n.Value] = n.Location
					}
				}
			}
		})
	}
}

// TestDeterministic: el mismo package da las mismas instancias y los mismos
// nodos, en el mismo orden, en las tres versiones (hallazgo B3).
func TestDeterministic(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	for _, pkg := range corePackages {
		a, err := Load(filepath.Join(dir, pkg))
		if err != nil {
			t.Fatal(err)
		}
		b, err := Load(filepath.Join(dir, pkg))
		if err != nil {
			t.Fatal(err)
		}
		h := Hints{ReferenceTypes: []string{"Patient", "Group"}}
		for _, rt := range a.ResourceTypes() {
			x, _ := a.Instances(rt, h)
			y, _ := b.Instances(rt, h)
			if len(x) != len(y) {
				t.Fatalf("%s %s: %d vs %d instances", pkg, rt, len(x), len(y))
			}
			for i := range x {
				if string(x[i].JSON()) != string(y[i].JSON()) || fmt.Sprint(x[i].Nodes) != fmt.Sprint(y[i].Nodes) {
					t.Fatalf("%s: instance %s differs between runs", pkg, x[i].Name)
				}
			}
		}
	}
}

// TestFHIRNamesOnlyInCatalog verifica la afirmación de la ADR-003: ningún
// archivo de gen fuera de catalog.go (y los tests) tiene literales con nombres
// FHIR. Se admiten solo los literales de formato de esta lista.
func TestFHIRNamesOnlyInCatalog(t *testing.T) {
	allowed := map[string]bool{
		`""`: true, `"."`: true, `"["`: true, `"]"`: true, `"|"`: true, `"#"`: true, `"/"`: true,
		`"[x]"`: true, `"[0]"`: true, `"[1]"`: true, `"[0]."`: true, `"gen-"`: true, `"gen "`: true, `" Ñandú"`: true, `" Ñandú text"`: true,
		`"%s_x%d"`: true, `"%s_t%d"`: true, `"_lists"`: true, `"_forms"`: true, `"_edges"`: true, `" edge"`: true,
		`"gen: unknown resource type %q"`: true, `"gen: no package"`: true, `"gen: %s: %w"`: true, `"%s: %w"`: true,
		`".json"`: true, `"package"`: true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "catalog.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fs := token.NewFileSet()
		var sc scanner.Scanner
		sc.Init(fs.AddFile(f, -1, len(src)), src, nil, 0)
		inImport := false
		for {
			pos, tok, lit := sc.Scan()
			if tok == token.EOF {
				break
			}
			switch {
			case tok == token.IMPORT:
				inImport = true
			case inImport && tok == token.RPAREN:
				inImport = false
			case tok == token.STRING && !inImport && !strings.HasPrefix(lit, "`json:") && !allowed[lit]:
				t.Errorf("%s: literal %s outside catalog.go (ADR-003)", fs.Position(pos), lit)
			}
		}
	}
}

// TestBindingNodesComeFromTheirValueSet: un nodo marcado FromBinding tiene un
// valor de la expansión de su ValueSet (el código, o el system en un Coding),
// o es un tipo de recurso del package (Reference.type). Sin esto, marcar todo
// FromBinding haría que TestTextValuesUniquePerPath no viera nada (hallazgo
// R2-2 de la revisión del 001b).
func TestBindingNodesComeFromTheirValueSet(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	for _, pkg := range corePackages {
		t.Run(pkg, func(t *testing.T) {
			g, err := Load(filepath.Join(dir, pkg))
			if err != nil {
				t.Fatal(err)
			}
			resources := map[string]bool{}
			for _, rt := range g.ResourceTypes() {
				resources[rt] = true
			}
			var checked int
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{ReferenceTypes: []string{"Patient", "Group"}})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					for _, n := range in.Nodes {
						if !n.FromBinding {
							continue
						}
						checked++
						if n.Binding == "" {
							if !resources[n.Value] {
								t.Fatalf("%s: %s = %q is FromBinding without a ValueSet and is not a resource type", in.Name, n.Location, n.Value)
							}
							continue
						}
						ok := false
						for _, c := range g.expandValueSet(n.Binding, 0) {
							ok = ok || c.code == n.Value || (n.Type == typeURI && c.system == n.Value)
						}
						if !ok {
							t.Fatalf("%s: %s = %q is not in the expansion of %s", in.Name, n.Location, n.Value, n.Binding)
						}
					}
				}
			}
			if checked == 0 {
				t.Fatal("no FromBinding nodes checked")
			}
		})
	}
}

// TestInstancesHaveAllVariants: cada tipo de recurso tiene la variante base,
// la de listas y la de formas. Que falte una variante no lo ve ningún oráculo
// del extractor (mutación G5 del 001b).
func TestInstancesHaveAllVariants(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	for _, pkg := range corePackages {
		g, err := Load(filepath.Join(dir, pkg))
		if err != nil {
			t.Fatal(err)
		}
		for _, rt := range g.ResourceTypes() {
			ins, err := g.Instances(rt, Hints{})
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]bool{}
			for _, in := range ins {
				names[in.Name] = true
			}
			for _, want := range []string{rt, rt + "_lists", rt + "_forms", rt + "_edges"} {
				if !names[want] {
					t.Fatalf("%s: %s has no instance %s", pkg, rt, want)
				}
			}
		}
	}
}

// TestListsVariantHasSecondCoding: en la variante de listas, cada
// CodeableConcept con coding[0] lleva también coding[1]. Sin eso, perder el
// segundo coding (mutación E2) no tiene cómo fallar (hallazgo R3-3 del 001b).
func TestListsVariantHasSecondCoding(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	first := regexp.MustCompile(`^(.*\.` + keyCoding + `)\[0\]\.` + keyCode + `$`)
	for _, pkg := range corePackages {
		g, err := Load(filepath.Join(dir, pkg))
		if err != nil {
			t.Fatal(err)
		}
		var pairs int
		for _, rt := range g.ResourceTypes() {
			ins, err := g.Instances(rt, Hints{})
			if err != nil {
				t.Fatal(err)
			}
			for _, in := range ins {
				if !strings.HasSuffix(in.Name, "_lists") {
					continue
				}
				locs := map[string]bool{}
				for _, n := range in.Nodes {
					locs[n.Location] = true
				}
				for _, n := range in.Nodes {
					m := first.FindStringSubmatch(n.Location)
					if m == nil {
						continue
					}
					if !locs[m[1]+"[1]."+keyCode] {
						t.Fatalf("%s %s: %s without %s[1]", pkg, in.Name, n.Location, m[1])
					}
					pairs++
				}
			}
		}
		if pairs == 0 {
			t.Fatalf("%s: no CodeableConcept with two codings in the lists variant", pkg)
		}
	}
}

// TestEdgesHaveEveryForm: la variante _edges escribe, en cada versión, cada
// clase de borde de la ADR-001 (hallazgo 4 de la revisión del 001b-2: un
// contador global no ve que falte una clase).
func TestEdgesHaveEveryForm(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-packages)")
	}
	all := []string{EdgeIdentifierTypeTextOnly, EdgeIdentifierEmptyTypeCode, EdgeCodingSystemOnly, EdgeCodingNoCode,
		EdgeCodingVersionOnly, EdgeConceptNoText, EdgeContactPointNoValue, EdgeReferenceAll, EdgeReferenceURNType}
	for _, pkg := range corePackages {
		g, err := Load(filepath.Join(dir, pkg))
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]int{}
		for _, rt := range g.ResourceTypes() {
			ins, err := g.Instances(rt, Hints{})
			if err != nil {
				t.Fatal(err)
			}
			for _, in := range ins {
				for _, n := range in.Nodes {
					if n.Edge == "" {
						continue
					}
					// La forma se verifica en el JSON, no en la etiqueta (ronda 2
					// del review del 001b-2: la etiqueta la pone gen aunque no
					// escriba la forma).
					v, _ := lookup(in.Resource, n.EdgeAt)
					obj, _ := v.(map[string]any)
					if obj == nil || !edgeForm[n.Edge](g, obj) {
						t.Errorf("%s: %s at %s does not have the form %s: %v", pkg, in.Name, n.EdgeAt, n.Edge, v)
						continue
					}
					seen[n.Edge]++
				}
			}
		}
		for _, c := range all {
			if seen[c] == 0 {
				t.Errorf("%s: the _edges variant never writes %s", pkg, c)
			}
		}
	}
}

// edgeForm: el predicado de cada clase de borde sobre el elemento escrito.
var edgeForm = map[string]func(*Generator, map[string]any) bool{
	EdgeIdentifierTypeTextOnly: func(_ *Generator, o map[string]any) bool {
		typ := child(o, keyType)
		return !has(o, keySystem) && !has(o, keyValue) && has(typ, keyText) && !has(typ, keyCoding)
	},
	EdgeIdentifierEmptyTypeCode: func(_ *Generator, o map[string]any) bool {
		typ := child(o, keyType)
		c := firstCoding(typ)
		return has(o, keySystem) && has(o, keyValue) && !has(typ, keyText) &&
			c != nil && !has(c, keySystem) && !has(c, keyCode) && !has(c, keyDisplay)
	},
	EdgeCodingSystemOnly: func(_ *Generator, o map[string]any) bool {
		c := codingOf(o)
		return has(c, keySystem) && !has(c, keyCode) && !has(c, keyDisplay)
	},
	EdgeCodingNoCode: func(_ *Generator, o map[string]any) bool {
		c := codingOf(o)
		return has(c, keySystem) && has(c, keyDisplay) && !has(c, keyCode)
	},
	EdgeCodingVersionOnly: func(_ *Generator, o map[string]any) bool {
		c := codingOf(o)
		return len(c) == 1 && has(c, keyVersion)
	},
	EdgeConceptNoText: func(_ *Generator, o map[string]any) bool {
		c := firstCoding(o)
		return !has(o, keyText) && len(c) == 1 && has(c, keyVersion)
	},
	EdgeContactPointNoValue: func(_ *Generator, o map[string]any) bool { return len(o) > 0 && !has(o, keyValue) },
	EdgeReferenceAll: func(g *Generator, o map[string]any) bool {
		return has(o, keyReference) && isResourceType(g, o[keyType]) && has(child(o, keyIdentifier), keySystem) && has(child(o, keyIdentifier), keyValue)
	},
	EdgeReferenceURNType: func(g *Generator, o map[string]any) bool {
		ref, _ := o[keyReference].(string)
		return strings.HasPrefix(ref, urnUUIDPrefix) && isResourceType(g, o[keyType])
	},
}

func has(o map[string]any, k string) bool { _, ok := o[k]; return ok }

func child(o map[string]any, k string) map[string]any { c, _ := o[k].(map[string]any); return c }

func firstCoding(o map[string]any) map[string]any {
	list, _ := o[keyCoding].([]any)
	if len(list) == 0 {
		return nil
	}
	c, _ := list[0].(map[string]any)
	return c
}

// codingOf: el Coding mismo, o el primero de un CodeableConcept.
func codingOf(o map[string]any) map[string]any {
	if has(o, keyCoding) {
		return firstCoding(o)
	}
	return o
}

// isResourceType: Reference.type es un tipo de recurso del modelo; si no, la
// regla «type completa el tipo» no se ejercita (ronda 3 del review del 001b-2).
func isResourceType(g *Generator, v any) bool {
	t, _ := v.(string)
	sd, ok := g.sds[t]
	return ok && sd.Kind == kindResource
}
