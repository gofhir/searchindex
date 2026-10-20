package hl7

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/gofhir/searchindex/internal/verdict"
)

// Class es la conformidad de una instancia según el validador de HL7 (ADR-004).
type Class string

const (
	ClassValid     Class = "valid"
	ClassInvalid   Class = "invalid"
	ClassNoVerdict Class = "no-verdict" // el validador lanzó una excepción al juzgarla
)

// Judgement: la conformidad y, aparte, si el juicio está incompleto porque
// algún issue es una divergencia declarada del validador.
type Judgement struct {
	Class      Class `json:"class"`
	Incomplete bool  `json:"incomplete"`
}

// Divergence es un defecto declarado del validador (ADR-004 §3): explica un
// issue por su message-id y un patrón anclado sobre el texto, o, con
// Exception, la excepción que abortó el juicio, por un patrón sobre su texto.
// Nunca suprime otro error ni da un veredicto.
type Divergence struct {
	MessageID string `json:"messageId"`
	// Exception: el patrón es sobre el texto de la excepción (sin message-id).
	Exception bool   `json:"exception,omitempty"`
	Pattern   string `json:"pattern"`
	Reason    string `json:"reason"`
	Repro     string `json:"repro"`
	Issue     string `json:"issue,omitempty"`
	// FHIRVersions: las versiones en que el repro la reproduce; solo en
	// ellas se aplica.
	FHIRVersions []string `json:"fhirVersions"`
	re           *regexp.Regexp
}

// CompileDivergences valida y compila las divergencias: cada una necesita
// motivo, reproducción y un patrón anclado.
func CompileDivergences(ds []Divergence) ([]Divergence, error) {
	out := make([]Divergence, 0, len(ds))
	for i, d := range ds {
		switch {
		case d.Reason == "" || d.Repro == "" || len(d.FHIRVersions) == 0:
			return nil, fmt.Errorf("divergence %d: reason, repro and fhirVersions are required", i)
		case !strings.HasPrefix(d.Pattern, "^") || !strings.HasSuffix(d.Pattern, "$"):
			return nil, fmt.Errorf("divergence %d: pattern %q must be anchored with ^ and $", i, d.Pattern)
		case d.Exception && d.MessageID != "":
			return nil, fmt.Errorf("divergence %d: an exception has no message id", i)
		}
		re, err := regexp.Compile(d.Pattern)
		if err != nil {
			return nil, fmt.Errorf("divergence %d: %w", i, err)
		}
		d.re = re
		out = append(out, d)
	}
	return out, nil
}

// ForVersion devuelve las divergencias que se aplican a una versión FHIR.
func ForVersion(ds []Divergence, fhirVersion string) []Divergence {
	var out []Divergence
	for _, d := range ds {
		if slices.Contains(d.FHIRVersions, fhirVersion) {
			out = append(out, d)
		}
	}
	return out
}

func (d Divergence) explains(i verdict.Issue) bool {
	return !d.Exception && d.MessageID == i.MessageID && d.re.MatchString(i.Text)
}

func (d Divergence) explainsException(exception string) bool {
	return d.Exception && d.re.MatchString(exception)
}

var errUnknownSeverity = errors.New("unknown issue severity")

// Judge clasifica una instancia por sus issues y la excepción que haya
// lanzado el validador (ADR-004 §1). Una severidad desconocida es un error de
// lectura, no un issue sin importancia.
func Judge(issues []verdict.Issue, exception string, ds []Divergence) (Judgement, error) {
	var j Judgement
	unexplained := 0
	for _, i := range issues {
		switch i.Severity {
		case "error", "fatal":
		case "warning", "information":
			continue
		default:
			return Judgement{}, fmt.Errorf("%w %q at %s", errUnknownSeverity, i.Severity, i.Location)
		}
		explained := false
		for _, d := range ds {
			if d.explains(i) {
				explained = true
				break
			}
		}
		if explained {
			j.Incomplete = true
		} else {
			unexplained++
		}
	}
	switch {
	case exception != "":
		// Una excepción deja el juicio sin veredicto aunque haya errores. Si
		// la explica una divergencia, el juicio queda además incompleto.
		explained := slices.ContainsFunc(ds, func(d Divergence) bool { return d.explainsException(exception) })
		return Judgement{Class: ClassNoVerdict, Incomplete: explained}, nil
	case unexplained > 0:
		j.Class = ClassInvalid
	default:
		j.Class = ClassValid
	}
	return j, nil
}

var (
	quoted = regexp.MustCompile(`'[^']*'|"[^"]*"`)
	digits = regexp.MustCompile(`[0-9]+`)
)

// Identity es la clase de un error en el archivo de veredictos: su
// message-id, o, si el validador no da uno, el texto con los valores entre
// comillas y los números reemplazados (plan 001c §3.4, hallazgo R2-C2).
func Identity(i verdict.Issue) string {
	if i.MessageID != "" {
		return i.MessageID
	}
	return "text:" + digits.ReplaceAllString(quoted.ReplaceAllString(i.Text, "_"), "_")
}
