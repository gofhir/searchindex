package hl7

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Header identifica el ambiente en que se juzgaron los veredictos de un
// archivo: el jar, los packages fijados y la versión FHIR (plan 001c §3.4).
type Header struct {
	Jar         string `json:"jar"`         // SHA-256 del validator_cli
	Env         string `json:"env"`         // hash de los packages fijados (EnvHash)
	FHIRVersion string `json:"fhirVersion"` // el -version de la corrida
	Packages    string `json:"packages"`    // el Package Summary que imprimió validator_cli
	// Policy: hash de las divergencias que se aplicaron (PolicyHash); otras
	// divergencias clasifican distinto (ronda 1 del code review, Codex 2).
	Policy string `json:"policy"`
	// Protocol: cómo se juzgó (Protocol); un veredicto de lote no vale
	// (ronda 2 del code review del 001c-2, Fable 3).
	Protocol string `json:"protocol"`
}

// Line es el veredicto versionado de una instancia generada.
type Line struct {
	Key  string `json:"key"`  // «<tipo>/<variante>», p. ej. «Patient/Patient_x1»
	Hash string `json:"hash"` // SHA-256 del JSON de la instancia
	Judgement
	// Errors: las identidades de sus errores (message-id, o el texto
	// normalizado si no hay), ordenadas y sin duplicados, cada una con sus
	// ubicaciones (plan 001d §3.2).
	Errors []ErrorAt `json:"errors,omitempty"`
}

// ErrorAt es una identidad de error y las ubicaciones, con índices, donde el
// validador la dio: la location de cada issue y sus also. La ruta sin
// índices se calcula solo para agrupar.
type ErrorAt struct {
	ID string   `json:"id"`
	At []string `json:"at"`
}

// mergeErrors junta las ubicaciones de una identidad repetida y ordena
// identidades y ubicaciones, sin duplicados.
func mergeErrors(es []ErrorAt) []ErrorAt {
	if len(es) == 0 {
		return nil
	}
	at := map[string][]string{}
	for _, e := range es {
		at[e.ID] = append(at[e.ID], e.At...)
	}
	out := make([]ErrorAt, 0, len(at))
	for id, locs := range at {
		locs = slices.Clone(locs)
		slices.Sort(locs)
		out = append(out, ErrorAt{ID: id, At: slices.Compact(locs)})
	}
	slices.SortFunc(out, func(a, b ErrorAt) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// WriteVerdicts escribe la cabecera y las líneas ordenadas por clave, con las
// identidades ordenadas y sin duplicados: el mismo contenido da los mismos
// bytes, y el diff se puede revisar.
func WriteVerdicts(path string, h Header, lines []Line) error {
	ls := slices.Clone(lines)
	for i := range ls {
		ls[i].Errors = mergeErrors(ls[i].Errors)
	}
	slices.SortFunc(ls, func(a, b Line) int { return strings.Compare(a.Key, b.Key) })
	for i := 1; i < len(ls); i++ {
		if ls[i].Key == ls[i-1].Key {
			return fmt.Errorf("duplicate key %s", ls[i].Key)
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(struct {
		Header Header `json:"header"`
	}{h}); err != nil {
		return err
	}
	for _, l := range ls {
		if err := enc.Encode(l); err != nil {
			return err
		}
	}
	return os.WriteFile(path, buf.Bytes(), 0o644) //nolint:gosec // G306: datos de test versionados
}

// ReadVerdicts lee un archivo de veredictos. Es estricto: sin cabecera, con
// claves repetidas o desordenadas, sin hash o con una clase desconocida,
// falla.
func ReadVerdicts(path string) (Header, map[string]Line, error) {
	f, err := os.Open(path) //nolint:gosec // G304: el archivo que nombra el test
	if err != nil {
		return Header{}, nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<24)
	var h Header
	lines := map[string]Line{}
	prev, n := "", 0
	for sc.Scan() {
		n++
		if n == 1 {
			var w struct {
				Header *Header `json:"header"`
			}
			if err := json.Unmarshal(sc.Bytes(), &w); err != nil || w.Header == nil || w.Header.Jar == "" || w.Header.Env == "" ||
				w.Header.FHIRVersion == "" || w.Header.Policy == "" || w.Header.Protocol == "" {
				return Header{}, nil, fmt.Errorf("%s: line 1 is not a header with jar, env, fhirVersion, policy and protocol", path)
			}
			h = *w.Header
			continue
		}
		var l Line
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&l); err != nil {
			return Header{}, nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		switch {
		case l.Key == "" || l.Hash == "":
			return Header{}, nil, fmt.Errorf("%s:%d: key and hash are required", path, n)
		case l.Class != ClassValid && l.Class != ClassInvalid && l.Class != ClassNoVerdict:
			return Header{}, nil, fmt.Errorf("%s:%d: unknown class %q", path, n, l.Class)
		case l.Key <= prev:
			return Header{}, nil, fmt.Errorf("%s:%d: key %s is repeated or out of order", path, n, l.Key)
		}
		if err := consistent(l); err != nil {
			return Header{}, nil, fmt.Errorf("%s:%d: %s: %w", path, n, l.Key, err)
		}
		prev = l.Key
		lines[l.Key] = l
	}
	if err := sc.Err(); err != nil {
		return Header{}, nil, err
	}
	if n == 0 {
		return Header{}, nil, errors.New(path + ": empty")
	}
	return h, lines, nil
}

// consistent: la clase de una línea concuerda con sus identidades (ronda 1
// del code review, Fable H2). Inválida si y solo si tiene un error que no
// explica una divergencia; incompleta si y solo si tiene alguna explicada; sin
// veredicto, sin identidades. Cada identidad tiene ubicaciones, y unas y otras
// van ordenadas y sin repetir.
func consistent(l Line) error {
	unexplained, div := 0, 0
	for i, e := range l.Errors {
		switch {
		case e.ID == "":
			return errors.New("an error with an empty identity")
		case i > 0 && e.ID <= l.Errors[i-1].ID:
			return fmt.Errorf("identity %s is repeated or out of order", e.ID)
		case len(e.At) == 0:
			return fmt.Errorf("%s has no location", e.ID)
		}
		for j := 1; j < len(e.At); j++ {
			if e.At[j] <= e.At[j-1] {
				return fmt.Errorf("the locations of %s are repeated or out of order", e.ID)
			}
		}
		if strings.HasPrefix(e.ID, divergencePrefix) {
			div++
		} else {
			unexplained++
		}
	}
	switch {
	// Sin veredicto, incomplete dice que una divergencia declarada explica la
	// excepción (ADR-004 §3); los errores no se registran.
	case l.Class == ClassNoVerdict && len(l.Errors) > 0:
		return errors.New("a no-verdict line has errors")
	case l.Class == ClassNoVerdict:
		return nil
	case (l.Class == ClassInvalid) != (unexplained > 0):
		return fmt.Errorf("class %s with %d unexplained errors", l.Class, unexplained)
	case l.Incomplete != (div > 0):
		return fmt.Errorf("incomplete=%v with %d errors explained by a divergence", l.Incomplete, div)
	}
	return nil
}
