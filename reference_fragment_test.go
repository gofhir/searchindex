package searchindex_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/gofhir/searchindex"
)

// Plan 012, D3 (fase 2; ADR-002 enmendada, ADR-014). Los esperados salen del
// texto de la especificación, escritos a mano:
//
//   - R5 references §2.1.3.0.12: «To reference a contained resource in a
//     different entry within a Parameters or Bundle (or anywhere else), the
//     reference must include the containing resource. E.g. Observation/123#pat»;
//     «it's possible to point to a contained resource within a version of the
//     containing resource (via [type]/[id]/_history/[version]#[containedId]),
//     but … this is invalid: [type]/[id]#[containedId]/_history/[version]».
//   - R4 y R4B references §2.3.0.8: «References to contained resources are never
//     resolved outside the container resource».

func isRes(t string) bool { return t == "Observation" || t == "Patient" || t == "Location" }

// TestSpecReferenceFragmentForms: la tabla por forma y versión de la D3.
func TestSpecReferenceFragmentForms(t *testing.T) {
	type want struct {
		kind                            searchindex.ReferenceKind
		typ, id, version, fragment, url string
	}
	r5 := func(kind searchindex.ReferenceKind, typ, id, version, frag, url string) want {
		return want{kind, typ, id, version, frag, url}
	}
	unknown := func(url string) want { return want{kind: searchindex.KindUnknown, url: url} }
	cases := []struct {
		in       string
		r5       want
		r4       want
		sameAsR4 bool // R4 y R4B leen igual que R5 (la forma no es nueva)
	}{
		// Observation/123#pat: solo R5 (§2.1.3.0.12); R4 no la entiende (§2.3.0.8).
		{in: "Observation/123#pat", r5: r5(searchindex.KindRelative, "Observation", "123", "", "pat", "Observation/123#pat"), r4: unknown("Observation/123#pat")},
		// [type]/[id]/_history/[version]#[containedId]: válida en R5.
		{in: "Observation/123/_history/2#pat", r5: r5(searchindex.KindRelative, "Observation", "123", "2", "pat", "Observation/123/_history/2#pat"), r4: unknown("Observation/123/_history/2#pat")},
		// [type]/[id]#[containedId]/_history/[version]: inválida («this is invalid»).
		{in: "Observation/123#pat/_history/2", r5: unknown("Observation/123#pat/_history/2"), r4: unknown("Observation/123#pat/_history/2")},
		// Una URL absoluta con el fragmento: se guarda tal cual; la localidad se decide al consultar.
		{in: "http://example.org/fhir/Observation/123#pat", r5: r5(searchindex.KindAbsolute, "Observation", "123", "", "pat", "http://example.org/fhir/Observation/123#pat"), r4: unknown("http://example.org/fhir/Observation/123#pat")},
		{in: "http://example.org/fhir/Observation/123/_history/2#pat", r5: r5(searchindex.KindAbsolute, "Observation", "123", "2", "pat", "http://example.org/fhir/Observation/123/_history/2#pat"), r4: unknown("http://example.org/fhir/Observation/123/_history/2#pat")},
		// Sin la ruta Type/id la URL con fragmento sigue sin ser una referencia literal.
		{in: "http://example.org/other#pat", r5: unknown("http://example.org/other#pat"), r4: unknown("http://example.org/other#pat")},
		// Fragmento vacío, fragmento con id inválido, consulta junto al fragmento: no.
		{in: "Observation/123#", r5: unknown("Observation/123#"), r4: unknown("Observation/123#")},
		{in: "Observation/123#a b", r5: unknown("Observation/123#a b"), r4: unknown("Observation/123#a b")},
		{in: "Observation/123?x=1#pat", r5: unknown("Observation/123?x=1#pat"), r4: unknown("Observation/123?x=1#pat")},
		// Un tipo que no es de recurso, o una ruta más larga, no es Type/id.
		{in: "Bogus/123#pat", r5: unknown("Bogus/123#pat"), r4: unknown("Bogus/123#pat")},
		{in: "a/Observation/123#pat", r5: unknown("a/Observation/123#pat"), r4: unknown("a/Observation/123#pat")},
		// `#id` y `#` no cambian (§2.3.0.8 y §2.1.3.0.10).
		{in: "#pat", r5: r5(searchindex.KindContained, "", "pat", "", "", "#pat"), sameAsR4: true},
		{in: "#", r5: r5(searchindex.KindContained, "", "", "", "", "#"), sameAsR4: true},
		// Sin fragmento nada cambia.
		{in: "Observation/123/_history/2", r5: r5(searchindex.KindRelative, "Observation", "123", "2", "", "Observation/123/_history/2"), sameAsR4: true},
	}
	for _, v := range versions {
		for _, c := range cases {
			w := c.r5
			if v.name != "R5" && !c.sameAsR4 {
				w = c.r4
			}
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			got := searchindex.ParseReferenceFor(c.in, isRes, defs.FHIRVersion())
			g := want{got.Kind, got.Type, got.ID, got.Version, got.Fragment, got.URL}
			if g != w {
				t.Errorf("%s: ParseReferenceFor(%q) = %+v, want %+v", v.name, c.in, g, w)
			}
		}
	}
	// ParseReference (la firma de siempre) no entiende la forma nueva: es la lectura de R4.
	if r := searchindex.ParseReference("Observation/123#pat", isRes); r.Kind != searchindex.KindUnknown || r.Fragment != "" {
		t.Errorf("ParseReference keeps the old reading: %+v", r)
	}
}

// TestSpecReferenceValueFragment: el valor de una consulta, en las dos escrituras.
func TestSpecReferenceValueFragment(t *testing.T) {
	for _, v := range versions {
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		ver := defs.FHIRVersion()
		for _, in := range []string{"Observation/123#pat", "http://example.org/fhir/Observation/123#pat"} {
			rv, err := searchindex.ParseReferenceValueFor(in, isRes, ver)
			if v.name != "R5" && in == "Observation/123#pat" {
				// R4 y R4B (§2.3.0.8): `Tipo/id#hijo` no es un id, una ruta ni una URL.
				_, oldErr := searchindex.ParseReferenceValue(in, isRes)
				if !errors.Is(err, searchindex.ErrInvalidValue) || !errors.Is(oldErr, searchindex.ErrInvalidValue) {
					t.Errorf("%s %q: %v / %v, want ErrInvalidValue", v.name, in, err, oldErr)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: %q: %v", v.name, in, err)
			}
			if v.name == "R5" && in == "Observation/123#pat" {
				if rv.Reference.Fragment != "pat" || rv.Reference.Type != "Observation" || rv.Reference.ID != "123" || rv.IDOnly {
					t.Errorf("R5 %q: %+v", in, rv)
				}
				if rv.Reference.URL != in {
					t.Errorf("R5 %q: URL %q", in, rv.Reference.URL)
				}
				continue
			}
			// Una URL absoluta con fragmento (las tres versiones), y la relativa en R4 y
			// R4B: la lectura es la de siempre, un canonical con fragmento; que sea de
			// este servidor lo decide la base al consultar.
			old, err := searchindex.ParseReferenceValue(in, isRes)
			if err != nil || rv != old {
				t.Errorf("%s %q: %+v / %v, want the reading of ParseReferenceValue %+v", v.name, in, rv, err, old)
			}
		}
		// «#» solo con una versión inválida (el historial va antes del fragmento).
		if v.name == "R5" {
			if _, err := searchindex.ParseReferenceValueFor("Observation/123#pat/_history/2", isRes, ver); err == nil {
				t.Errorf("R5: Observation/123#pat/_history/2 is invalid and was accepted")
			}
		}
	}
}

// TestSpecReferenceFragmentExtract: Extract guarda el fragmento y Reference.type
// (§2.3.0.1: el tipo del destino) aparte del contenedor; el parámetro con filtro de
// tipo (resolve() is X) no se adivina: advertencia incomplete.
func TestSpecReferenceFragmentExtract(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		const withType = `{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},"subject":{"reference":"Observation/123#pat","type":"Patient"}}`
		const noType = `{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},"subject":{"reference":"Observation/123#pat"}}`
		const plain = `{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},"subject":{"reference":"Patient/p","type":"Patient"}}`
		for _, c := range []struct {
			name, js, targetType string
		}{{"with type", withType, "Patient"}, {"without type", noType, ""}} {
			res := extract(t, e, c.js)
			refs := res.Index.References["subject"]
			if len(refs) != 1 {
				t.Fatalf("%s: %d entries: %+v", c.name, len(refs), refs)
			}
			got := refs[0]
			if v.name != "R5" {
				// R4 y R4B: no se entiende (§2.3.0.8): desconocida, con su advertencia.
				if got.Kind != searchindex.KindUnknown || got.URL != "Observation/123#pat" || got.Fragment != "" || got.TargetType != "" {
					t.Errorf("%s: %+v", c.name, got)
				}
				if !hasWarning(res, "subject") {
					t.Errorf("%s: unknown reference without a warning", c.name)
				}
				continue
			}
			if got.Kind != searchindex.KindRelative || got.Type != "Observation" || got.ID != "123" || got.Fragment != "pat" || got.URL != "Observation/123#pat" || got.TargetType != c.targetType {
				t.Errorf("%s: %+v", c.name, got)
			}
			// El parámetro con `resolve() is Patient` no puede decidir el tipo del
			// destino con el texto: ni lo adivina ni lo pierde sin avisar.
			if n := len(res.Index.References["patient"]); n != 0 {
				t.Errorf("%s: patient has %d entries, the type of the target is not decided from the text", c.name, n)
			}
			found := false
			for _, w := range res.Warnings {
				if w.Param == "patient" && w.Kind == searchindex.WarningIncomplete {
					found = true
				}
				if w.Param == "subject" && w.Kind == searchindex.WarningIncomplete {
					t.Errorf("%s: subject has no filter and must not be incomplete: %+v", c.name, w)
				}
			}
			if !found {
				t.Errorf("%s: no incomplete warning on patient: %+v", c.name, res.Warnings)
			}
		}
		// Control: una referencia sin fragmento no cambia (sin advertencia, `patient` indexado).
		res := extract(t, e, plain)
		if len(res.Index.References["patient"]) != 1 || hasWarning(res, "patient") {
			t.Errorf("control: %+v / %+v", res.Index.References["patient"], res.Warnings)
		}
		if got := res.Index.References["subject"][0]; got.TargetType != "" || got.Fragment != "" {
			t.Errorf("control: %+v", got)
		}
	})
}

// TestSpecReferenceFragmentOldResult: un Result escrito antes (la forma como
// KindUnknown con la URL entera) se lee igual, y el nuevo se serializa y vuelve.
func TestSpecReferenceFragmentOldResult(t *testing.T) {
	old := searchindex.Reference{Kind: searchindex.KindUnknown, URL: "Observation/123#pat"}
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var back searchindex.Reference
	if err := json.Unmarshal(b, &back); err != nil || back != old {
		t.Fatalf("old: %+v / %v", back, err)
	}
	if string(b) != `{"Kind":"unknown","Type":"","ID":"","Version":"","URL":"Observation/123#pat","IdentifierSystem":"","IdentifierValue":""}` {
		t.Errorf("the old form changed its serialization: %s", b)
	}
	fresh := searchindex.Reference{Kind: searchindex.KindRelative, Type: "Observation", ID: "123", URL: "Observation/123#pat", Fragment: "pat", TargetType: "Patient"}
	b, _ = json.Marshal(fresh)
	var back2 searchindex.Reference
	if err := json.Unmarshal(b, &back2); err != nil || back2 != fresh {
		t.Fatalf("new: %+v / %v", back2, err)
	}
}
