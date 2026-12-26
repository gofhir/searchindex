package searchindex_test

// Las reglas de la especificación que comparten los oráculos de fuentes
// (source_completeness_test.go y sus sondas): de qué objetos o primitivos de
// una expresión sale cada valor (§3.1.1.4.8 a §3.1.1.4.13 de search.html), la
// gramática de las referencias (ADR-002) y la normalización de string. Viven
// aquí, no en los oráculos, para que se lean como la especificación y no como
// la producción. Antes eran del clasificador del diferencial contra server
// (plan 004 §8.2); el diferencial ya no las usa.

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/gofhir/fhirpath"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/gofhir/searchindex"
)

// rawNode: un objeto JSON del resultado de una expresión, con la clave bajo
// la que estaba (vacía en un resultado de la expresión) y el objeto que lo
// contiene, o un resultado primitivo.
type rawNode struct {
	key    string
	obj    map[string]any
	parent map[string]any
	pkey   string  // la clave bajo la que estaba el objeto que lo contiene
	prim   *string // un resultado primitivo de la expresión, como texto
	// result: el índice del resultado de la expresión que lo contiene.
	result int
	// typ: el tipo que el modelo da al resultado del que sale el nodo
	// (source_completeness_test.go).
	typ string
	// canonical: el tipo del resultado es canonical o un subtipo suyo según
	// el modelo, que lee el primitivo como url|version (R4 §3.1.1.4.12).
	canonical bool
	// isResource: los tipos de recurso del modelo de la versión, para la
	// gramática de una referencia literal (references.html §2.3.0.2). Nil
	// acepta cualquier nombre de tipo.
	isResource func(string) bool
	// r5: la versión entiende `Tipo/id#hijo` (R5 references §2.1.3.0.12), fijado
	// por rawNodesFor desde el modelo (plan 012, D3).
	r5 bool
}

// modelIsR5 dice si el modelo es de R5, que entiende una referencia a un
// contenido de otro recurso; el parser de producción lo lee de las reglas por
// versión, y el oráculo del número de versión del modelo.
func modelIsR5(model fhirpath.Model) bool {
	vm, ok := model.(fhirpath.VersionedModel)
	return ok && strings.HasPrefix(vm.FHIRVersion(), "5.")
}

// rawNodesFor es rawNodes con la gramática de referencias de la versión del modelo.
func rawNodesFor(values []string, model fhirpath.Model) []rawNode {
	nodes := rawNodes(values, model.IsResource)
	r5 := modelIsR5(model)
	for i := range nodes {
		nodes[i].r5 = r5
	}
	return nodes
}

// isSource: un objeto de un resultado del que puede salir un valor. Es un
// resultado de la expresión o, dentro de uno, un Coding de un
// CodeableConcept, o el concept o el reference de un CodeableReference
// (§3.1.1.4.10 y §3.1.1.4.12). Un objeto más adentro, como el type de un
// Identifier, no se indexa por sí mismo (ronda 3 del review).
func isSource(o rawNode) bool {
	switch o.key {
	case "":
		return true
	case "concept", "reference":
		return o.pkey == ""
	case "coding":
		return o.pkey == "" || o.pkey == "concept"
	}
	return false
}

// rawNodes: los objetos de los resultados (en JSON) y sus resultados
// primitivos, las fuentes de las que sale cada valor de searchindex.
func rawNodes(values []string, isResource func(string) bool) []rawNode {
	var out []rawNode
	for _, o := range rawObjects(values, isResource) {
		if isSource(o) {
			out = append(out, o)
		}
	}
	for i, v := range values {
		if p, ok := rawPrimitive(v); ok {
			out = append(out, rawNode{prim: &p, result: i, isResource: isResource})
		}
	}
	return out
}

// rawObjects: todos los objetos de los resultados, en cualquier profundidad.
func rawObjects(values []string, isResource func(string) bool) []rawNode {
	var out []rawNode
	var walk func(result int, key, pkey string, v any, parent map[string]any)
	walk = func(result int, key, pkey string, v any, parent map[string]any) {
		switch x := v.(type) {
		case map[string]any:
			out = append(out, rawNode{key: key, pkey: pkey, obj: x, parent: parent, result: result, isResource: isResource})
			for k, c := range x {
				walk(result, k, key, c, x)
			}
		case []any:
			for _, c := range x {
				walk(result, key, pkey, c, parent)
			}
		}
	}
	for i, v := range values {
		var x any
		if json.Unmarshal([]byte(v), &x) == nil {
			walk(i, "", "", x, nil)
		}
	}
	return out
}

// stringFields: los campos de HumanName y de Address en los que busca un
// parámetro string (search.html §3.1.1.4.8).
var stringFields = []string{"family", "given", "prefix", "suffix", "text", "line", "city", "district", "state", "postalCode", "country"}

// rawPrimitive: un resultado primitivo, como texto.
func rawPrimitive(v string) (string, bool) {
	var x any
	if json.Unmarshal([]byte(v), &x) != nil {
		return "", false
	}
	switch p := x.(type) {
	case string:
		return p, true
	case bool, float64:
		return fmt.Sprint(p), true
	}
	return "", false
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// tokenText: el texto que acompaña a un objeto para :text (§3.1.1.4.10): el
// text del CodeableConcept que contiene a un Coding, el type.text de un
// Identifier o el text del objeto mismo.
func tokenText(o rawNode) string {
	if o.key == "coding" && o.parent != nil {
		return str(o.parent, "text")
	}
	if typ, ok := o.obj["type"].(map[string]any); ok {
		return str(typ, "text")
	}
	return str(o.obj, "text")
}

// assignerDisplay: Identifier.assigner.display, que :text de R5 también busca
// (§3.2.1.5.5.13; plan 010, D2).
func assignerDisplay(m map[string]any) string {
	a, _ := m["assigner"].(map[string]any)
	return str(a, "display")
}

// hasIndexableCoding: el objeto trae un Coding que produce un token: con
// system, code o display (ADR-001, addCoding).
func hasIndexableCoding(m map[string]any) bool {
	cs, _ := m["coding"].([]any)
	for _, c := range cs {
		if cm, ok := c.(map[string]any); ok && (str(cm, "system") != "" || str(cm, "code") != "" || str(cm, "display") != "") {
			return true
		}
	}
	return false
}

// tokenMatches: el token t puede salir del objeto o, con todos sus campos
// asociados al mismo objeto: system y code (o value), display y el texto
// de su contexto (hallazgo 1 de Codex en la ronda adversarial, y hallazgo 2
// de la ronda 1 del review: antes bastaba que el texto estuviera en raw).
func tokenMatches(o rawNode, t searchindex.Token) bool {
	if !kindFits(o, t.Kind) {
		return false
	}
	if o.key == "reference" {
		// El reference de un CodeableReference no es un token: solo su
		// concept lo es (§3.1.1.4.10 y §3.1.1.4.12).
		return false
	}
	if o.prim != nil {
		// Un primitivo (code, boolean, string…): el resultado mismo.
		return t.System == "" && t.Display == "" && t.Text == "" && t.AssignerDisplay == "" && len(t.Types) == 0 && t.Code == *o.prim
	}
	if t.Kind == "ContactPoint" {
		// DESIGN §7: el token de ContactPoint es solo value, sin system
		// (§3.1.1.4.10).
		return t.System == "" && t.Display == "" && t.Text == "" && t.AssignerDisplay == "" && len(t.Types) == 0 && t.Code != "" && t.Code == str(o.obj, "value")
	}
	code := str(o.obj, "code")
	if code == "" {
		code = str(o.obj, "value")
	}
	if str(o.obj, "system") != t.System || code != t.Code {
		return false
	}
	if t.Display != str(o.obj, "display") || t.Text != tokenText(o) || t.AssignerDisplay != assignerDisplay(o.obj) {
		return false
	}
	if !sameTypes(o.obj, t.Types) {
		return false
	}
	if t.System == "" && t.Code == "" {
		// Sin clave: un Coding con display, o un concepto o un Identifier
		// con texto y sin Coding con clave.
		// ADR-001: el texto del CodeableConcept da su propio token solo si
		// ningún Coding produce uno, y un Coding con display también lo
		// produce (ronda 5 del review). Un Coding sin system, code ni
		// display no produce ninguno, ni siquiera con el texto que hereda:
		// ese lo da el CodeableConcept, una sola vez (R11-2).
		if o.key == "coding" {
			return t.Display != ""
		}
		return (t.Display != "" || t.Text != "" || t.AssignerDisplay != "") && !hasIndexableCoding(o.obj)
	}
	return true
}

// kindFits: Token.Kind es el tipo del resultado de la expresión (index.go),
// también el de sus Coding. El tipo lo da el modelo (rawNode.typ): no hay
// nada que inferir de la estructura del JSON.
func kindFits(o rawNode, kind string) bool {
	return kind == fhirTypeName(o.typ)
}

// packageResource: el recurso de un package .tgz con ese resourceType y url.
func packageResource(t testing.TB, tgz, resourceType, url string) []byte {
	t.Helper()
	f, err := os.Open(tgz)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	prefix := "package/" + resourceType + "-"
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(h.Name, prefix) || !strings.HasSuffix(h.Name, ".json") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		var head struct{ ResourceType, URL string }
		if json.Unmarshal(raw, &head) == nil && head.ResourceType == resourceType && head.URL == url {
			return raw
		}
	}
	t.Fatalf("%s: no %s %s", tgz, resourceType, url)
	return nil
}

// sameTypes: los Types del token son exactamente los Coding con clave de
// type.coding del mismo objeto, como multiconjunto (:of-type, §3.1.1.4.10;
// rondas 2 y 3 del review); un objeto sin type.coding no da Types. Con un
// emparejamiento bipartito (unpaired): una asignación golosa podía dar el
// único Coding de un tipo a otro que tenía más.
func sameTypes(obj map[string]any, types []searchindex.TokenType) bool {
	var codings []map[string]any
	if typ, ok := obj["type"].(map[string]any); ok {
		cs, _ := typ["coding"].([]any)
		for _, c := range cs {
			if cm, ok := c.(map[string]any); ok && (str(cm, "system") != "" || str(cm, "code") != "") {
				codings = append(codings, cm)
			}
		}
	}
	match := func(tt searchindex.TokenType, cm map[string]any) bool {
		return str(cm, "system") == tt.System && str(cm, "code") == tt.Code
	}
	return len(codings) == len(types) && len(unpaired(types, codings, match)) == 0
}

// literalRef: una referencia literal según la ADR-002 sobre references.html
// §2.3.0.2: [base/]Type/id[/_history/version], con el tipo como nombre de
// recurso y el id según su gramática (datatypes.html, id). La base es http o
// https con cualquier ruta, también con segmentos vacíos (`//`), como admite
// `([A-Za-z0-9\-\\.\:\%\$]*\/)+` de §2.3.0.2 (R12-1). La expresión regular
// de §2.3.0.2 dice cuándo una referencia es coherente con una API FHIR, no
// que las demás no lo sean (ADR-002, ronda 4 del review).
var literalRef = regexp.MustCompile(`^(https?://[^/?#]+(?:/[^/?#]*)*/)?([A-Z][A-Za-z]+)/([A-Za-z0-9\-.]{1,64})(/_history/([A-Za-z0-9\-.]{1,64}))?$`)

// idGrammar: la gramática de id (datatypes.html, id).
var idGrammar = regexp.MustCompile(`^[A-Za-z0-9\-.]{1,64}$`)

// uriScheme: un texto con esquema (RFC 3986), como mailto:, es una URI
// absoluta aunque no traiga «//».
var uriScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.\-]*:`)

// refCandidates: las referencias que puede dar una fuente, leídas según la
// ADR-002 y la especificación, sin el parser de searchindex (plan 001f §6,
// «Rediseño tras la ronda 3»). Un objeto Reference tiene una sola lectura;
// un primitivo, la de su tipo: la de canonical separa |version (R4
// §3.1.1.4.12, «canonical»); uri y los demás, la gramática literal (ADR-002).
func refCandidates(o rawNode) []searchindex.Reference {
	isResource := o.isResource
	if isResource == nil {
		isResource = func(string) bool { return true }
	}
	if o.prim != nil {
		text := *o.prim
		if o.canonical {
			url, version, fragment := canonicalSource(text)
			return []searchindex.Reference{{Kind: searchindex.KindCanonical, URL: url, Version: version, Fragment: fragment}}
		}
		return []searchindex.Reference{readReferenceFor(text, "", isResource, o.r5)}
	}
	if rt := str(o.obj, "resourceType"); rt != "" && isResource(rt) {
		// §3.1.1.4.12: un elemento de tipo Resource.
		return []searchindex.Reference{{Kind: searchindex.KindResource, Type: rt, ID: str(o.obj, "id")}}
	}
	ref, refOK := o.obj["reference"].(string)
	ident, _ := o.obj["identifier"].(map[string]any)
	var r searchindex.Reference
	switch {
	case refOK:
		r = readReferenceFor(ref, str(o.obj, "type"), isResource, o.r5)
	case str(ident, "system") != "" || str(ident, "value") != "":
		r = searchindex.Reference{Kind: searchindex.KindLogical}
		if t := str(o.obj, "type"); isResource(t) {
			r.Type = t
		}
	case fhirTypeName(o.typ) == "Reference" && str(o.obj, "display") != "":
		// Solo display: una entrada para :text, sin id ni URL (plan 010, D2).
		r = searchindex.Reference{Kind: searchindex.KindDisplay}
	default:
		return nil
	}
	r.IdentifierSystem, r.IdentifierValue = str(ident, "system"), str(ident, "value")
	r.Display = str(o.obj, "display")
	return []searchindex.Reference{r}
}

// readReference: la lectura de un texto de referencia según la ADR-002.
// rtype es Reference.type: completa Type solo si es un tipo de recurso del
// modelo y la lectura no trae uno, y nunca en contained ni unknown
// (references.html §2.3.0.1).
func readReference(text, rtype string, isResource func(string) bool) searchindex.Reference {
	return readReferenceFor(text, rtype, isResource, false)
}

// readReferenceFor es readReference con la gramática de R5 si r5: una referencia
// a un contenido de otro recurso, `[base/]Tipo/id[/_history/v]#hijo` (R5 references
// §2.1.3.0.12; el hijo con la gramática de id, y `#hijo/_history/v` es inválida).
// Fragment es el hijo, URL el texto entero, y Reference.type es el tipo del hijo
// (TargetType), no el del contenedor (plan 012, D3).
func readReferenceFor(text, rtype string, isResource func(string) bool, r5 bool) searchindex.Reference {
	if r5 {
		if head, frag, ok := strings.Cut(text, "#"); ok && head != "" && idGrammar.MatchString(frag) && !strings.Contains(head, "?") {
			if m := literalRef.FindStringSubmatch(head); m != nil && isResource(m[2]) {
				r := searchindex.Reference{URL: text, Fragment: frag, Type: m[2], ID: m[3], Version: m[5]}
				if m[1] == "" {
					r.Kind = searchindex.KindRelative
				} else {
					r.Kind = searchindex.KindAbsolute
				}
				if rtype != "" && isResource(rtype) {
					r.TargetType = rtype
				}
				return r
			}
		}
	}
	r := searchindex.Reference{URL: text, Kind: searchindex.KindUnknown}
	m := literalRef.FindStringSubmatch(text)
	literal := m != nil && isResource(m[2])
	switch {
	case strings.HasPrefix(text, "#"):
		// references.html §2.3.0.8: «#» es el contenedor y «#id», un recurso
		// contenido, con un id según su gramática; si no, unknown (ADR-002).
		if id := text[1:]; id == "" || idGrammar.MatchString(id) {
			return searchindex.Reference{Kind: searchindex.KindContained, URL: text, ID: id}
		}
		return r
	case strings.HasPrefix(text, "urn:uuid:"), strings.HasPrefix(text, "urn:oid:"):
		// bundle.html §3.3.1.4.2: solo urn:uuid y urn:oid; otro urn es una
		// URI absoluta.
		r.Kind = searchindex.KindURN
	case strings.ContainsAny(text, "?#"):
		// ADR-002: una condicional, o una URL con consulta o fragmento, no
		// es una referencia literal.
		return r
	case strings.Contains(text, "://"):
		r.Kind = searchindex.KindAbsolute
		if literal && m[1] != "" {
			r.Type, r.ID, r.Version = m[2], m[3], m[5]
		}
	case literal && m[1] == "":
		r.Kind, r.Type, r.ID, r.Version = searchindex.KindRelative, m[2], m[3], m[5]
	case uriScheme.MatchString(text):
		r.Kind = searchindex.KindAbsolute
	}
	if r.Kind != searchindex.KindUnknown && r.Type == "" && rtype != "" && isResource(rtype) {
		r.Type = rtype
	}
	return r
}

func refMatches(o rawNode, r searchindex.Reference) bool {
	for _, cand := range refCandidates(o) {
		if cand == r {
			return true
		}
	}
	return false
}

// nodeText: el texto de una fuente, el del primitivo o el JSON del objeto.
func nodeText(n rawNode) string {
	if n.prim != nil {
		return *n.prim
	}
	b, _ := json.Marshal(n.obj)
	return string(b)
}

// tokenRequired: la fuente da un token por §3.1.1.4.10: un primitivo, o un
// objeto con un campo propio del token (system, code, value, display o text)
// cuyos valores no vienen de sus Coding (ADR-001), o un Identifier con
// type.text, que :text también busca (ronda 8 del review).
func tokenRequired(o rawNode) bool {
	if o.prim != nil {
		return true
	}
	if o.key == "reference" {
		return false // el reference de un CodeableReference no da token
	}
	if fhirTypeName(o.typ) == "ContactPoint" {
		// Solo value (§3.1.1.4.10): sin él no hay token (R11-1).
		return str(o.obj, "value") != ""
	}
	if hasIndexableCoding(o.obj) {
		return false
	}
	if typ, ok := o.obj["type"].(map[string]any); ok && str(typ, "text") != "" {
		return true
	}
	if assignerDisplay(o.obj) != "" {
		return true // un Identifier con solo assigner.display (plan 010, D2)
	}
	return slices.ContainsFunc([]string{"system", "code", "value", "display", "text"}, func(f string) bool { return str(o.obj, f) != "" })
}

// refRequired: la fuente da una referencia por §3.1.1.4.12: un primitivo
// (canonical, uri), un Reference con reference o un identifier con system
// o value, un display (plan 010, D2), o un elemento
// de tipo Resource, reconocido como en refCandidates (ronda 8 del review).
func refRequired(o rawNode) bool {
	if o.prim != nil {
		return true
	}
	if rt := str(o.obj, "resourceType"); rt != "" && (o.isResource == nil || o.isResource(rt)) {
		return true
	}
	// «:identifier» (§3.1.1.4.12) busca por system y value: sin ellos el
	// Identifier no da clave y no hay referencia que exigir.
	id, _ := o.obj["identifier"].(map[string]any)
	return str(o.obj, "reference") != "" || str(id, "system") != "" || str(id, "value") != "" ||
		(fhirTypeName(o.typ) == "Reference" && str(o.obj, "display") != "")
}

// primRequired: la fuente de un uri es un resultado primitivo.
func primRequired(o rawNode) bool { return o.prim != nil }

// stringNodes: las fuentes de un valor string, una por texto: el resultado
// primitivo, o cada texto de los campos de stringFields de un resultado
// objeto (search.html §3.1.1.4.8).
func stringNodes(values []string) []rawNode {
	var out []rawNode
	add := func(i int, v string) { out = append(out, rawNode{prim: &v, result: i}) }
	for i, v := range values {
		if p, ok := rawPrimitive(v); ok {
			add(i, p)
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(v), &obj) != nil {
			continue
		}
		for _, f := range stringFields {
			switch x := obj[f].(type) {
			case string:
				add(i, x)
			case []any:
				for _, e := range x {
					if t, ok := e.(string); ok {
						add(i, t)
					}
				}
			}
		}
	}
	return out
}

// uriMatches: un uri es un resultado primitivo.
func uriMatches(o rawNode, u string) bool { return o.prim != nil && *o.prim == u }

// oracleNormalize es una implementación independiente de la regla de R4
// §3.1.1.4.8 (sin acentos ni mayúsculas; los espacios colapsados son decisión
// del plan 001), con la cadena estándar de x/text, para verificar
// NormalizeString valor por valor.
func oracleNormalize(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), runes.Remove(runes.In(unicode.Mc)), runes.Remove(runes.In(unicode.Me)))
	out, _, _ := transform.String(t, strings.ToValidUTF8(s, "�"))
	return strings.Join(strings.Fields(strings.ToLower(out)), " ")
}

// unsupportedFor: searchindex reportó en Unsupported un valor de ese tipo
// para el SearchParameter (valueType vacío: el parámetro entero).
func unsupportedFor(e *searchindex.Extractor, url, valueType string) bool {
	for _, u := range e.Unsupported() {
		if u.URL == url && u.ValueType == valueType {
			return true
		}
	}
	return false
}

// filter: los elementos de xs que cumplen keep, en su orden.
func filter[T any](xs []T, keep func(T) bool) []T {
	var out []T
	for _, x := range xs {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

// canonicalSource separa url|versión#fragmento de un canonical (references.html
// §2.3.0.5 y «Canonical Reference and Fragments»; plan 011b, D6): la versión
// no incluye el fragmento y la URL tampoco. El fragmento va después de la
// versión; antes del «|» (que la especificación no escribe así) se separa
// también. Un «#» sin nada detrás no es un fragmento.
func canonicalSource(text string) (url, version, fragment string) {
	url, version, hasVersion := strings.Cut(text, "|")
	trim := func(s string) (string, string) {
		if i := strings.Index(s, "#"); i >= 0 && i < len(s)-1 {
			return s[:i], s[i+1:]
		}
		return s, ""
	}
	if hasVersion {
		if v, f := trim(version); f != "" {
			return url, v, f
		}
	}
	url, fragment = trim(url)
	return url, version, fragment
}
