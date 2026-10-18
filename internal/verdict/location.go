// Copiado de go-fhir-mutator internal/verdict/location.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

package verdict

import (
	"regexp"
	"strings"
)

// The location rewriting follows go-validator's internal/tools/hl7diff (location.go), which
// settled these forms against the HL7 validator on its corpus.

var (
	hl7Comment    = regexp.MustCompile(`/\*.*?\*/`)
	hl7OfType     = regexp.MustCompile(`\.ofType\((?:FHIR\.)?([A-Za-z][A-Za-z0-9]*)\)`)
	hl7URLFilter  = regexp.MustCompile(`\[url='[^']*'\]`)
	goSliceName   = regexp.MustCompile(`:[^.\[\]]+`)
	goPrimitiveEl = regexp.MustCompile(`\._([A-Za-z])`)
)

// NormalizeHL7 rewrites an HL7 validator location into instance-path syntax:
//
//	Bundle.entry[1].resource/*MeasureReport/x*/.extension[0] -> Bundle.entry[1].resource.extension[0]
//	Observation.value.ofType(Quantity)                       -> Observation.valueQuantity
//	Patient.extension[0].extension[1][url='c']               -> Patient.extension[0].extension[1]
func NormalizeHL7(loc string) string {
	loc = hl7Comment.ReplaceAllString(loc, "")
	loc = hl7URLFilter.ReplaceAllString(loc, "")
	loc = hl7OfType.ReplaceAllStringFunc(loc, func(m string) string {
		t := hl7OfType.FindStringSubmatch(m)[1]
		return strings.ToUpper(t[:1]) + t[1:]
	})
	return strings.TrimSpace(loc)
}

// ComparableGo turns a gofhir location into the form HL7 locations are compared with: slice names
// dropped, and a primitive's "_element" key written as the element.
func ComparableGo(loc string) string {
	loc = goSliceName.ReplaceAllString(strings.TrimSpace(loc), "")
	return goPrimitiveEl.ReplaceAllString(loc, ".$1")
}

// Near reports whether two locations name the same element or one is the other's immediate
// parent: where an error about one element may be reported by a validator that reports on the
// element or on what lacks it. The resource root is no one's near parent (an error on the
// resource would otherwise stand for every error below it), and indices must match except where
// Same allows.
func Near(a, b string) bool {
	if Same(a, b) {
		return true
	}
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	if len(as) > len(bs) {
		as, bs = bs, as
	}
	if len(bs)-len(as) != 1 || len(as) < 2 {
		return false
	}
	for i := range as {
		if !sameSegment(as[i], bs[i], false) {
			return false
		}
	}
	return true
}

// Same reports whether two locations name the same element, segment by segment: a choice and its
// typed name are the same, and so are a list and its item in the last segment only ("precision"
// and "precision[0]": HL7 reports a bad item of a list of primitives on the list). Anywhere else
// an index-less segment is not a wildcard for the items of its list.
func Same(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if !sameSegment(as[i], bs[i], i == len(as)-1) {
			return false
		}
	}
	return true
}

// sameSegment compares two segments; last allows a list to stand for its item.
func sameSegment(a, b string, last bool) bool {
	if a == b || choiceOf(a, b) || choiceOf(b, a) {
		return true
	}
	if !last {
		return false
	}
	an, ai := splitIndex(a)
	bn, bi := splitIndex(b)
	return an == bn && (ai == "" || bi == "")
}

// splitIndex splits "name[3]" into "name" and "[3]".
func splitIndex(seg string) (name, index string) {
	if i := strings.Index(seg, "["); i > 0 && strings.HasSuffix(seg, "]") && seg[i:] != "[x]" {
		return seg[:i], seg[i:]
	}
	return seg, ""
}

// choiceOf reports whether h names a choice element ("value[x]") that g names with its type
// ("valueQuantity").
func choiceOf(h, g string) bool {
	base, ok := strings.CutSuffix(h, "[x]")
	if !ok || len(g) <= len(base) || !strings.HasPrefix(g, base) {
		return false
	}
	c := g[len(base)]
	return c >= 'A' && c <= 'Z'
}
