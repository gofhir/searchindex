package searchindex

// ADR-001 (docs/plans/001 §2.3): qué tipos de dato admite cada tipo de
// SearchParameter y qué elementos aportan. La especificación lo define en
// prosa (R4 search.html §3.1.1.4.8-13; matriz de tipos de R5 §3.2.1.11), no en
// definiciones, así que es una excepción a la regla 5 de NUCLEO.md. Los
// nombres de tipos y elementos FHIR del código de producción están solo en
// este archivo, y cada regla tiene su test en extractor_test.go.
//
// Los subtipos (url → uri, code → string) se reconocen con el modelo
// (Model.IsSubtype), no con listas.

import (
	"strings"
	"time"

	"github.com/gofhir/fhirpath/types"
)

// Tipos de SearchParameter (SearchParameter.type, ValueSet search-param-type)
// que implementa este incremento.
const (
	paramToken     = "token"
	paramString    = "string"
	paramURI       = "uri"
	paramReference = "reference"
	paramDate      = "date"
)

// typeUnresolved es el tipo que fhirpath da a un objeto cuyo tipo no resolvió
// ni el modelo ni la inferencia. No es un tipo FHIR: el valor no se puede
// indexar y se advierte por recurso (R8). Con fhirpath v1.16.3 lo produce
// extension(url) (defecto reportado, plan 001 §7).
const typeUnresolved = "Object"

// Tipos de la especificación que usan las reglas.
const (
	typeString            = "string"
	typeURI               = "uri"
	typeCanonical         = "canonical"
	typeBoolean           = "boolean"
	typeCoding            = "Coding"
	typeCodeableConcept   = "CodeableConcept"
	typeIdentifier        = "Identifier"
	typeContactPoint      = "ContactPoint"
	typeCodeableReference = "CodeableReference"
	typeReference         = "Reference"
	typeDate              = "date"
	typeDateTime          = "dateTime"
	typeInstant           = "instant"
	typePeriod            = "Period"
	typeTiming            = "Timing"
)

// outcome de aplicar una regla a un valor.
type outcome int

const (
	produced    outcome = iota // se agregó al menos una entrada
	empty                      // el tipo se admite, pero el valor no aportó nada
	unsupported                // la regla no admite este tipo de valor
	reported                   // sin entradas, y el motivo ya está en las advertencias
)

func (x *Extractor) isA(t, base string) bool {
	return t == base || x.model.IsSubtype(t, base)
}

// isText: un primitivo de texto, un subtipo de string o el tipo de sistema
// String (Resource.id es System.String en R4).
func (x *Extractor) isText(t string) bool {
	return t == types.TypeNameString || x.isA(t, typeString)
}

func isBoolean(t string) bool { return t == typeBoolean || t == types.TypeNameBoolean }

// kind canoniza un tipo de sistema de FHIRPath a su primitivo FHIR, para que
// Token.Kind hable un solo espacio de nombres en todas las versiones.
func kind(t string) string {
	switch t {
	case types.TypeNameString:
		return typeString
	case types.TypeNameBoolean:
		return typeBoolean
	}
	return t
}

// --- token (R4 §3.1.1.4.10) ----------------------------------------------

func (x *Extractor) token(v types.Value, add func(Token)) outcome {
	t := v.Type()
	switch val := v.(type) {
	case types.String:
		if x.isText(t) || x.isA(t, typeURI) {
			add(Token{Code: val.Value(), Kind: kind(t)})
			return produced
		}
		return unsupported
	case types.Boolean:
		if isBoolean(t) {
			add(Token{Code: boolCode(val.Bool()), Kind: kind(t)})
			return produced
		}
		return unsupported
	case *types.ObjectValue:
		if types.IsValueless(val) {
			return empty
		}
		switch t {
		case typeCoding:
			return addCoding(val, "", t, add)
		case typeCodeableConcept:
			return addCodeableConcept(val, t, add)
		case typeCodeableReference:
			if concept, ok := object(val, "concept"); ok {
				return addCodeableConcept(concept, t, add)
			}
			return empty
		case typeIdentifier:
			system, hasSystem := val.ReadString("system")
			value, hasValue := val.ReadString("value")
			tok := Token{System: system, Code: value, Kind: t}
			if typ, ok := object(val, "type"); ok {
				tok.Text, _ = typ.ReadString("text")
				for _, c := range typ.GetCollection("coding") {
					if coding, ok := c.(*types.ObjectValue); ok {
						s, _ := coding.ReadString("system")
						code, _ := coding.ReadString("code")
						if s != "" || code != "" {
							tok.Types = append(tok.Types, TokenType{System: s, Code: code})
						}
					}
				}
			}
			// Sin system ni value, solo type.text lo hace indexable: :text
			// también busca en «Identifier.type.text» (R4 search.html
			// §3.1.1.4.10), como en Coding.display y CodeableConcept.text.
			if !hasSystem && !hasValue && tok.Text == "" {
				return empty
			}
			add(tok)
			return produced
		case typeContactPoint:
			// La columna de sistema de ContactPoint está vacía en la spec.
			if value, ok := val.ReadString("value"); ok {
				add(Token{Code: value, Kind: t})
				return produced
			}
			return empty
		}
	}
	return unsupported
}

// addCoding: system y code, y Coding.display, que :text también busca («the
// search ... CodeableConcept.text, Coding.display, or Identifier.type.text»,
// R4 search.html §3.1.1.4.10): un coding con solo display produce un token sin
// código, para :text.
func addCoding(c *types.ObjectValue, text, kind string, add func(Token)) outcome {
	system, hasSystem := c.ReadString("system")
	code, hasCode := c.ReadString("code")
	display, _ := c.ReadString("display")
	if !hasSystem && !hasCode && display == "" {
		return empty
	}
	add(Token{System: system, Code: code, Display: display, Text: text, Kind: kind})
	return produced
}

// addCodeableConcept: un token por coding («Matches against any coding in the
// CodeableConcept»), con CodeableConcept.text para :text; sin codings pero con
// text, un token solo con Text.
func addCodeableConcept(cc *types.ObjectValue, kind string, add func(Token)) outcome {
	text, _ := cc.ReadString("text")
	result := empty
	for _, c := range cc.GetCollection("coding") {
		if coding, ok := c.(*types.ObjectValue); ok && addCoding(coding, text, kind, add) == produced {
			result = produced
		}
	}
	if result == empty && text != "" {
		add(Token{Text: text, Kind: kind})
		result = produced
	}
	return result
}

func boolCode(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// --- string (R4 §3.1.1.4.8) ----------------------------------------------

// str: un primitivo de texto, o un tipo complejo del que se toman los hijos
// cuyo tipo es string («the search covers the elements of type string, and
// does not cover elements such as use and period»). Los hijos y sus tipos
// vienen del modelo.
func (x *Extractor) str(v types.Value, add func(String)) outcome {
	switch val := v.(type) {
	case types.String:
		if x.isText(v.Type()) {
			add(String{Exact: val.Value(), Normalized: NormalizeString(val.Value())})
			return produced
		}
		return unsupported
	case *types.ObjectValue:
		if types.IsValueless(val) {
			return empty
		}
		t := val.Type()
		children := x.order.ChildElements(t)
		path := t
		if len(children) == 0 && val.ElementPath() != "" {
			// Un BackboneElement: sus hijos están en la ruta del elemento.
			path = val.ElementPath()
			children = x.order.ChildElements(path)
		}
		if len(children) == 0 {
			return unsupported
		}
		result := empty
		for _, name := range children {
			if x.model.TypeOf(path+"."+name) != typeString {
				continue
			}
			for _, c := range val.GetCollection(name) {
				if s, ok := c.(types.String); ok {
					add(String{Exact: s.Value(), Normalized: NormalizeString(s.Value())})
					result = produced
				}
			}
		}
		return result
	}
	return unsupported
}

// --- uri (R4 §3.1.1.4.9) -------------------------------------------------

func (x *Extractor) uri(v types.Value, add func(string)) outcome {
	if s, ok := v.(types.String); ok && x.isA(v.Type(), typeURI) {
		add(s.Value())
		return produced
	}
	if types.IsValueless(v) {
		return empty
	}
	return unsupported
}

// --- reference (R4 §3.1.1.4.12-13) ---------------------------------------

// ref devuelve también una advertencia cuando el texto no es una referencia
// literal válida (KindUnknown).
func (x *Extractor) ref(v types.Value, add func(Reference)) (outcome, string) {
	t := v.Type()
	switch val := v.(type) {
	case types.String:
		switch {
		case x.isA(t, typeCanonical):
			// §3.1.1.4.13: |versión separado; el resto se conserva.
			url, version, _ := strings.Cut(val.Value(), "|")
			add(Reference{Kind: KindCanonical, URL: url, Version: version})
			return produced, ""
		case x.isA(t, typeURI):
			r := x.parse(val.Value())
			add(r)
			return produced, unknownReason(r)
		}
		return unsupported, ""
	case *types.ObjectValue:
		if types.IsValueless(val) {
			return empty, ""
		}
		switch {
		case t == typeReference:
			return x.reference(val, add)
		case t == typeCodeableReference:
			if r, ok := object(val, "reference"); ok {
				return x.reference(r, add)
			}
			return empty, ""
		case x.model.IsResource(t):
			// §3.1.1.4.12: «also used to search resource elements of type Resource».
			id, _ := val.ReadString("id")
			add(Reference{Kind: KindResource, Type: t, ID: id})
			return produced, ""
		}
	}
	return unsupported, ""
}

// reference: Reference.reference analizada; Reference.type completa el tipo
// (references.html §2.3.0.1) y Reference.identifier va en la misma entrada
// (:identifier). Solo identifier: una referencia lógica.
func (x *Extractor) reference(val *types.ObjectValue, add func(Reference)) (outcome, string) {
	literal, hasLiteral := val.ReadString("reference")
	typ, _ := val.ReadString("type")
	var system, value string
	if id, ok := object(val, "identifier"); ok {
		system, _ = id.ReadString("system")
		value, _ = id.ReadString("value")
	}
	var r Reference
	switch {
	case hasLiteral:
		r = x.parse(literal)
	case system != "" || value != "":
		r = Reference{Kind: KindLogical}
	default:
		return empty, ""
	}
	// Reference.type es una uri: un tipo de recurso o, para modelos lógicos,
	// una URL absoluta (references.html §2.3.0.1). Solo un tipo de recurso
	// del modelo completa Type.
	if r.Type == "" && typ != "" && x.model.IsResource(typ) && r.Kind != KindContained && r.Kind != KindUnknown {
		r.Type = typ
	}
	r.IdentifierSystem, r.IdentifierValue = system, value
	add(r)
	return produced, unknownReason(r)
}

func unknownReason(r Reference) string {
	if r.Kind == KindUnknown {
		return "not a valid literal reference: " + r.URL
	}
	return ""
}

func object(o *types.ObjectValue, field string) (*types.ObjectValue, bool) {
	v, ok := o.Get(field)
	if !ok {
		return nil, false
	}
	obj, ok := v.(*types.ObjectValue)
	return obj, ok
}

// --- date (R4 §3.1.1.4.7; ADR-008) ---------------------------------------

// Motivos de las advertencias de fechas. El dorado las cuenta por motivo.
const (
	reasonUnparseable   = "unparseable date value"
	reasonInvalidForm   = "date value not valid for its type (ADR-008)"
	reasonNoZone        = "dateTime with a time but no time zone, read in the call's zone"
	reasonNoLocalTime   = "local time does not exist in the call's zone"
	reasonNoLocalDay    = "day does not exist in the call's zone"
	reasonZoneData      = "Go time zone data gives no bounds for this day (golang/go#81583)"
	reasonPeriodNoBound = "Period without start or end"
	reasonPeriodInverse = "Period ends before it starts"
	reasonTimingNoBound = "Timing has no absolute bounds"
)

// dateSink recibe lo que produce la regla date.
type dateSink struct {
	loc  *time.Location
	add  func(DateRange)
	warn func(reason string)
}

// date: date, dateTime e instant cubren el intervalo de su precisión; Period,
// desde su start hasta su end; Timing, sus límites externos («the scheduling
// details are ignored and only the outer limits matter»). Otro tipo no tiene
// semántica de fecha en la §3.1.1.4.7.
func (x *Extractor) date(v types.Value, sink dateSink) outcome {
	t := v.Type()
	switch {
	case x.isDateType(t):
		if types.IsValueless(v) {
			return empty
		}
		r, ok := x.primitiveRange(v, sink.loc, sink.warn, false)
		if !ok {
			return reported
		}
		sink.add(r)
		return produced
	case t == typePeriod:
		o, ok := v.(*types.ObjectValue)
		if !ok {
			return unsupported
		}
		r, ok := x.periodRange(o, sink.loc, sink.warn)
		if !ok {
			return reported
		}
		sink.add(r)
		return produced
	case t == typeTiming:
		o, ok := v.(*types.ObjectValue)
		if !ok {
			return unsupported
		}
		return x.timingRange(o, sink)
	}
	return unsupported
}

func (x *Extractor) isDateType(t string) bool {
	return x.isA(t, typeDate) || x.isA(t, typeDateTime) || x.isA(t, typeInstant)
}

// validForm es la tabla de formas de la ADR-008, verificada contra la regex de
// cada tipo en los packages (TestDateFormsMatchRegex): date sin hora; dateTime
// sin hora o con segundos; instant con segundos y zona. La zona que le falta a
// un dateTime con hora tiene su propio motivo (reasonNoZone).
func (x *Extractor) validForm(t string, m moment) bool {
	switch {
	case x.isA(t, typeDate):
		return !m.hasTime()
	case x.isA(t, typeInstant):
		return m.precision >= PrecisionSecond && m.hasZone
	}
	return !m.hasTime() || m.precision >= PrecisionSecond
}

// primitiveRange lee un date, dateTime o instant. En un límite de Period
// (bound), un día que no existe en la zona no es un error: el límite es el
// primer instante del día siguiente.
func (x *Extractor) primitiveRange(v types.Value, loc *time.Location, warn func(string), bound bool) (DateRange, bool) {
	m, ok := momentOf(v)
	if !ok {
		// fhirpath no pudo leerlo: llega como texto con su tipo FHIR.
		warn(reasonUnparseable)
		return DateRange{}, false
	}
	if !x.validForm(v.Type(), m) {
		warn(reasonInvalidForm)
	}
	if m.hasTime() && !m.hasZone {
		warn(reasonNoZone)
	}
	s := m.expand(loc)
	switch {
	case s.zoneErr:
		warn(reasonZoneData)
		return DateRange{}, false
	case s.noTime:
		warn(reasonNoLocalTime)
		return DateRange{}, false
	case s.noDay && !bound:
		warn(reasonNoLocalDay)
		return DateRange{}, false
	}
	return DateRange{Start: s.start, End: s.end, Precision: m.precision}, true
}

// periodRange: un solo intervalo desde el inicio de start hasta el final de
// end, cada uno según su precisión. Un límite sin valor queda abierto. Si un
// límite tiene zona y el otro no, el otro se lee en ese offset (ADR-008: es la
// mejor evidencia de la zona del dato). Invertido solo si, ya expandido,
// termina antes de empezar, aunque per-1 de R5, que da al límite sin zona los
// offsets extremos, lo acepte (plan 002 §11.9, H1).
func (x *Extractor) periodRange(o *types.ObjectValue, loc *time.Location, warn func(string)) (DateRange, bool) {
	start, hasStart := boundValue(o, "start")
	end, hasEnd := boundValue(o, "end")
	if !hasStart && !hasEnd {
		warn(reasonPeriodNoBound)
		return DateRange{}, false
	}
	startLoc, endLoc := loc, loc
	if hasStart && hasEnd {
		ms, okS := momentOf(start)
		me, okE := momentOf(end)
		if okS && okE && ms.hasZone != me.hasZone {
			if ms.hasZone {
				endLoc = ms.zone(nil)
			} else {
				startLoc = me.zone(nil)
			}
		}
	}
	out := DateRange{OpenStart: !hasStart, OpenEnd: !hasEnd}
	if hasStart {
		r, ok := x.primitiveRange(start, startLoc, warn, true)
		if !ok {
			return DateRange{}, false
		}
		out.Start = r.Start
	}
	if hasEnd {
		r, ok := x.primitiveRange(end, endLoc, warn, true)
		if !ok {
			return DateRange{}, false
		}
		out.End = r.End
	}
	if hasStart && hasEnd && !out.Start.Before(out.End) {
		warn(reasonPeriodInverse)
		return DateRange{}, false
	}
	return out, true
}

// boundValue es Period.start o Period.end con valor: una primitiva solo con
// extensiones no tiene valor, y ese límite falta.
func boundValue(o *types.ObjectValue, field string) (types.Value, bool) {
	v, ok := o.Get(field)
	if !ok || types.IsValueless(v) {
		return nil, false
	}
	return v, true
}

// timingRange: la envolvente de cada Timing.event y de
// Timing.repeat.boundsPeriod. Un boundsPeriod abierto abre la envolvente.
// boundsDuration y boundsRange no son límites absolutos. Un event que no se
// puede leer se advierte y no impide la envolvente de los demás.
func (x *Extractor) timingRange(o *types.ObjectValue, sink dateSink) outcome {
	var ranges []DateRange
	seen := false
	for _, e := range o.GetCollection("event") {
		if types.IsValueless(e) {
			continue
		}
		seen = true
		if r, ok := x.primitiveRange(e, sink.loc, sink.warn, false); ok {
			ranges = append(ranges, r)
		}
	}
	if repeat, ok := object(o, "repeat"); ok {
		if bp, ok := object(repeat, "boundsPeriod"); ok {
			seen = true
			if r, ok := x.periodRange(bp, sink.loc, sink.warn); ok {
				ranges = append(ranges, r)
			}
		}
	}
	if !seen {
		sink.warn(reasonTimingNoBound)
		return reported
	}
	if len(ranges) == 0 {
		return reported
	}
	sink.add(hull(ranges))
	return produced
}
