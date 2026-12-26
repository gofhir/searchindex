package query

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query/escape"
)

// Parse lee los parámetros de una búsqueda sobre resourceType (plan 010, D3 y
// D4). Procesa todos los parámetros aunque alguno falle: devuelve la Query,
// con un KeyError por cada parámetro que falló, y un error que es el
// errors.Join de esos errores. Una Query con errores no se puede pasar a Match.
//
// unsupported es lo que el Extractor reporta (Extractor.Unsupported): un
// parámetro que el extractor no indexa no se puede consultar.
//
// Invariante: cada parámetro de la entrada termina en exactamente uno de
// Query.Filters, Query.Unknown o Query.Errors, identificado por su Pos.
func Parse(defs searchindex.Definitions, unsupported []searchindex.Unsupported, resourceType string, params []Param, opts ...ParseOption) (Query, error) {
	cfg := parseConfig{}
	for _, o := range opts {
		o(&cfg)
	}
	if !cfg.hasNow {
		cfg.now = time.Now()
	}
	version := defs.FHIRVersion()
	q := Query{ResourceType: resourceType, FHIRVersion: version}
	for _, b := range cfg.base {
		q.Base = append(q.Base, strings.TrimRight(b, "/"))
	}
	fam, err := familyOf(version)
	if err != nil {
		for i, p := range params {
			q.Errors = append(q.Errors, KeyError{Pos: i, Key: p.Key, Err: err})
		}
		return q, joinErrors(q.Errors)
	}
	p := &parser{defs: defs, unsupported: unsupported, rt: resourceType, version: version, fam: fam, cfg: cfg,
		spCache: map[string][]searchindex.SearchParameter{}}
	p.sps = p.params(resourceType)
	for i, prm := range params {
		if handled, err := p.control(&q, i, prm); handled {
			if err != nil {
				q.Errors = append(q.Errors, KeyError{Pos: i, Key: prm.Key, Err: err})
			}
			continue
		}
		f, unk, err := p.param(i, prm)
		switch {
		case err != nil:
			q.Errors = append(q.Errors, KeyError{Pos: i, Key: prm.Key, Err: err})
		case unk != nil:
			q.Unknown = append(q.Unknown, *unk)
		default:
			q.Filters = append(q.Filters, *f)
		}
	}
	checkSortNear(&q)
	if cfg.compartment != nil {
		c, err := p.compartment(cfg.compartment)
		if err != nil {
			// Sin posición en la entrada: no es un parámetro (Pos -1).
			q.Errors = append(q.Errors, KeyError{Pos: -1, Key: compartmentKey, Err: err})
		}
		q.Compartment = c
	}
	return q, joinErrors(q.Errors)
}

func joinErrors(errs []KeyError) error {
	if len(errs) == 0 {
		return nil
	}
	all := make([]error, len(errs))
	for i, e := range errs {
		all[i] = e
	}
	return errors.Join(all...)
}

type parser struct {
	defs        searchindex.Definitions
	unsupported []searchindex.Unsupported
	rt          string
	version     string
	fam         family
	cfg         parseConfig
	sps         []searchindex.SearchParameter
	// spCache guarda los parámetros de cada tipo ya leídos en este Parse: las
	// Definitions los copian en cada llamada, y una cadena con muchos destinos
	// los pediría una vez por eslabón (plan 011a, §6.7). Se comparte con los
	// parsers hijos y vive solo durante el Parse.
	spCache map[string][]searchindex.SearchParameter
	// reach, si no está vacío, es el tipo del compartimento: una fila solo
	// cuenta por las ramas cuya referencia final puede apuntarle, y las demás
	// se descartan antes de leer su valor (hallazgo 2 del code review 2).
	reach string
}

// params son los SearchParameter de un tipo, leídos una vez por Parse.
func (p *parser) params(rt string) []searchindex.SearchParameter {
	sps, ok := p.spCache[rt]
	if !ok {
		sps = p.defs.SearchParameters(rt)
		p.spCache[rt] = sps
	}
	return sps
}

// param lleva un parámetro a un filtro, a Unknown o a un error.
func (p *parser) param(pos int, prm Param) (*Filter, *Unknown, error) {
	code, mod, _ := strings.Cut(prm.Key, ":")
	// _has antes que la búsqueda del código: no es un código, y en R4B y R5 el
	// package trae uno sin expresión que no cambia la gramática (ADR-012, D2).
	if code == hasKeyword {
		return p.has(pos, prm)
	}
	if i := strings.Index(prm.Key, chainSeparator); i >= 0 {
		return p.chain(pos, prm, i)
	}
	if controlParameters[code] {
		// Solo llega aquí un parámetro de control dentro de una cadena, un _has
		// o la fila de un compartimento: los de la entrada los toma control.
		return nil, nil, fmt.Errorf("%w: %s is a control parameter, it does not filter the target", ErrInvalidValue, code)
	}
	sp, unk, err := p.lookup(pos, prm, code, mod)
	if sp == nil {
		return nil, unk, err
	}
	return p.leaf(pos, prm, code, mod, *sp)
}

// lookup busca el código entre los parámetros del tipo. Sin él, el parámetro
// es un error (conflicto sin resolver, parámetro de todos los recursos sin
// definición) o Unknown.
func (p *parser) lookup(pos int, prm Param, code, mod string) (*searchindex.SearchParameter, *Unknown, error) {
	sp, ok := p.find(code)
	if ok {
		return &sp, nil, nil
	}
	for _, c := range p.defs.Conflicts() {
		if c.ResourceType == p.rt && c.Code == code && c.Rule == searchindex.ConflictUnresolved {
			return nil, nil, fmt.Errorf("%w: %s", ErrAmbiguous, code)
		}
	}
	// Después de los conflictos: uno sin resolver conserva ErrAmbiguous (D4).
	if allResourceParameters[code] {
		return nil, nil, fmt.Errorf("%w: %s has no definition in this FHIR version", ErrUnsupportedParameter, code)
	}
	return nil, &Unknown{Pos: pos, Key: prm.Key, Code: code, Modifier: mod, Value: prm.Value}, nil
}

// leaf lee un parámetro simple: con su modificador y sus valores.
func (p *parser) leaf(pos int, prm Param, code, mod string, sp searchindex.SearchParameter) (*Filter, *Unknown, error) {
	if p.reach != "" && !(sp.Type == tReference && slices.Contains(sp.Targets, p.reach)) {
		return nil, nil, fmt.Errorf("%w: %s.%s cannot reference %s", errNotReaching, p.rt, code, p.reach)
	}
	if err := p.supported(sp); err != nil {
		return nil, nil, err
	}
	f := &Filter{Pos: pos, Key: prm.Key, Code: code, Param: sp, Modifier: mod}
	if mod == modMissing {
		if _, ok := lookupModifier(p.fam, sp.Type, modMissing); !ok {
			return nil, nil, fmt.Errorf("%w: :%s on a %s parameter", ErrInvalidModifier, mod, sp.Type)
		}
		switch prm.Value {
		case "true", "false":
			b := prm.Value == "true"
			f.Missing = &b
			return f, nil, nil
		}
		return nil, nil, fmt.Errorf("%w: %q", ErrInvalidMissing, prm.Value)
	}
	if mod != "" {
		row, ok := lookupModifier(p.fam, sp.Type, mod)
		switch {
		case ok:
			switch row.State {
			case stateError:
				return nil, nil, fmt.Errorf("%w: :%s on %s (%s)", ErrUnsupportedModifier, mod, sp.Type, row.Section)
			}
		case sp.Type == tReference && slices.Contains(sp.Targets, mod):
			f.TypeModifier = true
		default:
			return nil, nil, fmt.Errorf("%w: :%s on a %s parameter", ErrInvalidModifier, mod, sp.Type)
		}
	}
	if err := escape.Validate(prm.Value); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidValue, err)
	}
	if sp.Type == tReference && (mod == modAbove || mod == modBelow) {
		// El recorrido de :above y :below sobre una referencia (D7): las
		// jerarquías de los tipos destino, si las hay (un `:below` con un
		// canonical no las necesita y las deja vacías).
		f.Hierarchy, _ = p.hierarchiesOf(sp)
	}
	// Reference con :below y composites no se dividen igual que el resto; el
	// OR es la coma sin escapar para todos (R4 §3.1.1.7).
	for _, raw := range escape.SplitOR(prm.Value) {
		if mod == "" && sp.Type == tURI && sp.Code == searchindex.CanonicalURLCode && escape.HasPipe(raw) {
			v, vsp, applies, err := p.canonicalURL(raw)
			if err != nil {
				return nil, nil, err
			}
			if applies {
				f.VersionParam = vsp
				f.Values = append(f.Values, v)
				continue
			}
		}
		v, err := p.value(sp, mod, f.TypeModifier, raw)
		if err != nil {
			return nil, nil, err
		}
		f.Values = append(f.Values, v)
	}
	return f, nil, nil
}

func (p *parser) find(code string) (searchindex.SearchParameter, bool) {
	for _, sp := range p.sps {
		if sp.Code == code {
			return ownedSP(sp), true
		}
	}
	return searchindex.SearchParameter{}, false
}

// ownedSP copia las listas de un SearchParameter del caché del Parse: cada hoja
// de la consulta es dueña de las suyas, y cambiar una no cambia a otra ni a las
// que lee el resto del Parse (Param.Targets, Components, etc.).
func ownedSP(sp searchindex.SearchParameter) searchindex.SearchParameter {
	sp.Base = slices.Clone(sp.Base)
	sp.Targets = slices.Clone(sp.Targets)
	sp.Components = slices.Clone(sp.Components)
	sp.Comparator = slices.Clone(sp.Comparator)
	sp.Modifier = slices.Clone(sp.Modifier)
	return sp
}

// supported rechaza los parámetros que el 010 no consulta: sin expression, en
// Unsupported del extractor, o de tipo special (D10).
func (p *parser) supported(sp searchindex.SearchParameter) error {
	switch {
	case sp.Type == tSpecial && !searchindex.IsNearParameter(sp):
		return fmt.Errorf("%w: %s is a special parameter", ErrUnsupportedParameter, sp.Code)
	case sp.Expression == "":
		return fmt.Errorf("%w: %s has no expression", ErrUnsupportedParameter, sp.Code)
	}
	for _, u := range p.unsupported {
		if u.Param == sp.Code && u.URL == sp.URL && u.ValueType == "" {
			return fmt.Errorf("%w: %s: %s", ErrUnsupportedParameter, sp.Code, u.Reason)
		}
	}
	return nil
}

// value lee un valor del OR según el tipo del parámetro y el modificador.
func (p *parser) value(sp searchindex.SearchParameter, mod string, typed bool, raw string) (Value, error) {
	switch sp.Type {
	case tComposite:
		return p.composite(sp, raw)
	case tNumber, tDate, tQuantity:
		return p.prefixed(sp, raw)
	case tString:
		return stringValue(raw)
	case tURI:
		switch mod {
		case modAbove, modBelow:
			if strings.HasPrefix(strings.ToLower(raw), "urn:") {
				// §3.1.1.4.9: se aplican a URL, no a URN.
				return Value{}, fmt.Errorf("%w: :%s does not apply to a URN: %q", searchindex.ErrInvalidValue, mod, raw)
			}
		}
		u, err := searchindex.ParseURIValue(raw)
		return Value{URI: &u}, err
	case tToken:
		return p.token(mod, raw)
	case tReference:
		return p.reference(sp, mod, typed, raw)
	case tSpecial:
		if searchindex.IsNearParameter(sp) {
			return p.near(raw)
		}
	}
	return Value{}, fmt.Errorf("%w: %s", ErrUnsupportedParameter, sp.Type)
}

func stringValue(raw string) (Value, error) {
	text := escape.Unescape(raw)
	if text == "" {
		return Value{}, fmt.Errorf("%w: empty string value", searchindex.ErrInvalidValue)
	}
	return Value{String: &StringValue{Text: text, Normalized: searchindex.NormalizeString(text)}}, nil
}

func (p *parser) token(mod, raw string) (Value, error) {
	switch mod {
	case modText, modCodeText:
		return stringValue(raw)
	case modOfType:
		o, err := searchindex.ParseOfTypeValue(raw)
		return Value{OfType: &o}, err
	case modIn, modNotIn:
		u, err := searchindex.ParseURIValue(raw)
		return Value{URI: &u}, err
	}
	t, err := searchindex.ParseTokenValue(raw)
	if err != nil {
		return Value{}, err
	}
	if (mod == modAbove || mod == modBelow) && !t.HasCode {
		return Value{}, fmt.Errorf("%w: :%s needs a code: %q", searchindex.ErrInvalidValue, mod, raw)
	}
	return Value{Token: &t}, nil
}

// isTypeName: la gramática de un nombre de tipo de recurso. El parser de
// consulta no tiene el modelo; un tipo que no exista no casa con nada.
func isTypeName(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func (p *parser) reference(sp searchindex.SearchParameter, mod string, typed bool, raw string) (Value, error) {
	switch {
	case mod == modIdentifier:
		t, err := searchindex.ParseTokenValue(raw)
		if err != nil {
			return Value{}, err
		}
		if !t.HasCode && !t.HasSystem {
			return Value{}, fmt.Errorf("%w: empty identifier", searchindex.ErrInvalidValue)
		}
		return Value{Token: &t}, nil
	case mod == modText || mod == modCodeText:
		return stringValue(raw)
	}
	rv, err := searchindex.ParseReferenceValueFor(raw, isTypeName, p.version)
	if err != nil {
		return Value{}, err
	}
	rv.Reference = p.localFragment(rv.Reference)
	switch {
	case typed && !rv.IDOnly:
		// §3.1.1.4.12: con :[type] el valor es solo el id («subject:Patient=123»).
		return Value{}, fmt.Errorf("%w: %q: with a type modifier the value is an id", searchindex.ErrInvalidValue, raw)
	case mod == modAbove && matchRulesByFamily[p.fam].aboveCanonicalNeedsScheme && rv.Reference.Kind == searchindex.KindCanonical:
		// R5 §3.2.1.5.5.1: :above sobre un canonical sería una comparación de
		// versiones, que exige un esquema de versiones conocido; el índice no
		// lo guarda (ADR-013).
		return Value{}, fmt.Errorf("%w: :above on a canonical needs a known version scheme: %q", ErrUnsupportedParameter, raw)
	case mod == modBelow && p.isLocalAbsolute(rv.Reference):
		// Una URL absoluta de este servidor es la jerarquía del recurso, igual
		// que la relativa; sin jerarquías publicadas no se adivina, ni se deja
		// casar solo por igualdad. Si el parámetro no tiene jerarquía, o la
		// URL es de otro tipo, es un canonical (fase A): Match lo resuelve.
		if _, err := p.hierarchiesOf(sp); errors.Is(err, ErrUnsupportedModifier) {
			return Value{}, fmt.Errorf("%w: :%s on %s: %q", err, mod, sp.Code, raw)
		}
	case mod == modAbove,
		mod == modBelow && rv.Reference.Kind != searchindex.KindAbsolute && rv.Reference.Kind != searchindex.KindCanonical:
		// Un canonical, con versión (parcial o no) o sin ella, es de la fase A
		// (R4 §3.1.1.4.13, R5 §3.2.1.6.2); lo demás es la jerarquía del tipo
		// destino (R4 §3.1.1.4.14, R5 §3.2.1.6.3; plan 011b, D7, ADR-013).
		hs, err := p.hierarchiesOf(sp)
		if err != nil {
			return Value{}, fmt.Errorf("%w: :%s on %s: %q", err, mod, sp.Code, raw)
		}
		// Con fragmento, Type es el del contenedor y el tipo del hijo no se conoce al
		// leer: la elegibilidad la juzga Match (plan 012, D3).
		if t := rv.Reference.Type; t != "" && rv.Reference.Fragment == "" && !slices.ContainsFunc(hs, func(h searchindex.Hierarchy) bool { return h.ResourceType == t }) {
			return Value{}, fmt.Errorf("%w: :%s on %s: %s is not a hierarchy of %s: %q", ErrInvalidValue, mod, sp.Code, t, sp.Code, raw)
		}
	}
	return Value{Reference: &rv}, nil
}

// localFragment lee como un contenido de otro recurso (`Tipo/id#hijo`, R5
// §2.1.3.0.12) una URL absoluta con fragmento y sin versión cuya ruta es
// `Tipo/id[/_history/v]` bajo una de las base del servidor; con otra base sigue
// siendo un canonical con fragmento (plan 012, D3).
func (p *parser) localFragment(r searchindex.Reference) searchindex.Reference {
	if r.Kind != searchindex.KindCanonical || r.Fragment == "" || r.Version != "" || !searchindex.QualifiedContainedReferences(p.version) {
		return r
	}
	h := searchindex.ParseReference(r.URL, isTypeName)
	if h.Kind != searchindex.KindAbsolute || h.Type == "" || h.ID == "" || !p.isLocalAbsolute(h) {
		return r
	}
	h.Fragment, h.URL = r.Fragment, r.URL+"#"+r.Fragment
	return h
}

// isLocalAbsolute dice si la referencia es una URL absoluta cuya base es una de
// las del servidor (opción Base): la misma regla de Match.
func (p *parser) isLocalAbsolute(r searchindex.Reference) bool {
	if r.Kind != searchindex.KindAbsolute {
		return false
	}
	base := make([]string, len(p.cfg.base))
	for i, b := range p.cfg.base {
		base[i] = strings.TrimRight(b, "/")
	}
	_, ok := (&matcher{base: base}).local(r)
	return ok
}

// allowedPrefix valida el prefijo contra los nueve y contra el comparator del
// parámetro (ADR-011).
func allowedPrefix(sp searchindex.SearchParameter, prefix string) error {
	if prefix == "" {
		return nil
	}
	if !slices.Contains(searchindex.Prefixes, prefix) {
		return fmt.Errorf("%w: %q is not a prefix", ErrInvalidPrefix, prefix)
	}
	if !slices.Contains(sp.Comparator, prefix) {
		return fmt.Errorf("%w: %s does not declare %q in its comparator", ErrInvalidPrefix, sp.Code, prefix)
	}
	return nil
}

// prefixed lee un valor de number, date o quantity, con su prefijo.
func (p *parser) prefixed(sp searchindex.SearchParameter, raw string) (Value, error) {
	prefix, rest, err := searchindex.SplitPrefix(raw)
	if err != nil {
		return Value{}, err
	}
	if err := allowedPrefix(sp, prefix); err != nil {
		return Value{}, err
	}
	v := Value{Prefix: prefix}
	switch sp.Type {
	case tDate:
		dv, err := searchindex.ParseDateValue(rest, p.version)
		if err != nil {
			return Value{}, err
		}
		r, err := dv.Range(p.cfg.loc)
		if err != nil {
			return Value{}, fmt.Errorf("%w: %q: %w", searchindex.ErrInvalidValue, rest, err)
		}
		d := &DateValue{Value: dv, Range: r}
		if prefix == "ap" {
			d.Approx = approxDate(r, p.cfg.now)
		}
		v.Date = d
	case tNumber:
		n, err := searchindex.ParseNumberValue(rest, p.version)
		if err != nil {
			return Value{}, err
		}
		v.Number = approxNumber(n, prefix)
	default: // quantity
		qv, err := searchindex.ParseQuantityValue(rest, p.version)
		if err != nil {
			return Value{}, err
		}
		v.Quantity = &QuantityValue{QuantityValue: qv, Approx: *approxNumber(qv.Number, prefix)}
	}
	return v, nil
}

func approxNumber(n searchindex.NumberValue, prefix string) *NumberValue {
	out := &NumberValue{NumberValue: n}
	if prefix == "ap" {
		out.ApproxLow, out.ApproxHigh = n.Approx()
	}
	return out
}

// approxDate es el intervalo de ap sobre una fecha (ADR-011): cada límite se
// aleja el 10 % de su distancia a ahora.
func approxDate(r searchindex.DateRange, now time.Time) searchindex.DateRange {
	r.Start = awayFromNow(r.Start, now, -1)
	r.End = awayFromNow(r.End, now, 1)
	return r
}

// awayFromNow mueve t en el sentido dir el 10 % de su distancia a now. La
// distancia se calcula en nanosegundos con math/big: time.Duration satura a
// unos 292 años.
func awayFromNow(t, now time.Time, dir int) time.Time {
	const ns = 1_000_000_000
	total := func(x time.Time) *big.Int {
		v := new(big.Int).Mul(big.NewInt(x.Unix()), big.NewInt(ns))
		return v.Add(v, big.NewInt(int64(x.Nanosecond())))
	}
	d := new(big.Int).Sub(total(t), total(now))
	delta := new(big.Int).Quo(new(big.Int).Abs(d), big.NewInt(10))
	if dir < 0 {
		delta.Neg(delta)
	}
	out := total(t)
	out.Add(out, delta)
	sec, nsec := new(big.Int).DivMod(out, big.NewInt(ns), new(big.Int))
	return time.Unix(sec.Int64(), nsec.Int64()).In(t.Location())
}

// composite lee un valor de composite: los componentes separados por `$`, cada
// uno con la regla del tipo de su SearchParameter, sin modificadores (R4
// §3.1.1.4.17, R5 §3.2.1.5.16).
func (p *parser) composite(sp searchindex.SearchParameter, raw string) (Value, error) {
	parts := escape.SplitComponents(raw)
	if len(parts) != len(sp.Components) {
		return Value{}, fmt.Errorf("%w: %q has %d components, %s has %d", searchindex.ErrInvalidValue, raw, len(parts), sp.Code, len(sp.Components))
	}
	var out Value
	for i, c := range sp.Components {
		csp, ok := p.defs.SearchParameterByURL(c.Definition)
		if !ok {
			return Value{}, fmt.Errorf("%w: %s: component %d (%s) not found", ErrUnsupportedParameter, sp.Code, i+1, c.Definition)
		}
		if csp.Type == tComposite || csp.Type == tSpecial {
			return Value{}, fmt.Errorf("%w: %s: component %d has type %s", ErrUnsupportedParameter, sp.Code, i+1, csp.Type)
		}
		v, err := p.value(csp, "", false, parts[i])
		if err != nil {
			return Value{}, fmt.Errorf("component %d: %w", i+1, err)
		}
		out.Components = append(out.Components, v)
	}
	return out, nil
}
