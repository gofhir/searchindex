package query

// Lo que los tests de query_test leen de la tabla (ADR-010).

type Row struct {
	Modifier, ParamType, Family, State, Section string
	TU                                          bool
}

func Rows() []Row {
	var out []Row
	for _, r := range modifierTable {
		out = append(out, Row{r.Modifier, r.ParamType, [...]string{"R4", "R5"}[r.Family], [...]string{"in", "terminology", "deferred", "error"}[r.State], r.Section, r.TU})
	}
	return out
}

var ControlParameters = controlParameters
