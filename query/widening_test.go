package query_test

import (
	"errors"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// TestNoSilentWidening (plan 010, criterio 7, parte de Parse): las formas
// inválidas de 06 §2.2 (los ensanchamientos silenciosos del legacy) dan error
// en las tres versiones, nunca una consulta más ancha.
func TestNoSilentWidening(t *testing.T) {
	eachVersion(t, func(t *testing.T, _ ver, defs searchindex.Definitions) {
		cases := []struct {
			name    string
			rt, key string
			value   string
			want    error
		}{
			{":of-type mal formado", "Patient", "identifier:of-type", "only-a-code", query.ErrInvalidValue},
			{":of-type sin sistema", "Patient", "identifier:of-type", "|MR|12345", query.ErrInvalidValue},
			{":of-type sin código", "Patient", "identifier:of-type", "s||12345", query.ErrInvalidValue},
			{":of-type sin valor", "Patient", "identifier:of-type", "s|c|", query.ErrInvalidValue},
			{":identifier=| sin condición", "Observation", "subject:identifier", "|", query.ErrInvalidValue},
			{":missing=bogus leído como false", "Patient", "birthdate:missing", "bogus", query.ErrInvalidMissing},
			{"composite con un componente de menos", "Observation", "code-value-quantity", "http://loinc.org|1", query.ErrInvalidValue},
			{"composite con un componente de más", "Observation", "code-value-quantity", "a$5$6", query.ErrInvalidValue},
			{"referencia con un tipo que no es del parámetro", "Observation", "subject:Foo", "1", query.ErrInvalidModifier},
			{"subject:Patient con un valor que ya trae otro tipo", "Observation", "subject:Patient", "Group/1", query.ErrInvalidValue},
			{"token vacío", "Patient", "gender", "", query.ErrInvalidValue},
			{"token con | solo", "Patient", "gender", "|", query.ErrInvalidValue},
			{"valor vacío en un OR", "Patient", "gender", "male,,female", query.ErrInvalidValue},
			{"fecha con basura final", "Patient", "birthdate", "2020-01-01x", query.ErrInvalidValue},
			{"número con basura", "RiskAssessment", "probability", "5x", query.ErrInvalidValue},
			{"cantidad con sistema sin código", "Observation", "value-quantity", "5|http://unitsofmeasure.org|", query.ErrInvalidValue},
			{"prefijo en un token", "Patient", "gender:not", "ge", query.ErrInvalidValue},
			{"más de un modificador", "Patient", "family:exact:contains", "x", query.ErrInvalidModifier},
		}
		for _, c := range cases {
			if c.name == "prefijo en un token" {
				continue // «ge» es un código válido: un prefijo solo existe en number, date y quantity
			}
			q, err := parse(t, defs, c.rt, c.key, c.value)
			if !errors.Is(err, c.want) || len(q.Filters) != 0 || len(q.Errors) != 1 {
				t.Errorf("%s: filters %d errors %d err %v, want %v", c.name, len(q.Filters), len(q.Errors), err, c.want)
			}
		}
	})
}
