package searchindex_test

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/query"
)

// Recursos contenidos en Extract (plan 011a, D5b): R4 §3.1.1.5.5 y R5
// §3.2.1.7.8.4, «chained parameters will be evaluated inside contained
// resources». Result.Contained trae cada contenido indexado con los parámetros
// de su propio tipo, por su id local.

const withContained = `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":{"reference":"#p"},
  "contained":[
    {"resourceType":"Patient","id":"p","name":[{"family":"Peter"}],"birthDate":"2000-01-01","managingOrganization":{"reference":"#org"}},
    {"resourceType":"Organization","id":"org","name":"Hospital","partOf":{"reference":"#"}}]}`

func TestExtractContainedIndexesEachContained(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, withContained)
		if !r.ContainedIndexed {
			t.Error("ContainedIndexed is false")
		}
		if len(r.Contained) != 2 {
			t.Fatalf("%d contained resources, want 2: %v", len(r.Contained), r.Contained)
		}
		p, org := r.Contained["p"], r.Contained["org"]
		if p.Type != "Patient" || org.Type != "Organization" {
			t.Errorf("types %q and %q", p.Type, org.Type)
		}
		// Los parámetros de su propio tipo: Patient.name (string), Patient.birthdate
		// (date), Patient.organization (reference al contenido #org).
		if got := p.Index.Strings["name"]; len(got) != 1 || got[0].Normalized != "peter" {
			t.Errorf("Patient name: %+v", got)
		}
		if got := p.Index.Dates["birthdate"]; len(got) != 1 || got[0].Start.Year() != 2000 {
			t.Errorf("Patient birthdate: %+v", got)
		}
		if got := p.Index.References["organization"]; len(got) != 1 || got[0].Kind != searchindex.KindContained || got[0].ID != "org" {
			t.Errorf("Patient organization: %+v", got)
		}
		if got := org.Index.Strings["name"]; len(got) != 1 || got[0].Normalized != "hospital" {
			t.Errorf("Organization name: %+v", got)
		}
		// `#` es el contenedor: Kind contained con id vacío.
		if got := org.Index.References["partof"]; len(got) != 1 || got[0].Kind != searchindex.KindContained || got[0].ID != "" {
			t.Errorf("Organization partof: %+v", got)
		}
		// No están en el índice del contenedor: un contenido no es un resultado de búsqueda.
		if _, ok := r.Index.Strings["name"]; ok {
			t.Errorf("the container's index has a name from a contained resource: %+v", r.Index.Strings["name"])
		}
		if _, ok := r.Index.Dates["birthdate"]; ok {
			t.Error("the container's index has a birthdate from a contained resource")
		}
		// El contenedor conserva su propia referencia al contenido.
		if got := r.Index.References["subject"]; len(got) != 1 || got[0].Kind != searchindex.KindContained || got[0].ID != "p" {
			t.Errorf("container subject: %+v", got)
		}
	})
}

func TestExtractContainedWithoutContained(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		for name, js := range map[string]string{
			"no contained":    `{"resourceType":"Patient","id":"1"}`,
			"empty contained": `{"resourceType":"Patient","id":"1","contained":[]}`,
		} {
			r := extract(t, e, js)
			if !r.ContainedIndexed || len(r.Contained) != 0 {
				t.Errorf("%s: indexed %v, %d contained", name, r.ContainedIndexed, len(r.Contained))
			}
		}
	})
}

// Un contenido sin id no se puede referir y se guarda por su posición (plan
// 011b, D8; TestExtractContainedByPosition); con un id repetido
// (inválido) queda el primero; uno de un tipo sin parámetros queda con su tipo y
// un índice vacío.
func TestExtractContainedEdgeCases(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"contained":[
		  {"resourceType":"Patient","name":[{"family":"NoID"}]},
		  {"resourceType":"Patient","id":"a","name":[{"family":"First"}]},
		  {"resourceType":"Patient","id":"a","name":[{"family":"Second"}]},
		  {"resourceType":"NotAResource","id":"z"},
		  {"id":"notype"}]}`)
		if len(r.Contained) != 2 {
			t.Fatalf("contained: %v", r.Contained)
		}
		if got := r.Contained["a"].Index.Strings["name"]; len(got) != 1 || got[0].Normalized != "first" {
			t.Errorf("a repeated id: %+v", got)
		}
		if z := r.Contained["z"]; z.Type != "NotAResource" || len(z.Index.Strings) != 0 {
			t.Errorf("a type without parameters: %+v", z)
		}
	})
}

// El dato malo de un contenido es una advertencia de ese contenido, no del
// contenedor.
func TestExtractContainedWarningsStayWithTheContained(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"contained":[
		  {"resourceType":"Patient","id":"p","birthDate":"2020-13-45"}]}`)
		p := r.Contained["p"]
		found := false
		for _, w := range p.Warnings {
			if w.Param == "birthdate" && w.Kind == searchindex.WarningIncomplete {
				found = true
			}
		}
		if !found {
			t.Errorf("the contained resource has no warning for its birthdate: %+v", p.Warnings)
		}
		for _, w := range r.Warnings {
			if w.Param == "birthdate" {
				t.Errorf("the container carries the contained resource's warning: %+v", w)
			}
		}
	})
}

// resultBefore011 es la forma de Result antes de la 011a: sin Contained ni
// ContainedIndexed.
type resultBefore011 struct {
	Index    searchindex.Index
	Warnings []searchindex.Warning
}

// Plan 011a, criterio 4: la ida y vuelta de un Result serializado. Un Result
// guardado antes del 011 y uno nuevo, cada uno con su esperado explícito para
// `#id`: el viejo es ErrIndeterminate (no prueba que no haya contenidos) y el
// nuevo, el valor. El dorado de Extract no basta: resume solo la extracción de
// primer nivel.
func TestResultRoundTripOldAndNew(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		var medRef, ingredient string
		switch v.name {
		case "R5":
			medRef = `"medication":{"reference":{"reference":"#m1"}}`
			ingredient = `"ingredient":[{"item":{"concept":{"coding":[{"system":"http://x","code":"abc"}]}}}]`
		default:
			medRef = `"medicationReference":{"reference":"#m1"}`
			ingredient = `"ingredient":[{"itemCodeableConcept":{"coding":[{"system":"http://x","code":"abc"}]}}]`
		}
		js := `{"resourceType":"MedicationRequest","status":"active","intent":"order",` + medRef +
			`,"contained":[{"resourceType":"Medication","id":"m1",` + ingredient + `}]}`
		fresh := extract(t, e, js)
		q, err := query.Parse(defs, e.Unsupported(), "MedicationRequest", []query.Param{{Key: "medication.ingredient-code", Value: "abc"}})
		if err != nil {
			t.Fatal(err)
		}
		roundTrip := func(in any) searchindex.Result {
			var buf bytes.Buffer
			if err := gob.NewEncoder(&buf).Encode(in); err != nil {
				t.Fatal(err)
			}
			var out searchindex.Result
			if err := gob.NewDecoder(&buf).Decode(&out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		// Uno nuevo: sobrevive entero y casa.
		got := roundTrip(fresh)
		if !got.ContainedIndexed || len(got.Contained) != 1 || !reflect.DeepEqual(got.Contained, fresh.Contained) {
			t.Errorf("the new Result after a round trip: indexed %v, %+v", got.ContainedIndexed, got.Contained)
		}
		if ok, err := query.Match(got, q); err != nil || !ok {
			t.Errorf("the new Result after a round trip: %v, %v; want a match", ok, err)
		}
		// Uno guardado antes del 011a: no tiene ninguno de los dos campos.
		old := roundTrip(resultBefore011{Index: fresh.Index, Warnings: fresh.Warnings})
		if old.ContainedIndexed || len(old.Contained) != 0 {
			t.Fatalf("a Result stored before 011a: indexed %v, %d contained", old.ContainedIndexed, len(old.Contained))
		}
		if ok, err := query.Match(old, q); ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("the old Result: %v, %v; want ErrIndeterminate", ok, err)
		}
		// El mismo Result nuevo, pero reextraído sin contenidos: ContainedIndexed
		// verdadero y sin el id es una referencia colgante, un false.
		bare := extract(t, e, `{"resourceType":"MedicationRequest","status":"active","intent":"order",`+medRef+`}`)
		if ok, err := query.Match(roundTrip(bare), q); ok || err != nil {
			t.Errorf("indexed without that contained: %v, %v; want a false", ok, err)
		}
	})
}

var _ = definitions.R4

// Un contenido evaluado solo no ve a sus hermanos: R5 references.html
// §2.1.3.0.10, «#x» dentro de un contenido nombra a otro contenido del mismo
// contenedor y «#», al contenedor. Encounter.patient es
// `subject.where(resolve() is Patient)`: solo se indexa si la referencia se
// resuelve a un Patient.
func TestExtractContainedSiblings(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"contained":[
		  {"resourceType":"Patient","id":"p","active":true},
		  {"resourceType":"Organization","id":"o"},
		  {"resourceType":"Encounter","id":"ok","status":"finished","subject":{"reference":"#p"}},
		  {"resourceType":"Encounter","id":"other-type","status":"finished","subject":{"reference":"#o"}},
		  {"resourceType":"Encounter","id":"dangling","status":"finished","subject":{"reference":"#nope"}}]}`)
		for id, want := range map[string]int{"ok": 1, "other-type": 0, "dangling": 0} {
			if got := r.Contained[id].Index.References["patient"]; len(got) != want {
				t.Errorf("%s: patient = %+v, want %d entries", id, got, want)
			}
		}
		// `#` es el contenedor: aquí un Patient.
		c := extract(t, e, `{"resourceType":"Patient","id":"p","contained":[
		  {"resourceType":"Encounter","id":"e","status":"finished","subject":{"reference":"#"}}]}`)
		if got := c.Contained["e"].Index.References["patient"]; len(got) != 1 || got[0].Kind != searchindex.KindContained || got[0].ID != "" {
			t.Errorf("the container: patient = %+v", got)
		}
	})
}

// json.html: «cont\u0061ined» es la clave `contained`. El atajo de bytes de
// Extract no la ve; sin esta lectura el Result quedaría con ContainedIndexed y
// sin sus contenidos.
func TestExtractContainedEscapedKey(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"cont\u0061ined":[
		  {"resourceType":"Patient","id":"p","active":true}]}`)
		if !r.ContainedIndexed || r.Contained["p"].Type != "Patient" {
			t.Errorf("indexed %v, contained %+v", r.ContainedIndexed, r.Contained)
		}
		// Un \u en otro lugar (un valor) no cambia nada.
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"caf\u00e9"}}`)
		if !r.ContainedIndexed || len(r.Contained) != 0 {
			t.Errorf("a value with an escape: indexed %v, contained %+v", r.ContainedIndexed, r.Contained)
		}
	})
}

// R5 references.html §2.1.3.0.10: desde un contenido, «#» es el contenedor, con
// su tipo y su id (R4: «For a resource that references the container, the
// reference is "#"»). `resolve().id` del contenido que lo referencia da el id
// del contenedor, y la de un hermano `#sib`, el del hermano.
func TestExtractContainedContainerID(t *testing.T) {
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e, err := searchindex.New(searchindex.Config{Definitions: syntheticDefs{defs, []searchindex.SearchParameter{
				{Code: "owner", Type: "token", Expression: "Encounter.subject.resolve().id"},
			}}, Model: v.model})
			if err != nil {
				t.Fatal(err)
			}
			r := extract(t, e, `{"resourceType":"Patient","id":"outer","contained":[{"resourceType":"Patient","id":"sib"},{"resourceType":"Encounter","id":"a","subject":{"reference":"#sib"}},{"resourceType":"Encounter","id":"b","subject":{"reference":"#"}}]}`)
			for id, want := range map[string]string{"a": "sib", "b": "outer"} {
				got := r.Contained[id].Index.Tokens["owner"]
				if len(got) != 1 || got[0].Code != want {
					t.Errorf("%s: resolve().id = %+v, want %q", id, got, want)
				}
			}
		})
	}
}

// resource.html#contained (dom-2): un contenido no puede traer otro `contained`.
// El armado del oráculo no mete en un contenedor un destino, un origen ni un
// señuelo que ya lo tenga, y los señuelos tienen otros ids que el del destino.
func TestChainOracleContainInDom2(t *testing.T) {
	plain := func(id string) *cNode {
		return &cNode{typ: "Patient", id: id, in: oracleInput{rt: "Patient", raw: []byte(`{"resourceType":"Patient","id":"` + id + `","active":true}`)}}
	}
	nested := &cNode{typ: "Patient", id: "n", in: oracleInput{rt: "Patient", raw: []byte(`{"resourceType":"Patient","id":"n","contained":[{"resourceType":"Patient","id":"z"}]}`)}}
	o := &cNode{typ: "Observation", id: "o", in: oracleInput{rt: "Observation", raw: []byte(`{"resourceType":"Observation","id":"o","subject":{"reference":"Patient/t"}}`)}}
	tg := plain("t")
	if _, ok := containIn(o, nested, "c1", nil); ok {
		t.Error("a target with its own contained was embedded")
	}
	nested.id = "t"
	nested.in.raw = []byte(`{"resourceType":"Patient","id":"t","contained":[{"resourceType":"Patient","id":"z"}]}`)
	if _, ok := containIn(o, nested, "c1", nil); ok {
		t.Error("a target with its own contained was embedded")
	}
	out, ok := containIn(o, tg, "c1", []*cNode{plain("d1"), plain("d2"), nested})
	if !ok {
		t.Fatal("not embedded")
	}
	var top struct{ Contained []struct{ ID string } }
	if err := json.Unmarshal(out, &top); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range top.Contained {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"c0", "c1", "c2"}) {
		t.Errorf("contained ids %v: want decoy c0, the target c1 and decoy c2 (without the nested one)", ids)
	}
	if bytes.Count(out, []byte(`"contained"`)) != 1 {
		t.Errorf("a nested contained in %s", out)
	}
	// dom-3 (resource.html#contained): cada contenido se refiere desde fuera de
	// `contained`: el destino, desde el elemento reescrito; los señuelos, desde
	// una extensión del contenedor.
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(out, &parts); err != nil {
		t.Fatal(err)
	}
	delete(parts, "contained")
	rest, _ := json.Marshal(parts)
	for _, id := range ids {
		if !bytes.Contains(rest, []byte(`"#`+id+`"`)) {
			t.Errorf("contained %s is not referred to from the container (dom-3): %s", id, rest)
		}
	}
	// dom-2 se lee de la clave decodificada: la clave escapada es la misma.
	escaped := &cNode{typ: "Patient", id: "t", in: oracleInput{rt: "Patient", raw: []byte(`{"resourceType":"Patient","id":"t","cont\u0061ined":[{"resourceType":"Patient","id":"z"}]}`)}}
	if _, ok := containIn(o, escaped, "c1", nil); ok {
		t.Error("a target with an escaped contained key was embedded")
	}
}

// Un tipo sin `contained` (Bundle y Parameters no son DomainResource) no lo
// indexa aunque sus entradas lo tengan; Patient y Observation sí lo tienen.
func TestExtractContainedAbsentFromType(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Bundle","type":"collection","entry":[
		  {"resource":{"resourceType":"Observation","id":"o","status":"final","code":{"text":"x"},
		    "contained":[{"resourceType":"Patient","id":"p","active":true}]}}]}`)
		if !r.ContainedIndexed || len(r.Contained) != 0 {
			t.Errorf("Bundle: indexed %v, contained %+v", r.ContainedIndexed, r.Contained)
		}
		r = extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"contained":[
		  {"resourceType":"Patient","id":"p","active":true}]}`)
		if !r.ContainedIndexed || r.Contained["p"].Type != "Patient" {
			t.Errorf("Observation: indexed %v, contained %+v", r.ContainedIndexed, r.Contained)
		}
	})
}

// Plan 011b, D8: un contenido sin id es buscable (_contained). El ejemplo
// oficial (R4 y R4B references §2.3.0.8, R5 §2.1.3.0.10) trae un Provenance sin
// id que referencia `#`. Se guarda por su posición en `contained`, en un
// espacio de claves aparte (ContainedAt) que ningún `#x` resuelve, y Extract
// marca ContainedByPosition.
func TestExtractContainedByPosition(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","id":"p","contained":[
		  {"resourceType":"Organization","id":"o","name":"Org"},
		  {"resourceType":"Provenance","target":[{"reference":"#"}],"recorded":"2020-01-01T00:00:00Z"},
		  {"resourceType":"Organization","name":"Anon"},
		  {"id":"notype"},
		  {"resourceType":"Organization","id":"","name":"EmptyID"}]}`)
		if !r.ContainedByPosition || !r.ContainedIndexed {
			t.Fatalf("marks: byPosition %v, indexed %v", r.ContainedByPosition, r.ContainedIndexed)
		}
		if len(r.Contained) != 1 || r.Contained["o"].Type != "Organization" {
			t.Errorf("by id: %v", r.Contained)
		}
		if len(r.ContainedAt) != 3 {
			t.Fatalf("by position: %v", r.ContainedAt)
		}
		if p := r.ContainedAt[1]; p.Type != "Provenance" || len(p.Index.References["target"]) != 1 || p.Index.References["target"][0].Kind != searchindex.KindContained || p.Index.References["target"][0].ID != "" {
			t.Errorf("the Provenance at 1: %+v", p)
		}
		if a := r.ContainedAt[2]; a.Type != "Organization" || len(a.Index.Strings["name"]) != 1 || a.Index.Strings["name"][0].Normalized != "anon" {
			t.Errorf("the Organization at 2: %+v", a)
		}
		if a := r.ContainedAt[4]; a.Type != "Organization" || len(a.Index.Strings["name"]) != 1 {
			t.Errorf("an empty id is no id: %+v", a)
		}
		// Un contenido sin id no está en el espacio de los `#x`.
		for id := range r.Contained {
			if id == "" {
				t.Error("an empty key in Contained")
			}
		}
		// Sin contenidos, la marca está igual: no hay nada que buscar.
		none := extract(t, e, `{"resourceType":"Patient","id":"p"}`)
		if !none.ContainedByPosition || len(none.ContainedAt) != 0 {
			t.Errorf("without contained: %v %v", none.ContainedByPosition, none.ContainedAt)
		}
	})
}

// resultBefore011b es la forma de Result de la 011a: con Contained y
// ContainedIndexed, sin ContainedAt ni ContainedByPosition.
type resultBefore011b struct {
	Index            searchindex.Index
	Warnings         []searchindex.Warning
	Contained        map[string]searchindex.ContainedResource
	ContainedIndexed bool
}

// Plan 011b, D8: la ida y vuelta de lo nuevo, en gob y en JSON, y la lectura de
// un Result de la 011a, que MatchContained trata como indeterminado.
func TestResultRoundTripContainedByPosition(t *testing.T) {
	forEachVersion(t, func(t *testing.T, v version, e *searchindex.Extractor) {
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		js := `{"resourceType":"Patient","id":"p","contained":[
		  {"resourceType":"Provenance","target":[{"reference":"#"}],"recorded":"2020-01-01T00:00:00Z"},
		  {"resourceType":"Organization","id":"o","name":"Org"}]}`
		fresh := extract(t, e, js)
		q, err := query.Parse(defs, e.Unsupported(), "Provenance", []query.Param{{Key: "target", Value: "Patient/p"}, {Key: "_contained", Value: "true"}})
		if err != nil {
			t.Fatal(err)
		}
		gobTrip := func(in any) searchindex.Result {
			var buf bytes.Buffer
			if err := gob.NewEncoder(&buf).Encode(in); err != nil {
				t.Fatal(err)
			}
			var out searchindex.Result
			if err := gob.NewDecoder(&buf).Decode(&out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		jsonTrip := func(in any) searchindex.Result {
			b, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			var out searchindex.Result
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		for name, trip := range map[string]func(any) searchindex.Result{"gob": gobTrip, "json": jsonTrip} {
			got := trip(fresh)
			if !got.ContainedByPosition || !reflect.DeepEqual(got.ContainedAt, fresh.ContainedAt) || !reflect.DeepEqual(got.Contained, fresh.Contained) {
				t.Errorf("%s: the new Result after a round trip: %+v", name, got)
			}
			m, err := query.MatchContained(got, q, query.Identity("Patient", "p"))
			if err != nil || len(m) != 1 || !m[0].ByPosition() || m[0].Position != 0 {
				t.Errorf("%s: MatchContained after a round trip: %v, %v", name, m, err)
			}
			// Un Result de la 011a (sin los dos campos nuevos) se lee, y es indeterminado.
			old := trip(resultBefore011b{Index: fresh.Index, Warnings: fresh.Warnings, Contained: fresh.Contained, ContainedIndexed: true})
			if old.ContainedByPosition || len(old.ContainedAt) != 0 || !old.ContainedIndexed || len(old.Contained) != 1 {
				t.Fatalf("%s: a 011a Result: %+v", name, old)
			}
			if _, err := query.MatchContained(old, q, query.Identity("Patient", "p")); !errors.Is(err, query.ErrIndeterminate) {
				t.Errorf("%s: a 011a Result: %v; want ErrIndeterminate", name, err)
			}
		}
		// El JSON de un Result de la 011a, escrito a mano: sin ninguno de los dos campos.
		var old searchindex.Result
		if err := json.Unmarshal([]byte(`{"Index":{},"ContainedIndexed":true,"Contained":{"o":{"Type":"Organization"}}}`), &old); err != nil {
			t.Fatal(err)
		}
		if old.ContainedByPosition || old.ContainedAt != nil || len(old.Contained) != 1 {
			t.Errorf("hand-written JSON: %+v", old)
		}
	})
}
