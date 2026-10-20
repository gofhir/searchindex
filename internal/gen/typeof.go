package gen

// Tipo FHIR de una ubicación de una instancia, resuelto desde las
// StructureDefinition (plan 001d, ronda 3 del code review): el oráculo del
// §3.3 necesita saber si el padre de una hoja es un Coding, y leerlo de la
// ruta («….code») confunde un Coding con cualquier elemento que tenga una
// hoja con ese nombre.

import (
	"strconv"
	"strings"
)

// TypeOf devuelve el tipo FHIR del elemento en loc («Observation.code.coding[0]»
// → Coding) dentro de resource, o "" si no se puede resolver. Un elemento
// [x] toma el tipo de su sufijo (valueCoding → Coding); un contentReference
// sigue a su definición; un recurso contenido toma su resourceType.
func (g *Generator) TypeOf(resource map[string]any, loc string) string {
	segs := strings.Split(loc, ".")
	rt, _ := resource[keyResourceType].(string)
	if len(segs) == 0 || segs[0] != rt {
		return ""
	}
	sd, path, typ := g.sds[rt], rt, rt
	var node any = resource
	for _, seg := range segs[1:] {
		name, index := splitIndex(seg)
		node = jsonChild(node, name, index)
		if sd == nil {
			return ""
		}
		// Un elemento de contained toma el tipo de su resourceType; la
		// colección sin índice, el declarado (hallazgo de Codex, ronda 4).
		if name == keyContained && index >= 0 {
			obj, _ := node.(map[string]any)
			ct, _ := obj[keyResourceType].(string)
			sd, path, typ = g.sds[ct], ct, ct
			continue
		}
		e, t, ok := sd.childNamed(path, name)
		if !ok {
			return ""
		}
		switch {
		case e.ContentReference != "":
			path, typ = e.contentPath(), typeBackbone
		case t == typeBackbone || t == typeElement:
			path, typ = e.Path, t
		default:
			sd, path, typ = g.sds[t], t, t
		}
	}
	return typ
}

// splitIndex separa «coding[0]» en «coding» y 0 (-1 sin índice).
func splitIndex(seg string) (string, int) {
	i := strings.IndexByte(seg, '[')
	if i < 0 || !strings.HasSuffix(seg, "]") {
		return seg, -1
	}
	n, err := strconv.Atoi(seg[i+1 : len(seg)-1])
	if err != nil {
		return seg, -1
	}
	return seg[:i], n
}

// jsonChild: el valor JSON de name (en su índice, si lo tiene) dentro de node.
func jsonChild(node any, name string, index int) any {
	obj, _ := node.(map[string]any)
	v := obj[name]
	if list, ok := v.([]any); ok && index >= 0 && index < len(list) {
		return list[index]
	}
	if list, ok := v.([]map[string]any); ok && index >= 0 && index < len(list) {
		return list[index]
	}
	return v
}

// childNamed: el hijo de path llamado name en el snapshot, y su tipo FHIR.
// Un [x] casa con su nombre más el tipo («value» + «Coding»).
func (sd *structureDefinition) childNamed(path, name string) (element, string, bool) {
	for _, e := range sd.children(path) {
		n := e.name()
		if n == name && len(e.Type) <= 1 {
			if len(e.Type) == 0 {
				return e, "", true
			}
			return e, fhirType(e.Type[0]), true
		}
		if base, ok := strings.CutSuffix(n, "[x]"); ok && strings.HasPrefix(name, base) {
			for _, t := range e.Type {
				ft := fhirType(t)
				if base+strings.ToUpper(ft[:1])+ft[1:] == name {
					return e, ft, true
				}
			}
		}
	}
	return element{}, "", false
}
