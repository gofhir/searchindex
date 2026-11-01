//go:build ignore

// Command indexdump corre el Extractor de índices de server (sin cambios, con
// las dependencias de server) sobre un package FHIR de ejemplos y escribe un
// resultado NDJSON por recurso. Lo consume la prueba diferencial de
// gofhir/searchindex (diff_server_test.go), que vive en ese repo: aquí solo
// se produce la salida del Extractor viejo, para no mezclar dependencias.
//
// Lo copia y lo corre scripts/server-diff.sh en un worktree temporal de
// go-fhir-server (sin rama ni commit); no compila dentro de go-searchindex.
//
// Uso (desde go-fhir-server): go run ./cmd/indexdump -version r4 -package hl7.fhir.r4.examples-4.0.1.tgz -out r4.ndjson
// o, con los recursos generados por gen (plan 001f), -ndjson gen-r4.ndjson en
// lugar de -package. Junto a -out escribe <out>.manifest.json: el SHA-256 de
// la entrada, cuántos recursos leyó y escribió, y el de este programa
// (-dumper-sha, que calcula scripts/server-diff.sh).
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/server/internal/fhircontext"
	"github.com/gofhir/server/internal/storage/index"
	"github.com/gofhir/server/internal/terminology/ucum"
	"github.com/gofhir/server/pkg/fhirdefs"
)

// Root es el ExpressionRoot de server en cada valor: la consulta de un
// composite une las filas de sus componentes con el mismo expression_root
// (plan 004 §2.1).
type token struct {
	Param, System, Value, Text, TypeSystem, TypeCode, Root string
}

type str struct {
	Param, Normalized, Original, Root string
}

type ref struct {
	Param, TargetType, TargetID, URL, IdentifierSystem, IdentifierValue, Root string
}

type uri struct {
	Param, Value, Root string
}

// coordinates es un CoordinatesValue de server (near, plan 004).
type coordinates struct {
	Param, Latitude, Longitude string
}

// date es un DateValue de server (plan 002 §11.2): Start y End en RFC 3339
// con nanosegundos, en UTC; End es inclusivo.
type date struct {
	Param, Start, End, Precision, Root string
}

// number es un NumberValue de server (plan 003). Los float64 van como texto
// (strconv 'g', -1): exactos, y un infinito no rompe el JSON.
type number struct {
	Param, Value, Root string
}

// quantity es un QuantityValue de server, con su forma canónica: server
// conecta su UCUMService con SetQuantityCanonicalizer (plan 003, C8b).
type quantity struct {
	Param, Value, System, Code, Unit, ValueNormalized, CodeCanonical, Root string
}

func float(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

// rawEval es la evaluación directa de la expresión con el fhirpath de server, sin
// modelo (como la hace su Extractor), antes de cualquier regla del Extractor:
// permite distinguir lo que pierde fhirpath de lo que pierde el Extractor.
type rawEval struct {
	Count  int      `json:"count"`
	Dates  []string `json:"dates,omitempty"`  // valores que fhirpath sin modelo tipó como Date
	Values []string `json:"values,omitempty"` // cada resultado en JSON (un primitivo, como string JSON)
	Error  string   `json:"error,omitempty"`
	// Expression es la que server evalúa: puede venir de
	// hl7.fhir.uv.extensions y no ser la del package núcleo (plan 002b).
	Expression string `json:"expression,omitempty"`
}

type line struct {
	Name         string             `json:"name"`
	ResourceType string             `json:"resourceType"`
	Error        string             `json:"error,omitempty"`
	Tokens       []token            `json:"tokens"`
	Strings      []str              `json:"strings"`
	References   []ref              `json:"references"`
	URIs         []uri              `json:"uris"`
	Dates        []date             `json:"dates"`
	Numbers      []number           `json:"numbers"`
	Quantities   []quantity         `json:"quantities"`
	Coordinates  []coordinates      `json:"coordinates"`
	Raw          map[string]rawEval `json:"raw"` // por Code
}

// dates: los valores que el Extractor de server lee (el valor mismo, o value
// y code de un objeto, de cada coding y del identifier de una referencia, como
// extractToken y referenceIdentifier) y que fhirpath sin modelo tipó como Date.
func dates(v types.Value) []string {
	if d, ok := v.(types.Date); ok {
		return []string{d.String()}
	}
	o, ok := v.(*types.ObjectValue)
	if !ok {
		return nil
	}
	var out []string
	for _, f := range []string{"value", "code"} {
		if x, ok := o.Get(f); ok {
			if d, ok := x.(types.Date); ok {
				out = append(out, d.String())
			}
		}
	}
	for _, f := range []string{"coding", "identifier"} {
		for _, c := range o.GetCollection(f) {
			out = append(out, dates(c)...)
		}
	}
	return out
}

// proxy replica el proxyResolver de server (extractor.go:1354-1362, con
// parseReference de :830-846). La evaluación usa las mismas opciones que
// evaluateWithResolver (:1367-1373): solo WithResolver, sin modelo.
type proxy struct{}

func (proxy) Resolve(_ context.Context, reference string) ([]byte, error) {
	i := strings.LastIndex(reference, "/")
	if i < 0 {
		return nil, fmt.Errorf("cannot resolve reference: %s", reference)
	}
	prefix, id := reference[:i], reference[i+1:]
	if j := strings.LastIndex(prefix, "/"); j >= 0 {
		prefix = prefix[j+1:]
	}
	return []byte(`{"resourceType":"` + prefix + `","id":"` + id + `"}`), nil
}

func main() {
	version := flag.String("version", "r4", "r4, r4b o r5")
	pkg := flag.String("package", "", "examples package (.tgz)")
	out := flag.String("out", "", "output NDJSON file")
	ndjson := flag.String("ndjson", "", "generated resources, one {name, resource} per line")
	dumperSHA := flag.String("dumper-sha", "", "SHA-256 of this program's source, for the manifest")
	flag.Parse()
	if err := run(*version, *pkg, *ndjson, *out, *dumperSHA); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// manifest ata el volcado a lo que leyó (plan 001f §2.2).
type manifest struct {
	InputSHA256  string `json:"inputSHA256"`
	Read         int    `json:"read"`
	Written      int    `json:"written"`
	DumperSHA256 string `json:"dumperSHA256"`
}

func run(version, pkg, ndjson, out, dumperSHA string) error {
	v := map[string]fhirdefs.Version{"r4": fhirdefs.R4, "r4b": fhirdefs.R4B, "r5": fhirdefs.R5}[version]
	if v == "" {
		return fmt.Errorf("unknown version %q", version)
	}
	ctx, err := fhircontext.NewRegistry(v)
	if err != nil {
		return err
	}
	ex := index.NewExtractor(ctx)
	// Como server en su arranque, sin terminología detrás: el UCUMService
	// solo atiende UCUM.
	canon, err := ucum.NewUCUMService(nil)
	if err != nil {
		return err
	}
	ex.SetQuantityCanonicalizer(canon)
	o, err := os.Create(out)
	if err != nil {
		return err
	}
	defer o.Close()
	w := bufio.NewWriter(o)
	defer w.Flush()
	enc := json.NewEncoder(w)
	m := manifest{DumperSHA256: dumperSHA}
	emit := func(name string, raw []byte) error {
		var head struct{ ResourceType, ID string }
		if json.Unmarshal(raw, &head) != nil || head.ResourceType == "" {
			return nil
		}
		m.Read++
		if err := dump(ctx, ex, enc, name, head.ResourceType, head.ID, raw); err != nil {
			return err
		}
		m.Written++
		return nil
	}
	input := pkg
	if ndjson != "" {
		input = ndjson
	}
	f, err := os.Open(input)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	in := io.TeeReader(bufio.NewReader(f), h)
	if ndjson != "" {
		err = readNDJSON(in, emit)
	} else {
		err = readPackage(in, emit)
	}
	if err != nil {
		return err
	}
	// Lo que quede sin leer también entra en el hash.
	if _, err := io.Copy(io.Discard, in); err != nil {
		return err
	}
	m.InputSHA256 = hex.EncodeToString(h.Sum(nil))
	mb, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(out+".manifest.json", mb, 0o644)
}

// readNDJSON: una línea {name, resource} por recurso. Una línea sin name ni
// resourceType es un error, no se salta (plan 001f §2.2).
func readNDJSON(r io.Reader, emit func(string, []byte) error) error {
	dec := json.NewDecoder(r)
	for n := 1; ; n++ {
		var l struct {
			Name     string          `json:"name"`
			Resource json.RawMessage `json:"resource"`
		}
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		var head struct{ ResourceType string }
		if l.Name == "" || json.Unmarshal(l.Resource, &head) != nil || head.ResourceType == "" {
			return fmt.Errorf("line %d: no name or resourceType", n)
		}
		if err := emit(l.Name, l.Resource); err != nil {
			return err
		}
	}
}

// readPackage: los recursos de un package de ejemplos (.tgz).
func readPackage(r io.Reader, emit func(string, []byte) error) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		base := path.Base(h.Name)
		if path.Dir(h.Name) != "package" || !strings.HasSuffix(base, ".json") || base == "package.json" || strings.HasPrefix(base, ".") {
			continue
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			return err
		}
		if err := emit(base, raw); err != nil {
			return err
		}
	}
}

func dump(ctx *fhircontext.Registry, ex *index.Extractor, enc *json.Encoder, name, resourceType, id string, raw []byte) error {
	l := line{Name: name, ResourceType: resourceType}
	idx, err := ex.Extract(resourceType, id, raw)
	if err != nil {
		l.Error = err.Error()
	} else {
		for _, t := range idx.Tokens {
			l.Tokens = append(l.Tokens, token{t.ParamName, t.System, t.Value, t.Text, t.TypeSystem, t.TypeCode, t.ExpressionRoot})
		}
		for _, s := range idx.Strings {
			l.Strings = append(l.Strings, str{s.ParamName, s.ValueNormalized, s.ValueOriginal, s.ExpressionRoot})
		}
		for _, r := range idx.References {
			l.References = append(l.References, ref{r.ParamName, r.TargetType, r.TargetID, r.ReferenceURL, r.TargetIdentifierSystem, r.TargetIdentifierValue, r.ExpressionRoot})
		}
		for _, u := range idx.URIs {
			l.URIs = append(l.URIs, uri{u.ParamName, u.Value, u.ExpressionRoot})
		}
		for _, d := range idx.Dates {
			l.Dates = append(l.Dates, date{d.ParamName, d.DateStart.UTC().Format(time.RFC3339Nano), d.DateEnd.UTC().Format(time.RFC3339Nano), string(d.Precision), d.ExpressionRoot})
		}
		for _, n := range idx.Numbers {
			l.Numbers = append(l.Numbers, number{n.ParamName, float(n.Value), n.ExpressionRoot})
		}
		for _, c := range idx.Coordinates {
			l.Coordinates = append(l.Coordinates, coordinates{c.ParamName, float(c.Latitude), float(c.Longitude)})
		}
		for _, q := range idx.Quantities {
			l.Quantities = append(l.Quantities, quantity{q.ParamName, float(q.Value), q.System, q.Code, q.Unit, float(q.ValueNormalized), q.CodeCanonical, q.ExpressionRoot})
		}
	}
	l.Raw = map[string]rawEval{}
	for _, sp := range ctx.SearchParameters(resourceType) {
		if sp.Expression == "" {
			continue
		}
		r := rawEval{Expression: sp.Expression}
		if expr, err := fhirpath.Compile(sp.Expression); err != nil {
			r.Error = err.Error()
		} else if col, err := expr.EvaluateWithOptions(raw, fhirpath.WithResolver(proxy{})); err != nil {
			r.Error = err.Error()
		} else {
			r.Count = len(col)
			for _, v := range col {
				r.Dates = append(r.Dates, dates(v)...)
				if o, ok := v.(*types.ObjectValue); ok {
					r.Values = append(r.Values, string(o.Data()))
				} else {
					b, _ := json.Marshal(v.String())
					r.Values = append(r.Values, string(b))
				}
			}
		}
		l.Raw[sp.Code] = r
	}
	return enc.Encode(l)
}
