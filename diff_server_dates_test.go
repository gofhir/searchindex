package searchindex_test

// compareDates (plan 002 §11.3): los valores date de server contra los de
// searchindex. Primero se quitan los pares iguales; cada sobrante necesita un
// valor de raw distinto que lo pruebe. La prueba lee raw con su propio lector
// (rawDateForm y time.Date, sin el extractor ni datebounds) y recalcula los
// dos lados: lo que server da según su código en 35459972
// (extractor.go:852-1157) y lo que searchindex da según la ADR-008. Un
// sobrante sin prueba es una diferencia sin explicar.
//
// El diferencial corre en UTC, y raw con él: los recálculos no conocen DST.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/searchindex"
)

// oldDate es un DateValue de server: DateEnd es inclusivo.
type oldDate struct{ Param, Start, End, Precision string }

const (
	classDateTimedEnd     = "deliberate: a value with a time covers the width of its precision in searchindex and is a point in server (DESIGN §9, ADR-008)"
	classDateSentinel     = "deliberate: a Period without a bound is open in searchindex and a sentinel in server (DESIGN §4)"
	classDateSentinelDrop = "server bug: server drops a Period with one bound beyond its sentinel; searchindex keeps it open (DESIGN §4)"
	classDateTiming       = "server bug: server indexes nothing for a Timing; searchindex indexes its outer limits (ADR-008)"
	classDateInverted     = "deliberate: a Period inverted by less than its width is dropped by server and kept by searchindex (ADR-008)"
	classDateMixedZone    = "deliberate: searchindex reads a Period bound without a zone in the other bound's offset, server in UTC (ADR-008)"
	classDatePerElement   = "server bug: fhirpath yields date values (raw) and the Extractor per-element evaluation loses them"
	classDateUnionLoss    = "server bug: fhirpath yields date values (raw) and per-element evaluation loses a union branch"
	classDateUnionRepeat  = "server bug: per-element evaluation repeats a value the FHIRPath union yields once (raw)"
	classDateString       = "deliberate: server reads a string as a date; searchindex reports a string Unsupported for a date parameter (§3.1.1.4.7, ADR-001)"
	classDateDefinition   = "different definition: server also loads hl7.fhir.uv.extensions, with another expression for the parameter"
)

// dateClasses: una diferencia que explican varias clases cuenta una vez, con
// todas.
func dateClasses(classes ...string) string {
	c := slices.Clone(classes)
	slices.Sort(c)
	return strings.Join(slices.Compact(c), " + ")
}

// serverDate es un valor de server leído: DateEnd inclusivo.
type serverDate struct {
	start, end time.Time
	precision  string
}

func (s serverDate) key() string {
	return s.start.UTC().Format(time.RFC3339Nano) + "|" + s.end.UTC().Format(time.RFC3339Nano) + "|" + s.precision
}

func rangeKey(r searchindex.DateRange) string {
	b := func(open bool, t time.Time) string {
		if open {
			return "open"
		}
		return t.UTC().Format(time.RFC3339Nano)
	}
	return b(r.OpenStart, r.Start) + "|" + b(r.OpenEnd, r.End) + "|" + r.Precision.String()
}

var (
	serverLower = time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC)
	serverUpper = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
)

// rawDateForm: las formas de date, dateTime e instant que el diferencial
// prueba (§11.3): año, mes, día o segundo con fracción y zona opcionales. La
// hora o el minuto sin segundos quedan fuera: si aparecen, son una diferencia
// sin explicar. readRawMoment rechaza además lo que no está en el calendario
// (el 30 de febrero, la hora 24); el segundo 60 sí se lee (ronda 1).
var rawDateForm = regexp.MustCompile(`^(\d{4})(-(\d{2})(-(\d{2})(T(\d{2}):(\d{2}):(\d{2})(\.\d+)?(Z|[+-]\d{2}:\d{2})?)?)?)?$`)

// rawMoment es un valor de raw leído aparte del extractor.
type rawMoment struct {
	y, mo, d, h, mi, s, ms int
	precision              searchindex.Precision
	zone                   *time.Location // nil: sin zona
}

func readRawMoment(text string) (rawMoment, bool) {
	m := rawDateForm.FindStringSubmatch(text)
	if m == nil {
		return rawMoment{}, false
	}
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	r := rawMoment{y: atoi(m[1]), mo: 1, d: 1, precision: searchindex.PrecisionYear}
	if m[3] != "" {
		r.mo, r.precision = atoi(m[3]), searchindex.PrecisionMonth
	}
	if m[5] != "" {
		r.d, r.precision = atoi(m[5]), searchindex.PrecisionDay
	}
	// Un día o una hora que no existe no se lee (fhirpath no lo lee, y
	// time.Date lo normalizaría a otro); el segundo 60 sí (ronda 1, Codex 2).
	if r.mo < 1 || r.mo > 12 || r.d < 1 || r.d > time.Date(r.y, time.Month(r.mo)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
		return rawMoment{}, false
	}
	if m[6] == "" {
		return r, true
	}
	r.h, r.mi, r.s, r.precision = atoi(m[7]), atoi(m[8]), atoi(m[9]), searchindex.PrecisionSecond
	if r.h > 23 || r.mi > 59 || r.s > 60 {
		return rawMoment{}, false
	}
	if m[10] != "" {
		// fhirpath guarda milisegundos (FHIRPath N1), en los dos lados.
		r.ms, r.precision = atoi((m[10][1:] + "00")[:3]), searchindex.PrecisionMillisecond
	}
	switch z := m[11]; {
	case z == "Z":
		r.zone = time.UTC
	case z != "":
		sign := 1
		if z[0] == '-' {
			sign = -1
		}
		r.zone = time.FixedZone("", sign*(atoi(z[1:3])*3600+atoi(z[4:6])*60))
	}
	return r, true
}

func (r rawMoment) hasTime() bool { return r.precision >= searchindex.PrecisionSecond }

// ours: el intervalo [Start, End) de la ADR-008, leído en su zona o en loc.
func (r rawMoment) ours(loc *time.Location) searchindex.DateRange {
	if r.zone != nil {
		loc = r.zone
	}
	start := time.Date(r.y, time.Month(r.mo), r.d, r.h, r.mi, r.s, r.ms*int(time.Millisecond), loc)
	var end time.Time
	switch r.precision {
	case searchindex.PrecisionYear:
		end = start.AddDate(1, 0, 0)
	case searchindex.PrecisionMonth:
		end = start.AddDate(0, 1, 0)
	case searchindex.PrecisionDay:
		end = start.AddDate(0, 0, 1)
	case searchindex.PrecisionSecond:
		end = start.Add(time.Second)
	default:
		end = start.Add(time.Millisecond)
	}
	return searchindex.DateRange{Start: start.UTC(), End: end.UTC(), Precision: r.precision}
}

// server: parseDateRange de server en UTC. Con hora es un punto; si no, va
// hasta el inicio del siguiente menos 1 ns. ok es false con el segundo 60,
// que los layouts de time.Parse rechazan («second out of range»).
func (r rawMoment) server() (serverDate, bool) {
	if r.s == 60 {
		return serverDate{}, false
	}
	o := r.ours(time.UTC)
	if r.hasTime() {
		return serverDate{o.Start, o.Start, "YMDT"}, true
	}
	p := map[searchindex.Precision]string{searchindex.PrecisionYear: "Y", searchindex.PrecisionMonth: "YM", searchindex.PrecisionDay: "YMD"}[r.precision]
	return serverDate{o.Start, o.End.Add(-time.Nanosecond), p}, true
}

// dateNode es un valor de raw con lo que daría cada lado y la clase de su
// diferencia ("" si no hay una que la explique).
type dateNode struct {
	sv     serverDate
	svOK   bool
	nv     searchindex.DateRange
	nvOK   bool
	class  string
	period bool
	// alts: otras lecturas del mismo valor de raw, con su clase; una
	// asignación usa a lo sumo una.
	alts []dateNode
}

func (n dateNode) key() string {
	k := fmt.Sprint(n.svOK, n.sv.key(), n.nvOK, rangeKey(n.nv), n.class)
	for _, a := range n.alts {
		k += "/" + a.key()
	}
	return k
}

// dateNodes: los valores de raw, recalculados.
func dateNodes(c cmpCtx, old []oldDate) []dateNode {
	var out []dateNode
	var texts []string // el texto de cada nodo primitivo, alineado con out
	var strs map[string]int
	for _, v := range c.raw.Values {
		var x any
		if json.Unmarshal([]byte(v), &x) != nil {
			continue
		}
		switch x := x.(type) {
		case string:
			texts = append(texts, x)
			out = append(out, primitiveNode(x))
		case map[string]any:
			texts = append(texts, "")
			if _, ok := x["event"]; ok {
				out = append(out, timingNode(x))
			} else if _, ok := x["repeat"]; ok {
				out = append(out, timingNode(x))
			} else {
				out = append(out, periodNode(x))
			}
		}
	}
	// C7: server no da nada aunque raw trae valores que su Extractor lee.
	// Un valor que server tampoco leería (un Timing) conserva su clase.
	if len(old) == 0 && perElementTrigger(c.sp.Expression) && slices.ContainsFunc(out, func(n dateNode) bool { return n.svOK }) {
		for i := range out {
			if !out[i].svOK {
				continue
			}
			out[i].svOK, out[i].class = false, ""
			if out[i].nvOK {
				out[i].class = classDatePerElement
			}
		}
	}
	for i, n := range out {
		// La evaluación por elemento de server pierde una rama de la unión:
		// raw trae más valores que los de server (unionLoss del 001f).
		if n.svOK && n.nvOK && c.raw.Count > len(old) && strings.Contains(c.sp.Expression, " | ") && perElementTrigger(c.sp.Expression) {
			out[i].alts = append(out[i].alts, dateNode{nv: n.nv, nvOK: true, class: classDateUnionLoss})
		}
		// Un string: searchindex lo reportó en Unsupported para este
		// parámetro, server lo leyó como fecha y el modelo tipa string ese
		// valor. Unsupported se agrupa por URL, que varios recursos
		// comparten (clinical-date): sin la prueba por valor, un string de
		// otro recurso explicaría un dateTime perdido (ronda 2, Fable R2-1).
		// Cada texto string explica a lo sumo tantos valores como da.
		if !n.period && n.svOK && c.unsupportedType != nil && c.unsupportedType("string") && c.modelStrings != nil {
			if strs == nil {
				strs = c.modelStrings()
			}
			if text := texts[i]; strs[text] > 0 {
				strs[text]--
				out[i].alts = append(out[i].alts, dateNode{sv: n.sv, svOK: true, class: classDateString})
			}
		}
	}
	return out
}

// modelStringsOf: cuántas veces da expr, evaluada con el modelo, cada texto
// de tipo string. Si la evaluación falla, ninguno: la diferencia queda sin
// explicar.
func modelStringsOf(model fhirpath.Model, res []byte, expr string) map[string]int {
	out := map[string]int{}
	doc, err := fhirpath.NewDocument(res)
	if err != nil {
		return out
	}
	col, err := doc.EvaluateWithOptions(fhirpath.MustCompile(expr), fhirpath.WithModel(model))
	if err != nil {
		return out
	}
	for _, v := range col {
		if v.Type() == "string" {
			out[v.String()]++
		}
	}
	return out
}

func primitiveNode(text string) dateNode {
	m, ok := readRawMoment(text)
	if !ok {
		return dateNode{}
	}
	sv, svOK := m.server()
	n := dateNode{sv: sv, svOK: svOK, nv: m.ours(time.UTC), nvOK: true}
	if svOK && m.hasTime() {
		n.class = classDateTimedEnd
	}
	return n
}

// periodNode: extractPeriod de server y periodRange de searchindex.
func periodNode(p map[string]any) dateNode {
	n := dateNode{period: true}
	startText, hasStart := p["start"].(string)
	endText, hasEnd := p["end"].(string)
	start, okS := readRawMoment(startText)
	end, okE := readRawMoment(endText)
	okS, okE = hasStart && okS, hasEnd && okE

	// server: centinelas, la precisión del primer límite legible y nada si
	// termina antes de empezar.
	lower, upper, precision := serverLower, serverUpper, ""
	// Un límite que server no lee queda en su centinela.
	if s, ok := start.server(); okS && ok {
		lower, precision = s.start, s.precision
	}
	if e, ok := end.server(); okE && ok {
		upper = e.end
		if precision == "" {
			precision = e.precision
		}
	}
	if precision != "" && !upper.Before(lower) {
		n.sv, n.svOK = serverDate{lower, upper, precision}, true
	}

	// searchindex: un límite presente que no se lee no da intervalo; sin
	// zona, se lee en el offset del otro.
	mixed := okS && okE && (start.zone == nil) != (end.zone == nil)
	if (hasStart || hasEnd) && hasStart == okS && hasEnd == okE {
		startLoc, endLoc := time.UTC, time.UTC
		if mixed && start.zone != nil {
			endLoc = start.zone
		} else if mixed {
			startLoc = end.zone
		}
		r := searchindex.DateRange{OpenStart: !hasStart, OpenEnd: !hasEnd}
		if hasStart {
			r.Start = start.ours(startLoc).Start
		}
		if hasEnd {
			r.End = end.ours(endLoc).End
		}
		if !hasStart || !hasEnd || r.Start.Before(r.End) {
			n.nv, n.nvOK = r, true
		}
	}

	var classes []string
	switch {
	case n.svOK && n.nvOK:
		if !hasStart || !hasEnd {
			classes = append(classes, classDateSentinel)
		}
		if okE && end.hasTime() {
			classes = append(classes, classDateTimedEnd)
		}
	case !n.svOK && n.nvOK && hasStart != hasEnd:
		classes = append(classes, classDateSentinelDrop)
	case !n.svOK && n.nvOK:
		classes = append(classes, classDateInverted)
	}
	// Con un offset cero («Z», +00:00), leer en el offset del otro límite
	// es leer en UTC, como server: no hay zona mixta (ronda 2, Fable R2-2).
	if mixed {
		zoned := start.zone
		if zoned == nil {
			zoned = end.zone
		}
		if _, off := time.Date(2000, 1, 1, 0, 0, 0, 0, zoned).Zone(); off == 0 {
			mixed = false
		}
	}
	if mixed && (classes != nil || n.svOK && n.nvOK) {
		classes = append(classes, classDateMixedZone)
	}
	if classes != nil {
		n.class = dateClasses(classes...)
	}
	return n
}

// timingNode: server no da nada; searchindex, la envolvente de event y de
// repeat.boundsPeriod (timingRange). Un event que no se lee se salta.
func timingNode(t map[string]any) dateNode {
	var ranges []searchindex.DateRange
	seen := false
	events, _ := t["event"].([]any)
	for _, e := range events {
		text, ok := e.(string)
		if !ok {
			continue
		}
		seen = true
		if m, ok := readRawMoment(text); ok {
			ranges = append(ranges, m.ours(time.UTC))
		}
	}
	if repeat, ok := t["repeat"].(map[string]any); ok {
		if bp, ok := repeat["boundsPeriod"].(map[string]any); ok {
			seen = true
			if p := periodNode(bp); p.nvOK {
				ranges = append(ranges, p.nv)
			}
		}
	}
	if !seen || len(ranges) == 0 {
		return dateNode{}
	}
	h := ranges[0]
	for _, r := range ranges[1:] {
		if r.OpenStart || (!h.OpenStart && r.Start.Before(h.Start)) {
			h.Start, h.OpenStart = r.Start, r.OpenStart
		}
		if r.OpenEnd || (!h.OpenEnd && r.End.After(h.End)) {
			h.End, h.OpenEnd = r.End, r.OpenEnd
		}
	}
	h.Precision = searchindex.PrecisionNone
	return dateNode{nv: h, nvOK: true, class: classDateTiming}
}

func readOldDate(o oldDate) (serverDate, error) {
	s, err := time.Parse(time.RFC3339Nano, o.Start)
	if err != nil {
		return serverDate{}, err
	}
	e, err := time.Parse(time.RFC3339Nano, o.End)
	return serverDate{s, e, o.Precision}, err
}

// datesEqual: Start igual, End = DateEnd + 1 ns, sin límites abiertos y la
// precisión. La de un Period (None en searchindex) es la de server para ese
// mismo objeto de raw.
func datesEqual(o serverDate, n searchindex.DateRange, nodes []dateNode) bool {
	if n.OpenStart || n.OpenEnd || !o.start.Equal(n.Start) || !o.end.Add(time.Nanosecond).Equal(n.End) {
		return false
	}
	switch n.Precision {
	case searchindex.PrecisionYear:
		return o.precision == "Y"
	case searchindex.PrecisionMonth:
		return o.precision == "YM"
	case searchindex.PrecisionDay:
		return o.precision == "YMD"
	case searchindex.PrecisionNone:
		return slices.ContainsFunc(nodes, func(x dateNode) bool {
			return x.period && x.svOK && x.nvOK && x.sv.key() == o.key() && rangeKey(x.nv) == rangeKey(n)
		})
	}
	return false
}

func compareDates(c cmpCtx, old []oldDate, got []searchindex.DateRange) {
	var olds []serverDate
	for _, o := range old {
		s, err := readOldDate(o)
		if err != nil {
			c.d.add("", fmt.Sprintf("%s: unreadable server date %+v: %v", c.where, o, err))
			return
		}
		olds = append(olds, s)
	}
	nodes := dateNodes(c, old)
	used := make([]bool, len(nodes))
	// La unión de FHIRPath quita los duplicados (FHIRPath §6.5, «|»), y raw
	// trae cada valor una vez. La evaluación por elemento de server repite
	// el valor de cada elemento: las copias que exceden las de raw son de
	// esa evaluación.
	if strings.Contains(c.sp.Expression, " | ") && perElementTrigger(c.sp.Expression) {
		inRaw := map[string]int{}
		for _, n := range nodes {
			if n.svOK {
				inRaw[n.sv.key()]++
			}
		}
		seen := map[string]int{}
		olds = slices.DeleteFunc(olds, func(o serverDate) bool {
			seen[o.key()]++
			if inRaw[o.key()] > 0 && seen[o.key()] > inRaw[o.key()] {
				c.d.add(classDateUnionRepeat, "")
				return true
			}
			return false
		})
	}
	// 1. Pares iguales.
	news := slices.Clone(got)
	for i := 0; i < len(olds); {
		j := slices.IndexFunc(news, func(n searchindex.DateRange) bool { return datesEqual(olds[i], n, nodes) })
		if j < 0 {
			i++
			continue
		}
		// El valor de raw del par, si lo hay, ya no prueba otro intervalo
		// (ronda 1, Codex 1).
		for k, x := range nodes {
			if !used[k] && x.svOK && x.nvOK && x.sv.key() == olds[i].key() && rangeKey(x.nv) == rangeKey(news[j]) {
				used[k] = true
				break
			}
		}
		olds = slices.Delete(olds, i, i+1)
		news = slices.Delete(news, j, j+1)
	}
	if len(olds) == 0 && len(news) == 0 {
		return
	}
	// Con otra expresión en server (raw es su evaluación), los valores no se
	// comparan.
	if c.raw.Expression != "" && c.raw.Expression != c.sp.Expression {
		for range len(olds) + len(news) {
			c.d.add(classDateDefinition, "")
		}
		return
	}
	// 2. Cada sobrante, con un valor de raw distinto que lo pruebe.
	classes, ok := assignDates(nodes, used, olds, news)
	if !ok {
		c.d.add("", fmt.Sprintf("%s: date values without proof in raw: server %+v, searchindex %+v", c.where, olds, news))
		return
	}
	for _, class := range classes {
		c.d.add(class, "")
	}
}

// assignDates busca, para los sobrantes, valores de raw distintos con clase
// cuyos dos lados recalculados son exactamente esos sobrantes. Devuelve la
// clase de cada uno.
func assignDates(nodes []dateNode, used []bool, olds []serverDate, news []searchindex.DateRange) ([]string, bool) {
	if len(olds) == 0 && len(news) == 0 {
		return nil, true
	}
	tried := map[string]bool{}
	for i, node := range nodes {
		if used[i] || tried[node.key()] {
			continue
		}
		tried[node.key()] = true
		for _, n := range append([]dateNode{node}, node.alts...) {
			if n.class == "" {
				continue
			}
			used[i] = true
			if classes, ok := useDate(nodes, used, n, olds, news); ok {
				return classes, true
			}
			used[i] = false
		}
	}
	return nil, false
}

// useDate: el nodo n explica el primer sobrante, y la asignación sigue con
// los demás.
func useDate(nodes []dateNode, used []bool, n dateNode, olds []serverDate, news []searchindex.DateRange) ([]string, bool) {
	if len(news) > 0 && (!n.nvOK || rangeKey(n.nv) != rangeKey(news[0])) {
		return nil, false
	}
	if len(news) == 0 && (n.nvOK || !n.svOK || n.sv.key() != olds[0].key()) {
		return nil, false
	}
	restNews, restOlds := news, olds
	if n.nvOK {
		restNews = news[1:]
	}
	if n.svOK {
		j := slices.IndexFunc(olds, func(o serverDate) bool { return o.key() == n.sv.key() })
		if j < 0 {
			return nil, false
		}
		restOlds = slices.Delete(slices.Clone(olds), j, j+1)
	}
	classes, ok := assignDates(nodes, used, restOlds, restNews)
	if !ok {
		return nil, false
	}
	return append(classes, n.class), true
}
