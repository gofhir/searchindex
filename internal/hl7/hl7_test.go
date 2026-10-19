// Copiado de go-fhir-mutator internal/hl7/hl7_test.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

package hl7

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const bundle = `{
  "resourceType": "Bundle",
  "entry": [
    {"resource": {
      "resourceType": "OperationOutcome",
      "extension": [{"url": "http://hl7.org/fhir/StructureDefinition/operationoutcome-file", "valueString": "/work/mutants/a.json"}],
      "issue": [
        {"severity": "error", "code": "invalid", "expression": ["Observation.value.ofType(Quantity)"],
         "extension": [{"url": "http://hl7.org/fhir/StructureDefinition/operationoutcome-message-id", "valueCode": "Type_Specific_Checks_DT_Decimal_Valid"}],
         "details": {"text": "not a decimal"}},
        {"severity": "warning", "code": "informational", "expression": ["Observation"], "details": {"text": "no narrative"}}
      ]}},
    {"resource": {
      "resourceType": "OperationOutcome",
      "extension": [{"url": "http://hl7.org/fhir/StructureDefinition/operationoutcome-file", "valueString": "/work/mutants/b.json"}],
      "issue": [{"severity": "information", "code": "informational", "details": {"text": "All OK"}}]}}
  ]
}`

const crashLog = `Validating
  Validate /work/my runs/a.json
Validate DocumentReference against http://hl7.org/fhir/StructureDefinition/DocumentReference|4.0.1.......ca.uhn.fhir.parser.DataFormatException: Invalid date/time format: "2020-01-15T25:00:00Z"
	at org.hl7.fhir.r5.model.BaseDateTimeType.throwBadDateFormat(BaseDateTimeType.java:791)
...20..........40|
 00:00.034
  Validate /work/my runs/b.json
Validate StructureMap against http://hl7.org/fhir/StructureDefinition/StructureMap|4.0.1....Validation Infrastructure fail validating org.hl7.fhir.validation.Validator
Exception in thread "main" org.hl7.fhir.exceptions.FHIRException: java.lang.NullPointerException: Cannot invoke "toCode()"
`

var crashFiles = []string{"/work/my runs/a.json", "/work/my runs/b.json"}

func TestParseLog(t *testing.T) {
	p, err := parseLog(crashLog, crashFiles)
	if err != nil {
		t.Fatal(err)
	}
	a, b := p.files["/work/my runs/a.json"], p.files["/work/my runs/b.json"]
	if a == nil || b == nil {
		t.Fatalf("files = %v: a path with a space was not recognised", p.files)
	}
	if want := `ca.uhn.fhir.parser.DataFormatException: Invalid date/time format: "2020-01-15T25:00:00Z"`; a.exception != want || !a.done {
		t.Errorf("a.json = %+v, want its exception and done", a)
	}
	if p.culprit != "/work/my runs/b.json" || !strings.HasPrefix(p.fatal, "org.hl7.fhir.exceptions.FHIRException") {
		t.Errorf("culprit %q, fatal %q: want b.json and the aborting exception", p.culprit, p.fatal)
	}
}

// An abort after the last file finished (writing the output) is charged to no file.
func TestParseLogAbortAfterTheLastFile(t *testing.T) {
	log := "  Validate /w/a.json\nValidate Basic against x|\n 00:00.010\nException in thread \"main\" java.lang.StackOverflowError\n"
	p, err := parseLog(log, []string{"/w/a.json"})
	if err != nil {
		t.Fatal(err)
	}
	if p.culprit != "" {
		t.Fatalf("culprit %q: a file that had finished was blamed for a later abort", p.culprit)
	}
}

// An abort with no message still says what aborted.
func TestParseLogAbortWithoutMessage(t *testing.T) {
	log := "  Validate /w/a.json\nValidate Basic against x...\nException in thread \"main\" java.lang.StackOverflowError\n"
	p, err := parseLog(log, []string{"/w/a.json"})
	if err != nil {
		t.Fatal(err)
	}
	if p.culprit != "/w/a.json" || p.fatal != "java.lang.StackOverflowError" {
		t.Fatalf("culprit %q, fatal %q", p.culprit, p.fatal)
	}
}

// A path validator_cli prints in another form than it was given is an error, not a silent
// misattribution.
func TestParseLogRejectsForeignPaths(t *testing.T) {
	if _, err := parseLog("  Validate /private/var/w/a.json\n", []string{"/var/w/a.json"}); err == nil {
		t.Fatal("a path that is not one of the given files was accepted")
	}
}

func TestRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(path, []byte(bundle), 0o600); err != nil {
		t.Fatal(err)
	}
	errs, covered, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !covered["/work/mutants/a.json"] || !covered["/work/mutants/b.json"] {
		t.Errorf("covered = %v, want both files", covered)
	}
	a := errs["/work/mutants/a.json"]
	if len(a) != 1 {
		t.Fatalf("a.json errors = %v, want the one error (warnings dropped)", a)
	}
	if a[0].Location != "Observation.valueQuantity" || a[0].Code != "invalid" || a[0].MessageID != "Type_Specific_Checks_DT_Decimal_Valid" {
		t.Errorf("a.json error = %+v", a[0])
	}
	if len(errs["/work/mutants/b.json"]) != 0 {
		t.Errorf("b.json errors = %v, want none", errs["/work/mutants/b.json"])
	}
}

// fakeCLI stands in for validator_cli: it aborts when given crash, as validator_cli does on
// StructureMap's bad input mode, and otherwise writes an outcome per file.
func fakeCLI(t *testing.T, crash string, calls *int) func(context.Context, []string) (string, error) {
	return func(_ context.Context, args []string) (string, error) {
		*calls++
		out, files := "", []string(nil)
		for i := 0; i < len(args); i++ {
			switch {
			case args[i] == "-output":
				out = args[i+1]
				i++
			case strings.HasSuffix(args[i], ".json"):
				files = append(files, args[i])
			}
		}
		var log strings.Builder
		log.WriteString("Validating\n")
		var entries []string
		for _, f := range files {
			log.WriteString("  Validate " + f + "\nValidate Basic against x....")
			if f == crash {
				log.WriteString("\nException in thread \"main\" java.lang.NullPointerException: boom\n")
				return log.String(), errors.New("exit status 1")
			}
			log.WriteString("|\n 00:00.010\n")
			entries = append(entries, `{"resource":{"resourceType":"OperationOutcome","extension":[{"url":"http://hl7.org/fhir/StructureDefinition/operationoutcome-file","valueString":"`+f+`"}],"issue":[{"severity":"information","code":"informational","details":{"text":"All OK"}}]}}`) // mejora del 001c: validator_cli siempre da al menos un issue
		}
		bundle := `{"resourceType":"Bundle","entry":[` + strings.Join(entries, ",") + `]}`
		if err := os.WriteFile(out, []byte(bundle), 0o600); err != nil {
			t.Fatal(err)
		}
		return log.String() + "Done.\n", nil
	}
}

// One file that crashes validator_cli is left out and recorded; the rest are validated.
func TestRunnerRetriesWithoutTheFileThatCrashed(t *testing.T) {
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json"), filepath.Join(dir, "c.json")
	calls := 0
	r := Runner{Jar: "x.jar", Version: "4.0.1", exec: fakeCLI(t, b, &calls)}
	o, err := r.Validate(context.Background(), []string{a, b, c}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(o.Exceptions[b], "fatal: java.lang.NullPointerException") {
		t.Errorf("b's exception = %q, want the fatal one", o.Exceptions[b])
	}
	if !o.Covered[a] || !o.Covered[c] || o.Covered[b] {
		t.Errorf("covered = %v, want a and c, not b", o.Covered)
	}
	// Mejora del 001c-2: un archivo por corrida, así que tres corridas.
	if calls != 3 {
		t.Errorf("%d runs, want 3: one per file", calls)
	}
}

// A crash charged to no file is the run's error, not a reason to drop a file.
func TestRunnerFailsOnACrashNoFileExplains(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.json")
	calls := 0
	r := Runner{Jar: "x.jar", Version: "4.0.1", exec: func(context.Context, []string) (string, error) {
		calls++
		return "  Validate " + a + "\nValidate Basic against x|\n 00:00.010\nException in thread \"main\" java.lang.OutOfMemoryError\n", errors.New("exit status 1")
	}}
	// Mejora del 001c-2: un fallo de la JVM no es del archivo: va a Failed.
	o, err := r.Validate(context.Background(), []string{a}, dir)
	if err != nil || o.Failed[a] == "" || o.Exceptions[a] != "" || o.Covered[a] {
		t.Fatalf("err %v, outcome %+v: want an operational failure only", err, o)
	}
	if calls != 1 {
		t.Errorf("%d runs: it retried without anyone to blame", calls)
	}
}

func TestReadFatalLocationAndSingleOutcome(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.json")
	single := `{"resourceType":"OperationOutcome",
	  "extension":[{"url":"http://hl7.org/fhir/StructureDefinition/operationoutcome-file","valueString":"/w/a.json"}],
	  "issue":[
	    {"severity":"fatal","code":"structure","location":["Patient.name"],"details":{"text":"broken"}},
	    {"severity":"information","code":"informational","details":{"text":"fine"}}]}`
	if err := os.WriteFile(path, []byte(single), 0o600); err != nil {
		t.Fatal(err)
	}
	errs, covered, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	a := errs["/w/a.json"]
	if !covered["/w/a.json"] || len(a) != 1 {
		t.Fatalf("errors %v covered %v: want the fatal issue of a single OperationOutcome", a, covered)
	}
	if a[0].Location != "Patient.name" || a[0].Severity != "fatal" {
		t.Errorf("issue %+v: want location from issue.location and severity fatal", a[0])
	}
}

// A file whose path says " against " is still a file; the profile line is not one.
func TestParseLogPathWithAgainst(t *testing.T) {
	f := "/work/a against b/x.json"
	p, err := parseLog("  Validate "+f+"\nValidate Basic against http://hl7.org/fhir/StructureDefinition/Basic.json\n 00:00.010\n", []string{f})
	if err != nil || p.files[f] == nil {
		t.Fatalf("files %v, err %v: the file was not recognised", p.files, err)
	}
}

// Running out of memory says nothing about the file in flight: the run fails, no file is blamed.
func TestRunnerDoesNotBlameAFileForTheJVM(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.json")
	r := Runner{Jar: "x.jar", Version: "4.0.1", exec: func(context.Context, []string) (string, error) {
		return "  Validate " + a + "\nException in thread \"main\" java.lang.OutOfMemoryError: Java heap space\n", errors.New("exit status 1")
	}}
	// Mejora del 001c-2: el fallo queda en Failed, sin culpar al archivo.
	o, err := r.Validate(context.Background(), []string{a}, dir)
	if err != nil || o.Exceptions[a] != "" || o.Failed[a] == "" {
		t.Fatalf("err %v, exceptions %v, failed %v: want the run to fail with no file blamed", err, o.Exceptions, o.Failed)
	}
}

// An exception printed after a file's elapsed line is not that file's.
func TestParseLogExceptionAfterTheFileFinished(t *testing.T) {
	f := "/work/a.json"
	log := "  Validate " + f + "\n 00:00.010\nca.uhn.fhir.parser.DataFormatException: late\n"
	p, err := parseLog(log, []string{f})
	if err != nil || p.files[f] == nil {
		t.Fatalf("files %v, err %v", p.files, err)
	}
	if e := p.files[f].exception; e != "" {
		t.Errorf("a.json charged with %q, printed after it finished", e)
	}
}

// Mejora del 001c: validator_cli 7.0.2 también aborta con «Encountered an
// exception during validation», sin «Exception in thread». El log es el de
// la corrida real de make hl7 sobre ValueSet (plan 001c §1.3).
func TestParseLogInfrastructureAbort(t *testing.T) {
	log := "  Validate /w/a.json\n 00:00.013\n  Validate /w/ValueSet.json\n" +
		"Validation Infrastructure fail validating org.hl7.fhir.validation.ValidatorUtils$SourceFile@16337c8e: Cannot invoke \"java.util.List.add(Object)\" because \"errList\" is null\n" +
		"Encountered an exception during validation\n" +
		"org.hl7.fhir.exceptions.FHIRException: java.lang.NullPointerException: Cannot invoke \"java.util.List.add(Object)\" because \"errList\" is null\n" +
		"\tat org.hl7.fhir.validation.ValidationEngine.validate(ValidationEngine.java:715)\n" +
		"Done. Times: Loading: 00:06.176, validation: 00:17.374 (#524). Max Memory = 6Gb\n"
	p, err := parseLog(log, []string{"/w/a.json", "/w/ValueSet.json"})
	if err != nil {
		t.Fatal(err)
	}
	if p.culprit != "/w/ValueSet.json" || !strings.Contains(p.fatal, `"errList" is null`) {
		t.Fatalf("culprit %q, fatal %q", p.culprit, p.fatal)
	}
}

// Fable H3: si validator_cli informa la excepción de infraestructura pero
// sigue y escribe la salida, la excepción tiene que quedar en el archivo (sin
// veredicto), no perderse.
func TestParseLogInfrastructureExceptionWithoutAbort(t *testing.T) {
	log := "  Validate /w/ValueSet.json\n" +
		"Encountered an exception during validation\n" +
		"org.hl7.fhir.exceptions.FHIRException: java.lang.NullPointerException: boom\n" +
		" 00:00.013\n"
	p, err := parseLog(log, []string{"/w/ValueSet.json"})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.files["/w/ValueSet.json"].exception; !strings.Contains(got, "boom") {
		t.Fatalf("file exception %q: lost", got)
	}
}
