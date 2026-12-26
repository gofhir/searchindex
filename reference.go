package searchindex

import "strings"

// ParseReference analiza el texto de una referencia (ADR-002, plan 001 §2.4):
// la gramática de references.html §2.3.0.2 (literal, relativa o absoluta, con
// _history), §2.3.0.8 (contained, #id) y bundle.html §3.3.1.4.2 (urn:uuid,
// urn:oid). isResource dice si un nombre es un tipo de recurso; viene del
// modelo de la versión.
//
// URL conserva siempre el texto original. Lo que no es una referencia literal
// válida (condicional, ruta incompleta, id inválido) es KindUnknown.
func ParseReference(ref string, isResource func(string) bool) Reference {
	return parseReference(ref, isResource, false)
}

// ParseReferenceFor es ParseReference con las reglas de la versión de FHIR
// (plan 012, D3; ADR-002 enmendada): en R5 una referencia puede nombrar un
// contenido de otro recurso, `Tipo/id#hijo` y `Tipo/id/_history/v#hijo`, en su
// forma relativa o con la URL absoluta; en R4 y R4B esas formas no se entienden
// y la lectura es la de ParseReference. Una versión desconocida se lee como R4.
//
// Fragment es el hijo, y Type, ID y Version son los del contenedor. URL conserva
// el texto original, con el fragmento; la localidad (este servidor u otro) la
// decide quien consulta, con la base.
func ParseReferenceFor(ref string, isResource func(string) bool, fhirVersion string) Reference {
	return parseReference(ref, isResource, qualifiedContainedFor(fhirVersion))
}

func parseReference(ref string, isResource func(string) bool, qualified bool) Reference {
	r := Reference{URL: ref, Kind: KindUnknown}
	if qualified {
		// §2.1.3.0.12: `Tipo/id#hijo`. Con un `?` no es una referencia literal; con
		// `/` después del `#` (`#hijo/_history/v`) el fragmento no es un id: inválida.
		if head, frag, ok := strings.Cut(ref, "#"); ok && head != "" && !strings.Contains(head, "?") && validID(frag) {
			h := parseReference(head, isResource, false)
			if h.ID != "" && h.Type != "" && (h.Kind == KindRelative || h.Kind == KindAbsolute) {
				h.URL, h.Fragment = ref, frag
				return h
			}
			// Sin la ruta Tipo/id, sigue por las reglas de siempre (una URN con
			// fragmento, una URL absoluta, etc.).
		}
	}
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
		// La expresión regular de references.html §2.3.0.2 solo admite http y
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
	// válido en una URL absoluta (la expresión regular de §2.3.0.2).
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

// validID: [A-Za-z0-9\-\.]{1,64} (datatypes.html#id, references.html §2.3.0.2).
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

// cutFragment separa el fragmento de un canonical: «url|1.0#vs1» → («url|1.0»,
// «vs1»). Un «#» sin nada detrás no es un fragmento y se conserva (plan 011b,
// D6).
func cutFragment(s string) (rest, fragment string) {
	if i := strings.IndexByte(s, '#'); i >= 0 && i < len(s)-1 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// splitCanonical separa url, versión y fragmento de `url|versión#fragmento`
// (references.html §2.3.0.5 y «Canonical Reference and Fragments»). Un
// fragmento antes del «|» (`url#f|versión`, que la especificación no escribe
// así) también se separa: el índice nunca guarda un «#» dentro de URL ni de
// versión.
func splitCanonical(urlPart, versionPart string, hasVersion bool) (url, version, fragment string) {
	if hasVersion {
		if v, f := cutFragment(versionPart); f != "" {
			return urlPart, v, f
		}
		u, f := cutFragment(urlPart)
		return u, versionPart, f
	}
	url, fragment = cutFragment(urlPart)
	return url, "", fragment
}

// CanonicalParts da la URL, la versión y el fragmento de una referencia
// canonical sin importar cómo se escribió el índice: desde la 011b el
// fragmento tiene su campo; un Result anterior lo trae dentro de URL
// (`U#x`) o de Version (`v#x`), y se lee igual (plan 011b, D6).
func (r Reference) CanonicalParts() (url, version, fragment string) {
	url, version, fragment = r.URL, r.Version, r.Fragment
	if fragment != "" {
		return
	}
	if v, f := cutFragment(version); f != "" {
		return url, v, f
	}
	url, fragment = cutFragment(url)
	return
}
