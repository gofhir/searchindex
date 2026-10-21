// Package gen genera recursos FHIR de prueba desde las StructureDefinition de
// un package oficial: instancias deterministas, con un valor realista y único
// por ruta en cada hoja, y la tabla de nodos que permite rastrear cada valor
// hasta el elemento que lo generó (plan 001b).
//
// Es solo para tests y no depende de searchindex: está pensado para migrar a
// go-fhir-mutator (plan 001b §6). El recorrido del snapshot, las variantes de
// tipos [x] y de listas, y los valores de relleno aceptados por el validador de
// HL7 se toman de go-fhir-mutator internal/seed (commit f39eafa).
package gen

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
)

// Generator construye instancias desde las definiciones de un package.
type Generator struct {
	sds map[string]*structureDefinition // por tipo y por URL
	// valueSets y codeSystems: todas las versiones cargadas de cada URL (sin
	// |versión), en orden de precedencia; la última gana (plan 001d §2.1).
	valueSets   map[string][]*valueSet
	codeSystems map[string][]*codeSystem
	overrides   []Override
	fallbacks   []VersionFallback
	expandMu    sync.Mutex
	expanded    map[string][]coded // expandAll, por referencia
	// enumerated: por system, los códigos que los ValueSet que ganan
	// enumeran sin versión, en orden de URL de ValueSet y de código (C6).
	enumerated map[string][]string
	// MaxDepth es hasta qué profundidad se incluyen los elementos opcionales
	// (0: los del recurso). Los obligatorios se incluyen siempre, hasta hardDepth.
	MaxDepth int
}

// Override es una URL que un package posterior volvió a definir: gana Kept
// y queda Replaced (procedencias «nombre#versión»).
type Override struct {
	Type, URL      string
	Kept, Replaced string
}

// VersionFallback: From (un ValueSet como «url|versión», o la URL de la
// StructureDefinition de un binding) pide System (un CodeSystem o ValueSet) en una versión que no está
// cargada, y gen usa la cargada, como el validador y el publicador de HL7
// (plan 001d §2.1; R4 valueset.html §4.9.5).
type VersionFallback struct {
	From, System string
	Wanted, Used string
}

// Hints son datos del consumidor que la especificación no da al generador.
type Hints struct {
	// ReferenceTypes son los tipos de recurso para los elementos
	// Reference(Resource) y canonical(Resource), en orden de preferencia
	// (searchindex pasa los SearchParameter.target del tipo). Sin hints se usa
	// el primer tipo de recurso del package.
	ReferenceTypes []string
}

// Instance es un recurso generado.
type Instance struct {
	Name     string         // tipo de recurso y variante, p. ej. "Patient", "Patient_x1", "Patient_lists"
	Resource map[string]any // el recurso
	Nodes    []Node         // cada hoja generada
}

// Node es una hoja generada: su ubicación (sintaxis de fhirpath Location(),
// p. ej. "Patient.name[0].given[1]"), el tipo FHIR y el valor como texto.
type Node struct {
	Location string
	Type     string
	Value    string
	// FromBinding: el valor sale de un conjunto cerrado (un código del binding
	// del elemento, o un tipo de recurso en Reference.type). Esos valores se
	// repiten entre rutas; todos los demás de texto son únicos.
	FromBinding bool
	// Binding es el ValueSet del que sale el valor, si FromBinding y no es un
	// tipo de recurso; TestBindingNodesComeFromTheirValueSet lo verifica.
	Binding string
	// DeclaredType es el código de tipo crudo de la StructureDefinition del
	// elemento («System.String» para Element.id), mientras que Type es el tipo
	// FHIR. La búsqueda string cubre los elementos declarados string
	// (search.html §3.1.1.4.8), no los System.* (plan 001b-2 §2).
	DeclaredType string
	// Edge es la clase de borde de la variante _edges que escribió la hoja
	// (vacío fuera de ella); TestEdgesHaveEveryForm exige cada clase.
	Edge string
	// EdgeAt es la ubicación del elemento que tiene la forma de Edge (el
	// Identifier, Coding, CodeableConcept, ContactPoint o Reference).
	EdgeAt string
	// DisplayOf: el CodeSystem («url|versión») de cuyo concept.display sale
	// el valor (plan 001d C5). Esos displays se repiten entre rutas, como los
	// códigos del binding; TestDisplayNodesMatchTheirConcept los verifica.
	DisplayOf string
}

// JSON devuelve el recurso serializado.
func (in Instance) JSON() []byte {
	b, err := json.Marshal(in.Resource)
	if err != nil {
		panic(err) // un map de valores JSON siempre se serializa
	}
	return b
}

type structureDefinition struct {
	URL            string `json:"url"`
	Version        string `json:"version"`
	Type           string `json:"type"`
	Kind           string `json:"kind"`
	Abstract       bool   `json:"abstract"`
	Derivation     string `json:"derivation"`
	BaseDefinition string `json:"baseDefinition"`
	Snapshot       struct {
		Element []element `json:"element"`
	} `json:"snapshot"`
	from string // el package del que se leyó
}

type element struct {
	ID               string        `json:"id"`
	Path             string        `json:"path"`
	SliceName        string        `json:"sliceName"`
	Min              int           `json:"min"`
	Max              string        `json:"max"`
	ContentReference string        `json:"contentReference"`
	Type             []elementType `json:"type"`
	Binding          *struct {
		Strength string `json:"strength"`
		ValueSet string `json:"valueSet"`
	} `json:"binding"`
}

type elementType struct {
	Code string `json:"code"`
	// declared es el código crudo de la StructureDefinition, antes de mapear
	// los tipos de sistema de FHIRPath a su tipo FHIR (lo llena buildable).
	declared      string
	Profile       []string `json:"profile"`
	TargetProfile []string `json:"targetProfile"`
	Extension     []struct {
		URL         string `json:"url"`
		ValueURL    string `json:"valueUrl"`
		ValueString string `json:"valueString"`
	} `json:"extension"`
}

type valueSet struct {
	URL     string   `json:"url"`
	Version string   `json:"version"`
	Compose *compose `json:"compose"`
	from    string   // el package del que se leyó
}

type compose struct {
	Include []composeRule `json:"include"`
	Exclude []composeRule `json:"exclude"`
}

// composeRule es un include o un exclude de ValueSet.compose.
type composeRule struct {
	System   string            `json:"system"`
	Version  string            `json:"version"`
	ValueSet []string          `json:"valueSet"`
	Concept  []composeConcept  `json:"concept"`
	Filter   []json.RawMessage `json:"filter"`
}

type composeConcept struct {
	Code    string `json:"code"`
	Display string `json:"display"`
}

type codeSystem struct {
	URL      string    `json:"url"`
	Version  string    `json:"version"`
	Content  string    `json:"content"`
	Concept  []concept `json:"concept"`
	from     string
	codes    []string          // los códigos seleccionables, aplanados
	displays map[string]string // código → concept.display, de todos los conceptos
}

type concept struct {
	Code     string `json:"code"`
	Display  string `json:"display"`
	Property []struct {
		Code         string `json:"code"`
		ValueBoolean *bool  `json:"valueBoolean"`
		ValueCode    string `json:"valueCode"`
	} `json:"property"`
	Concept []concept `json:"concept"`
}

// Load lee las StructureDefinition, ValueSet y CodeSystem de nivel superior
// del package del núcleo, y los ValueSet y CodeSystem de los packages de
// terminología (.tgz), en ese orden de precedencia: ante una URL repetida
// gana el posterior (plan 001d §2.1). De terminología no se leen tipos.
func Load(core string, terminology ...string) (*Generator, error) {
	if core == "" {
		return nil, errors.New("gen: no package")
	}
	g := &Generator{sds: map[string]*structureDefinition{}, valueSets: map[string][]*valueSet{}, codeSystems: map[string][]*codeSystem{}, MaxDepth: defaultMaxDepth}
	for i, p := range append([]string{core}, terminology...) {
		if err := g.read(p, i == 0); err != nil {
			return nil, fmt.Errorf("gen: %s: %w", p, err)
		}
	}
	g.fallbacks = g.versionFallbacks()
	g.enumerate()
	return g, nil
}

// Overrides devuelve las URL de ValueSet y CodeSystem que un package
// posterior volvió a definir, en orden.
func (g *Generator) Overrides() []Override { return g.overrides }

// VersionFallbacks devuelve las referencias con versión que se resolvieron
// con otra versión cargada, en orden.
func (g *Generator) VersionFallbacks() []VersionFallback { return g.fallbacks }

// pkgDefs son las definiciones de un package antes de saber su nombre, que
// está en package.json y puede venir en cualquier orden del tar.
type pkgDefs struct {
	sds []*structureDefinition
	vss []*valueSet
	css []*codeSystem
	id  string
}

func (g *Generator) read(file string, withTypes bool) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	var d pkgDefs
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		base := path.Base(h.Name)
		if path.Dir(h.Name) != packageDir || !strings.HasSuffix(base, jsonSuffix) {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			return err
		}
		if base == packageManifest {
			var m struct{ Name, Version string }
			if err := json.Unmarshal(raw, &m); err != nil {
				return fmt.Errorf("%s: %w", base, err)
			}
			d.id = m.Name + versionSep + m.Version
			continue
		}
		if err := d.add(base, raw, withTypes); err != nil {
			return err
		}
	}
	if d.id == "" {
		return errors.New(errNoManifest)
	}
	g.keep(d)
	return nil
}

// add decodifica un recurso del package si es una definición que gen usa.
func (d *pkgDefs) add(base string, raw []byte, withTypes bool) error {
	var head struct{ ResourceType string }
	if json.Unmarshal(raw, &head) != nil {
		return nil // no es un recurso (p. ej. .index.json)
	}
	var v any
	switch head.ResourceType {
	case resourceStructure:
		if !withTypes {
			return nil
		}
		sd := &structureDefinition{}
		d.sds, v = append(d.sds, sd), sd
	case resourceValueSet:
		vs := &valueSet{}
		d.vss, v = append(d.vss, vs), vs
	case resourceCodeSystem:
		cs := &codeSystem{}
		d.css, v = append(d.css, cs), cs
	default:
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%s: %w", base, err)
	}
	return nil
}

// keep incorpora las definiciones de un package, con su procedencia. Una URL
// que ya venía de otro package queda detrás y se registra como Override.
func (g *Generator) keep(d pkgDefs) {
	for _, sd := range d.sds {
		sd.from = d.id
		g.sds[sd.URL] = sd
		// Por tipo solo las definiciones base, no los perfiles.
		if sd.Derivation != derivationConstraint {
			g.sds[sd.Type] = sd
		}
	}
	for _, vs := range d.vss {
		vs.from = d.id
		if prev := g.valueSets[vs.URL]; len(prev) > 0 && prev[len(prev)-1].from != d.id {
			g.overrides = append(g.overrides, Override{Type: resourceValueSet, URL: vs.URL, Kept: d.id, Replaced: prev[len(prev)-1].from})
		}
		g.valueSets[vs.URL] = append(g.valueSets[vs.URL], vs)
	}
	for _, cs := range d.css {
		cs.from = d.id
		if cs.Content == contentComplete {
			cs.codes = selectable(cs.Concept)
		}
		cs.displays = map[string]string{}
		conceptDisplays(cs.Concept, cs.displays)
		if prev := g.codeSystems[cs.URL]; len(prev) > 0 && prev[len(prev)-1].from != d.id {
			g.overrides = append(g.overrides, Override{Type: resourceCodeSystem, URL: cs.URL, Kept: d.id, Replaced: prev[len(prev)-1].from})
		}
		g.codeSystems[cs.URL] = append(g.codeSystems[cs.URL], cs)
	}
	sort.Slice(g.overrides, func(i, j int) bool {
		if g.overrides[i].Type != g.overrides[j].Type {
			return g.overrides[i].Type < g.overrides[j].Type
		}
		return g.overrides[i].URL < g.overrides[j].URL
	})
}

// provenance: el package de la definición que gana para una URL sin versión.
func (g *Generator) provenance(resourceType, url string) string {
	switch resourceType {
	case resourceValueSet:
		if vs := g.valueSetAt(url, ""); vs != nil {
			return vs.from
		}
	case resourceCodeSystem:
		if cs, _ := g.codeSystemAt(url, ""); cs != nil {
			return cs.from
		}
	}
	return ""
}

// conceptDisplays aplana la jerarquía de conceptos en código → display. Un
// código definido más de una vez viola csd-1 («all the codes SHALL be
// unique»): su display no se toma, porque no hay regla para elegir uno (el
// core de R4B repite indicated-only-before en therapy-relationship-type).
func conceptDisplays(cs []concept, out map[string]string) {
	count := map[string]int{}
	flattenDisplays(cs, out, count)
	for code, n := range count {
		if n > 1 {
			delete(out, code)
		}
	}
}

func flattenDisplays(cs []concept, out map[string]string, count map[string]int) {
	for _, c := range cs {
		count[c.Code]++
		if c.Display != "" {
			out[c.Code] = c.Display
		}
		flattenDisplays(c.Concept, out, count)
	}
}

// selectable aplana la jerarquía de conceptos y deja fuera los no
// seleccionables (unselectableFlags y unselectableStatus de catalog.go).
func selectable(cs []concept) []string {
	var out []string
	for _, c := range cs {
		usable := true
		for _, p := range c.Property {
			if unselectableFlags[p.Code] && p.ValueBoolean != nil && *p.ValueBoolean {
				usable = false
			}
			if p.Code == propertyStatus && unselectableStatus[p.ValueCode] {
				usable = false
			}
		}
		if usable {
			out = append(out, c.Code)
		}
		out = append(out, selectable(c.Concept)...)
	}
	return out
}

// ResourceTypes devuelve los tipos de recurso concretos del package, en orden.
func (g *Generator) ResourceTypes() []string {
	var out []string
	for key, sd := range g.sds {
		if key == sd.Type && sd.Kind == kindResource && !sd.Abstract && sd.Derivation == derivationSpecial {
			out = append(out, sd.Type)
		}
	}
	sort.Strings(out)
	return out
}
