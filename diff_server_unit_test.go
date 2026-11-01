package searchindex_test

// Los tests de la entrada del diferencial contra server (plan 001f §3.4) y de
// su dorado.

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// D1: el volcado se lee sin colapsar ni saltar nada, y el inventario
// detecta lo que falta, sobra, cambia de tipo o falló en server.
func TestDiffDumpIdentity(t *testing.T) {
	for _, bad := range []string{
		`{"name":"a","resourceType":"Patient"}` + "\n" + `{"name":"a","resourceType":"Patient"}`,
		`{"name":"a"}`,
		`{"resourceType":"Patient"}`,
	} {
		if _, err := readDump(strings.NewReader(bad)); err == nil {
			t.Errorf("readDump accepts %s", bad)
		}
	}
	inputs := []example{{name: "a", resourceType: "Patient"}, {name: "b", resourceType: "Patient"}, {name: "c", resourceType: "Observation"}, {name: "e", resourceType: "Patient"}}
	dump := map[string]oldLine{
		"a": {Name: "a", ResourceType: "Patient"},
		"b": {Name: "b", ResourceType: "Patient", Error: "boom"},
		"c": {Name: "c", ResourceType: "Patient"},
		"d": {Name: "d", ResourceType: "Patient"},
	}
	got := inventoryProblems(inputs, dump)
	for _, want := range []string{"b: server failed", "c: resourceType Patient in the dump", "d: in the server dump but not", "e: missing from the server dump"} {
		found := false
		for _, p := range got {
			found = found || strings.HasPrefix(p, want)
		}
		if !found {
			t.Errorf("inventory does not report %q: %v", want, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("inventory reports %d problems, want 4: %v", len(got), got)
	}
	if p := inventoryProblems(inputs[:1], map[string]oldLine{"a": {Name: "a", ResourceType: "Patient"}}); len(p) != 0 {
		t.Errorf("a complete dump has problems: %v", p)
	}
}

// D2: un volcado de otra entrada, de otro serverdump o incompleto no pasa.
func TestDiffManifest(t *testing.T) {
	ok := dumpManifest{InputSHA256: "in", Read: 3, Written: 3, DumperSHA256: "dumper"}
	if p := manifestProblems(ok, "in", 3, "dumper"); len(p) != 0 {
		t.Errorf("a matching manifest has problems: %v", p)
	}
	for name, m := range map[string]dumpManifest{
		"other input":  {InputSHA256: "old", Read: 3, Written: 3, DumperSHA256: "dumper"},
		"short read":   {InputSHA256: "in", Read: 2, Written: 2, DumperSHA256: "dumper"},
		"short write":  {InputSHA256: "in", Read: 3, Written: 2, DumperSHA256: "dumper"},
		"other dumper": {InputSHA256: "in", Read: 3, Written: 3, DumperSHA256: "old"},
	} {
		if p := manifestProblems(m, "in", 3, "dumper"); len(p) == 0 {
			t.Errorf("%s: the manifest passes", name)
		}
	}
}

// D1 y D2 sobre archivos: lo que lee TestDiffAgainstServerExtractor. Un
// volcado al que le falta un recurso, o cuyo manifiesto es de otra entrada o
// falta, no pasa.
func TestDiffSourceProblems(t *testing.T) {
	dir := t.TempDir()
	inputs := []example{{name: "a", resourceType: "Patient"}, {name: "b", resourceType: "Patient"}}
	write := func(name, dump, manifest string) string {
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(dump), 0o644); err != nil {
			t.Fatal(err)
		}
		if manifest != "" {
			if err := os.WriteFile(f+".manifest.json", []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return f
	}
	both := `{"name":"a","resourceType":"Patient"}` + "\n" + `{"name":"b","resourceType":"Patient"}` + "\n"
	ok := `{"inputSHA256":"in","read":2,"written":2,"dumperSHA256":"d"}`
	if _, p := sourceProblems(write("ok", both, ok), "in", inputs, "d"); len(p) != 0 {
		t.Errorf("a complete dump has problems: %v", p)
	}
	for name, f := range map[string]string{
		"missing resource": write("missing", `{"name":"a","resourceType":"Patient"}`+"\n", ok),
		"other input":      write("other", both, `{"inputSHA256":"old","read":2,"written":2,"dumperSHA256":"d"}`),
		"no manifest":      write("nomanifest", both, ""),
		"duplicate":        write("dup", both+`{"name":"a","resourceType":"Patient"}`+"\n", ok),
	} {
		if _, p := sourceProblems(f, "in", inputs, "d"); len(p) == 0 {
			t.Errorf("%s: no problems", name)
		}
	}
}

// El dorado (plan 004 §8.2): una cuenta distinta, o la misma cuenta con otro
// hash (diferencias que se compensan), no pasa; y el mensaje nombra el grupo.
func TestDiffGolden(t *testing.T) {
	f := filepath.Join(t.TempDir(), "server-diff.json")
	got := diffGolden{"R4": {"generated": {"token only-server": {Count: 2, SHA256: "aa"}, "token pairs": {Count: 9}}}}
	if err := diffGoldenProblem(f, got, true); err != nil {
		t.Fatal(err)
	}
	if err := diffGoldenProblem(f, got, false); err != nil {
		t.Errorf("the same groups: %v", err)
	}
	for name, other := range map[string]diffGolden{
		"other count":   {"R4": {"generated": {"token only-server": {Count: 3, SHA256: "aa"}, "token pairs": {Count: 9}}}},
		"other hash":    {"R4": {"generated": {"token only-server": {Count: 2, SHA256: "bb"}, "token pairs": {Count: 9}}}},
		"a new group":   {"R4": {"generated": {"token only-server": {Count: 2, SHA256: "aa"}, "token pairs": {Count: 9}, "uri only-searchindex": {Count: 1, SHA256: "cc"}}}},
		"a group gone":  {"R4": {"generated": {"token pairs": {Count: 9}}}},
		"other version": {"R4B": {"generated": {"token only-server": {Count: 2, SHA256: "aa"}, "token pairs": {Count: 9}}}},
	} {
		err := diffGoldenProblem(f, other, false)
		if err == nil {
			t.Errorf("%s: passes", name)
		} else if !strings.Contains(err.Error(), "token") && !strings.Contains(err.Error(), "uri") && !strings.Contains(err.Error(), "R4B") {
			t.Errorf("%s: the message names no group: %v", name, err)
		}
	}
	if err := diffGoldenProblem(filepath.Join(t.TempDir(), "missing.json"), got, false); err == nil {
		t.Error("a missing golden passes")
	}
}

// La comparación: multiconjuntos de claves por par recurso-parámetro, con
// las repeticiones, en las dos direcciones y con el error de server aparte.
func TestDiffCompareValues(t *testing.T) {
	sp := func(typ string) searchindex.SearchParameter { return searchindex.SearchParameter{Code: "p", Type: typ} }
	tok := func(system, code string) searchindex.Token { return searchindex.Token{System: system, Code: code} }
	for _, tc := range []struct {
		name string
		sp   searchindex.SearchParameter
		o    oldLine
		ix   searchindex.Index
		want map[string]int
	}{
		{"equal", sp("token"), oldLine{Tokens: []oldToken{{Param: "p", System: "s", Value: "a"}}},
			searchindex.Index{Tokens: map[string][]searchindex.Token{"p": {tok("s", "a")}}}, map[string]int{"token pairs": 1}},
		{"only server", sp("token"), oldLine{Tokens: []oldToken{{Param: "p", System: "s", Value: "a"}, {Param: "q", Value: "z"}}},
			searchindex.Index{}, map[string]int{"token pairs": 1, "token only-server": 1}},
		{"only searchindex", sp("token"), oldLine{},
			searchindex.Index{Tokens: map[string][]searchindex.Token{"p": {tok("s", "a")}}}, map[string]int{"token pairs": 1, "token only-searchindex": 1}},
		{"a repeated value", sp("token"), oldLine{Tokens: []oldToken{{Param: "p", Value: "a"}}},
			searchindex.Index{Tokens: map[string][]searchindex.Token{"p": {tok("", "a"), tok("", "a")}}}, map[string]int{"token pairs": 1, "token only-searchindex": 1}},
		{"both ways", sp("string"), oldLine{Strings: []oldString{{Param: "p", Original: "x"}}},
			searchindex.Index{Strings: map[string][]searchindex.String{"p": {{Exact: "y"}}}}, map[string]int{"string pairs": 1, "string only-server": 1, "string only-searchindex": 1}},
		{"decimals without scale", sp("number"), oldLine{Numbers: []oldNumber{{Param: "p", Value: "1.50"}}},
			searchindex.Index{Numbers: map[string][]searchindex.Number{"p": {{Value: decimal.RequireFromString("1.5")}}}}, map[string]int{"number pairs": 1}},
		{"server fails", sp("token"), oldLine{Raw: map[string]struct {
			Error string `json:"error"`
		}{"p": {Error: "boom"}}},
			searchindex.Index{Tokens: map[string][]searchindex.Token{"p": {tok("", "a")}}}, map[string]int{"token pairs": 1, "token server-error": 1}},
		{"a composite is not compared", sp("composite"), oldLine{}, searchindex.Index{}, map[string]int{"composite not-compared": 1}},
	} {
		d := newDiffTally()
		d.compareValues("r", tc.sp, tc.o, tc.ix)
		got := map[string]int{}
		for g, n := range d.groups() {
			got[g] = n.Count
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// El hash no depende del orden de las diferencias, y cambia con ellas.
func TestDiffTallyHashIsOrdered(t *testing.T) {
	hash := func(lines ...string) string {
		d := newDiffTally()
		for _, l := range lines {
			d.add("token", dirOnlyServer, l)
		}
		return d.groups()["token only-server"].SHA256
	}
	if hash("a", "b") != hash("b", "a") {
		t.Error("the hash depends on the order of discovery")
	}
	if hash("a", "b") == hash("a", "c") {
		t.Error("the hash ignores the differences")
	}
}
