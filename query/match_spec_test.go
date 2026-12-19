package query_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gofhir/fhirpath"
	r4 "github.com/gofhir/models/r4/v2"
	r4b "github.com/gofhir/models/r4b/v2"
	r5 "github.com/gofhir/models/r5/v2"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Los casos de Match escritos a mano (plan 010, criterio 2). Cada uno cita la
// sección de la especificación de la que sale su esperado, en R4 y R4B (R4
// search.html §3.1.1.4) y en R5 (§3.2.1.5); ninguno sale de correr Match.

const (
	ucumURL = "http://unitsofmeasure.org"
	v2Types = "http://terminology.hl7.org/CodeSystem/v2-0203"
)

func risk(prob string) string {
	return fmt.Sprintf(`{"resourceType":"RiskAssessment","status":"final","subject":{"reference":"Patient/1"},"prediction":[{"probabilityDecimal":%s}]}`, prob)
}

func obsDate(field, value string) string {
	return fmt.Sprintf(`{"resourceType":"Observation","status":"final","code":{"text":"x"},%q:%s}`, field, value)
}

func obsCode(code string) string {
	return fmt.Sprintf(`{"resourceType":"Observation","status":"final","code":%s}`, code)
}

func obsQty(q string) string {
	return fmt.Sprintf(`{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueQuantity":%s}`, q)
}

func obsRef(ref string) string {
	return fmt.Sprintf(`{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":%s}`, ref)
}

func patient(body string) string {
	return fmt.Sprintf(`{"resourceType":"Patient",%s}`, body)
}

// R4 §3.1.1.4.6 y R5 §3.2.1.5.9: «100» es el rango [99.5, 100.5); «100.00», [99.995, 100.005);
// «1e2» es [95, 105) en R4 y R4B y [50, 150) en R5; lt, le, gt y ge comparan con el valor
// exacto; «ne100» es el complemento del rango; «gt0.8» y «gt8e-1» son lo mismo.
func TestSpecMatchNumber(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		type c struct {
			stored, value string
			ok            bool
		}
		cases := []c{
			{"100", "100", true}, {"99.5", "100", true}, {"100.49", "100", true}, {"100.5", "100", false}, {"99.4", "100", false},
			{"100", "100.00", true}, {"100.01", "100.00", false}, {"99.994", "100.00", false},
			{"99.9", "lt100", true}, {"100", "lt100", false}, {"100", "le100", true}, {"100.1", "le100", false},
			{"100.1", "gt100", true}, {"100", "gt100", false}, {"100", "ge100", true}, {"99.9", "ge100", false},
			{"100.6", "ne100", true}, {"100.4", "ne100", false}, {"99.5", "ne100", false},
			{"0.9", "gt0.8", true}, {"0.8", "gt0.8", false}, {"0.75", "gt0.8", false}, {"0.9", "gt8e-1", true}, {"0.8", "gt8e-1", false},
			{"100.1", "sa100", true}, {"100", "sa100", false}, {"99.9", "eb100", true}, {"100", "eb100", false},
			// ap: «the recommended value for the approximation is 10% of the stated value» (R4 §3.1.1.4.5): [90, 110].
			{"91", "ap100", true}, {"110", "ap100", true}, {"111", "ap100", false}, {"89", "ap100", false},
		}
		if v.family == "R4" {
			// R4 §3.1.1.4.6: «1e2 ... searching for values in the range [95 ... 105)».
			cases = append(cases, c{"95", "1e2", true}, c{"104.9", "1e2", true}, c{"105", "1e2", false}, c{"94.9", "1e2", false}, c{"120", "1e2", false})
		} else {
			// R5 §3.2.1.5.9: «1e2 ... the range [50 ... 150)».
			cases = append(cases, c{"50", "1e2", true}, c{"149", "1e2", true}, c{"150", "1e2", false}, c{"49", "1e2", false}, c{"120", "1e2", true})
		}
		for _, k := range cases {
			e.want(t, k.stored+" "+k.value, k.ok, "RiskAssessment", risk(k.stored), "probability", k.value)
		}
		// Un OR: el prefijo vale solo para su valor (R5 §3.2.1.5.6): «lt60,gt100».
		e.want(t, "or lt60,gt100 low", true, "RiskAssessment", risk("50"), "probability", "lt60,gt100")
		e.want(t, "or lt60,gt100 mid", false, "RiskAssessment", risk("80"), "probability", "lt60,gt100")
		e.want(t, "or lt60,gt100 high", true, "RiskAssessment", risk("120"), "probability", "lt60,gt100")
	})
}

// R4 §3.1.1.4.7 y R5 §3.2.1.5.8: los ejemplos de la sección de fecha, con sus prefijos.
func TestSpecMatchDate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		dt := func(s string) string { return obsDate("effectiveDateTime", `"`+s+`"`) }
		per := func(start, end string) string {
			p := "{"
			if start != "" {
				p += `"start":"` + start + `"`
			}
			if end != "" {
				if start != "" {
					p += ","
				}
				p += `"end":"` + end + `"`
			}
			return obsDate("effectivePeriod", p+"}")
		}
		timing := obsDate("effectiveTiming", `{"event":["2013-01-10T00:00:00Z","2013-01-20T00:00:00Z"]}`)
		type c struct {
			name, res, value string
			ok               bool
		}
		cases := []c{
			// «[parameter]=eq2013-01-14»: 00:00 y 10:00 casan, 2013-01-15T00:00 no.
			{"eq 00:00", dt("2013-01-14T00:00:00Z"), "eq2013-01-14", true}, {"eq 10:00", dt("2013-01-14T10:00:00Z"), "2013-01-14", true},
			{"eq next day", dt("2013-01-15T00:00:00Z"), "eq2013-01-14", false},
			// «[parameter]=ne2013-01-14»: 15T00:00 casa; 14T00:00 y 14T10:00 no.
			{"ne next day", dt("2013-01-15T00:00:00Z"), "ne2013-01-14", true}, {"ne 00:00", dt("2013-01-14T00:00:00Z"), "ne2013-01-14", false},
			{"ne 10:00", dt("2013-01-14T10:00:00Z"), "ne2013-01-14", false},
			// «lt2013-01-14T10:00»: el día 2013-01-14 casa, porque incluye la parte antes de las 10; gt lo mismo, después.
			{"lt day vs instant", dt("2013-01-14"), "lt2013-01-14T10:00:00Z", true}, {"gt day vs instant", dt("2013-01-14"), "gt2013-01-14T10:00:00Z", true},
			// «ge2013-03-14»: «from 21-Jan 2013 onwards» casa; «le»: lo mismo.
			{"ge open end", per("2013-01-21", ""), "ge2013-03-14", true}, {"le open end", per("2013-01-21", ""), "le2013-03-14", true},
			// «sa2013-03-14».
			{"sa from 15-Mar", per("2013-03-15", ""), "sa2013-03-14", true}, {"sa from 21-Jan", per("2013-01-21", ""), "sa2013-03-14", false},
			{"sa before 21-Jan", per("", "2013-01-21"), "sa2013-03-14", false},
			// «eb2013-03-14».
			{"eb from 15-Mar", per("2013-03-15", ""), "eb2013-03-14", false}, {"eb from 21-Jan", per("2013-01-21", ""), "eb2013-03-14", false},
			{"eb before 21-Jan", per("", "2013-01-21"), "eb2013-03-14", true},
			// «ap2013-03-14»: 14-Mar-2013 casa; 15-Jun-2015, con 10% de la distancia a Now (09-12-2026) ≈ 1,4 años, no.
			{"ap same", dt("2013-03-14"), "ap2013-03-14", true}, {"ap far", dt("2015-06-15"), "ap2013-03-14", false},
			// R4 §3.1.1.4.5: «for a date, 10% of the gap between now and the date» (≈ 1,4 años aquí): julio de 2013 está dentro.
			{"ap near", dt("2013-06-01"), "ap2013-03-14", true}, {"ap before", dt("2012-06-01"), "ap2013-03-14", true}, {"ap too early", dt("2010-01-01"), "ap2013-03-14", false},
			// Period abierto: «a missing lower boundary is "less than" any actual date», el superior «greater than».
			{"open start lt", per("", "2013-01-21"), "lt2013-01-14", true}, {"open start eq", per("", "2013-01-21"), "eq2013-01", false},
			{"open start le", per("", "2013-01-21"), "le2013-01-14", true}, {"open start gt", per("", "2013-01-21"), "gt2013-01-14", true},
			{"open end gt", per("2013-01-21", ""), "gt2099-01-01", true}, {"open end eq", per("2013-01-21", ""), "eq2013", false},
			{"open end lt", per("2013-01-21", ""), "lt2013-01-01", false},
			// Period cerrado: el rango del mes contiene al periodo.
			{"period in month", per("2013-01-10", "2013-01-20"), "eq2013-01", true}, {"period not in day", per("2013-01-10", "2013-01-20"), "eq2013-01-15", false},
			{"period gt inner day", per("2013-01-10", "2013-01-20"), "gt2013-01-15", true}, {"period lt inner day", per("2013-01-10", "2013-01-20"), "lt2013-01-15", true},
			{"period sa inner day", per("2013-01-10", "2013-01-20"), "sa2013-01-15", false}, {"period eb inner day", per("2013-01-10", "2013-01-20"), "eb2013-01-15", false},
			{"period ap overlap", per("2013-01-10", "2013-01-20"), "ap2013-01-15", true},
			// Timing: «only the outer limits matter».
			{"timing eq month", timing, "eq2013-01", true}, {"timing eq mid day", timing, "eq2013-01-15", false}, {"timing sa", timing, "sa2013-01-05", true},
			{"timing eb", timing, "eb2013-01-25", true}, {"timing sa inside", timing, "sa2013-01-15", false},
			// Bordes del intervalo de un instante [10:00:00, 10:00:01).
			{"gt same instant", dt("2013-01-14T10:00:00Z"), "gt2013-01-14T10:00:00Z", false}, {"ge same instant", dt("2013-01-14T10:00:00Z"), "ge2013-01-14T10:00:00Z", true},
			{"lt same instant", dt("2013-01-14T10:00:00Z"), "lt2013-01-14T10:00:00Z", false}, {"le same instant", dt("2013-01-14T10:00:00Z"), "le2013-01-14T10:00:00Z", true},
			{"eb next second", dt("2013-01-14T10:00:00Z"), "eb2013-01-14T10:00:01Z", true}, {"eb same instant", dt("2013-01-14T10:00:00Z"), "eb2013-01-14T10:00:00Z", false},
			{"sa previous second", dt("2013-01-14T10:00:00Z"), "sa2013-01-14T09:59:59Z", true}, {"sa same instant", dt("2013-01-14T10:00:00Z"), "sa2013-01-14T10:00:00Z", false},
			// El día tiene [00:00, 24:00): sa del día solo desde el siguiente.
			{"sa day next", dt("2013-01-15T00:00:00Z"), "sa2013-01-14", true}, {"sa day last second", dt("2013-01-14T23:59:59Z"), "sa2013-01-14", false},
			{"eb day previous", dt("2013-01-13T23:59:59Z"), "eb2013-01-14", true}, {"eb day first", dt("2013-01-14T00:00:00Z"), "eb2013-01-14", false},
		}
		for _, k := range cases {
			e.want(t, k.name, k.ok, "Observation", k.res, "date", k.value)
		}
	})
}

// R4 §3.1.1.4.11: los ejemplos de la sección de cantidad. R4 §3.1.1.4.5 y datatypes.html (Quantity.comparator):
// un valor guardado con comparator «<» es todo lo menor que ese valor.
func TestSpecMatchQuantity(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		mg := obsQty(`{"value":5.4,"unit":"mg","system":"` + ucumURL + `","code":"mg"}`)
		cmp := func(op string) string {
			return obsQty(`{"value":5,"comparator":"` + op + `","unit":"mg","system":"` + ucumURL + `","code":"mg"}`)
		}
		// Un SampledData es el Range [min, max] de data × factor + origin, en la unidad de origin (plan 003, D3).
		sampled := `{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueSampledData":{"origin":{"value":0,"unit":"mV","system":"` + ucumURL + `","code":"mV"},"period":1,"dimensions":1,"data":"1 5 3"}}`
		u := "|" + ucumURL + "|"
		type c struct {
			name, res, value string
			ok               bool
		}
		cases := []c{
			{"value and unit", mg, "5.4" + u + "mg", true}, {"code only", mg, "5.4||mg", true}, {"any unit", mg, "5.4", true},
			{"other code", mg, "5.4" + u + "g", false}, {"other system", mg, "5.4|http://example.org|mg", false},
			{"other value", mg, "5.5" + u + "mg", false}, {"le", mg, "le5.4" + u + "mg", true}, {"lt", mg, "lt5.4" + u + "mg", false},
			{"ap edge", mg, "ap6" + u + "mg", true}, {"ap far", mg, "ap7" + u + "mg", false},
			// Un comparator guardado. En los extremos cerrados, ge y le siguen la
			// definición formal (R4 §3.1.1.4.5, R5 §3.2.1.5.6): ge es «the range above
			// the search value intersects ... or the range of the search value fully
			// contains the range of the target value»; el rango de arriba excluye el
			// valor mismo (gt5 sobre «<=5» es falso), así que «<=5» no casa con ge5.
			{"< lt", cmp("<"), "lt6||mg", true}, {"< gt", cmp("<"), "gt6||mg", false}, {"< eq", cmp("<"), "5||mg", false}, {"< ge", cmp("<"), "ge4||mg", true},
			{"< eb", cmp("<"), "eb6||mg", true}, {"< sa", cmp("<"), "sa3||mg", false},
			{">= gt", cmp(">="), "gt100||mg", true}, {">= lt", cmp(">="), "lt5||mg", false}, {">= le", cmp(">="), "le6||mg", true}, {">= le edge", cmp(">="), "le5||mg", false},
			{"> le edge", cmp(">"), "le5||mg", false}, {"<= ge edge", cmp("<="), "ge5||mg", false}, {"< ge edge", cmp("<"), "ge5||mg", false},
			{">= ge edge", cmp(">="), "ge5||mg", true}, {"<= le edge", cmp("<="), "le5||mg", true},
			// Range de SampledData: [1, 5] mV.
			{"range eq", sampled, "3||mV", false}, {"range gt", sampled, "gt4||mV", true}, {"range gt edge", sampled, "gt5||mV", false},
			{"range ge edge", sampled, "ge5||mV", false}, {"range le edge", sampled, "le1||mV", false}, {"range ge", sampled, "ge4||mV", true}, {"range lt", sampled, "lt2||mV", true}, {"range lt edge", sampled, "lt1||mV", false},
			{"range sa", sampled, "sa0||mV", true}, {"range sa edge", sampled, "sa1||mV", false}, {"range eb", sampled, "eb6||mV", true},
			{"range eb edge", sampled, "eb5||mV", false}, {"range wide eq", sampled, "ap3||mV", true}, {"range other unit", sampled, "gt0||mg", false},
		}
		for _, k := range cases {
			e.want(t, k.name, k.ok, "Observation", k.res, "value-quantity", k.value)
		}
		// «5.40e-3|http://unitsofmeasure.org|g» es 5,4 mg en gramos: solo con la forma canónica (R4 §3.1.1.4.11: «the
		// search processor may choose to perform a search based on canonical units»).
		res := e.extract(t, "Observation", mg)
		for _, k := range []struct {
			value string
			ok    bool
		}{{"gt5e-3" + u + "m", false}, {"5.40e-3" + u + "g", true}, {"5.4e-3" + u + "g", true}, {"5.5e-3" + u + "g", false}, {"gt5e-3" + u + "g", true}, {"5.4" + u + "g", false}} {
			got, err := e.matchWith(t, res, "Observation", nil, []query.MatchOption{query.WithQuantities(e.ucum)}, "value-quantity", k.value)
			if err != nil || got != k.ok {
				t.Errorf("canonical %s = %v, %v; want %v", k.value, got, err, k.ok)
			}
			if got, err := e.matchWith(t, res, "Observation", nil, nil, "value-quantity", k.value); err != nil || got {
				t.Errorf("without the canonicalizer %s = %v, %v; want false (a different unit)", k.value, got, err)
			}
		}
	})
}

// R4 §3.1.1.4.8: los ejemplos de la sección de string.
func TestSpecMatchString(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		given := func(g string) string { return patient(`"name":[{"family":"Carreño Quinones","given":["` + g + `"]}]`) }
		for _, k := range []struct {
			name, res, key, value string
			ok                    bool
		}{
			{"eve starts Eve", given("Eve"), "given", "eve", true}, {"eve starts Evelyn", given("Evelyn"), "given", "eve", true},
			{"eve not in Severine", given("Severine"), "given", "eve", false},
			{"contains Severine", given("Severine"), "given:contains", "eve", true}, {"contains Eve", given("Eve"), "given:contains", "eve", true},
			{"exact Eve", given("Eve"), "given:exact", "Eve", true}, {"exact eve", given("eve"), "given:exact", "Eve", false}, {"exact EVE", given("EVE"), "given:exact", "Eve", false},
			{"exact Evelyn", given("Evelyn"), "given:exact", "Eve", false},
			// «insensitive to casing and included combining characters, like accents».
			{"accent", given("x"), "family", "carreno", true}, {"accent contains", given("x"), "family:contains", "QUINONES", true},
			{"family starts, not middle", given("x"), "family", "quinones", false},
			// Un valor que se normaliza a nada (solo una marca combinante) no restringe: no casa con todo.
			{"only a mark", given("x"), "family", "́", false}, {"only a mark contains", given("x"), "family:contains", "́", false},
			// Los escapes: «\,» es una coma del valor, no un OR (R4 §3.1.1.7).
			{"escaped comma", patient(`"name":[{"family":"Smith, Jr"}]`), "family", `smith\, jr`, true}, {"escaped comma is not an or", patient(`"name":[{"family":"Jr"}]`), "family", `smith\,jr`, false},
			{"or of two", given("x"), "family", "zzz,carreno", true},
		} {
			e.want(t, k.name, k.ok, "Patient", k.res, k.key, k.value)
		}
	})
}

// R4 §3.1.1.4.10 y R5 §3.2.1.5.5 (texto, not, of-type) y §3.2.1.5.5.13 (text en un Identifier).
func TestSpecMatchToken(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		code := func(system, c, display string) string {
			return obsCode(`{"coding":[{"system":"` + system + `","code":"` + c + `","display":"` + display + `"}]}`)
		}
		loinc := code("http://loinc.org", "2160-0", "Creatinine")
		noSystem := `{"resourceType":"Observation","status":"final","code":{"coding":[{"code":"x"}]}}`
		for _, k := range []struct {
			name, res, key, value string
			ok                    bool
		}{
			// [parameter]=[code], [system]|[code], |[code], [system]|.
			{"code", loinc, "code", "2160-0", true}, {"sys|code", loinc, "code", "http://loinc.org|2160-0", true},
			{"|code with a system", loinc, "code", "|2160-0", false}, {"sys|", loinc, "code", "http://loinc.org|", true},
			{"other sys|code", loinc, "code", "http://snomed.info/sct|2160-0", false}, {"other sys|", loinc, "code", "http://snomed.info/sct|", false},
			{"other code", loinc, "code", "2160-1", false}, {"case sensitive", code("s", "ABC", "d"), "code", "abc", false},
			{"|code without system", noSystem, "code", "|x", true}, {"code without system", noSystem, "code", "x", true},
			{"sys|code without system", noSystem, "code", "s|x", false}, {"sys| without system", noSystem, "code", "s|", false},
			{"or", loinc, "code", "zzz,2160-0", true},
			// :text busca en Coding.display y CodeableConcept.text, como un string que empieza con.
			{"text display", code("s", "c", "Headache finding"), "code:text", "headache", true},
			{"text starts, not inside", code("s", "c", "Acute headache"), "code:text", "headache", false},
			{"text acute", code("s", "c", "Acute headache"), "code:text", "acute", true},
			{"text concept", obsCode(`{"text":"Creatinine in serum"}`), "code:text", "creat", true},
			{"text ignores the code", loinc, "code:text", "2160", false},
			// :not incluye los recursos sin valor, también con solo una extensión (R5 §3.2.1.5.5.10).
			{"not female", patient(`"gender":"female"`), "gender:not", "male", true}, {"not male", patient(`"gender":"male"`), "gender:not", "male", false},
			{"not without gender", patient(`"active":true`), "gender:not", "male", true},
			{"not with only an extension", patient(`"_gender":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]}`), "gender:not", "male", true},
			// :of-type: system|code|value contra Identifier.type.coding y Identifier.value.
			{"of-type", patient(`"identifier":[{"type":{"coding":[{"system":"` + v2Types + `","code":"MR"}]},"value":"12345"}]`), "identifier:of-type", v2Types + "|MR|12345", true},
			{"of-type other value", patient(`"identifier":[{"type":{"coding":[{"system":"` + v2Types + `","code":"MR"}]},"value":"12345"}]`), "identifier:of-type", v2Types + "|MR|99999", false},
			{"of-type other code", patient(`"identifier":[{"type":{"coding":[{"system":"` + v2Types + `","code":"MR"}]},"value":"12345"}]`), "identifier:of-type", v2Types + "|MRT|12345", false},
			{"of-type no type", patient(`"identifier":[{"system":"s","value":"12345"}]`), "identifier:of-type", v2Types + "|MR|12345", false},
			{"identifier sys|value", patient(`"identifier":[{"system":"http://example.org/ehr-er","value":"12345"}]`), "identifier", "http://example.org/ehr-er|12345", true},
			{"identifier any system", patient(`"identifier":[{"system":"http://example.org/ehr-er","value":"12345"}]`), "identifier", "12345", true},
			{"identifier |value", patient(`"identifier":[{"system":"http://example.org/ehr-er","value":"12345"}]`), "identifier", "|12345", false},
		} {
			e.want(t, k.name, k.ok, patientOrObs(k.res), k.res, k.key, k.value)
		}

		// :text sobre Identifier.assigner.display: solo R5 (§3.2.1.5.5.13); R4 lo limita a Identifier.type.text.
		assigner := patient(`"identifier":[{"assigner":{"display":"Hospital Central"}}]`)
		e.want(t, "assigner display only", v.family == "R5", "Patient", assigner, "identifier:text", "hospital")
		e.want(t, "type text", true, "Patient", patient(`"identifier":[{"type":{"text":"Medical record"},"value":"1"}]`), "identifier:text", "medical")
		e.want(t, "assigner other text", false, "Patient", assigner, "identifier:text", "zzz")
		// Un Identifier con solo assigner.display no tiene código: no casa con un valor ni con :missing=true.
		e.want(t, "assigner only has no value", false, "Patient", assigner, "identifier", "hospital")
		e.want(t, "assigner only is present", false, "Patient", assigner, "identifier:missing", "true")

		// :code-text, solo R5 (TU): el inicio del código sin distinguir mayúsculas (language:code-text=EN casa con en-AU).
		if v.family == "R5" {
			lang := patient(`"communication":[{"language":{"coding":[{"system":"urn:ietf:bcp:47","code":"en-AU"}]}}]`)
			e.want(t, "code-text en-AU", true, "Patient", lang, "language:code-text", "EN")
			e.want(t, "code-text fr", false, "Patient", lang, "language:code-text", "fr")
			e.want(t, "code-text not inside", false, "Patient", lang, "language:code-text", "AU")
		}
	})
}

func patientOrObs(res string) string {
	if len(res) > 25 && res[:25] == `{"resourceType":"Patient"` {
		return "Patient"
	}
	return "Observation"
}

// :not con varios valores: R4 §3.1.1.4.10 niega el conjunto («do not have a matching item»: ninguno de los
// valores) y R5 §3.2.1.5.5.10 es la unión de las negaciones («the union ... will always contain all records»).
func TestSpecMatchNotWithOr(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		r4 := v.family == "R4"
		for _, k := range []struct {
			gender string
			r4, r5 bool
		}{
			{"male", false, true}, {"female", false, true}, {"other", true, true},
		} {
			want := k.r5
			if r4 {
				want = k.r4
			}
			e.want(t, k.gender, want, "Patient", patient(`"gender":"`+k.gender+`"`), "gender:not", "male,female")
		}
		e.want(t, "no gender", true, "Patient", patient(`"active":true`), "gender:not", "male,female")
		// Con un solo valor las dos reglas coinciden.
		e.want(t, "single male", false, "Patient", patient(`"gender":"male"`), "gender:not", "male")
		e.want(t, "single female", true, "Patient", patient(`"gender":"female"`), "gender:not", "male")
	})
}

// R4 §3.1.1.4.18 y R5 §3.2.1.5.5.9: :missing=true casa con la ausencia, también la de un elemento con solo
// extensiones; con un valor del mismo parámetro la consulta no casa nunca (plan 010, §1.2).
func TestSpecMatchMissing(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		absent := `"_birthDate":{"extension":[{"url":"http://hl7.org/fhir/StructureDefinition/data-absent-reason","valueCode":"unknown"}]}`
		for _, k := range []struct {
			name, res, value string
			ok               bool
		}{
			{"true on absent", patient(`"active":true`), "true", true}, {"false on absent", patient(`"active":true`), "false", false},
			{"true on present", patient(`"birthDate":"2020-01-01"`), "true", false}, {"false on present", patient(`"birthDate":"2020-01-01"`), "false", true},
			{"true on extension only", patient(absent), "true", true}, {"false on extension only", patient(absent), "false", false},
		} {
			e.want(t, k.name, k.ok, "Patient", k.res, "birthdate:missing", k.value)
		}
		// :missing=true y un valor del mismo parámetro: no casa, tenga o no el valor.
		for _, res := range []string{patient(`"gender":"male"`), patient(`"active":true`)} {
			e.want(t, "missing and value", false, "Patient", res, "gender:missing", "true", "gender", "male")
		}
		e.want(t, "not missing and value", true, "Patient", patient(`"gender":"male"`), "gender:missing", "false", "gender", "male")
	})
}

// R4 §3.1.1.4.12, §3.1.1.4.13 y R5 §3.2.1.5.11.
func TestSpecMatchReference(t *testing.T) {
	const base = "http://example.org/fhir"
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		ref := func(r string) string { return obsRef(`{"reference":"` + r + `"}`) }
		r5 := v.family == "R5"
		withBase := []query.ParseOption{query.Base(base)}
		matchBase := func(name string, ok bool, res string, base []query.ParseOption, kv ...string) {
			t.Helper()
			got, err := e.matchWith(t, e.extract(t, "Observation", res), "Observation", base, nil, kv...)
			if err != nil || got != ok {
				t.Errorf("%s: %v = %v, %v; want %v", name, kv, got, err, ok)
			}
		}
		// Un valor relativo casa con la referencia relativa y, con Base, con la absoluta equivalente.
		matchBase("relative to relative", true, ref("Patient/123"), nil, "subject", "Patient/123")
		matchBase("relative to absolute with Base", true, ref(base+"/Patient/123"), withBase, "subject", "Patient/123")
		matchBase("relative to absolute without Base", false, ref(base+"/Patient/123"), nil, "subject", "Patient/123")
		matchBase("absolute to relative with Base", true, ref("Patient/123"), withBase, "subject", base+"/Patient/123")
		matchBase("absolute to relative without Base", false, ref("Patient/123"), nil, "subject", base+"/Patient/123")
		matchBase("absolute to absolute without Base", true, ref(base+"/Patient/123"), nil, "subject", base+"/Patient/123")
		matchBase("absolute to absolute with Base", true, ref(base+"/Patient/123"), withBase, "subject", base+"/Patient/123")
		// El mismo tipo e id en dos servidores: son recursos distintos.
		matchBase("other server", false, ref("http://other.org/fhir/Patient/123"), withBase, "subject", "Patient/123")
		matchBase("other server value", false, ref("http://other.org/fhir/Patient/123"), withBase, "subject", base+"/Patient/123")
		matchBase("other server is its own", true, ref("http://other.org/fhir/Patient/123"), []query.ParseOption{query.Base("http://other.org/fhir/")}, "subject", "Patient/123")
		matchBase("other server literal", true, ref("http://other.org/fhir/Patient/123"), withBase, "subject", "http://other.org/fhir/Patient/123")
		// [id] casa con cualquier tipo; con :[type] solo con ese; el id es completo, no un sufijo.
		matchBase("id any type", true, ref("Group/123"), nil, "subject", "123")
		matchBase("id Patient", true, ref("Patient/123"), nil, "subject", "123")
		matchBase("type modifier", true, ref("Patient/123"), nil, "subject:Patient", "123")
		matchBase("type modifier other type", false, ref("Group/123"), nil, "subject:Patient", "123")
		matchBase("type modifier absolute with Base", true, ref(base+"/Patient/123"), withBase, "subject:Patient", "123")
		matchBase("type modifier absolute without Base", false, ref(base+"/Patient/123"), nil, "subject:Patient", "123")
		matchBase("not a suffix", false, ref("Patient/1123"), nil, "subject", "123")
		matchBase("not a suffix 2", false, ref("Patient/123"), nil, "subject", "23")
		matchBase("other type", false, ref("Group/123"), nil, "subject", "Patient/123")
		matchBase("contained", false, ref("#p1"), nil, "subject", "p1")
		// Versiones. R5 §3.2.1.5.11: una consulta relativa sin versión casa con una referencia versionada; una
		// absoluta no casa con una relativa versionada. R4 no dice nada: solo la forma exacta.
		matchBase("unversioned query, versioned entry", r5, ref("Patient/123/_history/1"), nil, "subject", "Patient/123")
		matchBase("id query, versioned entry", r5, ref("Patient/123/_history/1"), nil, "subject", "123")
		matchBase("absolute query, versioned relative entry", false, ref("Patient/123/_history/1"), withBase, "subject", base+"/Patient/123")
		matchBase("unversioned query, versioned absolute entry", r5, ref(base+"/Patient/123/_history/1"), withBase, "subject", "Patient/123")
		matchBase("versioned query", true, ref("Patient/123/_history/1"), nil, "subject", "Patient/123/_history/1")
		matchBase("versioned query other version", false, ref("Patient/123/_history/2"), nil, "subject", "Patient/123/_history/1")
		matchBase("versioned query unversioned entry", false, ref("Patient/123"), nil, "subject", "Patient/123/_history/1")
		// Una URL de otro servidor se compara literal, con su versión: otra versión, o una entrada sin versión
		// ante una consulta versionada, no casan.
		const other = "http://other.org/fhir/Patient/123"
		matchBase("other server same version", true, ref(other+"/_history/1"), withBase, "subject", other+"/_history/1")
		matchBase("other server other version", false, ref(other+"/_history/2"), withBase, "subject", other+"/_history/1")
		matchBase("other server versioned query unversioned entry", false, ref(other), withBase, "subject", other+"/_history/1")
		// :identifier busca en Reference.identifier, como un token.
		logical := obsRef(`{"identifier":{"system":"http://acme.org/fhir/identifier/mrn","value":"123456"}}`)
		matchBase("identifier", true, logical, nil, "subject:identifier", "http://acme.org/fhir/identifier/mrn|123456")
		matchBase("identifier value", true, logical, nil, "subject:identifier", "123456")
		matchBase("identifier other", false, logical, nil, "subject:identifier", "http://acme.org/fhir/identifier/mrn|999")
		matchBase("identifier on a literal", false, ref("Patient/1"), nil, "subject:identifier", "123456")
		matchBase("logical is not a reference", false, logical, nil, "subject", "Patient/123")
		// R5 §3.2.1.5.5.13 (TU): :text busca en Reference.display, también en una referencia que solo trae display.
		if r5 {
			display := obsRef(`{"display":"Patient X"}`)
			matchBase("text display only", true, display, nil, "subject:text", "patient")
			matchBase("text display other", false, display, nil, "subject:text", "zzz")
			matchBase("code-text display", true, display, nil, "subject:code-text", "patient")
			matchBase("text with a reference", true, obsRef(`{"reference":"Patient/1","display":"Jane Doe"}`), nil, "subject:text", "jane")
			matchBase("display is not a reference", false, display, nil, "subject", "Patient/1")
			matchBase("display only is present", false, display, nil, "subject:missing", "true")
		}
	})
}

// R4 §3.1.1.4.13 y R5 §3.2.1.6.2: :below de un canonical sin versión casa con todas las versiones de esa URL.
func TestSpecMatchCanonicalBelow(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		const url = "http://example.org/fhir/questionnaire/patient-intake"
		qr := func(q string) string {
			return `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + q + `"}`
		}
		for _, k := range []struct {
			name, res, key, value string
			ok                    bool
		}{
			{"below, versioned 3.0", qr(url + "|3.0"), "questionnaire:below", url, true}, {"below, versioned 1.0", qr(url + "|1.0"), "questionnaire:below", url, true},
			{"below, unversioned", qr(url), "questionnaire:below", url, true}, {"below, other url", qr("http://example.org/other|1.0"), "questionnaire:below", url, false},
			{"url|version", qr(url + "|3.0"), "questionnaire", url + "|3.0", true}, {"url|other version", qr(url + "|3.0"), "questionnaire", url + "|4.0", false},
			{"url, unversioned entry", qr(url), "questionnaire", url, true}, {"url, versioned entry", qr(url + "|3.0"), "questionnaire", url, false},
		} {
			e.want(t, k.name, k.ok, "QuestionnaireResponse", k.res, k.key, k.value)
		}
		// Con una versión parcial, :below va al 011.
		q, err := parse(t, defs, "QuestionnaireResponse", "questionnaire:below", url+"|1")
		if !errors.Is(err, query.ErrNotInThisIncrement) || len(q.Filters) != 0 {
			t.Errorf("below with a partial version: %v", err)
		}
	})
}

// R4 §3.1.1.4.9 y R5 §3.2.1.5.5: uri exacto, :above y :below (por prefijo de texto en R4; por segmentos de ruta en R5).
func TestSpecMatchURI(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		vs := func(u string) string { return `{"resourceType":"ValueSet","status":"draft","url":"` + u + `"}` }
		r5 := v.family == "R5"
		for _, k := range []struct {
			name, url, key, value string
			ok                    bool
		}{
			{"exact", "http://acme.org/fhir/ValueSet/123", "url", "http://acme.org/fhir/ValueSet/123", true},
			{"case sensitive", "http://acme.org/fhir/ValueSet/123", "url", "http://acme.org/fhir/valueset/123", false},
			{"entire uri", "http://acme.org/fhir/ValueSet/123", "url", "http://acme.org/fhir/ValueSet", false},
			{"oid exact", "urn:oid:1.2.3.4.5", "url", "urn:oid:1.2.3.4.5", true},
			{"below base", "http://acme.org/fhir/ValueSet/123", "url:below", "http://acme.org/fhir/", true},
			{"below itself", "http://acme.org/fhir", "url:below", "http://acme.org/fhir", true},
			{"below other host", "http://other.org/fhir/ValueSet/123", "url:below", "http://acme.org/fhir/", false},
			{"above history", "http://acme.org/fhir/ValueSet/123", "url:above", "http://acme.org/fhir/ValueSet/123/_history/5", true},
			{"above host", "http://acme.org/", "url:above", "http://acme.org/fhir/ValueSet/123/_history/5", true},
			{"above itself", "http://acme.org/fhir/ValueSet/123", "url:above", "http://acme.org/fhir/ValueSet/123", true},
			{"above a descendant", "http://acme.org/fhir/ValueSet/123/_history/5", "url:above", "http://acme.org/fhir/ValueSet/123", false},
			// Por segmentos de ruta solo en R5 (§3.2.1.5.5.2.4); en R4 la consulta «left-matches» (§3.1.1.4.9).
			{"below mid segment", "http://acme.org/fhirx", "url:below", "http://acme.org/fhir", !r5},
			// RFC 3986 §3.3: un segmento vacío es parte de la ruta; «a//» no es «a/». Falso en las tres versiones.
			{"below, empty segment in the query", "http://acme.org/a/b", "url:below", "http://acme.org/a//", false},
			{"above, empty segment in the value", "http://acme.org/a//", "url:above", "http://acme.org/a/b", false},
			{"below, a single trailing slash", "http://acme.org/a/b", "url:below", "http://acme.org/a/", true},
			// Ronda 3: el vacío cuenta en los dos lados («a/» y «a//» son rutas distintas, RFC 3986 §3.3), y la
			// consulta (`?`) no es texto de ruta: R5 compara por segmentos de «URL path segments»
			// (§3.2.1.5.5.2.4), así que la consulta se separa y tiene que ser la misma.
			{"below, stored a/ and query a//", "http://acme.org/a/", "url:below", "http://acme.org/a//", false},
			{"above, stored a// and query a/", "http://acme.org/a//", "url:above", "http://acme.org/a/", false},
			{"below, a single trailing slash on the value", "http://acme.org/a/", "url:below", "http://acme.org/a", true},
			{"below with the same query", "http://acme.org/a/b?lang=en", "url:below", "http://acme.org/a?lang=en", r5},
			{"above with the same query", "http://acme.org/a?lang=en", "url:above", "http://acme.org/a/b?lang=en", r5},
			{"below, other query", "http://acme.org/a/b?lang=fr", "url:below", "http://acme.org/a?lang=en", false},
			{"below, the query is not path text", "http://acme.org/a?x=1/b", "url:below", "http://acme.org/a?x=1", !r5},
			{"below with the same fragment", "http://acme.org/a/b#p", "url:below", "http://acme.org/a#p", r5},
			{"below, the fragment is not path text", "http://acme.org/a#x/b", "url:below", "http://acme.org/a#x", !r5},
		} {
			e.want(t, k.name, k.ok, "ValueSet", vs(k.url), k.key, k.value)
		}
		if r5 {
			// §3.2.1.5.5.4 (TU): :contains sobre uri, sin distinguir mayúsculas.
			e.want(t, "contains", true, "ValueSet", vs("http://acme.org/fhir"), "url:contains", "ACME")
			e.want(t, "contains other", false, "ValueSet", vs("http://acme.org/fhir"), "url:contains", "zzz")
		}
	})
}

// R4 §3.1.1.4.17 y R5 §3.2.1.5.16: los componentes de un composite casan en el mismo elemento.
func TestSpecMatchComposite(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		comp := func(code, value string) string {
			return `{"code":{"coding":[{"system":"http://loinc.org","code":"` + code + `"}]},"valueQuantity":{"value":` + value + `,"unit":"mm[Hg]","system":"` + ucumURL + `","code":"mm[Hg]"}}`
		}
		bp := `{"resourceType":"Observation","status":"final","code":{"text":"BP"},"component":[` + comp("8480-6", "150") + `,` + comp("8462-4", "90") + `]}`
		for _, k := range []struct {
			name, value string
			ok          bool
		}{
			{"same component", "http://loinc.org|8480-6$gt100", true},
			{"other component's value", "http://loinc.org|8462-4$gt100", false},
			{"second component", "http://loinc.org|8462-4$lt100", true},
			{"first with its value", "8480-6$150", true},
			{"or of composites", "http://loinc.org|8462-4$gt100,http://loinc.org|8480-6$gt100", true},
			{"unit", "http://loinc.org|8480-6$gt100||mm[Hg]", true},
			{"wrong unit", "http://loinc.org|8480-6$gt100||mg", false},
		} {
			e.want(t, k.name, k.ok, "Observation", bp, "component-code-value-quantity", k.value)
		}
	})
}

// R4 §3.1.1.4.11 y R5 §3.2.1.5.10: el sistema de la consulta restringe la unidad; la forma canónica
// solo existe para el sistema de UCUM (la misma regla con que Extract la guarda), así que un sistema
// ajeno no se convierte. `number||code` no dice el sistema y no se ensancha por la vía canónica.
func TestSpecMatchQuantityCanonicalSystem(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		res := e.extract(t, "Observation", obsQty(`{"value":5.4,"system":"`+ucumURL+`","code":"mg"}`))
		canon := []query.MatchOption{query.WithQuantities(e.ucum)}
		for _, k := range []struct {
			name, value string
			ok          bool
		}{
			{"foreign system, same code", "5.4|http://example.org/custom-units|mg", false},
			{"foreign system, other unit", "0.0054|http://example.org/custom-units|g", false},
			{"foreign system, ap", "ap0.0054|http://example.org/custom-units|g", false},
			// `||g` no es UCUM dicho: solo por el código o la unidad tal cual (stored mg), nunca convertido.
			{"no system, other unit", "0.0054||g", false}, {"no system, same code", "5.4||mg", true},
			{"ucum, other unit", "0.0054|" + ucumURL + "|g", true},
		} {
			got, err := e.matchWith(t, res, "Observation", nil, canon, "value-quantity", k.value)
			if err != nil || got != k.ok {
				t.Errorf("%s: %s = %v, %v; want %v", k.name, k.value, got, err, k.ok)
			}
		}
	})
}

// R4 §3.1.1.4.5 y R5 §3.2.1.5.6: «ap»: «the range of the search value overlaps with the range of the target
// value», el rango de ap es [v − 10 %, v + 10 %] (cerrado). Un valor guardado con comparator tiene un
// extremo abierto: «<9» es (−inf, 9) y no toca [9, 11]; «<=9» sí.
func TestSpecMatchQuantityApproxOpenEndpoints(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		for _, k := range []struct {
			name, stored, value string
			ok                  bool
		}{
			{"< 9 vs ap10", `{"value":9,"comparator":"<","unit":"mg"}`, "ap10||mg", false},
			{"> 11 vs ap10", `{"value":11,"comparator":">","unit":"mg"}`, "ap10||mg", false},
			{"<= 9 vs ap10", `{"value":9,"comparator":"<=","unit":"mg"}`, "ap10||mg", true},
			{">= 11 vs ap10", `{"value":11,"comparator":">=","unit":"mg"}`, "ap10||mg", true},
			{"< 9.1 vs ap10", `{"value":9.1,"comparator":"<","unit":"mg"}`, "ap10||mg", true},
			{"> 10.9 vs ap10", `{"value":10.9,"comparator":">","unit":"mg"}`, "ap10||mg", true},
			{"< 8.9 vs ap10", `{"value":8.9,"comparator":"<","unit":"mg"}`, "ap10||mg", false},
			{"point 9", `{"value":9,"unit":"mg"}`, "ap10||mg", true}, {"point 11", `{"value":11,"unit":"mg"}`, "ap10||mg", true},
		} {
			e.want(t, k.name, k.ok, "Observation", obsQty(k.stored), "value-quantity", k.value)
		}
	})
}

// R4 §3.1.1.4.11 y R5 §3.2.1.5.10: «the search processor may choose to perform a search based on canonical
// units»; 5,4 mg son 0,0054 g (UCUM: 1 mg = 10^-3 g). Los prefijos funcionan igual tras la conversión:
// ap [0.00486, 0.00594] g contiene 0,0054; eq con la precisión de la consulta; gt/lt contra el valor exacto.
func TestSpecMatchQuantityCanonicalPrefixes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		res := e.extract(t, "Observation", obsQty(`{"value":5.4,"system":"`+ucumURL+`","code":"mg"}`))
		canon := []query.MatchOption{query.WithQuantities(e.ucum)}
		g := "|" + ucumURL + "|g"
		for _, k := range []struct {
			value string
			ok    bool
		}{
			{"ap0.0054" + g, true}, {"ap0.005" + g, true}, {"ap0.006" + g, true}, {"ap0.0048" + g, false},
			{"eq0.0054" + g, true}, {"eq0.0055" + g, false}, {"ne0.0054" + g, false}, {"ne0.0055" + g, true},
			{"gt0.005" + g, true}, {"gt0.0054" + g, false}, {"lt0.006" + g, true}, {"lt0.0054" + g, false},
			{"ge0.0054" + g, true}, {"le0.0054" + g, true}, {"sa0.005" + g, true}, {"eb0.006" + g, true},
		} {
			got, err := e.matchWith(t, res, "Observation", nil, canon, "value-quantity", k.value)
			if err != nil || got != k.ok {
				t.Errorf("canonical %s = %v, %v; want %v", k.value, got, err, k.ok)
			}
			if got, err := e.matchWith(t, res, "Observation", nil, nil, "value-quantity", k.value); err != nil || got {
				t.Errorf("without the canonicalizer %s = %v, %v; want false", k.value, got, err)
			}
		}
	})
}

// R4 §3.1.1.4.10 y R5 §3.2.1.5.13 (verbatim): «If the underlying data type is string then the search is not case
// sensitive.» Solo el tipo string: un code (gender) sigue distinguiendo mayúsculas.
func TestSpecMatchTokenOnStringIsCaseInsensitive(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, base searchindex.Definitions) {
		defs := stubDefs{Definitions: base, sp: searchindex.SearchParameter{URL: "http://example.org/family-token", Code: "family-token", Type: "token", Expression: "Patient.name.family", Base: []string{"Patient"}}}
		var model fhirpath.Model
		switch v.name {
		case "R4":
			model = r4.FHIRPathModel()
		case "R4B":
			model = r4b.FHIRPathModel()
		default:
			model = r5.FHIRPathModel()
		}
		x, err := searchindex.New(searchindex.Config{Definitions: defs, Model: model})
		if err != nil {
			t.Fatal(err)
		}
		res, err := x.Extract("Patient", []byte(patient(`"name":[{"family":"Smith"}]`)), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if toks := res.Index.Tokens["family-token"]; len(toks) != 1 || toks[0].Kind != "string" {
			t.Fatalf("tokens %+v: want one of Kind string", toks)
		}
		for _, k := range []struct {
			value string
			ok    bool
		}{{"Smith", true}, {"SMITH", true}, {"smith", true}, {"|SMITH", true}, {"Smyth", false}} {
			q, err := parse(t, defs, "Patient", "family-token", k.value)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := query.Match(res, q); err != nil || got != k.ok {
				t.Errorf("family-token=%s = %v, %v; want %v", k.value, got, err, k.ok)
			}
		}
		// gender es un code: «male» sí, «MALE» no.
		e := envFor(t, v, base)
		e.want(t, "code is case sensitive", true, "Patient", patient(`"gender":"male"`), "gender", "male")
		e.want(t, "code is case sensitive (upper)", false, "Patient", patient(`"gender":"male"`), "gender", "MALE")
	})
}

// datatypes.html (canonical): «Like other URIs, elements of type canonical may also have #fragment references»; el
// ValueSet implícito de SNOMED CT es `http://snomed.info/sct?fhir_vs` (R4 §3.1.1.4.12 y R5 §3.2.1.5.11: un canonical
// se busca por su URL). Se casa por la URL exacta, sin versión.
func TestSpecMatchCanonicalWithQueryOrFragment(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		qr := func(q string) string {
			return `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + q + `"}`
		}
		for _, url := range []string{"http://snomed.info/sct?fhir_vs", "http://example.org/StructureDefinition/x#part"} {
			e.want(t, url, true, "QuestionnaireResponse", qr(url), "questionnaire", url)
			e.want(t, url+" below", true, "QuestionnaireResponse", qr(url+"|2"), "questionnaire:below", url)
			e.want(t, url+" other", false, "QuestionnaireResponse", qr(url+"x"), "questionnaire", url)
			e.want(t, url+" versioned entry", false, "QuestionnaireResponse", qr(url+"|2"), "questionnaire", url)
		}
	})
}

// R4 §3.1.1.4.13 y R5 §3.2.1.6.2: de un canonical solo `|` da la versión. Un `_history/N` al final de su URL es
// parte de la URL (Extract la guarda tal cual), no una versión; una referencia literal (no canonical) sí lo lee.
func TestSpecMatchCanonicalHistorySuffixIsPartOfTheURL(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		const u = "http://acme.org/Questionnaire/form/_history/7"
		qr := func(q string) string {
			return `{"resourceType":"QuestionnaireResponse","status":"completed","questionnaire":"` + q + `"}`
		}
		for _, k := range []struct {
			name, stored, value string
			ok                  bool
		}{
			{"the same URL", u, u, true},
			{"a stored version is not the suffix", u + "|7", u, false},
			{"the query version is not the suffix", u, u + "|7", false},
			{"url|version both sides", u + "|7", u + "|7", true},
			{"a stored version without the suffix", "http://acme.org/Questionnaire/form|7", u, false},
			{"the suffix does not match another version", u, "http://acme.org/Questionnaire/form|7", false},
		} {
			e.want(t, k.name, k.ok, "QuestionnaireResponse", qr(k.stored), "questionnaire", k.value)
		}
	})
}
