package searchindex_test

// La entrada de la prueba diferencial (plan 001f §2): el volcado de server
// leído sin colapsar ni saltar nada, su inventario contra la entrada, el
// manifiesto que lo ata a lo que se le dio y el volcado de los recursos
// generados que server lee.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Los valores que server escribió para un recurso, como los vuelca
// tools/serverdump. Solo se leen los campos de las claves de comparación
// (diff_server_test.go): el volcado trae más, y leerlo todo costaba memoria
// sin que nada lo usara. De raw, el error de fhirpath y no sus resultados.
type (
	oldToken struct{ Param, System, Value string }

	oldString struct{ Param, Original string }

	oldRef struct{ Param, URL string }

	// oldDate: el inicio, en UTC con nanosegundos. El fin de server es
	// inclusivo y el de searchindex no, así que no se compara.
	oldDate struct{ Param, Start string }

	oldNumber struct{ Param, Value string }

	oldQuantity struct{ Param, Value, System, Code string }

	// oldCoordinates es un CoordinatesValue de server (near).
	oldCoordinates struct{ Param, Latitude, Longitude string }

	oldLine struct {
		Name         string `json:"name"`
		ResourceType string `json:"resourceType"`
		Error        string `json:"error"`
		Tokens       []oldToken
		Strings      []oldString
		References   []oldRef
		URIs         []struct{ Param, Value string }
		Dates        []oldDate        `json:"dates"`
		Numbers      []oldNumber      `json:"numbers"`
		Quantities   []oldQuantity    `json:"quantities"`
		Coordinates  []oldCoordinates `json:"coordinates"`
		Raw          map[string]struct {
			Error string `json:"error"`
		} `json:"raw"`
	}
)

// readDump lee un volcado de serverdump. Un nombre repetido o una línea sin
// name ni resourceType es un error: antes se colapsaban en silencio
// (hallazgo 4 de Codex en la ronda adversarial).
func readDump(r io.Reader) (map[string]oldLine, error) {
	out := map[string]oldLine{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 256<<20)
	for n := 1; sc.Scan(); n++ {
		var l oldLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if l.Name == "" || l.ResourceType == "" {
			return nil, fmt.Errorf("line %d: no name or resourceType", n)
		}
		if _, dup := out[l.Name]; dup {
			return nil, fmt.Errorf("line %d: %s appears twice", n, l.Name)
		}
		out[l.Name] = l
	}
	return out, sc.Err()
}

// sourceProblems lee el volcado de una fuente y su manifiesto, y los compara
// con la entrada que el test tiene hoy. Un volcado ilegible o sin manifiesto
// también es un problema.
func sourceProblems(dumpFile, inputSHA string, inputs []example, dumperSHA string) (map[string]oldLine, []string) {
	raw, err := os.ReadFile(dumpFile + ".manifest.json")
	if err != nil {
		return nil, []string{fmt.Sprintf("%v: regenerate with make check-server-diff", err)}
	}
	var m dumpManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, []string{fmt.Sprintf("%s.manifest.json: %v", dumpFile, err)}
	}
	f, err := os.Open(dumpFile)
	if err != nil {
		return nil, []string{err.Error()}
	}
	defer f.Close()
	dump, err := readDump(f)
	if err != nil {
		return nil, []string{fmt.Sprintf("%s: %v", dumpFile, err)}
	}
	problems := manifestProblems(m, inputSHA, len(inputs), dumperSHA)
	return dump, append(problems, inventoryProblems(inputs, dump)...)
}

// inventoryProblems: cada recurso de la entrada tiene su línea en el volcado,
// con el mismo resourceType y sin error de server, y el volcado no trae
// recursos que la entrada no tiene (plan 001f §3.4).
func inventoryProblems(inputs []example, dump map[string]oldLine) []string {
	var out []string
	seen := map[string]bool{}
	for _, in := range inputs {
		if seen[in.name] {
			out = append(out, in.name+": twice in the input")
			continue
		}
		seen[in.name] = true
		o, ok := dump[in.name]
		switch {
		case !ok:
			out = append(out, in.name+": missing from the server dump")
		case o.ResourceType != in.resourceType:
			out = append(out, fmt.Sprintf("%s: resourceType %s in the dump, %s in the input", in.name, o.ResourceType, in.resourceType))
		case o.Error != "":
			out = append(out, fmt.Sprintf("%s: server failed: %s", in.name, o.Error))
		}
	}
	for name := range dump {
		if !seen[name] {
			out = append(out, name+": in the server dump but not in the input")
		}
	}
	sort.Strings(out)
	return out
}

// dumpManifest: lo que serverdump leyó (el SHA-256 de su entrada y cuántos
// recursos) y escribió. scripts/server-diff.sh le agrega el SHA-256 de
// tools/serverdump/main.go.
type dumpManifest struct {
	InputSHA256  string `json:"inputSHA256"`
	Read         int    `json:"read"`
	Written      int    `json:"written"`
	DumperSHA256 string `json:"dumperSHA256"`
}

// manifestProblems compara el manifiesto con lo que el test ve: la entrada
// que daría hoy, cuántos recursos tiene y el código de serverdump. Un volcado
// viejo no pasa (plan 001f §3.4).
func manifestProblems(m dumpManifest, inputSHA string, inputs int, dumperSHA string) []string {
	var out []string
	if m.InputSHA256 != inputSHA {
		out = append(out, fmt.Sprintf("the dump read input %s, the test has %s", m.InputSHA256, inputSHA))
	}
	if m.Read != inputs || m.Written != inputs {
		out = append(out, fmt.Sprintf("serverdump read %d and wrote %d resources, the input has %d", m.Read, m.Written, inputs))
	}
	if m.DumperSHA256 != dumperSHA {
		out = append(out, fmt.Sprintf("the dump was written by serverdump %s, the repo has %s", m.DumperSHA256, dumperSHA))
	}
	return out
}

func fileSHA256(t *testing.T, file string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// writeGenDump escribe los recursos generados, uno {name, resource} por
// línea, en el orden de generatedInstances, y devuelve el SHA-256 de lo
// escrito. El volcado y el test lo calculan con la misma función.
func writeGenDump(w io.Writer, inputs []example) (string, error) {
	h := sha256.New()
	bw := bufio.NewWriter(io.MultiWriter(w, h))
	for _, in := range inputs {
		line, err := json.Marshal(struct {
			Name     string          `json:"name"`
			Resource json.RawMessage `json:"resource"`
		}{in.name, in.raw})
		if err != nil {
			return "", err
		}
		if _, err := bw.Write(append(line, '\n')); err != nil {
			return "", err
		}
	}
	if err := bw.Flush(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// generatedInputs: las instancias de gen como entradas del diferencial, con
// su nombre de instancia (único entre tipos).
func generatedInputs(t testing.TB, dir string, v version) []example {
	t.Helper()
	var out []example
	for _, gi := range generatedInstances(t, dir, v) {
		out = append(out, example{name: gi.Name, resourceType: gi.resourceType, raw: gi.JSON()})
	}
	return out
}

// TestWriteGeneratedForServerDiff escribe <SEARCHINDEX_GEN_DUMP>/gen-<v>.ndjson
// para que serverdump los lea (scripts/server-diff.sh). Sin la variable se
// omite.
func TestWriteGeneratedForServerDiff(t *testing.T) {
	out := os.Getenv("SEARCHINDEX_GEN_DUMP")
	if out == "" {
		t.Skip("SEARCHINDEX_GEN_DUMP not set (make check-server-diff)")
	}
	dir := packagesDir(t)
	for _, v := range versions {
		f, err := os.Create(filepath.Join(out, "gen-"+strings.ToLower(v.name)+".ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		inputs := generatedInputs(t, dir, v)
		sum, err := writeGenDump(f, inputs)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d generated resources, sha256 %s", v.name, len(inputs), sum)
	}
}
