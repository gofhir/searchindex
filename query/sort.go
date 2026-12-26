package query

// _sort (plan 011b, D3 y D4; ADR-013): R4 y R4B §3.1.1.5.1, R5 §3.2.1.7.1.
// Parse lee la lista de claves; SortKeys publica la clave de orden de un
// recurso como una lista fija de columnas tipadas, con su dirección, que un
// servidor sobre SQL replica columna a columna en un ORDER BY; CompareSorted
// es ese orden para quien ordena en memoria. Excepción a la regla 5 con la
// ADR-013: las palabras `_sort`, `_score`, `-` y `text`.

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/gofhir/searchindex"
)

// Las palabras de _sort: el parámetro, la clave delegada, el prefijo de la
// dirección descendente y el modificador de R5 (§3.2.1.7.1).
const (
	paramSort  = "_sort"
	paramScore = "_score"
	sortDesc   = "-"
)

// SortKey es una clave de _sort, en el orden de prioridad en que se escribió.
type SortKey struct {
	// Pos es la posición del parámetro _sort en la entrada.
	Pos int
	// Key es la clave tal como se escribió (`-code:text`).
	Key string
	// Code es el código del parámetro; Param, su definición (vacía si
	// Delegated).
	Code  string
	Param searchindex.SearchParameter
	// Desc es el prefijo `-` (orden decreciente).
	Desc bool
	// Text es el modificador :text: se ordena por el texto o el display (solo
	// token y reference, y solo donde la versión lo admite).
	Text bool
	// Delegated es `_score` (R4 §3.1.1.5.1 «To sort by relevance, use
	// _score», R5 §3.2.1.7.1): no tiene columnas; el servidor la llena con su
	// puntuación y su prioridad en la lista se conserva.
	Delegated bool
}

// sort lee el valor de un _sort: las claves separadas por comas en orden de
// prioridad. Una clave desconocida va a Unknown, como en un filtro; un error
// en alguna deja el parámetro entero en el error.
func (p *parser) sort(q *Query, pos int, prm Param) error {
	if _, mod, has := cutKey(prm.Key); has {
		return fmt.Errorf("%w: :%s on %s", ErrInvalidModifier, mod, paramSort)
	}
	// Un _sort repetido concatena sus claves en el orden de aparición:
	// `_sort=a&_sort=-b` es `_sort=a,-b` (la tabla resumen: «can repeat for inner
	// sort orders»; §3.1.1.5.1: una lista con comas). Una clave repetida entre
	// los parámetros se trata como una repetida dentro de una lista: cada una
	// es una clave más, la primera decide y las siguientes desempatan.
	var keys []SortKey
	var unknown []Unknown
	for _, raw := range strings.Split(prm.Value, ",") {
		desc := strings.HasPrefix(raw, sortDesc)
		rest := strings.TrimPrefix(raw, sortDesc)
		code, mod, _ := cutKey(rest)
		if code == "" {
			return fmt.Errorf("%w: %s=%q has an empty key", ErrInvalidValue, paramSort, prm.Value)
		}
		k := SortKey{Pos: pos, Key: raw, Code: code, Desc: desc}
		if code == paramScore {
			if mod != "" {
				return fmt.Errorf("%w: :%s on %s", ErrInvalidModifier, mod, paramScore)
			}
			k.Delegated = true
			keys = append(keys, k)
			continue
		}
		sp, unk, err := p.lookup(pos, Param{Key: raw, Value: raw}, code, mod)
		if err != nil {
			return err
		}
		if sp == nil {
			unk.Key = prm.Key
			unknown = append(unknown, *unk)
			continue
		}
		if sp.Type == tComposite {
			return fmt.Errorf("%w: %s is a composite parameter and cannot be sorted", ErrUnsupportedParameter, code)
		}
		if err := p.supported(*sp); err != nil {
			return err
		}
		if mod != "" {
			text, err := searchindex.SortTextModifier(p.version)
			if err != nil {
				return err
			}
			if mod != modText || !text || (sp.Type != tToken && sp.Type != tReference) {
				return fmt.Errorf("%w: :%s on %s in a %s sort key", ErrInvalidModifier, mod, paramSort, sp.Type)
			}
			k.Text = true
		}
		k.Param = *sp
		keys = append(keys, k)
	}
	q.Sort = append(q.Sort, keys...)
	q.Unknown = append(q.Unknown, unknown...)
	return nil
}

// hasNearFilter: la consulta tiene un `near` sobre el que ordenar (el mismo
// filtro que NearDistance lee).
func hasNearFilter(q Query) bool {
	for _, f := range q.Filters {
		if f.Chain == nil && f.Has == nil && f.Missing == nil && searchindex.IsNearParameter(f.Param) {
			return true
		}
	}
	return false
}

// checkSortNear: `_sort=near` exige un `near` en la consulta, el punto de
// referencia de la distancia (R5 Location §8.7.6.1.1; en R4 y R4B, sin esa
// regla, también: no hay punto). Un parámetro _sort con ese error sale de Sort.
func checkSortNear(q *Query) {
	if hasNearFilter(*q) {
		return
	}
	bad := map[int]bool{}
	for _, k := range q.Sort {
		if !k.Delegated && searchindex.IsNearParameter(k.Param) && !bad[k.Pos] {
			bad[k.Pos] = true
			q.Errors = append(q.Errors, KeyError{Pos: k.Pos, Key: paramSort,
				Err: fmt.Errorf("%w: %s=%s needs a near parameter in the query", ErrInvalidValue, paramSort, k.Code)})
		}
	}
	if len(bad) > 0 {
		q.Sort = slices.DeleteFunc(q.Sort, func(k SortKey) bool { return bad[k.Pos] })
	}
}

// --- las columnas -------------------------------------------------------------

// ColumnKind es el tipo de una columna de orden.
type ColumnKind int

const (
	// ColumnMissing es la columna booleana previa de cada clave: la ausencia
	// va al final en las dos direcciones (NULLS LAST).
	ColumnMissing ColumnKind = iota
	// ColumnText compara el texto en binario (el texto ya está normalizado
	// donde la regla lo pide).
	ColumnText
	// ColumnNumber compara decimales; Inf es −∞ o +∞.
	ColumnNumber
	// ColumnInstant compara instantes; Inf es −∞ o +∞.
	ColumnInstant
)

// Column es una columna de la clave de orden: solo el campo de su Kind (y Inf
// en los numéricos y los instantes) tiene valor.
type Column struct {
	Kind    ColumnKind
	Missing bool            // ColumnMissing
	Text    string          // ColumnText
	Number  decimal.Decimal // ColumnNumber
	Time    time.Time       // ColumnInstant
	// Inf es −1 (−∞) o +1 (+∞) en una columna numérica o de instante con un
	// extremo abierto; 0 con valor. −∞ y +∞ son valores propios, no ausentes.
	Inf int
}

// Key es la clave de orden de un recurso para una SortKey: Columns tiene
// siempre la misma forma para el mismo parámetro (la primera es la de
// ausencia, con los valores en cero si falta), de modo que un ORDER BY la
// repite columna a columna. Los valores ascendentes son el mínimo de los
// valores del recurso, y los descendentes el máximo (R4 §3.1.1.5.1: «the item
// in the set … that comes earliest in the specified sort order»).
type Key struct {
	Desc      bool
	Delegated bool
	Columns   []Column
}

// Sorted es un recurso con sus claves, en el orden de q.Sort; su identidad
// desempata para que la paginación sea estable.
type Sorted struct {
	Type, ID string
	Keys     []Key
	// Contained, si no es nil, es un recurso contenido (SortedContained): su
	// identidad es esta referencia, no un tipo e id del servidor, y ID queda vacío.
	Contained *ContainedRef
}

// NoteSortIncomplete: el parámetro de una clave de orden tiene una advertencia
// incomplete: el recurso se ordena con los valores que hay (plan 011b, D4).
const NoteSortIncomplete NoteKind = "sort-incomplete"

// Sorted arma la clave de orden del recurso r de identidad (typ, id).
func (q Query) Sorted(typ, id string, r searchindex.Result, opts ...MatchOption) Sorted {
	return Sorted{Type: typ, ID: id, Keys: q.SortKeys(r, opts...)}
}

// SortKeys son las claves de orden de r, una por cada q.Sort. Solo WithNotes
// de las opciones se usa. La clave de `near` es NearDistance: la distancia
// mínima del recurso a los puntos de la consulta, en las dos direcciones.
func (q Query) SortKeys(r searchindex.Result, opts ...MatchOption) []Key {
	var cfg matchConfig
	for _, o := range opts {
		o(&cfg)
	}
	note := func(n Note) {
		if cfg.notes != nil {
			cfg.notes(n)
		}
	}
	keys := make([]Key, len(q.Sort))
	for i, k := range q.Sort {
		keys[i] = Key{Desc: k.Desc, Delegated: k.Delegated}
		if k.Delegated {
			continue
		}
		for _, w := range r.Warnings {
			if w.Param == k.Code && w.Kind == searchindex.WarningIncomplete {
				note(Note{Kind: NoteSortIncomplete, Key: k.Key})
				break
			}
		}
		cols, shape := sortColumns(q, r, k, note)
		if cols == nil {
			cols = make([]Column, len(shape))
			copy(cols, shape)
			keys[i].Columns = append([]Column{{Kind: ColumnMissing, Missing: true}}, cols...)
			continue
		}
		keys[i].Columns = append([]Column{{Kind: ColumnMissing}}, cols...)
	}
	return keys
}

func textCol(s string) Column         { return Column{Kind: ColumnText, Text: s} }
func numCol(d decimal.Decimal) Column { return Column{Kind: ColumnNumber, Number: d} }
func infNum(inf int) Column           { return Column{Kind: ColumnNumber, Inf: inf} }
func timeCol(t time.Time) Column      { return Column{Kind: ColumnInstant, Time: t} }
func infTime(inf int) Column          { return Column{Kind: ColumnInstant, Inf: inf} }

// sortColumns da las columnas de valor de la clave (sin la de ausencia): nil
// si el recurso no tiene valor, y entonces la forma de las columnas.
func sortColumns(q Query, r searchindex.Result, k SortKey, note func(Note)) (cols, shape []Column) {
	ix := r.Index
	var cands [][]Column
	switch {
	case searchindex.IsNearParameter(k.Param):
		shape = []Column{numCol(decimal.Zero)}
		for _, c := range ix.Coordinates[k.Code] {
			if !searchindex.ValidCoordinates(c.Latitude, c.Longitude) {
				note(Note{Kind: NoteCoordinatesOutOfRange, Key: k.Key})
				break
			}
		}
		if d, ok := NearDistance(r, q); ok {
			return []Column{numCol(decimal.NewFromFloat(d))}, shape
		}
		return nil, shape
	case k.Param.Type == tToken && !k.Text:
		shape = []Column{textCol(""), textCol("")}
		for _, e := range ix.Tokens[k.Code] {
			if e.System != "" || e.Code != "" {
				cands = append(cands, []Column{textCol(e.System), textCol(e.Code)})
			}
		}
	case k.Param.Type == tToken:
		shape = []Column{textCol("")}
		for _, e := range ix.Tokens[k.Code] {
			// «the text or display portions of the element values» (R5 §3.2.1.7.1).
			if t := firstText(e.Display, e.Text); t != "" {
				cands = append(cands, []Column{textCol(searchindex.NormalizeString(t))})
			}
		}
	case k.Param.Type == tString:
		shape = []Column{textCol("")}
		for _, e := range ix.Strings[k.Code] {
			cands = append(cands, []Column{textCol(e.Normalized)})
		}
	case k.Param.Type == tURI:
		shape = []Column{textCol("")}
		for _, e := range ix.URIs[k.Code] {
			cands = append(cands, []Column{textCol(e)})
		}
	case k.Param.Type == tReference:
		shape = []Column{textCol("")}
		for _, e := range ix.References[k.Code] {
			if t := referenceText(e, k.Text); t != "" {
				cands = append(cands, []Column{textCol(t)})
			}
		}
	case k.Param.Type == tNumber:
		shape = []Column{numCol(decimal.Zero)}
		for _, e := range ix.Numbers[k.Code] {
			cands = append(cands, []Column{numCol(e.Value)})
		}
	case k.Param.Type == tDate:
		shape = []Column{timeCol(time.Time{})}
		for _, e := range ix.Dates[k.Code] {
			cands = append(cands, []Column{dateColumn(e, k.Desc)})
		}
	case k.Param.Type == tQuantity:
		shape = []Column{textCol(""), numCol(decimal.Zero)}
		for _, e := range ix.Quantities[k.Code] {
			cands = append(cands, quantityColumns(e, k.Desc))
		}
	}
	if len(cands) == 0 {
		return nil, shape
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if d := compareColumns(c, best); (!k.Desc && d < 0) || (k.Desc && d > 0) {
			best = c
		}
	}
	return best, shape
}

func firstText(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// referenceText es el texto de una referencia: `Tipo/id` si la tiene, si no
// la URL; un canonical, reconstruido de CanonicalParts como `url[|versión][#fragmento]`
// (así un Result escrito antes del 011b y uno nuevo dan la misma clave); con
// :text, el display normalizado. Las entradas que no son una
// referencia (solo display, lógica) no dan texto sin :text.
func referenceText(e searchindex.Reference, text bool) string {
	if text {
		if e.Display == "" {
			return ""
		}
		return searchindex.NormalizeString(e.Display)
	}
	switch {
	case e.Kind == searchindex.KindDisplay || e.Kind == searchindex.KindLogical:
		return ""
	case e.Kind == searchindex.KindCanonical:
		url, version, fragment := e.CanonicalParts()
		if version != "" {
			url += "|" + version
		}
		if fragment != "" {
			url += "#" + fragment
		}
		return url
	case e.Fragment != "":
		// `Tipo/id#hijo`: la URL completa, para que dos hijos del mismo contenedor
		// no colapsen (plan 012, D3); es la misma clave que daba el KindUnknown
		// anterior.
		return e.URL
	case e.Type != "" && e.ID != "":
		return e.Type + "/" + e.ID
	}
	return e.URL
}

// dateColumn: ascendente por Start y descendente por End; un extremo abierto
// es −∞ o +∞, no ausente (plan 011b, D4).
func dateColumn(e searchindex.DateRange, desc bool) Column {
	if desc {
		if e.OpenEnd {
			return infTime(1)
		}
		return timeCol(e.End)
	}
	if e.OpenStart {
		return infTime(-1)
	}
	return timeCol(e.Start)
}

// quantityColumns: (unidad canónica o código, valor). Un comparador se ordena
// por su valor; un Range, por su mínimo en ascendente y su máximo en
// descendente, y un extremo que falta es ∓∞ con la unidad del otro.
func quantityColumns(e searchindex.Quantity, desc bool) []Column {
	if !e.Range {
		u, v := quantityUnitValue(e)
		return []Column{textCol(u), numCol(v)}
	}
	bound, other, inf := e.Low, e.High, -1
	if desc {
		bound, other, inf = e.High, e.Low, 1
	}
	if bound != nil {
		u, v := quantityUnitValue(*bound)
		return []Column{textCol(u), numCol(v)}
	}
	var unit string
	if other != nil {
		unit, _ = quantityUnitValue(*other)
	}
	return []Column{textCol(unit), infNum(inf)}
}

func quantityUnitValue(e searchindex.Quantity) (string, decimal.Decimal) {
	if e.Canonical != nil {
		return e.Canonical.Code, e.Canonical.Value
	}
	return firstText(e.Code, e.Unit), e.Value
}

// --- el comparador --------------------------------------------------------------

func compareColumn(a, b Column) int {
	switch a.Kind {
	case ColumnMissing:
		switch {
		case a.Missing == b.Missing:
			return 0
		case !a.Missing:
			return -1
		}
		return 1
	case ColumnText:
		return strings.Compare(a.Text, b.Text)
	case ColumnNumber:
		if a.Inf != b.Inf {
			return cmp.Compare(a.Inf, b.Inf)
		}
		if a.Inf != 0 {
			return 0
		}
		return a.Number.Cmp(b.Number)
	default:
		if a.Inf != b.Inf {
			return cmp.Compare(a.Inf, b.Inf)
		}
		if a.Inf != 0 {
			return 0
		}
		return a.Time.Compare(b.Time)
	}
}

func compareColumns(a, b []Column) int {
	for i := range a {
		if i >= len(b) {
			return 1
		}
		if c := compareColumn(a[i], b[i]); c != 0 {
			return c
		}
	}
	if len(a) < len(b) {
		return -1
	}
	return 0
}

// CompareSorted ordena dos recursos por sus claves en el orden de prioridad:
// la ausencia al final en las dos direcciones, y cada columna de valor en la
// dirección de su clave. Una clave delegada (`_score`) no desempata: la
// puntuación es del servidor. Termina en el tipo y el id, así que el orden es
// total y la paginación estable. Devuelve <0, 0 o >0.
func CompareSorted(a, b Sorted) int {
	for i := range a.Keys {
		if i >= len(b.Keys) {
			break
		}
		ka, kb := a.Keys[i], b.Keys[i]
		if ka.Delegated || kb.Delegated {
			continue
		}
		for j, ca := range ka.Columns {
			if j >= len(kb.Columns) {
				break
			}
			c := compareColumn(ca, kb.Columns[j])
			if c == 0 {
				continue
			}
			// La columna de ausencia es siempre ascendente: NULLS LAST.
			if ka.Desc && ca.Kind != ColumnMissing {
				c = -c
			}
			return c
		}
	}
	if c := strings.Compare(a.Type, b.Type); c != 0 {
		return c
	}
	if c := strings.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	return compareContainedRef(a.Contained, b.Contained)
}
