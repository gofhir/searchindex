package query_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// La versión de un canonical (plan 011b, D6; ADR-013). R4 §3.1.1.4.13 y
// references §2.3.0.5 («GET fhir/ValueSet?url=…&version=0.8»; «Servers SHOULD
// support version specific searching … by automatically detecting the presence
// of a |[version]»); R5 §3.2.1.6.2 y references §2.1.3.0.7 («|1.2 matches both
// versions 1.2.1 and 1.2.3-draft»). Cada esperado está escrito a mano.

const cvURL = "http://example.org/fhir/ValueSet/vs"

func valueSet(url, version string) string {
	v := ""
	if version != "" {
		v = `,"version":"` + version + `"`
	}
	return `{"resourceType":"ValueSet","status":"draft","url":"` + url + `"` + v + `}`
}

// matrix: para cada versión almacenada, qué consultas `url=U|q` la encuentran.
// R5 lee la versión parcial (uno o dos segmentos numéricos); R4 y R4B, solo la
// igual.
func TestSpecCanonicalVersionUrlSearch(t *testing.T) {
	stored := []string{"1.2", "1.2.1", "1.2.3-draft", "1.20", "1.2-draft", "1.2.0", "1.2.0.1", "1.2.0-draft", "2023-Q1", "10", "1", "1.0", "1.1", "2"}
	// por consulta: las versiones guardadas que casan, en R4/R4B y en R5.
	for _, c := range []struct {
		q        string
		r4, r5   []string
		sectionR string
	}{
		{"1.2", []string{"1.2"}, []string{"1.2", "1.2.1", "1.2.3-draft", "1.2.0", "1.2.0.1", "1.2.0-draft"}, "R5 references §2.1.3.0.7"},
		{"1", []string{"1"}, []string{"1", "1.2", "1.2.1", "1.2.3-draft", "1.20", "1.2-draft", "1.2.0", "1.2.0.1", "1.2.0-draft", "1.0", "1.1"}, "R5 references §2.1.3.0.7"},
		{"1.2.0", []string{"1.2.0"}, []string{"1.2.0"}, "tres segmentos: solo igual"},
		{"1.2.1", []string{"1.2.1"}, []string{"1.2.1"}, "tres segmentos: solo igual"},
		{"2023-Q1", []string{"2023-Q1"}, []string{"2023-Q1"}, "una versión opaca: solo igual"},
		{"1.2-draft", []string{"1.2-draft"}, []string{"1.2-draft"}, "una versión opaca: solo igual"},
		{"2", []string{"2"}, []string{"2"}, "un segmento sin hijos"},
		{"10", []string{"10"}, []string{"10"}, "10 no es hijo de 1"},
		{"1.20", []string{"1.20"}, []string{"1.20"}, "1.20 no es 1.2"},
		{"9", nil, nil, "ninguna"},
		{"1.2X", nil, nil, "mayúsculas: no se pliegan"},
	} {
		want := map[string][]string{"R4": c.r4, "R4B": c.r4, "R5": c.r5}
		eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
			e := envFor(t, v, defs)
			got := map[string]bool{}
			for _, sv := range stored {
				ok, err := e.match(t, "ValueSet", valueSet(cvURL, sv), "url", cvURL+"|"+c.q)
				if err != nil {
					t.Fatalf("%s: url=%s|%s on %s: %v", v.name, cvURL, c.q, sv, err)
				}
				got[sv] = ok
			}
			exp := map[string]bool{}
			for _, sv := range want[v.name] {
				exp[sv] = true
			}
			for _, sv := range stored {
				if got[sv] != exp[sv] {
					t.Errorf("%s (%s): url=U|%s on version %q = %v, want %v", v.name, c.sectionR, c.q, sv, got[sv], exp[sv])
				}
			}
		})
	}
}

// El OR separa cada valor por su cuenta: `A|1,B|2` no casa con A|2; sin versión
// la búsqueda por url ignora la versión del recurso (R4 references §2.3.0.5).
func TestSpecCanonicalVersionOr(t *testing.T) {
	const a, b = "http://example.org/ValueSet/a", "http://example.org/ValueSet/b"
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		e.want(t, "A|1 finds A at 1", true, "ValueSet", valueSet(a, "1"), "url", a+"|1,"+b+"|2")
		e.want(t, "B|2 finds B at 2", true, "ValueSet", valueSet(b, "2"), "url", a+"|1,"+b+"|2")
		e.want(t, "decoy: A at 2", false, "ValueSet", valueSet(a, "2"), "url", a+"|1,"+b+"|2")
		e.want(t, "decoy: B at 1", false, "ValueSet", valueSet(b, "1"), "url", a+"|1,"+b+"|2")
		e.want(t, "decoy: another URL at 1", false, "ValueSet", valueSet("http://example.org/ValueSet/c", "1"), "url", a+"|1,"+b+"|2")
		// Un valor con versión y otro sin ella.
		e.want(t, "a plain value ignores the version", true, "ValueSet", valueSet(b, "7"), "url", a+"|1,"+b)
		e.want(t, "no version at all", true, "ValueSet", valueSet(a, ""), "url", a)
		e.want(t, "url|version and a resource without a version", false, "ValueSet", valueSet(a, ""), "url", a+"|1")
		// Es un filtro más: AND con los demás.
		e.want(t, "AND with another parameter", true, "ValueSet", valueSet(a, "1"), "url", a+"|1", "status", "draft")
		e.want(t, "AND with another parameter (fails)", false, "ValueSet", valueSet(a, "1"), "url", a+"|1", "status", "active")
	})
}

// Un valor mal formado es un error de Parse, no un `|` escondido en el texto.
func TestSpecCanonicalVersionInvalidValues(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, bad := range []string{cvURL + "|", "|1", cvURL + "|1|2", cvURL + "|1,|", "|"} {
			if _, err := parse(t, defs, "ValueSet", "url", bad); !errors.Is(err, query.ErrInvalidValue) {
				t.Errorf("url=%q: %v, want ErrInvalidValue", bad, err)
			}
		}
		// Un «|» escapado es del texto de la URL: no hay versión.
		q, err := parse(t, defs, "ValueSet", "url", `http://example.org/a\|b`)
		f := mustOne(t, q, err)
		if f.VersionParam != nil || f.Values[0].CanonicalVersion != nil || *f.Values[0].URI != "http://example.org/a|b" {
			t.Errorf("escaped pipe: %+v", f)
		}
	})
}

// Solo los elementos uri «that act as canonical URL's» tienen la versión
// (R4 references §2.3.0.5): un uri de otro tipo de recurso conserva el «|» como
// texto, también `Device.url` de R5, que es una dirección y no un canonical.
func TestSpecCanonicalVersionOnlyOnCanonicalTypes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		const addr = "http://example.org/device|1"
		dev := `{"resourceType":"Device","url":"` + addr + `"}`
		// El «|» es parte del texto: casa con la dirección literal, y no con otra.
		e.want(t, "Device.url is literal text", true, "Device", dev, "url", addr)
		e.want(t, "Device.url, the part before the pipe", false, "Device", dev, "url", "http://example.org/device")
		q, err := parse(t, defs, "Device", "url", addr)
		if f := mustOne(t, q, err); f.VersionParam != nil || f.Values[0].CanonicalVersion != nil {
			t.Errorf("Device.url must not be split: %+v", f)
		}
		// En un recurso canónico, en cambio, el mismo texto es url|versión.
		e.want(t, "ValueSet.url|version", true, "ValueSet", valueSet("http://example.org/device", "1"), "url", addr)
	})
}

// Si el recurso canónico no tiene el parámetro de la versión, `url|v` no se
// puede resolver: ErrUnsupportedParameter, no un texto con un «|».
type noVersionDefs struct{ searchindex.Definitions }

func (d noVersionDefs) SearchParameters(rt string) []searchindex.SearchParameter {
	var out []searchindex.SearchParameter
	for _, sp := range d.Definitions.SearchParameters(rt) {
		if sp.Code != "version" {
			out = append(out, sp)
		}
	}
	return out
}

func TestSpecCanonicalVersionNeedsTheVersionParameter(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		if _, err := parse(t, noVersionDefs{defs}, "ValueSet", "url", cvURL+"|1"); !errors.Is(err, query.ErrUnsupportedParameter) {
			t.Errorf("without a version parameter: %v, want ErrUnsupportedParameter", err)
		}
		// Sin versión en el valor no hace falta.
		if _, err := parse(t, noVersionDefs{defs}, "ValueSet", "url", cvURL); err != nil {
			t.Errorf("url without version: %v", err)
		}
	})
}

// Una Definitions de R5 que no dice qué tipos son canónicos (sin la interfaz
// opcional) no adivina: `url|v` es ErrUnsupportedParameter. R4 y R4B tienen la
// lista de references y no la necesitan.
type plainDefs struct{ searchindex.Definitions }

func TestSpecCanonicalVersionWithoutCanonicalTypes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		_, err := parse(t, plainDefs{defs}, "ValueSet", "url", cvURL+"|1")
		if isR5(v) {
			if !errors.Is(err, query.ErrUnsupportedParameter) {
				t.Errorf("R5 without canonical types: %v, want ErrUnsupportedParameter", err)
			}
			return
		}
		if err != nil {
			t.Errorf("%s has the list of references: %v", v.name, err)
		}
	})
}

// El parámetro url con modificador no lee la versión: el «|» es del texto (R4
// §3.1.1.4.9, uri).
func TestSpecCanonicalVersionModifiersKeepThePipeAsText(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, key := range []string{"url:below", "url:above"} {
			q, err := parse(t, defs, "ValueSet", key, "http://example.org/a|1")
			if f := mustOne(t, q, err); f.VersionParam != nil || f.Values[0].CanonicalVersion != nil || *f.Values[0].URI != "http://example.org/a|1" {
				t.Errorf("%s: %+v", key, f)
			}
		}
	})
}

// Las referencias a un canonical: `questionnaire=U|v` por la versión de negocio,
// exacta en R4 y R4B y parcial en R5; `:below` con versión, en las tres.
func TestSpecCanonicalVersionReferences(t *testing.T) {
	const url = "http://example.org/fhir/questionnaire/q"
	qr := func(ref string) string {
		return `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + ref + `"}`
	}
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		r5 := isR5(v)
		for _, k := range []struct {
			name, entry, key, value string
			r4, r5                  bool
		}{
			// Sin :below: exacta en R4/R4B, parcial en R5.
			{"exact version", url + "|1.2", "questionnaire", url + "|1.2", true, true},
			{"partial matches 1.2.1 in R5", url + "|1.2.1", "questionnaire", url + "|1.2", false, true},
			{"partial matches 1.2.3-draft in R5", url + "|1.2.3-draft", "questionnaire", url + "|1.2", false, true},
			{"one segment matches 1.0 in R5", url + "|1.0", "questionnaire", url + "|1", false, true},
			{"1.2 is not 1.20", url + "|1.20", "questionnaire", url + "|1.2", false, false},
			{"1.2 is not 1.2-draft", url + "|1.2-draft", "questionnaire", url + "|1.2", false, false},
			{"three segments are exact", url + "|1.2.0.1", "questionnaire", url + "|1.2.0", false, false},
			{"opaque version", url + "|2023-Q1", "questionnaire", url + "|2023-Q1", true, true},
			{"opaque version is not a prefix", url + "|2023-Q1.1", "questionnaire", url + "|2023-Q1", false, false},
			{"no version in the entry", url, "questionnaire", url + "|1", false, false},
			{"no version in the query", url + "|1", "questionnaire", url, false, false},
			// :below con versión, en las tres (R4 §3.1.1.4.13, R5 §3.2.1.6.2).
			{"below |1 matches 1.0", url + "|1.0", "questionnaire:below", url + "|1", true, true},
			{"below |1 matches 1.1", url + "|1.1", "questionnaire:below", url + "|1", true, true},
			{"below |1 matches 1", url + "|1", "questionnaire:below", url + "|1", true, true},
			{"below |1 is not 10", url + "|10", "questionnaire:below", url + "|1", false, false},
			{"below |1 is not 2.0", url + "|2.0", "questionnaire:below", url + "|1", false, false},
			{"below |1.2 matches 1.2.9", url + "|1.2.9", "questionnaire:below", url + "|1.2", true, true},
			{"below |1.2.0 is exact", url + "|1.2.0.1", "questionnaire:below", url + "|1.2.0", false, false},
			{"below, opaque version", url + "|2023-Q1", "questionnaire:below", url + "|2023-Q1", true, true},
			{"below with a version needs a versioned entry", url, "questionnaire:below", url + "|1", false, false},
			{"below without version matches every version", url + "|7.1", "questionnaire:below", url, true, true},
			{"below, other URL", "http://example.org/other|1.0", "questionnaire:below", url + "|1", false, false},
			// El fragmento (references «Canonical Reference and Fragments»).
			{"fragment, the same", url + "|1.0#vs1", "questionnaire", url + "|1.0#vs1", true, true},
			{"fragment, query without it", url + "|1.0#vs1", "questionnaire", url + "|1.0", false, false},
			{"fragment, entry without it", url + "|1.0", "questionnaire", url + "|1.0#vs1", false, false},
			{"fragment, another one", url + "|1.0#vs1", "questionnaire", url + "|1.0#vs2", false, false},
			{"fragment without version", url + "#vs1", "questionnaire", url + "#vs1", true, true},
			{"fragment and a partial version", url + "|1.2.1#vs1", "questionnaire", url + "|1.2#vs1", false, true},
			{"fragment-only entry", "#vs1", "questionnaire", "#vs1", true, true},
			{"fragment-only entry, other fragment", "#vs1", "questionnaire", "#vs2", false, false},
			{"below keeps the fragment", url + "|1.0#vs1", "questionnaire:below", url + "|1#vs1", true, true},
			{"below does not match another fragment", url + "|1.0#vs1", "questionnaire:below", url + "|1#vs2", false, false},
			{"below without fragment is not below a fragment", url + "|1.0#vs1", "questionnaire:below", url, false, false},
		} {
			want := k.r4
			if r5 {
				want = k.r5
			}
			e.want(t, k.name, want, "QuestionnaireResponse", qr(k.entry), k.key, k.value)
		}
	})
}

// datatypes.html (canonical): «Like other URIs, elements of type canonical may
// also have #fragment references», y una URN es un URI: `urn:oid:1.2.3#q` se
// separa en URL y fragmento igual que una URL http, en la extracción y en la
// consulta, y casa consigo mismo (con y sin versión). Hallazgo 7 de la ronda 3.
func TestSpecCanonicalURNWithFragmentMatchesItself(t *testing.T) {
	qr := func(ref string) string {
		return `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + ref + `"}`
	}
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, k := range []struct {
			name, entry, value string
			want               bool
		}{
			{"oid with fragment", "urn:oid:1.2.3#q", "urn:oid:1.2.3#q", true},
			{"uuid with fragment", "urn:uuid:53fefa32-fcbb-4ff8-8a92-55ee120877b7#q", "urn:uuid:53fefa32-fcbb-4ff8-8a92-55ee120877b7#q", true},
			{"oid with version and fragment", "urn:oid:1.2.3|1.0#q", "urn:oid:1.2.3|1.0#q", true},
			{"oid, another fragment", "urn:oid:1.2.3#q", "urn:oid:1.2.3#z", false},
			{"oid, query without the fragment", "urn:oid:1.2.3#q", "urn:oid:1.2.3", false},
			{"oid, entry without the fragment", "urn:oid:1.2.3", "urn:oid:1.2.3#q", false},
			{"oid without fragment", "urn:oid:1.2.3", "urn:oid:1.2.3", true},
		} {
			e.want(t, k.name, k.want, "QuestionnaireResponse", qr(k.entry), "questionnaire", k.value)
		}
	})
}

// Un Result escrito antes de la 011b trae el fragmento dentro de URL o de
// Version: se lee igual que el nuevo.
func TestSpecCanonicalVersionOldIndexes(t *testing.T) {
	const url = "http://example.org/fhir/questionnaire/q"
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		old := func(ref searchindex.Reference) searchindex.Result {
			res := e.extract(t, "QuestionnaireResponse", `{"resourceType":"QuestionnaireResponse","status":"completed"}`)
			res.Index.References = map[string][]searchindex.Reference{"questionnaire": {ref}}
			return res
		}
		for _, k := range []struct {
			name  string
			ref   searchindex.Reference
			value string
			ok    bool
		}{
			{"fragment in Version", searchindex.Reference{Kind: searchindex.KindCanonical, URL: url, Version: "1.0#vs1"}, url + "|1.0#vs1", true},
			{"fragment in Version, no fragment asked", searchindex.Reference{Kind: searchindex.KindCanonical, URL: url, Version: "1.0#vs1"}, url + "|1.0", false},
			{"fragment in URL", searchindex.Reference{Kind: searchindex.KindCanonical, URL: url + "#vs1"}, url + "#vs1", true},
			{"fragment-only in URL", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "#vs1"}, "#vs1", true},
			{"new form", searchindex.Reference{Kind: searchindex.KindCanonical, URL: url, Version: "1.0", Fragment: "vs1"}, url + "|1.0#vs1", true},
		} {
			got, err := query.Match(old(k.ref), e.parseQ(t, "QuestionnaireResponse", nil, "questionnaire", k.value))
			if err != nil || got != k.ok {
				t.Errorf("%s: %v, %v; want %v", k.name, got, err, k.ok)
			}
		}
	})
}

// R5 §3.2.1.5.5.1: :above sobre un canonical sería una comparación de
// versiones, que exige un esquema de versiones conocido y el índice no lo guarda:
// ErrUnsupportedParameter. En R4 y R4B, :above sobre una referencia es la
// jerarquía (R4 §3.1.1.4.14), del tipo destino: Questionnaire no tiene
// (plan 011b, D7), ErrInvalidModifier.
func TestSpecCanonicalVersionAbove(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		for _, val := range []string{cvURL + "|1.2", cvURL + "|1", cvURL + "#frag", "http://example.org/Questionnaire/q?x=1|2"} {
			_, err := parse(t, defs, "QuestionnaireResponse", "questionnaire:above", val)
			switch {
			case isR5(v) && !errors.Is(err, query.ErrUnsupportedParameter):
				t.Errorf("%s: :above=%q: %v, want ErrUnsupportedParameter", v.name, val, err)
			case !isR5(v) && !errors.Is(err, query.ErrInvalidModifier):
				t.Errorf("%s: :above=%q: %v, want ErrInvalidModifier (no hierarchy)", v.name, val, err)
			}
		}
		// Un valor que no es un canonical: la jerarquía del destino, que
		// Questionnaire no tiene, en las tres.
		for _, val := range []string{"Location/42", "42"} {
			if _, err := parse(t, defs, "QuestionnaireResponse", "questionnaire:above", val); !errors.Is(err, query.ErrInvalidModifier) {
				t.Errorf("%s: :above=%q: %v, want ErrInvalidModifier", v.name, val, err)
			}
		}
		// :below sobre un valor que no es un canonical, también.
		for _, val := range []string{"Location/42", "42"} {
			if _, err := parse(t, defs, "QuestionnaireResponse", "questionnaire:below", val); !errors.Is(err, query.ErrInvalidModifier) {
				t.Errorf("%s: :below=%q: %v, want ErrInvalidModifier", v.name, val, err)
			}
		}
	})
}

// Por canonical: el `Value` de la consulta lleva la URL, la versión y el
// fragmento separados.
func TestSpecCanonicalVersionParsedValue(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		for _, c := range []struct{ in, url, version, fragment string }{
			{cvURL + "|1.2#frag", cvURL, "1.2", "frag"},
			{cvURL + "|1.2", cvURL, "1.2", ""},
			{cvURL + "#frag", cvURL, "", "frag"},
		} {
			q, err := parse(t, defs, "QuestionnaireResponse", "questionnaire", c.in)
			r := mustOne(t, q, err).Values[0].Reference.Reference
			if r.URL != c.url || r.Version != c.version || r.Fragment != c.fragment || r.Kind != searchindex.KindCanonical {
				t.Errorf("%s: %+v, want (%s, %s, %s)", c.in, r, c.url, c.version, c.fragment)
			}
		}
	})
}

// Una cadena: la versión también se lee en el último eslabón
// (`focus:ValueSet.url=U|1.2` sobre Task, R4 §3.1.1.4.15).
func TestSpecCanonicalVersionChained(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "ValueSet", "v121", "1", res("ValueSet", "v121", fmt.Sprintf(`"status":"draft","url":%q,"version":"1.2.1"`, cvURL)))
		w.add(t, "ValueSet", "v20", "1", res("ValueSet", "v20", fmt.Sprintf(`"status":"draft","url":%q,"version":"2.0"`, cvURL)))
		task := func(id string) string {
			return res("Task", "t1", `"status":"requested","intent":"order","focus":{"reference":"ValueSet/`+id+`"}`)
		}
		// Exacta en R4 y R4B; parcial en R5.
		w.want(t, "1.2 against 1.2.1", isR5(v), "Task", "t1", task("v121"), "focus:ValueSet.url", cvURL+"|1.2")
		w.want(t, "1.2.1 against 1.2.1", true, "Task", "t1", task("v121"), "focus:ValueSet.url", cvURL+"|1.2.1")
		w.want(t, "1.2 against 2.0", false, "Task", "t1", task("v20"), "focus:ValueSet.url", cvURL+"|1.2")
		w.want(t, "2.0 against 2.0", true, "Task", "t1", task("v20"), "focus:ValueSet.url", cvURL+"|2.0")
	})
}
