# ADR-010 — Tabla de modificadores de búsqueda por tipo y versión

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 09-12-2026 · **Plan:** `docs/plans/010-consulta-y-matcher.md` D4, D5 y D7

## Contexto

Qué modificadores admite cada tipo de `SearchParameter` no está en ninguna definición de los packages: `SearchParameter.modifier` aparece una vez en cerca de 1.400 definiciones y solo dice `missing`. La especificación lo define en prosa (R4 y R4B `search.html` §3.1.1.4.4 y las secciones por tipo; R5 §3.2.1.5.5, una tabla y las subsecciones .1 a .16). Es una excepción a la regla 5 de `NUCLEO.md`: la tabla va escrita en `query/rules.go`, con la sección de cada fila, y la verifica `TestModifierMatrix`.

## Decisión

**Una fila por modificador, tipo de parámetro y familia de versiones** (R4 y R4B comparten el texto; R5 aparte). Cada fila tiene un estado:
- **in:** lo resuelve el 010 (`Parse` y `Match`).
- **terminología:** `Parse` lo acepta; `Match` necesita la interfaz `query.Terminology` y sin ella da `ErrNoTerminology` (plan 010, D9). Son `:in`, `:not-in`, `:above` y `:below` de token.
- **deferred (011):** necesita otros recursos. Ya no existe en el código: la 011b (fase C1) resolvió `:above` y `:below` sobre una referencia y quitó `ErrNotInThisIncrement` ([ADR-013](013-version-de-canonical-near-y-control.md)); esta línea queda como historia del 010.
- **error:** el resultado lo define la implementación o la especificación se contradice. `Parse` da `ErrUnsupportedModifier`.

Un modificador que no tiene fila para el tipo es `ErrInvalidModifier`. Solo se admite uno por parámetro (R5 §3.2.1.5.5; en R4 y R4B, la sintaxis `code:modifier`).

| Tipo | R4 y R4B | R5 (los TU, marcados) |
| --- | --- | --- |
| number, date, quantity | `missing` | `missing` |
| string | `missing`, `exact`, `contains`; `text` es **error** (§3.1.1.4.8: «advanced text», pocos servidores) | igual; `text` es **error** (§3.2.1.5.5.14) |
| token | `missing`, `text`, `not`, `of-type`; `in`, `not-in`, `above`, `below` son **terminología** | igual, más `code-text` (TU, in); `text-advanced` (TU) es **error**; `not-in` (TU) es terminología |
| reference | `missing`, `identifier`, `[type]`, `below` sobre un canonical sin versión; `above` es **011** | igual, más `text` (TU, in) y `code-text` (TU, in); `text-advanced` es **error**; `not-in` es **error** |
| uri | `missing`, `above`, `below` (URL, no URN) | igual, más `contains` (TU) |
| composite | ninguno (§3.1.1.4.17) | ninguno (§3.2.1.5.16) |
| special | ninguno: `near` es **error** (D10); desde la 011b `near` se parsea y se juzga ([ADR-013](013-version-de-canonical-near-y-control.md)) | ninguno |

**`[type]`.** El modificador de una referencia es un tipo de recurso; no está en la tabla, y se valida con los `target` del `SearchParameter` (que sale del package). Con él, el valor es solo el id (`subject:Patient=123`); un valor con otro tipo es un error. `Filter.TypeModifier` conserva el tipo, y `Match` restringe a él.

**`:below` sobre una referencia (R4 §3.1.1.4.13 y §3.1.1.4.14, R5 §3.2.1.6.2).** Lo decide el valor, en dos filas:
- una URL absoluta **sin versión** casa con todas las versiones de ese canonical; no necesita el esquema de versiones y entra en el 010;
- con una **versión parcial** (`url|1`), la comparación depende del esquema de versiones del recurso destino (R5 §3.2.1.5.5.2.2) y conocerlo exige leer otro recurso: va al 011 con un resolvedor. En el 010 da `ErrNotInThisIncrement`, que cumple «SHALL be either ignored or rejected». Desde la 011b se resuelve con una regla propia ([ADR-013](013-version-de-canonical-near-y-control.md)): no necesita otros recursos.
- un id o una referencia relativa es la jerarquía circular de §3.1.1.4.14: va al 011.

**`:not` con varios valores (D7), por versión.**
- R4 y R4B (§3.1.1.4.10): «Reverse the code matching … return all resources that do not have a matching item», con la negación aplicada al conjunto: sobre un OR, «ninguno de los valores».
- R5 (§3.2.1.5.5.10): «do not have any matching value» por valor, y la advertencia de que con un OR la unión siempre contiene todos los recursos: la unión de las negaciones.
- Decisión del usuario (09-12-2026): seguir el texto de cada versión. `Parse` conserva los valores del OR; es `Match` quien aplica la regla de su versión.
- **Solo `:not`.** La regla del conjunto sale del texto de `:not` (R4 §3.1.1.4.10: «return all resources that do not have a matching item»). `:not-in` se define en R4 solo como «the search parameter tests whether the coding is not in the specified value set» (§3.1.1.4.10) y en R5 en §3.2.1.5.5.11; ninguno habla del conjunto de valores. Con un OR rige la regla general (R4 §3.1.1.5, R5 §3.2.1.5.4: la coma es «cualquiera»): `language:not-in=A,B` casa si el código está fuera de A **o** fuera de B, en las tres versiones. Cada negación por valor sigue siendo «ninguna entrada está en el value set».

**Contradicción de la especificación (`:not-in` sobre reference).** La tabla de R5 §3.2.1.5.5 lo lista para reference, pero §3.2.1.5.5.11 solo lo define para token, como la pertenencia de un coding a un ValueSet. Sobre una referencia no tiene semántica: da `ErrUnsupportedModifier` (principio 10 de la carta: no se rodea). Se reporta como observación a HL7.

**`:missing`** (R4 §3.1.1.4.18, R5 §3.2.1.5.5.9): el valor es `true` o `false`; cualquier otro es `ErrInvalidMissing`, no un `false`. Admite todos los tipos menos composite y special. Sin OR: un valor con coma es un error.

**Parámetros de control** (R4 §3.1.2 y el capítulo equivalente de R5; `_has`, R4 §3.1.1.4.16): `_count`, `_sort`, `_include`, `_revinclude`, `_summary`, `_elements`, `_total`, `_contained`, `_containedType`, `_has`, `_format` y `_pretty` no son filtros sobre un recurso. Una cadena (`subject.name`) tampoco es un filtro de un recurso. `_has` y las cadenas pasaron al 011a ([ADR-012](012-busqueda-entre-recursos.md)): se parsean a `Filter.Has` y `Filter.Chain`. Los de presentación van a `Query.Control`, `_contained` y `_containedType` se validan ([ADR-013](013-version-de-canonical-near-y-control.md)), y `_sort`, `_include` y `_revinclude` siguen dando `ErrNotInThisIncrement` hasta las fases B y C de la 011b. En R5 también `_graph`, `_maxresults` y `_score` (R5 search.html, «Modifying Search Results»). Los «parameters for all resources» (R4 §3.1.1.4: `_type`, `_list`, `_text`, `_content`, `_query`, `_filter`) a veces no están en el catálogo de una versión (en R4 `_type` y `_list` no tienen SearchParameter; en R4B `_type` es un token y en R5 es special). Solo cuando el catálogo no define el código, dan `ErrUnsupportedParameter` en vez de `Unknown` (lista en `query/rules.go`); si el package lo define, se sigue el package.

**Destino de cada clave (D4).** Cada parámetro de la entrada termina en un `Filter`, en `Query.Unknown` (el código no existe para el tipo; se conserva para que el núcleo informe lo ignorado), o en un error tipado: `ErrInvalidValue`, `ErrInvalidModifier`, `ErrUnsupportedModifier`, `ErrInvalidPrefix`, `ErrInvalidMissing`, `ErrUnsupportedParameter` (sin `expression`, en `Unsupported` del extractor, o `special`), `ErrNotInThisIncrement` y `ErrAmbiguous` (un código con definiciones en conflicto sin resolver, `Definitions.Conflicts`). `Parse` procesa todas las claves y devuelve un `KeyError` por cada una que falló, y `errors.Join` de ellos.

## Qué hace `Match` con cada modificador (010b)

`Match` lee el índice de `Extract`, nunca el JSON. Las reglas que cambian entre versiones son dato por familia (`query/matchrules.go`); el resto es común.

- **Completitud (plan 010, D8).** Por la clase de `Warning.Kind` del parámetro: `incomplete` es `ErrIndeterminate` para todo filtro del parámetro, positivo o negativo, con `:missing` incluido; `no-value` es una ausencia conocida; `note` no cambia nada. Un filtro falso con certeza gana a uno indeterminado (el AND ya es falso). `:missing=true` casa si no hay entradas; con un valor del mismo parámetro la consulta no casa nunca (el AND de la ausencia y de un valor).
- **string.** Por defecto, `starts-with` con el texto normalizado como `Extract` (`NormalizeString`); `:exact` compara el texto original; `:contains`, dentro de lo normalizado. Un valor que se normaliza a nada (solo marcas combinantes) no casa con nada: casar con todo sería un ensanchamiento silencioso.
- **token.** `code`, `sys|code`, `|code` (sin sistema) y `sys|`, exactos; `:text` es `starts-with` normalizado sobre `CodeableConcept.text`, `Coding.display` e `Identifier.type.text` y, solo en R5, `Identifier.assigner.display` (R5 §3.2.1.5.5.13); `:code-text` (R5, TU) busca además en el código (§3.2.1.5.5.3: `language:code-text=EN` casa con `en-AU`); `:of-type` pide el tipo y el valor exacto del Identifier; `:not` es la negación del conjunto y casa también con los recursos sin valor. **Decisión de esta librería:** `:code-text` también mira `Coding.display` y `CodeableConcept.text` (la tabla de §3.2.1.5.5 los nombra y el ejemplo de §3.2.1.5.5.3 solo el código); el valor de `:of-type` es una comparación exacta.
- **`:not` con varios valores (D7).** R4 y R4B: ninguno de los valores casa. R5: algún valor no casa.
- **Terminología (D9).** `:in` y `:not-in` llaman a `InValueSet` por cada entrada con código; `:below` y `:above`, a `Subsumes` (el concepto mismo casa sin llamar); `:not-in` es la negación de la pertenencia por cada valor, y un OR de valores es la unión de esas negaciones en todas las versiones (a diferencia de `:not`, D7). R5 §3.2.1.5.5.7 y §3.2.1.5.5.11: «only tokens targeting value sets are allowed (e.g., a boolean token parameter target is not allowed)»: en R5 `:in` y `:not-in` sobre un token que no apunta a un value set (Identifier, ContactPoint, boolean, id, uri, string; ADR-001) dan `ErrInvalidQuery` en `Match` (`matchRules.inNeedsValueSet`; el `Parse` no conoce los tipos del elemento, que dice `Token.Kind`; R4 y R4B no lo restringen). Igual la forma con `|` sobre un token de tipo ContactPoint, uri o boolean, y en R5 también id (R4 §3.1.1.4.10, R5 §3.2.1.5.13: «the presence of the pipe symbol SHALL NOT be used»; `matchRules.pipeForbiddenOnID`). **La validez no depende del orden:** `Match` juzga todos los filtros contra las entradas del recurso antes de evaluar ninguno, así que `active:in=A&gender=female` da `ErrInvalidQuery` aunque `gender` ya sea falso, y en cualquier orden. Límite conocido: un recurso sin ninguna entrada del parámetro no se puede juzgar y no se rechaza. Sin la interfaz, `ErrNoTerminology`, aunque no haya entradas.
- **reference.** Una relativa y una absoluta son equivalentes solo si la base de la absoluta es una de `Base` (R4 §3.1.1.4.12, R5 §3.2.1.5.11); sin `Base` cada una casa solo de forma literal. Un id sin tipo casa con cualquier tipo, completo y nunca como sufijo; `:[type]` restringe el tipo. Las referencias versionadas, por familia: R5 casa una consulta relativa sin versión con una versionada y no una absoluta con una relativa versionada; en R4 la especificación no lo dice y solo casa la forma exacta (decisión: sin regla, sin equivalencia). De un canonical solo `|` da la versión (R4 §3.1.1.4.13, R5 §3.2.1.6.2): un `_history/N` al final de su URL es parte de la URL, como `Extract` la guarda, y no una versión; una referencia literal (no canonical) conserva su lectura (ADR-002). Un canonical sin versión casa solo con el sin versión; `:below` sin versión, con todas las versiones de esa URL. `:identifier` es un token sobre `Reference.identifier`; `:text` y `:code-text` (R5), un `starts-with` sobre `Reference.display`.
- **uri.** Exacto; `:below` y `:above` por segmentos de ruta en R5 (§3.2.1.5.5.1.4 y .2.4; un segmento vacío cuenta, RFC 3986 §3.3: un solo «/» final no es otro segmento, `a//` no es `a/`, en el valor y en la entrada; la consulta `?` y el fragmento `#` no son segmentos: se separan de la ruta y tienen que ser iguales en los dos valores, decisión de la ronda 3 porque el texto habla solo de «URL path segments» y leerlos como texto de ruta casaba `a?x=1/b` bajo `a?x=1`) y por prefijo de texto en R4 (§3.1.1.4.9, «left-matches»); `:contains` (R5, TU) normalizado.
- **composite.** Todos los componentes casan con la misma entrada del índice, cada uno con la regla por defecto de su tipo y su propio prefijo.
- **Prefijos de number, date y quantity:** ADR-011.

## Verificación

- `TestModifierMatrixIsComplete`: la tabla del código es idéntica a la lista escrita desde la especificación (`wantRows`), con los TU de R5 marcados; una fila que falta o que sobra la hace fallar.
- `TestModifierMatrix`: cada fila, en R4, R4B y R5, hace lo que dice su estado, y todo modificador que no está en la tabla da `ErrInvalidModifier`.
- `TestControlParametersAreNotFilters`, `TestControlParametersR5Results` y `TestAllResourceParametersWithoutDefinition`.
- `TestParseDateApproxFarDates` y `TestParseDateApproxNeverInverts`: `ap` sin desbordar en fechas lejanas; `TestNumberApprox` y `TestParseDateValue` (zona horaria fuera de la gramática).
- `TestParseKeyDestinations`: cada clave termina en un solo lugar y los errores se unen; `TestParseAmbiguousAndUnsupported`.
- `TestParseBelowCanonical`: `questionnaire:below` sin versión, con versión parcial y con un id.
- `TestParseReference`, `TestParseMissing`, `TestParseR5OnlyModifiers` y `TestParseModifierErrors`.
- `TestNoSilentWidening`: las formas inválidas de la revisión del legacy dan error.
- `FuzzParse`: ningún pánico, y el invariante de las claves se cumple siempre.
- `TestFHIRNamesOnlyInADR001`: los nombres de la tabla están solo en `query/rules.go` y `queryrules.go`.
- `Match`: `TestSpecMatch*` (los ejemplos de cada sección, también `:not` con OR por versión, las referencias con y sin `Base` y la terminología con y sin la interfaz), las filas de `TestModifierMatrix` (un caso que casa y otro que no por cada fila `in` y de terminología), `TestNoSilentWideningMatch` (una extracción incompleta no da true ni false) y `TestMatchMetamorphic*`. Ronda 2 de la 010b (plan §6.16): `TestSpecMatchNotInOR` (`:not-in` con OR, MT54 y MT55), `TestSpecMatchInOnBooleanToken` (MT57 a MT60) y los casos de segmentos vacíos del test de uri (MT56).
- `TestMatchOracle` (con `make check-packages`: las consultas escritas desde el JSON de los ejemplos oficiales y de los generados, sin pasar por el índice, con negativos certificados, en las tres versiones), `TestRoundTrip` (cada valor del índice escrito como consulta casa con su recurso), `FuzzMatch` (nunca un pánico; un error envuelve uno de los tipados) y `TestCodeImplicitSystemKnownLoss` (la pérdida D12 del sistema implícito de un `code`).
- Las mutaciones de la 010a (QY1 a QY35) y de `Match` (MT1 a MT43), con `make mutations` (plan 010 §6.6 y §6.10).
