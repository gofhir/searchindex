package searchindex

import "testing"

// isResource de prueba: en los tests del Extractor el tipo lo responde el
// modelo de la versión; aquí basta con un conjunto fijo.
func testIsResource(t string) bool {
	switch t {
	case "Patient", "Observation", "Organization", "Questionnaire":
		return true
	}
	return false
}

// Casos de references.html §2.3.0.1 (literal, con su expresión regular),
// §2.3.0.4 (contained) y bundle.html §3.3.1.4.2 (urn:uuid, urn:oid), más los
// bordes del plan 001 §2.4. Los valores esperados salen de esas reglas.
func TestParseReference(t *testing.T) {
	cases := []struct {
		in               string
		kind             ReferenceKind
		typ, id, version string
	}{
		{"Patient/1", KindRelative, "Patient", "1", ""},
		{"Patient/a-b.C9", KindRelative, "Patient", "a-b.C9", ""},
		{"Patient/1/_history/2", KindRelative, "Patient", "1", "2"},
		{"http://example.org/fhir/Patient/1", KindAbsolute, "Patient", "1", ""},
		{"https://example.org/fhir/Patient/1/_history/7", KindAbsolute, "Patient", "1", "7"},
		{"http://example.org/Patient/1", KindAbsolute, "Patient", "1", ""},
		{"#p1", KindContained, "", "p1", ""},
		{"#", KindContained, "", "", ""},
		{"urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc", KindURN, "", "", ""},
		{"urn:oid:1.2.3.4", KindURN, "", "", ""},
		// URL absoluta sin un Type/id reconocible: absoluta, sin tipo.
		{"http://example.org/some/path", KindAbsolute, "", "", ""},
		{"http://example.org/fhir/NoEsRecurso/1", KindAbsolute, "", "", ""},
		{"ftp://example.org/Patient/1", KindAbsolute, "", "", ""},
		// Lo que no es una referencia literal válida.
		{"Patient?identifier=http://x|1", KindUnknown, "", "", ""},
		{"Patient/", KindUnknown, "", "", ""},
		{"/Patient/1", KindUnknown, "", "", ""},
		{"Patient/1/_history/", KindUnknown, "", "", ""},
		{"Patient/1/otro/2", KindUnknown, "", "", ""},
		{"Patient/1/Patient/2", KindUnknown, "", "", ""}, // sin _history, cuatro segmentos no son una referencia relativa
		{"x/y/Patient/1", KindUnknown, "", "", ""},       // un prefijo solo vale en una URL absoluta
		{"123", KindUnknown, "", "", ""},
		{"NoEsRecurso/1", KindUnknown, "", "", ""},
		{"Patient/id con espacio", KindUnknown, "", "", ""},
		{"Patient/" + string(make65('a')), KindUnknown, "", "", ""}, // id de 65 caracteres: el máximo es 64
		{"", KindUnknown, "", "", ""},
	}
	for _, c := range cases {
		r := ParseReference(c.in, testIsResource)
		if r.Kind != c.kind || r.Type != c.typ || r.ID != c.id || r.Version != c.version || r.URL != c.in {
			t.Errorf("ParseReference(%q) = {Kind:%q Type:%q ID:%q Version:%q URL:%q}, se esperaba {%q %q %q %q %q}",
				c.in, r.Kind, r.Type, r.ID, r.Version, r.URL, c.kind, c.typ, c.id, c.version, c.in)
		}
	}
}

func make65(b byte) []byte {
	s := make([]byte, 65)
	for i := range s {
		s[i] = b
	}
	return s
}

// FuzzParseReference: ninguna entrada produce un pánico, el texto original se
// conserva, y si hay Type es un recurso (plan 001 §4).
func FuzzParseReference(f *testing.F) {
	for _, s := range []string{"Patient/1", "Patient/1/_history/2", "http://x/Patient/1", "#a", "urn:uuid:x", "Patient?x=1", "", "/", "//", "Patient//1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r := ParseReference(s, testIsResource)
		if r.URL != s {
			t.Fatalf("URL %q != entrada %q", r.URL, s)
		}
		if r.Type != "" && !testIsResource(r.Type) {
			t.Fatalf("Type %q no es un recurso", r.Type)
		}
		if r.Kind == "" {
			t.Fatalf("Kind vacío para %q", s)
		}
	})
}
