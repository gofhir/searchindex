package searchindex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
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
	opts     []fhirpath.EvalOption
	canon    QuantityCanonicalizer

	mu          sync.Mutex
	unsupported map[unsupportedKey]Unsupported
}

type unsupportedKey struct{ url, valueType string }

// New valida la configuración y crea un Extractor. Las expresiones se compilan
// la primera vez que se usan.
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
	size := cfg.CacheSize
	if size <= 0 {
		size = defaultCacheSize
	}
	x := &Extractor{
		defs:        cfg.Definitions,
		model:       cfg.Model,
		order:       order,
		cache:       fhirpath.NewExpressionCache(size),
		resolver:    &resolver{isResource: cfg.Model.IsResource},
		unsupported: map[unsupportedKey]Unsupported{},
		canon:       cfg.Quantities,
	}
	x.opts = []fhirpath.EvalOption{fhirpath.WithModel(x.model), fhirpath.WithResolver(x.resolver)}
	limit := cfg.MaxCollectionSize
	if limit <= 0 {
		limit = defaultMaxCollectionSize
	}
	x.opts = append(x.opts, fhirpath.WithMaxCollectionSize(limit))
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
	rt, ok := types.NewObjectValue(resource).ReadString("resourceType")
	if !ok {
		return Result{}, errors.New("searchindex: resource is not an object with resourceType")
	}
	if rt != resourceType {
		return Result{}, fmt.Errorf("searchindex: expected %s, resource is %s", resourceType, rt)
	}

	var res Result
	for _, sp := range x.defs.SearchParameters(resourceType) {
		x.extractParam(doc, sp, loc, &res)
	}
	return res, nil
}

func (x *Extractor) extractParam(doc *fhirpath.Document, sp SearchParameter, loc *time.Location, res *Result) {
	switch sp.Type {
	case paramToken, paramString, paramURI, paramReference, paramDate, paramNumber, paramQuantity:
	default:
		x.unsupport(sp, "", "parameter type not implemented yet")
		return
	}
	if sp.Expression == "" {
		x.unsupport(sp, "", "SearchParameter without expression")
		return
	}
	expr, err := x.cache.Get(sp.Expression)
	if err != nil {
		x.unsupport(sp, "", "expression does not compile: "+err.Error())
		return
	}
	col, err := doc.EvaluateWithOptions(expr, x.opts...)
	if err != nil {
		res.warn(sp, "evaluation error: "+err.Error())
		return
	}
	for _, v := range col {
		var out outcome
		var reason string
		if v.Type() == typeUnresolved {
			res.Warnings = append(res.Warnings, Warning{Param: sp.Code, Expression: sp.Expression,
				Reason: "the model did not resolve the value type (" + typeUnresolved + ")", Value: rawValue(v)})
			continue
		}
		switch sp.Type {
		case paramToken:
			out = x.token(v, func(t Token) { res.Index.addToken(sp.Code, t) })
		case paramString:
			out = x.str(v, func(s String) { res.Index.addString(sp.Code, s) })
		case paramURI:
			out = x.uri(v, func(u string) { res.Index.addURI(sp.Code, u) })
		case paramReference:
			out, reason = x.ref(v, func(r Reference) { res.Index.addReference(sp.Code, r) })
		case paramDate:
			value := rawValue(v)
			out = x.date(v, dateSink{
				loc: loc,
				add: func(d DateRange) { res.Index.addDate(sp.Code, d) },
				warn: func(reason string) {
					res.Warnings = append(res.Warnings, Warning{Param: sp.Code, Expression: sp.Expression, Reason: reason, Value: value})
				},
			})
		case paramNumber:
			out = x.number(v, func(n Number) { res.Index.addNumber(sp.Code, n) })
		case paramQuantity:
			value := rawValue(v)
			out = x.quantity(v, quantitySink{
				add: func(q Quantity) { res.Index.addQuantity(sp.Code, q) },
				warn: func(reason string) {
					res.Warnings = append(res.Warnings, Warning{Param: sp.Code, Expression: sp.Expression, Reason: reason, Value: value})
				},
			})
		}
		switch out {
		case unsupported:
			x.unsupport(sp, v.Type(), "value type not supported for "+sp.Type+" (ADR-001)")
		case empty:
			res.Warnings = append(res.Warnings, Warning{Param: sp.Code, Expression: sp.Expression,
				Reason: "a value of type " + v.Type() + " produced no entries", Value: rawValue(v)})
		}
		if reason != "" {
			res.warn(sp, reason)
		}
	}
}

// Unsupported lista los pares SearchParameter–tipo de valor que este Extractor
// encontró y no sabe indexar, ordenados por Code. Crece a medida que llegan
// recursos con tipos nuevos; cada par aparece una vez.
func (x *Extractor) Unsupported() []Unsupported {
	x.mu.Lock()
	out := make([]Unsupported, 0, len(x.unsupported))
	for _, u := range x.unsupported {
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
		return out[i].ValueType < out[j].ValueType
	})
	return out
}

func (x *Extractor) unsupport(sp SearchParameter, valueType, reason string) {
	k := unsupportedKey{sp.URL, valueType}
	x.mu.Lock()
	defer x.mu.Unlock()
	if _, seen := x.unsupported[k]; !seen {
		x.unsupported[k] = Unsupported{Param: sp.Code, URL: sp.URL, ParamType: sp.Type, ValueType: valueType, Expression: sp.Expression, Reason: reason}
	}
}

// rawValue es el JSON de un valor, para las advertencias.
func rawValue(v types.Value) string {
	if o, ok := types.ElementOf(v); ok {
		return string(o.Data())
	}
	return v.String()
}

func (r *Result) warn(sp SearchParameter, reason string) {
	r.Warnings = append(r.Warnings, Warning{Param: sp.Code, Expression: sp.Expression, Reason: reason})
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

func (ix *Index) addReference(code string, r Reference) {
	if ix.References == nil {
		ix.References = map[string][]Reference{}
	}
	ix.References[code] = append(ix.References[code], r)
}

// parse analiza una referencia con los tipos de recurso del modelo.
func (x *Extractor) parse(ref string) Reference { return ParseReference(ref, x.model.IsResource) }

// resolver es el resolvedor sintético de resolve() (plan 001 §2.5): sin acceso
// al almacenamiento, arma {"resourceType", "id"} desde la referencia literal,
// para que where(resolve() is Patient) filtre por tipo. Una referencia sin
// tipo reconocible no se resuelve.
type resolver struct{ isResource func(string) bool }

func (r *resolver) Resolve(_ context.Context, reference string) ([]byte, error) {
	ref := ParseReference(reference, r.isResource)
	if ref.Type == "" {
		return nil, fmt.Errorf("searchindex: reference without a type: %s", reference)
	}
	return json.Marshal(struct {
		ResourceType string `json:"resourceType"`
		ID           string `json:"id"`
	}{ref.Type, ref.ID})
}
