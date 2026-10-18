package searchindex

import "strings"

// ParseReference analiza el texto de una referencia (ADR-002, plan 001 §2.4):
// la gramática de references.html §2.3.0.1 (literal, relativa o absoluta, con
// _history), §2.3.0.4 (contained, #id) y bundle.html §3.3.1.4.2 (urn:uuid,
// urn:oid). isResource dice si un nombre es un tipo de recurso; viene del
// modelo de la versión.
//
// URL conserva siempre el texto original. Lo que no es una referencia literal
// válida (condicional, ruta incompleta, id inválido) es KindUnknown.
func ParseReference(ref string, isResource func(string) bool) Reference {
	r := Reference{URL: ref, Kind: KindUnknown}
	switch {
	case ref == "":
		return r
	case strings.HasPrefix(ref, "#"):
		if id := ref[1:]; id == "" || validID(id) {
			r.Kind, r.ID = KindContained, id
		}
		return r
	case strings.HasPrefix(ref, "urn:uuid:"), strings.HasPrefix(ref, "urn:oid:"):
		r.Kind = KindURN
		return r
	case strings.ContainsAny(ref, "?#"):
		// Una referencia condicional o una URL con consulta o fragmento no es
		// una referencia literal.
		return r
	}

	if scheme, rest, ok := strings.Cut(ref, "://"); ok {
		r.Kind = KindAbsolute
		// La expresión regular de references.html §2.3.0.1 solo admite http y
		// https; otro esquema es una URL opaca.
		if scheme != "http" && scheme != "https" {
			return r
		}
		segs := strings.Split(rest, "/")
		// segs[0] es el host; Type/id[/_history/vid] tiene que cerrar la ruta.
		if t, id, v, ok := typedTail(segs[1:], isResource); ok {
			r.Type, r.ID, r.Version = t, id, v
		}
		return r
	}
	if strings.Contains(strings.SplitN(ref, "/", 2)[0], ":") {
		r.Kind = KindAbsolute // otro esquema sin //, p. ej. mailto:
		return r
	}

	// Relativa: exactamente Type/id o Type/id/_history/vid; un prefijo solo es
	// válido en una URL absoluta (la expresión regular de §2.3.0.1).
	segs := strings.Split(ref, "/")
	if len(segs) != 2 && (len(segs) != 4 || segs[2] != "_history") {
		return r
	}
	if t, id, v, ok := typedTail(segs, isResource); ok {
		r.Kind, r.Type, r.ID, r.Version = KindRelative, t, id, v
	}
	return r
}

// typedTail reconoce una ruta que termina en Type/id o Type/id/_history/vid.
func typedTail(segs []string, isResource func(string) bool) (typ, id, version string, ok bool) {
	n := len(segs)
	if n >= 4 && segs[n-2] == "_history" {
		if validID(segs[n-1]) && validID(segs[n-3]) && isResource(segs[n-4]) {
			return segs[n-4], segs[n-3], segs[n-1], true
		}
		return "", "", "", false
	}
	if n >= 2 && validID(segs[n-1]) && isResource(segs[n-2]) {
		return segs[n-2], segs[n-1], "", true
	}
	return "", "", "", false
}

// validID: [A-Za-z0-9\-\.]{1,64} (datatypes.html#id, references.html §2.3.0.1).
func validID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
