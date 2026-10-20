package hl7

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gofhir/searchindex/internal/verdict"
)

// TestStale: el archivo de veredictos coincide con la población y el
// ambiente, o se dice qué falta (plan 001c §3.4). Casos escritos a mano.
func TestStale(t *testing.T) {
	want := Header{Jar: "j", Env: "e", FHIRVersion: "4.0.1", Policy: "p", Protocol: "q"}
	lines := map[string]Line{"A/A": {Key: "A/A", Hash: "1"}, "B/B": {Key: "B/B", Hash: "2"}}
	current := map[string]string{"A/A": "1", "B/B": "2"}
	if s := Stale(want, Header{Jar: "j", Env: "e", FHIRVersion: "4.0.1", Policy: "p", Packages: "x", Protocol: "q"}, lines, current); len(s) != 0 {
		t.Fatalf("matching file reported stale: %v", s)
	}
	cases := map[string]struct {
		h       Header
		current map[string]string
		want    string
	}{
		"other jar":     {Header{Jar: "x", Env: "e", FHIRVersion: "4.0.1", Policy: "p", Protocol: "q"}, current, "header"},
		"other env":     {Header{Jar: "j", Env: "x", FHIRVersion: "4.0.1", Policy: "p", Protocol: "q"}, current, "header"},
		"other version": {Header{Jar: "j", Env: "e", FHIRVersion: "5.0.0", Policy: "p", Protocol: "q"}, current, "header"},
		// Codex 2: otras divergencias clasifican distinto.
		"other policy": {Header{Jar: "j", Env: "e", FHIRVersion: "4.0.1", Policy: "x", Protocol: "q"}, current, "header"},
		// Fable R2-1: un archivo de antes de Policy.
		"empty policy": {Header{Jar: "j", Env: "e", FHIRVersion: "4.0.1", Protocol: "q"}, current, "header"},
		// Ronda 2 del code review del 001c-2 (Fable 3): veredictos de otro protocolo.
		"other protocol":  {Header{Jar: "j", Env: "e", FHIRVersion: "4.0.1", Policy: "p", Protocol: "batch"}, current, "header"},
		"empty protocol":  {Header{Jar: "j", Env: "e", FHIRVersion: "4.0.1", Policy: "p"}, current, "header"},
		"changed content": {want, map[string]string{"A/A": "9", "B/B": "2"}, "A/A (changed)"},
		"new instance":    {want, map[string]string{"A/A": "1", "B/B": "2", "C/C": "3"}, "C/C (no verdict)"},
		"pruned instance": {want, map[string]string{"A/A": "1"}, "B/B (no longer generated)"},
	}
	for name, c := range cases {
		s := Stale(want, c.h, lines, c.current)
		if !strings.Contains(strings.Join(s, "; "), c.want) {
			t.Errorf("%s: got %v, want an entry with %q", name, s, c.want)
		}
	}
}

// TestLines: las líneas salen de la salida del validador, con las clases de
// Judge y las identidades marcadas si las explica una divergencia; una
// instancia sin salida ni excepción es un error, no se omite (la «poda» solo
// deja fuera lo que ya no se genera).
func TestLines(t *testing.T) {
	ds, err := CompileDivergences([]Divergence{{MessageID: "M", Pattern: "^d$", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}}})
	if err != nil {
		t.Fatal(err)
	}
	o := Outcome{
		Errors: map[string][]verdict.Issue{
			"/w/a.json": {
				{Location: "X.y", MessageID: "M", Severity: "error", Text: "d"},
				{Location: "X.z[1]", MessageID: "R", Severity: "error", Text: "r"},
				{Location: "X.z[0]", Also: []string{"X.w"}, MessageID: "R", Severity: "error", Text: "r"},
			},
		},
		Exceptions:   map[string]string{"/w/c.json": "fatal: boom"},
		Covered:      map[string]bool{"/w/a.json": true, "/w/b.json": true},
		FilePackages: map[string]string{"/w/a.json": "env", "/w/b.json": "env", "/w/c.json": "env"},
	}
	in := []Keyed{{Key: "X/a", File: "/w/a.json", Hash: "1"}, {Key: "X/b", File: "/w/b.json", Hash: "2"}, {Key: "X/c", File: "/w/c.json", Hash: "3"}}
	got, err := Lines(in, o, ds, "env")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want one line per instance, got %+v", got)
	}
	want := []Line{
		{Key: "X/a", Hash: "1", Judgement: Judgement{Class: ClassInvalid, Incomplete: true}, Errors: []ErrorAt{
			{ID: "R", At: []string{"X.w", "X.z[0]", "X.z[1]"}}, {ID: "divergence:M", At: []string{"X.y"}},
		}},
		{Key: "X/b", Hash: "2", Judgement: Judgement{Class: ClassValid}},
		{Key: "X/c", Hash: "3", Judgement: Judgement{Class: ClassNoVerdict}},
	}
	for i := range want {
		if got[i].Key != want[i].Key || got[i].Hash != want[i].Hash || got[i].Judgement != want[i].Judgement || !reflect.DeepEqual(got[i].Errors, want[i].Errors) {
			t.Errorf("line %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	// Con su Package Summary, para que la rechace la regla de la salida y no la
	// del ambiente (la mutación H11 lo mostró).
	o.FilePackages["/w/d.json"] = "env"
	if _, err := Lines([]Keyed{{Key: "X/d", File: "/w/d.json", Hash: "4"}}, o, ds, "env"); err == nil {
		t.Error("an instance without outcome nor exception was accepted")
	}
	delete(o.FilePackages, "/w/d.json")
	// Codex 3: un archivo juzgado en otro ambiente que el de la sonda.
	if _, err := Lines(in, o, ds, "other"); err == nil {
		t.Error("a file judged in another package environment was accepted")
	}
	o.FilePackages = map[string]string{"/w/a.json": "env", "/w/c.json": "env"}
	if _, err := Lines(in, o, ds, "env"); err == nil {
		t.Error("a file without a package summary was accepted")
	}
}

// TestPolicyHash: cambia si cambia la divergencia que se aplica (Codex 2).
func TestPolicyHash(t *testing.T) {
	a := []Divergence{{MessageID: "M", Pattern: "^a$", FHIRVersions: []string{"4.0.1"}}}
	b := []Divergence{{MessageID: "M", Pattern: "^b$", FHIRVersions: []string{"4.0.1"}}}
	// Fable R2-2: el message-id y las versiones también la identifican.
	c := []Divergence{{MessageID: "N", Pattern: "^a$", FHIRVersions: []string{"4.0.1"}}}
	d := []Divergence{{MessageID: "M", Pattern: "^a$", FHIRVersions: []string{"5.0.0"}}}
	for name, other := range map[string][]Divergence{"pattern": b, "message id": c, "versions": d, "none": nil} {
		if PolicyHash(a) == PolicyHash(other) {
			t.Errorf("another %s gives the same policy hash", name)
		}
	}
	if PolicyHash(a) != PolicyHash(a) {
		t.Error("policy hash is not deterministic")
	}
}

// TestPolicyHashSeesExceptionFlag: dos divergencias que solo difieren en si
// son de excepción clasifican distinto, así que su política también difiere
// (ADR-004 §5).
func TestPolicyHashSeesExceptionFlag(t *testing.T) {
	issue := Divergence{Pattern: "^x$", Reason: "r", Repro: "p", FHIRVersions: []string{"5.0.0"}}
	exception := issue
	exception.Exception = true
	if PolicyHash([]Divergence{issue}) == PolicyHash([]Divergence{exception}) {
		t.Error("the policy does not change when a divergence becomes an exception divergence")
	}
}
