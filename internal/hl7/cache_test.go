// Copiado de go-fhir-mutator internal/hl7/cache_test.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

package hl7

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gofhir/searchindex/internal/verdict"
)

func TestCachePathSeparatesEnvironments(t *testing.T) {
	a := CachePath("/c", "7c676c0e9d31", "4.0.1", "/home/a")
	b := CachePath("/c", "7c676c0e9d31", "4.0.1", "/home/b")
	real := CachePath("/c", "7c676c0e9d31", "4.0.1", "")
	if a == b || a == real || b == real {
		t.Fatalf("outcomes recorded under different validator_cli homes share a file: %s %s %s", a, b, real)
	}
	if a != CachePath("/c", "7c676c0e9d31", "4.0.1", "/home/a") {
		t.Fatal("CachePath is not stable")
	}
}

// TestCachePathFollowsAMovedCheckout: a home inside the cache directory names the file by its
// relative path, so a moved or copied checkout finds its cache; a home outside keeps its own.
func TestCachePathFollowsAMovedCheckout(t *testing.T) {
	a := CachePath("/repo-a/.cache/hl7", "7c676c0e9d31", "4.0.1", "/repo-a/.cache/hl7/home")
	b := CachePath("/repo-b/.cache/hl7", "7c676c0e9d31", "4.0.1", "/repo-b/.cache/hl7/home")
	if filepath.Base(a) != filepath.Base(b) {
		t.Errorf("the same home in two checkouts names different files: %s %s", a, b)
	}
	// Como lo llaman los tests del paquete raíz: dir relativo, home absoluto.
	abs, err := filepath.Abs(filepath.Join(".cache", "hl7", "home"))
	if err != nil {
		t.Fatal(err)
	}
	if mixed := CachePath(filepath.Join(".cache", "hl7"), "7c676c0e9d31", "4.0.1", abs); filepath.Base(mixed) != filepath.Base(a) {
		t.Errorf("a relative cache directory with an absolute home names %s, want %s", filepath.Base(mixed), filepath.Base(a))
	}
	out := CachePath("/repo-a/.cache/hl7", "7c676c0e9d31", "4.0.1", "/repo-a/.cache/home")
	if filepath.Base(out) == filepath.Base(a) {
		t.Errorf("a home outside the cache directory shares the file of one inside: %s", out)
	}
}

// writeFile writes a resource and returns its path.
func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func seeded(t *testing.T, dir string) (*Cache, string) {
	t.Helper()
	path := filepath.Join(dir, "cache.jsonl")
	c, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "pkgs-1"
	file := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	got := newOutcome()
	got.Errors[file] = []verdict.Issue{{Location: "Basic", Code: "required"}}
	got.note(file, "pkgs-1")
	if err := c.record([]string{file}, map[string]string{file: "key-a"}, got); err != nil {
		t.Fatal(err)
	}
	return c, path
}

// A write cut short (Ctrl-C, a crash) must not stop every later run.
func TestCacheSurvivesATornLine(t *testing.T) {
	dir := t.TempDir()
	_, path := seeded(t, dir)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"key":"key-b","errors":[{"loc`); err != nil { // no newline: cut short
		t.Fatal(err)
	}
	_ = f.Close()

	c, err := OpenCache(path, nil)
	if err != nil {
		t.Fatalf("a torn line made the cache unreadable: %v", err)
	}
	if c.Skipped != 1 || len(c.anyEnv) != 1 {
		t.Fatalf("skipped %d, entries %d; want the torn line skipped and the good one kept", c.Skipped, len(c.entries))
	}

	// The next record starts on a fresh line, so neither its line nor the torn one is lost twice.
	c.Env = "pkgs-1"
	file := writeFile(t, dir, "c.json", `{"resourceType":"Flag"}`)
	got := newOutcome()
	got.note(file, "pkgs-1")
	if err := c.record([]string{file}, map[string]string{file: "key-c"}, got); err != nil {
		t.Fatal(err)
	}
	again, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.anyEnv["key-c"]; !ok || again.Skipped != 1 {
		t.Fatalf("after recording past a torn line: entries %v, skipped %d", keysOf(again.anyEnv), again.Skipped)
	}
}

func keysOf(m map[string]entry) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// contentKey is the key Validate looks a file up by.
func contentKey(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// validator_cli can install a package between batches: each outcome keeps the summary of its own
// batch, so a replay still shows both and the report can warn.
func TestCacheRecordsEachFilesPackages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.jsonl")
	c, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "probe"
	a := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	b := writeFile(t, dir, "b.json", `{"resourceType":"Flag"}`)
	got := newOutcome()
	got.note(a, "batch-1")
	got.note(b, "batch-2")
	if err := c.record([]string{a, b}, map[string]string{a: contentKey(t, a), b: contentKey(t, b)}, got); err != nil {
		t.Fatal(err)
	}
	replay, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	o, err := replay.Validate(context.Background(), []string{a, b}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Packages) != 2 || o.FilePackages[a] != "batch-1" || o.FilePackages[b] != "batch-2" {
		t.Fatalf("packages = %v, per file %v; want each file's own batch", o.Packages, o.FilePackages)
	}
}

func TestReplayOnlyCacheRefusesUnrecorded(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), nil)
	if err != nil {
		t.Fatal(err)
	}
	f := writeFile(t, dir, "x.json", `{"resourceType":"Basic"}`)
	_, err = c.Validate(context.Background(), []string{f}, dir)
	if !errors.Is(err, ErrNotRecorded) || !strings.Contains(err.Error(), "x.json") {
		t.Fatalf("err = %v, want ErrNotRecorded naming the file", err)
	}
}

// An outcome recorded in one package environment is not replayed in another, even under the same
// validator_cli home.
func TestCacheReplaysOnlyItsEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.jsonl")
	file := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)

	rec, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec.Env = "terminology#7.4.0"
	got := newOutcome()
	got.Errors[file] = []verdict.Issue{{Location: "Basic", Code: "required"}}
	// Mejora del 001c (R2-3): una entrada sin Package Summary no se reproduce;
	// las reales siempre lo traen (0 de 5.270 sin él en la caché del 001c).
	got.FilePackages[file] = "terminology#7.4.0"
	if err := rec.record([]string{file}, map[string]string{file: contentKey(t, file)}, got); err != nil {
		t.Fatal(err)
	}

	for env, want := range map[string]bool{"terminology#7.4.0": true, "terminology#7.5.0": false, "": true} {
		c, err := OpenCache(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.Env = env
		_, err = c.Validate(context.Background(), []string{file}, dir)
		switch {
		case want && err != nil:
			t.Errorf("env %q: %v, want the recorded outcome replayed", env, err)
		case !want && !errors.Is(err, ErrNotRecorded):
			t.Errorf("env %q: err %v, want the outcome of another environment refused", env, err)
		}
	}
}

// Concurrent runs append to one cache file: no outcome may be lost, and no reader sees a line
// that does not parse.
//
// This guards the append and read logic, not the locks: on local filesystems (APFS, ext4) a single
// O_APPEND write is never seen half-done, and the test passes with the locks removed (checked by
// hand on 2026-10-16, with 2 MB lines). The locks stay for filesystems that do not give that
// guarantee, such as network ones; POSIX does not promise it.
func TestCacheUnderConcurrentWritersAndReaders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.jsonl")
	const writers, perWriter = 8, 15
	big := make([]verdict.Issue, 200)
	for i := range big {
		big[i] = verdict.Issue{Location: "Basic.code", Code: "value", Text: strings.Repeat("x", 80)}
	}
	var wg sync.WaitGroup
	errs := make(chan error, writers+1)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := OpenCache(path, &Runner{})
			if err != nil {
				errs <- err
				return
			}
			c.Env = "env"
			for i := range perWriter {
				file := fmt.Sprintf("/w%d/f%d.json", w, i)
				got := newOutcome()
				got.Errors[file] = big
				got.note(file, "env")
				if err := c.record([]string{file}, map[string]string{file: fmt.Sprintf("k-%d-%d", w, i)}, got); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		defer close(errs)
		for {
			select {
			case <-done:
				return
			default:
			}
			c, err := OpenCache(path, nil)
			if err != nil {
				errs <- err
				return
			}
			if c.Skipped > 0 {
				errs <- fmt.Errorf("a reader saw %d lines that do not parse", c.Skipped)
				return
			}
		}
	}()
	wg.Wait()
	close(done)
	for err := range errs {
		t.Fatal(err)
	}
	final, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if final.Entries() != writers*perWriter || final.Skipped != 0 {
		t.Fatalf("%d entries, %d skipped; want %d and 0", final.Entries(), final.Skipped, writers*perWriter)
	}
}

// Outcomes are filed and looked up under one key, the run's environment (from the probe), so the
// next run in the same environment finds them; the batch's own summary is kept as information.
func TestCacheFilesOutcomesUnderTheRunEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.jsonl")
	file := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	c, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "probe-env"
	got := newOutcome()
	got.Covered[file] = true
	got.note(file, "batch-env") // a package was installed after the probe
	if err := c.record([]string{file}, map[string]string{file: contentKey(t, file)}, got); err != nil {
		t.Fatal(err)
	}
	for env, want := range map[string]bool{"probe-env": true, "batch-env": false} {
		r, err := OpenCache(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Env = env
		o, err := r.Validate(context.Background(), []string{file}, dir)
		if want != (err == nil) {
			t.Errorf("env %q: err %v, want replayed=%v", env, err, want)
		}
		if err == nil && o.FilePackages[file] != "batch-env" {
			t.Errorf("packages %q, want the batch's summary kept", o.FilePackages[file])
		}
	}
}

// fakeRunner answers validations with a fixed outcome per file, and the environment it prints.
type fakeRunner struct {
	env    string
	errors map[string][]verdict.Issue
	omit   string // a file it gives no outcome for
	failOn int    // the call that fails, from 1; 0 for none
	calls  int
}

func (f *fakeRunner) Validate(_ context.Context, files []string, _ string) (Outcome, error) {
	f.calls++
	if f.calls == f.failOn {
		return Outcome{}, errors.New("timed out")
	}
	o := newOutcome()
	for _, file := range files {
		if file == f.omit {
			continue
		}
		if is := f.errors[file]; is != nil {
			o.Errors[file] = is
		}
		o.Covered[file] = true
		o.note(file, f.env)
	}
	return o, nil
}

// A file the oracle gives no outcome for is an error, not a file without errors.
func TestCacheRefusesAFileTheOracleDidNotJudge(t *testing.T) {
	dir := t.TempDir()
	a := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	b := writeFile(t, dir, "b.json", `{"resourceType":"Flag"}`)
	c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), &fakeRunner{env: "env", omit: b})
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "env"
	if _, err := c.Validate(context.Background(), []string{a, b}, dir); err == nil || !strings.Contains(err.Error(), "b.json") {
		t.Fatalf("err = %v, want one naming the unjudged file", err)
	}
	if c.Entries() != 0 {
		t.Fatalf("%d entries recorded from a validation that left a file out", c.Entries())
	}
}

// validator_cli installs a package after the probe: the batch prints another environment than
// c.Env. The errors it reported must still reach the caller.
func TestCacheReturnsWhatItJustValidatedUnderAnotherEnvironment(t *testing.T) {
	dir := t.TempDir()
	file := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "probe-env"
	c.Runner = &fakeRunner{env: "batch-env", errors: map[string][]verdict.Issue{file: {{Location: "Basic.code", Code: "required"}}}}
	o, err := c.Validate(context.Background(), []string{file}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Errors[file]) != 1 {
		t.Fatalf("errors = %v: the outcome HL7 just gave was lost, and the file reads as valid", o.Errors[file])
	}
}

// One torn line alone is an interrupted first write, not a wrong file.
func TestCacheSuspect(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) *Cache {
		p := filepath.Join(dir, "c.jsonl")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := OpenCache(p, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := write(`{"key":"a","err`); c.Suspect() {
		t.Error("a single torn line was taken for a wrong file: no later run could ever append past it")
	}
	if c := write("{\"key\":\"a\",\"err\n{\"key\":\"b\",\"er"); c.Suspect() {
		t.Error("two interrupted writes of this cache were taken for a wrong file")
	}
	if c := write("not json\nnot json either\n"); !c.Suspect() {
		t.Error("several unreadable lines and no entry were not suspect")
	}
}

// A failed write leaves memory claiming nothing the file does not hold.
func TestCacheRecordFailureLeavesNoPhantomEntries(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.path = filepath.Join(blocker, "cache.jsonl") // its directory is a file: the write must fail
	c.Env = "env"
	file := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	got := newOutcome()
	got.note(file, "env")
	if err := c.record([]string{file}, map[string]string{file: "k"}, got); err == nil {
		t.Fatal("record into an impossible path succeeded")
	}
	if c.Entries() != 0 {
		t.Fatalf("%d entries in memory after a failed write", c.Entries())
	}
}

// Without any environment an outcome is returned but not cached, rather than cached unscoped.
func TestCacheDoesNotRecordUnscopedOutcomes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.jsonl")
	file := writeFile(t, dir, "a.json", `{"resourceType":"Basic"}`)
	c, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.Runner = &fakeRunner{env: ""}
	if _, err := c.Validate(context.Background(), []string{file}, dir); err != nil {
		t.Fatal(err)
	}
	again, err := OpenCache(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if again.Unscoped != 0 || again.Entries() != 0 {
		t.Fatalf("unscoped %d, entries %d: an outcome without an environment was cached", again.Unscoped, again.Entries())
	}
}

// Each batch is recorded as it ends: a later batch that fails keeps the finished ones.
// Mejora del 001c-2: los tramos de la caché son de chunkSize archivos.
func TestCacheKeepsFinishedBatches(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for i := range chunkSize + 1 {
		files = append(files, writeFile(t, dir, fmt.Sprintf("f%04d.json", i), fmt.Sprintf(`{"resourceType":"Basic","id":"b%d"}`, i)))
	}
	c, err := OpenCache(filepath.Join(dir, "cache.jsonl"), &fakeRunner{env: "env", failOn: 2})
	if err != nil {
		t.Fatal(err)
	}
	c.Env = "env"
	if _, err := c.Validate(context.Background(), files, dir); err == nil {
		t.Fatal("the second batch failed, and Validate did not say so")
	}
	if c.Entries() != chunkSize {
		t.Fatalf("%d entries recorded, want the %d of the first batch", c.Entries(), chunkSize)
	}
}

// Mejora del 001c (ronda 2 del code review, Fable R2-3): una entrada sin el
// Package Summary con que se juzgó no se reproduce; se valida de nuevo.
func TestCacheRevalidatesEntriesWithoutPackages(t *testing.T) {
	c := &Cache{Env: "env", entries: map[string]entry{}, anyEnv: map[string]entry{}}
	c.entries[envKey("env", "k1")] = entry{Key: "k1", Env: "env"}
	c.entries[envKey("env", "k2")] = entry{Key: "k2", Env: "env", Packages: "env"}
	if _, ok := c.lookup("k1"); ok {
		t.Error("an entry without packages was replayed")
	}
	if _, ok := c.lookup("k2"); !ok {
		t.Error("a complete entry was not replayed")
	}
}

// TestCacheRecordedIsScopedToItsEnvironment: Recorded devuelve lo que la
// caché guardó para un contenido en un ambiente dado, y nada en otro (C8 del
// plan 001d lee con él la corrida base).
func TestCacheRecordedIsScopedToItsEnvironment(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.jsonl")
	body := `{"key":"k1","env":"A","errors":[{"location":"X.y","messageId":"M","severity":"error","text":"t"}],"packages":"A"}` + "\n" +
		`{"key":"k2","env":"B","errors":[],"exception":"fatal: x","packages":"B"}` + "\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := OpenCache(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	issues, exc, ok := c.Recorded("A", "k1")
	if !ok || exc != "" || len(issues) != 1 || issues[0].MessageID != "M" || issues[0].Location != "X.y" {
		t.Errorf("k1 in A: %v %q %v", issues, exc, ok)
	}
	if _, _, ok := c.Recorded("B", "k1"); ok {
		t.Error("k1 was recorded in A, not in B")
	}
	if _, exc, ok := c.Recorded("B", "k2"); !ok || exc != "fatal: x" {
		t.Errorf("k2 in B: exception %q, %v", exc, ok)
	}
}
