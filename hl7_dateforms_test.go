//go:build hl7

package searchindex_test

// Muestra de HL7 de la tabla de formas (plan 002 §11.4): cada forma de la
// sustitución en un elemento date, dateTime e instant, y los pares de límites
// de Period, juzgados por validator_cli en el ambiente fijado. Los veredictos
// esperados salen de la definición de cada tipo en el package núcleo, no de
// ejecutar el validador:
//   - date: «A date or partial date (e.g. just year or year + month). There
//     is no time zone»; sin hora.
//   - dateTime: «If hours and minutes are specified, a time zone SHALL be
//     populated [...]. Seconds must be provided»; la regex admite el segundo
//     60. La de R5 deja la zona opcional, pero la prosa la exige
//     (regexDiverges).
//   - instant: «An instant in time - known at least to the second»; la regex
//     exige la zona.
//   - La fracción: la regex de R4 y R4B admite cualquier largo; la de R5,
//     de 1 a 9 dígitos.
//   - Period, per-1: en R4 y R4B, start <= end; en R5,
//     start.lowBoundary() <= end.highBoundary().

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gofhir/searchindex/internal/hl7"
)

// dateFormHolders: el elemento de un Patient mínimo que lleva cada tipo, y
// la parte de la ubicación donde HL7 tiene que dar el error de una forma
// inválida.
var dateFormHolders = map[string]struct{ json, element string }{
	"date":     {`{"resourceType":"Patient","birthDate":%q}`, "birthDate"},
	"dateTime": {`{"resourceType":"Patient","deceasedDateTime":%q}`, "deceased"},
	"instant":  {`{"resourceType":"Patient","meta":{"lastUpdated":%q}}`, "lastUpdated"},
}

// periodPairValid: el veredicto esperado de cada par de periodPairs, por
// versión. Un límite con hora y sin zona es inválido. per-1 tiene que dar
// verdadero, y vacío no lo es:
//   - R4 y R4B (start <= end): «2020» y «2020-01» comparan precisiones
//     distintas, con el año igual, y dan vacío (FHIRPath, comparación), así que es
//     inválido. Invertido por menos del ancho, 10:30:00.500 <= 10:30:00 es
//     falso.
//   - R5 (start.lowBoundary() <= end.highBoundary()): un dateTime sin zona
//     toma +14:00 en su lowBoundary y -12:00 en su highBoundary (FHIRPath,
//     lowBoundary y highBoundary). Por eso «2020-01-16» contra «2020-01-15»
//     se cumple (15T10:00Z <= 16T11:59:59.999Z), y lo invertido por menos
//     del ancho también
//     (10:30:00.500 <= 10:30:00.999). Con zona mixta, solo una fecha sin hora
//     frente a un offset puede cumplirlo: un dateTime con hora y sin zona es
//     inválido en sí mismo. «2020-01-16» contra «2020-01-15T23:00:00+05:00»
//     da 15T10:00Z <= 15T18:00:00.999Z. Lo confirmó la corrida del 22-10-2026
//     (plan 002 §11.9).
var periodPairValid = map[[2]string]map[string]bool{
	{"2020-01-15T10:30:00+05:30", "2020-01-15T12:00:00"}: {"R4": false, "R4B": false, "R5": false},
	{"2020-01-15T10:30:00", "2020-01-15T10:30:00+05:00"}: {"R4": false, "R4B": false, "R5": false},
	{"2020-01-15", "2020-01-16T10:00:00-03:00"}:          {"R4": true, "R4B": true, "R5": true},
	{"2020", "2020-01"}: {"R4": false, "R4B": false, "R5": true},
	{"2020-01-15T10:30:00.500Z", "2020-01-15T10:30:00Z"}: {"R4": false, "R4B": false, "R5": true},
	{"2020-01-16", "2020-01-15"}:                         {"R4": false, "R4B": false, "R5": true},
	{"2020-01-16", "2020-01-15T23:00:00+05:00"}:          {"R4": false, "R4B": false, "R5": true},
}

// dateFormItem: un recurso de la muestra con su veredicto esperado.
type dateFormItem struct {
	hl7Item
	valid   bool
	element string
}

// proseValid: el veredicto de una forma por tipo, desde dateForms. Las formas
// que agrega la sustitución traen segundos y zona; la fracción de 10 dígitos
// excede la regex de R5.
func proseValid(v version, typ, form string) bool {
	for _, f := range dateForms {
		if f.text == form {
			return f.valid[typ]
		}
	}
	if strings.Contains(form, ".1234567891") && v.name == "R5" {
		return false
	}
	return typ != "date"
}

func dateFormPopulation(t *testing.T, v version) []dateFormItem {
	var out []dateFormItem
	for _, typ := range []string{"date", "dateTime", "instant"} {
		h := dateFormHolders[typ]
		for _, f := range substitutionForms() {
			out = append(out, dateFormItem{hl7Item{"date-forms/" + typ + "/" + f, fmt.Appendf(nil, h.json, f)}, proseValid(v, typ, f), h.element})
		}
	}
	for _, p := range periodPairs {
		valid, ok := periodPairValid[p][v.name]
		if !ok {
			t.Fatalf("Period pair %v has no expected verdict", p)
		}
		out = append(out, dateFormItem{hl7Item{"date-forms/Period/" + p[0] + "/" + p[1],
			fmt.Appendf(nil, `{"resourceType":"Patient","name":[{"family":"x","period":{"start":%q,"end":%q}}]}`, p[0], p[1])}, valid, "period"})
	}
	return out
}

func dateFormsVerdictsPath(v version) string {
	return filepath.Join("testdata", "hl7", "date-forms-"+strings.ToLower(v.name)+".jsonl")
}

// TestHL7DateForms: la muestra tiene sus veredictos versionados, juzgados en
// el ambiente fijado, y cada uno es el que espera la prosa. Una forma
// inválida tiene que dar su error en el elemento que la lleva, no en otro.
// Con SEARCHINDEX_HL7_UPDATE=1 (Java) los juzga.
func TestHL7DateForms(t *testing.T) {
	dir := os.Getenv("SEARCHINDEX_PACKAGES")
	if dir == "" {
		t.Fatal("SEARCHINDEX_PACKAGES not set: run make check-hl7")
	}
	update := os.Getenv("SEARCHINDEX_HL7_UPDATE") != ""
	ds := loadDivergences(t)
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			env := pinnedHL7Env(t, dir, v)
			pop := dateFormPopulation(t, v)
			if update {
				items := make([]hl7Item, len(pop))
				for i, p := range pop {
					items[i] = p.hl7Item
				}
				judgeHL7(t, dir, v, env, items, ds, dateFormsVerdictsPath(v), "date-forms-"+strings.ToLower(v.name), false)
			}
			h, lines, err := hl7.ReadVerdicts(dateFormsVerdictsPath(v))
			if err != nil {
				t.Fatalf("%v (run SEARCHINDEX_HL7_UPDATE=1 make hl7)", err)
			}
			if err := hl7.CheckSummary(h.Packages, env.pkgs); err != nil {
				t.Fatal(err)
			}
			want := hl7.Header{Jar: env.jarSHA, Env: hl7.EnvHash(env.pkgs, env.fhirVersion), FHIRVersion: env.fhirVersion, Policy: hl7.PolicyHash(hl7.ForVersion(ds, env.fhirVersion)), Protocol: hl7.Protocol}
			current := make(map[string]string, len(pop))
			for _, p := range pop {
				current[p.key] = contentHash(p.json)
			}
			if stale := hl7.Stale(want, h, lines, current); len(stale) > 0 {
				t.Fatalf("%d verdicts are stale (run make hl7), e.g. %v", len(stale), stale[:min(5, len(stale))])
			}
			for _, p := range pop {
				l := lines[p.key]
				switch {
				case l.Class == hl7.ClassNoVerdict:
					t.Errorf("%s: the validator gave no verdict", p.key)
				case p.valid && l.Class != hl7.ClassValid:
					t.Errorf("%s: the prose says valid, HL7 says %s: %v", p.key, l.Class, l.Errors)
				case !p.valid && l.Class != hl7.ClassInvalid:
					t.Errorf("%s: the prose says invalid, HL7 says %s", p.key, l.Class)
				case !p.valid && !slices.ContainsFunc(l.Errors, func(e hl7.ErrorAt) bool {
					return slices.ContainsFunc(e.At, func(at string) bool { return strings.Contains(at, p.element) })
				}):
					t.Errorf("%s: HL7 says invalid, but no error is at %s: %v", p.key, p.element, l.Errors)
				}
			}
		})
	}
}
