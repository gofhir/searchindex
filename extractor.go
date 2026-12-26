package searchindex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"
	"github.com/shopspring/decimal"
)

// Config configura un Extractor.
type Config struct {
	// Definitions de la versión FHIR y las guías cargadas.
	Definitions Definitions
	// Model es el modelo FHIRPath de la misma versión (p. ej.
	// r4.FHIRPathModel() de gofhir/models). Obligatorio: sin él fhirpath
	// adivina los tipos por la forma del JSON. Tiene que implementar
	// fhirpath.ElementOrder, que la búsqueda string necesita.
	Model fhirpath.Model
	// CacheSize es el máximo de expresiones compiladas en memoria (LRU). Cero
	// usa defaultCacheSize.
	CacheSize int
	// MaxCollectionSize es el límite de elementos de una colección de
	// fhirpath. Cero usa defaultMaxCollectionSize. Una expresión que lo supera
	// es una advertencia y el parámetro queda sin valores en ese recurso.
	MaxCollectionSize int
	// Quantities da la forma canónica UCUM de las cantidades (opcional; p. ej.
	// el subpaquete ucum). Sin él, Quantity.Canonical queda en nil.
	Quantities QuantityCanonicalizer
}

// QuantityCanonicalizer convierte una cantidad UCUM a su forma canónica. ok es
// false si la unidad no la tiene (no es UCUM, o no tiene conversión
// racional). Tiene que ser seguro para uso concurrente.
type QuantityCanonicalizer interface {
	Canonical(value decimal.Decimal, code string) (c CanonicalQuantity, ok bool)
}

// defaultCacheSize supera las expresiones distintas de los SearchParameter de
// cualquier versión núcleo (~1.400), con margen para las guías.
const defaultCacheSize = 4096

// defaultMaxCollectionSize reemplaza el límite por defecto de fhirpath
// (10.000), que dejaba sin patient a Provenance de Synthea con hasta 16.326
// target. Las expresiones vienen de los packages oficiales, ninguna multiplica
// elementos y el recurso ya está en memoria: el límite solo protege contra un
// recurso absurdo (decisión del usuario, 18-10-2026, plan 001 §7).
const defaultMaxCollectionSize = 1_000_000

// Extractor calcula los valores de búsqueda de un recurso. Es seguro para uso
// concurrente.
type Extractor struct {
	defs     Definitions
	model    fhirpath.Model
	order    fhirpath.ElementOrder
	cache    *fhirpath.ExpressionCache
	resolver *resolver
	// qualified: la versión entiende `Tipo/id#hijo` (plan 012, D3).
	qualified bool
	opts      []fhirpath.EvalOption
	canon     QuantityCanonicalizer
	// composites son los composites de las definiciones, resueltos en New.
	composites map[string]compositeDef

	mu          sync.Mutex
	unsupported map[unsupportedKey]Unsupported
}

// unsupportedKey identifica una entrada de Unsupported: un par SearchParameter–tipo
// de valor, o un conflicto sin resolver (el código y el conjunto de URL, plan 006).
type unsupportedKey struct{ param, urls, url, valueType string }

// New valida la configuración y crea un Extractor. Las expresiones se compilan
// la primera vez que se usan. Los composites cuyos componentes no se pueden
// resolver quedan en Unsupported desde aquí (plan 004).
func New(cfg Config) (*Extractor, error) {
	if cfg.Definitions == nil {
		return nil, errors.New("searchindex: Config.Definitions is required")
	}
	if cfg.Model == nil {
		return nil, errors.New("searchindex: Config.Model is required")
	}
	order, ok := cfg.Model.(fhirpath.ElementOrder)
	if !ok {
		return nil, errors.New("searchindex: Config.Model must implement fhirpath.ElementOrder")
	}
	if vm, ok := cfg.Model.(fhirpath.VersionedModel); ok && vm.FHIRVersion() != cfg.Definitions.FHIRVersion() {
		return nil, fmt.Errorf("searchindex: model is FHIR %s but definitions are FHIR %s", vm.FHIRVersion(), cfg.Definitions.FHIRVersion())
	}
	qualified := qualifiedContainedFor(cfg.Definitions.FHIRVersion())
	size := cfg.CacheSize
	if size <= 0 {
		size = defaultCacheSize
	}
	x := &Extractor{
		defs:        cfg.Definitions,
		model:       cfg.Model,
		order:       order,
		cache:       fhirpath.NewExpressionCache(size),
		resolver:    &resolver{isResource: cfg.Model.IsResource, qualified: qualified},
		qualified:   qualified,
		unsupported: map[unsupportedKey]Unsupported{},
		canon:       cfg.Quantities,
	}
	x.opts = []fhirpath.EvalOption{fhirpath.WithModel(x.model), fhirpath.WithResolver(x.resolver)}
	limit := cfg.MaxCollectionSize
	if limit <= 0 {
		limit = defaultMaxCollectionSize
	}
	x.opts = append(x.opts, fhirpath.WithMaxCollectionSize(limit))
	x.checkComposites()
	x.checkConflicts()
	return x, nil
}

// Extract calcula los valores de búsqueda de un recurso. Solo falla si el JSON
// no es un objeto o su resourceType no coincide con resourceType; cualquier
// otro problema queda en Result.Warnings (del dato) o en Unsupported (de la
// definición).
//
// loc es la zona en que se leen las fechas sin zona horaria (la del tenant).
// Si es nil, se usa UTC: un llamador que olvide pasar la zona del tenant indexa
// los días en UTC (plan 002 §6).
func (x *Extractor) Extract(resourceType string, resource []byte, loc *time.Location) (Result, error) {
	// json.html: el recurso es un único objeto JSON; fhirpath acepta texto
	// después del objeto, así que se valida antes.
	if !json.Valid(resource) {
		return Result{}, errors.New("searchindex: invalid JSON")
	}
	doc, err := fhirpath.NewDocument(resource)
	if err != nil {
		return Result{}, fmt.Errorf("searchindex: %w", err)
	}
	rt, ok := types.NewObjectValue(resource).ReadString(resourceTypeKey)
	if !ok {
		return Result{}, errors.New("searchindex: resource is not an object with resourceType")
	}
	if rt != resourceType {
		return Result{}, fmt.Errorf("searchindex: expected %s, resource is %s", resourceType, rt)
	}

	var res Result
	opts, probe := x.evalOptions(nil)
	for _, sp := range x.defs.SearchParameters(resourceType) {
		x.extractParam(doc, sp, loc, &res, opts, probe)
	}
	x.extractContained(resource, resourceType, loc, &res)
	return res, nil
}

// extractContained indexa cada recurso contenido con los parámetros de su
// tipo, por su id local (plan 011, D5b). Un contenido sin id no se puede
// referir, pero sí buscar (plan 011b, D8): se guarda por su posición en
// Result.ContainedAt; con un id repetido (inválido) queda el primero. Un
// contenedor sin contenidos es la mayoría de los recursos: se evita leer su
// JSON de nuevo.
//
// Una referencia `#x` dentro de un contenido nombra a un hermano suyo, y `#` al
// contenedor (R5 references.html §2.1.3.0.10): el contenido se evalúa solo, sin
// sus hermanos, así que el resolvedor de esa evaluación los conoce (D5b).
func (x *Extractor) extractContained(resource []byte, resourceType string, loc *time.Location, res *Result) {
	res.ContainedIndexed = true
	res.ContainedByPosition = true
	// Un tipo sin el elemento (el modelo no lo conoce) no tiene contenidos: se
	// sale sin leer el recurso, que puede pesar decenas de MB.
	if x.model.TypeOf(containedPath(resourceType)) == "" {
		return
	}
	// La clave puede venir escapada («cont\u0061ined»): con un escape en el JSON
	// el atajo no prueba que no haya contenidos, y se lee el objeto.
	if !bytes.Contains(resource, containedKey) && !bytes.Contains(resource, jsonEscape) {
		return
	}
	// Se lee la clave de nivel superior sobre los bytes del recurso, sin copiarlo:
	// cada elemento es una porción del JSON original.
	top := types.NewObjectValue(resource)
	type item struct {
		raw     []byte
		id, typ string
		pos     int
	}
	var found []item
	containedTypes := map[string]string{}
	for pos, v := range top.GetCollection(containedElement) {
		obj, ok := v.(*types.ObjectValue)
		if !ok {
			continue
		}
		id, hasID := obj.ReadString(idElement)
		typ, hasType := obj.ReadString(resourceTypeKey)
		if !hasType {
			continue
		}
		if !hasID {
			found = append(found, item{obj.Data(), "", typ, pos})
			continue
		}
		if _, dup := containedTypes[id]; dup {
			continue
		}
		containedTypes[id] = typ
		found = append(found, item{obj.Data(), id, typ, pos})
	}
	if len(found) == 0 {
		return
	}
	// El id del contenedor (puede faltar: un recurso aún sin id): `#` resuelve a
	// su tipo y su id (R5 §2.1.3.0.10; R4: «the reference is "#"»).
	containerID, _ := top.ReadString(idElement)
	opts, probe := x.evalOptions(&containedResolver{container: resourceType, containerID: containerID, contained: containedTypes})
	for _, it := range found {
		doc, err := fhirpath.NewDocument(it.raw)
		if err != nil {
			continue
		}
		var sub Result
		for _, sp := range x.defs.SearchParameters(it.typ) {
			x.extractParam(doc, sp, loc, &sub, opts, probe)
		}
		cr := ContainedResource{Type: it.typ, Index: sub.Index, Warnings: sub.Warnings}
		if it.id == "" {
			if res.ContainedAt == nil {
				res.ContainedAt = map[int]ContainedResource{}
			}
			res.ContainedAt[it.pos] = cr
			continue
		}
		if res.Contained == nil {
			res.Contained = map[string]ContainedResource{}
		}
		res.Contained[it.id] = cr
	}
}

// evalOptions arma las opciones de una evaluación. Con una versión que entiende
// `Tipo/id#hijo`, el resolvedor lleva una sonda que anota esas referencias (D3);
// cr, si no es nil, es el resolvedor de un recurso contenido, sobre el base.
func (x *Extractor) evalOptions(cr *containedResolver) ([]fhirpath.EvalOption, *fragmentProbe) {
	var base fhirpath.ReferenceResolver = x.resolver
	var probe *fragmentProbe
	if x.qualified {
		probe = &fragmentProbe{}
		base = &probingResolver{base: x.resolver, probe: probe}
	}
	if cr == nil {
		if probe == nil {
			return x.opts, nil
		}
		return append(slices.Clip(x.opts), fhirpath.WithResolver(base)), probe
	}
	cr.base = base
	return append(slices.Clip(x.opts), fhirpath.WithResolver(cr)), probe
}

func (x *Extractor) extractParam(doc *fhirpath.Document, sp SearchParameter, loc *time.Location, res *Result, opts []fhirpath.EvalOption, probe *fragmentProbe) {
	switch sp.Type {
	case paramToken, paramString, paramURI, paramReference, paramDate, paramNumber, paramQuantity, paramSpecial:
	case paramComposite:
		x.composite(doc, sp, loc, res, opts)
		return
	default:
		x.unsupport(sp, "", "parameter type not implemented yet")
		return
	}
	col, ok := x.evaluate(doc, sp, res, opts, probe)
	if !ok {
		return
	}
	warn := func(reason, value string) {
		res.Warnings = append(res.Warnings, newWarning(sp.Code, sp.Expression, reason, value))
	}
	sink := valueSink{
		token:     func(t Token) { res.Index.addToken(sp.Code, t) },
		str:       func(s String) { res.Index.addString(sp.Code, s) },
		uri:       func(u string) { res.Index.addURI(sp.Code, u) },
		reference: func(r Reference) { res.Index.addReference(sp.Code, r) },
		date:      func(d DateRange) { res.Index.addDate(sp.Code, d) },
		number:    func(n Number) { res.Index.addNumber(sp.Code, n) },
		quantity:  func(q Quantity) { res.Index.addQuantity(sp.Code, q) },
		warn:      warn,
	}
	for _, v := range col {
		if v.Type() == typeUnresolved {
			warn(reasonUnresolved(typeUnresolved), rawValue(v))
			continue
		}
		var out outcome
		var reason string
		if sp.Type == paramSpecial {
			out = coordinates(v, func(c Coordinates) { res.Index.addCoordinates(sp.Code, c) },
				func(reason string) { warn(reason, rawValue(v)) })
		} else {
			out, reason = x.value(sp.Type, v, loc, sink)
		}
		switch out {
		case unsupported:
			x.unsupport(sp, v.Type(), "value type not supported for "+sp.Type+" (ADR-001)")
		case empty:
			warn(reasonNoEntries(v.Type()), rawValue(v))
		}
		if reason != "" {
			res.warn(sp, reason)
		}
	}
}

// evaluate evalúa la expresión del parámetro. Lo que no se puede evaluar va a
// Unsupported (de la definición) o a las advertencias (del dato).
func (x *Extractor) evaluate(doc *fhirpath.Document, sp SearchParameter, res *Result, opts []fhirpath.EvalOption, probe *fragmentProbe) (types.Collection, bool) {
	if sp.Expression == "" {
		x.unsupport(sp, "", "SearchParameter without expression")
		return nil, false
	}
	expr, err := x.cache.Get(sp.Expression)
	if err != nil {
		x.unsupport(sp, "", "expression does not compile: "+err.Error())
		return nil, false
	}
	if probe != nil {
		probe.hit = false
	}
	col, err := doc.EvaluateWithOptions(expr, opts...)
	if err != nil {
		res.warn(sp, reasonEvaluationPrefix+err.Error())
		return nil, false
	}
	if probe != nil && probe.hit {
		// El filtro de tipo no pudo decidir el tipo de un hijo contenido de otro
		// recurso: el índice de este parámetro puede estar incompleto.
		res.warn(sp, reasonFragmentTarget)
	}
	return col, true
}

// valueSink recibe lo que produce la regla del tipo de un parámetro: el
// índice, para un parámetro simple, o la lista de un componente.
type valueSink struct {
	token     func(Token)
	str       func(String)
	uri       func(string)
	reference func(Reference)
	date      func(DateRange)
	number    func(Number)
	quantity  func(Quantity)
	warn      func(reason, value string)
}

// value aplica a un valor la regla de la ADR-001 del tipo de parámetro. El
// motivo devuelto es una advertencia sin valor (referencias).
func (x *Extractor) value(paramType string, v types.Value, loc *time.Location, sink valueSink) (outcome, string) {
	switch paramType {
	case paramToken:
		return x.token(v, sink.token), ""
	case paramString:
		return x.str(v, sink.str), ""
	case paramURI:
		return x.uri(v, sink.uri), ""
	case paramReference:
		return x.ref(v, sink.reference)
	case paramDate:
		return x.date(v, dateSink{loc: loc, add: sink.date, warn: func(reason string) { sink.warn(reason, rawValue(v)) }}), ""
	case paramNumber:
		return x.number(v, sink.number), ""
	case paramQuantity:
		return x.quantity(v, quantitySink{add: sink.quantity, warn: func(reason string) { sink.warn(reason, rawValue(v)) }}), ""
	}
	return unsupported, ""
}

// Unsupported lista los pares SearchParameter–tipo de valor que este Extractor
// encontró y no sabe indexar, y los códigos con definiciones en conflicto sin
// resolver (una entrada por código y conjunto de URL, con ResourceTypes y URLs),
// ordenados por Code, URL, tipo de valor y URLs. Crece a medida que llegan
// recursos con tipos nuevos; cada par aparece una vez.
func (x *Extractor) Unsupported() []Unsupported {
	x.mu.Lock()
	out := make([]Unsupported, 0, len(x.unsupported))
	for _, u := range x.unsupported {
		u.URLs = slices.Clone(u.URLs)
		u.ResourceTypes = slices.Clone(u.ResourceTypes)
		out = append(out, u)
	}
	x.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Param != out[j].Param {
			return out[i].Param < out[j].Param
		}
		if out[i].URL != out[j].URL {
			return out[i].URL < out[j].URL
		}
		if out[i].ValueType != out[j].ValueType {
			return out[i].ValueType < out[j].ValueType
		}
		return slices.Compare(out[i].URLs, out[j].URLs) < 0
	})
	return out
}

func (x *Extractor) unsupport(sp SearchParameter, valueType, reason string) {
	k := unsupportedKey{param: sp.Code, url: sp.URL, valueType: valueType}
	x.mu.Lock()
	defer x.mu.Unlock()
	if _, seen := x.unsupported[k]; !seen {
		x.unsupported[k] = Unsupported{Param: sp.Code, URL: sp.URL, ParamType: sp.Type, ValueType: valueType, Expression: sp.Expression, Reason: reason}
	}
}

// checkConflicts agrega a Unsupported los (tipo, código) sin resolver de las
// definiciones (plan 006, ADR-009): ninguno de los candidatos se indexa. Hay una
// entrada por código y conjunto de URL, con todos los tipos afectados, no una por
// tipo. URL queda vacío: la entrada no es de una definición.
func (x *Extractor) checkConflicts() {
	const reason = "conflicting SearchParameter definitions"
	for _, c := range x.defs.Conflicts() {
		if c.Rule != ConflictUnresolved {
			continue
		}
		urls := slices.Clone(c.URLs)
		sort.Strings(urls)
		k := unsupportedKey{param: c.Code, urls: fmt.Sprintf("%q", urls)}
		u, seen := x.unsupported[k]
		if !seen {
			u = Unsupported{Param: c.Code, Reason: reason, URLs: urls, ParamType: x.commonType(urls)}
		}
		u.ResourceTypes = append(u.ResourceTypes, c.ResourceType)
		sort.Strings(u.ResourceTypes)
		x.unsupported[k] = u
	}
}

// commonType es el tipo de parámetro que comparten todas las candidatas, o
// vacío si difieren o alguna no se resuelve.
func (x *Extractor) commonType(urls []string) string {
	typ := ""
	for i, u := range urls {
		sp, ok := x.defs.SearchParameterByURL(u)
		if !ok || (i > 0 && sp.Type != typ) {
			return ""
		}
		typ = sp.Type
	}
	return typ
}

// rawValue es el JSON de un valor, para las advertencias.
func rawValue(v types.Value) string {
	if o, ok := types.ElementOf(v); ok {
		return string(o.Data())
	}
	return v.String()
}

func (r *Result) warn(sp SearchParameter, reason string) {
	r.Warnings = append(r.Warnings, newWarning(sp.Code, sp.Expression, reason, ""))
}

func (ix *Index) addToken(code string, t Token) {
	if ix.Tokens == nil {
		ix.Tokens = map[string][]Token{}
	}
	ix.Tokens[code] = append(ix.Tokens[code], t)
}

func (ix *Index) addString(code string, s String) {
	if ix.Strings == nil {
		ix.Strings = map[string][]String{}
	}
	ix.Strings[code] = append(ix.Strings[code], s)
}

func (ix *Index) addURI(code, u string) {
	if ix.URIs == nil {
		ix.URIs = map[string][]string{}
	}
	ix.URIs[code] = append(ix.URIs[code], u)
}

func (ix *Index) addDate(code string, d DateRange) {
	if ix.Dates == nil {
		ix.Dates = map[string][]DateRange{}
	}
	ix.Dates[code] = append(ix.Dates[code], d)
}

func (ix *Index) addNumber(code string, n Number) {
	if ix.Numbers == nil {
		ix.Numbers = map[string][]Number{}
	}
	ix.Numbers[code] = append(ix.Numbers[code], n)
}

func (ix *Index) addQuantity(code string, q Quantity) {
	if ix.Quantities == nil {
		ix.Quantities = map[string][]Quantity{}
	}
	ix.Quantities[code] = append(ix.Quantities[code], q)
}

func (ix *Index) addComposite(code string, c Composite) {
	if ix.Composites == nil {
		ix.Composites = map[string][]Composite{}
	}
	ix.Composites[code] = append(ix.Composites[code], c)
}

func (ix *Index) addCoordinates(code string, c Coordinates) {
	if ix.Coordinates == nil {
		ix.Coordinates = map[string][]Coordinates{}
	}
	ix.Coordinates[code] = append(ix.Coordinates[code], c)
}

func (ix *Index) addReference(code string, r Reference) {
	if ix.References == nil {
		ix.References = map[string][]Reference{}
	}
	ix.References[code] = append(ix.References[code], r)
}

// parse analiza una referencia con los tipos de recurso del modelo.
func (x *Extractor) parse(ref string) Reference {
	return parseReference(ref, x.model.IsResource, x.qualified)
}

// resolver es el resolvedor sintético de resolve() (plan 001 §2.5): sin acceso
// al almacenamiento, arma {"resourceType", "id"} desde la referencia literal,
// para que where(resolve() is Patient) filtre por tipo. Una referencia sin
// tipo reconocible no se resuelve.
type resolver struct {
	isResource func(string) bool
	qualified  bool
}

// fragmentProbe anota, durante la evaluación de un parámetro, que resolve()
// recibió una referencia a un contenido de otro recurso. El resolvedor solo ve el
// texto: el tipo del destino (el hijo) no sale de él, y un parámetro con filtro de
// tipo (`resolve() is X`) no puede decidirlo (plan 012, D3). Una Extract usa uno
// y evalúa sus parámetros uno tras otro.
type fragmentProbe struct{ hit bool }

// probingResolver es el resolvedor de una extracción: lo de base y, además, anota
// las referencias con fragmento en la sonda.
type probingResolver struct {
	base  fhirpath.ReferenceResolver
	probe *fragmentProbe
}

func (r *probingResolver) Resolve(ctx context.Context, reference string) ([]byte, error) {
	b, err := r.base.Resolve(ctx, reference)
	if err != nil && strings.Contains(reference, "#") && errors.Is(err, errFragmentTarget) {
		r.probe.hit = true
	}
	return b, err
}

// errFragmentTarget: el tipo del destino de `Tipo/id#hijo` no se conoce por el texto.
var errFragmentTarget = errors.New("searchindex: the type of a contained resource of another resource is not known from the reference")

// containedResolver es el resolvedor de la evaluación de un recurso contenido:
// `#x` es un hermano suyo y `#` el contenedor (D5b), que el contenido, evaluado
// solo, no ve. Lo demás lo resuelve base.
type containedResolver struct {
	base        fhirpath.ReferenceResolver
	container   string
	containerID string
	contained   map[string]string // id → tipo de cada contenido del contenedor
}

func (r *containedResolver) Resolve(ctx context.Context, reference string) ([]byte, error) {
	frag, ok := strings.CutPrefix(reference, "#")
	if !ok {
		return r.base.Resolve(ctx, reference)
	}
	typ, id := r.container, r.containerID
	if frag != "" {
		if typ, ok = r.contained[frag]; !ok {
			return nil, fmt.Errorf("searchindex: cannot resolve %s", reference)
		}
		id = frag
	}
	return json.Marshal(struct {
		ResourceType string `json:"resourceType"`
		ID           string `json:"id,omitempty"`
	}{typ, id})
}

func (r *resolver) Resolve(_ context.Context, reference string) ([]byte, error) {
	ref := parseReference(reference, r.isResource, r.qualified)
	if ref.Fragment != "" {
		// El hijo contenido de otro recurso: Type es el del contenedor, no el del
		// destino; no se resuelve con el tipo equivocado.
		return nil, fmt.Errorf("%w: %s", errFragmentTarget, reference)
	}
	if ref.Type == "" {
		return nil, fmt.Errorf("searchindex: reference without a type: %s", reference)
	}
	return json.Marshal(struct {
		ResourceType string `json:"resourceType"`
		ID           string `json:"id"`
	}{ref.Type, ref.ID})
}
