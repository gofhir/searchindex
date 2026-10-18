package hl7

import (
	"os"
	"path/filepath"
	"testing"
)

// TestParseCoreManifest: la versión FHIR sale del package.json del package
// core; R4 usa «fhir-version-list» y R4B/R5 «fhirVersions» (plan 001c §3.2,
// hallazgo R2-C1). Los casos se escribieron a mano desde los package.json
// oficiales.
func TestParseCoreManifest(t *testing.T) {
	tests := []struct {
		name, json, id, version string
		wantErr                 bool
	}{
		{"r4 style", `{"name":"hl7.fhir.r4.core","version":"4.0.1","fhir-version-list":["4.0.1"]}`, "hl7.fhir.r4.core#4.0.1", "4.0.1", false},
		{"r5 style", `{"name":"hl7.fhir.r5.core","version":"5.0.0","fhirVersions":["5.0.0"]}`, "hl7.fhir.r5.core#5.0.0", "5.0.0", false},
		{"both agree", `{"name":"x","version":"1","fhirVersions":["4.3.0"],"fhir-version-list":["4.3.0"]}`, "x#1", "4.3.0", false},
		{"both disagree", `{"name":"x","version":"1","fhirVersions":["4.3.0"],"fhir-version-list":["4.0.1"]}`, "", "", true},
		{"none", `{"name":"x","version":"1"}`, "", "", true},
		{"several", `{"name":"x","version":"1","fhirVersions":["4.0.1","5.0.0"]}`, "", "", true},
		{"no name", `{"version":"1","fhirVersions":["4.0.1"]}`, "", "", true},
		{"not json", `{`, "", "", true},
	}
	for _, tt := range tests {
		id, v, err := parseCoreManifest([]byte(tt.json))
		if (err != nil) != tt.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tt.name, err, tt.wantErr)
			continue
		}
		if id != tt.id || v != tt.version {
			t.Errorf("%s: got %q %q, want %q %q", tt.name, id, v, tt.id, tt.version)
		}
	}
}

// TestCoreOfOfficialPackages: sobre los tres .tgz fijados en el repo.
func TestCoreOfOfficialPackages(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Skip("SEARCHINDEX_PACKAGES not set (make check-hl7)")
	}
	want := map[string][2]string{
		"hl7.fhir.r4.core-4.0.1.tgz":  {"hl7.fhir.r4.core#4.0.1", "4.0.1"},
		"hl7.fhir.r4b.core-4.3.0.tgz": {"hl7.fhir.r4b.core#4.3.0", "4.3.0"},
		"hl7.fhir.r5.core-5.0.0.tgz":  {"hl7.fhir.r5.core#5.0.0", "5.0.0"},
	}
	for file, w := range want {
		id, v, err := CoreOf(filepath.Join(dir, file))
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		if id != w[0] || v != w[1] {
			t.Errorf("%s: got %q %q, want %q %q", file, id, v, w[0], w[1])
		}
	}
}
