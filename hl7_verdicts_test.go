//go:build hl7

package searchindex_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gofhir/searchindex/internal/hl7"
)

// hl7Env es el ambiente fijado de una versión (plan 001c §3.3).
type hl7Env struct {
	jarSHA, jarURL string
	fhirVersion    string
	coreID         string
	pkgs           []hl7.Pinned // el core y los de scripts/hl7-packages.sha256
}

func pinnedHL7Env(t testing.TB, dir string, v version) hl7Env {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("scripts", "validator.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(b))
	if len(f) != 3 {
		t.Fatalf("scripts/validator.sha256: want «sha256  validator_cli.jar  url», got %q", b)
	}
	core, err := hl7.ReadPinned(filepath.Join("scripts", "packages.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	extra, err := hl7.ReadPinned(filepath.Join("scripts", "hl7-packages.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	e := hl7Env{jarSHA: f[0], jarURL: f[2]}
	for _, p := range core {
		if p.File == corePackages[v.name] {
			e.pkgs = append(e.pkgs, p)
		}
	}
	if len(e.pkgs) != 1 {
		t.Fatalf("%s: %s is not pinned in scripts/packages.sha256", v.name, corePackages[v.name])
	}
	e.pkgs = append(e.pkgs, extra...)
	e.coreID, e.fhirVersion, err = hl7.CoreOf(filepath.Join(dir, corePackages[v.name]))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func verdictsPath(v version) string {
	return filepath.Join("testdata", "hl7", strings.ToLower(v.name)+".jsonl")
}

// TestHL7Verdicts: cada instancia generada tiene su veredicto de HL7
// versionado, juzgado en el ambiente fijado (plan 001c §3.4).
//
// Sin SEARCHINDEX_HL7_UPDATE (make check-hl7, sin Java) exige la cabecera
// fijada y exactamente las claves y hashes de la población. Con
// SEARCHINDEX_HL7_UPDATE=1 (make hl7, con Java) valida lo que falta, poda lo
// que ya no se genera y reescribe el archivo. Al final reporta las instancias
// por clase y las clases de error (informativo, sin umbrales: plan §3.8).
func TestHL7Verdicts(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		// make check-hl7 siempre la fija: aquí no se salta en silencio.
		t.Fatal("SEARCHINDEX_PACKAGES not set: run make check-hl7")
	}
	update := os.Getenv("SEARCHINDEX_HL7_UPDATE") != ""
	ds := loadDivergences(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			env := pinnedHL7Env(t, dir, v)
			ins := generatedInstances(t, dir, v)
			if update {
				updateVerdicts(t, dir, v, env, ins, ds)
			}
			h, lines, err := hl7.ReadVerdicts(verdictsPath(v))
			if err != nil {
				t.Fatalf("%v (run make hl7)", err)
			}
			if err := hl7.CheckSummary(h.Packages, env.pkgs); err != nil {
				t.Fatal(err)
			}
			want := hl7.Header{Jar: env.jarSHA, Env: hl7.EnvHash(env.pkgs, env.fhirVersion), FHIRVersion: env.fhirVersion, Policy: hl7.PolicyHash(hl7.ForVersion(ds, env.fhirVersion)), Protocol: hl7.Protocol}
			current := make(map[string]string, len(ins))
			for _, in := range ins {
				current[in.key()] = contentHash(in.JSON())
			}
			if stale := hl7.Stale(want, h, lines, current); len(stale) > 0 {
				t.Fatalf("%d verdicts are stale (run make hl7), e.g. %v", len(stale), stale[:min(5, len(stale))])
			}
			checkForbidden(t, v, ins, lines)
			reportVerdicts(t, v, lines)
			reportValidatedCoverage(t, v, ins, lines)
		})
	}
}

// loadDivergences lee testdata/hl7/divergences.json (ADR-004).
func loadDivergences(t testing.TB) []hl7.Divergence {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "hl7", "divergences.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ds []hl7.Divergence
	if err := json.Unmarshal(b, &ds); err != nil {
		t.Fatal(err)
	}
	ds, err = hl7.CompileDivergences(ds)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if _, err := os.Stat(filepath.Join("testdata", "hl7", d.Repro)); err != nil {
			t.Fatalf("divergence %q: repro %v", d.Pattern, err)
		}
	}
	return ds
}

func reportVerdicts(t *testing.T, v version, lines map[string]hl7.Line) {
	classes := map[string]int{}
	ids := map[string]int{}
	for _, l := range lines {
		c := string(l.Class)
		if l.Incomplete {
			c += " (incomplete)"
		}
		classes[c]++
		for _, e := range l.Errors {
			ids[e.ID]++
		}
	}
	var cs []string
	for c, n := range classes {
		cs = append(cs, fmt.Sprintf("%s %d", c, n))
	}
	sort.Strings(cs)
	t.Logf("%s: %d instances: %s", v.name, len(lines), strings.Join(cs, ", "))
	type kv struct {
		id string
		n  int
	}
	var top []kv
	for id, n := range ids {
		top = append(top, kv{id, n})
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].n != top[j].n {
			return top[i].n > top[j].n
		}
		return top[i].id < top[j].id
	})
	judged := len(lines) - classes[string(hl7.ClassNoVerdict)]
	for _, x := range top[:min(15, len(top))] {
		systemic := ""
		if x.n == judged {
			systemic = " (systemic: every judged instance)"
		}
		t.Logf("%s: %5d instances: %s%s", v.name, x.n, x.id, systemic)
	}
}

// hl7Item: un recurso que se juzga con validator_cli, con su clave.
type hl7Item struct {
	key  string
	json []byte
}

// updateVerdicts valida con validator_cli (make hl7) lo que la caché no tiene
// y reescribe el archivo de veredictos de la versión.
func updateVerdicts(t *testing.T, dir string, v version, env hl7Env, ins []generatedInstance, ds []hl7.Divergence) {
	t.Helper()
	items := make([]hl7Item, len(ins))
	for i, in := range ins {
		items[i] = hl7Item{in.key(), in.JSON()}
	}
	judgeHL7(t, dir, v, env, items, ds, verdictsPath(v), strings.ToLower(v.name), true)
}

// judgeHL7 juzga items en el ambiente fijado y escribe sus veredictos en
// path. work es la carpeta de trabajo bajo .cache/hl7/work. checks corre
// además los repro de las divergencias y la independencia del orden, que
// dependen del validador y no de la población: basta con una población.
func judgeHL7(t *testing.T, dir string, v version, env hl7Env, items []hl7Item, ds []hl7.Divergence, path, workName string, checks bool) {
	t.Helper()
	cache := filepath.Join(".cache", "hl7")
	jar := filepath.Join(cache, "validator_cli.jar")
	sum, err := hl7.FileSHA256(jar)
	if err != nil || sum != env.jarSHA {
		t.Fatalf("%s: SHA-256 %q, pinned %s (scripts/fetch-hl7.sh downloads it from %s)", jar, sum, env.jarSHA, env.jarURL)
	}
	home, err := filepath.Abs(filepath.Join(cache, "home"))
	if err != nil {
		t.Fatal(err)
	}
	if err := hl7.BuildHome(home, dir, env.pkgs); err != nil {
		t.Fatal(err)
	}
	work, err := filepath.Abs(filepath.Join(cache, "work", workName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	tx, err := filepath.Abs(filepath.Join(cache, "tx"))
	if err != nil {
		t.Fatal(err)
	}
	runner := hl7.Runner{Jar: jar, Version: env.fhirVersion, Home: home, CoreID: env.coreID, TxCache: tx,
		Workers: hl7Workers(t), JVMArgs: []string{"-Xmx2g"}}
	ctx := context.Background()
	summary, _, err := runner.Probe(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	if err := hl7.CheckSummary(summary, env.pkgs); err != nil {
		t.Fatal(err)
	}
	jarID, err := hl7.JarID(jar)
	if err != nil {
		t.Fatal(err)
	}
	c, err := hl7.OpenCache(hl7.CachePath(cache, jarID, env.fhirVersion, home), runner)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = summary
	files := make([]string, len(items))
	for i, in := range items {
		files[i] = filepath.Join(work, strings.ReplaceAll(in.key, "/", "__")+".json")
		if err := os.WriteFile(files[i], in.json, 0o644); err != nil { //nolint:gosec // G306: instancias de test
			t.Fatal(err)
		}
	}
	// Probe ya corrió en serie y armó lo que validator_cli escribe en el home;
	// las corridas en paralelo no pueden cambiarlo (Fable 3 del 001c-2).
	before := treeDigest(t, home)
	o, err := c.Validate(ctx, files, work)
	if err != nil {
		t.Fatal(err)
	}
	if after := treeDigest(t, home); after != before {
		t.Fatal("the parallel runs changed the validator_cli home")
	}
	if checks {
		checkRepros(ctx, t, runner, work, ds)
		checkOrderIndependence(ctx, t, runner, work, ds)
	}
	ds = hl7.ForVersion(ds, env.fhirVersion)
	keyed := make([]hl7.Keyed, len(items))
	for i, in := range items {
		keyed[i] = hl7.Keyed{Key: in.key, File: files[i], Hash: contentHash(in.json)}
	}
	lines, err := hl7.Lines(keyed, o, ds, summary)
	if err != nil {
		t.Fatal(err)
	}
	h := hl7.Header{Jar: env.jarSHA, Env: hl7.EnvHash(env.pkgs, env.fhirVersion), FHIRVersion: env.fhirVersion, Packages: summary, Policy: hl7.PolicyHash(ds), Protocol: hl7.Protocol}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := hl7.WriteVerdicts(path, h, lines); err != nil {
		t.Fatal(err)
	}
}

// checkRepros: cada repro de divergences.json produce el issue que su
// divergencia declara exactamente en sus fhirVersions: en ninguna otra
// (ADR-004 §4; ronda 1 del code review, Fable H4). Si el validador lo
// corrigió, o lo empezó a producir en otra versión, falla. Se valida sin
// caché, con el runner de la versión.
func checkRepros(ctx context.Context, t *testing.T, runner hl7.Runner, work string, ds []hl7.Divergence) {
	t.Helper()
	files := make([]string, len(ds))
	for i, d := range ds {
		b, err := os.ReadFile(filepath.Join("testdata", "hl7", d.Repro))
		if err != nil {
			t.Fatal(err)
		}
		files[i] = filepath.Join(work, fmt.Sprintf("repro-%d.json", i))
		if err := os.WriteFile(files[i], b, 0o644); err != nil { //nolint:gosec // G306: entrada de test
			t.Fatal(err)
		}
	}
	o, err := runner.Validate(ctx, files, work)
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range ds {
		f := filepath.Clean(files[i])
		j, err := hl7.Judge(o.Errors[f], o.Exceptions[f], []hl7.Divergence{d})
		if err != nil {
			t.Fatal(err)
		}
		declared := len(hl7.ForVersion([]hl7.Divergence{d}, runner.Version)) == 1
		switch {
		case declared && !j.Incomplete:
			t.Errorf("divergence %q: its repro %s no longer produces it in %s (exception %q, errors %v): delete the version or the divergence",
				d.Pattern, d.Repro, runner.Version, o.Exceptions[f], o.Errors[f])
		case !declared && j.Incomplete:
			t.Errorf("divergence %q: its repro %s also produces it in %s, which fhirVersions does not list", d.Pattern, d.Repro, runner.Version)
		}
	}
}

// reportValidatedCoverage: los SearchParameter token, string, uri y reference
// con al menos un valor en una instancia válida y con el juicio completo
// («validada sin terminología», plan 001c §3.8). Informativo, sin umbral:
// es la cifra con que se mide el 001d.
func reportValidatedCoverage(t *testing.T, v version, ins []generatedInstance, lines map[string]hl7.Line) {
	defs, err := v.defs()
	if err != nil {
		t.Fatal(err)
	}
	e := newExtractor(t, v)
	reach, validated := map[string]bool{}, map[string]bool{}
	for _, in := range ins {
		r, err := e.Extract(in.resourceType, in.JSON(), nil)
		if err != nil {
			t.Fatalf("%s: %v", in.key(), err)
		}
		l := lines[in.key()]
		ok := l.Class == hl7.ClassValid && !l.Incomplete
		for _, sp := range defs.SearchParameters(in.resourceType) {
			switch sp.Type {
			case "token", "string", "uri", "reference":
			default:
				continue
			}
			if valuesOf(r.Index, sp.Code) > 0 {
				reach[sp.URL] = true
				if ok {
					validated[sp.URL] = true
				}
			}
		}
	}
	t.Logf("%s: parameters with values: %d by reach, %d validated without terminology", v.name, len(reach), len(validated))
}

// maxHL7Workers: cuántas JVM de validator_cli pueden correr a la vez.
const maxHL7Workers = 2

// hl7Workers: SEARCHINDEX_HL7_WORKERS, o 2 por defecto, como máximo 2: el
// usuario fijó el máximo de JVM simultáneas en 2 (19-10-2026; plan 001c-2 §2).
func hl7Workers(t *testing.T) int {
	t.Helper()
	if v := os.Getenv("SEARCHINDEX_HL7_WORKERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxHL7Workers {
			t.Fatalf("SEARCHINDEX_HL7_WORKERS=%q: want an integer from 1 to %d", v, maxHL7Workers)
		}
		return n
	}
	return maxHL7Workers
}

// treeDigest resume los nombres, tamaños y contenidos de un directorio.
func treeDigest(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s %d %x\n", p, len(b), sha256.Sum256(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// checkOrderIndependence: dos copias de cada repro, validadas en el mismo
// pool, dan el mismo veredicto (plan 001c-2 §3.2): el de un recurso no depende
// de los otros.
func checkOrderIndependence(ctx context.Context, t *testing.T, runner hl7.Runner, work string, ds []hl7.Divergence) {
	t.Helper()
	var files []string
	for i, d := range ds {
		b, err := os.ReadFile(filepath.Join("testdata", "hl7", d.Repro))
		if err != nil {
			t.Fatal(err)
		}
		for n := range 2 {
			f := filepath.Join(work, fmt.Sprintf("order-%d-%d.json", i, n))
			if err := os.WriteFile(f, b, 0o644); err != nil { //nolint:gosec // G306: entrada de test
				t.Fatal(err)
			}
			files = append(files, f)
		}
	}
	o, err := runner.Validate(ctx, files, work)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(files); i += 2 {
		a, b := filepath.Clean(files[i]), filepath.Clean(files[i+1])
		ja, _ := hl7.Judge(o.Errors[a], o.Exceptions[a], ds)
		jb, _ := hl7.Judge(o.Errors[b], o.Exceptions[b], ds)
		if ja != jb || len(o.Errors[a]) != len(o.Errors[b]) || o.Failed[a] != "" || o.Failed[b] != "" {
			t.Errorf("two copies of %s got different verdicts: %+v (%d errors) and %+v (%d errors)",
				ds[i/2].Repro, ja, len(o.Errors[a]), jb, len(o.Errors[b]))
		}
	}
}
