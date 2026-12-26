package searchindex_test

import (
	"errors"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
)

// Los casos del parser de valores de consulta (plan 010, D1). El esperado de
// cada uno sale del texto de la especificación citado, no de correr el código.

// R4 search.html §3.1.1.4.6 y R5 §3.2.1.5.9: el rango implícito de un número.
func TestParseNumberValue(t *testing.T) {
	cases := []struct {
		in        string
		versions  string // vacío: las tres
		low, high string
		note      string
	}{
		// «100 ... [99.5 ... 100.5)» (la cifra escrita da el ancho).
		{"100", "", "99.5", "100.5", "§3.1.1.4.6: 100 has implicit range 99.5 to 100.5"},
		// «2.0 has an implicit range of 1.95 to 2.05».
		{"2.0", "", "1.95", "2.05", "§3.1.1.4.6"},
		{"-2.0", "", "-2.05", "-1.95", "the range of a negative number is symmetric"},
		// «1e2 ... [95 ... 105)» en R4 y R4B.
		{"1e2", "R4,R4B", "95", "105", "R4 §3.1.1.4.6: 1e2 is [95, 105)"},
		// R5: [50, 150).
		{"1e2", "R5", "50", "150", "R5 §3.2.1.5.9: 1e2 is [50, 150)"},
		// «100 and 1.00e2 both have the same number of significant digits - three».
		{"1.00e2", "", "99.5", "100.5", "§3.1.1.4.6"},
		{"0.5", "", "0.45", "0.55", "§3.1.1.4.6"},
	}
	for _, c := range cases {
		for _, v := range versions {
			if c.versions != "" && !inList(c.versions, v.name) {
				continue
			}
			defs, _ := v.defs()
			got, err := searchindex.ParseNumberValue(c.in, defs.FHIRVersion())
			if err != nil {
				t.Errorf("%s %q: %v", v.name, c.in, err)
				continue
			}
			if !got.Low.Equal(dec(c.low)) || !got.High.Equal(dec(c.high)) {
				t.Errorf("%s %q: [%s, %s), want [%s, %s) (%s)", v.name, c.in, got.Low, got.High, c.low, c.high, c.note)
			}
		}
	}
	// Ensancha-nada: lo que no es un decimal es un error (datatypes.html, decimal).
	for _, bad := range []string{"", "abc", "1.", ".5", "+5", "007", "1e", "1e+", "--1", "1,5", "1 2", "NaN", "0x10", "1e99999999999999999999"} {
		if _, err := searchindex.ParseNumberValue(bad, "4.0.1"); !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%q: err %v, want ErrInvalidValue", bad, err)
		}
	}
	if _, err := searchindex.ParseNumberValue("1", "6.0.0"); !errors.Is(err, searchindex.ErrUnknownVersion) {
		t.Errorf("unknown version: %v", err)
	}
}

func inList(list, name string) bool {
	for _, s := range splitComma(list) {
		if s == name {
			return true
		}
	}
	return false
}

func splitComma(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

// ap sobre un número: «the recommended value for the approximation is 10% of
// the stated value» (R4 §3.1.1.4.5).
func TestNumberApprox(t *testing.T) {
	n, _ := searchindex.ParseNumberValue("100", "4.0.1")
	lo, hi := n.Approx()
	if !lo.Equal(dec("90")) || !hi.Equal(dec("110")) {
		t.Errorf("ap 100 = [%s, %s]", lo, hi)
	}
	n, _ = searchindex.ParseNumberValue("-50", "5.0.0")
	lo, hi = n.Approx()
	if !lo.Equal(dec("-55")) || !hi.Equal(dec("-45")) {
		t.Errorf("ap -50 = [%s, %s]", lo, hi)
	}
	// El 10 % es exacto, sin el redondeo de la división: 1e-17 * 10 % = 1e-18.
	for _, c := range []struct{ in, lo, hi string }{
		{"1e-17", "0.000000000000000009", "0.000000000000000011"},
		{"0.000000000000000000123", "0.0000000000000000001107", "0.0000000000000000001353"},
		{"-1e-17", "-0.000000000000000011", "-0.000000000000000009"},
	} {
		for _, v := range versions {
			defs, _ := v.defs()
			n, err := searchindex.ParseNumberValue(c.in, defs.FHIRVersion())
			if err != nil {
				t.Fatal(err)
			}
			lo, hi := n.Approx()
			if !lo.Equal(dec(c.lo)) || !hi.Equal(dec(c.hi)) {
				t.Errorf("%s ap %s = [%s, %s], want [%s, %s]", v.name, c.in, lo, hi, c.lo, c.hi)
			}
		}
	}
}

// R4 search.html §3.1.1.4.7: «yyyy-mm-ddThh:mm:ss[Z|(+|-)hh:mm]», «Any degree of
// precision can be provided, but it SHALL be populated from the left», «the
// minutes SHALL be present if an hour is present» y «Time can consist of hours
// and minutes with no seconds». Las fracciones: R4 no las trata, R5 las admite.
func TestParseDateValue(t *testing.T) {
	type want struct {
		prec                    searchindex.Precision
		y, m, d, hh, mm, ss, ms int
		zone                    bool
		offset                  int
	}
	cases := []struct {
		in   string
		want want
	}{
		{"2015", want{prec: searchindex.PrecisionYear, y: 2015}},
		{"2015-08", want{prec: searchindex.PrecisionMonth, y: 2015, m: 8}},
		{"2015-08-12", want{prec: searchindex.PrecisionDay, y: 2015, m: 8, d: 12}},
		{"2013-01-14T10:00", want{prec: searchindex.PrecisionMinute, y: 2013, m: 1, d: 14, hh: 10}},
		{"2013-01-14T10:00:05", want{prec: searchindex.PrecisionSecond, y: 2013, m: 1, d: 14, hh: 10, ss: 5}},
		{"2013-01-14T10:00:05Z", want{prec: searchindex.PrecisionSecond, y: 2013, m: 1, d: 14, hh: 10, ss: 5, zone: true}},
		{"2013-01-14T10:00:05+05:30", want{prec: searchindex.PrecisionSecond, y: 2013, m: 1, d: 14, hh: 10, ss: 5, zone: true, offset: 330}},
		{"2013-01-14T10:00:05-03:00", want{prec: searchindex.PrecisionSecond, y: 2013, m: 1, d: 14, hh: 10, ss: 5, zone: true, offset: -180}},
		{"2013-01-14T10:00:05+14:00", want{prec: searchindex.PrecisionSecond, y: 2013, m: 1, d: 14, hh: 10, ss: 5, zone: true, offset: 840}},
		{"2013-01-14T10:00:05-13:59", want{prec: searchindex.PrecisionSecond, y: 2013, m: 1, d: 14, hh: 10, ss: 5, zone: true, offset: -839}},
		{"2013-01-14T10:00Z", want{prec: searchindex.PrecisionMinute, y: 2013, m: 1, d: 14, hh: 10, zone: true}},
	}
	for _, c := range cases {
		for _, v := range versions {
			defs, _ := v.defs()
			got, err := searchindex.ParseDateValue(c.in, defs.FHIRVersion())
			if err != nil {
				t.Errorf("%s %q: %v", v.name, c.in, err)
				continue
			}
			w := c.want
			if got.Precision != w.prec || got.Year != w.y || got.Month != w.m || got.Day != w.d || got.Hour != w.hh ||
				got.Minute != w.mm || got.Second != w.ss || got.Millisecond != w.ms || got.HasZone != w.zone || got.OffsetMinutes != w.offset {
				t.Errorf("%s %q: %+v", v.name, c.in, got)
			}
		}
	}
	for _, bad := range []string{"", "201", "2015-8", "2015-08-1", "2015-08-12T10", "2015-08-12T10:", "2015-13", "2015-02-30",
		"2015-08-12 10:00", "2015-08-12T25:00", "2015-08-12T10:00+0530", "2015-08-12T10:00+5:30", "gt2015", "2015-08-12T10:00:05.", "0000", "10000",
		// Zona fuera de la gramática de dateTime: minutos 00-59, horas 00-14, y 14 solo con :00.
		"2015-08-12T10:00:00+00:60", "2015-08-12T10:00:00+00:99", "2015-08-12T10:00:00+15:00", "2015-08-12T10:00:00+14:30", "2015-08-12T10:00:00-14:01", "2015-08-12T10:00+00:60"} {
		for _, v := range versions {
			defs, _ := v.defs()
			if _, err := searchindex.ParseDateValue(bad, defs.FHIRVersion()); !errors.Is(err, searchindex.ErrInvalidValue) {
				t.Errorf("%s %q: err %v, want ErrInvalidValue", v.name, bad, err)
			}
		}
	}
}

// Las fracciones de segundo: R4 §3.1.1.4.7 no las trata (error); R5 las admite
// (TU) y la ADR-008 las trunca al milisegundo.
func TestParseDateFractionsByVersion(t *testing.T) {
	for _, v := range versions {
		defs, _ := v.defs()
		got, err := searchindex.ParseDateValue("2013-01-14T10:00:05.1239Z", defs.FHIRVersion())
		if v.name == "R5" {
			if err != nil || got.Millisecond != 123 || got.Precision != searchindex.PrecisionMillisecond {
				t.Errorf("R5: %+v, %v", got, err)
			}
			continue
		}
		if !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%s: err %v, want ErrInvalidValue", v.name, err)
		}
	}
}

// El intervalo del valor sale de DateValue.Range, igual que Extract (ADR-008).
func TestParsedDateRange(t *testing.T) {
	v, err := searchindex.ParseDateValue("2015-08-12", "4.0.1")
	if err != nil {
		t.Fatal(err)
	}
	r, err := v.Range(time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Start.Equal(time.Date(2015, 8, 12, 0, 0, 0, 0, time.UTC)) || !r.End.Equal(time.Date(2015, 8, 13, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("range %v", r)
	}
}

// R4 search.html §3.1.1.4.10: «[parameter]=[code]», «[system]|[code]»,
// «|[code]» y «[system]|».
func TestParseTokenValue(t *testing.T) {
	cases := []struct {
		in   string
		want searchindex.TokenValue
	}{
		{"M", searchindex.TokenValue{Code: "M", HasCode: true}},
		{"http://x|M", searchindex.TokenValue{System: "http://x", Code: "M", HasSystem: true, HasCode: true}},
		{"|M", searchindex.TokenValue{Code: "M", HasSystem: true, HasCode: true}},
		{"http://x|", searchindex.TokenValue{System: "http://x", HasSystem: true}},
		// R4 §3.1.1.7: los escapes se resuelven en la hoja.
		{`a\,b`, searchindex.TokenValue{Code: "a,b", HasCode: true}},
		{`a\|b`, searchindex.TokenValue{Code: "a|b", HasCode: true}},
		{`http://x\|y|c`, searchindex.TokenValue{System: "http://x|y", Code: "c", HasSystem: true, HasCode: true}},
		{`a\\b`, searchindex.TokenValue{Code: `a\b`, HasCode: true}},
	}
	for _, c := range cases {
		got, err := searchindex.ParseTokenValue(c.in)
		if err != nil || got != c.want {
			t.Errorf("%q: %+v, %v, want %+v", c.in, got, err, c.want)
		}
	}
	// «|» no restringe nada: no se ensancha (plan 010 §1.1, 06 §2.2).
	for _, bad := range []string{"", "|", "a|b|c"} {
		if _, err := searchindex.ParseTokenValue(bad); !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%q: err %v", bad, err)
		}
	}
}

// R4 search.html §3.1.1.4.10, :of-type: system|code|value.
func TestParseOfTypeValue(t *testing.T) {
	got, err := searchindex.ParseOfTypeValue("http://terminology.hl7.org/CodeSystem/v2-0203|MR|12345")
	if err != nil || got != (searchindex.OfTypeValue{System: "http://terminology.hl7.org/CodeSystem/v2-0203", Code: "MR", Value: "12345"}) {
		t.Errorf("%+v, %v", got, err)
	}
	for _, bad := range []string{"", "a", "a|b", "a|b|", "a||c", "a|b|c|d", "|MR|12345", "||", "||c"} {
		if _, err := searchindex.ParseOfTypeValue(bad); !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%q: err %v", bad, err)
		}
	}
}

// R4 search.html §3.1.1.4.11: [number]|[system]|[code] y number||code; «the
// prefix is optional».
func TestParseQuantityValue(t *testing.T) {
	q, err := searchindex.ParseQuantityValue("5.4|http://unitsofmeasure.org|mg", "4.0.1")
	if err != nil || !q.Number.Value.Equal(dec("5.4")) || q.System != "http://unitsofmeasure.org" || q.Code != "mg" || !q.HasSystem || !q.HasCode {
		t.Errorf("%+v, %v", q, err)
	}
	q, err = searchindex.ParseQuantityValue("5.4||mg", "4.0.1")
	if err != nil || q.HasSystem || !q.HasCode || q.Code != "mg" {
		t.Errorf("%+v, %v", q, err)
	}
	q, err = searchindex.ParseQuantityValue("5.4", "5.0.0")
	if err != nil || q.HasSystem || q.HasCode {
		t.Errorf("%+v, %v", q, err)
	}
	for _, bad := range []string{"", "5.4|mg", "5.4|sys|", "5.4|a|b|c", "x||mg", "|sys|mg"} {
		if _, err := searchindex.ParseQuantityValue(bad, "4.0.1"); !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%q: err %v", bad, err)
		}
	}
}

// R4 search.html §3.1.1.4.12 y §3.1.1.4.13: [id], [type]/[id], una URL absoluta
// y url|version. Una URL con `?` o `#` exige el esquema de RFC 3986 §3.1 y una
// autoridad no vacía (§3.2: «http:///path» no la tiene).
func TestParseReferenceValue(t *testing.T) {
	isType := func(s string) bool { return s == "Patient" || s == "Organization" }
	cases := []struct {
		in   string
		want searchindex.Reference
		id   bool
	}{
		{"123", searchindex.Reference{Kind: searchindex.KindRelative, ID: "123", URL: "123"}, true},
		{"Patient/123", searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "123", URL: "Patient/123"}, false},
		{"Patient/123/_history/2", searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "123", Version: "2", URL: "Patient/123/_history/2"}, false},
		{"http://x.org/fhir/Patient/123", searchindex.Reference{Kind: searchindex.KindAbsolute, Type: "Patient", ID: "123", URL: "http://x.org/fhir/Patient/123"}, false},
		{"http://x.org/Q", searchindex.Reference{Kind: searchindex.KindAbsolute, URL: "http://x.org/Q"}, false},
		{"http://x.org/Q|1.2", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org/Q", Version: "1.2"}, false},
		{"urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc", searchindex.Reference{Kind: searchindex.KindURN, URL: "urn:uuid:9d4f3c2a-1b2c-4d5e-8f90-123456789abc"}, false},
		// datatypes.html (canonical): «may also have #fragment references»; R4 §3.1.1.4.12: se busca por su URL.
		{"http://snomed.info/sct?fhir_vs", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://snomed.info/sct?fhir_vs"}, false},
		{"http://x.org/StructureDefinition/x#part", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org/StructureDefinition/x", Fragment: "part"}, false},
		// «url|versión#fragmento» (references.html «Canonical Reference and Fragments»; plan 011b, D6).
		{"http://x.org/Q|1.0#vs1", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org/Q", Version: "1.0", Fragment: "vs1"}, false},
		{"a+b-c.1://x.org/Q?a=b", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "a+b-c.1://x.org/Q?a=b"}, false},
		{"http://x.org/Q?a=b#c|2", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org/Q?a=b", Version: "2", Fragment: "c"}, false},
		// RFC 3986 §3.2: el host es la autoridad sin userinfo@ ni :puerto.
		{"http://user@x.org:80/Q?a=b", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://user@x.org:80/Q?a=b"}, false},
		{"http://[::1]:80/Q?a=b", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://[::1]:80/Q?a=b"}, false},
		{"urn:oid:1.2.3|4", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "urn:oid:1.2.3", Version: "4"}, false},
		{"http://x.org:8080/Q|1", searchindex.Reference{Kind: searchindex.KindCanonical, URL: "http://x.org:8080/Q", Version: "1"}, false},
	}
	for _, c := range cases {
		got, err := searchindex.ParseReferenceValue(c.in, isType)
		if err != nil || got.Reference != c.want || got.IDOnly != c.id {
			t.Errorf("%q: %+v, %v, want %+v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "Foo/1", "Patient/", "a b", "Patient?identifier=x", "Patient/1#x", "http://?x", "://x?y", "|1", "x|", "a|b|c", "http:///path?x", "1://host?x", "http://:80/path?x", "http://user@:80/path?x", "http://[]:80/p?x", "http:///Patient/1", "1://host/Patient/1", "1://host?x|2", "http:///path?x|2", "http://:80/p|2", "Patient/1|2", "x|2", "urn:|2", "-a://h?x", "a_b://h?x", "h t://h?x"} {
		if _, err := searchindex.ParseReferenceValue(bad, isType); !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%q: err %v", bad, err)
		}
	}
}

// R4 search.html §3.1.1.4.9: la coincidencia de uri es exacta.
func TestParseURIValue(t *testing.T) {
	if u, err := searchindex.ParseURIValue(`http://x.org/a\,b`); err != nil || u != "http://x.org/a,b" {
		t.Errorf("%q, %v", u, err)
	}
	if _, err := searchindex.ParseURIValue(""); !errors.Is(err, searchindex.ErrInvalidValue) {
		t.Errorf("empty: %v", err)
	}
}

// Los prefijos (R4 §3.1.1.4.5): dos letras minúsculas al inicio.
func TestSplitPrefix(t *testing.T) {
	cases := []struct{ in, prefix, rest string }{
		{"ge2013", "ge", "2013"}, {"eq5", "eq", "5"}, {"5", "", "5"}, {"-5", "", "-5"}, {"ap100|s|c", "ap", "100|s|c"},
	}
	for _, c := range cases {
		p, r, err := searchindex.SplitPrefix(c.in)
		if err != nil || p != c.prefix || r != c.rest {
			t.Errorf("%q: %q %q %v", c.in, p, r, err)
		}
	}
	for _, bad := range []string{"g5", "GE5", "x", "Ge5"} {
		if _, _, err := searchindex.SplitPrefix(bad); !errors.Is(err, searchindex.ErrInvalidValue) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
