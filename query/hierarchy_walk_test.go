package query_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/query"
)

// Plan 012, fase 1 (D1+D2; ADR-014): `:below` y `:above` se juzgan subiendo
// desde cada entrada con Resources.Get. Cada esperado sale de la especificación
// (R4 §3.1.1.4.14, R5 §3.2.1.6.3: la relación es transitiva; R4 references
// §2.3.0.8 y R5 §2.1.3.0.12: `#id` se resuelve dentro del contenedor; R5
// §3.2.1.7.8.1: «resolving the version named in the reference») y de las
// decisiones del plan 012 §3 y de la ADR-014, nunca de correr el código.

// verdict resume un (match, error) en una palabra: true, false o indeterminate.
func verdict(ok bool, err error) string {
	switch {
	case err == nil && ok:
		return "true"
	case err == nil:
		return "false"
	case errors.Is(err, query.ErrIndeterminate) && !ok:
		return "indeterminate"
	}
	return fmt.Sprintf("unexpected(%v, %v)", ok, err)
}

// verdicts juzga cada ubicación (escrita como está) contra `key=value` y da su
// veredicto, en el mismo orden.
func verdicts(t testing.TB, w *world, key, value string, locations ...string) []string {
	t.Helper()
	out := make([]string, len(locations))
	for i, l := range locations {
		id := fmt.Sprintf("at-%d", i)
		ok, err := w.match(t, "Procedure", id, procedureAt(id, l), nil, nil, key, value)
		out[i] = verdict(ok, err)
	}
	return out
}

// Hallazgo 1 de la ronda 1 del plan 012 (antes pérdida conocida): un contenido
// intermedio en la jerarquía. Un Location `R` con `partOf=#ward`, y `ward`
// contenido en R con `partOf=Location/A101`, es hijo de A101 por el contenido
// (R4 §3.1.1.4.14: «locations that are part of location with id 42»; `#id`
// se resuelve dentro del contenedor, R4 §2.3.0.8). Los dos sentidos lo ven, y el
// contenido no es miembro de `:above`.
func TestSpecHierarchyContainedIntermediate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Location", "R", "", res("Location", "R", `"partOf":{"reference":"#ward"},"contained":[`+
			`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/A101"}}]`))
		eq(t, "below A101", verdicts(t, w, "location:below", "Location/A101", "Location/R"), []string{"true"})
		eq(t, "below A100, through the contained ward and A101", verdicts(t, w, "location:below", "Location/A100", "Location/R"), []string{"true"})
		eq(t, "below the building", verdicts(t, w, "location:below", "Location/BuildingA", "Location/R"), []string{"true"})
		eq(t, "not below another building", verdicts(t, w, "location:below", "Location/BuildingB", "Location/R"), []string{"false"})
		eq(t, "above R", verdicts(t, w, "location:above", "Location/R", "Location/A101", "Location/A100", "Location/BuildingA", "Location/BuildingB", "Location/B1", "Location/R"),
			[]string{"true", "true", "true", "false", "false", "true"})
		// El contenido `ward` no tiene identidad en el servidor: `Location/ward` no es él.
		eq(t, "a contained resource is not a member of :above", verdicts(t, w, "location:above", "Location/R", "Location/ward"), []string{"false"})
		// R no es ancestro de lo que está arriba de él.
		eq(t, "R is not above A101", verdicts(t, w, "location:above", "Location/A101", "Location/R"), []string{"false"})
		// La entrada contenida sí seguía al intermedio contenido (011b).
		proc := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"contained":[`+
			`{"resourceType":"Location","id":"room","partOf":{"reference":"#ward"}},`+
			`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/A101"}}],"location":{"reference":"#room"}`)
		got, err := w.match(t, "Procedure", "p", proc, nil, nil, "location:below", "Location/BuildingA")
		if err != nil || !got {
			t.Errorf("a contained entry through a contained intermediate: %v, %v; want true", got, err)
		}
	})
}

// Los ids de los contenidos se repiten entre contenedores: `#w` de R1 y `#w` de
// R2 son recursos distintos (R4 §2.3.0.8: `#id` se resuelve solo dentro de su
// contenedor), así que cada contenedor sigue al suyo.
func TestSpecHierarchyRepeatedContainedIDsAcrossContainers(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Location", "R1", "", res("Location", "R1", `"partOf":{"reference":"#w"},"contained":[`+
			`{"resourceType":"Location","id":"w","partOf":{"reference":"Location/A101"}}]`))
		w.add(t, "Location", "R2", "", res("Location", "R2", `"partOf":{"reference":"#w"},"contained":[`+
			`{"resourceType":"Location","id":"w","partOf":{"reference":"Location/B1"}}]`))
		eq(t, "below A100", verdicts(t, w, "location:below", "Location/A100", "Location/R1", "Location/R2"), []string{"true", "false"})
		eq(t, "below BuildingB", verdicts(t, w, "location:below", "Location/BuildingB", "Location/R1", "Location/R2"), []string{"false", "true"})
		eq(t, "above R1", verdicts(t, w, "location:above", "Location/R1", "Location/A101", "Location/B1"), []string{"true", "false"})
		eq(t, "above R2", verdicts(t, w, "location:above", "Location/R2", "Location/A101", "Location/B1", "Location/BuildingB"), []string{"false", "true", "true"})
		// El mismo `#w` dos veces en un solo camino: S1 -> #w de S1 -> S2 -> #w de S2 -> A100.
		w.add(t, "Location", "S2", "", res("Location", "S2", `"partOf":{"reference":"#w"},"contained":[`+
			`{"resourceType":"Location","id":"w","partOf":{"reference":"Location/A100"}}]`))
		w.add(t, "Location", "S1", "", res("Location", "S1", `"partOf":{"reference":"#w"},"contained":[`+
			`{"resourceType":"Location","id":"w","partOf":{"reference":"Location/S2"}}]`))
		eq(t, "below BuildingA through two #w", verdicts(t, w, "location:below", "Location/BuildingA", "Location/S1"), []string{"true"})
		eq(t, "above S1 through two #w", verdicts(t, w, "location:above", "Location/S1", "Location/S2", "Location/A100", "Location/B1"), []string{"true", "true", "false"})
	})
}

// Las aristas de los hermanos contenidos no alcanzan: solo cuenta el camino que
// parte de la entrada (R4 §3.1.1.4.14: la relación sigue las referencias del
// recurso y de sus padres).
func TestSpecHierarchySiblingContainedEdgesDoNotReach(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Location", "R", "", res("Location", "R", `"partOf":{"reference":"#a"},"contained":[`+
			`{"resourceType":"Location","id":"a","partOf":{"reference":"Location/A101"}},`+
			`{"resourceType":"Location","id":"b","partOf":{"reference":"Location/BuildingB"}}]`))
		eq(t, "below A101 through #a", verdicts(t, w, "location:below", "Location/A101", "Location/R"), []string{"true"})
		eq(t, "not below BuildingB, which only the sibling #b reaches", verdicts(t, w, "location:below", "Location/BuildingB", "Location/R"), []string{"false"})
		eq(t, "BuildingB is not above R", verdicts(t, w, "location:above", "Location/R", "Location/BuildingB", "Location/A101"), []string{"false", "true"})
	})
}

// Un ciclo entre contenidos termina, también hacia arriba; un contenido cuenta
// como un salto (ADR-014).
func TestSpecHierarchyContainedCyclesTerminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.add(t, "Location", "C", "", res("Location", "C", `"partOf":{"reference":"#a"},"contained":[`+
			`{"resourceType":"Location","id":"a","partOf":{"reference":"#b"}},`+
			`{"resourceType":"Location","id":"b","partOf":{"reference":"#a"}}]`))
		eq(t, "below, the cycle has no exit", verdicts(t, w, "location:below", "Location/BuildingA", "Location/C"), []string{"false"})
		eq(t, "above C, the cycle has no exit", verdicts(t, w, "location:above", "Location/C", "Location/BuildingA", "Location/C"), []string{"false", "true"})
		// Otro ciclo, con un contenido que no está en el camino.
		w.add(t, "Location", "D", "", res("Location", "D", `"partOf":{"reference":"#a"},"contained":[`+
			`{"resourceType":"Location","id":"a","partOf":{"reference":"#b"}},`+
			`{"resourceType":"Location","id":"b","partOf":{"reference":"#a"}},`+
			`{"resourceType":"Location","id":"c","partOf":{"reference":"#a"}}]`))
		eq(t, "a second cycle and a contained resource outside the path", verdicts(t, w, "location:below", "Location/A101", "Location/D"), []string{"false"})
	})
}

// El mismo id en tipos distintos: Location/P y Organization/P son recursos
// distintos, y una arista de la jerarquía a otro tipo no se sigue (R4 §3.1.1.4.14:
// «points to another resource of the same type»).
func TestSpecHierarchySameIDInDifferentTypes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "Z", "", res("Location", "Z", ""))
		w.add(t, "Location", "P", "", res("Location", "P", partOf("Location/Z")))
		w.add(t, "Organization", "P", "", res("Organization", "P", ""))
		w.add(t, "Location", "L1", "", res("Location", "L1", partOf("Location/P")))
		// Una arista a Organization/P desde un Location no es de la jerarquía.
		w.add(t, "Location", "L2", "", res("Location", "L2", partOf("Organization/P")))
		eq(t, "below Z", verdicts(t, w, "location:below", "Location/Z", "Location/P", "Location/L1", "Location/L2"), []string{"true", "true", "false"})
		eq(t, "above L1", verdicts(t, w, "location:above", "Location/L1", "Location/P", "Location/Z"), []string{"true", "true"})
		eq(t, "above L2 stops at the other type", verdicts(t, w, "location:above", "Location/L2", "Location/P", "Location/Z"), []string{"false", "false"})
		// Ni siquiera si el otro tipo, a su vez, apunta de vuelta a un Location de la jerarquía.
		w.add(t, "Organization", "P2", "", res("Organization", "P2", partOf("Location/Z")))
		w.add(t, "Location", "L3", "", res("Location", "L3", partOf("Organization/P2")))
		eq(t, "below Z: an edge through another type does not reach it", verdicts(t, w, "location:below", "Location/Z", "Location/L3"), []string{"false"})
	})
}

// La jerarquía de la entrada se lee en la versión que nombra cada arista (R5
// §3.2.1.7.8.1: «resolving the version named in the reference»). Antes pérdida
// conocida: `room/_history/1` fue hijo de `A/_history/2` y la versión 2 de
// `room` ya no lo es; la entrada que nombra la versión 1 está debajo.
func TestSpecHierarchyBelowVersionedFindsHistoricalDescendants(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "A", "2", res("Location", "A", ""))
		w.add(t, "Location", "B", "1", res("Location", "B", ""))
		w.add(t, "Location", "room", "1", res("Location", "room", partOf("Location/A/_history/2")))
		w.add(t, "Location", "room", "2", res("Location", "room", partOf("Location/B")))
		w.add(t, "Location", "room2", "1", res("Location", "room2", partOf("Location/A/_history/2")))
		eq(t, "below A version 2", verdicts(t, w, "location:below", "Location/A/_history/2",
			"Location/room2/_history/1", "Location/room/_history/1", "Location/room/_history/2", "Location/room"),
			[]string{"true", "true", "false", "false"})
		// La versión actual de room está debajo de B.
		eq(t, "below B", verdicts(t, w, "location:below", "Location/B",
			"Location/room", "Location/room/_history/2", "Location/room/_history/1"), []string{"true", "true", "false"})
		// Hacia arriba: la versión 1 de room tiene a A/2 como padre.
		eq(t, "above room version 1", verdicts(t, w, "location:above", "Location/room/_history/1",
			"Location/A/_history/2", "Location/A", "Location/B"), []string{"true", "true", "false"})
	})
}

// Una sala actual cuyo padre es una versión histórica de un piso, y ese piso
// histórico estaba en un sitio que el piso actual ya no tiene: cada arista se
// sigue en la versión que nombra (R5 §3.2.1.7.8.1).
func TestSpecHierarchyCurrentRoomHistoricalWardSite(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "site", "1", res("Location", "site", ""))
		w.add(t, "Location", "other", "1", res("Location", "other", ""))
		w.add(t, "Location", "ward", "1", res("Location", "ward", partOf("Location/site")))
		w.add(t, "Location", "ward", "2", res("Location", "ward", partOf("Location/other")))
		w.add(t, "Location", "room", "3", res("Location", "room", partOf("Location/ward/_history/1")))
		eq(t, "below site", verdicts(t, w, "location:below", "Location/site",
			"Location/room", "Location/ward", "Location/ward/_history/1", "Location/ward/_history/2"), []string{"true", "false", "true", "false"})
		eq(t, "below other", verdicts(t, w, "location:below", "Location/other",
			"Location/room", "Location/ward", "Location/ward/_history/1", "Location/ward/_history/2"), []string{"false", "true", "false", "true"})
		eq(t, "above room", verdicts(t, w, "location:above", "Location/room", "Location/ward/_history/1", "Location/site", "Location/other"),
			[]string{"true", "true", "false"})
		// Un padre que nombra la versión actual del piso (2) llega a other.
		w.add(t, "Location", "room2", "1", res("Location", "room2", partOf("Location/ward/_history/2")))
		eq(t, "below other from room2", verdicts(t, w, "location:below", "Location/other", "Location/room2"), []string{"true"})
		eq(t, "not below site from room2", verdicts(t, w, "location:below", "Location/site", "Location/room2"), []string{"false"})
	})
}

// CarePlan tiene tres jerarquías (basedOn, partOf, replaces): un camino sigue un
// solo parámetro, sin mezclar aristas de otro (ADR-014). c1 -basedOn-> c2
// -partOf-> c3 no es un camino de ninguna jerarquía.
func TestSpecHierarchyDoesNotMixHierarchyParameters(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		prov := defs.(searchindex.HierarchyProvider)
		if len(prov.Hierarchies("CarePlan")) < 2 {
			t.Fatalf("CarePlan should have several hierarchies: %+v", prov.Hierarchies("CarePlan"))
		}
		w := newWorld(t, envFor(t, v, defs))
		plan := func(id, body string) {
			w.add(t, "CarePlan", id, "", res("CarePlan", id, `"status":"active","intent":"plan","subject":{"reference":"Patient/p"}`+body))
		}
		plan("c3", "")
		plan("c2", `,"partOf":[{"reference":"CarePlan/c3"}]`)
		plan("c1", `,"basedOn":[{"reference":"CarePlan/c2"}]`)
		plan("c6", "")
		plan("c5", `,"basedOn":[{"reference":"CarePlan/c6"}]`)
		plan("c4", `,"basedOn":[{"reference":"CarePlan/c5"}]`)
		judge := func(key, value string, ids ...string) []string {
			out := make([]string, len(ids))
			for i, id := range ids {
				js := res("Procedure", "p"+id, `"status":"completed","subject":{"reference":"Patient/p"},"basedOn":[{"reference":"CarePlan/`+id+`"}]`)
				ok, err := w.match(t, "Procedure", "p"+id, js, nil, nil, key, value)
				out[i] = verdict(ok, err)
			}
			return out
		}
		eq(t, "below c3: c2 by partOf, c1 mixes two parameters", judge("based-on:below", "CarePlan/c3", "c2", "c1"), []string{"true", "false"})
		eq(t, "below c2: c1 by basedOn", judge("based-on:below", "CarePlan/c2", "c1"), []string{"true"})
		eq(t, "below c6: two levels of basedOn", judge("based-on:below", "CarePlan/c6", "c5", "c4"), []string{"true", "true"})
		eq(t, "above c1: c2 by basedOn, c3 would need partOf after basedOn", judge("based-on:above", "CarePlan/c1", "c2", "c3"), []string{"true", "false"})
		eq(t, "above c4", judge("based-on:above", "CarePlan/c4", "c5", "c6", "c3"), []string{"true", "true", "false"})
	})
}

// Los topes se cuentan exactos (plan 012, ADR-014): con k niveles se prueban
// los ancestros a k saltos; a k+1 saltos, ErrIndeterminate. Con n nodos
// visitados, igual. Lo que ya se alcanzó sigue valiendo.
func TestSpecHierarchyExactDepthAndNodeLimits(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		// L0 > L1 > … > L20.
		for i := 0; i <= 20; i++ {
			p := ""
			if i > 0 {
				p = partOf(fmt.Sprintf("Location/L%d", i-1))
			}
			w.add(t, "Location", fmt.Sprintf("L%d", i), "", res("Location", fmt.Sprintf("L%d", i), p))
		}
		run := func(key, value, entry string, opts ...query.MatchOption) string {
			ok, err := w.match(t, "Procedure", "x", procedureAt("x", "Location/"+entry), nil, opts, key, value)
			return verdict(ok, err)
		}
		// Por defecto: 16 niveles y 1000 nodos.
		eq(t, "default depth", []string{
			run("location:below", "Location/L0", "L16"), run("location:below", "Location/L0", "L17"),
			run("location:above", "Location/L20", "L4"), run("location:above", "Location/L20", "L3"),
		}, []string{"true", "indeterminate", "true", "indeterminate"})
		// Niveles: 3 saltos sí, 4 no, hacia los dos lados.
		lv := query.WithIncludeLimit(3, 1000)
		eq(t, "levels", []string{
			run("location:below", "Location/L0", "L3", lv), run("location:below", "Location/L0", "L4", lv),
			run("location:above", "Location/L10", "L7", lv), run("location:above", "Location/L10", "L6", lv),
			run("location:below", "Location/L0", "L0", lv), // la igualdad no cuesta niveles
		}, []string{"true", "indeterminate", "true", "indeterminate", "true"})
		// Nodos: 3 nodos leídos sí (la entrada y dos padres), 4 no.
		nd := query.WithIncludeLimit(50, 3)
		eq(t, "nodes", []string{
			run("location:below", "Location/L0", "L3", nd), run("location:below", "Location/L0", "L4", nd),
			run("location:above", "Location/L10", "L7", nd), run("location:above", "Location/L10", "L6", nd),
		}, []string{"true", "indeterminate", "true", "indeterminate"})
		// Un tope en cero: solo la igualdad.
		zero := query.WithIncludeLimit(0, 0)
		eq(t, "zero", []string{run("location:below", "Location/L0", "L1", zero), run("location:below", "Location/L0", "L0", zero)},
			[]string{"indeterminate", "true"})
	})
}

// El recorrido hacia arriba usa solo Get (nada de la consulta inversa) y
// memoriza por (tipo, id, versión): dos entradas con ancestros comunes leen cada
// ancestro una sola vez dentro de un Match (plan 012 D1+D2, «Costo»).
func TestSpecHierarchyUpwardWalkUsesOnlyGetAndMemoizes(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		enc := res("Encounter", "e", `"status":"finished","class":{"code":"AMB"},"location":[`+
			`{"location":{"reference":"Location/A101"}},{"location":{"reference":"Location/A102"}}]`)
		// BuildingB no está arriba de ninguna de las dos: se leen A101, A102, A100 y BuildingA.
		ok, err := w.match(t, "Encounter", "e", enc, nil, nil, "location:below", "Location/BuildingB")
		if err != nil || ok {
			t.Fatalf("%v, %v", ok, err)
		}
		gets, refs := w.spy.calls()
		if gets != 4 || refs != 0 {
			t.Errorf("Get %d and Referencing %d; want 4 and 0 (A101, A102, A100 and BuildingA once each)", gets, refs)
		}
		// Con un acierto, no se sigue de más: A101 sube a A100 (1 + 1 Get) y casa.
		w2 := newWorld(t, envFor(t, v, defs))
		campus(t, w2)
		ok, err = w2.match(t, "Encounter", "e", enc, nil, nil, "location:below", "Location/A100")
		if err != nil || !ok {
			t.Fatalf("%v, %v", ok, err)
		}
		if gets, refs = w2.spy.calls(); refs != 0 || gets > 3 {
			t.Errorf("Get %d and Referencing %d; want at most 3 and 0", gets, refs)
		}
	})
}

// markIncomplete agrega a un recurso extraído una advertencia incomplete sobre
// un parámetro (un índice al que le puede faltar algo).
func markIncomplete(r searchindex.Result, param string) searchindex.Result {
	r.Warnings = append(slices.Clone(r.Warnings), searchindex.Warning{Param: param, Kind: searchindex.WarningIncomplete, Reason: "test"})
	return r
}

// Completitud (plan 012 §3, D1+D2): si el índice de un nodo del camino tiene una
// advertencia incomplete en el parámetro de la jerarquía, un camino probado gana
// y, sin camino probado, el resultado es ErrIndeterminate, nunca un false.
func TestSpecHierarchyIncompleteIndexIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		// B1 pierde el índice de su partOf.
		w.mem.Add(query.Identified{Type: "Location", ID: "B1", Result: markIncomplete(w.e.extract(t, "Location", res("Location", "B1", partOf("Location/BuildingB"))), "partof")})
		eq(t, "below A: B1 cannot be ruled out", verdicts(t, w, "location:below", "Location/BuildingA", "Location/B1", "Location/A101"), []string{"indeterminate", "true"})
		eq(t, "below B: the path is proven", verdicts(t, w, "location:below", "Location/BuildingB", "Location/B1"), []string{"true"})
		// Hacia arriba: la raíz incompleta no refuta a sus ancestros.
		eq(t, "above B1: BuildingB is proven by the edge, another building is unknown", verdicts(t, w, "location:above", "Location/B1", "Location/BuildingB", "Location/BuildingA"),
			[]string{"true", "indeterminate"})
		// Un nodo intermedio incompleto.
		w.mem.Add(query.Identified{Type: "Location", ID: "A100", Result: markIncomplete(w.e.extract(t, "Location", res("Location", "A100", partOf("Location/BuildingA"))), "partof")})
		eq(t, "below A: through the incomplete floor the path is still proven", verdicts(t, w, "location:below", "Location/BuildingA", "Location/A101"), []string{"true"})
		eq(t, "below B: the incomplete floor cannot be ruled out", verdicts(t, w, "location:below", "Location/BuildingB", "Location/A101"), []string{"indeterminate"})
	})
}

// Un índice inverso que dice Incomplete ya no importa: el recorrido sube con Get
// y las lecturas completas refutan la pertenencia (plan 012 ajustes v4,
// hallazgo 4; reemplaza la decisión de la 011b).
func TestSpecHierarchyIncompleteReferrers(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		w.spy.inner = incompleteReferrers{w.mem}
		// 011b: (false, ErrIndeterminate). Ahora: las lecturas hacia arriba son
		// completas, así que B1 no está debajo de BuildingA: (false, nil).
		if ok, err := w.match(t, "Procedure", "x", procedureAt("x", "Location/B1"), nil, nil, "location:below", "Location/BuildingA"); err != nil || ok {
			t.Errorf("incomplete referrers, complete upward reads: %v, %v; want false, nil", ok, err)
		}
		if ok, err := w.match(t, "Procedure", "x", procedureAt("x", "Location/A101"), nil, nil, "location:below", "Location/BuildingA"); err != nil || !ok {
			t.Errorf("incomplete referrers but reached: %v %v", ok, err)
		}
		if _, refs := w.spy.calls(); refs != 0 {
			t.Errorf("the upward walk asked Referencing %d times", refs)
		}
	})
}

// Evidencia faltante (ADR-014): qué responde el recorrido cuando un nodo no se
// puede leer. Cada fila es (match, error) por entrada.
func TestSpecHierarchyMissingEvidence(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "top", "1", res("Location", "top", ""))
		w.add(t, "Location", "mid", "1", res("Location", "mid", partOf("Location/top")))
		w.add(t, "Location", "dangling", "1", res("Location", "dangling", partOf("Location/gone")))
		w.add(t, "Location", "histdangling", "1", res("Location", "histdangling", partOf("Location/gone/_history/4")))
		// La entrada no existe: no se puede leer su padre.
		eq(t, "an entry that does not exist", verdicts(t, w, "location:below", "Location/top", "Location/ghost", "Location/mid"), []string{"indeterminate", "true"})
		// La igualdad no necesita leer: la entrada inexistente es la raíz.
		eq(t, "an entry that is the root needs no read", verdicts(t, w, "location:below", "Location/ghost", "Location/ghost"), []string{"true"})
		// Un padre colgante: se nombra, pero no se pueden leer sus padres.
		eq(t, "a dangling parent is reached by name", verdicts(t, w, "location:below", "Location/gone", "Location/dangling", "Location/histdangling"), []string{"true", "true"})
		eq(t, "a dangling parent hides what is above it", verdicts(t, w, "location:below", "Location/top", "Location/dangling", "Location/mid"), []string{"indeterminate", "true"})
		// La raíz de `:above` que no existe no tiene ancestros que perder: solo ella.
		eq(t, "an absent root of :above", verdicts(t, w, "location:above", "Location/ghost", "Location/ghost", "Location/top"), []string{"true", "false"})
		// Sin versión en la consulta, una arista que nombra una versión que no existe
		// sigue a la actual con un aviso (R4 §3.1.1.4.13); con versión, no se sigue.
		w.add(t, "Location", "kid", "1", res("Location", "kid", partOf("Location/mid/_history/9")))
		eq(t, "an unversioned query follows the current version of a missing one", verdicts(t, w, "location:below", "Location/top", "Location/kid"), []string{"true"})
		found := false
		for _, n := range w.notes {
			found = found || n.Kind == query.NoteVersionFallback && n.ID == "mid" && n.Version == "9"
		}
		if !found {
			t.Errorf("no NoteVersionFallback for mid/_history/9: %+v", w.notes)
		}
		eq(t, "a versioned query does not follow a missing version", verdicts(t, w, "location:below", "Location/top/_history/1", "Location/kid"), []string{"false"})
		// Los valores de un filtro se juzgan cada uno con su regla: el versionado no
		// sigue la versión que falta, el que no tiene versión sí (no comparten recorrido).
		eq(t, "an OR of a versioned and an unversioned value", verdicts(t, w, "location:below", "Location/top/_history/1,Location/mid", "Location/kid"), []string{"true"})
	})
}

// Sin Resources, un recorrido que solo pasa por contenidos termina (un ciclo de
// contenidos no sale del recurso); uno que sale a otro recurso da ErrNoResources
// (la igualdad exacta nunca lo necesita).
func TestSpecHierarchyContainedOnlyPathsNeedNoResources(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		cycle := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"contained":[`+
			`{"resourceType":"Location","id":"room","partOf":{"reference":"#floor"}},`+
			`{"resourceType":"Location","id":"floor","partOf":{"reference":"#room"}}],"location":{"reference":"#room"}`)
		q := e.parseQ(t, "Procedure", nil, "location:below", "Location/A100")
		if ok, err := query.Match(e.extract(t, "Procedure", cycle), q); err != nil || ok {
			t.Errorf("a cycle of contents leaves nowhere: %v, %v; want false, nil", ok, err)
		}
		leaves := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"contained":[`+
			`{"resourceType":"Location","id":"room","partOf":{"reference":"Location/A101"}}],"location":{"reference":"#room"}`)
		if _, err := query.Match(e.extract(t, "Procedure", leaves), q); !errors.Is(err, query.ErrNoResources) {
			t.Errorf("leaving the resource needs Resources: %v", err)
		}
		exact := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"location":{"reference":"Location/A100"}`)
		if ok, err := query.Match(e.extract(t, "Procedure", exact), q); err != nil || !ok {
			t.Errorf("the exact match needs no Resources: %v, %v", ok, err)
		}
	})
}

// Un Result de la 011a no trae los contenidos indexados (ContainedIndexed
// falso): una arista `#id` de un recurso así no prueba que no haya camino. Sin
// un camino probado, ErrIndeterminate, nunca un false (ADR-012, D5b).
func TestSpecHierarchyOldResultWithContainedIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		campus(t, w)
		old := w.e.extract(t, "Location", res("Location", "R", `"partOf":{"reference":"#ward"},"contained":[`+
			`{"resourceType":"Location","id":"ward","partOf":{"reference":"Location/A101"}}]`))
		old.ContainedIndexed, old.Contained = false, nil
		w.mem.Add(query.Identified{Type: "Location", ID: "R", Result: old})
		eq(t, "below A101 through an unindexed #ward", verdicts(t, w, "location:below", "Location/A101", "Location/R"), []string{"indeterminate"})
		eq(t, "above R", verdicts(t, w, "location:above", "Location/R", "Location/A101"), []string{"indeterminate"})
		// Un camino probado por otro lado gana.
		eq(t, "the root itself", verdicts(t, w, "location:below", "Location/R", "Location/R"), []string{"true"})
	})
}

// Un contenido cuya arista es `#`: el contenedor mismo (R4 references
// §2.3.0.8: «a reference to the container is "#"»), en la versión que se juzga
// (R5 §2.1.3.0.12, search §3.2.1.7.8.1; plan 012 §8.7). La entrada `#c` sube al
// contenedor J que se juzga, no a la versión que el servidor tiene como actual.
func TestSpecHierarchyContainedEdgeToItsContainer(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		plan := func(id, body string) string {
			return res("CarePlan", id, `"status":"active","intent":"plan","subject":{"reference":"Patient/p"}`+body)
		}
		w.add(t, "CarePlan", "root", "", plan("root", ""))
		w.add(t, "CarePlan", "p", "", plan("p", `,"partOf":[{"reference":"CarePlan/root"}]`))
		// El J guardado en el servidor está debajo de p; el que se juzga, no: su
		// único padre es `#c`, cuyo padre es `#`.
		w.add(t, "CarePlan", "J", "", plan("J", `,"partOf":[{"reference":"CarePlan/p"}]`))
		j := plan("J", `,"contained":[{"resourceType":"CarePlan","id":"c","status":"active","intent":"plan","subject":{"reference":"Patient/p"},"partOf":[{"reference":"#"}]}],`+
			`"partOf":[{"reference":"#c"}]`)
		ok, err := w.match(t, "CarePlan", "J", j, nil, nil, "part-of:below", "CarePlan/J")
		if err != nil || !ok {
			t.Errorf("J is below itself through #c and #: %v, %v", ok, err)
		}
		ok, err = w.match(t, "CarePlan", "J", j, nil, nil, "part-of:below", "CarePlan/root")
		if err != nil || ok {
			t.Errorf("the judged J has no parent besides itself: %v, %v; want false", ok, err)
		}
		// Desde el contenido (MatchContained), `#` sube a los padres del contenedor
		// juzgado, sin leerlo del servidor.
		c := plan("K", `,"partOf":[{"reference":"CarePlan/p"}],"contained":[{"resourceType":"CarePlan","id":"c","status":"active","intent":"plan","subject":{"reference":"Patient/p"},"partOf":[{"reference":"#"}]}]`)
		q := mcQuery(t, w.e, "CarePlan", nil, "_contained", "true", "part-of:below", "CarePlan/root")
		got, err := matchContained(t, w.e, c, "CarePlan", "K", q, query.WithResources(w.spy))
		if err != nil || len(got) != 1 {
			t.Errorf("#c is below root through # and the container: %d matches, %v", len(got), err)
		}
		// Sin una identidad para el contenedor, `#` no se puede seguir: indeterminado, no false.
		q = w.e.parseQ(t, "CarePlan", nil, "part-of:below", "CarePlan/nowhere-near")
		ok, err = query.Match(w.e.extract(t, "CarePlan", j), q, query.WithResources(w.spy))
		if ok || !errors.Is(err, query.ErrIndeterminate) {
			t.Errorf("a contained edge to a container without identity: %v, %v; want false, ErrIndeterminate", ok, err)
		}
	})
}

// Dos contenidos con el mismo id en el mismo nivel del recorrido, de dos
// contenedores distintos, no son el mismo paso: E tiene dos padres, X1 y X2, y
// cada uno un `#w` propio; solo el `#w` de X2 llega a la raíz (R4 §2.3.0.8).
func TestSpecHierarchySameContainedIDInTheSameLevel(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		plan := func(id, body string) string {
			return res("CarePlan", id, `"status":"active","intent":"plan","subject":{"reference":"Patient/p"}`+body)
		}
		child := func(parent string) string {
			return `{"resourceType":"CarePlan","id":"w","status":"active","intent":"plan","subject":{"reference":"Patient/p"},"basedOn":[{"reference":"` + parent + `"}]}`
		}
		w.add(t, "CarePlan", "root", "", plan("root", ""))
		w.add(t, "CarePlan", "other", "", plan("other", ""))
		w.add(t, "CarePlan", "X1", "", plan("X1", `,"basedOn":[{"reference":"#w"}],"contained":[`+child("CarePlan/other")+`]`))
		w.add(t, "CarePlan", "X2", "", plan("X2", `,"basedOn":[{"reference":"#w"}],"contained":[`+child("CarePlan/root")+`]`))
		w.add(t, "CarePlan", "E", "", plan("E", `,"basedOn":[{"reference":"CarePlan/X1"},{"reference":"CarePlan/X2"}]`))
		js := res("Procedure", "p", `"status":"completed","subject":{"reference":"Patient/p"},"basedOn":[{"reference":"CarePlan/E"}]`)
		ok, err := w.match(t, "Procedure", "p", js, nil, nil, "based-on:below", "CarePlan/root")
		if err != nil || !ok {
			t.Errorf("E is below root through X2's #w: %v, %v", ok, err)
		}
	})
}

// El contenedor de una arista `#` es la versión juzgada, no la actual (R5
// references §2.1.3.0.12 y search §3.2.1.7.8.1; R4 references §2.3.0.6): la
// versión 1 solo llega a sí misma por `#w` y `#`; la 2 apunta a `CarePlan/new`.
func TestSpecHierarchyContainerIsTheJudgedVersion(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		v1 := res("CarePlan", "box", `"status":"active","intent":"plan","basedOn":[{"reference":"#w"}],"contained":[`+
			`{"resourceType":"CarePlan","id":"w","status":"active","intent":"plan","basedOn":[{"reference":"#"}]}]`)
		v2 := res("CarePlan", "box", `"status":"active","intent":"plan","basedOn":[{"reference":"CarePlan/new"}]`)
		w.add(t, "CarePlan", "new", "", res("CarePlan", "new", `"status":"active","intent":"plan"`))
		w.add(t, "CarePlan", "box", "1", v1)
		w.add(t, "CarePlan", "box", "2", v2)
		ok, err := w.match(t, "CarePlan", "box", v2, nil, nil, "based-on:below", "CarePlan/new")
		expectVerdict(t, "control: version 2 itself", ok, err, "true")
		ok, err = w.match(t, "CarePlan", "box", v1, nil, []query.MatchOption{query.IdentityVersion("1")}, "based-on:below", "CarePlan/new")
		expectVerdict(t, "version 1", ok, err, "false")
		// La entrada `#` del contenido juzgado sube desde el mismo contenedor.
		q := mcQuery(t, w.e, "CarePlan", nil, "_contained", "true", "based-on:below", "CarePlan/new")
		got, err := matchContained(t, w.e, v1, "CarePlan", "box", q, query.WithResources(w.spy), query.IdentityVersion("1"))
		expectVerdict(t, "version 1, from the contained resource", len(got) > 0, err, "false")
		// Positivo fijado: `#` es el contenedor en la versión 1, desde el recurso y
		// desde su contenido.
		ok, err = w.match(t, "CarePlan", "box", v1, nil, []query.MatchOption{query.IdentityVersion("1")}, "based-on:below", "CarePlan/box/_history/1")
		expectVerdict(t, "the judged version itself", ok, err, "true")
		q = mcQuery(t, w.e, "CarePlan", nil, "_contained", "true", "based-on:below", "CarePlan/box/_history/1")
		got, err = matchContained(t, w.e, v1, "CarePlan", "box", q, query.WithResources(w.spy), query.IdentityVersion("1"))
		expectVerdict(t, "the judged version itself, from the contained resource", len(got) > 0, err, "true")
	})
}

// Una versión que el servidor no tiene no la satisface un padre colgante: sin
// evidencia es indeterminado (R5 search §3.2.1.7.8.1; R4 §2.3.0.6; ADR-014).
func TestSpecHierarchyDanglingParentIsNotThePinnedVersion(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		w.add(t, "Location", "room", "", res("Location", "room", partOf("Location/nowhere")))
		ok, err := w.match(t, "Procedure", "p", procedureAt("p", "Location/room"), nil, nil, "location:below", "Location/nowhere/_history/9")
		expectVerdict(t, "pinned version of a missing parent", ok, err, "indeterminate")
		ok, err = w.match(t, "Procedure", "p", procedureAt("p", "Location/room"), nil, nil, "location:below", "Location/nowhere")
		expectVerdict(t, "the parent that is named, without a version", ok, err, "true")
	})
}

// El tope de nodos se juzga antes de pedir cada lote: pasado, es indeterminado
// (ADR-014, «Costo»).
func TestSpecHierarchyNodeBudgetBeforeBatch(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		w := newWorld(t, envFor(t, v, defs))
		plan := func(id, body string) string {
			return res("CarePlan", id, `"status":"active","intent":"plan"`+body)
		}
		based := ""
		for i, id := range []string{"l1", "l2", "l3", "l4"} {
			w.add(t, "CarePlan", id, "", plan(id, ""))
			if i > 0 {
				based += ","
			}
			based += `{"reference":"CarePlan/` + id + `"}`
		}
		w.add(t, "CarePlan", "mid", "", plan("mid", `,"basedOn":[`+based+`]`))
		w.add(t, "CarePlan", "unrelated", "", plan("unrelated", ""))
		js := plan("c", `,"basedOn":[{"reference":"CarePlan/mid"}]`)
		ok, err := w.match(t, "CarePlan", "c", js, nil, nil, "based-on:below", "CarePlan/unrelated")
		expectVerdict(t, "control: default limits", ok, err, "false")
		ok, err = w.match(t, "CarePlan", "c", js, nil, []query.MatchOption{query.WithIncludeLimit(16, 1)}, "based-on:below", "CarePlan/unrelated")
		expectVerdict(t, "limit of one resource, five needed", ok, err, "indeterminate")
		gets, _ := w.spy.calls()
		if gets != 6 {
			t.Errorf("%d gets, want 6: five of the first query and only the entry of the second", gets)
		}
	})
}

// Con `:above`, una entrada `#` es el contenedor en la versión que se juzga (R5
// references §2.1.3.0.12, search §3.2.1.7.8.1; ADR-014): pedir los ancestros de
// otra versión no casa con ella, y sin una versión conocida no satisface a una
// consulta que pide una.
func TestSpecHierarchyAboveHashIsTheJudgedVersion(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		box := res("Location", "box", `"contained":[{"resourceType":"Location","id":"c","partOf":{"reference":"#"}}]`)
		w.add(t, "Location", "box", "1", box)
		w.add(t, "Location", "box", "2", res("Location", "box", ""))
		judged := []query.MatchOption{query.IdentityVersion("1")}
		for _, c := range []struct {
			name, key, value, want string
			opts                   []query.MatchOption
		}{
			{"above another version", "partof:above", "Location/box/_history/2", "false", judged},
			{"above the judged version", "partof:above", "Location/box/_history/1", "true", judged},
			{"above a version, judged version unknown", "partof:above", "Location/box/_history/1", "false", nil},
			{"below the judged version", "partof:below", "Location/box/_history/1", "true", judged},
		} {
			q := mcQuery(t, e, "Location", nil, "_contained", "true", c.key, c.value)
			got, err := matchContained(t, e, box, "Location", "box", q, append(c.opts, query.WithResources(w.spy))...)
			expectVerdict(t, c.name, len(got) > 0, err, c.want)
		}
	})
}

// Sin Identity no se sabe qué recurso nombra `#` (R5 references §2.1.3.0.12): un
// camino probado desde el contenedor gana; lo que no se prueba no se niega, porque
// el contenedor puede ser el que la consulta nombra (ADR-014).
func TestSpecHierarchyHashWithoutIdentityIsIndeterminate(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		w := newWorld(t, e)
		w.add(t, "CarePlan", "root", "", res("CarePlan", "root", `"status":"active","intent":"plan"`))
		plan := func(parent string) string {
			return res("CarePlan", "c", `"status":"active","intent":"plan","basedOn":[{"reference":"#child"}],`+parent+`"contained":[`+
				`{"resourceType":"CarePlan","id":"child","status":"active","intent":"plan","partOf":[{"reference":"#"}]}]`)
		}
		for _, c := range []struct{ name, key, parent, want string }{
			{"below, nothing proven", "based-on:CarePlan.part-of:below", "", "indeterminate"},
			{"below, the container is below the root", "based-on:CarePlan.part-of:below", `"partOf":[{"reference":"CarePlan/root"}],`, "true"},
			{"above", "based-on:CarePlan.part-of:above", "", "indeterminate"},
		} {
			q := e.parseQ(t, "CarePlan", nil, c.key, "CarePlan/root")
			ok, err := query.Match(e.extract(t, "CarePlan", plan(c.parent)), q, query.WithResources(w.spy))
			expectVerdict(t, c.name, ok, err, c.want)
		}
	})
}

// Sin Resources, `#` en la versión juzgada es ella misma: la igualdad exacta basta
// (R5 references §2.1.3.0.12, search §3.2.1.6.3; ADR-014, «Igualdad primero»).
func TestSpecHierarchyAboveHashEqualityNeedsNoResources(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		e := envFor(t, v, defs)
		box := res("Location", "box", `"contained":[{"resourceType":"Location","id":"c","partOf":{"reference":"#"}}]`)
		q := mcQuery(t, e, "Location", nil, "_contained", "true", "partof:above", "Location/box/_history/1")
		got, err := matchContained(t, e, box, "Location", "box", q, query.IdentityVersion("1"))
		expectVerdict(t, "the judged version", len(got) == 1, err, "true")
	})
}

// Sin Identity, lo que el contenedor no puede ser se niega: un contenido de una
// Observation no es el CarePlan que contiene ni su hijo, y el recorrido del
// contenedor está completo, también si vuelve a él (R5 references §2.1.3.0.12,
// search §3.2.1.6.3; ADR-014).
func TestSpecHierarchyHashWithoutIdentityProvesAnotherType(t *testing.T) {
	eachVersion(t, func(t *testing.T, v ver, defs searchindex.Definitions) {
		if !isR5(v) {
			return
		}
		e := envFor(t, v, defs)
		for _, c := range []struct{ name, parent, value, want string }{
			{"a child of an Observation", "", "Observation/other#target", "false"},
			{"the edge back to the container is a cycle", `"partOf":[{"reference":"#child"}],`, "Observation/other#target", "false"},
			{"a child of a CarePlan may be the container's", "", "CarePlan/other#target", "indeterminate"},
		} {
			w := newWorld(t, e)
			plan := res("CarePlan", "c", `"status":"active","intent":"plan","basedOn":[{"reference":"#child"}],`+c.parent+`"contained":[`+
				`{"resourceType":"CarePlan","id":"child","status":"active","intent":"plan","partOf":[{"reference":"#"}]}]`)
			q := e.parseQ(t, "CarePlan", nil, "based-on:CarePlan.part-of:below", c.value)
			ok, err := query.Match(e.extract(t, "CarePlan", plan), q, query.WithResources(w.spy))
			expectVerdict(t, c.name, ok, err, c.want)
		}
	})
}
