package searchindex_test

// Comparación informativa contra el Extractor de gofhir/server (plan 001 §4;
// plan 004 §8.2). server no es la referencia de corrección: lo son los
// oráculos de la especificación (source_completeness_test.go,
// source_values_test.go y los de cada tipo). Esta prueba solo mide cuánto se
// parecen los dos Extractores y avisa si esa distancia cambia.
//
// server corre en su propio módulo, con sus propias dependencias:
// scripts/server-diff.sh (make check-server-diff) ejecuta tools/serverdump en
// un worktree temporal de go-fhir-server y escribe un NDJSON por versión y
// fuente. Para cada recurso y parámetro se comparan los valores de los dos
// lados como multiconjuntos de claves y se cuentan las diferencias por
// versión, fuente, tipo de parámetro y dirección (solo en server, solo en
// searchindex). Por grupo, el dorado guarda la cuenta y el SHA-256 de las
// diferencias ordenadas, para que dos cambios que se compensan no pasen.
//
// Una diferencia sin explicar no hace fallar el test. Falla si el dorado
// cambia (SEARCHINDEX_UPDATE_DIFF_GOLDEN=1 lo regenera y el diff se revisa a
// mano) o si la entrada es inválida: un volcado sin manifiesto, de otra
// entrada o de otro serverdump, o con recursos de más o de menos. Las
// diferencias conocidas y sus causas son prosa en docs/DESIGN.md §5 y §7.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// diffGroup: la cuenta de un grupo y el SHA-256 de sus diferencias, una por
// línea y ordenadas. El grupo de pares no tiene hash.
type diffGroup struct {
	Count  int    `json:"count"`
	SHA256 string `json:"sha256,omitempty"`
}

// diffGolden: por versión y fuente, los grupos «<tipo> <dirección>». Las
// direcciones son only-server, only-searchindex y server-error (la
// expresión falla en el fhirpath de server); pairs cuenta los pares
// recurso-parámetro comparados y not-compared los que no se comparan.
type diffGolden map[string]map[string]map[string]diffGroup

const diffGoldenFile = "testdata/server-diff.json"

// Las direcciones de una diferencia.
const (
	dirOnlyServer = "only-server"
	dirOnlyOwn    = "only-searchindex"
	dirServerFail = "server-error"
	dirPairs      = "pairs"
	dirSkipped    = "not-compared"
)

// diffTally cuenta las diferencias de una fuente.
type diffTally struct {
	counts  map[string]int
	lines   map[string][]string
	samples map[string][]string
}

func newDiffTally() *diffTally {
	return &diffTally{counts: map[string]int{}, lines: map[string][]string{}, samples: map[string][]string{}}
}

// count suma n al grupo que no lleva diferencias (pares, no comparados).
func (d *diffTally) count(typ, dir string, n int) { d.counts[typ+" "+dir] += n }

// add anota una diferencia del grupo.
func (d *diffTally) add(typ, dir, line string) {
	g := typ + " " + dir
	d.counts[g]++
	d.lines[g] = append(d.lines[g], line)
	if len(d.samples[g]) < 3 {
		d.samples[g] = append(d.samples[g], line)
	}
}

// groups: las cuentas y los hashes. Ordena las líneas de cada grupo y las
// suelta: no se vuelven a usar.
func (d *diffTally) groups() map[string]diffGroup {
	out := map[string]diffGroup{}
	for g, n := range d.counts {
		out[g] = diffGroup{Count: n}
	}
	for g, lines := range d.lines {
		sort.Strings(lines)
		h := sha256.New()
		for _, l := range lines {
			h.Write([]byte(l))
			h.Write([]byte{'\n'})
		}
		out[g] = diffGroup{Count: len(lines), SHA256: hex.EncodeToString(h.Sum(nil))}
		d.lines[g] = nil
	}
	return out
}

// decimalKey: un decimal sin su escala (1.50 y 1.5 son el mismo valor); un
// texto que no lo es queda como está.
func decimalKey(s string) string {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return s
	}
	return d.String()
}

// comparedTypes: los tipos de parámetro que se comparan. Un composite no
// tiene filas en server: lo resuelve en la consulta con un JOIN de los
// parámetros de sus componentes, así que no hay valores que comparar.
var comparedTypes = map[string]bool{"token": true, "string": true, "uri": true, "reference": true, "date": true, "number": true, "quantity": true, "special": true}

// serverKeys: las claves de los valores de server para el parámetro. Cada
// clave tiene los campos que los dos lados tienen en común: no incluye lo
// que solo uno de los dos guarda (display y text de un token, el fin de un
// intervalo, la forma canónica).
func serverKeys(o oldLine, sp searchindex.SearchParameter) []string {
	var out []string
	switch sp.Type {
	case "token":
		for _, x := range o.Tokens {
			if x.Param == sp.Code {
				out = append(out, x.System+"|"+x.Value)
			}
		}
	case "string":
		for _, x := range o.Strings {
			if x.Param == sp.Code {
				out = append(out, x.Original)
			}
		}
	case "uri":
		for _, x := range o.URIs {
			if x.Param == sp.Code {
				out = append(out, x.Value)
			}
		}
	case "reference":
		for _, x := range o.References {
			if x.Param == sp.Code {
				out = append(out, x.URL)
			}
		}
	case "date":
		for _, x := range o.Dates {
			if x.Param == sp.Code {
				out = append(out, x.Start)
			}
		}
	case "number":
		for _, x := range o.Numbers {
			if x.Param == sp.Code {
				out = append(out, decimalKey(x.Value))
			}
		}
	case "quantity":
		for _, x := range o.Quantities {
			if x.Param == sp.Code {
				out = append(out, decimalKey(x.Value)+"|"+x.System+"|"+x.Code)
			}
		}
	case "special":
		for _, x := range o.Coordinates {
			if x.Param == sp.Code {
				out = append(out, decimalKey(x.Latitude)+","+decimalKey(x.Longitude))
			}
		}
	}
	return out
}

// ownKeys: lo mismo del lado de searchindex, con las mismas claves.
func ownKeys(ix searchindex.Index, sp searchindex.SearchParameter) []string {
	var out []string
	switch sp.Type {
	case "token":
		for _, x := range ix.Tokens[sp.Code] {
			out = append(out, x.System+"|"+x.Code)
		}
	case "string":
		for _, x := range ix.Strings[sp.Code] {
			out = append(out, x.Exact)
		}
	case "uri":
		out = append(out, ix.URIs[sp.Code]...)
	case "reference":
		for _, x := range ix.References[sp.Code] {
			out = append(out, x.URL)
		}
	case "date":
		for _, x := range ix.Dates[sp.Code] {
			out = append(out, x.Start.UTC().Format(time.RFC3339Nano))
		}
	case "number":
		for _, x := range ix.Numbers[sp.Code] {
			out = append(out, x.Value.String())
		}
	case "quantity":
		for _, x := range ix.Quantities[sp.Code] {
			out = append(out, x.Value.String()+"|"+x.System+"|"+x.Code)
		}
	case "special":
		for _, x := range ix.Coordinates[sp.Code] {
			out = append(out, x.Latitude.String()+","+x.Longitude.String())
		}
	}
	return out
}

// compareValues compara un par recurso-parámetro y anota sus diferencias.
func (d *diffTally) compareValues(where string, sp searchindex.SearchParameter, o oldLine, ix searchindex.Index) {
	if !comparedTypes[sp.Type] {
		d.count(sp.Type, dirSkipped, 1)
		return
	}
	d.count(sp.Type, dirPairs, 1)
	// Un error de fhirpath en server no es una igualdad: no hay valores
	// suyos que comparar.
	if o.Raw[sp.Code].Error != "" {
		d.add(sp.Type, dirServerFail, where+" "+sp.Code)
		return
	}
	onlyOwn, onlyServer := multisetDiff(ownKeys(ix, sp), serverKeys(o, sp))
	for _, k := range onlyServer {
		d.add(sp.Type, dirOnlyServer, fmt.Sprintf("%s %s %s", where, sp.Code, k))
	}
	for _, k := range onlyOwn {
		d.add(sp.Type, dirOnlyOwn, fmt.Sprintf("%s %s %s", where, sp.Code, k))
	}
}

func TestDiffAgainstServerExtractor(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_SERVER_DIFF")
	if dir == "" {
		t.Skip("SEARCHINDEX_SERVER_DIFF not set (make check-server-diff)")
	}
	commit, err := os.ReadFile(filepath.Join(dir, "server-commit"))
	if err != nil {
		t.Fatalf("server-commit missing in %s: regenerate with make check-server-diff", dir)
	}
	t.Logf("server Extractor at commit %s", strings.TrimSpace(string(commit)))
	// scripts/server-diff.sh pasa el HEAD actual de server: un volcado viejo
	// no puede pasar en silencio.
	if want := os.Getenv("SEARCHINDEX_SERVER_COMMIT"); want != "" && want != strings.TrimSpace(string(commit)) {
		t.Fatalf("dump is from commit %s but server is at %s: regenerate with make check-server-diff", strings.TrimSpace(string(commit)), want)
	}
	// Los ejemplos de una versión ocupan unos 150 MB vivos mientras se
	// comparan, y cada Extract deja basura: con el 100 % por defecto el pico
	// pasaba de 0,68 GB; con el 25 % baja a unos 0,47 GB con el mismo tiempo
	// de pared (medido el 01-11-2026).
	defer debug.SetGCPercent(debug.SetGCPercent(25))
	pkgs := packagesDir(t)
	dumperSHA := fileSHA256(t, filepath.Join("tools", "serverdump", "main.go"))
	golden := diffGolden{}
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			defs, err := v.defs()
			if err != nil {
				t.Fatal(err)
			}
			e := newExtractor(t, v)
			golden[v.name] = map[string]map[string]diffGroup{}
			// Cada fuente se carga cuando le toca y se suelta al terminar:
			// no conviven los ejemplos y los generados en memoria.
			for _, src := range []struct {
				name, dump string
				load       func() ([]example, string) // la entrada y su SHA-256
			}{
				{"examples", strings.ToLower(v.name) + ".ndjson", func() ([]example, string) {
					file := filepath.Join(pkgs, examplePackages[v.name])
					return readExamples(t, file), fileSHA256(t, file)
				}},
				{"generated", "gen-" + strings.ToLower(v.name) + ".ndjson", func() ([]example, string) {
					inputs := generatedInputs(t, pkgs, v)
					sum, err := writeGenDump(io.Discard, inputs)
					if err != nil {
						t.Fatal(err)
					}
					return inputs, sum
				}},
			} {
				inputs, inputSHA := src.load()
				old, problems := sourceProblems(filepath.Join(dir, src.dump), inputSHA, inputs, dumperSHA)
				for i, p := range problems {
					if i == 20 {
						t.Errorf("%s: … and %d more", src.name, len(problems)-i)
						break
					}
					t.Errorf("%s: %s", src.name, p)
				}
				tally := newDiffTally()
				for i := range inputs {
					ex := inputs[i]
					// Cada recurso y cada línea del volcado se sueltan al
					// terminar con ellos: nada de lo grande espera al final.
					inputs[i].raw = nil
					o, ok := old[ex.name]
					if !ok || o.Error != "" {
						continue // ya está en problems
					}
					res, err := e.Extract(ex.resourceType, ex.raw, nil)
					if err != nil {
						t.Errorf("%s: %v", ex.name, err)
						continue
					}
					for _, sp := range defs.SearchParameters(ex.resourceType) {
						tally.compareValues(ex.name, sp, o, res.Index)
					}
					delete(old, ex.name)
				}
				groups := tally.groups()
				golden[v.name][src.name] = groups
				logGroups(t, v.name+" "+src.name, groups, tally.samples)
			}
		})
	}
	if !t.Failed() {
		checkDiffGolden(t, golden)
	}
}

// logGroups muestra las cuentas y unas líneas de cada grupo con diferencias
// (go test -v), para leerlas sin abrir el dorado.
func logGroups(t *testing.T, what string, groups map[string]diffGroup, samples map[string][]string) {
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	for _, g := range names {
		t.Logf("%s: %-34s %d", what, g, groups[g].Count)
		for _, s := range samples[g] {
			t.Logf("    e.g. %s", s)
		}
	}
}

func checkDiffGolden(t *testing.T, got diffGolden) {
	t.Helper()
	if err := diffGoldenProblem(diffGoldenFile, got, os.Getenv("SEARCHINDEX_UPDATE_DIFF_GOLDEN") != ""); err != nil {
		t.Error(err)
	}
}

// diffGoldenProblem compara las cifras con el dorado de file, o lo escribe
// si update. Si cambia, nombra los grupos que cambiaron.
func diffGoldenProblem(file string, got diffGolden, update bool) error {
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if update {
		return os.WriteFile(file, b, 0o644)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("%w: create it with SEARCHINDEX_UPDATE_DIFF_GOLDEN=1 make check-server-diff", err)
	}
	if string(raw) == string(b) {
		return nil
	}
	var want diffGolden
	if err := json.Unmarshal(raw, &want); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	var changed []string
	for v, srcs := range got {
		for s, groups := range srcs {
			for g, n := range groups {
				if w, ok := want[v][s][g]; !ok || w != n {
					changed = append(changed, fmt.Sprintf("%s %s %s: %d -> %d", v, s, g, w.Count, n.Count))
				}
			}
		}
	}
	for v, srcs := range want {
		for s, groups := range srcs {
			for g, w := range groups {
				if _, ok := got[v][s][g]; !ok {
					changed = append(changed, fmt.Sprintf("%s %s %s: %d -> gone", v, s, g, w.Count))
				}
			}
		}
	}
	sort.Strings(changed)
	if len(changed) > 20 {
		changed = append(changed[:20], fmt.Sprintf("… and %d more", len(changed)-20))
	}
	return fmt.Errorf("%s changed (a count equal with another hash means other differences); review with SEARCHINDEX_UPDATE_DIFF_GOLDEN=1 make check-server-diff and git diff:\n  %s", file, strings.Join(changed, "\n  "))
}
