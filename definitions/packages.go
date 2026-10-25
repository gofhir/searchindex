package definitions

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

	"github.com/gofhir/searchindex"
)

// Data son las definiciones extraídas de uno o más packages FHIR, en el
// formato que se embebe (comprimido) y que lee Load.
type Data struct {
	FHIRVersion      string                        `json:"fhirVersion"`
	Packages         []string                      `json:"packages"`
	SearchParameters []searchindex.SearchParameter `json:"searchParameters"`
	// ArrayPaths: tipo de recurso → rutas con ElementDefinition.max distinto de 0 y 1.
	ArrayPaths map[string][]string `json:"arrayPaths"`
	// BaseTypes: tipo de recurso → tipo base según StructureDefinition.baseDefinition.
	BaseTypes map[string]string `json:"baseTypes"`
	// BindingSystems: ruta de un elemento de un recurso o tipo de dato → el
	// único sistema de códigos del ValueSet de su binding required (plan 003,
	// D2). Solo las rutas cuyo ValueSet incluye un solo sistema completo.
	BindingSystems map[string]string `json:"bindingSystems"`
}

// LoadPackages carga en tiempo de ejecución las definiciones de uno o más
// packages NPM de FHIR (.tgz): el núcleo primero y luego guías de
// implementación. Un SearchParameter con una URL ya vista se ignora.
func LoadPackages(paths ...string) (*Set, error) {
	d, err := ReadPackages(paths...)
	if err != nil {
		return nil, err
	}
	return fromData(d)
}

// ReadPackages extrae las definiciones de los packages sin construir el Set
// (lo usa cmd/gendefs para generar los datos embebidos).
func ReadPackages(paths ...string) (*Data, error) {
	if len(paths) == 0 {
		return nil, errors.New("definitions: no package")
	}
	d := &Data{ArrayPaths: map[string][]string{}, BaseTypes: map[string]string{}, BindingSystems: map[string]string{}}
	seen := map[string]bool{}
	// Un binding de una guía puede apuntar a un ValueSet del núcleo, así que
	// se resuelven después de leer todos los packages.
	b := bindings{required: map[string]string{}, systems: map[string]string{}}
	for _, p := range paths {
		name, version, err := readPackage(p, d, seen, &b)
		if err != nil {
			return nil, fmt.Errorf("definitions: %s: %w", p, err)
		}
		if d.FHIRVersion == "" {
			d.FHIRVersion = version
		}
		d.Packages = append(d.Packages, name)
	}
	for elementPath, vs := range b.required {
		if system, ok := b.systems[vs]; ok && system != "" {
			d.BindingSystems[elementPath] = system
		}
	}
	sort.Slice(d.SearchParameters, func(i, j int) bool { return d.SearchParameters[i].URL < d.SearchParameters[j].URL })
	for t := range d.ArrayPaths {
		sort.Strings(d.ArrayPaths[t])
	}
	return d, nil
}

// Encode escribe los datos en el formato embebido (JSON con gzip).
func (d *Data) Encode(w io.Writer) error {
	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(gz).Encode(d); err != nil {
		return err
	}
	return gz.Close()
}

type structureDefinition struct {
	Kind           string `json:"kind"`
	Derivation     string `json:"derivation"`
	Type           string `json:"type"`
	BaseDefinition string `json:"baseDefinition"`
	Snapshot       struct {
		Element []struct {
			Path    string `json:"path"`
			Max     string `json:"max"`
			Binding struct {
				Strength string `json:"strength"`
				ValueSet string `json:"valueSet"`
			} `json:"binding"`
		} `json:"element"`
	} `json:"snapshot"`
}

type valueSet struct {
	URL     string `json:"url"`
	Compose struct {
		Include []struct {
			System   string   `json:"system"`
			ValueSet []string `json:"valueSet"`
		} `json:"include"`
	} `json:"compose"`
}

// bindings acumula, entre packages, los bindings required y los ValueSet con
// un solo sistema.
type bindings struct {
	required map[string]string // ruta → URL del ValueSet, sin |versión
	systems  map[string]string // URL del ValueSet → su único sistema; "" si no tiene uno solo
}

// singleSystem: el sistema de un ValueSet cuyas inclusiones son todas de un
// mismo sistema, sin importar otros ValueSet. Un ValueSet que importa otro o
// mezcla sistemas no tiene uno solo.
func singleSystem(vs valueSet) string {
	system := ""
	for _, inc := range vs.Compose.Include {
		if inc.System == "" || len(inc.ValueSet) > 0 || (system != "" && inc.System != system) {
			return ""
		}
		system = inc.System
	}
	return system
}

// readPackage agrega al Data los SearchParameter, rutas repetibles y tipos
// base del package, a b sus bindings y ValueSet, y devuelve su nombre y la
// versión FHIR que declara.
func readPackage(file string, d *Data, seen map[string]bool, b *bindings) (string, string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", "", err
	}
	tr := tar.NewReader(gz)
	var name, fhirVersion string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", err
		}
		// Solo los recursos del primer nivel del package (no examples/ ni other/).
		if h.Typeflag != tar.TypeReg || path.Dir(h.Name) != "package" || !strings.HasSuffix(h.Name, ".json") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			return "", "", err
		}
		if path.Base(h.Name) == "package.json" {
			name, fhirVersion, err = manifest(raw)
			if err != nil {
				return "", "", err
			}
			continue
		}
		var head struct {
			ResourceType string `json:"resourceType"`
		}
		if json.Unmarshal(raw, &head) != nil {
			continue
		}
		switch head.ResourceType {
		case "SearchParameter":
			var sp searchindex.SearchParameter
			if err := json.Unmarshal(raw, &sp); err != nil {
				return "", "", fmt.Errorf("%s: %w", h.Name, err)
			}
			if sp.Code == "" || seen[sp.URL] {
				continue
			}
			seen[sp.URL] = true
			d.SearchParameters = append(d.SearchParameters, sp)
		case "ValueSet":
			var vs valueSet
			if err := json.Unmarshal(raw, &vs); err != nil {
				return "", "", fmt.Errorf("%s: %w", h.Name, err)
			}
			if _, ok := b.systems[vs.URL]; vs.URL != "" && !ok {
				b.systems[vs.URL] = singleSystem(vs)
			}
		case "StructureDefinition":
			var sd structureDefinition
			if err := json.Unmarshal(raw, &sd); err != nil {
				return "", "", fmt.Errorf("%s: %w", h.Name, err)
			}
			if sd.Derivation != "specialization" || (sd.Kind != "resource" && sd.Kind != "complex-type") {
				continue
			}
			for _, el := range sd.Snapshot.Element {
				if el.Binding.Strength == "required" && el.Binding.ValueSet != "" {
					url, _, _ := strings.Cut(el.Binding.ValueSet, "|")
					b.required[el.Path] = url
				}
			}
			if sd.Kind != "resource" {
				continue
			}
			if sd.BaseDefinition != "" {
				d.BaseTypes[sd.Type] = path.Base(sd.BaseDefinition)
			}
			for _, el := range sd.Snapshot.Element {
				if el.Max != "" && el.Max != "0" && el.Max != "1" {
					d.ArrayPaths[sd.Type] = append(d.ArrayPaths[sd.Type], el.Path)
				}
			}
		}
	}
	return name, fhirVersion, nil
}

// manifest lee package.json: nombre@versión y versión FHIR declarada.
func manifest(raw []byte) (string, string, error) {
	var m struct {
		Name         string   `json:"name"`
		Version      string   `json:"version"`
		FHIRVersions []string `json:"fhirVersions"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", "", err
	}
	switch {
	case len(m.FHIRVersions) > 0:
		return m.Name + "@" + m.Version, m.FHIRVersions[0], nil
	case strings.HasPrefix(m.Name, "hl7.fhir.r") && strings.HasSuffix(m.Name, ".core"):
		// Excepción documentada: los packages del núcleo antiguos (R4) no
		// declaran fhirVersions en package.json; su versión es la versión FHIR.
		return m.Name + "@" + m.Version, m.Version, nil
	}
	return m.Name + "@" + m.Version, "", nil
}
