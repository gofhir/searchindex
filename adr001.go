package searchindex

// ADR-001 (docs/plans/001 §2.3): qué tipos de dato admite cada tipo de
// SearchParameter y qué elementos aportan. La especificación lo define en
// prosa (R4 search.html §3.1.1.4.8-13; matriz de tipos de R5 §3.2.1.11), no en
// definiciones, así que es una excepción a la regla 5 de NUCLEO.md. Los
// nombres de tipos y elementos FHIR del código de producción están solo en
// este archivo, y cada regla tiene su test: en extractor_test.go, en
// date_test.go las de date, en number_quantity_test.go las de number y
// quantity (plan 003) y en composite_special_test.go la de near (plan 004).
//
// Los subtipos (url → uri, code → string) se reconocen con el modelo
// (Model.IsSubtype), no con listas.

import (
	"slices"
	"strings"
	"time"

	"github.com/gofhir/fhirpath/types"
	"github.com/shopspring/decimal"
)

// Tipos de SearchParameter (SearchParameter.type, ValueSet search-param-type)
// que implementa este incremento.
const (
	paramToken     = "token"
	paramString    = "string"
	paramURI       = "uri"
	paramReference = "reference"
	paramDate      = "date"
	paramNumber    = "number"
	paramQuantity  = "quantity"
	paramComposite = "composite"
	paramSpecial   = "special"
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
	typeCode              = "code"
	typeID                = "id"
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
	typeDecimal           = "decimal"
	typeInteger           = "integer"
	typeQuantity          = "Quantity"
	typeCount             = "Count"
	typeDistance          = "Distance"
	typeMoney             = "Money"
	typeRange             = "Range"
	typeSampledData       = "SampledData"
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

// TokenCaseInsensitive dice si un token de ese Token.Kind se compara sin
// distinguir mayúsculas: «If the underlying data type is string then the
// search is not case sensitive» (R4 §3.1.1.4.10, R5 §3.2.1.5.13). Es
// exactamente el tipo string; code, id, markdown y los demás subtipos tienen
// su propia semántica y la comparación sigue siendo exacta.
func TokenCaseInsensitive(kind string) bool { return kind == typeString }

// TokenTargetsValueSet dice si un token de ese Token.Kind apunta a un value
// set: R5 §3.2.1.5.5.7 y §3.2.1.5.5.11 admiten :in y :not-in solo en esos
// tokens («e.g., a boolean token parameter target is not allowed»). De los
// tipos de la tabla de tokens (§3.2.1.5.13: Coding, CodeableConcept,
// Identifier, ContactPoint, code, boolean, id, uri, string) tienen binding a
// un value set Coding, CodeableConcept y code (y CodeableReference, que indexa
// su concept); Identifier, ContactPoint, boolean, id, uri y string no. El
// matcher lo usa porque el Parse no conoce los tipos del elemento.
func TokenTargetsValueSet(kind string) bool {
	switch kind {
	case typeCoding, typeCodeableConcept, typeCodeableReference, typeCode:
		return true
	}
	return false
}

// TokenPipeForbidden dice si la forma con «|» no se puede usar sobre un token
// de ese Token.Kind: «For token parameters on elements of type ContactPoint,
// uri, or boolean, the presence of the pipe symbol SHALL NOT be used - only the
// [parameter]=[code] form is allowed» (R4 §3.1.1.4.10); R5 §3.2.1.5.13 le suma
// id (withID). Son los tipos exactos: los subtipos de uri (url, canonical...)
// no están en la lista del texto y no se rechazan.
func TokenPipeForbidden(kind string, withID bool) bool {
	switch kind {
	case typeContactPoint, typeURI, typeBoolean:
		return true
	case typeID:
		return withID
	}
	return false
}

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
			// Identifier.assigner.display: :text de R5 también lo busca
			// (§3.2.1.5.5.13; plan 010, D2).
			if assigner, ok := object(val, "assigner"); ok {
				tok.AssignerDisplay, _ = assigner.ReadString("display")
			}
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
			// Sin system ni value, solo type.text o assigner.display lo hacen
			// indexable: :text también busca en «Identifier.type.text» (R4
			// search.html §3.1.1.4.10), como en Coding.display y
			// CodeableConcept.text, y en assigner.display (R5).
			if !hasSystem && !hasValue && tok.Text == "" && tok.AssignerDisplay == "" {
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
			// Con el tipo del modelo: GetCollection infiere el tipo por la
			// forma del texto y lee «3999» como una fecha (ronda 7 del
			// review del 004).
			for _, c := range val.GetCollectionWithType(name, typeString) {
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

// canonicalReference lee el valor de un elemento canonical.
func canonicalReference(s string) Reference {
	u, v, hasVersion := strings.Cut(s, "|")
	url, version, fragment := splitCanonical(u, v, hasVersion)
	return Reference{Kind: KindCanonical, URL: url, Version: version, Fragment: fragment}
}

// ref devuelve también una advertencia cuando el texto no es una referencia
// literal válida (KindUnknown).
func (x *Extractor) ref(v types.Value, add func(Reference)) (outcome, string) {
	t := v.Type()
	switch val := v.(type) {
	case types.String:
		switch {
		case x.isA(t, typeCanonical):
			// §3.1.1.4.13: |versión separado; el fragmento también (plan 011b,
			// D6); el resto se conserva.
			add(canonicalReference(val.Value()))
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
	display, _ := val.ReadString("display")
	var r Reference
	switch {
	case hasLiteral:
		r = x.parse(literal)
	case system != "" || value != "":
		r = Reference{Kind: KindLogical}
	case display != "":
		// Solo display: una entrada para :text, que no casa con ninguna forma
		// de id ni de URL (plan 010, D2).
		r = Reference{Kind: KindDisplay}
	default:
		return empty, ""
	}
	r.Display = display
	// Reference.type es una uri: un tipo de recurso o, para modelos lógicos,
	// una URL absoluta (references.html §2.3.0.1). Solo un tipo de recurso
	// del modelo completa Type.
	if r.Fragment != "" && typ != "" && x.model.IsResource(typ) {
		// `Tipo/id#hijo`: Type es el del contenedor y Reference.type, el del hijo
		// (plan 012, D3).
		r.TargetType = typ
	}
	if r.Type == "" && typ != "" && x.model.IsResource(typ) && r.Kind != KindContained && r.Kind != KindUnknown && r.Kind != KindDisplay {
		r.Type = typ
	}
	r.IdentifierSystem, r.IdentifierValue = system, value
	add(r)
	return produced, unknownReason(r)
}

func unknownReason(r Reference) string {
	if r.Kind == KindUnknown {
		return reasonNotLiteralPrefix + r.URL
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

// --- number (R4 §3.1.1.4.6, R5 §3.2.1.5.9; plan 003) ----------------------

// number: decimal, e integer con sus derivados (positiveInt, unsignedInt, por
// baseDefinition en el modelo). La tabla cruzada (R4 §3.1.1.9, R5 §3.2.1.11)
// no admite Range ni integer64 (R5), que no derivan de ninguno de los dos. El
// tipo sale del elemento, no del valor JSON: 100 en un decimal es decimal.
func (x *Extractor) number(v types.Value, add func(Number)) outcome {
	t := v.Type()
	integer := t == types.TypeNameInteger || x.isA(t, typeInteger)
	if !integer && t != types.TypeNameDecimal && !x.isA(t, typeDecimal) {
		return unsupported
	}
	if types.IsValueless(v) {
		return empty
	}
	d, ok := decimalOf(v)
	if !ok {
		return unsupported
	}
	add(Number{Value: d, Integer: integer})
	return produced
}

// decimalOf: el valor de un decimal con su escala, o de un integer.
func decimalOf(v types.Value) (decimal.Decimal, bool) {
	switch n := v.(type) {
	case types.Decimal:
		return n.Value(), true
	case types.Integer:
		return decimal.NewFromInt(n.Value()), true
	}
	return decimal.Decimal{}, false
}

// --- quantity (R4 §3.1.1.4.11, R5 §3.2.1.5.10; plan 003) ------------------

// Motivos de las advertencias de cantidades (plan 003 §2.1.1).
const (
	reasonQuantityNoValue   = "quantity without value"
	reasonQuantityNotNumber = "quantity value is not a decimal"
	reasonRangeNoBound      = "Range without low or high value"
	reasonRangeBoundNoValue = "Range bound without value"
	reasonRangeUnits        = "Range bounds with different units"
	reasonSampledNoData     = "SampledData without values"
	reasonSampledUnreadable = "SampledData with data or factor that is not a decimal"
	reasonSampledNoOrigin   = "SampledData origin without value"
)

// Los códigos de SampledData.data que no son valores (datatypes.html,
// SampledData): «E» error, «L» bajo el límite inferior, «U» sobre el superior.
var sampledNonValues = map[string]bool{"E": true, "L": true, "U": true}

// quantitySink recibe lo que produce la regla quantity.
type quantitySink struct {
	add  func(Quantity)
	warn func(reason string)
}

// quantity: Quantity y sus derivados (Age, Duration, perfiles), Money, Range
// y SampledData (tabla cruzada). Count y Distance derivan de Quantity, pero
// la tabla dice «Not used in search»: la exclusión precede a la herencia.
// Ratio tampoco se usa.
func (x *Extractor) quantity(v types.Value, sink quantitySink) outcome {
	t := v.Type()
	o, isObject := v.(*types.ObjectValue)
	if x.isA(t, typeCount) || x.isA(t, typeDistance) || !isObject {
		return unsupported
	}
	var read func(*types.ObjectValue, quantitySink) outcome
	switch {
	case x.isA(t, typeRange):
		read = x.rangeQuantity
	case x.isA(t, typeSampledData):
		read = x.sampledData
	case x.isA(t, typeMoney):
		read = x.money
	case x.isA(t, typeQuantity):
		read = x.pointQuantity
	default:
		return unsupported
	}
	if types.IsValueless(o) {
		return empty
	}
	return read(o, sink)
}

// pointQuantity: el valor con su escala y el comparador tal como viene («The
// comparator element can never be ignored», datatypes.html, Quantity). Sin
// value no hay qué comparar: un 0 coincidiría con eq0.
func (x *Extractor) pointQuantity(o *types.ObjectValue, sink quantitySink) outcome {
	q, reason := x.readQuantity(o)
	if reason != "" {
		sink.warn(reason)
		return reported
	}
	sink.add(q)
	return produced
}

func (x *Extractor) readQuantity(o *types.ObjectValue) (Quantity, string) {
	raw, ok := o.Get("value")
	if !ok {
		return Quantity{}, reasonQuantityNoValue
	}
	value, ok := decimalOf(raw)
	if !ok {
		return Quantity{}, reasonQuantityNotNumber
	}
	q := Quantity{Value: value}
	q.Comparator, _ = o.ReadString("comparator")
	q.System, _ = o.ReadString("system")
	q.Code, _ = o.ReadString("code")
	q.Unit, _ = o.ReadString("unit")
	q.Canonical = x.canonical(q)
	return q, ""
}

// canonical: solo con el sistema de UCUM (%ucum, que fija FHIRPath) y un
// código; la unidad para humanos no se convierte.
func (x *Extractor) canonical(q Quantity) *CanonicalQuantity {
	if x.canon == nil || q.System != types.UCUMSystem || q.Code == "" {
		return nil
	}
	c, ok := x.canon.Canonical(q.Value, q.Code)
	if !ok {
		return nil
	}
	return &c
}

// money: currency es el código; el sistema es el del binding required de
// Money.currency, que da Definitions (plan 003, D2).
func (x *Extractor) money(o *types.ObjectValue, sink quantitySink) outcome {
	raw, ok := o.Get("value")
	if !ok {
		sink.warn(reasonQuantityNoValue)
		return reported
	}
	value, ok := decimalOf(raw)
	if !ok {
		sink.warn(reasonQuantityNotNumber)
		return reported
	}
	q := Quantity{Value: value}
	if currency, ok := o.ReadString("currency"); ok {
		q.Code = currency
		q.System, _ = x.defs.BindingSystem(typeMoney + ".currency")
	}
	sink.add(q)
	return produced
}

// rangeQuantity: «If the target value is a Range [...] the target is
// explicitly a range»; «The low and the high values are inclusive», y un
// límite ausente no se conoce: queda abierto (datatypes.html, Range).
func (x *Extractor) rangeQuantity(o *types.ObjectValue, sink quantitySink) outcome {
	var bounds [2]*Quantity
	var valueless []string
	for i, name := range []string{"low", "high"} {
		b, ok := object(o, name)
		if !ok {
			continue
		}
		q, reason := x.readQuantity(b)
		if reason != "" {
			if reason == reasonQuantityNoValue {
				reason = reasonRangeBoundNoValue
			}
			valueless = append(valueless, reason)
			continue
		}
		bounds[i] = &q
	}
	if bounds[0] == nil && bounds[1] == nil {
		// Dos causas (plan 010, D2): ningún límite trae valor (ausencia
		// conocida) o un límite trae un valor que no se pudo leer (se
		// perdió). En el segundo caso se informa cada límite perdido.
		if slices.Contains(valueless, reasonQuantityNotNumber) {
			for _, reason := range valueless {
				sink.warn(reason)
			}
		} else {
			sink.warn(reasonRangeNoBound)
		}
		return reported
	}
	for _, reason := range valueless {
		sink.warn(reason)
	}
	r := Quantity{Range: true, Low: bounds[0], High: bounds[1]}
	switch {
	case r.Low != nil && r.High != nil && !sameUnit(*r.Low, *r.High):
		// datatypes.html, Range: «the unit and code/system elements of the low or high
		// elements SHALL match». Cada límite conserva los suyos.
		sink.warn(reasonRangeUnits)
	case r.Low != nil:
		r.System, r.Code, r.Unit = r.Low.System, r.Low.Code, r.Low.Unit
	default:
		r.System, r.Code, r.Unit = r.High.System, r.High.Code, r.High.Unit
	}
	sink.add(r)
	return produced
}

func sameUnit(a, b Quantity) bool {
	return a.System == b.System && a.Code == b.Code && a.Unit == b.Unit
}

// sampledData: «just search on the bounds of the values in sampled data»
// (descripción de Observation-value-quantity en las tres versiones; plan 003,
// D3). Un Range con el mínimo y el máximo de data × factor + origin, en la
// unidad de origin (datatypes.html, SampledData); E, L y U no son valores.
// Donde el tipo define codeMap (R5), data admite «decimal values or codes»:
// un código tampoco es un valor. Sin codeMap, solo decimales.
func (x *Extractor) sampledData(o *types.ObjectValue, sink quantitySink) outcome {
	origin, ok := object(o, "origin")
	if !ok {
		sink.warn(reasonSampledNoOrigin)
		return reported
	}
	base, reason := x.readQuantity(origin)
	if reason != "" {
		// Un origin sin valor es una ausencia; con un valor ilegible, una
		// pérdida (plan 010, D2).
		if reason == reasonQuantityNotNumber {
			sink.warn(reason)
		} else {
			sink.warn(reasonSampledNoOrigin)
		}
		return reported
	}
	data, hasData := o.ReadString("data")
	if !hasData {
		sink.warn(reasonSampledNoData)
		return reported
	}
	codes := x.model.TypeOf(typeSampledData+".codeMap") != ""
	factor := decimal.NewFromInt(1)
	if raw, ok := o.Get("factor"); ok {
		if factor, ok = decimalOf(raw); !ok {
			sink.warn(reasonSampledUnreadable)
			return reported
		}
	}
	var lo, hi decimal.Decimal
	seen := false
	for _, field := range strings.Fields(data) {
		if sampledNonValues[field] {
			continue
		}
		// data es texto, no un decimal que fhirpath haya leído: se le pone
		// la misma cota (types.DecimalDigits), para que un exponente enorme no
		// pida una asignación desproporcionada.
		d, err := decimal.NewFromString(field)
		if err != nil && codes {
			continue
		}
		if err != nil || !types.InDecimalRange(d) {
			sink.warn(reasonSampledUnreadable)
			return reported
		}
		d = d.Mul(factor).Add(base.Value)
		if !seen || d.LessThan(lo) {
			lo = d
		}
		if !seen || d.GreaterThan(hi) {
			hi = d
		}
		seen = true
	}
	if !seen {
		sink.warn(reasonSampledNoData)
		return reported
	}
	bound := func(v decimal.Decimal) *Quantity {
		q := Quantity{Value: v, System: base.System, Code: base.Code, Unit: base.Unit}
		q.Canonical = x.canonical(q)
		return &q
	}
	sink.add(Quantity{Range: true, System: base.System, Code: base.Code, Unit: base.Unit, Low: bound(lo), High: bound(hi)})
	return produced
}

// --- special near (R4 §3.1.1.4.21, R5 §3.2.1.5.15; plan 004) ---------------

// elementPosition es el único elemento de un special que se indexa: near busca
// sobre Location.position, «[latitude]|[longitude]|... (using the WGS84
// datum)», según la descripción de Location-near en las tres versiones. Un
// special funciona como «described with the parameter», así que la regla
// tiene que nombrar el elemento. Se reconoce por la ruta del elemento, no por
// el código del parámetro (plan 004 §3, 13).
const elementPosition = "Location.position"

// reasonPositionIncomplete: latitude y longitude son 1..1 en las tres
// versiones; sin alguna, no hay posición que buscar.
const reasonPositionIncomplete = "position without latitude or longitude"

// reasonPositionOutOfRange: la latitud o la longitud están fuera del rango del
// datum WGS84. El índice conserva el valor tal como viene; Match no lo casa
// (plan 011b, D5).
const reasonPositionOutOfRange = "position out of range (latitude -90..90, longitude -180..180)"

// Los límites de WGS84 de near (R4 §3.1.1.4.21, R5 §3.2.1.5.15: «using the
// WGS84 datum»): la latitud va de -90 a 90 y la longitud de -180 a 180.
var (
	maxLatitude  = decimal.NewFromInt(90)
	maxLongitude = decimal.NewFromInt(180)
)

// IsNearParameter dice si un SearchParameter es `near`: un special cuya
// expresión es Location.position. Se reconoce por el elemento y no por el
// código, como la regla de extracción (plan 004 §3, 13).
func IsNearParameter(sp SearchParameter) bool {
	return sp.Type == paramSpecial && strings.TrimSpace(sp.Expression) == elementPosition
}

// ValidCoordinates dice si la latitud y la longitud están en el rango de
// WGS84. Es la única función de rango: la usan Extract (para advertir) y la
// consulta de near (para no casar y avisar), plan 011b, D5.
func ValidCoordinates(lat, lon decimal.Decimal) bool {
	return lat.Abs().LessThanOrEqual(maxLatitude) && lon.Abs().LessThanOrEqual(maxLongitude)
}

// coordinates: latitude y longitude exactos, con la escala del texto. altitude
// no entra: near no la usa. Sin chequeo de rango, que la especificación no
// pone. contains y section-text (R5) no se indexan todavía (plan 004, D3): sus
// valores no son Location.position y van a Unsupported.
func coordinates(v types.Value, add func(Coordinates), warn func(string)) outcome {
	o, ok := v.(*types.ObjectValue)
	if !ok || o.ElementPath() != elementPosition {
		return unsupported
	}
	lat, okLat := decimalField(o, "latitude")
	lon, okLon := decimalField(o, "longitude")
	if !okLat || !okLon {
		warn(reasonPositionIncomplete)
		return reported
	}
	add(Coordinates{Latitude: lat, Longitude: lon})
	if !ValidCoordinates(lat, lon) {
		// El valor queda en el índice tal como viene; la advertencia es una
		// ausencia conocida (no-value): Match no lo casa (plan 011b, D5).
		warn(reasonPositionOutOfRange)
	}
	return produced
}

func decimalField(o *types.ObjectValue, field string) (decimal.Decimal, bool) {
	raw, ok := o.Get(field)
	if !ok {
		return decimal.Decimal{}, false
	}
	return decimalOf(raw)
}

// --- recursos contenidos y compartimentos (plan 011a, ADR-012) -----------

// Los nombres de la gramática de los recursos contenidos y de los
// compartimentos. Son una excepción a la regla 5 con su ADR-012; cada uno tiene
// su test (TestExtractContained*, TestCompartment*).
const (
	// containedElement es DomainResource.contained (R4 domainresource.html,
	// R5 domainresource.html): los recursos contenidos, que Extract indexa por
	// separado (D5b).
	containedElement = "contained"
	// idElement es Resource.id, con el que se refiere a un contenido (#id).
	idElement = "id"

	// CompartmentDefinitionType es el tipo de recurso que define un
	// compartimento (R4 compartmentdefinition.html, R5 compartmentdefinition.html).
	CompartmentDefinitionType = "CompartmentDefinition"
	// CompartmentSelf es el valor de CompartmentDefinition.resource.param que
	// los packages usan para «el recurso que define el compartimento»: `{def}`
	// no aparece en el texto de la especificación, solo en las instancias
	// (plan 011, §1.2).
	CompartmentSelf = "{def}"
	// PatientCompartmentURL es el canonical de la CompartmentDefinition núcleo
	// del compartimento Patient. La regla de los pacientes enlazados de R4 y
	// R4B (R4 §5.6.2: «When a patient is linked to another patient, all the
	// records associated with the linked patient are in the compartment
	// associated with the target of the link») es propia de ese compartimento y
	// va por su canonical, no por su Code ni por la forma de sus filas (plan
	// 011, D7).
	PatientCompartmentURL = "http://hl7.org/fhir/CompartmentDefinition/patient"
)

// resourceTypeKey es la clave que discrimina todo recurso (json.html).
const resourceTypeKey = "resourceType"

// containedKey es la clave de los contenidos tal como aparece en el JSON, para
// descartar sin leerlo un recurso que no los tiene.
var containedKey = []byte(`"` + containedElement + `"`)

// containedPath es la ruta del elemento de los contenidos de un tipo; el modelo
// responde "" cuando el tipo no lo tiene (Bundle, Parameters).
func containedPath(resourceType string) string { return resourceType + "." + containedElement }

// jsonEscape es el inicio de un escape \uXXXX: una clave del JSON escrita con él
// no aparece literal y el atajo de bytes no la ve.
var jsonEscape = []byte(`\u`)
