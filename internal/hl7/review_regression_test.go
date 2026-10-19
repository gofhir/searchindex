// Tests de regresión de las rondas 1 y 2 del code review del 001c-2: cada uno
// falló contra la implementación anterior.
package hl7

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// La cancelación no debe borrar los resultados ya terminados del tramo.
func TestReviewCancellationKeepsFinishedResults(t *testing.T) {
	dir, files := poolFiles(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	healthy := fakeCLI(t, "", &calls)
	r := Runner{Workers: 1, exec: func(ctx context.Context, args []string) (string, error) {
		if args[len(args)-1] == files[1] {
			cancel()
			return "", ctx.Err()
		}
		log, err := healthy(ctx, args)
		return "  Package Summary: [core]\n" + log, err
	}}
	path := filepath.Join(dir, "cache.jsonl")
	c, err := OpenCache(path, r)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "core"
	if _, err := c.Validate(ctx, files, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation, got %v", err)
	}
	replay, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	replay.Env = "core"
	if _, err := replay.Validate(context.Background(), files[:1], dir); err != nil {
		t.Fatalf("finished result was lost on cancellation: %v", err)
	}
}

// Un fallo de memoria sigue siendo operativo aunque haya escrito salida.
func TestReviewOOMWithOutputMustNotBeCached(t *testing.T) {
	for _, during := range []bool{true, false} {
		name := "after-validation"
		if during {
			name = "during-validation"
		}
		t.Run(name, func(t *testing.T) {
			dir, files := poolFiles(t, 1)
			calls := 0
			healthy := fakeCLI(t, "", &calls)
			r := Runner{exec: func(ctx context.Context, args []string) (string, error) {
				log, err := healthy(ctx, args)
				if err != nil {
					return log, err
				}
				oom := "Exception in thread \"main\" java.lang.OutOfMemoryError: Java heap space\n"
				if during {
					log = strings.Replace(log, " 00:00.010\n", oom+" 00:00.010\n", 1)
				} else {
					log += oom
				}
				return "  Package Summary: [core]\n" + log, errors.New("exit status 1")
			}}
			c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), r)
			if err != nil {
				t.Fatal(err)
			}
			c.Env = "core"
			_, err = c.Validate(context.Background(), files, dir)
			if err == nil || c.Entries() != 0 {
				t.Fatalf("OOM was cached as a verdict: err=%v entries=%d entry=%+v", err, c.Entries(), c.anyEnv)
			}
		})
	}
}

// El agotamiento del disco tampoco es un defecto del recurso.
func TestReviewDiskFullMustNotBeCached(t *testing.T) {
	dir, files := poolFiles(t, 1)
	r := Runner{exec: func(context.Context, []string) (string, error) {
		return "  Package Summary: [core]\n  Validate " + files[0] + "\nException in thread \"main\" java.io.IOException: No space left on device\n", errors.New("exit status 1")
	}}
	c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), r)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "core"
	_, err = c.Validate(context.Background(), files, dir)
	if err == nil || c.Entries() != 0 {
		t.Fatalf("disk failure was cached: err=%v entries=%d entry=%+v", err, c.Entries(), c.anyEnv)
	}
}

// Ronda 2 del code review del 001c-2 (Codex 1 y Fable 1): una corrida que
// termina bien después de que otra canceló el contexto no debe hacer panic.
// Con 2 workers, porque con 1 la cancelación no alcanza a una corrida sana.
func TestReviewCancelAfterHealthyRunDoesNotPanic(t *testing.T) {
	dir, files := poolFiles(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	healthy := fakeCLI(t, "", &calls)
	var mu sync.Mutex
	r := Runner{Workers: 2, exec: func(ctx context.Context, args []string) (string, error) {
		if args[len(args)-1] == files[1] {
			cancel()
			return "", ctx.Err()
		}
		<-ctx.Done() // termina bien, pero después de la cancelación
		mu.Lock()
		defer mu.Unlock()
		log, err := healthy(context.Background(), args)
		return "  Package Summary: [core]\n" + log, err
	}}
	o, err := r.Validate(ctx, files, dir)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation, got %v", err)
	}
	if o.Covered[files[0]] || o.Failed[files[0]] == "" {
		t.Errorf("a run that finished after the cancellation must be left to resume: covered=%v failed=%v", o.Covered, o.Failed)
	}
}

// Ronda 2 (Codex 2): el nombre del archivo no es una señal operativa. Un
// recurso llamado como una excepción de E/S se juzga como cualquier otro.
func TestReviewFileNameIsNotOperational(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "java.io.IOException")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := writeFile(t, dir, "java.io.IOException.json", `{"resourceType":"Basic"}`)
	calls := 0
	r := Runner{exec: fakeCLI(t, "", &calls)}
	o, err := r.Validate(context.Background(), []string{f}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if o.Failed[f] != "" || !o.Covered[f] {
		t.Fatalf("file name taken as an operational failure: failed=%q covered=%v", o.Failed[f], o.Covered[f])
	}
}

// Ronda 2 (Fable 2): una excepción fatal durante el archivo se conserva aunque
// validator_cli haya escrito su salida.
func TestReviewAbortDuringFileWithOutputKeepsException(t *testing.T) {
	dir, files := poolFiles(t, 1)
	calls := 0
	healthy := fakeCLI(t, "", &calls)
	r := Runner{exec: func(ctx context.Context, args []string) (string, error) {
		log, err := healthy(ctx, args)
		if err != nil {
			return log, err
		}
		log = strings.Replace(log, " 00:00.010\n", "Exception in thread \"main\" java.lang.IllegalStateException: boom\n", 1)
		return "  Package Summary: [core]\n" + log, nil
	}}
	o, err := r.Validate(context.Background(), files, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(o.Exceptions[files[0]], "fatal: java.lang.IllegalStateException") {
		t.Fatalf("exceptions=%v covered=%v: the abort was lost", o.Exceptions, o.Covered)
	}
}

// Ronda 3 (Fable 3): una excepción anunciada sin su clase, con la salida
// escrita, tampoco deja al archivo juzgado limpio.
func TestReviewAnnouncedExceptionWithoutClassKeepsException(t *testing.T) {
	dir, files := poolFiles(t, 1)
	calls := 0
	healthy := fakeCLI(t, "", &calls)
	r := Runner{exec: func(ctx context.Context, args []string) (string, error) {
		log, err := healthy(ctx, args)
		if err != nil {
			return log, err
		}
		log = strings.Replace(log, " 00:00.010\n", abortInfra+"\nsomething went wrong\n", 1)
		return "  Package Summary: [core]\n" + log, nil
	}}
	o, err := r.Validate(context.Background(), files, dir)
	if err != nil {
		t.Fatal(err)
	}
	if o.Exceptions[files[0]] != "fatal: "+unknownException {
		t.Fatalf("exceptions=%v covered=%v: the announced exception was lost", o.Exceptions, o.Covered)
	}
}
