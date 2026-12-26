package definitions

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"

	"github.com/gofhir/searchindex"
)

// dataFormat es la versión del formato de Data. Load rechaza otra.
const dataFormat = 7

// Data son las definiciones ya decididas de una versión FHIR, en el formato
// que se embebe (comprimido) y que lee Load. Lo arma DataFromContext desde un
// fhirpkg.Context: la precedencia de los SearchParameter es de fhirpkg (ADR-003
// de fhirpkg), y Data solo guarda su resultado.
type Data struct {
	// Format es la versión del formato; Load solo lee la actual.
	Format      int      `json:"format"`
	FHIRVersion string   `json:"fhirVersion"`
	Packages    []string `json:"packages"`
	// Params: por tipo de recurso, concreto o abstracto, las URL de los
	// SearchParameter ganadores, en el orden de Context.SearchParameters.
	Params map[string][]string `json:"params"`
	// Conflicts: los conflictos de código por tipo concreto, ya traducidos.
	Conflicts []searchindex.Conflict `json:"conflicts"`
	// SearchParameters es el catálogo: los ganadores de todos los tipos, las
	// candidatas de cada conflicto y el cierre de los componentes de los
	// composites. Una definición por URL.
	SearchParameters []searchindex.SearchParameter `json:"searchParameters"`
	// ArrayPaths: tipo de recurso → rutas con ElementDefinition.max distinto
	// de 0 y 1, con la raíz del tipo.
	ArrayPaths map[string][]string `json:"arrayPaths"`
	// BindingSystems: ruta de un elemento → el único sistema de códigos del
	// ValueSet de su binding required.
	BindingSystems map[string]string `json:"bindingSystems"`
	// Compartments son las CompartmentDefinition de los packages (plan 011,
	// D8), una por canonical. DataFromContext no las trae: las agrega
	// DataFromSet, que es lo que usa cmd/gendefs.
	Compartments []searchindex.CompartmentDefinition `json:"compartments,omitempty"`
	// CanonicalTypes son los tipos de recurso concretos que implementan
	// CanonicalResource por la extensión structuredefinition-implements de los
	// packages (plan 011b, D6): los de R5; vacío en R4 y R4B, que no la traen.
	// Los agrega DataFromSet.
	CanonicalTypes []string `json:"canonicalTypes,omitempty"`
	// Hierarchies son las jerarquías estrictas de un tipo consigo mismo (plan
	// 011b, D7), de la extensión structuredefinition-hierarchy de los
	// packages. Las agrega DataFromSet (formato 6; con HierarchiesRead, el 7).
	Hierarchies []searchindex.Hierarchy `json:"hierarchies,omitempty"`
	// ResourceTypes son los tipos de recurso concretos (no abstractos) del
	// Context, ordenados (formato 7): `_include=*` y `_revinclude=*` los
	// enumeran con sus parámetros heredados (plan 011b, D2).
	ResourceTypes []string `json:"resourceTypes,omitempty"`
	// HierarchiesRead dice que Hierarchies se leyó de los StructureDefinition
	// de los packages (DataFromSet): vacía es entonces «ninguna», y no «no se
	// sabe», como con DataFromContext, que no ve los StructureDefinition (el
	// Context no los lista; formato 7).
	HierarchiesRead bool `json:"hierarchiesRead,omitempty"`
	// Fingerprint es el SHA-256 del resto de Data, normalizado (ver
	// Data.ComputeFingerprint). Load lo verifica.
	Fingerprint string `json:"fingerprint"`
}

// normalized devuelve una copia de d con las colecciones sin orden semántico
// ordenadas y sin la huella. Se conservan los órdenes con significado: Params
// (el de Context.SearchParameters), las URL de cada conflicto (ya ordenadas) y
// los componentes de cada SearchParameter.
func (d *Data) normalized() Data {
	n := *d
	n.Fingerprint = ""
	n.Packages = slices.Clone(d.Packages)
	sort.Strings(n.Packages)
	n.Conflicts = slices.Clone(d.Conflicts)
	sort.SliceStable(n.Conflicts, func(i, j int) bool { return conflictLess(n.Conflicts[i], n.Conflicts[j]) })
	n.SearchParameters = slices.Clone(d.SearchParameters)
	sort.SliceStable(n.SearchParameters, func(i, j int) bool { return n.SearchParameters[i].URL < n.SearchParameters[j].URL })
	n.Compartments = slices.Clone(d.Compartments)
	sort.SliceStable(n.Compartments, func(i, j int) bool { return n.Compartments[i].URL < n.Compartments[j].URL })
	n.CanonicalTypes = slices.Clone(d.CanonicalTypes)
	sort.Strings(n.CanonicalTypes)
	n.ResourceTypes = slices.Clone(d.ResourceTypes)
	sort.Strings(n.ResourceTypes)
	n.Hierarchies = slices.Clone(d.Hierarchies)
	sort.SliceStable(n.Hierarchies, func(i, j int) bool {
		if n.Hierarchies[i].ResourceType != n.Hierarchies[j].ResourceType {
			return n.Hierarchies[i].ResourceType < n.Hierarchies[j].ResourceType
		}
		return n.Hierarchies[i].Path < n.Hierarchies[j].Path
	})
	n.ArrayPaths = make(map[string][]string, len(d.ArrayPaths))
	for t, paths := range d.ArrayPaths {
		p := slices.Clone(paths)
		sort.Strings(p)
		n.ArrayPaths[t] = p
	}
	return n
}

func conflictLess(a, b searchindex.Conflict) bool {
	if a.ResourceType != b.ResourceType {
		return a.ResourceType < b.ResourceType
	}
	return a.Code < b.Code
}

// ComputeFingerprint es el SHA-256 de la serialización JSON determinista del
// Data entero sin su campo Fingerprint, con las colecciones sin orden
// semántico ordenadas: dos Data con el mismo contenido tienen la misma huella
// aunque sus colecciones vengan en otro orden, y cualquier cambio de lo que
// afecta a la extracción la cambia.
func (d *Data) ComputeFingerprint() (string, error) {
	n := d.normalized()
	raw, err := json.Marshal(&n)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Encode escribe los datos en el formato embebido (JSON con gzip). Escribe la
// huella calculada, no la que traiga d.
func (d *Data) Encode(w io.Writer) error {
	fp, err := d.ComputeFingerprint()
	if err != nil {
		return err
	}
	out := *d
	out.Fingerprint = fp
	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(gz).Encode(&out); err != nil {
		return err
	}
	return gz.Close()
}

// Decode lee el formato embebido y verifica el formato y la huella.
func Decode(r io.Reader) (*Data, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("definitions: %w", err)
	}
	defer gz.Close()
	var d Data
	if err := json.NewDecoder(gz).Decode(&d); err != nil {
		return nil, fmt.Errorf("definitions: %w", err)
	}
	if d.Format != dataFormat {
		return nil, fmt.Errorf("definitions: data format %d, want %d", d.Format, dataFormat)
	}
	fp, err := d.ComputeFingerprint()
	if err != nil {
		return nil, fmt.Errorf("definitions: %w", err)
	}
	if fp != d.Fingerprint {
		return nil, fmt.Errorf("definitions: fingerprint %q does not match the content (%s)", d.Fingerprint, fp)
	}
	return &d, nil
}
