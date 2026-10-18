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
)

// Generator construye instancias desde las definiciones de un package.
type Generator struct {
	sds      map[string]*structureDefinition // por tipo y por URL
	valueSet map[string]*valueSet            // por URL (sin |versión)
	codes    map[string][]string             // CodeSystem completo: URL → códigos seleccionables
	// MaxDepth es hasta qué profundidad se incluyen los elementos opcionales
	// (0: los del recurso). Los obligatorios se incluyen siempre, hasta hardDepth.
	MaxDepth int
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
	Type           string `json:"type"`
	Kind           string `json:"kind"`
	Abstract       bool   `json:"abstract"`
	Derivation     string `json:"derivation"`
	BaseDefinition string `json:"baseDefinition"`
	Snapshot       struct {
		Element []element `json:"element"`
	} `json:"snapshot"`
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
	TargetProfile []string `json:"targetProfile"`
	Extension     []struct {
		URL         string `json:"url"`
		ValueURL    string `json:"valueUrl"`
		ValueString string `json:"valueString"`
	} `json:"extension"`
}

type valueSet struct {
	URL     string `json:"url"`
	Compose *struct {
		Include []struct {
			System   string   `json:"system"`
			ValueSet []string `json:"valueSet"`
			Concept  []struct {
				Code string `json:"code"`
			} `json:"concept"`
			Filter []json.RawMessage `json:"filter"`
		} `json:"include"`
	} `json:"compose"`
}

type codeSystem struct {
	URL     string    `json:"url"`
	Content string    `json:"content"`
	Concept []concept `json:"concept"`
}

type concept struct {
	Code     string `json:"code"`
	Property []struct {
		Code         string `json:"code"`
		ValueBoolean *bool  `json:"valueBoolean"`
		ValueCode    string `json:"valueCode"`
	} `json:"property"`
	Concept []concept `json:"concept"`
}

// Load lee las StructureDefinition, ValueSet y CodeSystem de nivel superior de
// uno o más packages FHIR (.tgz).
func Load(packages ...string) (*Generator, error) {
	if len(packages) == 0 {
		return nil, errors.New("gen: no package")
	}
	g := &Generator{sds: map[string]*structureDefinition{}, valueSet: map[string]*valueSet{}, codes: map[string][]string{}, MaxDepth: defaultMaxDepth}
	for _, p := range packages {
		if err := g.read(p); err != nil {
			return nil, fmt.Errorf("gen: %s: %w", p, err)
		}
	}
	return g, nil
}

func (g *Generator) read(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		base := path.Base(h.Name)
		if path.Dir(h.Name) != "package" || !strings.HasSuffix(base, ".json") {
			continue
		}
		var head struct{ ResourceType string }
		raw, err := io.ReadAll(tr)
		if err != nil {
			return err
		}
		if json.Unmarshal(raw, &head) != nil {
			continue // no es un recurso (p. ej. .index.json)
		}
		switch head.ResourceType {
		case resourceStructure:
			var sd structureDefinition
			if err := json.Unmarshal(raw, &sd); err != nil {
				return fmt.Errorf("%s: %w", base, err)
			}
			g.sds[sd.URL] = &sd
			// Por tipo solo las definiciones base, no los perfiles.
			if sd.Derivation != derivationConstraint {
				g.sds[sd.Type] = &sd
			}
		case resourceValueSet:
			var vs valueSet
			if err := json.Unmarshal(raw, &vs); err != nil {
				return fmt.Errorf("%s: %w", base, err)
			}
			g.valueSet[vs.URL] = &vs
		case resourceCodeSystem:
			var cs codeSystem
			if err := json.Unmarshal(raw, &cs); err != nil {
				return fmt.Errorf("%s: %w", base, err)
			}
			if cs.Content == contentComplete {
				g.codes[cs.URL] = selectable(cs.Concept)
			}
		}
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
