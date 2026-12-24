// Command gendefs genera los datos embebidos del paquete definitions desde un
// lock de fhirpkg y la carpeta con sus packages (.tgz): abre el lock, arma el
// fhirpkg.Context y escribe su Data (definitions.DataFromSet: DataFromContext más las CompartmentDefinition). Es el mismo
// camino que usa quien carga definiciones en tiempo de ejecución.
//
// Uso: go run ./cmd/gendefs -lock definitions/locks/r4.lock -dir .cache/packages -out definitions/data/r4.json.gz
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/gofhir/fhirpkg"
	"github.com/gofhir/searchindex/definitions"
)

func main() {
	lock := flag.String("lock", "", "fhirpkg lock file")
	dir := flag.String("dir", "", "directory with the packages of the lock (name-version.tgz)")
	out := flag.String("out", "", "output .json.gz file")
	flag.Parse()
	if *lock == "" || *dir == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*lock, *dir, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(lockFile, dir, out string) error {
	lock, err := fhirpkg.ReadLockFile(lockFile)
	if err != nil {
		return err
	}
	set, err := fhirpkg.Open(lock, dir)
	if err != nil {
		return err
	}
	c, err := fhirpkg.NewContext(set)
	if err != nil {
		return err
	}
	d, err := definitions.DataFromSet(set, c)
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
	fmt.Printf("%s: FHIR %s, %d SearchParameters in the catalog, %d types with parameters, %d conflicts, %d types with repeating paths, %d binding systems, %d compartments (%v)\n",
		out, d.FHIRVersion, len(d.SearchParameters), len(d.Params), len(d.Conflicts), len(d.ArrayPaths), len(d.BindingSystems), len(d.Compartments), d.Packages)
	return nil
}
