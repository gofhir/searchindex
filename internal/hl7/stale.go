package hl7

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
)

// Stale compara un archivo de veredictos con el ambiente fijado (want) y con
// la población actual (clave → hash del contenido). Devuelve lo que no
// coincide, ordenado; vacío si está al día. El Package Summary de la
// cabecera se verifica aparte, con CheckSummary.
func Stale(want, h Header, lines map[string]Line, current map[string]string) []string {
	var out []string
	if h.Jar != want.Jar || h.Env != want.Env || h.FHIRVersion != want.FHIRVersion || h.Policy != want.Policy || h.Protocol != want.Protocol {
		out = append(out, fmt.Sprintf("header %+v does not match the pinned environment %+v", h, want))
	}
	for k, hash := range current {
		l, ok := lines[k]
		switch {
		case !ok:
			out = append(out, k+" (no verdict)")
		case l.Hash != hash:
			out = append(out, k+" (changed)")
		}
	}
	for k := range lines {
		if _, ok := current[k]; !ok {
			out = append(out, k+" (no longer generated)")
		}
	}
	sort.Strings(out)
	return out
}

// Keyed es una instancia de la población: su clave, el archivo que se validó
// y el hash de su contenido.
type Keyed struct {
	Key, File, Hash string
}

// Lines arma una línea por instancia desde la salida del validador. Una
// instancia sin salida ni excepción, o juzgada con otro Package Summary que
// el de la sonda (summary), es un error: nunca se omite.
func Lines(in []Keyed, o Outcome, ds []Divergence, summary string) ([]Line, error) {
	lines := make([]Line, 0, len(in))
	for _, k := range in {
		f := filepath.Clean(k.File)
		exc := o.Exceptions[f]
		if exc == "" && !o.Covered[f] {
			return nil, fmt.Errorf("%s: validator_cli gave neither an outcome nor an exception", k.Key)
		}
		// Cada archivo se juzgó en el ambiente de la sonda, no en otro (Codex 3).
		if got := o.FilePackages[f]; got != summary {
			return nil, fmt.Errorf("%s: judged with packages %q, the probe saw %q", k.Key, got, summary)
		}
		j, err := Judge(o.Errors[f], exc, ds)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k.Key, err)
		}
		l := Line{Key: k.Key, Hash: k.Hash, Judgement: j}
		if j.Class != ClassNoVerdict {
			for _, i := range o.Errors[f] {
				// Un error que explica una divergencia se distingue del mismo
				// message-id sin ella (rng-2 con y sin el NPE; hallazgo R2-C2).
				id := Identity(i)
				if slices.ContainsFunc(ds, func(d Divergence) bool { return d.explains(i) }) {
					id = divergencePrefix + id
				}
				l.Errors = append(l.Errors, ErrorAt{ID: id, At: append([]string{i.Location}, i.Also...)})
			}
			l.Errors = mergeErrors(l.Errors)
		}
		lines = append(lines, l)
	}
	return lines, nil
}

// PolicyHash identifica las divergencias que clasifican una versión: su
// message-id, si es de excepción, su patrón y sus versiones, en el orden del
// archivo.
func PolicyHash(ds []Divergence) string {
	h := sha256.New()
	for _, d := range ds {
		fmt.Fprintf(h, "%s\x00%t\x00%s\x00%v\n", d.MessageID, d.Exception, d.Pattern, d.FHIRVersions)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// divergencePrefix marca la identidad de un error que explica una divergencia.
const divergencePrefix = "divergence:"
