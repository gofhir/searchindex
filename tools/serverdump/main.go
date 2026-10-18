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
package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/gofhir/fhirpath"
	"github.com/gofhir/fhirpath/types"

	"github.com/gofhir/server/internal/fhircontext"
	"github.com/gofhir/server/internal/storage/index"
	"github.com/gofhir/server/pkg/fhirdefs"
)

type token struct {
	Param, System, Value, Text, TypeSystem, TypeCode string
}

type str struct {
	Param, Normalized, Original string
}

type ref struct {
	Param, TargetType, TargetID, URL, IdentifierSystem, IdentifierValue string
}

type uri struct {
	Param, Value string
}

// rawEval es la evaluación directa de la expresión con el fhirpath de server, sin
// modelo (como la hace su Extractor), antes de cualquier regla del Extractor:
// permite distinguir lo que pierde fhirpath de lo que pierde el Extractor.
type rawEval struct {
	Count  int      `json:"count"`
	Dates  []string `json:"dates,omitempty"`  // valores que fhirpath sin modelo tipó como Date
	Values []string `json:"values,omitempty"` // cada resultado en JSON (un primitivo, como string JSON)
	Error  string   `json:"error,omitempty"`
}

type line struct {
	Name         string             `json:"name"`
	ResourceType string             `json:"resourceType"`
	Error        string             `json:"error,omitempty"`
	Tokens       []token            `json:"tokens"`
	Strings      []str              `json:"strings"`
	References   []ref              `json:"references"`
	URIs         []uri              `json:"uris"`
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
	pkg := flag.String("package", "", "package de ejemplos (.tgz)")
	out := flag.String("out", "", "archivo NDJSON de salida")
	flag.Parse()
	if err := run(*version, *pkg, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(version, pkg, out string) error {
	v := map[string]fhirdefs.Version{"r4": fhirdefs.R4, "r4b": fhirdefs.R4B, "r5": fhirdefs.R5}[version]
	if v == "" {
		return fmt.Errorf("versión desconocida %q", version)
	}
	ctx, err := fhircontext.NewRegistry(v)
	if err != nil {
		return err
	}
	ex := index.NewExtractor(ctx)
	f, err := os.Open(pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	o, err := os.Create(out)
	if err != nil {
		return err
	}
	defer o.Close()
	w := bufio.NewWriter(o)
	defer w.Flush()
	enc := json.NewEncoder(w)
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
		var head struct{ ResourceType, ID string }
		if json.Unmarshal(raw, &head) != nil || head.ResourceType == "" {
			continue
		}
		l := line{Name: base, ResourceType: head.ResourceType}
		idx, err := ex.Extract(head.ResourceType, head.ID, raw)
		if err != nil {
			l.Error = err.Error()
		} else {
			for _, t := range idx.Tokens {
				l.Tokens = append(l.Tokens, token{t.ParamName, t.System, t.Value, t.Text, t.TypeSystem, t.TypeCode})
			}
			for _, s := range idx.Strings {
				l.Strings = append(l.Strings, str{s.ParamName, s.ValueNormalized, s.ValueOriginal})
			}
			for _, r := range idx.References {
				l.References = append(l.References, ref{r.ParamName, r.TargetType, r.TargetID, r.ReferenceURL, r.TargetIdentifierSystem, r.TargetIdentifierValue})
			}
			for _, u := range idx.URIs {
				l.URIs = append(l.URIs, uri{u.ParamName, u.Value})
			}
		}
		l.Raw = map[string]rawEval{}
		for _, sp := range ctx.SearchParameters(head.ResourceType) {
			if sp.Expression == "" {
				continue
			}
			var r rawEval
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
		if err := enc.Encode(l); err != nil {
			return err
		}
	}
}
