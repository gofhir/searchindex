// Copiado de go-fhir-mutator internal/hl7/hl7.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

// Package hl7 runs the HL7 FHIR validator (validator_cli.jar) on a batch of files and reads its
// errors. It is the oracle: a seed is valid when it reports no error, and a mutant is confirmed
// when it reports one.
package hl7

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gofhir/searchindex/internal/verdict"
)

// Runner runs validator_cli.
type Runner struct {
	Jar     string // path to validator_cli.jar
	Version string // FHIR version, e.g. "4.0.1"
	// Home is the user.home validator_cli runs with, so its package cache is Home/.fhir/packages.
	// validator_cli installs, replaces and locks packages there on its own; sharing ~/.fhir with
	// other tools, or with another run, corrupts it. Empty means the real home.
	Home string
	// exec runs java with args and returns its combined output; nil runs the real java. Tests
	// stand in for validator_cli with it.
	exec func(ctx context.Context, args []string) (string, error)
	// CoreID es el package core de Version («hl7.fhir.r4.core#4.0.1»), de
	// CoreOf (mejora del 001c).
	CoreID string
	// TxCache es el directorio de la caché de terminología; vacío deja la de
	// validator_cli, fuera del ambiente (mejora del 001c).
	TxCache string
}

func runJava(ctx context.Context, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "java", args...) //nolint:gosec // G204: java, launched by design
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run() // validator_cli exits non-zero when instances have errors
	return buf.String(), err
}

// PackageDir is where validator_cli keeps a package in its cache.
func (r Runner) PackageDir(id string) string {
	home := r.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".fhir", "packages", id, "package")
}

// Probe runs validator_cli once on a minimal resource and returns the package summary it prints:
// the package environment of this run, which the cache keys outcomes by. It also makes
// validator_cli install the core package for r.Version when its cache lacks it, and returns that
// package's directory.
func (r Runner) Probe(ctx context.Context, work string) (env, coreDir string, err error) {
	// Mejora del 001c (plan §3.2): el id del core lo da CoreOf desde el
	// package.json, no una tabla que solo conocía R4.
	id := r.CoreID
	if id == "" {
		return "", "", errors.New("Runner.CoreID is empty (use CoreOf)")
	}
	probe := filepath.Join(work, "probe.json")
	if err := os.WriteFile(probe, []byte(`{"resourceType":"Basic","code":{"text":"probe"}}`), 0o644); err != nil { //nolint:gosec // G306: a probe
		return "", "", err
	}
	_, log, err := r.run(ctx, []string{probe}, work)
	if err != nil {
		return "", "", fmt.Errorf("probe validator_cli: %w", err)
	}
	m := packageSummary.FindStringSubmatch(log)
	if m == nil || strings.TrimSpace(m[1]) == "" {
		// An empty environment would mean "replay outcomes of any environment".
		return "", "", errors.New("validator_cli printed no package summary on the probe run")
	}
	coreDir = r.PackageDir(id)
	if _, err := os.Stat(filepath.Join(coreDir, ".index.json")); err != nil {
		return "", "", fmt.Errorf("validator_cli did not install %s into %s", id, coreDir)
	}
	return m[1], coreDir, nil
}

// AppendNew appends to list the values it does not hold yet, keeping first-seen order.
func AppendNew(list []string, values ...string) []string {
	for _, v := range values {
		if v != "" && !slices.Contains(list, v) {
			list = append(list, v)
		}
	}
	return list
}

// batchSize bounds the files per JVM run: the paths go on the command line, which the OS limits
// (about 1 MB on macOS).
const batchSize = 1000

// batchTimeout bounds one JVM run. validator_cli retries HTTP requests it cannot complete for a
// long time (it tries to resolve URLs in instances even with -tx n/a); a run that hangs on one
// must fail rather than wait.
const batchTimeout = 15 * time.Minute

// Outcome is what validator_cli reported on a set of files.
type Outcome struct {
	// Errors are the errors per file.
	Errors map[string][]verdict.Issue
	// Exceptions are the files validator_cli threw on, with the exception. A file it threw on
	// fatally has no Errors entry: the run it was in aborted, and it was left out of the rerun.
	// One it threw on and went past has both, and its errors may be incomplete.
	Exceptions map[string]string
	// Packages are the package summaries validator_cli printed, in order of first appearance:
	// what it loaded, which includes packages it installs on its own (hl7.terminology,
	// extensions). More than one means files were judged in different environments.
	Packages []string
	// FilePackages is the package summary of the run that judged each file.
	FilePackages map[string]string
	// Covered are the files validator_cli wrote an outcome for. A file it threw on fatally is
	// in Exceptions instead.
	Covered map[string]bool
}

// Validator validates files and reports what validator_cli said about each: the Runner, or a
// Cache in front of one.
type Validator interface {
	Validate(ctx context.Context, files []string, work string) (Outcome, error)
}

// note records the package summary a file was judged with.
func (o *Outcome) note(file, packages string) {
	if packages == "" {
		return
	}
	o.FilePackages[file] = packages
	o.Packages = AppendNew(o.Packages, packages)
}

// Validate validates files. Paths are cleaned absolute paths, and so are the keys. work is a
// directory for the output file.
func (r Runner) Validate(ctx context.Context, files []string, work string) (Outcome, error) {
	o := newOutcome()
	for start := 0; start < len(files); start += batchSize {
		if err := r.batch(ctx, files[start:min(start+batchSize, len(files))], work, &o); err != nil {
			return Outcome{}, err
		}
	}
	return o, nil
}

// merge adds another run's outcome, on other files, to this one.
func (o *Outcome) merge(other Outcome) {
	maps.Copy(o.Errors, other.Errors)
	maps.Copy(o.Exceptions, other.Exceptions)
	maps.Copy(o.Covered, other.Covered)
	for f, p := range other.FilePackages {
		o.note(f, p)
	}
	for _, p := range other.Packages {
		o.Packages = AppendNew(o.Packages, p)
	}
}

func newOutcome() Outcome {
	return Outcome{
		Errors: map[string][]verdict.Issue{}, Exceptions: map[string]string{},
		FilePackages: map[string]string{}, Covered: map[string]bool{},
	}
}

// batch validates files into o. When validator_cli aborts on a file, it records the file as an
// exception and validates the files left without it.
func (r Runner) batch(ctx context.Context, files []string, work string, o *Outcome) error {
	for len(files) > 0 {
		errs, log, err := r.run(ctx, files, work)
		parsed, perr := parseLog(log, files)
		if perr != nil {
			return perr
		}
		for f, l := range parsed.files {
			if l.exception != "" {
				o.Exceptions[f] = l.exception
			}
		}
		if m := packageSummary.FindStringSubmatch(log); m != nil {
			for _, f := range files {
				o.note(f, m[1])
			}
		}
		if err == nil {
			for f, is := range errs {
				o.Errors[f] = is
			}
			for _, f := range files { // run checked validator_cli wrote an outcome for each
				o.Covered[f] = true
			}
			return nil
		}
		if parsed.culprit == "" || jvmState(parsed.fatal) {
			// No file was being validated when it aborted (or it did not abort), or the JVM ran
			// out of memory, which says nothing about the file in flight: nothing to blame, and
			// nothing to record as that file's outcome.
			return err
		}
		o.Exceptions[parsed.culprit] = "fatal: " + parsed.fatal
		files = slices.DeleteFunc(slices.Clone(files), func(f string) bool { return f == parsed.culprit })
	}
	return nil
}

func (r Runner) run(ctx context.Context, files []string, work string) (map[string][]verdict.Issue, string, error) {
	ctx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()
	out := filepath.Join(work, "hl7-output.json") // validator_cli picks the format from the extension
	_ = os.Remove(out)
	// No terminology server: the run is offline and reproducible. Codes from code systems in the
	// core package are still checked.
	var args []string
	if r.Home != "" {
		if err := os.MkdirAll(r.Home, 0o755); err != nil {
			return nil, "", err
		}
		args = append(args, "-Duser.home="+r.Home)
	}
	args = append(args, "-jar", r.Jar, "-version", r.Version, "-tx", "n/a", "-output", out)
	// Mejora del 001c (plan §3.3): sin red (el home trae los packages
	// fijados) y con la caché de terminología dentro del ambiente.
	args = append(args, "-no-http-access")
	if r.TxCache != "" {
		args = append(args, "-txCache="+r.TxCache)
	}
	run := r.exec
	if run == nil {
		run = runJava
	}
	log, runErr := run(ctx, append(args, files...))
	if ctx.Err() == context.DeadlineExceeded {
		return nil, log, fmt.Errorf("validator_cli did not finish %d files in %s (hung on a network request?)\n%s",
			len(files), batchTimeout, tail(log, 20))
	}
	errs, covered, err := Read(out)
	if err != nil {
		if runErr != nil {
			return nil, log, fmt.Errorf("validator_cli: %w\n%s", runErr, tail(log, 40))
		}
		return nil, log, err
	}
	for _, f := range files {
		if !covered[f] {
			return nil, log, fmt.Errorf("validator_cli wrote no outcome for %s", f)
		}
	}
	return errs, log, nil
}

var (
	// packageSummary is the line listing the packages validator_cli loaded.
	packageSummary = regexp.MustCompile(`Package Summary: \[([^\]]*)\]`)
	// exception finds a Java exception, with its message if it has one, on a log line. The class
	// name is fully qualified ("ca.uhn.fhir.parser.DataFormatException"): requiring lower-case
	// packages keeps the progress dots validator_cli prints before it out of the match.
	exception = regexp.MustCompile(`((?:[a-z][a-z0-9_]*\.)+[A-Z][A-Za-z0-9_$]*(?:Exception|Error)\b(?:: .*)?)$`)
	// elapsed is the line validator_cli prints when it has finished validating a file.
	elapsed = regexp.MustCompile(`^\s*\d+:\d{2}\.\d{3}\s*$`)
)

// abort is how the JVM reports the exception that ended validator_cli.
const abort = `Exception in thread "main" `

// abortInfra es el otro aborto de validator_cli 7.0.2: la excepción llega en
// la línea siguiente (mejora del 001c, plan §1.3).
const abortInfra = "Encountered an exception during validation"

// fileLog is what a validator_cli log says about one file.
type fileLog struct {
	exception string // the first exception thrown while validating it
	done      bool   // validator_cli printed its elapsed time: it finished validating it
}

// parsedLog is what a validator_cli log says about a run.
type parsedLog struct {
	files   map[string]*fileLog
	culprit string // the file being validated when validator_cli aborted, if any
	fatal   string // the exception that aborted it
}

// parseLog reads a validator_cli log. Each file's section starts at the line that names it
// ("  Validate <path>"), recognised by comparing it with the files validator_cli was given rather
// than by a pattern, so paths with spaces work. A line that names a JSON file it was not given
// is an error: the log and the outcomes would then disagree on paths, and exceptions would be
// charged to the wrong file.
//
// An abort is charged to a file only if validator_cli had not finished it; one after the last
// file finished (writing the output, say) belongs to no file.
// jvmState reports whether an abort comes from the JVM's own state, not from the file it was
// validating.
func jvmState(fatal string) bool {
	return strings.Contains(fatal, "java.lang.OutOfMemoryError")
}

func parseLog(log string, files []string) (parsedLog, error) {
	given := make(map[string]bool, len(files))
	for _, f := range files {
		given[f] = true
	}
	p := parsedLog{files: map[string]*fileLog{}}
	var cur *fileLog
	current := ""
	infra := false
	for _, line := range strings.Split(log, "\n") {
		trimmed := strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(trimmed, "Validate "); ok && strings.HasSuffix(name, ".json") {
			// "Validate Patient against <profile>" introduces the profile, not a file; a file
			// whose own path says " against " is still a file.
			name = filepath.Clean(name)
			if !given[name] {
				if strings.Contains(name, " against ") {
					continue
				}
				return parsedLog{}, fmt.Errorf("validator_cli names %q, which it was not given: its paths and ours differ", name)
			}
			current, cur = name, &fileLog{}
			p.files[name] = cur
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, strings.TrimSpace(abort)); ok {
			if cur != nil && !cur.done {
				p.culprit, p.fatal = current, strings.TrimSpace(rest)
			}
			continue
		}
		if trimmed == abortInfra {
			if cur != nil && !cur.done {
				p.culprit, infra = current, true
			}
			continue
		}
		if infra && p.fatal == "" {
			if m := exception.FindStringSubmatch(line); m != nil {
				// Sin continue: la misma línea es también la excepción del
				// archivo, por si validator_cli sigue y escribe la salida
				// (ronda 1 del code review, Fable H3).
				p.fatal = strings.TrimSpace(m[1])
			}
		}
		if cur == nil {
			continue
		}
		if elapsed.MatchString(line) {
			cur.done = true
			continue
		}
		// After a file's elapsed line, an exception is no longer that file's.
		if m := exception.FindStringSubmatch(line); m != nil && cur.exception == "" && !cur.done {
			cur.exception = strings.TrimSpace(m[1])
		}
	}
	return p, nil
}

type outcome struct {
	ResourceType string `json:"resourceType"`
	Extension    []ext  `json:"extension"`
	Issue        []struct {
		Severity   string   `json:"severity"`
		Code       string   `json:"code"`
		Expression []string `json:"expression"`
		Location   []string `json:"location"`
		Extension  []ext    `json:"extension"`
		Details    struct {
			Text string `json:"text"`
		} `json:"details"`
	} `json:"issue"`
}

type ext struct {
	URL         string `json:"url"`
	ValueString string `json:"valueString"`
	ValueCode   string `json:"valueCode"`
}

func extValue(exts []ext, suffix string) string {
	for _, e := range exts {
		if strings.HasSuffix(e.URL, suffix) {
			if e.ValueString != "" {
				return e.ValueString
			}
			return e.ValueCode
		}
	}
	return ""
}

// Read reads a validator_cli -output file: a Bundle of OperationOutcomes, or one
// OperationOutcome when one file was validated. It returns the errors per file and the files it
// has an outcome for.
func Read(path string) (map[string][]verdict.Issue, map[string]bool, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the output file this package names
	if err != nil {
		return nil, nil, err
	}
	var doc struct {
		outcome
		Entry []struct {
			Resource outcome `json:"resource"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	var outcomes []outcome
	switch doc.ResourceType {
	case "Bundle":
		// Mejora del 001c (plan §3.1): cada entrada es un OperationOutcome, y
		// un Bundle vacío no es «nada que reportar».
		if len(doc.Entry) == 0 {
			return nil, nil, fmt.Errorf("%s: empty Bundle", path)
		}
		for _, e := range doc.Entry {
			if e.Resource.ResourceType != "OperationOutcome" {
				return nil, nil, fmt.Errorf("%s: a Bundle entry is a %q, not an OperationOutcome", path, e.Resource.ResourceType)
			}
			outcomes = append(outcomes, e.Resource)
		}
	case "OperationOutcome":
		outcomes = append(outcomes, doc.outcome)
	default:
		return nil, nil, fmt.Errorf("%s: unexpected resourceType %q", path, doc.ResourceType)
	}
	errs, covered := map[string][]verdict.Issue{}, map[string]bool{}
	for _, oo := range outcomes {
		file := extValue(oo.Extension, "/operationoutcome-file")
		if file == "" {
			return nil, nil, fmt.Errorf("%s: an OperationOutcome has no operationoutcome-file extension", path)
		}
		file = filepath.Clean(file)
		// Mejora del 001c (plan §3.1): un archivo dos veces, una severidad
		// desconocida o un error sin texto ni message-id son un error de
		// lectura; la cobertura se marca después de leer los issues.
		if covered[file] {
			return nil, nil, fmt.Errorf("%s: %s has two OperationOutcomes", path, file)
		}
		// OperationOutcome.issue es 1..* e issue.code 1..1 en R4, R4B y R5:
		// una salida sin ellos no es «sin errores» (Codex 1).
		if len(oo.Issue) == 0 {
			return nil, nil, fmt.Errorf("%s: %s: an OperationOutcome without issues", path, file)
		}
		var fileErrs []verdict.Issue
		for _, i := range oo.Issue {
			if i.Code == "" {
				return nil, nil, fmt.Errorf("%s: %s: an issue without code", path, file)
			}
			switch i.Severity {
			case "error", "fatal":
			case "warning", "information":
				continue
			default:
				return nil, nil, fmt.Errorf("%s: %s: unknown issue severity %q", path, file, i.Severity)
			}
			loc := ""
			switch {
			case len(i.Expression) > 0:
				loc = i.Expression[0]
			case len(i.Location) > 0:
				loc = i.Location[0]
			}
			msgID := extValue(i.Extension, "/operationoutcome-message-id")
			if i.Details.Text == "" && msgID == "" {
				return nil, nil, fmt.Errorf("%s: %s: an error at %q has neither text nor message id", path, file, loc)
			}
			fileErrs = append(fileErrs, verdict.Issue{
				Location: verdict.NormalizeHL7(loc), Raw: loc, Code: i.Code,
				MessageID: msgID,
				Severity:  i.Severity, Text: i.Details.Text,
			})
		}
		if len(fileErrs) > 0 {
			errs[file] = fileErrs
		}
		covered[file] = true
	}
	return errs, covered, nil
}

func tail(s string, lines int) string {
	all := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}
