package gen

import (
	"fmt"
	"strconv"
	"strings"
)

// variant es lo que distingue una instancia de las demás del mismo tipo.
type variant struct {
	name   string
	choice int  // el tipo k de cada elemento [x] (0: el primero)
	target int  // el destino k de cada referencia que no se repite (0: el primero)
	lists  bool // las listas con varios ítems (un código o un destino por ítem)
	forms  bool // las formas alternativas de referencias y códigos (plan 001b H10)
	edges  bool // los bordes de la ADR-001 que las demás variantes no escriben (plan 001b-2 M1)
}

type builder struct {
	g          *Generator
	hints      Hints
	v          variant
	nodes      []Node
	maxChoices int    // el máximo de tipos de un elemento [x] visto
	maxTargets int    // el máximo de destinos de una referencia que no se repite
	contained  []any  // recursos contenidos que pide la variante de formas
	formIndex  int    // rota las formas de referencia
	edgeIndex  int    // rota los bordes de coding de la variante de bordes
	identIndex int    // rota los bordes de Identifier
	refIndex   int    // rota los bordes de Reference
	edge       string // la clase de borde que se está escribiendo
	edgeAt     string // la ubicación del elemento que tiene esa forma
	// inList: se está llenando un ítem de una lista ya multiplicada. Solo la
	// lista más externa se multiplica, como en el mutator: multiplicar las
	// anidadas explota (Questionnaire.item.item llegó a 5,1 M de nodos).
	inList int
}

// Instances genera las instancias de un tipo de recurso: la base, una por
// cada tipo k de los elementos [x], una por cada destino k de las referencias
// que no se repiten, la de listas y la de formas. El orden y el contenido son
// deterministas.
func (g *Generator) Instances(resourceType string, hints Hints) ([]Instance, error) {
	sd, ok := g.sds[resourceType]
	if !ok || sd.Kind != kindResource {
		return nil, fmt.Errorf("gen: unknown resource type %q", resourceType)
	}
	base, b := g.build(sd, hints, variant{name: resourceType})
	out := []Instance{base}
	for k := 1; k < b.maxChoices; k++ {
		in, _ := g.build(sd, hints, variant{name: fmt.Sprintf("%s_x%d", resourceType, k), choice: k})
		out = append(out, in)
	}
	// Un where(resolve() is X) necesita que el elemento apunte a X (plan 001b).
	for k := 1; k < b.maxTargets && k < maxListItems; k++ {
		in, _ := g.build(sd, hints, variant{name: fmt.Sprintf("%s_t%d", resourceType, k), target: k})
		out = append(out, in)
	}
	lists, _ := g.build(sd, hints, variant{name: resourceType + "_lists", lists: true})
	forms, _ := g.build(sd, hints, variant{name: resourceType + "_forms", forms: true})
	edges, _ := g.build(sd, hints, variant{name: resourceType + "_edges", edges: true})
	return append(out, lists, forms, edges), nil
}

func (g *Generator) build(sd *structureDefinition, hints Hints, v variant) (Instance, *builder) {
	b := &builder{g: g, hints: hints, v: v}
	res := map[string]any{keyResourceType: sd.Type}
	b.fill(sd, sd.Type, sd.Type, res, 0, 0)
	if len(b.contained) > 0 {
		res[keyContained] = b.contained
	}
	return Instance{Name: v.name, Resource: res, Nodes: b.nodes}, b
}

// children son los elementos hijos directos de path en el snapshot, sin slices
// ni elementos prohibidos (max 0).
func (sd *structureDefinition) children(path string) []element {
	var out []element
	for _, e := range sd.Snapshot.Element {
		if e.SliceName != "" || e.Max == maxZero || !strings.HasPrefix(e.Path, path+".") {
			continue
		}
		if !strings.Contains(e.Path[len(path)+1:], ".") {
			out = append(out, e)
		}
	}
	return out
}

func (e element) name() string { return e.Path[strings.LastIndex(e.Path, ".")+1:] }

func (e element) repeats() bool {
	return e.Max == maxUnbounded || (e.Max != maxOne && e.Max != maxZero && e.Max != "")
}

// contentPath: la ruta a la que apunta un contentReference ("#Questionnaire.item"
// en R4, con la URL de la definición delante en R5).
func (e element) contentPath() string {
	return e.ContentReference[strings.Index(e.ContentReference, "#")+1:]
}

// fhirType: el tipo FHIR de un tipo del elemento. Los tipos de sistema de
// FHIRPath (Resource.id en R4) traen su tipo FHIR en una extensión.
func fhirType(t elementType) string {
	if !strings.HasPrefix(t.Code, systemTypePrefix) {
		return t.Code
	}
	for _, x := range t.Extension {
		if x.URL == fhirTypeExtension && x.ValueURL != "" {
			return x.ValueURL
		}
	}
	return typeString
}

// buildable son los tipos del elemento que el generador sabe construir, en el
// orden de la definición.
func (b *builder) buildable(e element) []elementType {
	var out []elementType
	for _, t := range e.Type {
		code := fhirType(t)
		switch {
		case skippedTypes[code]:
		case b.g.isPrimitive(code):
			if _, ok := primitive(code, ""); ok {
				t.declared, t.Code = t.Code, code
				out = append(out, t)
			}
		case code == typeReference, code == typeCodeableReference, code == typeBackbone, code == typeElement:
			out = append(out, t)
		default:
			if _, ok := b.g.sds[code]; ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// fill llena obj con los hijos de path. item es el índice del ítem de lista
// que se está llenando: un hijo que no se repite elige su código o su destino
// con él, así los ítems de una lista difieren en sus hijos (p. ej.
// relatedArtifact[k].type, el filtro de where(type='…')).
func (b *builder) fill(sd *structureDefinition, path, loc string, obj map[string]any, depth, item int) {
	if depth > hardDepth {
		return
	}
	for _, e := range sd.children(path) {
		name := e.name()
		if skippedEverywhere[name] || (depth == 0 && skippedOnResource[name]) {
			continue
		}
		if e.Min == 0 && depth > b.g.MaxDepth {
			continue
		}
		var types []elementType
		if e.ContentReference != "" {
			types = []elementType{{Code: typeBackbone}}
		} else {
			types = b.buildable(e)
		}
		if len(types) == 0 {
			continue
		}
		choice := strings.HasSuffix(name, "[x]")
		t := types[0]
		if choice {
			if len(types) > b.maxChoices {
				b.maxChoices = len(types)
			}
			if b.v.choice < len(types) {
				t = types[b.v.choice]
			}
		}
		key := name
		if choice {
			key = strings.TrimSuffix(name, "[x]") + strings.ToUpper(t.Code[:1]) + t.Code[1:]
		}
		n := 1
		if e.repeats() && b.v.lists && b.inList == 0 {
			n = b.listItems(sd, e, t)
		}
		if n > 1 {
			b.inList++
		}
		var items []any
		for i := 0; i < n; i++ {
			l := loc + "." + key
			if e.repeats() {
				l += "[" + strconv.Itoa(len(items)) + "]"
			}
			idx := i
			if n == 1 {
				idx = item
			}
			if v, ok := b.value(sd, e, t, l, depth, idx); ok {
				items = append(items, v)
			}
		}
		if n > 1 {
			b.inList--
		}
		switch {
		case len(items) == 0:
		case e.repeats():
			obj[key] = items
		default:
			obj[key] = items[0]
		}
	}
}

// listItems: cuántos ítems lleva una lista en la variante de listas: uno por
// código del binding del elemento o de un hijo, uno por tipo de destino, o dos.
func (b *builder) listItems(sd *structureDefinition, e element, t elementType) int {
	n := 2
	if codes := b.g.expand(e); len(codes) > n {
		n = len(codes)
	}
	for _, c := range b.childrenOf(sd, e, t) {
		if codes := b.g.expand(c); len(codes) > n {
			n = len(codes)
		}
	}
	if targets := b.targets(t); len(targets) > n {
		n = len(targets)
	}
	if n > maxListItems {
		n = maxListItems
	}
	return n
}

// childrenOf: los hijos directos del tipo de un elemento. Los de un
// BackboneElement o un contentReference están en el mismo snapshot (hallazgo
// M2 de la revisión del 001b).
func (b *builder) childrenOf(sd *structureDefinition, e element, t elementType) []element {
	switch {
	case e.ContentReference != "":
		return sd.children(e.contentPath())
	case t.Code == typeBackbone || t.Code == typeElement:
		return sd.children(e.Path)
	case b.g.isPrimitive(t.Code):
		return nil
	}
	if tsd, ok := b.g.sds[t.Code]; ok {
		return tsd.children(tsd.Type)
	}
	return nil
}

// targets: los tipos de recurso de destino de una Reference o un canonical,
// desde targetProfile; Resource, o la falta de targetProfile (cualquier
// recurso), se reemplazan por los hints.
func (b *builder) targets(t elementType) []string {
	if len(t.TargetProfile) == 0 {
		return b.anyResource()
	}
	var out []string
	for _, p := range t.TargetProfile {
		typ := b.g.typeOfProfile(p)
		if typ == typeResource {
			out = append(out, b.anyResource()...)
			continue
		}
		out = append(out, typ)
	}
	return out
}

// anyResource: los tipos para un destino «cualquier recurso»: los hints o, sin
// ellos, el primer tipo de recurso del package.
func (b *builder) anyResource() []string {
	if len(b.hints.ReferenceTypes) > 0 {
		return b.hints.ReferenceTypes
	}
	if all := b.g.ResourceTypes(); len(all) > 0 {
		return all[:1]
	}
	return nil
}

func (b *builder) leaf(loc, typ string, v any, fromBinding bool) {
	b.nodes = append(b.nodes, Node{Location: loc, Type: typ, DeclaredType: typ, Value: fmt.Sprint(v), FromBinding: fromBinding, Edge: b.edge, EdgeAt: b.edgeAt})
}

// declaredLeaf: una hoja de un elemento primitivo, con el código crudo de su
// StructureDefinition.
func (b *builder) declaredLeaf(loc string, t elementType, v any) {
	declared := t.declared
	if declared == "" {
		declared = t.Code
	}
	b.nodes = append(b.nodes, Node{Location: loc, Type: t.Code, DeclaredType: declared, Value: fmt.Sprint(v)})
}

// systemLeaf: la hoja system de un coding, con su ValueSet si sale del binding.
func (b *builder) systemLeaf(e element, codingLoc, system string, bound bool) {
	if bound {
		b.boundLeaf(codingLoc+"."+keySystem, typeURI, system, e.Binding.ValueSet)
		return
	}
	b.leaf(codingLoc+"."+keySystem, typeURI, system, false)
}

// boundLeaf: una hoja con un código (o su system) de la expansión de un ValueSet.
func (b *builder) boundLeaf(loc, typ string, v any, valueSet string) {
	b.nodes = append(b.nodes, Node{Location: loc, Type: typ, DeclaredType: typ, Value: fmt.Sprint(v), FromBinding: true, Binding: valueSet, Edge: b.edge, EdgeAt: b.edgeAt})
}

// value construye el valor de un elemento de un tipo en una ubicación; i es
// el índice del ítem en la variante de listas.
func (b *builder) value(sd *structureDefinition, e element, t elementType, loc string, depth, i int) (any, bool) {
	switch code := t.Code; {
	case e.ContentReference != "":
		return b.object(sd, e.contentPath(), loc, depth, i)
	case code == typeCanonical && len(t.TargetProfile) > 0:
		targets := b.targets(t)
		v := canonicalTo(targets[i%len(targets)], loc)
		if b.v.forms {
			v = v[:strings.Index(v, "|")] // canonical sin versión
		}
		b.leaf(loc, code, v, false)
		return v, true
	case code == typeCode:
		if codes := b.g.expand(e); len(codes) > 0 {
			c := codes[i%len(codes)]
			b.boundLeaf(loc, code, c.code, e.Binding.ValueSet)
			return c.code, true
		}
		fallthrough
	case b.g.isPrimitive(code):
		v, ok := primitive(code, loc)
		if !ok {
			return nil, false
		}
		if code == typeBoolean && i%2 == 1 {
			v = false
		}
		b.declaredLeaf(loc, t, v)
		return v, true
	case code == typeReference:
		return b.reference(e, t, loc, i), true
	case code == typeCodeableReference:
		return b.codeableReference(e, loc, i), true
	case code == typeCoding || code == typeCodeableConcept:
		return b.coded(e, code, loc, i), true
	case b.v.edges && code == typeIdentifier:
		defer func() { b.edge, b.edgeAt = "", "" }()
		b.edgeAt = loc
		b.identIndex++
		if b.identIndex%2 == 1 {
			// Borde: un Identifier sin system ni value, solo con type.text.
			b.edge = EdgeIdentifierTypeTextOnly
			text := "gen " + pathHash(loc) + " edge"
			b.leaf(loc+"."+keyType+"."+keyText, typeString, text, false)
			return map[string]any{keyType: map[string]any{keyText: text}}, true
		}
		// Borde: system y value, con un type.coding sin system ni code (solo
		// version) y sin type.text.
		b.edge = EdgeIdentifierEmptyTypeCode
		sys, val := systemFor(loc), "gen-"+pathHash(loc)
		version := "gen-" + pathHash(loc) + versionSuffix
		b.leaf(loc+"."+keySystem, typeURI, sys, false)
		b.leaf(loc+"."+keyValue, typeString, val, false)
		b.leaf(loc+"."+keyType+"."+keyCoding+"[0]."+keyVersion, typeString, version, false)
		return map[string]any{keySystem: sys, keyValue: val, keyType: map[string]any{keyCoding: []any{map[string]any{keyVersion: version}}}}, true
	case b.v.edges && code == typeContactPoint:
		// Borde: un ContactPoint sin value.
		b.edge = EdgeContactPointNoValue
		defer func() { b.edge, b.edgeAt = "", "" }()
		b.edgeAt = loc
		u := "gen-" + pathHash(loc)
		b.leaf(loc+"."+keyUse, typeCode, u, false)
		return map[string]any{keyUse: u}, true
	case code == typeBackbone || code == typeElement:
		return b.object(sd, e.Path, loc, depth, i)
	}
	tsd := b.g.sds[t.Code]
	return b.object(tsd, tsd.Type, loc, depth, i)
}

func (b *builder) object(sd *structureDefinition, path, loc string, depth, item int) (any, bool) {
	obj := map[string]any{}
	b.fill(sd, path, loc, obj, depth+1, item)
	return obj, len(obj) > 0
}

// reference: relativa a un tipo de destino; en la variante de formas rota
// entre absoluta, urn:uuid, contained, lógica (solo identifier) y versionada.
func (b *builder) reference(e element, t elementType, loc string, i int) map[string]any {
	targets := b.targets(t)
	if !e.repeats() && len(targets) > b.maxTargets {
		b.maxTargets = len(targets)
	}
	target := typeResource // sin targetProfile: cualquier recurso
	if len(targets) > 0 {
		k := i
		if !e.repeats() && !b.v.lists {
			k = b.v.target
		}
		target = targets[k%len(targets)]
	}
	r := reference(target, loc)
	ref := r[keyReference].(string)
	if b.v.edges {
		defer func() { b.edge, b.edgeAt = "", "" }()
		b.edgeAt = loc
		b.refIndex++
		if b.refIndex%2 == 1 {
			// Borde: reference, identifier y type a la vez.
			b.edge = EdgeReferenceAll
			sys, val := systemFor(loc+"."+keyIdentifier), "gen-"+pathHash(loc+"."+keyIdentifier)
			r[keyIdentifier] = map[string]any{keySystem: sys, keyValue: val}
			b.leaf(loc+"."+keyIdentifier+"."+keySystem, typeURI, sys, false)
			b.leaf(loc+"."+keyIdentifier+"."+keyValue, typeString, val, false)
		} else {
			// Borde: una urn:uuid con Reference.type, que da el tipo.
			b.edge = EdgeReferenceURNType
			ref = urnUUIDPrefix + pathHash(loc) + urnUUIDSuffix
			r[keyReference] = ref
		}
		r[keyType] = target
		b.leaf(loc+"."+keyType, typeURI, target, true)
		b.leaf(loc+"."+keyReference, typeString, ref, false)
		return r
	}
	if b.v.forms {
		b.formIndex++
		switch b.formIndex % 5 {
		case 0:
			ref = placeholderURL + "/" + ref
		case 1:
			ref = urnUUIDPrefix + pathHash(loc) + urnUUIDSuffix
		case 2:
			id := containedIDPfx + pathHash(loc)
			b.contained = append(b.contained, map[string]any{keyResourceType: target, keyID: id})
			ref = "#" + id
		case 3:
			delete(r, keyReference)
			sys, val := systemFor(loc+"."+keyIdentifier), "gen-"+pathHash(loc)
			r[keyIdentifier] = map[string]any{keySystem: sys, keyValue: val}
			r[keyType] = target
			b.leaf(loc+"."+keyIdentifier+"."+keySystem, typeURI, sys, false)
			b.leaf(loc+"."+keyIdentifier+"."+keyValue, typeString, val, false)
			b.leaf(loc+"."+keyType, typeURI, target, true) // un tipo de recurso: conjunto cerrado, como un código
			return r
		case 4:
			ref += historySuffix
		}
		r[keyReference] = ref
	}
	b.leaf(loc+"."+keyReference, typeString, ref, false)
	return r
}

// codeableReference: concept y reference; el destino sale del targetProfile
// del elemento padre, porque CodeableReference.reference no lo trae (plan 001b H4).
func (b *builder) codeableReference(e element, loc string, i int) any {
	var t elementType
	for _, et := range e.Type {
		if et.Code == typeCodeableReference {
			t = et
		}
	}
	return map[string]any{
		keyConcept:   b.coded(e, typeCodeableConcept, loc+"."+keyConcept, i),
		keyReference: b.reference(e, t, loc+"."+keyReference, i),
	}
}

// coded: un Coding o un CodeableConcept con un código del binding si se puede
// expandir, o con un system de relleno y un código únicos por ruta. En la
// variante de formas, el CodeableConcept lleva solo text y el Coding solo
// display.
func (b *builder) coded(e element, typ, loc string, i int) any {
	h := pathHash(loc)
	codingLoc := loc
	if typ == typeCodeableConcept {
		codingLoc = loc + "." + keyCoding + "[0]"
	}
	system, code, bound := systemFor(codingLoc), "gen-"+h, false
	if codes := b.g.expand(e); len(codes) > 0 {
		c := codes[i%len(codes)]
		system, code, bound = c.system, c.code, true
	}
	display := "gen " + h + " Ñandú"
	text := "gen " + h + " Ñandú text"
	if b.v.edges {
		// Bordes, en rotación: un coding con solo system; con system y
		// display pero sin code; sin nada que la búsqueda lea (solo version).
		defer func() { b.edge, b.edgeAt = "", "" }()
		b.edgeAt = loc
		b.edgeIndex++
		var coding map[string]any
		withText := true
		switch b.edgeIndex % 4 {
		case 0:
			b.edge = EdgeCodingSystemOnly
			coding = map[string]any{keySystem: system}
			b.systemLeaf(e, codingLoc, system, bound)
		case 1:
			b.edge = EdgeCodingNoCode
			coding = map[string]any{keySystem: system, keyDisplay: display}
			b.systemLeaf(e, codingLoc, system, bound)
			b.leaf(codingLoc+"."+keyDisplay, typeString, display, false)
		case 2, 3:
			b.edge = EdgeCodingVersionOnly
			if b.edgeIndex%4 == 3 && typ == typeCodeableConcept {
				b.edge, withText = EdgeConceptNoText, false
			}
			version := "gen-" + h + versionSuffix
			coding = map[string]any{keyVersion: version}
			b.leaf(codingLoc+"."+keyVersion, typeString, version, false)
		}
		if typ == typeCoding {
			return coding
		}
		if !withText {
			return map[string]any{keyCoding: []any{coding}}
		}
		b.leaf(loc+"."+keyText, typeString, text, false)
		return map[string]any{keyCoding: []any{coding}, keyText: text}
	}
	if b.v.forms {
		if typ == typeCoding {
			b.leaf(codingLoc+"."+keyDisplay, typeString, display, false)
			return map[string]any{keyDisplay: display}
		}
		b.leaf(loc+"."+keyText, typeString, text, false)
		return map[string]any{keyText: text}
	}
	// Coding.version: un elemento que la búsqueda token no lee; si un bug lo
	// indexara, la procedencia por campo lo detecta (mutación E9 del 001b).
	version := "gen-" + h + versionSuffix
	coding := map[string]any{keySystem: system, keyCode: code, keyDisplay: display, keyVersion: version}
	if bound {
		b.boundLeaf(codingLoc+"."+keySystem, typeURI, system, e.Binding.ValueSet)
		b.boundLeaf(codingLoc+"."+keyCode, typeCode, code, e.Binding.ValueSet)
	} else {
		b.leaf(codingLoc+"."+keySystem, typeURI, system, false)
		b.leaf(codingLoc+"."+keyCode, typeCode, code, false)
	}
	b.leaf(codingLoc+"."+keyDisplay, typeString, display, false)
	b.leaf(codingLoc+"."+keyVersion, typeString, version, false)
	if typ == typeCoding {
		return coding
	}
	codings := []any{coding}
	if b.v.lists {
		// La variante de listas lleva un segundo coding: el token de cada uno
		// tiene que estar en el Index (mutación E2 del 001b).
		codings = append(codings, b.secondCoding(e, loc, i))
	}
	b.leaf(loc+"."+keyText, typeString, text, false)
	return map[string]any{keyCoding: codings, keyText: text}
}

// secondCoding: coding[1] de un CodeableConcept, con el código siguiente del
// binding o con valores de relleno únicos por ruta.
func (b *builder) secondCoding(e element, loc string, i int) map[string]any {
	codingLoc := loc + "." + keyCoding + "[1]"
	h := pathHash(codingLoc)
	system, code := systemFor(codingLoc), "gen-"+h
	display := "gen " + h + " Ñandú"
	if codes := b.g.expand(e); len(codes) > 0 {
		c := codes[(i+1)%len(codes)]
		system, code = c.system, c.code
		b.boundLeaf(codingLoc+"."+keySystem, typeURI, system, e.Binding.ValueSet)
		b.boundLeaf(codingLoc+"."+keyCode, typeCode, code, e.Binding.ValueSet)
	} else {
		b.leaf(codingLoc+"."+keySystem, typeURI, system, false)
		b.leaf(codingLoc+"."+keyCode, typeCode, code, false)
	}
	b.leaf(codingLoc+"."+keyDisplay, typeString, display, false)
	return map[string]any{keySystem: system, keyCode: code, keyDisplay: display}
}

type coded struct{ system, code string }

// expand: los códigos del binding del elemento, si su ValueSet se puede
// expandir desde el package (conceptos enumerados o CodeSystem completo, sin
// filtros), hasta maxListItems. Vacío si no se puede.
func (g *Generator) expand(e element) []coded {
	if e.Binding == nil || e.Binding.ValueSet == "" {
		return nil
	}
	return g.expandValueSet(e.Binding.ValueSet, 0)
}

func (g *Generator) expandValueSet(url string, depth int) []coded {
	if depth > 3 {
		return nil
	}
	if i := strings.Index(url, "|"); i >= 0 {
		url = url[:i]
	}
	vs, ok := g.valueSet[url]
	if !ok || vs.Compose == nil {
		return nil
	}
	var out []coded
	for _, inc := range vs.Compose.Include {
		if len(inc.Filter) > 0 {
			continue
		}
		for _, sub := range inc.ValueSet {
			out = append(out, g.expandValueSet(sub, depth+1)...)
		}
		if inc.System == "" {
			continue
		}
		if len(inc.Concept) > 0 {
			for _, c := range inc.Concept {
				out = append(out, coded{inc.System, c.Code})
			}
			continue
		}
		for _, c := range g.codes[inc.System] {
			out = append(out, coded{inc.System, c})
		}
	}
	if len(out) > maxListItems {
		out = out[:maxListItems]
	}
	return out
}
