# ADR-011 — Prefijos desde `comparator` y gramática de los valores de consulta

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 09-12-2026 · **Plan:** `docs/plans/010-consulta-y-matcher.md` D1, D6 y D11

## Contexto

Los prefijos de comparación (R4 `search.html` §3.1.1.4.5, R5 §3.2.1.5.6) son prosa, pero cada `SearchParameter` declara cuáles admite en `comparator`. La gramática de los valores de consulta, y las reglas que cambian entre versiones, tampoco están en las definiciones. Mediciones (plan 010 §1.3): en los packages núcleo, todo parámetro indexable de fecha, número y cantidad trae `comparator` con los nueve prefijos (142 de 147 en R4, 139 de 144 en R4B y 103 de 103 en R5; los cinco restantes son cuatro `codesystem-extensions-*` y `valueset-extensions-*` sin `base` y `Patient-age`, sin `expression`).

## Decisión

**Los nueve prefijos** (`eq`, `ne`, `gt`, `lt`, `ge`, `le`, `sa`, `eb`, `ap`) están en `queryrules.go` (`Prefixes`): son los valores de `search-comparator` y la excepción a la regla 5. Un valor de number, date o quantity que empieza con una letra tiene que empezar con dos minúsculas; otro prefijo que no es de los nueve, `ErrInvalidPrefix`. En los demás tipos no hay prefijos: «ge» es parte de un string.

**`comparator` restringe (D6).**
- Si el parámetro lo declara, un prefijo que no lista es `ErrInvalidPrefix`.
- Si **falta**, no se admite ningún prefijo explícito; solo la igualdad implícita. La base es la definición del elemento en `StructureDefinition/SearchParameter` de las tres versiones: «If no comparators are listed, clients should not expect servers to support any comparators».
- Un `comparator` vacío es «ninguno», no «todos». Las definiciones lo leen del package (`SearchParameter.Comparator`, también `Modifier`) en `FromContext`, en `Data` (formato 4: el 011a agrega las `CompartmentDefinition`, ADR-012) y en los embebidos.
- Para un componente de un composite rige el `comparator` del `SearchParameter` del componente.

**Número y rango implícito (R4 §3.1.1.4.6, R5 §3.2.1.5.9).** «Searching on decimals involves an implicit range»: `100` es `[99.5, 100.5)` y `2.0`, `[1.95, 2.05)`. El número se lee con la gramática de `decimal` (sin `+`, sin ceros a la izquierda, sin punto final) y con la misma cota de tamaño que `Extract` (`types.InDecimalRange`). Un valor de integer compara exacto: eso es del matcher, que conoce el elemento.
- **`1e2` es dato por versión:** R4 y R4B dicen `[95, 105)` y R5 `[50, 150)`. R5 es la aritmética de escala del decimal (1e2 tiene escala 2: ±0,5·10²). Para R4 y R4B se resta una cifra al exponente solo cuando es positivo (1e2 → ±5). El único caso que escribe la especificación de R4 es `1e2`; para un exponente positivo con mantisa decimal (`1.5e2`) el texto no dice nada y esta regla es una decisión, no una cita. `1.00e2` queda en `[99.5, 100.5)`, como pide «100 and 1.00e2 both have the same number of significant digits - three».
- **`ap`:** «the recommended value for the approximation is 10% of the stated value» (R4 §3.1.1.4.5): `[v − |v|/10, v + |v|/10]`. En cantidades, sobre el número.
- La aritmética de cada prefijo sobre intervalos (`eq`, `ne`, `gt`, `lt`, `ge`, `le`, `sa`, `eb`) es del matcher y se registra en el 010b.

**Fecha (R4 §3.1.1.4.7, R5 §3.2.1.5.8).** `yyyy[-mm[-dd[Thh:mm[:ss[.f+]][Z|(+|-)hh:mm]]]]`: «Any degree of precision can be provided, but it SHALL be populated from the left» y «the minutes SHALL be present if an hour is present». La zona es opcional (se recomienda con la hora) y, si falta, se lee en la del tenant (`Location`, ADR-008). El texto se lee a `DateValue` y el intervalo lo calcula `DateValue.Range`, con la aritmética de `Extract`, en `Parse`: `ErrNoLocalTime`, `ErrNoLocalDay` y `ErrZoneData` salen de `Parse` y `Match` no los ve. **Las fracciones de segundo** son dato por versión: R4 y R4B no las tratan (error); R5 las admite (TU), truncadas al milisegundo (ADR-008).
- **`ap` sobre una fecha:** la especificación solo dice que es el 10 % de la distancia hasta ahora (plan 010 §1.2). Aquí cada límite del intervalo se aleja el 10 % de su distancia al instante `Now` de `Parse`: `[s − |now−s|/10, e + |now−e|/10)`. Es una decisión de esta librería (la especificación la deja a la implementación) y está en `TestParseDateApprox`.

**Token (R4 §3.1.1.4.10):** `code`, `sys|code`, `|code` (código sin sistema) y `sys|` (cualquier código del sistema). `|` solo no restringe nada y es un error (ensanchamiento silencioso del legacy). `:of-type` pide `system|code|value` completo.

**Cantidad (R4 §3.1.1.4.11):** `number`, `number|system|code` y `number||code`; con sistema, el código es obligatorio.

**Referencia (R4 §3.1.1.4.12 y §3.1.1.4.13):** `[id]`, `[type]/[id]` (con `_history`), una URL absoluta y `url|version`; lo que `ParseReference` no reconoce es un error. El nombre del tipo se valida solo por su gramática: `Parse` no tiene el modelo, y un tipo que no existe no casa con nada.

**Uri (R4 §3.1.1.4.9):** coincidencia exacta; se desescapa y no se divide por `|`. `:above` y `:below` aplican a URL, no a URN.

**Escapes (R4 §3.1.1.7):** `\,`, `\|`, `\$` y `\\`, iguales en las tres versiones. Se valida el valor crudo, se divide por coma sin desescapar y se desescapa en la hoja (`query/escape`, tomado de `gofhir/server`: se conservan `Validate`, `Unescape`, `Escape`, las divisiones y sus tests y fuzzing; se descartan `TypeSplitsAgain` y compañía, que escribían nombres de tipos de parámetro y la regla de quién desescapa entre el parser y los backends de `server`).

**Versión como dato.** La familia de reglas sale de `Definitions.FHIRVersion()` (`4.0.x`, `4.3.x`, `5.0.x`); otra versión es `ErrUnknownVersion`.

## Aritmética de los prefijos en `Match` (010b)

S es el intervalo del valor de la consulta y T el de la entrada del índice (R4 §3.1.1.4.5 y R5 §3.2.1.5.6, la interpretación «cuando se aplica a rangos»).

**Fechas.** S es `[Start, End)` de `DateValue.Range` y T el `DateRange` de la entrada; un extremo abierto de un Period es «menor» o «mayor que cualquier fecha» (§3.1.1.4.7).

| Prefijo | Casa si |
| --- | --- |
| `eq` | S contiene a T (T cerrado) |
| `ne` | no `eq` |
| `gt` | T se extiende más allá del final de S |
| `lt` | T empieza antes del inicio de S |
| `ge`, `le` | `gt` o `eq`; `lt` o `eq` (R4 §3.1.1.4.5, R5 §3.2.1.5.6) |
| `sa` | T empieza donde S termina o después |
| `eb` | T termina donde S empieza o antes |
| `ap` | T se solapa con el rango de `ap` de `Parse` (cerrado); un extremo abierto de T (`<9`) que solo toca el borde no solapa |

**Number.** El valor guardado es un punto (R4 §3.1.1.4.6: «[parameter]=100 ... values in the range [99.5 ... 100.5)»): `eq` es que el punto caiga en el rango implícito de la consulta, `[v − h, v + h)`; un integer compara igual, y con una consulta sin exponente ni decimales distintos de cero es exacto. Los prefijos de comparación usan el valor exacto de la consulta, sin su precisión implícita (§3.1.1.4.6). `ap`: el punto cae en `[v − |v|/10, v + |v|/10]`.

**`ge` y `le` en number y quantity (ronda 3 de la 010b).** La definición formal (R4 §3.1.1.4.5, R5 §3.2.1.5.6) es «the range above the search value intersects (i.e. overlaps) with the range of the target value, or the range of the search value fully contains the range of the target value». Como en `gt`, el rango de arriba excluye el valor mismo (`gt5` sobre `<=5` es falso), y el rango de la consulta es el punto (§3.1.1.4.6: la precisión implícita se ignora en los prefijos de comparación): `ge` es la condición de `gt` o que T sea exactamente el punto; `le`, la de `lt` o ese punto. Así `<=5 mg` no casa con `ge5` ni `>=5 mg` con `le5`, y un Range `[1, 5]` no casa con `ge5` (el texto no lo pide; antes casaba por tocar el extremo). Las fechas ya seguían la definición (`gt` o `eq`).

**Quantity.** El número se trata como en number, con estas reglas más:
- la unidad: sin código en la consulta, cualquiera; `number|system|code` pide los dos; `number||code`, el código o la unidad dicha (R4 §3.1.1.4.11);
- una entrada con `comparator` es el intervalo que dice (`<5` es todo lo menor que 5; `<=`, `>` y `>=` igual) y un comparator que la librería no sabe leer (`ad`, R5) da `ErrIndeterminate`: «can never be ignored»;
- un Range (también el de un SampledData) tiene sus límites inclusivos y uno ausente queda abierto;
- con `WithQuantities`, una consulta con otra unidad se convierte con el canonicalizador y se compara con la forma canónica que el índice guarda; sin él, solo casa la misma unidad (R4 §3.1.1.4.11: «may choose»). En la forma canónica no hay precisión implícita: el valor está redondeado. La vía canónica vale **solo con el sistema de UCUM** (`number|http://unitsofmeasure.org|code`), la misma regla con que `Extract` guarda la forma canónica: un sistema ajeno no se convierte, y `number||code`, que no dice el sistema, tampoco (convertirlo como UCUM ensancharía la consulta a unidades que el usuario no pidió: más estrecho es lo seguro, y `||code` casa por el código o la unidad tal cual). Todos los prefijos, `ap` incluido, funcionan tras la conversión.

Los intervalos, el comparator y los límites de los Range son los de `query/matchnum.go`; la forma de los comparator (`<`, `<=`, `>=`, `>`) está en `query/matchrules.go` (excepción a la regla 5, como `queryrules.go`).

**Enmienda de la ronda 1 de la 010b: un canonical con `?` o `#`.** Un valor de consulta que es una URL absoluta (esquema de RFC 3986 §3.1 y host no vacío, sin `userinfo@` ni `:puerto`; la misma regla para la URL de `url|version`, que debe ser absoluta o una URN) con consulta o fragmento (`http://snomed.info/sct?fhir_vs`, `http://example.org/StructureDefinition/x#part`) no es una referencia literal (ADR-002), pero sí un valor válido de un elemento `canonical` («Like other URIs, elements of type `canonical` may also have #fragment references», datatypes.html, canonical; R4 §3.1.1.4.12, R5 §3.2.1.5.11: se busca por la URL). `ParseReferenceValue` lo lee como `KindCanonical`, con la URL tal cual y sin versión, igual que `Extract` lo guarda para un elemento canonical (ADR-002 no cambia: en el índice, un uri no canonical con `?` o `#` sigue siendo `unknown`); casa con una entrada canonical de esa URL exacta y sin versión, y `:below` lo acepta como cualquier canonical sin versión. No se ensancha nada más: `#id` solo sigue siendo un recurso contenido, y `Type/id#x`, `Patient?identifier=x` y una URL sin host siguen siendo error. **Ronda 2:** la URL exige un esquema de RFC 3986 §3.1 (`ALPHA *( ALPHA / DIGIT / "+" / "-" / "." )`: `1://host?x` no) y una autoridad no vacía (`http:///path?x` no), como pide una URL absoluta (R4 §3.1.1.4.12).

## Verificación

- `TestParseNumberValue`, `TestNumberApprox`, `TestParseDateValue`, `TestParseDateFractionsByVersion`, `TestParsedDateRange`, `TestParseTokenValue`, `TestParseOfTypeValue`, `TestParseQuantityValue`, `TestParseReferenceValue`, `TestParseURIValue` y `TestSplitPrefix`: los casos de la especificación, con su sección, en R4, R4B y R5 donde el valor cambia.
- `TestParseNumber`, `TestParseDateInterval`, `TestParseDateUsesTenantZone`, `TestParseDateApprox`, `TestParseDateErrors`, `TestParseDateFractionByVersion`, `TestParseQuantity`, `TestParseToken` y `TestParseComposite`: lo mismo a través de `Parse`.
- `TestParsePrefixesFromComparator` y `TestParseComparatorRestrictsAndAbsentMeansNone`: el `comparator` restringe, falta es ninguno y vacío es ninguno.
- `TestComparatorAndModifier`: los embebidos traen `comparator` y `modifier` del package, e idénticos al JSON de cada definición con `make check-packages`.
- `TestParseEscapes`, `TestParseEscapeRoundTrip`, `TestParseORSplitIsEquivalent`, `TestParseOrderDoesNotChangeFilters` y `TestParseR4AndR4BAgree`: metamórficos.
- `FuzzParse` y `FuzzEscape`; el benchmark del parser corre en `make bench`.
- `TestSpecMatchNumber`, `TestSpecMatchDate` y `TestSpecMatchQuantity`: la aritmética de los prefijos con los ejemplos de cada sección (`1e2` por versión, los bordes del intervalo, Period abierto, Timing, Range y comparator); el benchmark de `Match` corre en `make bench`.
- `TestFHIRNamesOnlyInADR001`.
- Las mutaciones de la 010a (QY1 a QY35) y de `Match` (MT1 a MT35), con `make mutations` (plan 010 §6.6 y §6.10).
- Ronda 1 de la 010b (plan 010 §6.14): `TestSpecMatchQuantityCanonicalSystem`, `TestSpecMatchQuantityApproxOpenEndpoints`, `TestSpecMatchQuantityCanonicalPrefixes` y `TestSpecMatchCanonicalWithQueryOrFragment`, en R4, R4B y R5; `TestParseReferenceValue` para la lectura del canonical con `?` o `#`. Mutaciones MT44 a MT48 y MT51 a MT53. Ronda 2 (plan 010 §6.16): el mismo test con el esquema y la autoridad; MT61 a MT63.
