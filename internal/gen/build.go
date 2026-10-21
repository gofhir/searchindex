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
	// unsourced: los opcionales con binding required sin ningún código, que
	// las demás variantes no escriben (plan 001d C9).
	unsourced bool
}

type builder struct {
	g          *Generator
	hints      Hints
	v          variant
	nodes      []Node
	maxChoices int             // el máximo de tipos de un elemento [x] visto
	maxTargets int             // el máximo de destinos de una referencia que no se repite
	contained  []any           // recursos contenidos que pide la variante de formas
	formIndex  int             // rota las formas de referencia
	edgeIndex  int             // rota los bordes de coding de la variante de bordes
	skipped    map[string]bool // ubicaciones de los opcionales sin código omitidos (C9)
	unbounded  int             // > 0: los opcionales van hasta hardDepth (completar un obligatorio)
	identIndex int             // rota los bordes de Identifier
	refIndex   int             // rota los bordes de Reference
	root       string          // el tipo del recurso, para ubicar los contenidos
	// mandatoryRoot: en la raíz, solo los elementos obligatorios (un
	// recurso contenido, C12); debajo, la profundidad de siempre.
	mandatoryRoot bool
	edge          string // la clase de borde que se está escribiendo
	edgeAt        string // la ubicación del elemento que tiene esa forma
	// inList: se está llenando un ítem de una lista ya multiplicada. Solo la
	// lista más externa se multiplica, como en el mutator: multiplicar las
	// anidadas explota (Questionnaire.item.item llegó a 5,1 M de nodos).
	inList int
}

// Instances genera las instancias de un tipo de recurso: la base, una por
// cada tipo k de los elementos [x], una por cada destino k de las referencias
// que no se repiten, la de listas, la de formas, la de bordes y, por cada
// tipo k que omitió elementos sin código, una _unsourced (C9). El orden y el
// contenido son deterministas.
func (g *Generator) Instances(resourceType string, hints Hints) ([]Instance, error) {
	sd, ok := g.sds[resourceType]
	if !ok || sd.Kind != kindResource {
		return nil, fmt.Errorf("gen: unknown resource type %q", resourceType)
	}
	base, b := g.build(sd, hints, variant{name: resourceType})
	out := []Instance{base}
	// skipped[k]: los opcionales sin código que omitió el tipo k. Un elemento
	// que solo existe bajo otro tipo de un [x] (Coverage.costToBeneficiary
	// .valueMoney.currency en R5) se recupera en la _unsourced de ese tipo.
	skipped := []map[string]bool{b.skipped}
	for k := 1; k < b.maxChoices; k++ {
		in, bk := g.build(sd, hints, variant{name: fmt.Sprintf("%s_x%d", resourceType, k), choice: k})
		out = append(out, in)
		skipped = append(skipped, bk.skipped)
	}
	// Un where(resolve() is X) necesita que el elemento apunte a X (plan 001b).
	for k := 1; k < b.maxTargets && k < maxListItems; k++ {
		in, _ := g.build(sd, hints, variant{name: fmt.Sprintf("%s_t%d", resourceType, k), target: k})
		out = append(out, in)
	}
	lists, _ := g.build(sd, hints, variant{name: resourceType + "_lists", lists: true})
	forms, _ := g.build(sd, hints, variant{name: resourceType + "_forms", forms: true})
	edges, _ := g.build(sd, hints, variant{name: resourceType + "_edges", edges: true})
	out = append(out, lists, forms, edges)
	// Una _unsourced por tipo k solo si recupera una ubicación que las
	// anteriores no recuperan.
	recovered := map[string]bool{}
	for k, locs := range skipped {
		added := false
		for loc := range locs {
			if !recovered[loc] {
				recovered[loc] = true
				added = true
			}
		}
		if !added {
			continue
		}
		name := resourceType + "_unsourced"
		if k > 0 {
			name = fmt.Sprintf("%s_x%d", name, k)
		}
		unsourced, _ := g.build(sd, hints, variant{name: name, unsourced: true, choice: k})
		out = append(out, unsourced)
	}
	return out, nil
}

// unsourced: un elemento opcional de un tipo codificado, con binding required
// a un ValueSet que gen no puede expandir con ningún código (C9).
func (g *Generator) unsourced(e element, t elementType) bool {
	if e.Min > 0 || e.Binding == nil || e.Binding.Strength != bindingRequired || e.Binding.ValueSet == "" {
		return false
	}
	switch t.Code {
	case typeCode, typeCoding, typeCodeableConcept:
		return len(g.expandAll(e.Binding.ValueSet)) == 0
	}
	return false
}

func (g *Generator) build(sd *structureDefinition, hints Hints, v variant) (Instance, *builder) {
	b := &builder{g: g, hints: hints, v: v, root: sd.Type}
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
// fill escribe los hijos de path en obj. Devuelve si escribió todos los
// obligatorios que sabe construir.
func (b *builder) fill(sd *structureDefinition, path, loc string, obj map[string]any, depth, item int) bool {
	if depth > hardDepth {
		return false
	}
	complete := true
	for _, e := range sd.children(path) {
		name := e.name()
		if skippedEverywhere[name] || (depth == 0 && skippedOnResource[name]) {
			continue
		}
		if e.Min == 0 && ((depth > b.g.MaxDepth && b.unbounded == 0) || (depth == 0 && b.mandatoryRoot)) {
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
		if !b.v.unsourced && b.g.unsourced(e, t) {
			// Por el nombre con el tipo: cada tipo de un [x] omite su propia
			// ubicación (hallazgo 2 de Codex, ronda 2 del code review).
			if b.skipped == nil {
				b.skipped = map[string]bool{}
			}
			b.skipped[loc+"."+key] = true
			continue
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
			if e.Min > 0 {
				complete = false
			}
		case e.repeats():
			obj[key] = items
		default:
			obj[key] = items[0]
		}
	}
	return complete
}

// listItems: cuántos ítems lleva una lista en la variante de listas: uno por
// código del binding del elemento o de un hijo, uno por tipo de destino, o dos.
func (b *builder) listItems(sd *structureDefinition, e element, t elementType) int {
	n := 2
	codes := b.g.expand(e)
	if len(codes) > n {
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
	// Una lista con binding no repite códigos: a lo sumo uno por código
	// distinto (plan 001d C11).
	if len(codes) > 0 && len(codes) < n {
		n = len(codes)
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
	if tsd := b.g.typeSD(t); tsd != nil {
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

// displayLeaf: el display de un código del binding, si su concepto tiene
// uno (plan 001d C5); lo agrega a coding.
func (b *builder) displayLeaf(codingLoc string, c coded, coding map[string]any) {
	display, of := b.g.display(c.system, c.version, c.code)
	if display == "" {
		return
	}
	coding[keyDisplay] = display
	b.nodes = append(b.nodes, Node{Location: codingLoc + "." + keyDisplay, Type: typeString, DeclaredType: typeString, Value: display, DisplayOf: of, Edge: b.edge, EdgeAt: b.edgeAt})
}

// value construye el valor de un elemento de un tipo en una ubicación; i es
// el índice del ítem en la variante de listas.
func (b *builder) value(sd *structureDefinition, e element, t elementType, loc string, depth, i int) (any, bool) {
	switch code := t.Code; {
	case e.ContentReference != "":
		return b.object(sd, e.contentPath(), loc, depth, i, e.Min > 0)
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
		grammar := code
		if depth == 0 && e.name() == keyID {
			// ADR-005: Resource.id es del tipo id (R4 resource.html
			// §2.26.3), aunque el package R4 lo declare string. Cambia el
			// valor, no el tipo del nodo.
			grammar = typeID
		}
		v, ok := primitive(grammar, loc)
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
		// El use, con un código de su binding (plan 001d C7); un relleno
		// solo si el binding no da ninguno.
		for _, ce := range b.g.sds[code].children(code) {
			if ce.name() != keyUse {
				continue
			}
			if codes := b.g.expand(ce); len(codes) > 0 {
				u := codes[i%len(codes)].code
				b.boundLeaf(loc+"."+keyUse, typeCode, u, ce.Binding.ValueSet)
				return map[string]any{keyUse: u}, true
			}
		}
		u := "gen-" + pathHash(loc)
		b.leaf(loc+"."+keyUse, typeCode, u, false)
		return map[string]any{keyUse: u}, true
	case code == typeBackbone || code == typeElement:
		return b.object(sd, e.Path, loc, depth, i, e.Min > 0)
	}
	tsd := b.g.typeSD(t)
	start := len(b.nodes)
	obj, ok := b.object(tsd, tsd.Type, loc, depth, i, e.Min > 0)
	if m, isObj := obj.(map[string]any); ok && isObj && t.Code == typeAttachment {
		b.deriveAttachment(loc, m, start)
	}
	return obj, ok
}

// typeSD: la StructureDefinition con que se construye un valor de tipo t. Es
// el perfil de type.profile si restringe ese mismo tipo (R4
// elementdefinition-definitions.html#ElementDefinition.type.profile: el valor
// SHALL conformar al perfil; plan 001d-2, R1), o la del tipo.
func (g *Generator) typeSD(t elementType) *structureDefinition {
	for _, p := range t.Profile {
		// Un canonical puede llevar «|versión» (references.html, canonical):
		// el perfil se busca por su URL y, si la trae, con esa versión.
		url, version, _ := strings.Cut(p, canonicalSep)
		psd, ok := g.sds[url]
		if ok && (version == "" || psd.Version == version) && psd.Derivation == derivationConstraint && psd.Type == t.Code {
			return psd
		}
	}
	return g.sds[t.Code]
}

// definesContained: la StructureDefinition del recurso define
// <tipo>.contained (resource.html: DomainResource.contained).
func (g *Generator) definesContained(resourceType string) bool {
	sd, ok := g.sds[resourceType]
	if !ok {
		return false
	}
	for _, e := range sd.children(sd.Type) {
		if e.name() == keyContained {
			return true
		}
	}
	return false
}

// containedResource: un recurso contenido con sus elementos obligatorios,
// con el mismo constructor que una instancia (plan 001d C12). Sin opcionales
// en su raíz: ni meta ni narrativa, que dom-4 y dom-5 restringen en los
// contenidos. Sus nodos se ubican en el contained que ocupa.
func (b *builder) containedResource(target, id string) map[string]any {
	res := map[string]any{keyResourceType: target}
	if sd, ok := b.g.sds[target]; ok {
		loc := b.root + "." + keyContained + "[" + strconv.Itoa(len(b.contained)) + "]"
		sub := &builder{g: b.g, hints: b.hints, v: variant{name: b.v.name}, root: b.root, mandatoryRoot: true}
		sub.fill(sd, sd.Type, loc, res, 0, 0)
		b.nodes = append(b.nodes, sub.nodes...)
	}
	res[keyID] = id
	return res
}

// object: un objeto con sus hijos. Si el corte de profundidad lo deja vacío
// o solo con Element.id, no se escribe, y sus nodos se descartan (ele-1,
// element.html; plan 001d C10).
//
// Un objeto al que le falta un hijo obligatorio tampoco se escribe si es
// opcional. Si es obligatorio, se vuelve a llenar con sus opcionales hasta
// hardDepth, que pueden completarlo (un Ratio con sus Quantity).
func (b *builder) object(sd *structureDefinition, path, loc string, depth, item int, mandatory bool) (any, bool) {
	nodes, contained := len(b.nodes), len(b.contained)
	obj := map[string]any{}
	complete := b.fill(sd, path, loc, obj, depth+1, item)
	if (!complete || onlyID(obj)) && mandatory && b.unbounded == 0 {
		b.nodes, b.contained = b.nodes[:nodes], b.contained[:contained]
		b.unbounded++
		obj = map[string]any{}
		complete = b.fill(sd, path, loc, obj, depth+1, item)
		b.unbounded--
	}
	if onlyID(obj) || (!complete && !mandatory) {
		b.nodes, b.contained = b.nodes[:nodes], b.contained[:contained]
		return nil, false
	}
	return obj, true
}

// onlyID: el objeto está vacío o solo tiene Element.id.
func onlyID(obj map[string]any) bool {
	_, hasID := obj[keyID]
	return len(obj) == 0 || (len(obj) == 1 && hasID)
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
			// Solo un recurso que define contained (DomainResource) puede
			// contener; si no, la forma de la URL absoluta.
			if !b.g.definesContained(b.root) {
				ref = placeholderURL + "/" + ref
				break
			}
			id := containedIDPfx + pathHash(loc)
			b.contained = append(b.contained, b.containedResource(target, id))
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
	var picked coded
	if codes := b.g.expand(e); len(codes) > 0 {
		picked = codes[i%len(codes)]
		system, code, bound = picked.system, picked.code, true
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
	coding := map[string]any{keySystem: system, keyCode: code}
	if bound {
		b.boundLeaf(codingLoc+"."+keySystem, typeURI, system, e.Binding.ValueSet)
		b.boundLeaf(codingLoc+"."+keyCode, typeCode, code, e.Binding.ValueSet)
		b.displayLeaf(codingLoc, picked, coding)
	} else {
		b.leaf(codingLoc+"."+keySystem, typeURI, system, false)
		b.leaf(codingLoc+"."+keyCode, typeCode, code, false)
		coding[keyDisplay] = display
		b.leaf(codingLoc+"."+keyDisplay, typeString, display, false)
		// La versión, solo en el system de relleno (plan 001d C3): en un
		// system real, una inventada es un error. La mutación E9 del 001b
		// la usa para ver que no se indexa.
		version := "gen-" + h + versionSuffix
		coding[keyVersion] = version
		b.leaf(codingLoc+"."+keyVersion, typeString, version, false)
	}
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
	// Con un solo código, el segundo coding lo repetiría: va de relleno (C11).
	if codes := b.g.expand(e); len(codes) > 1 {
		c := codes[(i+1)%len(codes)]
		system, code = c.system, c.code
		b.boundLeaf(codingLoc+"."+keySystem, typeURI, system, e.Binding.ValueSet)
		b.boundLeaf(codingLoc+"."+keyCode, typeCode, code, e.Binding.ValueSet)
		coding := map[string]any{keySystem: system, keyCode: code}
		b.displayLeaf(codingLoc, c, coding)
		return coding
	}
	version := "gen-" + h + versionSuffix
	b.leaf(codingLoc+"."+keySystem, typeURI, system, false)
	b.leaf(codingLoc+"."+keyCode, typeCode, code, false)
	b.leaf(codingLoc+"."+keyDisplay, typeString, display, false)
	b.leaf(codingLoc+"."+keyVersion, typeString, version, false)
	return map[string]any{keySystem: system, keyCode: code, keyDisplay: display, keyVersion: version}
}
