// Package verdict: los issues que reporta el validador de HL7 y la
// normalización de sus ubicaciones.
//
// Copiado de go-fhir-mutator internal/verdict (commit f39eafa): de verdict.go,
// solo Issue, IsError y Errors; location.go entero. El resto de verdict.go es
// propio de la mutación y no se copia (plan 001c §3.1). Los comentarios en
// inglés son los del origen y se conservan para comparar con él.
package verdict

type Issue struct {
	Location string `json:"location"`
	// Raw: la ubicación tal como la dio el validador, antes de normalizarla
	// (mejora del 001c, plan §3.1).
	Raw string `json:"raw,omitempty"`
	// Also are the issue's other locations, when the validator gave several: it may name the
	// element it is about second. It is one issue, placed if any of its locations is.
	Also      []string `json:"also,omitempty"`
	Code      string   `json:"code,omitempty"`      // IssueType, e.g. "required"
	MessageID string   `json:"messageId,omitempty"` // the validator's own message id, when it gives one
	// Severity is "error", "fatal" or "warning". Empty counts as an error.
	Severity string `json:"severity,omitempty"`
	Text     string `json:"text"`
}

// IsError reports whether the issue is an error (or fatal), not a warning.
func (i Issue) IsError() bool { return i.Severity != "warning" && i.Severity != "information" }

// Errors returns the issues that are errors.
func Errors(is []Issue) []Issue {
	var out []Issue
	for _, i := range is {
		if i.IsError() {
			out = append(out, i)
		}
	}
	return out
}
