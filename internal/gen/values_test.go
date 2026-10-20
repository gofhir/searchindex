package gen

// Tests de C1 a C3 del plan 001d. C1 (ADR-005): Resource.id lleva un valor
// del tipo id en las tres versiones (R4 resource.html §2.26.3), aunque el
// package R4 lo declare string; el nodo conserva el tipo declarado. C2: todo
// canonical tiene la base de relleno del catálogo, que validator_cli no
// descarga con -no-http-access. C3: Coding.version solo en los codings de
// relleno; en un system real, una versión inventada es un error.

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// packageEntries llama a fn con cada archivo package/<prefix>*.json de un
// package, uno a la vez, sin pasar por gen.
func packageEntries(t *testing.T, file, prefix string, fn func(raw []byte)) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(h.Name, "package/"+prefix) || !strings.HasSuffix(h.Name, ".json") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		fn(raw)
	}
}

// packageEntry lee un archivo de un package, sin pasar por gen.
func packageEntry(t *testing.T, file, name string) []byte {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			t.Fatalf("%s has no %s", file, name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == name {
			raw, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
	}
}

type rawElement struct {
	Path string `json:"path"`
	Type []struct {
		Code      string `json:"code"`
		Extension []struct {
			URL         string `json:"url"`
			ValueURL    string `json:"valueUrl"`
			ValueString string `json:"valueString"`
		} `json:"extension"`
	} `json:"type"`
}

func rawSnapshot(t *testing.T, raw []byte) []rawElement {
	t.Helper()
	var sd struct {
		Snapshot struct {
			Element []rawElement `json:"element"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(raw, &sd); err != nil {
		t.Fatal(err)
	}
	return sd.Snapshot.Element
}

// TestResourceIDHasTheIDGrammar (C1, ADR-005): el valor de cada Resource.id
// cumple el regex de id.value del package, y el nodo lleva el tipo que el
// package declara para Resource.id (string en R4, id en R4B y R5).
func TestResourceIDHasTheIDGrammar(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			core := filepath.Join(dir, p.Core)
			var pattern, declared string
			for _, e := range rawSnapshot(t, packageEntry(t, core, "package/StructureDefinition-id.json")) {
				for _, ty := range e.Type {
					for _, x := range ty.Extension {
						if strings.HasSuffix(x.URL, "/regex") && e.Path == "id.value" {
							pattern = x.ValueString
						}
					}
				}
			}
			for _, e := range rawSnapshot(t, packageEntry(t, core, "package/StructureDefinition-Resource.json")) {
				if e.Path == "Resource.id" {
					for _, x := range e.Type[0].Extension {
						if x.ValueURL != "" {
							declared = x.ValueURL
						}
					}
				}
			}
			if pattern == "" || declared == "" {
				t.Fatalf("precondition: regex %q, declared type %q", pattern, declared)
			}
			re := regexp.MustCompile("^(?:" + pattern + ")$")
			g := loadGen(t, dir, p)
			seen := 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					for _, n := range in.Nodes {
						if n.Location != rt+".id" {
							continue
						}
						seen++
						if !re.MatchString(n.Value) {
							t.Fatalf("%s: id %q does not match %s", in.Name, n.Value, pattern)
						}
						if n.Type != declared {
							t.Fatalf("%s: id node of type %s, the package declares %s", in.Name, n.Type, declared)
						}
					}
				}
			}
			if seen == 0 {
				t.Fatal("no instance writes Resource.id")
			}
		})
	}
}

// TestCanonicalsUseThePlaceholderBase (C2): ningún canonical tiene otra base
// que la de relleno.
func TestCanonicalsUseThePlaceholderBase(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			seen := 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					for _, n := range in.Nodes {
						if n.Type != typeCanonical {
							continue
						}
						seen++
						if !strings.HasPrefix(n.Value, placeholderURL+"/") {
							t.Fatalf("%s %s: canonical %q outside %s", in.Name, n.Location, n.Value, placeholderURL)
						}
					}
				}
			}
			if seen == 0 {
				t.Fatal("no canonical written")
			}
		})
	}
}

// TestCodingVersionOnlyOnFillers (C3): un coding con un system del binding
// no lleva version; uno con system de relleno sí la lleva (la mutación E9
// del 001b la necesita). Caso explícito: v2-0203 en R4B.
func TestCodingVersionOnlyOnFillers(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			g := loadGen(t, dir, p)
			real, filler, v20203 := 0, 0, 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					at := map[string]Node{}
					for _, n := range in.Nodes {
						at[n.Location] = n
					}
					for _, n := range in.Nodes {
						if !strings.HasSuffix(n.Location, "."+keySystem) || n.Type != typeURI {
							continue
						}
						base := strings.TrimSuffix(n.Location, keySystem)
						if _, coded := at[base+keyCode]; !coded {
							continue // un coding de borde, sin code
						}
						if _, quantity := at[base+keyValue]; quantity {
							continue // una Quantity, con system y code pero no un Coding
						}
						_, versioned := at[base+keyVersion]
						switch {
						case n.FromBinding && versioned:
							t.Fatalf("%s %s: coding of %s has a version", in.Name, base, n.Value)
						case n.FromBinding:
							real++
							if n.Value == "http://terminology.hl7.org/CodeSystem/v2-0203" {
								v20203++
							}
						case !versioned:
							t.Fatalf("%s %s: filler coding without version", in.Name, base)
						default:
							filler++
						}
					}
				}
			}
			if real == 0 || filler == 0 {
				t.Errorf("%d real and %d filler codings: both must be exercised", real, filler)
			}
			if p.FHIRVersion == "4.3.0" && v20203 == 0 {
				t.Error("no coding of v2-0203 in R4B")
			}
		})
	}
}

// TestContactPointEdgeUseFromBinding (C7): el borde contactpoint-no-value
// escribe ContactPoint.use con un código de su binding (required en las tres
// versiones), no un relleno. El binding y sus códigos se leen del package.
func TestContactPointEdgeUseFromBinding(t *testing.T) {
	dir := packagesDir(t)
	for _, p := range readGenPackages(t) {
		t.Run(p.FHIRVersion, func(t *testing.T) {
			core := filepath.Join(dir, p.Core)
			var sd struct {
				Snapshot struct {
					Element []struct {
						Path    string `json:"path"`
						Binding struct {
							Strength string `json:"strength"`
							ValueSet string `json:"valueSet"`
						} `json:"binding"`
					} `json:"element"`
				} `json:"snapshot"`
			}
			if err := json.Unmarshal(packageEntry(t, core, "package/StructureDefinition-ContactPoint.json"), &sd); err != nil {
				t.Fatal(err)
			}
			valueSet := ""
			for _, e := range sd.Snapshot.Element {
				if e.Path == "ContactPoint.use" && e.Binding.Strength == "required" {
					valueSet = e.Binding.ValueSet
				}
			}
			codes := testDisplays(t, packageEntry(t, core, "package/CodeSystem-contact-point-use.json"))
			if valueSet == "" || len(codes) == 0 {
				t.Fatalf("precondition: binding %q, %d codes", valueSet, len(codes))
			}
			g := loadGen(t, dir, p)
			seen := 0
			for _, rt := range g.ResourceTypes() {
				ins, err := g.Instances(rt, Hints{})
				if err != nil {
					t.Fatal(err)
				}
				for _, in := range ins {
					for _, n := range in.Nodes {
						if n.Edge != EdgeContactPointNoValue || !strings.HasSuffix(n.Location, "."+keyUse) {
							continue
						}
						seen++
						if _, ok := codes[n.Value]; !ok || !n.FromBinding || n.Binding != valueSet {
							t.Fatalf("%s %s: use %q (binding %q), want a code of %s", in.Name, n.Location, n.Value, n.Binding, valueSet)
						}
					}
				}
			}
			if seen == 0 {
				t.Fatal("no contactpoint-no-value edge written")
			}
		})
	}
}
