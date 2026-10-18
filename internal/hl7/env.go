package hl7

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Pinned es un package fijado en una lista «sha256  archivo.tgz» (el formato
// de scripts/packages.sha256 y scripts/hl7-packages.sha256).
type Pinned struct {
	SHA256 string
	File   string // p. ej. «hl7.terminology.r5-7.1.0.tgz»
	ID     string // p. ej. «hl7.terminology.r5#7.1.0», como lo nombra validator_cli
}

// ReadPinned lee una lista de packages fijados.
func ReadPinned(path string) ([]Pinned, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: una lista del repo
	if err != nil {
		return nil, err
	}
	return parsePinned(string(b))
}

func parsePinned(s string) ([]Pinned, error) {
	var out []Pinned
	for n, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 || !strings.HasSuffix(f[1], ".tgz") {
			return nil, fmt.Errorf("line %d: want «sha256  name-version.tgz», got %q", n+1, line)
		}
		base := strings.TrimSuffix(f[1], ".tgz")
		i := strings.LastIndex(base, "-")
		if i <= 0 {
			return nil, fmt.Errorf("line %d: %s has no version", n+1, f[1])
		}
		out = append(out, Pinned{SHA256: f[0], File: f[1], ID: base[:i] + "#" + base[i+1:]})
	}
	return out, nil
}

// EnvHash identifica el ambiente de una corrida: los packages fijados (id y
// SHA-256, sin importar el orden) y la versión FHIR. No hashea el home, donde
// validator_cli escribe sus propios archivos (packages.ini).
func EnvHash(pkgs []Pinned, fhirVersion string) string {
	ids := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		ids = append(ids, p.ID+"="+p.SHA256)
	}
	slices.Sort(ids)
	s := sha256.Sum256([]byte(fhirVersion + "\n" + strings.Join(ids, "\n")))
	return hex.EncodeToString(s[:])
}

// FileSHA256 es el SHA-256 de un archivo, en hexadecimal.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: un archivo fijado
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// BuildHome arma el home aislado de validator_cli con los packages fijados:
// verifica el SHA-256 de cada .tgz de dir y lo extrae en
// home/.fhir/packages/<id>/, la estructura de la caché de validator_cli. Con
// -no-http-access, el validador no instala nada más (plan 001c §3.3).
func BuildHome(home, dir string, pkgs []Pinned) error {
	// Desde cero: un archivo que no venga de un package fijado no sobrevive
	// de una corrida anterior (ronda 1 del code review, Codex 4).
	if err := os.RemoveAll(filepath.Join(home, ".fhir", "packages")); err != nil {
		return err
	}
	for _, p := range pkgs {
		src := filepath.Join(dir, p.File)
		sum, err := FileSHA256(src)
		if err != nil {
			return err
		}
		if sum != p.SHA256 {
			return fmt.Errorf("%s: SHA-256 %s, pinned %s", p.File, sum, p.SHA256)
		}
		if err := extract(src, filepath.Join(home, ".fhir", "packages", p.ID)); err != nil {
			return fmt.Errorf("%s: %w", p.File, err)
		}
	}
	return nil
}

func extract(tgz, dst string) error {
	f, err := os.Open(tgz) //nolint:gosec // G304: un .tgz verificado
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
		// Un .tgz descargado no puede escribir fuera de su directorio.
		name := filepath.Clean(h.Name)
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("entry %q escapes the package directory", h.Name)
		}
		path := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644) //nolint:gosec // G304: dentro de dst
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil { //nolint:gosec // G110: packages fijados por SHA-256
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("entry %q: unsupported type %c", h.Name, h.Typeflag)
		}
	}
}

// CheckSummary verifica que el Package Summary de una corrida de
// validator_cli («[a#1, b#2]») tenga solo packages fijados.
func CheckSummary(summary string, pinned []Pinned) error {
	// Probe devuelve la lista sin corchetes; el log la imprime con ellos.
	s := strings.TrimSpace(summary)
	if strings.HasPrefix(s, "[") != strings.HasSuffix(s, "]") {
		return fmt.Errorf("not a package summary: %q", summary)
	}
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("empty package summary: %q", summary)
	}
	for _, id := range strings.Split(s, ",") {
		id = strings.TrimSpace(id)
		if !strings.Contains(id, "#") {
			return fmt.Errorf("not a package id in the summary: %q", id)
		}
		if !slices.ContainsFunc(pinned, func(p Pinned) bool { return p.ID == id }) {
			return fmt.Errorf("validator_cli loaded %s, which is not pinned", id)
		}
	}
	return nil
}
