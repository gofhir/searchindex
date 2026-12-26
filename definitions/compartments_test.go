package definitions_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"testing"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
)

// Las CompartmentDefinition de los datos embebidos (plan 011, D7 y D8). El
// esperado sale de un lector mínimo de los .tgz del núcleo, escrito desde la
// estructura de la especificación (CompartmentDefinition.resource.code y
// .param, compartmentdefinition.html), sin pasar por definitions ni fhirpkg.

var coreTgz = map[string]string{"r4": "hl7.fhir.r4.core-4.0.1.tgz", "r4b": "hl7.fhir.r4b.core-4.3.0.tgz", "r5": "hl7.fhir.r5.core-5.0.0.tgz"}

const compartmentBase = "http://hl7.org/fhir/CompartmentDefinition/"

// specCompartments lee las CompartmentDefinition de un package: por canonical,
// el code y, por tipo, los param (los tipos sin param no pertenecen).
func specCompartments(t *testing.T, name string) map[string]searchindex.CompartmentDefinition {
	t.Helper()
	out := map[string]searchindex.CompartmentDefinition{}
	forEachTgzFile(t, filepath.Join(packagesDir(t), coreTgz[name]), func(file string, raw []byte) {
		var d struct {
			ResourceType string `json:"resourceType"`
			URL          string `json:"url"`
			Code         string `json:"code"`
			Resource     []struct {
				Code  string   `json:"code"`
				Param []string `json:"param"`
			} `json:"resource"`
		}
		if json.Unmarshal(raw, &d) != nil || d.ResourceType != "CompartmentDefinition" {
			return
		}
		c := searchindex.CompartmentDefinition{URL: d.URL, Code: d.Code}
		for _, r := range d.Resource {
			if len(r.Param) > 0 {
				if c.Params == nil {
					c.Params = map[string][]string{}
				}
				c.Params[r.Code] = append(c.Params[r.Code], r.Param...)
			}
		}
		out[d.URL] = c
	})
	return out
}

// TestCompartmentEmbeddedMatchesSpecReader: los datos embebidos de cada versión
// traen exactamente las CompartmentDefinition del package, cada una por su
// canonical (D8).
func TestCompartmentEmbeddedMatchesSpecReader(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			want := specCompartments(t, name)
			if len(want) != 6 {
				t.Fatalf("the reader found %d CompartmentDefinition in the core package, want 6 (plan 011, §1.3)", len(want))
			}
			got := set.Compartments()
			if len(got) != len(want) {
				t.Fatalf("embedded: %d CompartmentDefinition, want %d", len(got), len(want))
			}
			for url, w := range want {
				g, ok := set.Compartment(url)
				if !ok {
					t.Errorf("%s is not embedded", url)
					continue
				}
				if !reflect.DeepEqual(g, w) {
					t.Errorf("%s: embedded %+v, spec reader %+v", url, g, w)
				}
			}
		})
	}
}

// TestCompartmentSpecRows fija las filas que el plan 011 cita (§1.3) y las que
// la especificación da como ejemplo, escritas a mano: el compartimento Patient
// de R4 y R4B no tiene {def} en su fila Patient y el de R5 sí; Encounter,
// RelatedPerson y Practitioner lo tienen en las tres.
func TestCompartmentSpecRows(t *testing.T) {
	type row struct {
		def, typ string
		want     []string
	}
	common := []row{
		{"patient", "Observation", []string{"subject", "performer"}}, // R4 §5.6.2 y compartmentdefinition-patient
		{"patient", "Encounter", []string{"patient"}},
		{"encounter", "Encounter", []string{searchindex.CompartmentSelf}},
		{"encounter", "Observation", []string{"encounter"}},
		{"relatedPerson", "Patient", []string{"link"}},
		{"practitioner", "Patient", []string{"general-practitioner"}},
		{"device", "Observation", []string{"subject", "device"}},
		{"device", "Encounter", nil},
	}
	extra := map[string][]row{
		"r4":  {{"patient", "Patient", []string{"link"}}},
		"r4b": {{"patient", "Patient", []string{"link"}}},
		"r5":  {{"patient", "Patient", []string{searchindex.CompartmentSelf, "link"}}},
	}
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range slices.Concat(common, extra[name]) {
				c, ok := set.Compartment(compartmentBase + r.def)
				if !ok {
					t.Fatalf("%s is not embedded", r.def)
				}
				if got := c.Params[r.typ]; !slices.Equal(got, r.want) {
					t.Errorf("%s/%s: param %v, want %v", r.def, r.typ, got, r.want)
				}
			}
			// El código no identifica el compartimento: la núcleo y la de ejemplo
			// de Device son dos definiciones con el mismo code.
			dev, _ := set.Compartment(compartmentBase + "device")
			ex, ok := set.Compartment(compartmentBase + "example")
			if !ok || dev.Code != "Device" || ex.Code != "Device" || dev.URL == ex.URL {
				t.Errorf("device %+v, example %+v: want two definitions with the code Device and different canonicals", dev.URL, ex.URL)
			}
			if len(dev.Params) == len(ex.Params) {
				t.Errorf("the core device compartment and the example have the same number of rows (%d)", len(dev.Params))
			}
			if _, ok := set.Compartment(compartmentBase + "nope"); ok {
				t.Error("an unknown canonical resolved")
			}
		})
	}
}

// TestCompartmentFromContext: Context.Resolve da la misma definición que los
// datos embebidos, y un canonical que no existe es ErrNotFound (D7).
func TestCompartmentFromContext(t *testing.T) {
	for name, load := range embedded {
		t.Run(name, func(t *testing.T) {
			set, err := load()
			if err != nil {
				t.Fatal(err)
			}
			c := openContext(t, name, nil)
			for _, w := range set.Compartments() {
				got, err := definitions.CompartmentFromContext(c, w.URL)
				if err != nil || !reflect.DeepEqual(got, w) {
					t.Errorf("%s: from the Context %+v, %v; embedded %+v", w.URL, got, err, w)
				}
			}
			if _, err := definitions.CompartmentFromContext(c, compartmentBase+"nope"); !errors.Is(err, fhirpkg.ErrNotFound) {
				t.Errorf("an unknown canonical: %v, want fhirpkg.ErrNotFound", err)
			}
			if _, err := definitions.CompartmentFromContext(nil, compartmentBase+"patient"); err == nil {
				t.Error("a nil Context did not fail")
			}
		})
	}
}

// TestCompartmentDataRoundTrip: las CompartmentDefinition entran a la huella y
// sobreviven a Encode y Load; DataFromContext no las trae.
func TestCompartmentDataRoundTrip(t *testing.T) {
	set, c := openSet(t, "r4")
	d, err := definitions.DataFromSet(set, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Compartments) != 6 {
		t.Fatalf("DataFromSet: %d compartments, want 6", len(d.Compartments))
	}
	plain, err := definitions.DataFromContext(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Compartments) != 0 || plain.Fingerprint == d.Fingerprint {
		t.Errorf("DataFromContext: %d compartments, same fingerprint as DataFromSet: %v", len(plain.Compartments), plain.Fingerprint == d.Fingerprint)
	}
	var buf bytes.Buffer
	if err := d.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	loaded, err := definitions.Load(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want, err := definitions.FromSet(set, c)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Equal(want) || loaded.Fingerprint() != want.Fingerprint() {
		t.Error("Load(Encode(DataFromSet)) is not Equal to FromSet")
	}
	// Cambiar una fila cambia la huella: Load la verifica.
	changed := *d
	changed.Compartments = slices.Clone(d.Compartments)
	i := slices.IndexFunc(changed.Compartments, func(c searchindex.CompartmentDefinition) bool { return c.URL == compartmentBase+"patient" })
	cp := changed.Compartments[i]
	cp.Params = map[string][]string{"Observation": {"subject"}}
	changed.Compartments[i] = cp
	fp, err := changed.ComputeFingerprint()
	if err != nil || fp == d.Fingerprint {
		t.Errorf("a changed row did not change the fingerprint: %v", err)
	}
	// El orden de la lista no cambia la huella.
	reordered := *d
	reordered.Compartments = slices.Clone(d.Compartments)
	sort.Slice(reordered.Compartments, func(a, b int) bool { return reordered.Compartments[a].URL > reordered.Compartments[b].URL })
	if fp, err := reordered.ComputeFingerprint(); err != nil || fp != d.Fingerprint {
		t.Errorf("the order of the compartments changed the fingerprint: %v", err)
	}
}

// TestCompartmentAccessorsReturnCopies: quien consulta no puede cambiar lo que
// representa la huella.
func TestCompartmentAccessorsReturnCopies(t *testing.T) {
	set, err := definitions.R4()
	if err != nil {
		t.Fatal(err)
	}
	c, _ := set.Compartment(compartmentBase + "patient")
	c.Params["Observation"][0] = "mutated"
	delete(c.Params, "Encounter")
	again, _ := set.Compartment(compartmentBase + "patient")
	if again.Params["Observation"][0] != "subject" || again.Params["Encounter"] == nil {
		t.Errorf("the set was changed through a returned CompartmentDefinition: %+v", again.Params["Observation"])
	}
	for _, x := range set.Compartments() {
		for k := range x.Params {
			x.Params[k] = nil
		}
	}
	if again, _ := set.Compartment(compartmentBase + "patient"); again.Params["Observation"] == nil {
		t.Error("the set was changed through Compartments()")
	}
}

// TestCompartmentDuplicateURLRejected: Load rechaza datos con dos definiciones
// de un mismo canonical.
func TestCompartmentDuplicateURLRejected(t *testing.T) {
	set, c := openSet(t, "r4")
	d, err := definitions.DataFromSet(set, c)
	if err != nil {
		t.Fatal(err)
	}
	d.Compartments = append(d.Compartments, d.Compartments[0])
	var buf bytes.Buffer
	if err := d.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	if _, err := definitions.Load(&buf); err == nil {
		t.Error("Load accepted two CompartmentDefinition with the same canonical")
	}
}
