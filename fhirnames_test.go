package searchindex_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFHIRNamesOnlyInADR001 verifica la regla 5 de CLAUDE.md: ningún archivo
// de producción del paquete raíz, de ucum/ ni de datebounds/, fuera de
// adr001.go, tiene literales con nombres FHIR (recursos, elementos,
// parámetros, tipos). Se admiten solo los literales de formato de esta lista,
// escrita a mano (plan 005, §3.5). Como TestFHIRNamesOnlyInCatalog.
func TestFHIRNamesOnlyInADR001(t *testing.T) {
	allowed := formatLiterals()
	var scanned int
	for _, dir := range []string{".", "ucum", "datebounds"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if f == "adr001.go" || f == "queryrules.go" || strings.HasSuffix(f, "_test.go") {
				continue
			}
			scanned++
			for _, l := range disallowedLiterals(stringLiterals(t, f), allowed) {
				t.Errorf("%s: literal %s outside adr001.go (rule 5): move it there with its ADR or add it to the format list", l.pos, l.lit)
			}
		}
	}
	if scanned < 10 {
		t.Fatalf("scanned only %d production files; the guard is not looking where it should", scanned)
	}
}

// disallowedLiterals son los literales que no están en la lista permitida.
func disallowedLiterals(lits []positioned, allowed map[string]bool) []positioned {
	var out []positioned
	for _, l := range lits {
		if !allowed[l.lit] {
			out = append(out, l)
		}
	}
	return out
}

type positioned struct{ pos, lit string }

// stringLiterals devuelve los literales de cadena de un archivo, sin los de
// import ni los tags de los campos de struct.
func stringLiterals(t testing.TB, file string) []positioned {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return stringLiteralsOf(t, file, src)
}

// stringLiteralsOf recorre el AST: salta solo los *ast.ImportSpec y los
// ast.Field.Tag; todo otro literal STRING (const, var, cadenas crudas, incluso
// una que empiece con `json:`) se devuelve.
func stringLiteralsOf(t testing.TB, name string, src []byte) []positioned {
	t.Helper()
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	skip := map[*ast.BasicLit]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			skip[n.Path] = true
		case *ast.Field:
			if n.Tag != nil {
				skip[n.Tag] = true
			}
		}
		return true
	})
	var out []positioned
	ast.Inspect(f, func(n ast.Node) bool {
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING && !skip[l] {
			out = append(out, positioned{fs.Position(l.Pos()).String(), l.Value})
		}
		return true
	})
	return out
}

// TestStringLiteralsGuard prueba la extracción con un fuente sintético: un
// literal que empieza con `json:` fuera de un tag de struct se revisa.
func TestStringLiteralsGuard(t *testing.T) {
	src := "package p\n\nimport (\n\t\"os\"\n\tx \"strings\"\n)\n\nimport \"fmt\"\n\n" +
		"type T struct {\n\tA string `json:\"a\"`\n\tB int    `json:\"b\" xml:\"b\"`\n\tD struct {\n\t\tC int `json:\"c\"`\n\t}\n}\n\n" +
		"const k = `json:Patient.birthDate`\nvar v = \"json:Patient.name\"\nvar w = []string{\"plain\", `raw`}\n" +
		"func f() string { return \"Observation\" }\n"
	var got []string
	for _, l := range stringLiteralsOf(t, "synthetic.go", []byte(src)) {
		got = append(got, l.lit)
	}
	want := []string{"`json:Patient.birthDate`", `"json:Patient.name"`, `"plain"`, "`raw`", `"Observation"`}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("literals = %q, want %q", got, want)
	}
	// El guardián marca todos, también el que imita un tag.
	var bad []string
	for _, l := range disallowedLiterals(stringLiteralsOf(t, "synthetic.go", []byte(src)), map[string]bool{`"plain"`: true}) {
		bad = append(bad, l.lit)
	}
	if !strings.Contains(strings.Join(bad, "|"), "`json:Patient.birthDate`") || len(bad) != 4 {
		t.Errorf("disallowed = %q", bad)
	}
}

// formatLiterals son los literales permitidos fuera de adr001.go: separadores
// y sintaxis (referencias, FHIRPath), mensajes de error y las enumeraciones
// propias de la librería (los nombres de `Precision` y de `ReferenceKind`),
// ninguno con un nombre de recurso, elemento o parámetro de FHIR.
func formatLiterals() map[string]bool {
	m := map[string]bool{
		`" (ADR-001)"`:           true,
		`" produced no entries"`: true,
		`":"`:                    true,
		`"://"`:                  true,
		`"?#"`:                   true,
		`"/?#"`:                  true,
		`"@"`:                    true,
		`"["`:                    true,
		`"]"`:                    true,
		`"[]"`:                   true,
		`"urn:"`:                 true,
		`"%q: the url of url|version is not an absolute URL or a URN"`:          true,
		`"%q is not a well-formed absolute URL (scheme and host are required)"`: true,
		`"searchindex: cannot resolve %s"`:                                      true,
		`"searchindex: invalid granularity name %q"`:                            true,
		`".select("`:         true,
		`""`:                 true,
		`"�"`:                true,
		`")"`:                true,
		`"/"`:                true,
		`"#"`:                true,
		`"%"`:                true,
		`"a value of type "`: true,
		`"absolute"`:         true,
		`"canonical"`:        true,
		`"composite component %d: definition not found: %s"`:        true,
		`"composite component %d: expression does not compile: %v"`: true,
		`"composite component %d: type %s not supported: %s"`:       true,
		`"composite without components"`:                            true,
		`"contained"`:                                               true,
		`"datebounds: time.ZoneBounds returned a zone that ends before the instant (golang/go#81583)"`: true,
		`"day"`: true,
		// DateValue (plan 008): los errores de Range y los campos de su validación.
		`"searchindex: invalid date value"`:                     true,
		`"searchindex: local time does not exist in the zone"`:  true,
		`"searchindex: day does not exist in the zone"`:         true,
		`"searchindex: zone data gives no bounds for this day"`: true,
		`"%w: %s %d"`: true,
		`"%w: %s %d is finer than the precision"`: true,
		`"offset"`:                             true,
		`"precision"`:                          true,
		`"offset without a zone"`:              true,
		`"evaluation error: "`:                 true,
		`"expression does not compile: "`:      true,
		`"hour"`:                               true,
		`"http"`:                               true,
		`"https"`:                              true,
		`"invalid"`:                            true,
		`"logical"`:                            true,
		`"millisecond"`:                        true,
		`"minute"`:                             true,
		`"month"`:                              true,
		`"none"`:                               true,
		`"parameter type not implemented yet"`: true,
		`"relative"`:                           true,
		`"resource"`:                           true,
		`"searchindex: %w"`:                    true,
		`"searchindex: Config.Definitions is required"`:                    true,
		`"searchindex: Config.Model is required"`:                          true,
		`"searchindex: Config.Model must implement fhirpath.ElementOrder"`: true,
		`"searchindex: expected %s, resource is %s"`:                       true,
		`"searchindex: invalid JSON"`:                                      true,
		`"searchindex: model is FHIR %s but definitions are FHIR %s"`:      true,
		`"searchindex: reference without a type: %s"`:                      true,
		`"searchindex: resource is not an object with resourceType"`:       true,
		`"searchindexFocus"`:                                               true,
		`"SearchParameter without expression"`:                             true,
		// Conflictos de SearchParameter (plan 006, ADR-009): los nombres de las
		// reglas son etiquetas de la librería y el motivo, su mensaje; la clave de
		// una entrada de Unsupported formatea sus URL.
		`"selected"`:         true,
		`"not-experimental"`: true,
		`"closest-base"`:     true,
		`"core-first"`:       true,
		`"unresolved"`:       true,
		`"conflicting SearchParameter definitions"`: true,
		`"%q"`:     true,
		`"second"`: true,
		`"the model did not resolve the value type ("`: true,
		`"unknown"`: true,
		// ReferenceKind y WarningKind son enumeraciones de la librería; el resto
		// son los formatos de los motivos de las advertencias (warning.go).
		`"display"`:                         true,
		`"no-value"`:                        true,
		`"incomplete"`:                      true,
		`"note"`:                            true,
		`"not a valid literal reference: "`: true,
		`"composite component "`:            true,
		`": evaluation error: "`:            true,
		`": value type "`:                   true,
		`"%s%d: evaluation error: %v"`:      true,
		`"%s%d: value type %s not supported for %s"`: true,
		`"%s%d: a value of type %s%s"`:               true,
		`"urn"`:                                      true,
		`"value type not supported for "`:            true,
		`"year"`:                                     true,
	}
	// Nombres de FHIR fuera de adr001.go, aceptados con su fuente (decisión
	// del usuario, 01-11-2026, plan 005 §9): no son tipos por tipo de
	// parámetro (ADR-001), sino gramática.
	for _, l := range grammarLiterals {
		m[l] = true
	}
	// Mensajes y formatos del parser de valores de consulta (queryvalue.go,
	// plan 010): no nombran recursos, elementos ni parámetros.
	for _, l := range queryLiterals {
		m[l] = true
	}
	return m
}

// grammarLiterals son los literales de FHIR que viven junto al código que los
// usa, cada uno con su fuente. Uno nuevo hace fallar el test hasta decidirlo.
var grammarLiterals = []string{
	`"resourceType"`, // json.html: la clave que discrimina todo recurso (extractor.go)
	`"_history"`,     // references.html, regex de la referencia literal; ADR-002 (reference.go)
	`"urn:uuid:"`,    // references.html, referencias no versionadas por URN; ADR-002 (reference.go)
	`"urn:oid:"`,     // ídem
}

// queryLiterals son los mensajes de error y formatos de queryvalue.go.
var queryLiterals = []string{
	`"%q does not start with a prefix or a value"`, `"%q has more than one system separator"`,
	`"%q is not a date"`, `"%q is not a number in range"`, `"%q is not a number"`,
	`"%q is not an id, Type/id or an absolute URL"`, `"%q is not number, number|system|code or number||code"`,
	`"%q is not system|code|value with all three parts"`, `"%q is not url|version"`,
	`"%q restricts neither the system nor the code"`, `"%q: a quantity with a system needs a code"`,
	`"%q: fractional seconds are not part of the date grammar in this FHIR version"`,
	`"%w: %q: %v"`, `"%w: %q"`, `"%w: %s"`, `"000"`, `"empty token value"`, `"empty uri value"`,
	`"searchindex: invalid search value"`, `"searchindex: no search rules for this FHIR version"`,
	// Plan 012, D3: el error del resolvedor de resolve() y el motivo de la
	// advertencia por una referencia a un contenido de otro recurso, y el «?» que
	// separa la consulta en una referencia (reference.go); no nombran recursos,
	// elementos ni parámetros.
	`"searchindex: the type of a contained resource of another resource is not known from the reference"`,
	`"reference to a contained resource of another resource: its type is not known from the text, so a type filter cannot decide it"`,
	`"?"`,
}
