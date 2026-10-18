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
		return nil, errors.New("definitions: ningún package")
	}
	d := &Data{ArrayPaths: map[string][]string{}, BaseTypes: map[string]string{}}
	seen := map[string]bool{}
	for _, p := range paths {
		name, version, err := readPackage(p, d, seen)
		if err != nil {
			return nil, fmt.Errorf("definitions: %s: %w", p, err)
		}
		if d.FHIRVersion == "" {
			d.FHIRVersion = version
		}
		d.Packages = append(d.Packages, name)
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
			Path string `json:"path"`
			Max  string `json:"max"`
		} `json:"element"`
	} `json:"snapshot"`
}

// readPackage agrega al Data los SearchParameter, rutas repetibles y tipos
// base del package, y devuelve su nombre y la versión FHIR que declara.
func readPackage(file string, d *Data, seen map[string]bool) (string, string, error) {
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
		case "StructureDefinition":
			var sd structureDefinition
			if err := json.Unmarshal(raw, &sd); err != nil {
				return "", "", fmt.Errorf("%s: %w", h.Name, err)
			}
			if sd.Kind != "resource" || sd.Derivation != "specialization" {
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
