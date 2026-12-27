package query

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gofhir/searchindex"
)

// MatchOption configura Match.
type MatchOption func(*matchConfig)

type matchConfig struct {
	ctx   context.Context
	term  Terminology
	canon searchindex.QuantityCanonicalizer
	ident *identity
	// identVersion es la versión del contenedor (IdentityVersion).
	identVersion string
	resources    Resources
	notes        func(Note)
	// incIter e incRes son los topes de WithIncludeLimit.
	incIter, incRes int
	hasIncLimit     bool
}

// WithTerminology entrega la terminología que :in, :not-in, :above y :below
// de token necesitan (D9). Sin ella, esos modificadores dan ErrNoTerminology.
func WithTerminology(t Terminology) MatchOption { return func(c *matchConfig) { c.term = t } }

// WithContext es el contexto que Match pasa a la terminología.
func WithContext(ctx context.Context) MatchOption { return func(c *matchConfig) { c.ctx = ctx } }

// WithQuantities es el canonicalizador con que Match convierte la unidad de
// una consulta de cantidad para compararla con la forma canónica que el
// índice guarda (Quantity.Canonical). Sin él, solo casa la misma unidad
// (R4 §3.1.1.4.11: «the search processor may choose to perform a search based
// on canonical units»).
func WithQuantities(c searchindex.QuantityCanonicalizer) MatchOption {
	return func(cfg *matchConfig) { cfg.canon = c }
}

type matcher struct {
	res   searchindex.Result
	base  []string
	rules matchRules
	cfg   matchConfig
	// self es la identidad del recurso que se juzga; nil si no se dio
	// (Identity) o no tiene (ADR-012, D4).
	self *identity
	// container es el recurso que contiene al juzgado, o el juzgado mismo si no
	// es un contenido: desde él se resuelve `#id` (D5b).
	container *container
	// current: solo versiones actuales, la regla de los compartimentos (D7).
	current bool
	// hmemo guarda lo leído por las subidas de jerarquía dentro de un Match
	// (plan 012, D1+D2); lo comparten los matchers de los destinos de una cadena.
	hmemo *hierarchyMemo
}

// Match dice si un recurso, ya extraído, casa con la consulta (plan 010, D8):
// los filtros van con AND y los valores de cada filtro con OR. Lee solo el
// índice, nunca el JSON.
//
// Un false o un true seguros son una respuesta; el error es una de tres cosas:
//   - ErrIndeterminate: el parámetro de algún filtro tiene una advertencia de
//     clase incomplete y el filtro no se puede responder, ni positivo ni
//     negativo;
//   - los errores de la terminología (ErrNoTerminology o los de la interfaz);
//   - ErrInvalidQuery: la Query trae errores de Parse.
//
// Un filtro definitivamente falso gana a uno indeterminado: el AND ya es falso.
func Match(res searchindex.Result, q Query, opts ...MatchOption) (bool, error) {
	if len(q.Errors) > 0 {
		return false, fmt.Errorf("%w: %d parameters failed to parse", ErrInvalidQuery, len(q.Errors))
	}
	fam, err := familyOf(q.FHIRVersion)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrInvalidQuery, err)
	}
	m := &matcher{res: res, base: q.Base, rules: matchRulesByFamily[fam]}
	for _, o := range opts {
		o(&m.cfg)
	}
	if m.cfg.ctx == nil {
		m.cfg.ctx = context.Background()
	}
	if id := m.cfg.ident; id != nil {
		if id.typ != q.ResourceType {
			return false, fmt.Errorf("%w: Identity is %s/%s and the query is on %s", ErrInvalidQuery, id.typ, id.id, q.ResourceType)
		}
		m.self = id
	}
	m.container = &container{typ: q.ResourceType, res: res, self: m.self, version: m.cfg.identVersion}
	if q.Contained == ContainedTrue {
		// «true: search and return only contained resources» (R4 §3.1.1.5.5,
		// R5 §3.2.1.7.8.4): un recurso que no es contenido no se devuelve.
		return false, nil
	}
	// La validez de la consulta no depende del orden de los filtros ni del
	// cortocircuito del AND: se juzgan todos antes de evaluar ninguno.
	return m.judge(q)
}

// complete da ErrIndeterminate si el parámetro tiene una advertencia que no
// es ni una ausencia conocida ni una nota (D2 y D8).
func (m *matcher) complete(code string) error {
	for _, w := range m.res.Warnings {
		if w.Param != code {
			continue
		}
		switch w.Kind {
		case searchindex.WarningNoValue, searchindex.WarningNote:
		default:
			return fmt.Errorf("%w: %s: %s", ErrIndeterminate, code, w.Reason)
		}
	}
	return nil
}

// present dice si el parámetro tiene alguna entrada en el índice.
func (m *matcher) present(f Filter) bool {
	ix := m.res.Index
	switch f.Param.Type {
	case tToken:
		return len(ix.Tokens[f.Code]) > 0
	case tString:
		return len(ix.Strings[f.Code]) > 0
	case tURI:
		return len(ix.URIs[f.Code]) > 0
	case tReference:
		return len(ix.References[f.Code]) > 0
	case tDate:
		return len(ix.Dates[f.Code]) > 0
	case tNumber:
		return len(ix.Numbers[f.Code]) > 0
	case tQuantity:
		return len(ix.Quantities[f.Code]) > 0
	case tComposite:
		return len(ix.Composites[f.Code]) > 0
	case tSpecial:
		return len(ix.Coordinates[f.Code]) > 0
	}
	return false
}

// terminologyModifier: los modificadores de token que necesitan la
// terminología (ADR-010, estado «terminología»).
func terminologyModifier(f Filter) bool {
	if f.Param.Type != tToken {
		return false
	}
	switch f.Modifier {
	case modIn, modNotIn, modAbove, modBelow:
		return true
	}
	return false
}

// validate rechaza un filtro que la especificación no permite, juzgado contra
// las entradas del recurso (el Parse no conoce los tipos del elemento; los dice
// Token.Kind). Un recurso sin entradas del parámetro no se puede juzgar y no se
// rechaza (límite conocido, ADR-010).
func (m *matcher) validate(f Filter) error {
	if f.Chain != nil || f.Has != nil {
		// Los filtros de lo que sigue se juzgan contra el recurso al que llega la
		// cadena, cuando se llega (matcher.eval).
		return nil
	}
	if f.Missing != nil {
		return nil
	}
	if len(f.Values) == 0 {
		return fmt.Errorf("%w: %s has no values", ErrInvalidQuery, f.Key)
	}
	if f.Param.Type != tToken {
		return nil
	}
	entries := m.res.Index.Tokens[f.Code]
	if m.rules.inNeedsValueSet && (f.Modifier == modIn || f.Modifier == modNotIn) {
		// R5 §3.2.1.5.5.7 y §3.2.1.5.5.11: «only tokens targeting value sets are
		// allowed (e.g., a boolean token parameter target is not allowed)».
		for _, e := range entries {
			if !searchindex.TokenTargetsValueSet(e.Kind) {
				return fmt.Errorf("%w: :%s needs a token that targets a value set, not %s (%s)", ErrInvalidQuery, f.Modifier, e.Kind, f.Key)
			}
		}
	}
	for _, v := range f.Values {
		if v.Token == nil || !v.Token.HasSystem {
			continue
		}
		// R4 §3.1.1.4.10, R5 §3.2.1.5.13: en estos tipos «the presence of the pipe
		// symbol SHALL NOT be used - only the [parameter]=[code] form is allowed».
		for _, e := range entries {
			if searchindex.TokenPipeForbidden(e.Kind, m.rules.pipeForbiddenOnID) {
				return fmt.Errorf("%w: the | form is not allowed on a %s token (%s)", ErrInvalidQuery, e.Kind, f.Key)
			}
		}
	}
	return nil
}

func (m *matcher) filter(f Filter) (bool, error) {
	switch {
	case f.Chain != nil:
		return m.chain(f)
	case f.Has != nil:
		return m.has(f)
	}
	if err := m.complete(f.Code); err != nil {
		return false, err
	}
	if f.VersionParam != nil {
		if err := m.complete(f.VersionParam.Code); err != nil {
			return false, err
		}
	}
	if f.Missing != nil {
		return m.present(f) != *f.Missing, nil
	}
	if terminologyModifier(f) && m.cfg.term == nil {
		return false, fmt.Errorf("%w: %s", ErrNoTerminology, f.Key)
	}
	var near []searchindex.Coordinates
	if f.Param.Type == tSpecial {
		// Una posición fuera de rango no casa y da un Note, con el índice
		// escrito antes o después de que Extract la advirtiera (D5).
		near = m.nearEntries(f)
	}
	negated := f.Param.Type == tToken && (f.Modifier == modNot || f.Modifier == modNotIn)
	// Cada valor se evalúa en positivo; :not y :not-in lo niegan según la
	// regla de la versión (matchRules.notNegatesSet, solo para :not).
	var anyTrue, anyFalse bool
	var errs []error
	for _, v := range f.Values {
		var ok bool
		var err error
		if f.Param.Type == tSpecial {
			ok = nearAny(near, v)
		} else {
			ok, err = m.value(f, v)
		}
		switch {
		case err != nil:
			errs = append(errs, err)
		case ok:
			anyTrue = true
		default:
			anyFalse = true
		}
	}
	var out bool
	switch {
	case !negated:
		// OR: un valor que casa basta.
		out = anyTrue
		if !out && len(errs) > 0 {
			return false, errors.Join(errs...)
		}
	case m.rules.notNegatesSet && f.Modifier == modNot:
		// R4 §3.1.1.4.10: «ninguno de los valores». Un valor que casa ya lo
		// hace falso. :not-in no entra aquí: su OR es la regla general (R4
		// §3.1.1.5), la unión de las negaciones por valor.
		out = !anyTrue
		if out && len(errs) > 0 {
			return false, errors.Join(errs...)
		}
	default:
		// R5 §3.2.1.5.5.10: la unión de las negaciones; un valor que no casa
		// basta.
		out = anyFalse
		if !out && len(errs) > 0 {
			return false, errors.Join(errs...)
		}
	}
	return out, nil
}

// value dice si alguna entrada del índice casa con un valor del filtro, en
// positivo (la negación de :not y :not-in es del filtro).
func (m *matcher) value(f Filter, v Value) (bool, error) {
	ix := m.res.Index
	switch f.Param.Type {
	case tToken:
		return m.anyEntry(len(ix.Tokens[f.Code]), func(i int) (bool, error) { return m.token(f.Modifier, ix.Tokens[f.Code][i], v) })
	case tString:
		return m.anyEntry(len(ix.Strings[f.Code]), func(i int) (bool, error) { return str(f.Modifier, ix.Strings[f.Code][i], v), nil })
	case tURI:
		return m.anyEntry(len(ix.URIs[f.Code]), func(i int) (bool, error) {
			if !m.uri(f.Modifier, ix.URIs[f.Code][i], v) {
				return false, nil
			}
			// url=X|v es url=X AND el parámetro de la versión (D6).
			return v.CanonicalVersion == nil || m.hasVersion(f, *v.CanonicalVersion), nil
		})
	case tReference:
		typeMod := ""
		if f.TypeModifier {
			typeMod = f.Modifier
		}
		return m.anyEntry(len(ix.References[f.Code]), func(i int) (bool, error) {
			if len(f.Hierarchy) > 0 && (f.Modifier == modAbove || f.Modifier == modBelow) {
				return m.hierarchical(f, ix.References[f.Code][i], v)
			}
			return m.reference(f.Modifier, typeMod, ix.References[f.Code][i], v), nil
		})
	case tDate:
		return m.anyEntry(len(ix.Dates[f.Code]), func(i int) (bool, error) { return date(v.Prefix, ix.Dates[f.Code][i], v.Date), nil })
	case tNumber:
		return m.anyEntry(len(ix.Numbers[f.Code]), func(i int) (bool, error) { return number(v.Prefix, ix.Numbers[f.Code][i], v.Number), nil })
	case tQuantity:
		return m.anyEntry(len(ix.Quantities[f.Code]), func(i int) (bool, error) { return m.quantity(v.Prefix, ix.Quantities[f.Code][i], v.Quantity) })
	case tComposite:
		return m.anyEntry(len(ix.Composites[f.Code]), func(i int) (bool, error) { return m.composite(ix.Composites[f.Code][i], v) })
	}
	return false, fmt.Errorf("%w: %s has type %s", ErrInvalidQuery, f.Key, f.Param.Type)
}

// anyEntry es el OR sobre las entradas: una que casa basta; si ninguna casa y
// alguna dio error, el error.
func (m *matcher) anyEntry(n int, f func(i int) (bool, error)) (bool, error) {
	var errs []error
	for i := 0; i < n; i++ {
		ok, err := f(i)
		switch {
		case err != nil:
			errs = append(errs, err)
		case ok:
			return true, nil
		}
	}
	return false, errors.Join(errs...)
}

// composite: todos los componentes tienen que casar en la MISMA entrada (R4
// §3.1.1.4.17, R5 §3.2.1.5.16), sin modificadores. Un componente tiene la
// lista de sus valores en el elemento; casa si alguno casa.
func (m *matcher) composite(e searchindex.Composite, v Value) (bool, error) {
	if len(e.Components) != len(v.Components) {
		return false, nil
	}
	for i, qc := range v.Components {
		ok, err := m.anyEntry(len(e.Components[i]), func(j int) (bool, error) { return m.componentValue(e.Components[i][j], qc) })
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// componentValue casa un valor de un componente con el valor de la consulta
// del mismo tipo, con la regla por defecto de su tipo.
func (m *matcher) componentValue(e searchindex.Value, q Value) (bool, error) {
	switch {
	case e.Token != nil && q.Token != nil:
		return m.token("", *e.Token, q)
	case e.String != nil && q.String != nil:
		return str("", *e.String, q), nil
	case e.URI != nil && q.URI != nil:
		return m.uri("", *e.URI, q), nil
	case e.Reference != nil && q.Reference != nil:
		return m.reference("", "", *e.Reference, q), nil
	case e.Date != nil && q.Date != nil:
		return date(q.Prefix, *e.Date, q.Date), nil
	case e.Number != nil && q.Number != nil:
		return number(q.Prefix, *e.Number, q.Number), nil
	case e.Quantity != nil && q.Quantity != nil:
		return m.quantity(q.Prefix, *e.Quantity, q.Quantity)
	}
	return false, nil
}

// --- string (R4 §3.1.1.4.8, R5 §3.2.1.5.5.4 y §3.2.1.5.5.5) -------------------

func str(mod string, e searchindex.String, v Value) bool {
	if v.String == nil {
		return false
	}
	switch mod {
	case modExact:
		return e.Exact == v.String.Text
	case modContains:
		// Un valor que se normaliza a nada (solo marcas combinantes) no
		// restringe: casar con todo sería un ensanchamiento silencioso.
		return v.String.Normalized != "" && strings.Contains(e.Normalized, v.String.Normalized)
	}
	// Por defecto, «equals or starts with», normalizados los dos.
	return v.String.Normalized != "" && strings.HasPrefix(e.Normalized, v.String.Normalized)
}

// textPrefix: el texto de la entrada empieza con el valor, sin distinguir
// mayúsculas ni marcas (R4 §3.1.1.4.10, :text es «a normal string search»).
func textPrefix(v *StringValue, texts ...string) bool {
	if v == nil || v.Normalized == "" {
		return false
	}
	for _, t := range texts {
		if t != "" && strings.HasPrefix(searchindex.NormalizeString(t), v.Normalized) {
			return true
		}
	}
	return false
}

// --- uri (R4 §3.1.1.4.9, R5 §3.2.1.5.5) -------------------------------------

func (m *matcher) uri(mod, e string, v Value) bool {
	if v.URI == nil {
		return false
	}
	q := *v.URI
	switch mod {
	case modBelow:
		return m.descends(q, e)
	case modAbove:
		return m.descends(e, q)
	case modContains:
		n := searchindex.NormalizeString(q)
		return n != "" && strings.Contains(searchindex.NormalizeString(e), n)
	}
	return e == q
}

// descends dice si child es igual a parent o está bajo él: por segmentos de
// ruta en R5, por prefijo de texto en R4 (matchRules.uriBySegments).
//
// En R5 la jerarquía es de la ruta («based on URL path segments», R5
// §3.2.1.5.5.2.4). La consulta (`?`) y el fragmento (`#`) no son segmentos: se
// separan y tienen que ser iguales en los dos valores, sin leerlos como texto
// de ruta (ADR-010). De la ruta, un solo «/» final es la misma ruta que sin él
// y los segmentos vacíos de más cuentan (RFC 3986 §3.3), en los dos lados.
func (m *matcher) descends(parent, child string) bool {
	if !m.rules.uriBySegments {
		return strings.HasPrefix(child, parent)
	}
	pp, pt := splitPathTail(parent)
	cp, ct := splitPathTail(child)
	if pt != ct {
		return false
	}
	p, c := strings.TrimSuffix(pp, "/"), strings.TrimSuffix(cp, "/")
	return c == p || strings.HasPrefix(c, p+"/")
}

// splitPathTail separa la ruta de lo que empieza en el primer «?» o «#».
func splitPathTail(u string) (path, tail string) {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		return u[:i], u[i:]
	}
	return u, ""
}

// --- token (R4 §3.1.1.4.10, R5 §3.2.1.5.5) ---------------------------------

// tokenMatches aplica la forma de la consulta a un token. «If the underlying
// data type is string then the search is not case sensitive» (R4 §3.1.1.4.10,
// R5 §3.2.1.5.13): solo el tipo string, no sus especializaciones (code, id,
// markdown...), que tienen su propia semántica; el predicado vive en la
// ADR-001 (searchindex.TokenCaseInsensitive).
func tokenMatches(e searchindex.Token, t searchindex.TokenValue) bool {
	same := func(a, b string) bool {
		if searchindex.TokenCaseInsensitive(e.Kind) {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	switch {
	case !t.HasSystem: // code
		return same(e.Code, t.Code)
	case t.System == "": // |code: un código sin sistema
		return e.System == "" && same(e.Code, t.Code)
	case !t.HasCode: // sys|: cualquier código del sistema
		return e.System == t.System
	}
	return e.System == t.System && same(e.Code, t.Code)
}

func (m *matcher) token(mod string, e searchindex.Token, v Value) (bool, error) {
	switch mod {
	case modText:
		if m.rules.assignerInText {
			return textPrefix(v.String, e.Text, e.Display, e.AssignerDisplay), nil
		}
		return textPrefix(v.String, e.Text, e.Display), nil
	case modCodeText:
		// R5 §3.2.1.5.5.3: el inicio del código («language:code-text=EN» casa
		// con en y en-AU) y los textos de la tabla de §3.2.1.5.5.
		return textPrefix(v.String, e.Code, e.Text, e.Display), nil
	case modOfType:
		if v.OfType == nil || e.Code != v.OfType.Value {
			return false, nil
		}
		for _, t := range e.Types {
			if t.System == v.OfType.System && t.Code == v.OfType.Code {
				return true, nil
			}
		}
		return false, nil
	case modIn, modNotIn:
		if v.URI == nil || e.Code == "" {
			return false, nil
		}
		return m.cfg.term.InValueSet(m.cfg.ctx, *v.URI, e.System, e.Code)
	case modAbove, modBelow:
		return m.subsumed(mod, e, v)
	}
	if v.Token == nil {
		return false, nil
	}
	return tokenMatches(e, *v.Token), nil
}

// subsumed: :below pide que la entrada esté bajo el concepto de la consulta;
// :above, que lo subsuma (R4 §3.1.1.4.10). Los dos incluyen el concepto mismo.
func (m *matcher) subsumed(mod string, e searchindex.Token, v Value) (bool, error) {
	t := v.Token
	if t == nil || e.Code == "" || (t.HasSystem && e.System != t.System) {
		return false, nil
	}
	if e.Code == t.Code {
		return true, nil
	}
	if mod == modBelow {
		return m.cfg.term.Subsumes(m.cfg.ctx, e.System, t.Code, e.Code)
	}
	return m.cfg.term.Subsumes(m.cfg.ctx, e.System, e.Code, t.Code)
}

// --- reference (R4 §3.1.1.4.12 y §3.1.1.4.13, R5 §3.2.1.5.11) ----------------

// locator es la identidad de un recurso de este servidor: lo que una
// referencia relativa y la absoluta equivalente tienen en común. Con frag es un
// contenido de ese recurso (`Tipo/id#frag`, R5 §2.1.3.0.12): typ, id y version son
// los del contenedor.
type locator struct{ typ, id, version, frag string }

// isBase dice si la URL es una de las base del servidor (opción Base).
func (m *matcher) isBase(url string) bool {
	for _, b := range m.base {
		if b == url {
			return true
		}
	}
	return false
}

// local da la identidad de una referencia en este servidor: la relativa (y el
// elemento de tipo Resource) siempre, la absoluta solo cuando su base es una
// de Base. Sin Base, una relativa y una absoluta no son equivalentes (D8).
func (m *matcher) local(r searchindex.Reference) (locator, bool) {
	switch r.Kind {
	case searchindex.KindRelative, searchindex.KindResource:
		return locator{typ: r.Type, id: r.ID, version: r.Version, frag: r.Fragment}, r.ID != ""
	case searchindex.KindAbsolute:
		if r.Type == "" || r.ID == "" {
			return locator{}, false
		}
		tail := "/" + r.Type + "/" + r.ID
		if r.Version != "" {
			tail += "/_history/" + r.Version
		}
		if r.Fragment != "" {
			tail += "#" + r.Fragment
		}
		base, ok := strings.CutSuffix(r.URL, tail)
		if !ok || !m.isBase(base) {
			return locator{}, false
		}
		return locator{typ: r.Type, id: r.ID, version: r.Version, frag: r.Fragment}, true
	}
	return locator{}, false
}

// entryLocator es local para una entrada del índice, más el contenedor: un `#`
// sin id es el recurso que contiene (R5 §2.1.3.0.10, plan D5b), con el tipo y
// el id del contenedor. Un `#x` es un hermano contenido, que no es un recurso
// de este servidor y nunca es el dueño de nada.
func (m *matcher) entryLocator(e searchindex.Reference) (locator, bool) {
	if e.Kind == searchindex.KindContained && e.ID == "" {
		c := m.container
		if c == nil || c.self == nil || c.self.contained || c.typ == "" || c.self.id == "" {
			return locator{}, false
		}
		return locator{typ: c.typ, id: c.self.id}, true
	}
	return m.local(e)
}

func (m *matcher) reference(mod, typeMod string, e searchindex.Reference, v Value) bool {
	switch mod {
	case modIdentifier:
		if v.Token == nil || (e.IdentifierSystem == "" && e.IdentifierValue == "") {
			return false
		}
		return tokenMatches(searchindex.Token{System: e.IdentifierSystem, Code: e.IdentifierValue}, *v.Token)
	case modText, modCodeText:
		return textPrefix(v.String, e.Display)
	}
	if v.Reference == nil {
		return false
	}
	q := v.Reference.Reference
	qu, qv, qf := q.URL, "", ""
	switch {
	case q.Kind == searchindex.KindCanonical:
		qu, qv, qf = q.CanonicalParts()
	case q.Kind == searchindex.KindURN:
		// Una URN es un URI, y un canonical puede llevar `#fragmento` (datatypes,
		// canonical): `urn:oid:1.2.3#q` se separa como Extract guarda un
		// canonical. Contra una entrada que no es canonical sigue la forma
		// literal de la URN (e.URL con el fragmento), abajo.
		qu, qv, qf = q.CanonicalParts()
	case q.Kind == searchindex.KindContained && q.ID != "":
		// `#x` es también un canonical que es solo un fragmento (references.html,
		// «Canonical Reference and Fragments»): casa con la entrada `#x`.
		qu, qf = "", q.ID
	case q.Kind == searchindex.KindAbsolute && q.Fragment != "":
		// La URL absoluta con fragmento también se compara como un canonical con
		// fragmento (la misma escritura casa contra las dos formas de entrada).
		qu, qf = strings.TrimSuffix(q.URL, "#"+q.Fragment), q.Fragment
	}
	if mod == modBelow {
		// R4 §3.1.1.4.13 y R5 §3.2.1.6.2: un canonical sin versión casa con
		// todas las versiones de esa URL; con una versión, con las que ella
		// cubre (`|1` casa con 1.0 y 1.1), en las tres versiones de FHIR.
		switch e.Kind {
		case searchindex.KindCanonical:
			eu, ev, ef := e.CanonicalParts()
			return eu == qu && ef == qf && (qv == "" || searchindex.CanonicalVersionCovers(qv, ev))
		case searchindex.KindAbsolute:
			// Fuera de este servidor no hay jerarquía: la URL literal completa.
			return withFragment(e.URL, e.Fragment) == withFragment(qu, qf) && qv == ""
		}
		return false
	}
	// Una referencia de consulta relativa, o un id solo, es de este servidor
	// por definición; una absoluta lo es si su base es una de Base.
	ql, qLocal := m.local(q)
	qRelative := qLocal && q.Kind != searchindex.KindAbsolute
	if qLocal {
		if el, ok := m.entryLocator(e); ok && m.sameResource(ql, qRelative, el, typeMod) {
			return true
		}
	}
	if typeMod != "" {
		return false
	}
	// Una URL, una URN o un canonical casan de forma literal.
	switch e.Kind {
	case searchindex.KindCanonical:
		// De un canonical solo `|` da versión (R4 §3.1.1.4.13, R5 §3.2.1.6.2):
		// un `_history/N` que ParseReference leyó en la consulta es parte de la
		// URL, como Extract la guarda.
		eu, ev, ef := e.CanonicalParts()
		return eu == qu && ef == qf && m.sameVersion(qv, ev)
	case searchindex.KindAbsolute, searchindex.KindURN:
		// La URL completa, con el fragmento, en los dos lados: el índice guarda
		// la URL entera y el valor de una URL externa puede llevarlo aparte.
		// La versión de un `_history` va en la URL: la consulta que la lee como
		// canonical con fragmento no la repite en Version.
		return withFragment(e.URL, e.Fragment) == withFragment(q.URL, q.Fragment) && (q.Version == "" || e.Version == q.Version)
	}
	return false
}

// withFragment es la URL con su fragmento, lo lleve ya o no.
func withFragment(url, fragment string) string {
	if fragment == "" || strings.HasSuffix(url, "#"+fragment) {
		return url
	}
	return url + "#" + fragment
}

// sameResource compara dos identidades de este servidor. Con :[type], el tipo
// es el del modificador. Una consulta sin versión casa con una referencia
// versionada solo si la consulta era relativa y la versión lo permite (R5
// §3.2.1.5.11: «it will not match ... Patient/123/_history/1, since the
// original reference was not a relative reference»).
func (m *matcher) sameResource(q locator, qRelative bool, e locator, typeMod string) bool {
	switch {
	case q.id != e.id,
		q.frag != e.frag, // el destino de `Tipo/id#hijo` es el hijo, no el contenedor
		q.typ != "" && q.typ != e.typ,
		typeMod != "" && typeMod != e.typ:
		return false
	case q.version != "":
		return q.version == e.version
	case e.version == "":
		return true
	}
	// La pertenencia a un compartimento compara tipo e id: la versión de la
	// referencia no importa (plan 011a, D7; ADR-012).
	return m.current || (m.rules.unversionedMatchesVersioned && qRelative)
}

// sameVersion compara la versión de un canonical de la consulta con la del
// índice: exacta, o con la regla de la versión parcial donde la
// especificación la define (matchRules.partialCanonicalVersion, plan 011b, D6).
// Una consulta sin versión solo casa con una entrada sin ella.
func (m *matcher) sameVersion(q, e string) bool {
	if m.rules.partialCanonicalVersion {
		return searchindex.CanonicalVersionCovers(q, e)
	}
	return q == e
}

// hasVersion dice si el recurso tiene una versión de negocio que casa con la
// de `url=X|v`: alguna entrada del parámetro de la versión (D6).
func (m *matcher) hasVersion(f Filter, q string) bool {
	if f.VersionParam == nil {
		return false
	}
	for _, t := range m.res.Index.Tokens[f.VersionParam.Code] {
		if m.sameVersion(q, t.Code) {
			return true
		}
	}
	return false
}

// nearAny: alguna posición válida del recurso casa con el valor de near.
func nearAny(entries []searchindex.Coordinates, v Value) bool {
	if v.Near == nil {
		return false
	}
	for _, c := range entries {
		if nearMatches(c, v.Near) {
			return true
		}
	}
	return false
}
