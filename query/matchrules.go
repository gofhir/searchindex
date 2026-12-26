package query

// Las reglas de Match que la especificación define en prosa y que cambian
// entre versiones (plan 010, D7 y D8; ADR-010 y ADR-011). Son datos por
// familia de versiones, nunca una rama por versión en el código. Excepción a
// la regla 5 con su ADR, como rules.go.

// matchRules son las reglas de una familia.
type matchRules struct {
	// notNegatesSet: :not con varios valores niega el conjunto, «ninguno de los
	// valores» (R4 §3.1.1.4.10). Falso es la unión de las negaciones de cada
	// valor (R5 §3.2.1.5.5.10). Solo de :not: el texto de :not-in (R4
	// §3.1.1.4.10: «tests whether the coding is not in the specified value set»)
	// no habla del conjunto, y su OR sigue la regla general (R4 §3.1.1.5).
	notNegatesSet bool
	// unversionedMatchesVersioned: una referencia de consulta relativa sin
	// versión casa con una referencia versionada (R5 §3.2.1.5.11, TU). R4 no
	// lo dice.
	unversionedMatchesVersioned bool
	// assignerInText: :text de un Identifier también busca en
	// Identifier.assigner.display (R5 §3.2.1.5.5.13).
	assignerInText bool
	// inNeedsValueSet: :in y :not-in solo se permiten sobre tokens que apuntan a
	// un value set; boolean es solo el ejemplo del texto (R5 §3.2.1.5.5.7 y
	// §3.2.1.5.5.11). R4 y R4B no lo restringen.
	inNeedsValueSet bool
	// pipeForbiddenOnID: la forma con «|» tampoco se permite sobre un token de
	// tipo id (R5 §3.2.1.5.13); la lista de R4 es ContactPoint, uri y boolean
	// (§3.1.1.4.10), y R5 le suma id. Los nombres de tipo están en adr001.go.
	pipeForbiddenOnID bool
	// uriBySegments: :above y :below de uri comparan por segmentos de ruta
	// (R5 §3.2.1.5.5.1.4 y §3.2.1.5.5.2.4). R4 §3.1.1.4.9 dice que la consulta
	// «left-matches» el valor, o al revés: un prefijo de texto.
	uriBySegments bool
	// linkedPatients: los registros de un paciente enlazado a otro están en el
	// compartimento del destino del enlace (R4 §5.6.2 y R4B: «When a patient is
	// linked to another patient, all the records associated with the linked
	// patient are in the compartment associated with the target of the link»).
	// R5 lo cambió: «the records associated with the linked patient resource
	// will not be returned as part of the compartment search» (plan 011, D7).
	linkedPatients bool
	// implicitRoot: «A compartment implicitly always includes the resource that
	// is a 'root' of the compartment» (R5 §5.7.4.3): el recurso C/id es del
	// compartimento de C/id aunque la fila de C no tenga `{def}`. R4 y R4B no
	// tienen ese texto: ahí manda la fila (plan 011a, D7; ADR-012).
	implicitRoot bool
	// partialCanonicalVersion: una versión de canonical con uno o dos
	// segmentos numéricos cubre a las que empiezan con ella (R5 references
	// §2.1.3.0.7: «|1.2 matches both versions 1.2.1 and 1.2.3-draft»). R4 y R4B
	// piden coincidencia exacta salvo con :below (§3.1.1.4.13); es una
	// interpretación de un ejemplo, ADR-013 (plan 011b, D6).
	partialCanonicalVersion bool
	// includeWildcard: `_include=*` y `_revinclude=*` (todos los recursos, todos
	// los parámetros de referencia) solo en R5 (§3.2.1.7.8.1, «TU»); en R4 y R4B
	// el `*` es solo el nombre del parámetro (§3.1.1.5.4).
	includeWildcard bool
	// aboveCanonicalNeedsScheme: `:above` sobre un canonical es una comparación
	// de versiones («less than» según un esquema conocido, R5 §3.2.1.5.5.1), y
	// el índice no guarda el esquema: Parse lo rechaza con
	// ErrUnsupportedParameter (ADR-013). R4 y R4B no definen ese texto para una
	// referencia: ahí `:above` es la jerarquía del tipo destino (§3.1.1.4.14).
	aboveCanonicalNeedsScheme bool
	// qualifiedContained: una referencia puede nombrar un contenido de otro
	// recurso, `Tipo/id#hijo` (R5 references §2.1.3.0.12); el índice la guarda con
	// Fragment, y un contenido que referencia a su contenedor o a un hermano debe
	// escribir `#`/`#id` (la forma calificada no se resuelve). R4 y R4B no
	// entienden la forma (§2.3.0.8). Es el mismo dato que
	// searchindex.QualifiedContainedReferences, por familia; un test los compara
	// (plan 012, D3).
	qualifiedContained bool
}

var matchRulesByFamily = map[family]matchRules{
	familyR4: {notNegatesSet: true, linkedPatients: true},
	familyR5: {qualifiedContained: true, partialCanonicalVersion: true, includeWildcard: true, aboveCanonicalNeedsScheme: true, implicitRoot: true, unversionedMatchesVersioned: true, assignerInText: true, uriBySegments: true, inNeedsValueSet: true, pipeForbiddenOnID: true},
}

// comparatorShape es el intervalo que una cantidad con comparator dice que
// tiene su valor real (datatypes.html, Quantity.comparator: «how to understand
// the value»): «<5» es todo lo menor que 5. Un comparator que no está aquí
// («ad» en R5) no se sabe leer: Match da ErrIndeterminate.
var comparatorShape = map[string]struct{ loInf, hiInf, closed bool }{
	"<":  {loInf: true},
	"<=": {loInf: true, closed: true},
	">":  {hiInf: true},
	">=": {hiInf: true, closed: true},
}
