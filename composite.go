package searchindex

import (
	"fmt"
	"slices"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"
)

// Composites (R4 search.html §3.1.1.4.17, R5 §3.2.1.5.16; plan 004): una
// entrada por elemento de la expresión del composite, con los valores de cada
// componente en ese elemento. Cada componente se lee con la regla de la
// ADR-001 del tipo de su SearchParameter (component.definition): un composite
// no tiene reglas propias.

// focusVariable guarda el elemento sobre el que se evalúa cada componente.
// fhirpath no expone cómo evaluar con las opciones (modelo, límites,
// resolvedor) sobre un elemento como foco, así que el componente se evalúa
// como %foco.select(expresión): select evalúa su argumento con $this = el
// elemento, y %resource sigue siendo el recurso (plan 004 §4, decisión del
// usuario).
const focusVariable = "searchindexFocus"

// compositeDef es un composite con sus componentes resueltos.
type compositeDef struct {
	components []SearchParameter // la definición de cada componente, en orden
	reason     string            // no vacío: el composite no se puede extraer
}

// componentTypes son los tipos de componente que tienen regla: los de los
// parámetros simples. Un special o un composite como componente no la tiene.
var componentTypes = map[string]bool{
	paramToken: true, paramString: true, paramURI: true, paramReference: true,
	paramDate: true, paramNumber: true, paramQuantity: true,
}

// resolveComposite resuelve cada component.definition como canonical. Sin la
// definición no se sabe cómo se busca el valor, y no se infiere del elemento
// (plan 004, D1).
func (x *Extractor) resolveComposite(sp SearchParameter) compositeDef {
	def := compositeDef{components: make([]SearchParameter, len(sp.Components))}
	if len(sp.Components) == 0 {
		def.reason = "composite without components"
		return def
	}
	for i, c := range sp.Components {
		csp, ok := x.defs.SearchParameterByURL(c.Definition)
		switch {
		case !ok:
			def.reason = fmt.Sprintf("composite component %d: definition not found: %s", i+1, c.Definition)
		case !componentTypes[csp.Type]:
			def.reason = fmt.Sprintf("composite component %d: type %s not supported: %s", i+1, csp.Type, c.Definition)
		}
		if def.reason != "" {
			return def
		}
		def.components[i] = csp
	}
	return def
}

// checkComposites revisa al crear el Extractor todos los composites de las
// definiciones, para que Unsupported los muestre antes de extraer (plan 004
// §3, 12).
func (x *Extractor) checkComposites() {
	x.composites = map[string]compositeDef{}
	for _, sp := range x.defs.AllSearchParameters() {
		if sp.Type != paramComposite {
			continue
		}
		def := x.resolveComposite(sp)
		x.composites[sp.URL] = def
		if def.reason != "" {
			x.unsupport(sp, "", def.reason)
		}
	}
}

func (x *Extractor) composite(doc *fhirpath.Document, sp SearchParameter, loc *time.Location, res *Result) {
	def, ok := x.composites[sp.URL]
	if !ok {
		// Una definición que AllSearchParameters no lista.
		def = x.resolveComposite(sp)
		if def.reason != "" {
			x.unsupport(sp, "", def.reason)
		}
	}
	if def.reason != "" {
		return
	}
	exprs := make([]*fhirpath.Expression, len(sp.Components))
	for i, c := range sp.Components {
		expr, err := x.cache.Get("%" + focusVariable + ".select(" + c.Expression + ")")
		if err != nil {
			x.unsupport(sp, "", fmt.Sprintf("composite component %d: expression does not compile: %v", i+1, err))
			return
		}
		exprs[i] = expr
	}
	col, ok := x.evaluate(doc, sp, res)
	if !ok {
		return
	}
	// Las entradas y advertencias del recurso se agregan al final: un error en
	// un componente deja el composite sin entradas, no a medias (plan 004 §3, 6).
	var entries []Composite
	var warnings []Warning
	warn := func(expr, reason, value string) {
		warnings = append(warnings, Warning{Param: sp.Code, Expression: expr, Reason: reason, Value: value})
	}
	opts := slices.Clip(x.opts)
	for _, el := range col {
		if el.Type() == typeUnresolved {
			warn(sp.Expression, "the model did not resolve the value type ("+typeUnresolved+")", rawValue(el))
			continue
		}
		components := make([][]Value, len(exprs))
		elOpts := append(opts, fhirpath.WithVariable(focusVariable, types.Collection{el}))
		for i, expr := range exprs {
			c := sp.Components[i]
			vals, err := doc.EvaluateWithOptions(expr, elOpts...)
			if err != nil {
				// Sin entradas, pero las advertencias de los valores ya leídos
				// quedan (plan 004 §6.1, R1-6).
				res.Warnings = append(res.Warnings, warnings...)
				res.Warnings = append(res.Warnings, Warning{Param: sp.Code, Expression: c.Expression,
					Reason: fmt.Sprintf("composite component %d: evaluation error: %v", i+1, err)})
				return
			}
			add := func(v Value) { components[i] = append(components[i], v) }
			sink := valueSink{
				token:     func(t Token) { add(Value{Token: &t}) },
				str:       func(s String) { add(Value{String: &s}) },
				uri:       func(u string) { add(Value{URI: &u}) },
				reference: func(r Reference) { add(Value{Reference: &r}) },
				date:      func(d DateRange) { add(Value{Date: &d}) },
				number:    func(n Number) { add(Value{Number: &n}) },
				quantity:  func(q Quantity) { add(Value{Quantity: &q}) },
				warn:      func(reason, value string) { warn(c.Expression, reason, value) },
			}
			ctype := def.components[i].Type
			for _, v := range vals {
				if v.Type() == typeUnresolved {
					warn(c.Expression, "the model did not resolve the value type ("+typeUnresolved+")", rawValue(v))
					continue
				}
				// Un valor de un tipo que la regla del componente no admite no
				// forma tupla; los compatibles sí (plan 004 §3, 11).
				out, reason := x.value(ctype, v, loc, sink)
				switch out {
				case unsupported:
					warn(c.Expression, fmt.Sprintf("composite component %d: value type %s not supported for %s", i+1, v.Type(), ctype), rawValue(v))
				case empty:
					warn(c.Expression, fmt.Sprintf("composite component %d: a value of type %s produced no entries", i+1, v.Type()), rawValue(v))
				}
				if reason != "" {
					warn(c.Expression, reason, "")
				}
			}
		}
		// Un componente vacío deja el elemento sin tupla, sin advertencia: es
		// lo normal en context-type-quantity sobre un CodeableConcept.
		if !slices.ContainsFunc(components, func(vs []Value) bool { return len(vs) == 0 }) {
			entries = append(entries, Composite{Components: components})
		}
	}
	res.Warnings = append(res.Warnings, warnings...)
	for _, c := range entries {
		res.Index.addComposite(sp.Code, c)
	}
}
