// Copiado de go-fhir-mutator internal/hl7/cache.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

package hl7

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofhir/searchindex/internal/verdict"
)

// ErrNotRecorded is returned by a replay-only Cache for a file it has no outcome for.
var ErrNotRecorded = errors.New("no recorded HL7 outcome")

// Cache answers from recorded HL7 outcomes, keyed by the content of each file, and asks its
// Runner for the rest.
//
// An outcome depends on the file's content, the validator_cli build, the FHIR version and the
// packages in validator_cli's cache. A cache file belongs to one jar, version and validator_cli
// home (see CachePath), and within it each outcome is recorded with the package environment it
// was judged in: with Env set, only outcomes recorded in that environment are replayed, and the
// others are validated again. validator_cli installs packages on its own, so the same home can
// hold a different environment from one run to the next.
//
// Without a Runner the cache only replays: tests use one to run the pipeline on recorded HL7
// outcomes, without Java. With Env empty it replays outcomes of any environment.
type Cache struct {
	// Runner validates what the cache has no outcome for; nil replays only.
	Runner Validator
	// Env is the package environment outcomes must have been recorded in to be replayed: the
	// package summary of a probe run at the start of the run (see Runner.Probe).
	Env  string
	path string
	// Skipped counts lines of the cache file that could not be read: what an interrupted write
	// leaves. They are ignored, and their files validated again; they stay in the file, which is
	// only ever appended to, so they are counted on every open.
	Skipped int
	// Unscoped counts outcomes recorded without an environment (by an earlier version of this
	// tool). With Env set they are never replayed.
	Unscoped int
	foreign  int              // unreadable lines that do not start like an entry: not left by this cache
	entries  map[string]entry // by environment and key
	anyEnv   map[string]entry // by key, the last one recorded
}

type entry struct {
	Key       string          `json:"key"`
	Env       string          `json:"env,omitempty"` // the environment of the run that recorded it
	Errors    []verdict.Issue `json:"errors"`
	Exception string          `json:"exception,omitempty"`
	Packages  string          `json:"packages,omitempty"` // what validator_cli printed when it judged it
}

func envKey(env, key string) string { return env + "\x00" + key }

// CachePath is the cache file under dir for a jar (by its JarID), a FHIR version and the home
// validator_cli runs with ("" for the real home).
func CachePath(dir, jarID, version, home string) string {
	// Un home dentro de dir cuenta por su ruta relativa: la caché sigue
	// sirviendo si el checkout se mueve o se copia (hallazgo 1 de Fable, ronda
	// 1 del code review del 001d).
	// Los dos van a absolutos: los tests pasan dir relativo y home absoluto,
	// y filepath.Rel no relaciona esa mezcla.
	absDir, errDir := filepath.Abs(dir)
	absHome, errHome := filepath.Abs(home)
	if home != "" && errDir == nil && errHome == nil {
		if rel, err := filepath.Rel(absDir, absHome); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			home = rel
		}
	}
	h := sha256.Sum256([]byte(home))
	// Mejora del 001c-2: el protocolo va en el nombre (veredictos de lote fuera).
	return filepath.Join(dir, fmt.Sprintf("hl7-%s-%s-%s-%s.jsonl", jarID, version, hex.EncodeToString(h[:])[:8], Protocol))
}

// chunkSize: cuántos archivos se validan antes de registrarlos (mejora del
// 001c-2: un fallo pierde a lo sumo un tramo).
const chunkSize = 64

// JarID is the first 12 hex digits of the jar's SHA-256: which validator_cli build ran.
func JarID(jar string) (string, error) {
	f, err := os.Open(jar) //nolint:gosec // G304: the jar the caller named
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:12], nil
}

// OpenCache reads the cache file at path, if it exists. runner may be nil to replay only. It
// reads under a shared lock, so a line another run is still writing is never mistaken for a torn
// one. A line that does not parse is skipped and counted.
//
// The file is only ever appended to: rewriting it in place of concurrent writers loses their
// lines, which costs more than keeping a torn line.
func OpenCache(path string, runner Validator) (*Cache, error) {
	c := &Cache{Runner: runner, path: path, entries: map[string]entry{}, anyEnv: map[string]entry{}}
	f, err := os.Open(path) //nolint:gosec // G304: the cache file the caller named
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if err := lockShared(f); err != nil {
		return nil, err
	}
	defer func() { _ = unlock(f) }()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var e entry
			if json.Unmarshal(line, &e) != nil || e.Key == "" {
				c.Skipped++
				if !bytes.HasPrefix(bytes.TrimSpace(line), []byte(`{"key":"`)) {
					c.foreign++ // not even the start of an entry this cache writes
				}
			} else {
				c.entries[envKey(e.Env, e.Key)] = e
				c.anyEnv[e.Key] = e // file order: the last one recorded wins
				if e.Env == "" {
					c.Unscoped++
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Recorded returns what the cache recorded for a content hash in an environment: for reports on
// past runs (plan 001d C8), not for judging.
func (c *Cache) Recorded(env, key string) (issues []verdict.Issue, exception string, ok bool) {
	e, ok := c.entries[envKey(env, key)]
	return e.Errors, e.Exception, ok
}

// Entries is the number of outcomes the cache holds.
func (c *Cache) Entries() int { return len(c.entries) }

// Suspect reports whether the file looks like something other than a cache: several lines and
// none readable. One unreadable line alone is what an interrupted first write leaves, and the
// next record appends past it.
func (c *Cache) Suspect() bool { return c.foreign > 0 && len(c.entries) == 0 }

func (c *Cache) lookup(key string) (entry, bool) {
	if c.Env == "" {
		e, ok := c.anyEnv[key]
		return e, ok
	}
	e, ok := c.entries[envKey(c.Env, key)]
	// Mejora del 001c (Fable R2-3): sin el Package Summary con que se juzgó,
	// la entrada no se reproduce; se valida de nuevo.
	if ok && e.Packages == "" {
		return entry{}, false
	}
	return e, ok
}

// Validate returns the outcome of each file, running validator_cli only on files it has no
// outcome for in the current environment.
func (c *Cache) Validate(ctx context.Context, files []string, work string) (Outcome, error) {
	keys := make(map[string]string, len(files))
	hits := make(map[string]entry, len(files))
	var misses []string
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // G304: a file the pipeline wrote
		if err != nil {
			return Outcome{}, err
		}
		sum := sha256.Sum256(data)
		keys[f] = hex.EncodeToString(sum[:])
		if e, ok := c.lookup(keys[f]); ok {
			hits[f] = e
		} else {
			misses = append(misses, f)
		}
	}
	o := newOutcome()
	for f, e := range hits {
		if e.Errors != nil {
			o.Errors[f] = e.Errors
		}
		if e.Exception != "" {
			o.Exceptions[f] = e.Exception
		}
		o.Covered[f] = true
		o.note(f, e.Packages)
	}
	if len(misses) == 0 {
		return o, nil
	}
	if c.Runner == nil {
		return Outcome{}, fmt.Errorf("%s (%d files, first %s): %w", c.path, len(misses), misses[0], ErrNotRecorded)
	}
	// Mejora del 001c-2: se registra por tramos chicos a medida que terminan, y
	// un archivo cuya corrida falló (Failed) no se registra ni se da por
	// juzgado: Validate lo informa al final, y la corrida siguiente lo retoma.
	got := newOutcome()
	var failed []string
	for start := 0; start < len(misses); start += chunkSize {
		chunk := misses[start:min(start+chunkSize, len(misses))]
		part, runErr := c.Runner.Validate(ctx, chunk, work)
		var judged []string
		for _, f := range chunk {
			switch {
			case part.Failed[f] != "":
				failed = append(failed, filepath.Base(f)+": "+part.Failed[f])
			case !part.Covered[f] && part.Exceptions[f] == "":
				// A file the oracle gave no outcome for is not valid: it was not judged.
				// Con la corrida cancelada es lo esperado: se retoma después.
				if runErr == nil {
					return Outcome{}, fmt.Errorf("the oracle gave no outcome for %s", f)
				}
			default:
				judged = append(judged, f)
			}
		}
		if err := c.record(judged, keys, part); err != nil {
			return Outcome{}, err
		}
		// Lo terminado ya quedó registrado; recién ahora se propaga la
		// cancelación (Codex 3 de la ronda 1 del code review del 001c-2).
		if runErr != nil {
			return Outcome{}, runErr
		}
		got.merge(part)
	}
	if len(failed) > 0 {
		return Outcome{}, fmt.Errorf("%d runs failed and were not recorded (rerun to resume): %s", len(failed), strings.Join(failed[:min(5, len(failed))], "; "))
	}
	// What was just validated is answered from the validation itself.
	for _, f := range misses {
		if is := got.Errors[f]; is != nil {
			o.Errors[f] = is
		}
		if e := got.Exceptions[f]; e != "" {
			o.Exceptions[f] = e
		}
		o.Covered[f] = got.Covered[f]
		o.note(f, got.FilePackages[f])
	}
	return o, nil
}

// record appends the outcomes of files to the cache file, under the current environment. It
// holds an exclusive lock on the file while it writes, so concurrent runs do not interleave
// lines, and starts on a fresh line if an earlier write was cut short.
func (c *Cache) record(files []string, keys map[string]string, got Outcome) error {
	var buf bytes.Buffer
	var recorded []entry
	for _, file := range files {
		// Outcomes are filed and looked up under one key, the run's environment (c.Env, from
		// the probe), so that what this run records the next one in the same environment finds.
		// The summary validator_cli printed for the batch is kept as information (Packages).
		// Without an environment nothing is cached: an unscoped line would later read as
		// written by an earlier version.
		if c.Env == "" {
			continue
		}
		e := entry{
			Key: keys[file], Env: c.Env, Errors: got.Errors[file],
			Exception: got.Exceptions[file], Packages: got.FilePackages[file],
		}
		if e.Errors == nil {
			e.Errors = []verdict.Issue{} // recorded as validated with no error, not as missing
		}
		data, err := json.Marshal(e)
		if err != nil {
			return err
		}
		buf.Write(data)
		buf.WriteByte('\n')
		recorded = append(recorded, e)
	}
	if len(recorded) == 0 {
		return nil
	}
	err := c.withLock(os.O_CREATE|os.O_RDWR|os.O_APPEND, func(f *os.File) error {
		if torn, err := endsMidLine(f); err != nil {
			return err
		} else if torn {
			if _, err := f.Write([]byte("\n")); err != nil {
				return err
			}
		}
		_, err := f.Write(buf.Bytes())
		return err
	})
	if err != nil {
		return err // memory keeps claiming nothing the file does not hold
	}
	for _, e := range recorded {
		c.entries[envKey(e.Env, e.Key)] = e
		c.anyEnv[e.Key] = e
	}
	return nil
}

// withLock opens the cache file, holds an exclusive lock on it while fn runs, then releases the
// lock and closes the file.
func (c *Cache) withLock(flag int, fn func(*os.File) error) error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(c.path, flag, 0o644) //nolint:gosec // G302: a cache, not a secret
	if err != nil {
		return err
	}
	if err := lock(f); err != nil {
		_ = f.Close()
		return err
	}
	ferr := fn(f)
	uerr := unlock(f)
	cerr := f.Close()
	return errors.Join(ferr, uerr, cerr)
}

// endsMidLine reports whether the file's last byte is not a newline.
func endsMidLine(f *os.File) (bool, error) {
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return false, err
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, info.Size()-1); err != nil {
		return false, err
	}
	return last[0] != '\n', nil
}
