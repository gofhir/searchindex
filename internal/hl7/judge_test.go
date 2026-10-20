package hl7

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofhir/searchindex/internal/verdict"
)

// TestJudgeFixture: la clase de cada caso del fixture está escrita a mano
// desde la ADR-004, no se obtuvo corriendo Judge.
func TestJudgeFixture(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "judge-fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Divergences []Divergence `json:"divergences"`
		Cases       []struct {
			Name      string          `json:"name"`
			Errors    []verdict.Issue `json:"errors"`
			Exception string          `json:"exception"`
			Want      Judgement       `json:"want"`
			WantErr   bool            `json:"wantErr"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	ds, err := CompileDivergences(fx.Divergences)
	if err != nil {
		t.Fatal(err)
	}
	if len(fx.Cases) == 0 {
		t.Fatal("empty fixture")
	}
	for _, c := range fx.Cases {
		got, err := Judge(c.Errors, c.Exception, ds)
		switch {
		case c.WantErr && err == nil:
			t.Errorf("%s: want an error, got %+v", c.Name, got)
		case !c.WantErr && err != nil:
			t.Errorf("%s: %v", c.Name, err)
		case !c.WantErr && (got.Class != c.Want.Class || got.Incomplete != c.Want.Incomplete):
			t.Errorf("%s: got %+v, want %+v", c.Name, got, c.Want)
		}
	}
}

// TestLoadDivergencesRejects: una divergencia sin motivo, sin reproducción,
// con un patrón sin anclar o de excepción con message-id no se carga (ADR-004
// §3).
func TestLoadDivergencesRejects(t *testing.T) {
	ok := Divergence{Pattern: "^x$", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}}
	if _, err := CompileDivergences([]Divergence{ok}); err != nil {
		t.Fatalf("a well-formed divergence was rejected: %v", err)
	}
	bad := map[string]Divergence{
		"no reason":         {Pattern: "^x$", Repro: "p", FHIRVersions: []string{"4.0.1"}},
		"no repro":          {Pattern: "^x$", Reason: "r", FHIRVersions: []string{"4.0.1"}},
		"unanchored start":  {Pattern: "x$", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}},
		"unanchored end":    {Pattern: "^x", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}},
		"invalid regexp":    {Pattern: "^($", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}},
		"no message or pat": {Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}},
		"no versions":       {Pattern: "^x$", Reason: "r", Repro: "p"},
		// Una divergencia de excepción explica el texto de la excepción, que
		// no tiene message-id (ADR-004 §3).
		"exception with id": {MessageID: "M", Exception: true, Pattern: "^x$", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1"}},
	}
	for name, d := range bad {
		if _, err := CompileDivergences([]Divergence{d}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestIdentity(t *testing.T) {
	tests := []struct {
		in   verdict.Issue
		want string
	}{
		{verdict.Issue{MessageID: "Resource_RES_ID_Malformed_Chars", Text: "Invalid 'x'"}, "Resource_RES_ID_Malformed_Chars"},
		{verdict.Issue{Text: "Wrong Display Name 'a b' for x#1"}, "text:Wrong Display Name _ for x#_"},
		{verdict.Issue{Text: `max allowed = 0, but found 12 ("q")`}, "text:max allowed = _, but found _ (_)"},
	}
	for _, tt := range tests {
		if got := Identity(tt.in); got != tt.want {
			t.Errorf("Identity(%+v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestForVersion: una divergencia se aplica solo en las versiones FHIR en que
// su repro la reproduce (rng-2 con el NPE no ocurre en R5 con 7.0.2).
func TestForVersion(t *testing.T) {
	ds, err := CompileDivergences([]Divergence{
		{Pattern: "^a$", Reason: "r", Repro: "p", FHIRVersions: []string{"4.0.1", "4.3.0"}},
		{Pattern: "^b$", Reason: "r", Repro: "p", FHIRVersions: []string{"5.0.0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ForVersion(ds, "4.3.0"); len(got) != 1 || got[0].Pattern != "^a$" {
		t.Errorf("4.3.0: %+v", got)
	}
	if got := ForVersion(ds, "3.0.2"); len(got) != 0 {
		t.Errorf("3.0.2: %+v", got)
	}
}
