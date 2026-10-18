// Command gendefs genera los datos embebidos del paquete definitions a partir
// de uno o más packages NPM de FHIR (.tgz), con definitions.ReadPackages: el
// mismo código que usa la carga en tiempo de ejecución (definitions.LoadPackages).
//
// Uso: go run ./cmd/gendefs -package hl7.fhir.r4.core-4.0.1.tgz -out definitions/data/r4.json.gz
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/gofhir/searchindex/definitions"
)

type packages []string

func (p *packages) String() string     { return strings.Join(*p, ",") }
func (p *packages) Set(v string) error { *p = append(*p, v); return nil }

func main() {
	var pkgs packages
	flag.Var(&pkgs, "package", "package NPM de FHIR (.tgz); se puede repetir (núcleo primero)")
	out := flag.String("out", "", "archivo de salida .json.gz")
	flag.Parse()
	if len(pkgs) == 0 || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(pkgs, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(pkgs []string, out string) error {
	d, err := definitions.ReadPackages(pkgs...)
	if err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := d.Encode(f); err != nil {
		return err
	}
	fmt.Printf("%s: FHIR %s, %d SearchParameter, %d tipos con rutas repetibles, %d tipos con base (%s)\n",
		out, d.FHIRVersion, len(d.SearchParameters), len(d.ArrayPaths), len(d.BaseTypes), strings.Join(d.Packages, ", "))
	return nil
}
