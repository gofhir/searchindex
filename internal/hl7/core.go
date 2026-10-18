package hl7

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
)

// CoreOf lee del package.json de un package core (.tgz) su id
// («nombre#versión») y la versión FHIR con la que corre validator_cli
// (-version). Sale de la especificación, no de una tabla (plan 001c §3.2).
func CoreOf(tgz string) (id, fhirVersion string, err error) {
	f, err := os.Open(tgz)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", tgz, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return "", "", fmt.Errorf("%s: no package/package.json", tgz)
		}
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", tgz, err)
		}
		if h.Name != "package/package.json" {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", tgz, err)
		}
		id, v, err := parseCoreManifest(b)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", tgz, err)
		}
		return id, v, nil
	}
}

// parseCoreManifest acepta las dos claves de versión FHIR que usan los
// packages oficiales: «fhir-version-list» (R4 4.0.1) y «fhirVersions» (R4B,
// R5). Si están las dos tienen que coincidir, y la versión tiene que ser una.
func parseCoreManifest(b []byte) (id, fhirVersion string, err error) {
	var m struct {
		Name         string   `json:"name"`
		Version      string   `json:"version"`
		FHIRVersions []string `json:"fhirVersions"`
		VersionList  []string `json:"fhir-version-list"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return "", "", err
	}
	if m.Name == "" || m.Version == "" {
		return "", "", errors.New("package.json without name or version")
	}
	vs := m.FHIRVersions
	if len(vs) == 0 {
		vs = m.VersionList
	} else if len(m.VersionList) > 0 && !slices.Equal(vs, m.VersionList) {
		return "", "", fmt.Errorf("fhirVersions %v and fhir-version-list %v disagree", vs, m.VersionList)
	}
	if len(vs) != 1 {
		return "", "", fmt.Errorf("want exactly one FHIR version, got %v", vs)
	}
	return m.Name + "#" + m.Version, vs[0], nil
}
