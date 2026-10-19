package hl7

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// recordingCLI registra cada invocación: los archivos que recibe, su -output y
// cuántas corren a la vez (plan 001c-2 §3.1).
type recordingCLI struct {
	mu       sync.Mutex
	runs     [][]string
	outputs  map[string]bool
	inFlight atomic.Int32
	maxSeen  atomic.Int32
	fail     func(file string) (log string, err error, write bool)
}

func (c *recordingCLI) exec(t *testing.T) func(context.Context, []string) (string, error) {
	return func(_ context.Context, args []string) (string, error) {
		n := c.inFlight.Add(1)
		defer c.inFlight.Add(-1)
		for {
			m := c.maxSeen.Load()
			if n <= m || c.maxSeen.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond) // que las corridas se solapen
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
		c.mu.Lock()
		c.runs = append(c.runs, files)
		if c.outputs == nil {
			c.outputs = map[string]bool{}
		}
		dup := c.outputs[out]
		c.outputs[out] = true
		c.mu.Unlock()
		if dup {
			t.Errorf("two runs share the output %s", out)
		}
		log := "Validating\n  Package Summary: [hl7.fhir.r4.core#4.0.1]\n"
		for _, f := range files {
			log += "  Validate " + f + "\n"
			if c.fail != nil {
				if l, err, write := c.fail(f); err != nil {
					if !write {
						return log + l, err
					}
				}
			}
			log += " 00:00.010\n"
		}
		var entries []string
		for _, f := range files {
			entries = append(entries, `{"resource":{"resourceType":"OperationOutcome","extension":[{"url":"http://hl7.org/fhir/StructureDefinition/operationoutcome-file","valueString":"`+f+`"}],"issue":[{"severity":"information","code":"informational","details":{"text":"All OK"}}]}}`)
		}
		if err := os.WriteFile(out, []byte(`{"resourceType":"Bundle","entry":[`+strings.Join(entries, ",")+`]}`), 0o600); err != nil {
			t.Error(err) // fuera de la goroutine del test: Error, no Fatal (Fable 7)
			return "", err
		}
		return log + "Done.\n", nil
	}
}

func poolFiles(t *testing.T, n int) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	var files []string
	for i := range n {
		// Contenido distinto por archivo: la caché registra por contenido.
		name := "f" + string(rune('a'+i))
		files = append(files, writeFile(t, dir, name+".json", `{"resourceType":"Basic","id":"`+name+`"}`))
	}
	return dir, files
}

// TestRunnerValidatesEachFileAlone: cada invocación recibe exactamente un
// archivo, con su propio -output, y no corren más de Workers a la vez.
func TestRunnerValidatesEachFileAlone(t *testing.T) {
	dir, files := poolFiles(t, 12)
	cli := &recordingCLI{}
	r := Runner{Jar: "x.jar", Version: "4.0.1", Workers: 3, exec: cli.exec(t)}
	o, err := r.Validate(context.Background(), files, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cli.runs) != len(files) {
		t.Fatalf("%d runs for %d files", len(cli.runs), len(files))
	}
	for _, run := range cli.runs {
		if len(run) != 1 {
			t.Fatalf("a run got %d files: %v", len(run), run)
		}
	}
	if m := cli.maxSeen.Load(); m > 3 || m < 2 {
		t.Errorf("at most %d runs at once, want between 2 and Workers=3", m)
	}
	for _, f := range files {
		if !o.Covered[f] || o.FilePackages[f] == "" {
			t.Errorf("%s: covered %v, packages %q", f, o.Covered[f], o.FilePackages[f])
		}
	}
}

// TestRunnerWorkersAtLeastOne: con Workers <= 0 corre de a uno, no se cuelga.
func TestRunnerWorkersAtLeastOne(t *testing.T) {
	dir, files := poolFiles(t, 3)
	cli := &recordingCLI{}
	r := Runner{Jar: "x.jar", Version: "4.0.1", Workers: 0, exec: cli.exec(t)}
	if _, err := r.Validate(context.Background(), files, dir); err != nil {
		t.Fatal(err)
	}
	if m := cli.maxSeen.Load(); m != 1 || len(cli.runs) != 3 {
		t.Errorf("max %d at once, %d runs: want 1 and 3", m, len(cli.runs))
	}
}

// TestRunnerExceptionStaysInItsFile: una excepción del validador es del único
// archivo de esa corrida; un fallo de la JVM o una corrida sin salida no son
// un veredicto: van a Failed, y los demás archivos siguen.
func TestRunnerExceptionStaysInItsFile(t *testing.T) {
	dir, files := poolFiles(t, 4)
	crash, oom, silent := files[1], files[2], files[3]
	cli := &recordingCLI{fail: func(f string) (string, error, bool) {
		switch f {
		case crash:
			return "Exception in thread \"main\" java.lang.NullPointerException: boom\n", errors.New("exit status 1"), false
		case oom:
			return "Exception in thread \"main\" java.lang.OutOfMemoryError: Java heap space\n", errors.New("exit status 1"), false
		case silent:
			return "", errors.New("exit status 2"), false
		}
		return "", nil, false
	}}
	r := Runner{Jar: "x.jar", Version: "4.0.1", Workers: 4, exec: cli.exec(t)}
	o, err := r.Validate(context.Background(), files, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(o.Exceptions[crash], "fatal: java.lang.NullPointerException") || o.Covered[crash] {
		t.Errorf("crash: exception %q, covered %v", o.Exceptions[crash], o.Covered[crash])
	}
	for _, f := range []string{oom, silent} {
		if o.Failed[f] == "" || o.Exceptions[f] != "" || o.Covered[f] {
			t.Errorf("%s: failed %q, exception %q, covered %v: want an operational failure only", f, o.Failed[f], o.Exceptions[f], o.Covered[f])
		}
	}
	if !o.Covered[files[0]] || o.Exceptions[files[0]] != "" || o.Failed[files[0]] != "" {
		t.Errorf("the healthy file was affected: %+v", o)
	}
}

// TestCachePathNamesTheProtocol: los veredictos juzgados en lote (001c) no se
// reproducen con el Protocolo de un recurso por corrida (Codex 2 del 001c-2).
func TestCachePathNamesTheProtocol(t *testing.T) {
	p := CachePath("/c", "jar", "4.0.1", "/h")
	if !strings.Contains(filepath.Base(p), Protocol) {
		t.Fatalf("%s does not name the Protocol %q", p, Protocol)
	}
}

// TestCacheRecordsWhatFinishedWhenOneFails: un fallo operativo no hace perder
// lo terminado; Validate lo dice, y la corrida siguiente solo valida el que
// falló (Codex 3, Fable 6 del 001c-2).
func TestCacheRecordsWhatFinishedWhenOneFails(t *testing.T) {
	dir, files := poolFiles(t, 5)
	bad := files[3]
	failing := &recordingCLI{fail: func(f string) (string, error, bool) {
		if f == bad {
			return "Exception in thread \"main\" java.lang.OutOfMemoryError\n", errors.New("exit status 1"), false
		}
		return "", nil, false
	}}
	path := filepath.Join(dir, "cache.jsonl")
	c, err := OpenCache(path, Runner{Jar: "x.jar", Version: "4.0.1", Workers: 2, exec: failing.exec(t)})
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "hl7.fhir.r4.core#4.0.1"
	if _, err := c.Validate(context.Background(), files, dir); err == nil || !strings.Contains(err.Error(), filepath.Base(bad)) {
		t.Fatalf("err %v: want it to name the failed file", err)
	}
	if c.Entries() != len(files)-1 {
		t.Fatalf("%d entries recorded, want %d", c.Entries(), len(files)-1)
	}
	again := &recordingCLI{}
	c2, err := OpenCache(path, Runner{Jar: "x.jar", Version: "4.0.1", Workers: 2, exec: again.exec(t)})
	if err != nil {
		t.Fatal(err)
	}
	c2.Env = c.Env
	if _, err := c2.Validate(context.Background(), files, dir); err != nil {
		t.Fatal(err)
	}
	if len(again.runs) != 1 || again.runs[0][0] != bad {
		t.Fatalf("the rerun validated %v, want only %s", again.runs, bad)
	}
}

// TestRunnerTimeoutIsOperational: una corrida que vence su plazo es un fallo
// operativo aunque el log ya traiga una excepción del archivo (Fable 3 de la
// ronda 1 del code review del 001c-2).
func TestRunnerTimeoutIsOperational(t *testing.T) {
	dir, files := poolFiles(t, 1)
	r := Runner{Jar: "x.jar", Version: "4.0.1", FileTimeout: 20 * time.Millisecond,
		exec: func(ctx context.Context, _ []string) (string, error) {
			<-ctx.Done()
			return "  Validate " + files[0] + "\nException in thread \"main\" java.lang.NullPointerException: boom\n", ctx.Err()
		}}
	o, err := r.Validate(context.Background(), files, dir)
	if err != nil {
		t.Fatal(err)
	}
	if o.Failed[files[0]] == "" || o.Exceptions[files[0]] != "" {
		t.Fatalf("failed %q, exception %q: want an operational failure", o.Failed[files[0]], o.Exceptions[files[0]])
	}
}
