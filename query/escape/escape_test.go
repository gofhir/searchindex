package escape

import (
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"plain", "abc", false},
		{"empty", "", false},
		{"escaped comma", `a\,b`, false},
		{"escaped pipe", `a\|b`, false},
		{"escaped dollar", `a\$b`, false},
		{"escaped backslash", `a\\b`, false},
		{"backslash then comma is two sequences", `a\\,b`, false},
		{"url with escaped comma", `urn:oid:1.2.3\,4`, false},
		// The spec: "The parameter value xx\xx is illegal".
		{"illegal escape", `xx\xx`, true},
		{"lone trailing backslash", `abc\`, true},
		{"escaped backslash then lone", `a\\\`, true},
		{"illegal escape after valid one", `a\,b\x`, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
		})
	}
}

func TestUnescape(t *testing.T) {
	tests := []struct{ in, want string }{
		{"abc", "abc"},
		{"", ""},
		{`a\,b`, "a,b"},
		{`a\|b`, "a|b"},
		{`a\$b`, "a$b"},
		{`a\\b`, `a\b`},
		{`a\\,b`, `a\,b`},
		{`urn:oid:1.2.3\,4`, "urn:oid:1.2.3,4"},
		// Illegal sequences keep both characters rather than losing data.
		{`xx\xx`, `xx\xx`},
		{`abc\`, `abc\`},
	}

	for _, tt := range tests {
		if got := Unescape(tt.in); got != tt.want {
			t.Errorf("Unescape(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	// The invariant that matters: a value the server escapes must come back
	// out of the parser unchanged, and must not have grown a separator.
	values := []string{
		"plain",
		"",
		"urn:oid:1.2.3,4",
		"a|b",
		"a$b",
		`a\b`,
		`\`,
		",,,",
		"|||",
		`a\,b`,
		"http://hospital-a.example.org/mrn",
		"MRN-A-1,http://hospital-b.example.org/mrn|MRN-B-1",
	}

	for _, v := range values {
		esc := Escape(v)
		if err := Validate(esc); err != nil {
			t.Errorf("Validate(Escape(%q)) = %v, want nil", v, err)
		}
		if got := Unescape(esc); got != v {
			t.Errorf("Unescape(Escape(%q)) = %q, want %q", v, got, v)
		}
		// Escaping must leave no structural separator behind, so an escaped
		// value is always exactly one OR value and one token part.
		if parts := SplitOR(esc); len(parts) != 1 {
			t.Errorf("SplitOR(Escape(%q)) = %q, want a single value", v, parts)
		}
		if HasPipe(esc) {
			t.Errorf("HasPipe(Escape(%q)) = true, want false", v)
		}
	}
}

func TestJoinToken(t *testing.T) {
	tests := []struct {
		parts []string
		want  string
	}{
		{[]string{"http://loinc.org", "1234-5"}, "http://loinc.org|1234-5"},
		{[]string{"urn:oid:1.2.3,4", "V1"}, `urn:oid:1.2.3\,4|V1`},
		// A pipe inside a part is exact here, unlike EscapeKeepingPipes.
		{[]string{"sys", "a|b"}, `sys|a\|b`},
		{[]string{"5.4", "http://unitsofmeasure.org", "mg"}, "5.4|http://unitsofmeasure.org|mg"},
		{[]string{"code"}, "code"},
	}

	for _, tt := range tests {
		got := JoinToken(tt.parts...)
		if got != tt.want {
			t.Errorf("JoinToken(%q) = %q, want %q", tt.parts, got, tt.want)
		}
		if err := Validate(got); err != nil {
			t.Errorf("Validate(%q) = %v", got, err)
		}
		// The leaf split recovers exactly the parts it was built from.
		if gotParts := SplitPipe(got, len(tt.parts)); !equal(gotParts, tt.parts) {
			t.Errorf("SplitPipe(JoinToken(%q), %d) = %q", tt.parts, len(tt.parts), gotParts)
		}
		if parts := SplitOR(got); len(parts) != 1 {
			t.Errorf("SplitOR(%q) split into %d parts", got, len(parts))
		}
	}
}

func TestEscapeKeepingPipes(t *testing.T) {
	tests := []struct{ in, want string }{
		{"http://loinc.org|1234-5", "http://loinc.org|1234-5"},
		{`urn:oid:1.2.3,4|V1`, `urn:oid:1.2.3\,4|V1`},
		{"sys|a,b", `sys|a\,b`},
		{`sys\x|c`, `sys\\x|c`},
		{"|code", "|code"},
		{"plain", "plain"},
	}

	for _, tt := range tests {
		got := EscapeKeepingPipes(tt.in)
		if got != tt.want {
			t.Errorf("EscapeKeepingPipes(%q) = %q, want %q", tt.in, got, tt.want)
		}
		// The escaped value must survive validation and split back into the
		// same parts it was built from.
		if err := Validate(got); err != nil {
			t.Errorf("Validate(%q) = %v", got, err)
		}
		wantParts := strings.Split(tt.in, "|")
		if gotParts := SplitPipe(got, -1); !equal(gotParts, wantParts) {
			t.Errorf("SplitPipe(EscapeKeepingPipes(%q)) = %q, want %q", tt.in, gotParts, wantParts)
		}
		// And it must never grow an OR boundary.
		if parts := SplitOR(got); len(parts) != 1 {
			t.Errorf("SplitOR(%q) split into %d parts", got, len(parts))
		}
	}
}

func TestSplitOR(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"single", "a", []string{"a"}},
		{"empty", "", []string{""}},
		{"two values", "a,b", []string{"a", "b"}},
		{"escaped comma is one value", `a\,b`, []string{`a\,b`}},
		{"escapes are preserved", `a\|b,c`, []string{`a\|b`, "c"}},
		{"escaped backslash before separator", `a\\,b`, []string{`a\\`, "b"}},
		{"trailing separator", "a,", []string{"a", ""}},
		// The reported case: an escaped comma must not become an OR.
		{
			"issue case",
			`http://hospital-a.example.org/mrn|MRN-A-1\,http://hospital-b.example.org/mrn|MRN-B-1`,
			[]string{`http://hospital-a.example.org/mrn|MRN-A-1\,http://hospital-b.example.org/mrn|MRN-B-1`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SplitOR(tt.in)
			if !equal(got, tt.want) {
				t.Fatalf("SplitOR(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitComponents(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"two components", "code$value", []string{"code", "value"}},
		{"escaped dollar preserved", `code\$with$value`, []string{`code\$with`, "value"}},
		{"single", "code", []string{"code"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SplitComponents(tt.in)
			if !equal(got, tt.want) {
				t.Fatalf("SplitComponents(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitPipe(t *testing.T) {
	tests := []struct {
		name string
		in   string
		n    int
		want []string
	}{
		{"system and code", "http://loinc.org|1234-5", 2, []string{"http://loinc.org", "1234-5"}},
		{"no pipe", "1234-5", 2, []string{"1234-5"}},
		{"empty code", "http://loinc.org|", 2, []string{"http://loinc.org", ""}},
		{"empty system", "|1234-5", 2, []string{"", "1234-5"}},
		// A system carrying a literal comma: the whole point of the fix.
		{"escaped comma in system", `urn:oid:1.2.3\,4|V1`, 2, []string{"urn:oid:1.2.3,4", "V1"}},
		{"escaped pipe in system", `urn:oid:1.2.3\|4|V1`, 2, []string{"urn:oid:1.2.3|4", "V1"}},
		// n bounds the split: the last part keeps its separators.
		{"n=2 keeps rest", "a|b|c", 2, []string{"a", "b|c"}},
		{"n=3 of-type", `sys\,x|code|value`, 3, []string{"sys,x", "code", "value"}},
		{"unlimited", "a|b|c", -1, []string{"a", "b", "c"}},
		// An escaped pipe never yields a part boundary.
		{"only escaped pipes", `a\|b\|c`, -1, []string{"a|b|c"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SplitPipe(tt.in, tt.n)
			if !equal(got, tt.want) {
				t.Fatalf("SplitPipe(%q, %d) = %q, want %q", tt.in, tt.n, got, tt.want)
			}
		})
	}
}

func TestSplitPipeRawPreservesEscapes(t *testing.T) {
	got := SplitPipeRaw(`urn:oid:1.2.3\,4|V\,1`, 2)
	want := []string{`urn:oid:1.2.3\,4`, `V\,1`}
	if !equal(got, want) {
		t.Fatalf("SplitPipeRaw = %q, want %q", got, want)
	}
	// Re-joining the raw parts must reproduce the input, which is what makes
	// the token expander's split/rejoin safe.
	if rejoined := strings.Join(got, "|"); rejoined != `urn:oid:1.2.3\,4|V\,1` {
		t.Fatalf("rejoined = %q", rejoined)
	}
}

func TestHasPipeAndCutPipe(t *testing.T) {
	if HasPipe(`a\|b`) {
		t.Error(`HasPipe(a\|b) = true, want false: the pipe is escaped`)
	}
	if !HasPipe("a|b") {
		t.Error("HasPipe(a|b) = false, want true")
	}

	before, after, found := CutPipe(`http://x/vs\|y|1.0.0`)
	if !found || before != `http://x/vs\|y` || after != "1.0.0" {
		t.Errorf("CutPipe = (%q, %q, %v)", before, after, found)
	}
	if _, _, found := CutPipe(`http://x/vs\|y`); found {
		t.Error("CutPipe found a cut on an escaped pipe")
	}
}

// FuzzEscape checks the properties the wiring depends on, for any input:
// a validated value round-trips, splitting never loses characters, and an
// escaped value is never split.
func FuzzEscape(f *testing.F) {
	seeds := []string{
		"", "a", `a\,b`, `a\\,b`, "a,b", "a|b", "a$b", `\`, `\\`, `a\`,
		`urn:oid:1.2.3\,4|V1`, "http://loinc.org|1234-5", `x\$y$z`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		// Escape produces something Validate accepts and Unescape reverses.
		esc := Escape(s)
		if err := Validate(esc); err != nil {
			t.Fatalf("Validate(Escape(%q)) = %v", s, err)
		}
		if got := Unescape(esc); got != s {
			t.Fatalf("Unescape(Escape(%q)) = %q", s, got)
		}
		// An escaped value is one OR value with no pipe boundary, whatever it
		// contains. This is the invariant the security fix rests on.
		if parts := SplitOR(esc); len(parts) != 1 {
			t.Fatalf("SplitOR(Escape(%q)) split into %d parts", s, len(parts))
		}
		if HasPipe(esc) || len(SplitPipeRaw(esc, -1)) != 1 {
			t.Fatalf("Escape(%q) still has a pipe boundary", s)
		}

		// Splitting is lossless: the parts plus the separators rebuild s.
		for _, sep := range []struct {
			name  string
			split func(string) []string
			char  string
		}{
			{"comma", SplitOR, ","},
			{"dollar", SplitComponents, "$"},
			{"pipe", func(v string) []string { return SplitPipeRaw(v, -1) }, "|"},
		} {
			parts := sep.split(s)
			if len(parts) == 0 {
				t.Fatalf("%s split of %q returned no parts", sep.name, s)
			}
			if rejoined := strings.Join(parts, sep.char); rejoined != s {
				t.Fatalf("%s split of %q rejoined to %q", sep.name, s, rejoined)
			}
		}
	})
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
