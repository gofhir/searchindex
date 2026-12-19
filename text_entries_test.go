package searchindex_test

import (
	"reflect"
	"testing"

	"github.com/gofhir/searchindex"
)

// Plan 010, D2: lo que :text de R5 necesita. R5 search.html §3.2.1.5.5.13
// (TU): :text sobre un reference busca Reference.display, y sobre un token de
// Identifier, Identifier.type.text o Identifier.assigner.display. El índice es el
// mismo en las tres versiones.

func TestReferenceDisplay(t *testing.T) {
	cases := []struct {
		name, subject string
		want          searchindex.Reference
	}{
		{"literal with display", `{"reference":"Patient/1","display":"Peter James Chalmers"}`,
			searchindex.Reference{Kind: searchindex.KindRelative, Type: "Patient", ID: "1", URL: "Patient/1", Display: "Peter James Chalmers"}},
		{"only display", `{"display":"Peter James Chalmers"}`,
			searchindex.Reference{Kind: searchindex.KindDisplay, Display: "Peter James Chalmers"}},
		// El tipo no completa una entrada solo de texto: no es un id ni una URL.
		{"only display and type", `{"type":"Patient","display":"Peter"}`,
			searchindex.Reference{Kind: searchindex.KindDisplay, Display: "Peter"}},
		{"identifier with display", `{"identifier":{"system":"s","value":"v"},"display":"D"}`,
			searchindex.Reference{Kind: searchindex.KindLogical, IdentifierSystem: "s", IdentifierValue: "v", Display: "D"}},
	}
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		for _, c := range cases {
			r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":`+c.subject+`}`)
			got := r.Index.References["subject"]
			if len(got) != 1 || !reflect.DeepEqual(got[0], c.want) {
				t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
			}
		}
		// Sin display ni nada más: sin entrada y con su advertencia de ausencia.
		r := extract(t, e, `{"resourceType":"Observation","status":"final","code":{"text":"x"},"subject":{"extension":[{"url":"http://x","valueString":"y"}]}}`)
		if len(r.Index.References["subject"]) != 0 {
			t.Errorf("a reference with only an extension has entries: %+v", r.Index.References["subject"])
		}
	})
}

func TestIdentifierAssignerDisplay(t *testing.T) {
	forEachVersion(t, func(t *testing.T, _ version, e *searchindex.Extractor) {
		r := extract(t, e, `{"resourceType":"Patient","identifier":[
			{"system":"urn:oid:1","value":"9","assigner":{"display":"Hospital A"}},
			{"assigner":{"reference":"Organization/o1","display":"Only assigner"}},
			{"assigner":{"reference":"Organization/o2"}}]}`)
		want := []searchindex.Token{
			{System: "urn:oid:1", Code: "9", AssignerDisplay: "Hospital A", Kind: "Identifier"},
			{AssignerDisplay: "Only assigner", Kind: "Identifier"},
		}
		if got := r.Index.Tokens["identifier"]; !reflect.DeepEqual(got, want) {
			t.Errorf("identifier:\n got %+v\nwant %+v", got, want)
		}
		// El tercero no trae system, value, type.text ni assigner.display.
		if !hasWarning(r, "identifier") {
			t.Error("an Identifier without searchable content should warn")
		}
	})
}
