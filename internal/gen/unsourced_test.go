package gen

// Tests de C9 del plan 001d: un elemento opcional con binding required
// (terminologies.html, «required: To be conformant, the concept in this
// element SHALL be from the specified value set») cuya expansión C4 y C6 no
// pueden resolver con ningún código no va en las variantes que se validan
// como sanas; va en la variante _unsourced, que conserva la cobertura de esas
// rutas.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestUnsourcedElementsOnlyInTheirVariant: casos de R5, leídos del package.
// currencies (urn:iso:std:iso:4217), timezones y country (urn:iso:std:iso:3166)
// no tienen CodeSystem ni códigos enumerados en R5. La moneda de
// Coverage.costToBeneficiary.value[x] solo existe bajo su tipo Money: la
// recupera la _unsourced de ese tipo (hallazgo 2 de Codex, ronda 1 del code
// review).
func TestUnsourcedElementsOnlyInTheirVariant(t *testing.T) {
	dir := packagesDir(t)
	g := loadGen(t, dir, readGenPackages(t)[2])
	cases := []struct{ resourceType, loc string }{
		{"Account", "Account.currency"},
		{"Invoice", "Invoice.totalNet.currency"},
		{"Appointment", "Appointment.recurrenceTemplate[0].timezone"},
		{"SubstanceDefinition", "SubstanceDefinition.sourceMaterial.countryOfOrigin"},
		{"Coverage", "Coverage.costToBeneficiary[0].valueMoney.currency"},
	}
	for _, c := range cases {
		ins, err := g.Instances(c.resourceType, Hints{})
		if err != nil {
			t.Fatal(err)
		}
		inUnsourced := false
		for _, in := range ins {
			has := false
			for _, n := range in.Nodes {
				if n.Location == c.loc || strings.HasPrefix(n.Location, c.loc+".") || strings.HasPrefix(n.Location, c.loc+"[") {
					has = true
				}
			}
			switch {
			case strings.HasPrefix(in.Name, c.resourceType+"_unsourced"):
				inUnsourced = inUnsourced || has
			case has:
				t.Errorf("%s writes %s, which has no code to take", in.Name, c.loc)
			}
		}
		if !inUnsourced {
			t.Errorf("no %s_unsourced variant writes %s", c.resourceType, c.loc)
		}
	}
}

// TestUnsourcedVariantAddsSomething: la variante _unsourced existe solo si
// agrega algo a la base, en las tres versiones.
func TestUnsourcedVariantAddsSomething(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			count := 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				byName := map[string]Instance{}
				for _, in := range ins {
					byName[in.Name] = in
				}
				// X_unsourced se compara con X; X_unsourced_xk, con X_xk.
				for _, in := range ins {
					if !strings.Contains(in.Name, "_unsourced") {
						continue
					}
					count++
					of, ok := byName[strings.Replace(in.Name, "_unsourced", "", 1)]
					if !ok {
						t.Errorf("%s has no variant to compare with", in.Name)
						continue
					}
					if len(in.Nodes) <= len(of.Nodes) {
						t.Errorf("%s has %d nodes, %s %d: it adds nothing", in.Name, len(in.Nodes), of.Name, len(of.Nodes))
					}
				}
			}
			t.Logf("%d _unsourced variants", count)
		})
	}
}

// unresolvedBinding es una entrada del dorado de bindings sin resolver.
type unresolvedBinding struct {
	Path     string `json:"path"`
	Min      int    `json:"min"`
	ValueSet string `json:"valueSet"`
}

// TestUnresolvedBindingsGolden: por versión, los elementos de las
// definiciones base con binding required que gen no puede expandir. Es un
// detector de cambios: el diff de testdata/golden/gen-unresolved-*.json se
// revisa (SEARCHINDEX_UPDATE_GOLDEN=1 lo regenera).
func TestUnresolvedBindingsGolden(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			var got []unresolvedBinding
			for key, sd := range g.sds {
				if key != sd.URL || sd.Derivation == derivationConstraint {
					continue
				}
				for _, e := range sd.Snapshot.Element {
					if e.Binding == nil || e.Binding.Strength != bindingRequired || e.Binding.ValueSet == "" {
						continue
					}
					if len(g.expandAll(e.Binding.ValueSet)) == 0 {
						got = append(got, unresolvedBinding{e.Path, e.Min, e.Binding.ValueSet})
					}
				}
			}
			sort.Slice(got, func(i, j int) bool { return got[i].Path < got[j].Path })
			raw, err := json.MarshalIndent(got, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			raw = append(raw, '\n')
			file := filepath.Join("..", "..", "testdata", "golden", "gen-unresolved-"+p.FHIRVersion+".json")
			if os.Getenv("SEARCHINDEX_UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(file, raw, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%v (SEARCHINDEX_UPDATE_GOLDEN=1 writes it)", err)
			}
			if string(want) != string(raw) {
				t.Errorf("%s differs from what gen leaves unresolved (%d bindings); regenerate and review the diff", file, len(got))
			}
		})
	}
}

// TestUnsourcedOnlyOptionalRequired: con una definición en memoria, sobre un
// generador cargado aparte (no el compartido). Tres elementos code con un
// ValueSet que no existe: el obligatorio va siempre (min 1 no se puede
// omitir, profiling.html), el opcional preferred va en la base (solo required
// obliga a tomar un código del ValueSet) y el opcional required va solo en
// _unsourced.
func TestUnsourcedOnlyOptionalRequired(t *testing.T) {
	dir := packagesDir(t)
	g, err := loadCoreFresh(t, dir, readGenPackages(t)[0].Core)
	if err != nil {
		t.Fatal(err)
	}
	const missing = "http://example.org/ValueSet/missing"
	raw := `{"url":"http://example.org/StructureDefinition/GenProbe","type":"GenProbe","kind":"resource","derivation":"specialization",
		"snapshot":{"element":[
			{"path":"GenProbe","min":0,"max":"*"},
			{"path":"GenProbe.mandatory","min":1,"max":"1","type":[{"code":"code"}],"binding":{"strength":"required","valueSet":"` + missing + `"}},
			{"path":"GenProbe.preferred","min":0,"max":"1","type":[{"code":"code"}],"binding":{"strength":"preferred","valueSet":"` + missing + `"}},
			{"path":"GenProbe.required","min":0,"max":"1","type":[{"code":"code"}],"binding":{"strength":"required","valueSet":"` + missing + `"}}]}}`
	sd := &structureDefinition{}
	if err := json.Unmarshal([]byte(raw), sd); err != nil {
		t.Fatal(err)
	}
	g.sds[sd.Type], g.sds[sd.URL] = sd, sd
	ins, err := g.Instances(sd.Type, Hints{})
	if err != nil {
		t.Fatal(err)
	}
	unsourced := false
	for _, in := range ins {
		want := map[string]bool{"GenProbe.mandatory": true, "GenProbe.preferred": true, "GenProbe.required": in.Name == "GenProbe_unsourced"}
		unsourced = unsourced || in.Name == "GenProbe_unsourced"
		got := map[string]bool{}
		for _, n := range in.Nodes {
			got[n.Location] = true
		}
		for loc, w := range want {
			if got[loc] != w {
				t.Errorf("%s: writes %s = %v, want %v", in.Name, loc, got[loc], w)
			}
		}
	}
	if !unsourced {
		t.Error("no GenProbe_unsourced variant")
	}
}

// TestUnsourcedRecoversEveryCodedChoice: un value[x] opcional con dos tipos
// codificados (Coding y CodeableConcept) y binding required a un ValueSet que
// no está cargado. Cada tipo omite su propia ubicación, así que hay una
// _unsourced para cada uno (hallazgo 2 de Codex, ronda 2 del code review).
func TestUnsourcedRecoversEveryCodedChoice(t *testing.T) {
	dir := packagesDir(t)
	g, err := loadCoreFresh(t, dir, readGenPackages(t)[0].Core)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"url":"http://example.org/StructureDefinition/GenChoice","type":"GenChoice","kind":"resource","derivation":"specialization",
		"snapshot":{"element":[
			{"path":"GenChoice","min":0,"max":"*"},
			{"path":"GenChoice.value[x]","min":0,"max":"1","type":[{"code":"Coding"},{"code":"CodeableConcept"}],"binding":{"strength":"required","valueSet":"http://example.org/ValueSet/missing"}}]}}`
	sd := &structureDefinition{}
	if err := json.Unmarshal([]byte(raw), sd); err != nil {
		t.Fatal(err)
	}
	g.sds[sd.Type], g.sds[sd.URL] = sd, sd
	ins, err := g.Instances(sd.Type, Hints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GenChoice.valueCoding", "GenChoice.valueCodeableConcept"} {
		found := false
		for _, in := range ins {
			for _, n := range in.Nodes {
				if strings.HasPrefix(n.Location, want+".") {
					if !strings.HasPrefix(in.Name, "GenChoice_unsourced") {
						t.Errorf("%s writes %s, which has no code to take", in.Name, want)
					}
					found = true
				}
			}
		}
		if !found {
			t.Errorf("no _unsourced variant writes %s", want)
		}
	}
}
