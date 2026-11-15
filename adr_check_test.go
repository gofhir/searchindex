package searchindex_test

// Comprobación de los ADR (plan 007): la gramática Markdown, las citas, el
// inventario de tests que Go corre y los targets del Makefile. Vive en un
// _test.go porque solo la usa make check; usa la biblioteca estándar.

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// adrReport es lo que devuelve checkADRs: los problemas (cada uno con el
// archivo del ADR por delante) y las citas extraídas de la «Verificación» de
// cada ADR, en orden de aparición: «TestX», «FuzzX», «TestX*» o «make t».
type adrReport struct {
	Problems  []string
	Citations map[string][]string
}

var (
	// Los ADR se escriben en español (carta §3): estos literales buscan sus
	// encabezados y estados, no son textos del código.
	adrStatus      = regexp.MustCompile(`(?m)^\*\*Estado:\*\*\s*(Propuesto|Aceptado|Reemplazado|Rechazado)\b`)
	adrSectionName = "Verificación"
	adrTestCite    = regexp.MustCompile(`^(Test|Fuzz)[A-Za-z0-9_]*\*?$`)
	adrMakeCite    = regexp.MustCompile(`^make ([A-Za-z0-9_.-]+)$`)
	makeRuleLine   = regexp.MustCompile(`^((?:[A-Za-z0-9_.-]+[ \t]+)*[A-Za-z0-9_.-]+)[ \t]*(::?)(.*)$`)
	makeCondition  = regexp.MustCompile(`^(ifeq|ifneq|ifdef|ifndef)\b`)
	makeDefine     = regexp.MustCompile(`^(?:(?:override|export)[ \t]+)*define\b`)
	adrPrefixes    = []string{"Test", "Fuzz", "Benchmark", "Example"}
)

// checkADRs lee docs/adr/*.md, el Makefile y los _test.go bajo root.
func checkADRs(root string) (adrReport, error) {
	rep := adrReport{Citations: map[string][]string{}}
	adrs, err := filepath.Glob(filepath.Join(root, "docs", "adr", "*.md"))
	if err != nil || len(adrs) == 0 {
		return rep, fmt.Errorf("no ADR in %s (%v)", filepath.Join(root, "docs", "adr"), err)
	}
	tests, fuzzes, inventory, err := testInventory(root)
	if err != nil {
		return rep, err
	}
	rep.Problems = append(rep.Problems, inventory...)
	targets, err := makeTargets(root)
	if err != nil {
		return rep, err
	}
	for _, f := range adrs {
		b, err := os.ReadFile(f)
		if err != nil {
			return rep, err
		}
		name := filepath.Base(f)
		bad := func(format string, a ...any) {
			rep.Problems = append(rep.Problems, name+": "+fmt.Sprintf(format, a...))
		}
		text := strings.ReplaceAll(string(b), "\r\n", "\n")
		if adrStatus.FindStringSubmatch(text) == nil {
			bad("missing **Estado:** (Propuesto, Aceptado, Reemplazado or Rechazado)")
		}
		lines, setext := scanMarkdown(text)
		if len(setext) > 0 {
			for _, i := range setext {
				bad("line %d: setext heading is not supported, use an ATX heading (#)", i+1)
			}
			continue
		}
		body, err := verificationSection(lines)
		if err != nil {
			bad("%v", err)
			continue
		}
		seen := map[string]bool{}
		var cites []string
		for _, l := range body {
			if l.fence {
				continue
			}
			for _, span := range codeSpans(l.text) {
				cite, problem := classifySpan(span)
				if problem != "" {
					bad("%s", problem)
				}
				if cite == "" {
					continue
				}
				cites = append(cites, cite)
				if seen[cite] {
					continue
				}
				seen[cite] = true
				if p := verifyCitation(cite, tests, fuzzes, targets); p != "" {
					bad("%s", p)
				}
			}
		}
		if len(cites) == 0 {
			bad("the «%s» section names no test or make target", adrSectionName)
		}
		rep.Citations[name] = cites
	}
	return rep, nil
}

// classifySpan devuelve la cita de un fragmento de código en línea, o el
// problema si empieza como un test pero no es una de las formas permitidas.
func classifySpan(span string) (cite, problem string) {
	if adrMakeCite.MatchString(span) {
		return span, ""
	}
	for _, p := range adrPrefixes {
		if !strings.HasPrefix(span, p) {
			continue
		}
		// Benchmark y Example se rechazan por política (plan 007 §2.2, A6):
		// este repo verifica con tests y fuzz.
		if (p == "Test" || p == "Fuzz") && adrTestCite.MatchString(span) {
			return span, ""
		}
		return "", fmt.Sprintf("`%s` is not a citation: use `TestX`, `FuzzX` or `TestX*`", span)
	}
	return "", ""
}

func verifyCitation(cite string, tests, fuzzes, targets map[string]bool) string {
	if t, ok := strings.CutPrefix(cite, "make "); ok {
		// make toma «-x» como opción, no como objetivo (R3-4).
		if strings.HasPrefix(t, "-") {
			return fmt.Sprintf("`make %s` starts with a dash: make reads it as an option, not a target", t)
		}
		if !targets[t] {
			return fmt.Sprintf("`make %s` is not a literal unconditional rule of the Makefile (unsupported: include, pattern rules, variables, conditionals, define and recipes are not interpreted)", t)
		}
		return ""
	}
	set := tests
	if strings.HasPrefix(cite, "Fuzz") {
		set = fuzzes
	}
	if prefix, family := strings.CutSuffix(cite, "*"); family {
		for name := range set {
			if strings.HasPrefix(name, prefix) {
				return ""
			}
		}
		return fmt.Sprintf("`%s` matches no function that go test runs", cite)
	}
	if !set[cite] {
		return fmt.Sprintf("`%s` is not a function that go test runs", cite)
	}
	return ""
}

// mdLine es una línea del ADR ya clasificada: dentro de un bloque de código (o
// la cerca misma) o, si es un encabezado ATX, su nivel y su texto.
type mdLine struct {
	text  string
	fence bool
	level int
	title string
}

// scanMarkdown aplica la gramática chica del plan 007 §2.1 a un texto con los
// finales de línea ya normalizados. Devuelve las líneas clasificadas y los
// índices de las líneas que subrayan un encabezado setext.
func scanMarkdown(text string) (lines []mdLine, setext []int) {
	var openCh byte
	var openN int
	prevText := false
	for i, raw := range strings.Split(text, "\n") {
		l := mdLine{text: raw}
		indent := 0
		for indent < len(raw) && raw[indent] == ' ' {
			indent++
		}
		if indent < len(raw) && raw[indent] == '\t' {
			indent = 4
		}
		rest := strings.TrimLeft(raw, " ")
		switch {
		case openN > 0:
			l.fence = true
			if indent <= 3 && closesFence(rest, openCh, openN) {
				openN = 0
			}
			prevText = false
		case indent >= 4:
			// Una línea con sangría de 4 no abre ni cierra nada.
		default:
			if ch, n, ok := opensFence(rest); ok {
				openCh, openN = ch, n
				l.fence = true
				prevText = false
			} else if level, title, ok := atxHeading(rest); ok {
				l.level, l.title = level, title
				prevText = false
			} else if prevText && isSetextUnderline(rest) {
				setext = append(setext, i)
				prevText = false
			} else {
				prevText = strings.TrimSpace(raw) != ""
			}
		}
		lines = append(lines, l)
	}
	return lines, setext
}

func opensFence(s string) (ch byte, n int, ok bool) {
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return 0, 0, false
	}
	ch = s[0]
	for n < len(s) && s[n] == ch {
		n++
	}
	if n < 3 || (ch == '`' && strings.Contains(s[n:], "`")) {
		return 0, 0, false
	}
	return ch, n, true
}

func closesFence(s string, ch byte, n int) bool {
	k := 0
	for k < len(s) && s[k] == ch {
		k++
	}
	return k >= n && strings.TrimSpace(s[k:]) == ""
}

// atxHeading reconoce «## texto» con la secuencia de cierre opcional.
func atxHeading(s string) (level int, title string, ok bool) {
	for level < len(s) && s[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || (level < len(s) && s[level] != ' ' && s[level] != '\t') {
		return 0, "", false
	}
	title = strings.TrimSpace(s[level:])
	if trimmed := strings.TrimRight(title, "#"); trimmed == "" {
		title = ""
	} else if trimmed != title && (strings.HasSuffix(trimmed, " ") || strings.HasSuffix(trimmed, "\t")) {
		title = strings.TrimSpace(trimmed)
	}
	return level, title, true
}

func isSetextUnderline(s string) bool {
	s = strings.TrimRight(s, " \t")
	if s == "" || (s[0] != '=' && s[0] != '-') {
		return false
	}
	return strings.Trim(s, string(s[0])) == ""
}

// verificationSection devuelve las líneas de la sección: el encabezado de
// nivel 2 «Verificación» fuera de un bloque, hasta el siguiente de nivel 1 o 2.
func verificationSection(lines []mdLine) ([]mdLine, error) {
	start := -1
	for i, l := range lines {
		if l.fence || l.level != 2 || l.title != adrSectionName {
			continue
		}
		if start >= 0 {
			return nil, fmt.Errorf("repeated «## %s» section", adrSectionName)
		}
		start = i
	}
	if start < 0 {
		return nil, fmt.Errorf("missing «## %s» section", adrSectionName)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if !lines[i].fence && lines[i].level >= 1 && lines[i].level <= 2 {
			end = i
			break
		}
	}
	return lines[start+1 : end], nil
}

// codeSpans devuelve el contenido de los fragmentos de código en línea de una
// línea: una racha de N acentos graves abre y la siguiente racha de exactamente
// N cierra. Un fragmento que cruza líneas no se reconoce.
func codeSpans(line string) []string {
	var out []string
	for i := 0; i < len(line); {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '`':
			i += 2
		case line[i] == '`':
			n := 0
			for i+n < len(line) && line[i+n] == '`' {
				n++
			}
			j, closed := i+n, -1
			for j < len(line) {
				if line[j] != '`' {
					j++
					continue
				}
				m := 0
				for j+m < len(line) && line[j+m] == '`' {
					m++
				}
				if m == n {
					closed = j
					break
				}
				j += m
			}
			if closed < 0 {
				i += n
				continue
			}
			content := line[i+n : closed]
			if len(content) > 1 && content[0] == ' ' && content[len(content)-1] == ' ' && strings.Trim(content, " ") != "" {
				content = content[1 : len(content)-1]
			}
			out = append(out, content)
			i = closed + n
		default:
			i++
		}
	}
	return out
}

// testInventory devuelve los nombres de los tests y de los fuzz que Go corre
// bajo root, y los problemas del propio inventario (imports que no sabe leer).
// Cuenta solo los _test.go que go/build selecciona con la configuración por
// defecto; un test que existe solo con el tag hl7 no es citable por nombre: se
// cita su comando, «make check-hl7» (plan 007 §7.9). Se salta testdata/,
// vendor/, los directorios que empiezan con . o _ y los módulos anidados (con su
// go.mod), como hace «go test ./...»; la firma es la exacta (R1-2).
func testInventory(root string) (tests, fuzzes map[string]bool, problems []string, err error) {
	var files []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if n := d.Name(); p != root && (n == "testdata" || n == "vendor" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_")) {
			return filepath.SkipDir
		}
		if _, err := os.Stat(filepath.Join(p, "go.mod")); p != root && err == nil {
			return filepath.SkipDir
		}
		pkg, err := build.Default.ImportDir(p, 0)
		if _, none := err.(*build.NoGoError); none {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		for _, f := range append(append([]string{}, pkg.TestGoFiles...), pkg.XTestGoFiles...) {
			files = append(files, filepath.Join(p, f))
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	tests, fuzzes = map[string]bool{}, map[string]bool{}
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, nil, nil, err
		}
		local, ok := testingName(file)
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: imports testing with a dot or blank name (unsupported: its tests are not counted)", f))
			continue
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || (fn.Type.TypeParams != nil && len(fn.Type.TypeParams.List) > 0) {
				continue
			}
			switch {
			case isTestName(fn.Name.Name, "Test") && hasSingleParam(fn, local, "T"):
				tests[fn.Name.Name] = true
			case isTestName(fn.Name.Name, "Fuzz") && hasSingleParam(fn, local, "F"):
				fuzzes[fn.Name.Name] = true
			}
		}
	}
	return tests, fuzzes, problems, nil
}

// testingName devuelve el nombre local con que el archivo importa «testing»
// («testing» si no tiene alias; vacío si no lo importa). ok es falso con un
// import con punto o en blanco, que no se interpreta (R1-4).
func testingName(file *ast.File) (name string, ok bool) {
	name = "testing"
	for _, im := range file.Imports {
		// La ruta puede venir con comillas dobles, invertidas o con escapes (R2-4).
		if path, err := strconv.Unquote(im.Path.Value); err != nil || path != "testing" {
			continue
		}
		if im.Name == nil {
			return "testing", true
		}
		if im.Name.Name == "." || im.Name.Name == "_" {
			return "", false
		}
		return im.Name.Name, true
	}
	// Sin el import, «testing» no es el paquete: ninguna firma lo cumple.
	return "", true
}

// isTestName sigue la regla de go test: tras el prefijo no puede venir una
// letra minúscula.
func isTestName(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLower(r)
}

// hasSingleParam comprueba la firma: un único parámetro *<local>.<typ> y
// ningún resultado (R1-5).
func hasSingleParam(fn *ast.FuncDecl, local, typ string) bool {
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		return false
	}
	params := fn.Type.Params
	if params == nil || len(params.List) != 1 || len(params.List[0].Names) > 1 {
		return false
	}
	star, ok := params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && local != "" && pkg.Name == local && sel.Sel.Name == typ
}

// makeTargets devuelve los targets de las reglas literales e incondicionales
// del Makefile (plan 007 §2.4). No interpreta make: ni include, ni patrones,
// ni variables; un target que solo existe así no aparece y se rechaza.
func makeTargets(root string) (map[string]bool, error) {
	targets := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if os.IsNotExist(err) {
		return targets, nil
	}
	if err != nil {
		return nil, err
	}
	var cond, define int
	continued := false
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		wasContinued := continued
		continued = (len(line)-len(strings.TrimRight(line, "\\")))%2 == 1
		if wasContinued || strings.HasPrefix(line, "\t") {
			continue
		}
		// Se quita el comentario antes de reconocer reglas y asignaciones; un «\#»
		// no se interpreta y la línea no es una regla (R2-3).
		escapedHash := strings.Contains(line, `\#`)
		trimmed := strings.TrimSpace(stripMakeComment(line))
		switch {
		case trimmed == "":
		case define > 0:
			if makeDefine.MatchString(trimmed) {
				define++
			} else if trimmed == "endef" {
				define--
			}
		case makeDefine.MatchString(trimmed):
			define++
		case makeCondition.MatchString(trimmed):
			cond++
		case trimmed == "endif":
			cond = max(cond-1, 0)
		case cond > 0:
		default:
			m := makeRuleLine.FindStringSubmatch(trimmed)
			if m == nil || escapedHash {
				continue
			}
			// «t: VAR = x» (y := ::= ?= += !=) es una variable de target, no una
			// regla; lo que sigue a «;» es receta y no cuenta (R1-1).
			if prereqs, _, _ := strings.Cut(m[3], ";"); strings.Contains(prereqs, "=") {
				continue
			}
			for _, t := range strings.Fields(m[1]) {
				if t != ".PHONY" {
					targets[t] = true
				}
			}
		}
	}
	return targets, nil
}

// stripMakeComment quita desde el primer «#». Una línea con «\#» ya no se
// interpreta (el llamador la descarta), así que no hace falta distinguirlo aquí.
func stripMakeComment(line string) string {
	before, _, _ := strings.Cut(line, "#")
	return before
}
