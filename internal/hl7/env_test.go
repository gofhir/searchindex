package hl7

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// writeTgz escribe un package mínimo y devuelve su SHA-256.
func writeTgz(t *testing.T, path, content string) string {
	return writeTgzEntry(t, path, "package/package.json", content)
}

func writeTgzEntry(t *testing.T, path, entry, content string) string {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := []byte(content)
	if err := tw.WriteHeader(&tar.Header{Name: entry, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	for _, c := range []interface{ Close() error }{tw, gz, f} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestParsePinnedPackages(t *testing.T) {
	ps, err := parsePinned("aa  hl7.terminology.r5-7.1.0.tgz\nbb  hl7.fhir.xver-extensions-0.1.0.tgz\n\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []Pinned{{SHA256: "aa", File: "hl7.terminology.r5-7.1.0.tgz", ID: "hl7.terminology.r5#7.1.0"}, {SHA256: "bb", File: "hl7.fhir.xver-extensions-0.1.0.tgz", ID: "hl7.fhir.xver-extensions#0.1.0"}}
	if len(ps) != 2 || ps[0] != want[0] || ps[1] != want[1] {
		t.Fatalf("got %+v", ps)
	}
	if _, err := parsePinned("aa hl7.x.tgz extra words\n"); err == nil {
		t.Error("a malformed line was accepted")
	}
}

// TestEnvHash: no depende del orden de la lista, y cambia con cualquier SHA
// o con la versión FHIR.
func TestEnvHash(t *testing.T) {
	a := []Pinned{{SHA256: "1", ID: "x#1"}, {SHA256: "2", ID: "y#1"}}
	b := []Pinned{a[1], a[0]}
	if EnvHash(a, "4.0.1") != EnvHash(b, "4.0.1") {
		t.Error("order changes the hash")
	}
	c := []Pinned{{SHA256: "1", ID: "x#1"}, {SHA256: "3", ID: "y#1"}}
	if EnvHash(a, "4.0.1") == EnvHash(c, "4.0.1") || EnvHash(a, "4.0.1") == EnvHash(a, "5.0.0") {
		t.Error("a different environment has the same hash")
	}
}

// TestBuildHomeVerifies: el home se arma solo con .tgz cuyo SHA-256
// coincide, en la estructura de la caché de validator_cli.
func TestBuildHomeVerifies(t *testing.T) {
	src := t.TempDir()
	sum := writeTgz(t, filepath.Join(src, "hl7.x-1.0.0.tgz"), `{"name":"hl7.x","version":"1.0.0"}`)
	home := t.TempDir()
	if err := BuildHome(home, src, []Pinned{{SHA256: sum, File: "hl7.x-1.0.0.tgz", ID: "hl7.x#1.0.0"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".fhir", "packages", "hl7.x#1.0.0", "package", "package.json")); err != nil {
		t.Fatal(err)
	}
	if err := BuildHome(t.TempDir(), src, []Pinned{{SHA256: "00", File: "hl7.x-1.0.0.tgz", ID: "hl7.x#1.0.0"}}); err == nil {
		t.Error("a package with another SHA-256 was installed")
	}
}

// TestCheckSummary: el Package Summary de una corrida solo puede tener
// packages fijados (plan 001c §3.3).
func TestCheckSummary(t *testing.T) {
	pinned := []Pinned{{ID: "hl7.fhir.r4.core#4.0.1"}, {ID: "hl7.terminology#7.4.0"}}
	// Con corchetes, como lo imprime el log; sin ellos, como lo devuelve Probe.
	for _, s := range []string{"[hl7.fhir.r4.core#4.0.1, hl7.terminology#7.4.0]", "hl7.fhir.r4.core#4.0.1, hl7.terminology#7.4.0"} {
		if err := CheckSummary(s, pinned); err != nil {
			t.Errorf("pinned summary %q rejected: %v", s, err)
		}
	}
	for _, s := range []string{"[hl7.fhir.r4.core#4.0.1, hl7.terminology#7.5.0]", "", "[]", "[hl7.fhir.r4.core#4.0.1", "hl7.fhir.r4.core#4.0.1, other"} {
		if err := CheckSummary(s, pinned); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// TestBuildHomeRejectsEscapingEntries: un .tgz con una entrada fuera de su
// directorio no se extrae, aunque su SHA-256 esté fijado.
func TestBuildHomeRejectsEscapingEntries(t *testing.T) {
	src := t.TempDir()
	for _, entry := range []string{"../escape.json", "package/../../escape.json", "/abs.json"} {
		sum := writeTgzEntry(t, filepath.Join(src, "hl7.x-1.0.0.tgz"), entry, "{}")
		home := t.TempDir()
		if err := BuildHome(home, src, []Pinned{{SHA256: sum, File: "hl7.x-1.0.0.tgz", ID: "hl7.x#1.0.0"}}); err == nil {
			t.Errorf("%s: extracted", entry)
		}
	}
}

// TestBuildHomeStartsClean: un archivo que no viene de un package fijado no
// sobrevive en el home (Codex 4).
func TestBuildHomeStartsClean(t *testing.T) {
	src := t.TempDir()
	sum := writeTgz(t, filepath.Join(src, "hl7.x-1.0.0.tgz"), `{"name":"hl7.x","version":"1.0.0"}`)
	home := t.TempDir()
	extra := filepath.Join(home, ".fhir", "packages", "hl7.x#1.0.0", "package", "Extra.json")
	stray := filepath.Join(home, ".fhir", "packages", "hl7.y#9.9.9", "package", "package.json")
	for _, f := range []string{extra, stray} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := BuildHome(home, src, []Pinned{{SHA256: sum, File: "hl7.x-1.0.0.tgz", ID: "hl7.x#1.0.0"}}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{extra, stray} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s survived", f)
		}
	}
}
