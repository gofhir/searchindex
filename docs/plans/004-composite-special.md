# 004 — `composite` y `special`

**Estado:** cerrado (01-11-2026). El usuario decidió cerrar el 004 tras la ronda 12 (§8.13); el cierre está en §8.14. Sin commit.

## 1. Revisión previa

### 1.1 Cómo lo resuelve `server` (35459972, `internal/storage/index/`)

Revisado por un subagente, con una sonda sobre una copia exportada con `git archive`, sin tocar el repo.

- **No escribe filas de composite.** `extractValues` no tiene un caso `composite` (`extractor.go:490-508`): la expresión se evalúa y se descarta.
- **Correlaciona al consultar.** Cada valor de un parámetro simple guarda `ExpressionRoot` (`types.go:40-44`). La consulta une un JOIN por componente con el mismo `expression_root` (`internal/storage/sql/search_builder_composite.go:61-69`). En la práctica, cualquier coding se combina con cualquier Quantity que comparta raíz. `component.expression` no se usa: el JOIN va contra las filas del parámetro componente completo.
- **`ExpressionRoot` sale de cirugía de textos** (`extractBasePath`, `buildSubExpression`; `extractor.go:299-575`). Con un solo elemento, la raíz es `component` en un camino y `component[0]` en el otro. **El bug del DESIGN §7 queda confirmado:** en una Observation con un solo componente, `component-code-value-quantity` no encuentra nada. `composite_test.go:22-27` fija `"component"` como lo esperado. Además, en el camino normal el índice es la posición en la colección resultante y no en el arreglo (lectura de código, sin probar), y todo lo de nivel raíz comparte la raíz `""`.
- **`component.definition`** se resuelve solo al consultar (`internal/fhircontext/registry.go:917-941`). Un componente que no resuelve se salta en silencio, y después `parseComposite` descarta la consulta sin error (`internal/search/parser.go:521-524`).
- **Special:** `extractSpecial` (`extractor.go:1233-1264`) indexa todo objeto con `latitude` y `longitude` como `CoordinatesValue` (`types.go:181-188`), por la forma del valor. Descarta en silencio cualquier otro. No trata `contains` ni `section-text`. Los parámetros sin expresión se saltan (`:133`). No hay tests de `near` en `index/`.
- **Tests de composites:** `composite_test.go` (`TestExpressionRoot_ComponentIndexing`, `TestExtractedIndex_CompositeCorrelation`, ...), `extractor_integration_test.go` y `test/e2e/composite_search_test.go`.

### 1.2 HAPI (hapifhir/hapi-fhir `2970ec42`)

- **Extracción** (`BaseSearchParamExtractor.java`): un `ResourceIndexedSearchParamComposite` por elemento de la expresión del composite (`CompositeExtractor.extract`, `:2016-2063`). Cada componente se evalúa relativo al elemento, con el extractor del tipo de su SearchParameter (`:2075-2088`).
- **Guarda la lista de valores por componente, sin producto cartesiano** (`ResourceIndexedSearchParamComposite.java:31-39`).
- **Un componente vacío descarta el elemento** (`:2052-2055`).
- **Un componente que no resuelve, que es composite, sin expresión o con `%resource`, salta el composite entero**, con un log `info` (`isExtractableComposite`, `:2104-2130`). Al consultar, lanza `InternalErrorException` (`JpaParamUtil.java:144-146`).
- **Ese índice solo lo usa HSearch** (Lucene o Elastic). La búsqueda SQL une con AND dos predicados de nivel recurso, sin correlacionar por elemento y con solo 2 componentes (`QueryStack.java:596-640`, `JpaParamUtil.java:104-108`).
- **Special:** solo `Location.position`, escrito a mano (`COORDS_INDEX_PATHS`, `:115`). Exige latitud y longitud y las normaliza (`addCoords_Position`, `:1371-1407`). No trata `contains` ni `section-text`.

### 1.3 Especificación (descargada el 26-10-2026)

- **Composite.** R4 §3.1.1.4.17 y R5 §3.2.1.5.16. Un composite toma «sequences of single values that match other defined parameters», unidos con `$`. R5 agrega: «the intersection rules apply at the resource level, so, for example, an Observation with multiple component repetitions may match because one repetition has a desired code and a different repetition matches a value filter». La búsqueda es por **tuplas de un mismo elemento**. Los modificadores no se usan en composites.
- **`SearchParameter.component`:** `definition` es el SearchParameter del componente, que fija su tipo y cómo se lee su valor en la búsqueda. `expression` es relativa a la expresión del composite. El orden de los componentes es el orden de los valores unidos con `$`.
- **Special.** R4 §3.1.1.4.21: «the way this parameter works is unique to the parameter and described with the parameter». R4 y R4B tienen `_filter` (sin expresión) y `near`. R5 agrega `contains` y `section-text`, y `_content`, `_has`, `_list`, `_query`, `_text` y `_type` (todos sin expresión).
  - `near` (las tres versiones): `Location.position`. «[latitude]|[longitude]|[distance]|[units] (using the WGS84 datum)».
  - `contains` (R5): `Location.extension('http://hl7.org/fhir/StructureDefinition/location-boundary-geojson').value`, un Attachment con GeoJSON. «Select locations that contain the specified co-ordinates».
  - `section-text` (R5): `Composition.section.text | Composition.section.section.text`, un Narrative. «Search on the section narrative of the resource».

### 1.4 Qué alcanzan las expresiones (medido el 26-10-2026, ejemplos oficiales)

Sonda en el scratchpad: evalúa la expresión de cada composite con el modelo y, sobre cada elemento resultante, cada `component.expression` con `Document.Context().WithThis(elemento)`. Es la API pública de fhirpath; no hace falta cirugía de textos.

| | R4 | R4B | R5 |
| --- | --- | --- | --- |
| Composites en las definiciones (2 componentes / 3) | 46 (42/4) | 46 (42/4) | 26 (25/1) |
| Composites con datos en los ejemplos | 26 | 30 | 22 |
| Elementos | 843 | 879 | 764 |
| Elementos con algún componente vacío | 541 | 560 | 478 |
| Componentes con más de un valor de fhirpath | 0 | 0 | 0 |
| Valores de `near` (BackboneElement) | 2 | 2 | 2 |
| Valores de `contains` (Attachment) / `section-text` (Narrative) | — | — | 1 / 4 |

- **Los componentes vacíos** son sobre todo `useContext`: `context-type-quantity` filtra `value.ofType(Quantity)`, y en la mayoría el valor es un CodeableConcept. Es lo normal, no un defecto del recurso.
- **Más de un valor por componente** no aparece en los ejemplos como colección de fhirpath, pero un solo CodeableConcept con dos codings da dos tokens. Los generados tienen esa variante (`TestListsVariantHasSecondCoding`).
- **Tipos de valor por tipo de componente** (de su `definition`): token sobre CodeableConcept, Coding y Reference; quantity sobre Quantity y Range; number sobre integer; string, date y reference. Los casos anómalos están en §1.5.

### 1.5 Defectos de las definiciones (medidos en los packages núcleo)

1. **R5: 18 componentes de 10 composites apuntan a SearchParameters que no existen en `hl7.fhir.r5.core` 5.0.0** (1.244 SearchParameters). Entre ellos están `DeviceDefinition-version`, `Encounter-period`, `Ingredient-numerator` y `-denominator`, `Observation-value-string`, `ResearchStudy-state`, `-actual` y `-period`, y `TestScript-artifact`, `-conformance` y `-phase`. Sin la definición no se sabe el tipo del componente. En los ejemplos, 26 componentes de ese tipo tienen datos.
2. **DocumentReference-relationship (R4, R4B y R5):** las definiciones están intercambiadas. El componente con expresión `code` apunta a `DocumentReference-relatesto` (reference, `relatesTo.target`), y el de `target` a `DocumentReference-relation` (token, `relatesTo.code`). Leído según la definición, ningún elemento da una tupla.
3. **Group-characteristic-value (R4):** el componente `value` no filtra por tipo, y su definición (`Group-value`) sí: `as CodeableConcept | as boolean`. Un Reference, una Quantity o un Range llegan a un componente token. R4B lo corrigió.
4. **Encounter-location-period (R5):** el componente reference tiene la expresión `location.reference`, que da el `string` interno del Reference y no el Reference.
5. **Composition-section-code-text (R5):** un componente es `section-text`, de tipo special.

No se encontró un reporte previo en HL7 (búsqueda del 26-10-2026). Son candidatos a observación para HL7 (principio 10.4), y no se rodean.

8. **Device-code-value-concept (R5):** la expresión es `Device` y los componentes `specification.ofType(CodeableConcept)` y `version.ofType(string)`, que en R5 viven bajo `Device.conformsTo`. Nunca da valores (ronda adversarial, Codex 3 y Fable 1; verificado).
9. **Observation-code-value-date (R4 y R4B):** el componente `value.as(DateTime) | value.as(Period)` no da nada sobre un `valueDateTime`; el parámetro simple `Observation-value-date` usa `as dateTime`. Medido con fhirpath v1.16.6 y el modelo R4: `value.as(DateTime)` 0, `value.as(dateTime)` 1, **`value.ofType(DateTime)` 1** y `value is DateTime` falso. Son dos cosas: la observación a HL7 por el nombre de tipo, y una **inconsistencia de fhirpath** entre `ofType` y `as`/`is`, que según FHIRPath usan la misma prueba de tipo (Fable 1; anexo de fhirpath en el paso 2).
10. **Composition-section-code-text (R5):** además del componente special, la expresión es `Composition.section` y los componentes `section.code` y `section.text`, que leen las **subsecciones** del elemento (Fable 2).
6. **`%resource` en componentes (R4 y R4B):** `chromosome-variant-coordinate` y `referenceseqid-variant-coordinate` (MolecularSequence). HAPI los salta. Con `Document.Context().WithThis`, `%resource` sigue siendo la raíz del documento (`eval.Context.builtinVariable`), así que se pueden evaluar.
7. **Location.position** (R4 y R5): BackboneElement 0..1, con `latitude` y `longitude` decimales 1..1 y `altitude` 0..1, WGS84. No tiene invariantes de rango.

### 1.6 Decisiones de la revisión previa

| Pieza | Decisión | Por qué |
| --- | --- | --- |
| Correlación por `expression_root` de `server` | **Descartar** | Cirugía de textos, con el bug de un solo componente confirmado. Se toma la evaluación por elemento, ya prevista en DESIGN §5 |
| Lista de valores por componente y por elemento (HAPI) | **Tomar** | Es la semántica de tuplas de R5 §3.2.1.5.16, sin producto cartesiano |
| Componente vacío: sin entrada para ese elemento (HAPI) | **Tomar** | Una tupla sin un valor no puede coincidir con una búsqueda que da todos |
| Componente que no resuelve: el composite entero se salta | **Mejorar** | En `Unsupported`, con el motivo y la URL, no en silencio ni con un log |
| Componentes con `%resource` (HAPI los salta) | **Mejorar** | fhirpath los evalúa bien con el contexto del documento |
| `near` por la forma del valor (`server`) o por ruta escrita a mano (HAPI) | **Mejorar** | Una fila de la ADR-001 con su sección: `latitude` y `longitude` de `Location.position`, leídas como decimales exactos |
| `contains` y `section-text` (nadie los trata) | Por decidir (D3) | |

## 2. Plan

### 2.1 Alcance (ajustado tras la ronda adversarial, §3)

- **`composite`** (R4 §3.1.1.4.17, R5 §3.2.1.5.16):
  - Se evalúa la expresión del composite con el modelo, y sobre **cada elemento** resultante, cada `component.expression` como `%foco.select(<expresión del componente>)`, con el elemento en una variable (`WithVariable`) y las mismas opciones que `EvaluateWithOptions`: modelo, resolvedor y límites (§3, 1; decisión del usuario, §4). `select` evalúa su argumento con `$this` = el elemento, y `%resource` sigue siendo el recurso.
  - El tipo de cada componente sale de su `definition`, resuelta con `Definitions.SearchParameterByURL` como canónico: sin versión, por URL; con `|version`, solo si coincide (§3, 2). El valor se lee con **la misma regla de la ADR-001 que su tipo** (token, string, reference, date, number, quantity, uri): un composite no tiene reglas propias.
  - **Una entrada por elemento:** `Composite{Components [][]Value}`, en el orden de `SearchParameter.component`, que es el orden de los valores unidos con `$`. Cada componente guarda **la lista** de sus valores (un CodeableConcept con dos codings da dos tokens), sin producto cartesiano: la búsqueda pide un valor que coincida en cada componente del mismo elemento.
  - **Un componente vacío:** ese elemento no tiene entrada, sin advertencia. Es lo normal en `context-type-quantity` sobre un CodeableConcept (§1.4). Las advertencias de la regla del componente (p. ej. «quantity without value») se mantienen, con el `Code` del composite.
  - **Un valor cuyo tipo no admite la regla del componente** (DocumentReference-relationship, §1.5.2; Group-characteristic-value en R4, §1.5.3; Encounter-location-period en R5, §1.5.4): no entra en la tupla, con advertencia que nombra el índice del componente y el tipo del valor. Los valores compatibles del mismo componente sí entran (§3, 11). No se reordenan ni corrigen las definiciones.
  - **Un componente cuya `definition` no resuelve** (R5, §1.5.1), o cuyo tipo es `special` o `composite`: el composite entero va a `Unsupported`, con el motivo y la URL del componente, **desde `New`**, antes de extraer (§3, 12). No se infiere el tipo desde el elemento (principio 10).
  - **Error o límite de colección en un componente:** el composite no tiene entradas en ese recurso, con advertencia que nombra el índice y la expresión del componente (§3, 6).
  - **Los defectos que dejan un composite muerto** (§1.5.2, 8, 9 y 10) son pérdidas conocidas, cada una con su test.
- **`special`** (R4 §3.1.1.4.21, R5 §3.2.1.5.15): «unique to the parameter and described with the parameter». Cada uno es una fila de la ADR-001 o va a `Unsupported`.
  - **`near`:** `Coordinates{Latitude, Longitude decimal.Decimal}`, exactos y con su escala, desde `latitude` y `longitude` del elemento `Location.position`, por la ruta del elemento y no por el código del parámetro (§3, 13). Sin alguno de los dos, sin entrada y con advertencia. `altitude` no entra: la búsqueda `near` no la usa. Sin chequeo de rango: la especificación no lo pone (§1.5.7).
  - **`contains` y `section-text` (R5):** decisión D3.
  - **Los special sin expresión** (`_filter`, `_text`, `_content`, ...) siguen en `Unsupported` («SearchParameter without expression»), como hoy.
- **Diferencial con `server`** (§3, 7): `serverdump` agrega `ExpressionRoot` a cada valor y las coordenadas. (a) Los valores que `server` produce se comparan con prueba desde raw. (b) La regla de su JOIN (`search_builder_composite.go:61-69`) se aplica como regla verificada campo a campo, declarada como reconstrucción y no como oráculo, con cada clasificador mutado. Clases previstas: la raíz distinta con un solo elemento (el bug de §1.1), la raíz `""` compartida, `component.expression` ignorada y el componente que no resuelve.
- **Observaciones a HL7** (principio 10.4), redactadas en un anexo: los defectos de §1.5. **Issue para fhirpath**, redactado en otro: `ofType` frente a `as`/`is` (§1.5.9), y, si se reproducen en el paso 5 o 7, el límite de colección en navegación (§3, 6) y el costo de las uniones (§3, 10).
- **Fuera:** la capa de búsqueda (el parseo de `$`, distancias de `near`), los special sin expresión, la migración de `server`.

### 2.2 Contrato (borrador)

```go
// index.go
type Index struct { /* ... */ Composites map[string][]Composite; Coordinates map[string][]Coordinates }

type Composite struct {
    Components [][]Value // en el orden de SearchParameter.component; ninguno vacío
}

// Value es el valor de un componente; exactamente un campo no nil, el del tipo
// del SearchParameter del componente.
type Value struct {
    Token     *Token
    String    *String
    URI       *string
    Reference *Reference
    Date      *DateRange
    Number    *Number
    Quantity  *Quantity
}

type Coordinates struct {
    Latitude, Longitude decimal.Decimal // WGS84, con la escala del texto
}
```

- `SearchParameter` agrega `Version string`, para resolver canónicos versionados.
- Advertencias nuevas: «position without latitude or longitude»; «composite component N: value type T not supported for <tipo>»; «composite component N: evaluation error: ...».

### 2.3 Criterio de salida

1. **Oráculo:** el oráculo de los generados arma las tuplas desde los nodos de `gen` (qué hojas colocó bajo cada elemento repetido), sin evaluar la expresión del composite, y coincide con `Extract` en las tres versiones (§3, 4). Lo mismo para `near`.
2. **Ejemplos oficiales:** dorado actualizado. Todo composite cuyos parámetros simples (los de cada `definition`) tienen datos en un mismo elemento tiene entradas, o una pérdida conocida con su motivo en `expected-gaps.json`. La medición no usa el camino de producción (§3, 3).
3. **Diferencial:** `make check-server-diff` no deja diferencias `composite` ni `special` sin explicar.
4. **Mutaciones:** todas detectadas. `make check` y `make evidence` en verde. La ADR-001 tiene sus filas nuevas con su test.

### 2.4 Tests y fuentes

- **Casos a mano, con la sección citada:** Observation con un solo componente (el bug de `server`); dos componentes donde el código de uno y el valor del otro no deben correlacionar (el ejemplo de R5); un CodeableConcept con dos codings; un componente vacío; `value.ofType(Quantity) | value.ofType(Range)` con un Range; raíz de recurso completo (`code-value-quantity`); uniones con valores distintos; una colección con valores compatibles e incompatibles; anidamiento; un contained que la raíz no debe ver; duplicados; tres componentes; un componente con `%resource` (R4); un canónico con versión; el límite de colección en límite−1, límite y límite+1; cada defecto de §1.5 con su resultado documentado; `near` con y sin latitud, con enteros y con escala.
- **Datos:** ejemplos oficiales y generados. Si los generados no traen elementos con varios valores por componente, una sustitución agrega un segundo coding.
- **Metamórficos:** reordenar los elementos repetidos no cambia el multiconjunto de entradas; mover el valor de un componente a otro elemento rompe la tupla.
- **Mutaciones** (semánticas, §3, 8): valores perdidos de un componente, correlación entre elementos distintos, un componente vacío que no descarta, el orden de componentes cambiado, un componente que no resuelve aceptado, el tipo inferido del elemento, el componente sin modelo, `%resource` ligado al elemento, date sin la zona de la llamada, quantity sin forma canónica, la raíz que emite por un contained, la versión del canónico ignorada, `near` con float, cada clase del diferencial sin su prueba. En el oráculo: quitar un elemento entero, cambiar el foco, mezclar hermanos, suprimir una rama de una unión.

### 2.5 Excepciones a la regla 5 (ADR-001)

- `special` `near`: `Location.position`, `latitude` y `longitude`. Es la única forma de cumplir «described with the parameter».
- Si D3 indexa `contains` o `section-text`, sus filas.

### 2.6 Dependencias nuevas

Ninguna.

### 2.7 Riesgos

- **Los generados** pueden no tener composites con varios valores por componente, ni Location.position: se mide en el paso 7 y, si falta, sustitución.
- **El diferencial** depende de que `ExpressionRoot` sea visible desde `serverdump` sin modificar `server`.
- **El costo de las uniones en fhirpath** (§3, 10): `Observation | Observation.component` crece cuadrático con el número de componentes. Se mide en el paso 7.

### 2.8 Decisiones para el usuario

- **D1. Componente que no resuelve (R5, 11 composites):** (a) el composite entero en `Unsupported` (recomendado: sin la definición no se sabe cómo se busca el valor); (b) inferir el tipo desde el tipo del elemento con la tabla cruzada, con una ADR.
- **D2. Representación:** (a) lista de valores por componente y por elemento (recomendado, como HAPI); (b) las tuplas del producto cartesiano.
- **D3. `contains` y `section-text` (R5):** (a) a `Unsupported` con su motivo, y quedan para un incremento propio (recomendado: `contains` necesita leer GeoJSON y `section-text` texto de XHTML, sin ejemplos más que 1 y 4); (b) indexarlos ahora.

## 3. Ronda adversarial del plan (26-10-2026)

Codex (`codex:codex-rescue`, con escritura en `/private/tmp/claude-501/go-searchindex-004adv`) y Fable, en paralelo y sin mi razonamiento: el plan, la carta, el DESIGN, `adr001.go`, `extractor.go`, `index.go`, `definitions.go` y el texto de la especificación. Sus sondas están en sus copias.

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex 1, Fable 3 | Alta | `Document.Context()` nace sin modelo, resolvedor ni límites; sin modelo, `value.as(Quantity) \| value.as(Range)` da 0 | **Aceptado.** El contexto de cada componente se configura igual que `EvaluateWithOptions`: `SetModel`, `SetResolver` y `SetLimit` (`maxCollectionSize`, `maxDepth`). Test de equivalencia y mutación «componente sin modelo». La sonda de §1.4 ya ponía `SetModel` |
| 2 | Codex 2 | Alta | `component.definition` es `canonical` y puede traer `\|version`; `SearchParameterByURL` busca el texto literal | **Aceptado en parte.** En los tres packages núcleo ninguna lleva versión (medido); aplica a IG cargadas con `LoadPackages`. Se resuelve el canónico: sin versión, por URL; con versión, solo si coincide con la del SearchParameter, que `Definitions` pasa a conservar. Tests con versión que coincide, que no coincide y ausente |
| 3 | Codex 3, Fable 1 y 2 | Alta | «Vacío sin advertencia» calla composites muertos por defectos de definición: Device-code-value-concept (R5), code-value-date (R4, R4B), las subsecciones de section-code-text (R5). §1.4 es circular | **Aceptado.** Los tres van a §1.5 (8 a 10) y al anexo de HL7, cada uno con un test que documenta la pérdida. §1.4 se vuelve a medir de forma independiente: los elementos con datos según los parámetros simples de cada `definition`. Criterio 2 nuevo: todo composite cuyos parámetros simples tienen datos en el mismo elemento tiene entradas o una pérdida conocida con su motivo |
| 4 | Codex 4 | Alta | El oráculo de los generados selecciona con la misma expresión y biblioteca que producción | **Aceptado.** El oráculo arma las tuplas esperadas desde los nodos de `gen`: qué hojas colocó bajo cada elemento repetido, sin evaluar la expresión del composite. Mutaciones: quitar un elemento entero, cambiar el foco, mezclar hermanos y suprimir una rama de una unión |
| 5 | Codex 5 | Media | Faltan escenarios: raíz de recurso completo (4/4/5 composites), uniones (4/4/4), colecciones heterogéneas, anidamiento, contained, duplicados, tres componentes | **Aceptado.** Van a §2.4. Un valor incompatible no anula los compatibles del mismo componente |
| 6 | Codex 6 | Media | Falta atomicidad ante errores y límites; navegación directa con límite 2 dio 3 valores | **Aceptado.** Si un componente da error o supera el límite, el composite no tiene entradas en ese recurso, con advertencia que nombra el índice y la expresión del componente. Tests en límite−1, límite y límite+1. La diferencia entre navegación y `select` se reproduce en el paso 5; si es de fhirpath, se reporta |
| 7 | Codex 7, Fable 5 | Media | El diferencial reconstruye una consulta de `server` que no ejecuta | **Aceptado.** Se separa: (a) comparación de los valores que `server` sí produce (`ExpressionRoot` por valor), con prueba desde raw; (b) la regla del JOIN (`search_builder_composite.go:61-69`) como regla verificada campo a campo, con cada clasificador mutado. Se declara como reconstrucción, no como oráculo. La semántica de los casos a mano se contrasta con `CompositeExtractor` de HAPI |
| 8 | Codex 8 | Media | Para la búsqueda ∃a∈A ∃b∈B, lista y producto cartesiano son equivalentes: la mutación «cartesiano» solo prueba la representación | **Aceptado.** Las mutaciones son semánticas: valores perdidos, cruces entre elementos, orden de componentes. Duplicados: como en los parámetros simples, se conservan; el metamórfico compara multiconjuntos |
| 9 | Codex 9, Fable 7 | Baja | Son 10 composites, no 11 | **Aceptado.** Corregido en §1.5; el inventario lo genera un test |
| 10 | Fable 4 | Media | La unión `Observation \| Observation.component` crece cuadrático (6.000 componentes: 14 s; `combo-code` con 20.000: 4 min) | **Aceptado como riesgo** (§2.7). Es de fhirpath y ya afecta a los simples. Se reproduce en el paso 7 y, si se confirma, se redacta el issue; no se rodea. La evaluación por elemento del plan es barata (20.000 elementos: 73 ms) |
| 11 | Fable 6 | Media | Un valor de tipo incompatible en un componente (Group R4 con Quantity) mandaría el composite a `Unsupported`, aunque sus CodeableConcept se indexan | **Aceptado.** `Unsupported` queda solo para lo que la definición nunca puede producir (componente sin definición o de tipo special). Un valor incompatible deja ese elemento sin tupla, con advertencia que nombra el índice del componente y el tipo del valor |
| 12 | Fable 7 | Media | D1 deja los defectos invisibles hasta la primera extracción | **Aceptado.** `New` revisa los componentes de todos los composites y registra en `Unsupported` los que no se pueden resolver, antes de extraer |
| 13 | Fable 8 | Baja | La fila de `near` no debe depender del código `near` | **Aceptado.** Se aplica por la ruta del elemento (`Location.position`), no por el código; su test verifica las ElementDefinition en las tres versiones |
| 14 | Fable 9 y 10 | Baja | Mutaciones de `%resource` ligado al elemento, date sin `loc`, quantity sin canónica, raíz que emite por un contained; `_filter` doble en R4B y R5 | **Aceptado.** Las mutaciones van a §2.4; la deduplicación por `Code` se confirma con un test |

**Decisiones D1 a D3:** los dos revisores coinciden con las recomendaciones (Fable explícitamente; Codex no las objeta).

## 4. Decisiones del usuario (26-10-2026: las tres recomendadas)

El usuario aprobó el plan ajustado tras la ronda adversarial, con D1 (a), D2 (a) y D3 (a) de §2.8.

**Paso 5 (26-10-2026): cómo evaluar cada componente.** fhirpath v1.16.6 no tiene API pública para evaluar con las opciones sobre un elemento como foco: `Document.Context()` nace sin modelo ni límites, y el adaptador del modelo que usa `EvaluateWithOptions` (`newModelAdapter`, con el mapeo de tipos System a FHIR de `declaredType`) no está exportado. Con `SetModel` directo no es equivalente en general. Una sonda sobre `value.as(Quantity) | value.as(Range)`, `value.ofType(dateTime)`, `%resource...` y un integer dio lo mismo con `%foco.select(...)` que con la evaluación completa. **El usuario eligió `select` sobre una variable.** Queda opcional un issue de mejora para fhirpath (una opción `WithFocus`).

## 5. Registro de implementación (pasos 5 y 6, 26-10-2026)

### 5.1 Producción y tests

- `definitions`: `SearchParameter.Version`, `AllSearchParameters` y canonicals con `|version` (datos regenerados con `make gendefs`).
- `index.go`: `Composite`, `Value` y `Coordinates`. `composite.go`: la revisión de los componentes en `New` (D1) y la extracción por elemento, atómica, con `%searchindexFocus.select(...)` (§4). `near` es una fila de la ADR-001 (`adr001.go`, por la ruta `Location.position`).
- Tests:
  - casos a mano: `composite_special_test.go`;
  - el oráculo de los generados: `generated_composite_test.go`, con `(E)[i].select(componente)` y la tabla de los parámetros simples;
  - el alcance en los ejemplos, criterio 2: `TestCompositeReach`, con los motivos de `compositeLosses`;
  - los metamórficos: `TestCompositeMetamorphic`, §5.3.
- Dorados regenerados. Los gaps de `section-text` y `contains` (D3) están en `expected-gaps.json`.

### 5.2 Diferencial con `server` (§2.1, criterio 3)

`serverdump` agrega el `ExpressionRoot` de cada valor y las coordenadas (`CoordinatesValue`), sin tocar `server`. `diff_server_composite_test.go` reconstruye la regla del JOIN (`search_builder_composite.go:61-69`): por cada raíz, las filas de cada componente; hay grupo si todos los componentes tienen filas con esa raíz. Es una reconstrucción declarada, no un oráculo.

Cada diferencia cae en una clase verificada campo a campo. Los casos a mano de cada clase, uno positivo y negativos que la rozan, están en `TestDiffCompositeClasses` y `TestDiffCoordinatesClasses`.

| Clase | Verificación |
| --- | --- |
| Valor de `server` que el parámetro simple propio no tiene, o propio que el de `server` no tiene | Lo explica la comparación del parámetro simple del componente sobre el mismo recurso (p. ej. el Range como cantidad 0, el token sin system ni code) |
| `component.expression` ignorada | Un valor propio que ni el parámetro simple propio tiene: el componente lee otro elemento que su definition (R5 `Device-specification-version`: `conformsTo.version` frente a `Device.version.value`) |
| Raíz `b` frente a `b[k]` | Los valores de la entrada están bajo `b` en un componente y bajo `b[k]` en otro. Es el bug del DESIGN §7, que también ocurre con varios elementos cuando un componente tiene un solo resultado |
| Raíces de bases distintas | Ninguna base de raíz tiene valores de la entrada en todos los componentes (MolecularSequence: `referenceSeq` frente a `variant`) |
| Índice que cuenta resultados | Bajo la misma base, cada componente tiene índices contiguos desde 0 y no todos la misma cantidad. **Confirma lo que §1.1 dejaba sin probar:** con `value.ofType(CodeableConcept)`, el k-ésimo resultado no es el elemento k, y el JOIN empareja valores de elementos distintos |
| Raíz `""` compartida | El grupo de raíz `""` no está contenido en ninguna entrada propia: junta valores de elementos distintos (combo) |
| Pérdida conocida | Solo sin entradas propias, y la URL está en `compositeLosses`, cuyo motivo mide `TestCompositeReach`. Medido: relationship, code-value-date y code-value-string (R4, R4B) |
| Componente sin definición o `special` | El composite está en `Unsupported`. Sin definición, `server` descarta el componente (`registry.go:928-931`); con un componente `special`, une `sp_token`, donde no hay filas de ese parámetro (`search_builder_composite.go:140-141`) |

`near` no tiene diferencias con `server` en ninguna versión. `make check-server-diff` no deja diferencias sin explicar. Las cuentas por clase tienen su dorado en `testdata/server-diff-classes.json`, que solo agregó clases: las anteriores no cambiaron.

### 5.3 Hallazgos de los pasos 5 y 6

- **El límite de colección de fhirpath no se aplica en la navegación** (v1.16.6), solo dentro de funciones como `where` y `select`. Es una pérdida conocida, con su test en `TestCompositeCollectionLimit`, y el issue queda por redactar (anexo).
- **La unión de FHIRPath elimina los elementos iguales por `=`** (FHIRPath §6.5), conforme a la especificación. En R4 Observation-decimal, los componentes `1.0`, `1.00` y `1.0` son iguales por `=`, y `Observation | Observation.component` deja solo el primero. Cuál escala sobrevive depende del orden, y la precisión decide el rango de la búsqueda. **Observación a HL7** (anexo): las expresiones combo deduplican elementos que difieren en precisión. `TestCompositeMetamorphic` compara esos composites sin la escala.
- **Metamórficos** (§2.4):
  - invertir todos los arreglos no cambia el multiconjunto de entradas, en todos los ejemplos de las tres versiones;
  - en una Observation, intercambiar los `value[x]` de dos componentes equivale a intercambiar sus `code`, y en la mayoría de los casos mueve una tupla.

  Las cifras están en el log del test.

### 5.4 Mutaciones (paso 7, 26-10-2026)

Son 32 mutaciones, C1 a C41, en `scripts/mutations.py`:

- **Producción, C1 a C16:** valores perdidos de un componente, componentes evaluados sobre otro elemento, componente vacío conservado, orden de componentes, componente sin definición tomado como token, tipo inferido del valor, componente sin modelo, `%resource` ligado al elemento, fecha sin la zona de la llamada, cantidad sin forma canónica, contained visto por la raíz, versión del canonical ignorada, `near` por float, error de un componente que deja entradas, `near` por la forma del valor y la revisión solo al extraer.
- **El oráculo de los generados, C20 a C23:** quitar un elemento, foco fijo, mezclar hermanos, solo la primera rama de una unión.
- **Cada clase del diferencial sin su prueba, C30 a C41.**

En la primera corrida (`docs/evidence/2026-10-26-1140-mutations.md`), C9 y C10 no se detectaron: ningún test extraía un composite con zona ni con canonicalizador. Se agregó `TestCompositeCallOptions`, que compara el valor de cada componente con el del parámetro simple de su definition, extraído con las mismas opciones. Con él, las dos quedan detectadas (`docs/evidence/2026-10-26-1157-mutations.md`). El caso negativo «a shared-root group inside a searchindex tuple» de `TestDiffCompositeClasses` se agregó antes de la corrida: sin él, ningún test distinguía la mutación C33.

### 5.5 Pendiente

- **Costo, medido el 26-10-2026 con carga entre 10 y 14:**
  - `check-packages` tarda 149 s y usa 1,02 GB de RSS (antes del 004, 117 s). Los tests nuevos son `TestCompositeMetamorphic` (10,5 s) y `TestCompositeReach` (4,4 s).
  - El metamórfico se limitó a los tipos con algún composite o special, que en R4 son 4.759 de 5.309 ejemplos, y corre las tres versiones en paralelo: 4 s y 1,07 GB, frente a 7,7 s y 540 MB en serie. Como el pico de `check-packages` ya era 1,02 GB, el paralelo casi no lo sube.
  - Falta volver a medir `check-packages` completo con el cambio.
- **Anexos redactados** (A y B), sin publicar: esperan la decisión del usuario.
- El paso 7: las mutaciones de §2.4 en `scripts/mutations.py`, incluidas las de cada clase del diferencial.
- El paso 8: code review con dos modelos.

## Anexo A. Issues de `gofhir/fhirpath`: [#241](https://github.com/gofhir/fhirpath/issues/241), [#242](https://github.com/gofhir/fhirpath/issues/242) y [#243](https://github.com/gofhir/fhirpath/issues/243)

Publicados el 28-10-2026, con la aprobación del usuario, como tres issues porque son tres defectos independientes: #241 es el punto 1 (`as`/`is` frente a `ofType`), #242 el punto 2 (`WithMaxCollectionSize`) y #243 el punto 3 (unión cuadrática, que enlaza #240). Antes se buscaron duplicados y no había. Los tres se reprodujeron el mismo día en v1.16.6 y en `main` (2e1f2b1). Los tiempos de #243 se volvieron a medir, con carga promedio de 12. Lo que sigue es el borrador original.

**Actualización 03-11-2026:** #241 se cerró sin cambio de código. fhirpath sigue a fhirpath.js 5.2.0 y al validador de HL7 6.10.2, que dan vacío en `value.as(DateTime)` sobre un dateTime en R4 y R5; lo registra en [#259](https://github.com/gofhir/fhirpath/issues/259) y en su `CONFORMANCE.md`. La pérdida conocida de `Observation-code-value-date` en R4 y R4B queda como decisión de fhirpath, no como defecto por corregir. `ofType()` sí conserva el valor (fhirpath#258), pero la expresión de la especificación usa `as()`.

**Título:** `ofType()` and `as`/`is` disagree on a FHIR type name; `MaxCollectionSize` is not enforced on navigation

**Cuerpo:**

> fhirpath v1.16.6, with the R4 model (`r4.FHIRPathModel()`).
>
> **1. `ofType(DateTime)` matches a `dateTime` value, `as(DateTime)` and `is DateTime` do not.** On `{"resourceType":"Observation","status":"final","code":{"text":"x"},"valueDateTime":"2016-12-30"}`:
>
> | Expression | Result |
> | --- | --- |
> | `Observation.value.ofType(DateTime)` | 1 value |
> | `Observation.value.as(DateTime)` | 0 values |
> | `Observation.value is DateTime` | `false` |
> | `Observation.value.as(dateTime)` | 1 value |
>
> FHIRPath N1 §6.3 defines `is`, `as` and `ofType()` on the same type test ("`ofType(type)`: returns a collection that contains all items in the input collection that are of the given type or a subclass thereof"; `as`: "If the left operand is a collection with a single item and the second operand is an identifier, this operator returns the value of the left operand if it is of the type specified"). Whatever `DateTime` resolves to (the FHIR primitive `dateTime` or `System.DateTime`), the three should agree. The R4 and R4B SearchParameter `Observation-code-value-date` uses `value.as(DateTime)` in a component, so the disagreement decides whether that composite indexes anything.
>
> **2. `WithMaxCollectionSize` is enforced inside functions, not on navigation.** With `WithMaxCollectionSize(2)`, `Observation.component.code` over three components returns 3 values without error, while `Observation.component.where(true).code` fails with the limit error. A limit meant to bound memory and work should apply to every collection the evaluator builds, or the documentation should say it only bounds function results.
>
> **3. A union is quadratic in the size of its result.** `Observation | Observation.component` over an Observation with n components: n=500, 34 ms; 1,000, 147 ms; 2,000, 576 ms; 4,000, 2.1 s. `Observation.component` alone stays at 1 ms. `Collection.Union` (`types/collection.go:113-124`) checks every item against the result with `Contains`, a linear scan with `Equal`, so it does n² comparisons; `Distinct` does the same. The deduplication the specification requires (§6.5) can bucket items by a hash consistent with `Equal` (for example the canonical JSON of an object and the normalized value of a primitive) and compare with `Equal` only within a bucket. Every R4 and R5 combo SearchParameter (`Observation | Observation.component`) pays this cost on each indexed Observation.
>
> Proposed fix: (1) route `as` and `is` through the same type resolution as `ofType`; (2) check the size where navigation appends to the output collection; (3) deduplicate with buckets keyed by a hash consistent with `Equal`.

Reproducido el 26-10-2026 con una sonda sobre fhirpath v1.16.6 y el modelo R4: los cuatro resultados de la tabla, y con `WithMaxCollectionSize(2)`, `Observation.component.code` da 3 valores sin error, mientras `where(true).code` y `select(code)` fallan con «collection size 3 exceeds maximum allowed 2».

El punto 3 (ronda adversarial, Fable 4) se reprodujo el mismo día con otra sonda; los tiempos se tomaron con carga promedio 17 y valen por la tendencia: duplicar n multiplica el tiempo por cerca de 4. Antes de publicar, el usuario decide si va como un issue o como tres.

## Anexo B. Observaciones a HL7 (sin publicar)

Para el comité FHIR-I o como Jira de `jira.hl7.org`, si el usuario lo aprueba. Cada punto está medido en los packages núcleo (§1.5) y tiene su test:

1. **R5:** 18 componentes de 10 composites apuntan a SearchParameters que no existen en `hl7.fhir.r5.core` 5.0.0 (§1.5.1; `TestCompositeUnsupportedAtNew`).
2. **DocumentReference-relationship (R4, R4B, R5):** las `definition` de los componentes están intercambiadas: `code` apunta a `DocumentReference-relatesto` y `target` a `DocumentReference-relation` (§1.5.2).
3. **Group-characteristic-value (R4):** el componente `value` no filtra por tipo y su definición sí. R4B lo corrigió (§1.5.3).
4. **Encounter-location-period (R5):** el componente reference es `location.reference`, un string (§1.5.4).
5. **Composition-section-code-text (R5):** un componente es de tipo special (`section-text`), y los componentes `section.code` y `section.text` leen las subsecciones del elemento `Composition.section` (§1.5.5 y §1.5.10).
6. **Device-code-value-concept (R5):** los componentes `specification` y `version` están bajo `Device.conformsTo` en R5, así que el composite no da valores (§1.5.8).
7. **Observation-code-value-date (R4, R4B):** el componente usa `value.as(DateTime)` y el parámetro simple `as dateTime` (§1.5.9).
8. **Las expresiones combo** (`Observation | Observation.component`) deduplican con la unión de FHIRPath (§6.5, por `=`): dos componentes iguales salvo por la precisión de un decimal (`1.0` y `1.00`) quedan en uno, y cuál sobrevive depende del orden. La precisión define el rango de la búsqueda de `quantity` (§3.1.1.4.11), así que el resultado de una búsqueda depende del orden de los componentes (§5.3).

## Anexo C. Issue de `gofhir/fhirpath`: [#240](https://github.com/gofhir/fhirpath/issues/240)

Publicado el 28-10-2026, con la aprobación del usuario. Antes se buscaron duplicados: #118 (cerrado) corrigió la comparación por bytes, y este issue es lo que quedó pendiente de esa corrección. Se reproduce en v1.16.6 y en `main` (2e1f2b1), también sin modelo.

**Título:** Equality of objects compares date/time children as text, so `|` keeps duplicates that N1 says are equal

- **Versión:** gofhir/fhirpath v1.16.6.
- **Especificación:** FHIRPath N1 §6.1.1 (`=`): «For complex types, equality requires all child properties to be equal, recursively». Para DateTime y Time, los segundos y los milisegundos son una sola precisión, y los valores con zona se comparan como instantes. §6.5.1 (`|`): la unión elimina los duplicados con `=`.
- **Reproducción** (con el modelo R4 de gofhir/models; R4B y R5 dan lo mismo):

  ```
  Observation.component = [{"valueDateTime":"2020-01-01T10:00:00Z"},
                           {"valueDateTime":"2020-01-01T12:00:00+02:00"},
                           {"valueDateTime":"2020-01-01T10:00:00.000Z"}]
  @2020-01-01T10:00:00Z = @2020-01-01T12:00:00+02:00          → true   (correcto)
  Observation.component[0].value = Observation.component[1].value → true   (correcto)
  Observation.component[0] = Observation.component[1]          → false  (esperado: true)
  (Observation.component | Observation.component).count()      → 3      (esperado: 1)
  ```

  Lo mismo con `Z` contra `+00:00`, y con `10:00:00` contra `10:00:00.000`.
- **Causa probable:** `ObjectValue.Equal` (`types/object.go:660`) llama a `equalJSON` (`types/json_equivalent.go:515`). Esa función compara los hijos como JSON: los números como decimales y las cadenas como texto decodificado, sin el tipo del hijo. Un dateTime es una cadena en JSON, así que dos instantes iguales escritos distinto quedan desiguales.
- **Propuesta:** comparar cada hijo primitivo con el `=` de su tipo, con el tipo que da el modelo para ese elemento. Si no hay modelo, mantener la comparación de hoy.
- **En searchindex:** los tres pares quedan como pérdida conocida en `unionLosses` (`union_equality_test.go`), con un test que falla cuando fhirpath los corrija. No se rodea.

## 6. Code review

### 6.1 Ronda 1 (26-10-2026)

Codex (`codex:codex-rescue`, con escritura en `/private/tmp/claude-501/go-searchindex-004r1-codex`) y Fable (en `…-004r1-fable`), en paralelo, sobre el diff sin commit. Sus sondas quedaron en sus copias (`review_round1_test.go`, los mutantes de Fable en `.mut/`).

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| R1-1 | Codex 1, Fable 1 | Media-alta | `classCompExpression` acepta cualquier valor que solo tiene searchindex. Con un token inventado en cada componente, el diferencial queda sin diferencias sin explicar | **Confirmado** (sonda de Codex; mutante d de Fable) |
| R1-2 | Codex 3, Fable 2 | Media | La pérdida conocida se acepta por URL: sin tuplas en un recurso solo con Quantity, pasan `TestCompositeReach` y el diferencial | **Confirmado** |
| R1-3 | Codex 2 | Media | Raíz `""` e índice corrido se infieren de la forma de las raíces de `server`: borrar la única tupla o cruzar dos tuplas propias pasa | **Confirmado** |
| R1-4 | Codex 4, Fable 3 | Media | El oráculo de los generados evalúa `(E)[i].select(c)` con fhirpath, no desde los nodos de `gen` como aceptó §3, 4, y la desviación no quedó registrada | **Confirmado.** El usuario eligió exigir la ubicación desde `gen` (§6.2) |
| R1-5 | Fable 4 | Baja | C2 rota todos los componentes a la vez y no prueba correlación | Se agrega C42: desplazar un solo componente |
| R1-6 | Fable 5 | Baja | Un error de un componente descarta las advertencias ya acumuladas, y `TestCompositeCollectionLimit` lo fija | Se vuelcan las advertencias acumuladas antes de salir, con test |
| R1-7 | Fable 6 | Baja | `TestCompositeUnsupportedAtNew` solo exige `want ⊆ got` | Se comparan los conjuntos |
| R1-8 | Fable 7 y 8 | Baja | Costo de `TestCompositeReach` y de los special sin fila; `types_`, `Sscanf`, `hasBase` | Se corrige el estilo; el costo se mide al cerrar |

### 6.2 Correcciones de la ronda 1

- **R1-1 a R1-3, una causa:** el diferencial no sabía de qué elemento sale cada valor. Se agrega la evaluación directa por elemento, como en los parámetros simples: por cada elemento `i` de la expresión del composite, `(E)[i].select(componente)` con fhirpath, leída con un lector mínimo por tipo, independiente de la ADR-001. Con ella:
  - cada entrada propia tiene que coincidir con la tupla de su elemento;
  - las clases de raíz se prueban con la identidad del elemento;
  - la pérdida conocida y la clase de expresión se prueban por valor, no por URL.
- **R1-4, decisión del usuario del 26-10-2026:** el oráculo mantiene la selección con fhirpath. Además exige que la ubicación de cada valor objeto tenga como prefijo la del elemento `i` según las hojas de `gen`, y que cada hoja de `gen` bajo ese elemento, en el camino que lee el componente, aparezca en la tupla. Un defecto compartido de fhirpath en la selección queda visible por las hojas.

### 6.3 Lo implementado en la ronda 1

- **La evaluación directa** está en `composite_raw_test.go`:
  - `rawElementTuples` evalúa `(E)[i].select(componente)` por elemento;
  - `rawValueKeys` es un lector mínimo por tipo, escrito desde `datatypes.html` y no desde la ADR-001.
- **`checkElements`** (`diff_server_composite_test.go`) exige dos cosas: que cada tupla propia salga de un elemento, y que cada elemento con valores legibles en todos sus componentes tenga la suya. Lo usan el diferencial y `TestCompositeReach`.
- **Clases del diferencial:**
  - La clase de pérdida conocida por URL desaparece del diferencial. Su lugar lo toma `classCompDefinitionRows`, con evidencia por valor: un grupo de `server` con un valor que `component.expression` no lee en ningún elemento.
  - La clase de raíz `""` se acepta solo si ningún elemento tiene juntos los valores del grupo.
  - Un grupo de `server` que está en un elemento y no es tupla propia queda sin explicar.
- **`TestCompositeReach`** corre `checkElements` en cada ejemplo. `compositeLosses` queda solo como motivo de que no haya entradas, y la evaluación directa prueba por ejemplo que ningún elemento tenía una tupla legible.
- **Casos a mano** (`TestDiffCompositeClasses`), ahora con recursos reales y el índice de `Extract`. Entre los negativos están las sondas de Codex: tupla borrada, valor inventado, tuplas cruzadas, tupla entera inventada. El positivo de la clase de expresión es R5 `Device-specification-version`, y el de las filas de la definition, R4 `code-value-string` con `CodeableConcept.text`.
- **El oráculo de los generados (R1-4):**
  - Los caminos que lee cada componente salen de su expresión sin evaluarla (`componentPaths`: elemento y tipo de `as`, `ofType` o `as T`), con el tipo declarado de `gen.TypeOf` para un filtro sobre un elemento que no es choice.
  - No se controlan las ramas con `%resource`, las que tienen otras funciones ni `value.as(DateTime)` (`selectionLosses`, §1.5.9).
  - `TestCompositeOracleSeesSharedNavigation` (la sonda de Codex) rompe la navegación de `value[x]` en el modelo, compartido por los dos lados, y el oráculo la delata. `TestLocationsUnder` cubre la ubicación por elemento.
- **R1-6, R1-7 y R1-8:**
  - `composite.go` conserva las advertencias acumuladas cuando un componente falla, y `TestCompositeCollectionLimit` lo exige;
  - `TestCompositeUnsupportedAtNew` compara conjuntos;
  - `compTypes`, `strconv.Atoi` y `slices.Contains`.
- **Mutaciones:**
  - C33 y C34 se reescriben para las clases nuevas;
  - se agregan C42 (un solo componente sobre el elemento siguiente, R1-5) a C51;
  - C44 y C51 quedaron sin detectar en la primera corrida, y se agregaron el caso «an invented tuple» y `TestLocationsUnder`;
  - C46 y C49 no compilaban, y se corrigieron.
- **Diferencial:** sin diferencias sin explicar, y el dorado de clases regenerado. La clase de expresión queda solo en R5 (`Device-specification-version`), como en la línea base de Fable.
- **Costo de `make check-packages`:** 168 s y 1,11 GB de RSS, con carga 26. `TestCompositeReach` tarda 8,5 s con la evaluación directa.
- **Mutaciones completas tras la ronda 1** (`docs/evidence/2026-10-26-2321-mutations.md`): todas detectadas salvo tres que ya no se aplicaban. E3, Y5 y T19 apuntaban al código de `extractor.go` que el 004 reorganizó en el `valueSink` común. Se adaptaron y quedaron detectadas (`docs/evidence/2026-10-27-0145-mutations.md`).

### 6.4 Ronda 2 (27-10-2026)

Codex y Fable, con el diff desde la ronda 1 (`004r2.diff`) en `/private/tmp/claude-501/go-searchindex-004r2-{codex,fable}`.

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| R2-1 | Codex 1 | Media | `checkElements` exigía solo los valores que el parámetro simple también tiene: borrar la tupla de R5 `Device-specification-version`, cuyo `version` lee otro camino que su definition, pasaba sin clase | **Confirmado** por la sonda. El elemento es completo si la lectura directa da valores en todos sus componentes; el parámetro simple solo dice qué valores tiene que tener la tupla. Caso «a deleted tuple only component.expression reads» |
| R2-2 | Codex 2 | Media | `inElement` saltaba los tokens sin system ni code: una tupla inventada con `Token{Text}` pasaba como `classCompExpression` | **Confirmado.** La prueba de origen usa una clave aparte (`originEntries`, `textKey`) con el texto del token (display, `CodeableConcept.text` o `Identifier.type.text`), que la lectura directa tiene que encontrar en el elemento. La proyección que se compara con `server` no cambia. Casos «an invented text-only tuple» (negativo) y «a text-only token from its element» (positivo) |
| R2-3 | Codex 3 | Media | El control por hojas solo recorría los elementos que fhirpath seleccionó: un defecto compartido que pierde `Observation.component` entero dejaba las dos tuplas vacías | **Confirmado.** `missedElements` deriva de las hojas de `gen` los elementos que la expresión del composite selecciona, leída sin evaluarla (`expectedElements`; una rama con funciones no se controla), y exige que fhirpath los seleccione si tienen una hoja que algún componente lee. `TestCompositeOracleSeesMissingElement` |

| R2-4 | Fable 1 | Media | Lo mismo que R2-1, con el mismo arreglo verificado en su copia | **Confirmado**, corregido con R2-1 |
| R2-5 | Fable 2 | Baja | El clasificador aceptaba una tupla duplicada o con un componente vacío (sondas P2 y P3) | **Confirmado.** `checkElements` exige a lo sumo una tupla por elemento legible. La tupla con componente vacío ya la rechaza la regla del elemento sin su tupla, así que no se agregó un control propio (su mutación quedaba sin detectar por redundante). Casos «a duplicated tuple» y «a tuple with an empty component» |
| R2-6 | Fable 3 | Baja | Un token vacío que cruza elementos saltaba la prueba de origen (P4) | **Confirmado**, cubierto por R2-2: la clave de origen de un token vacío es `x|`, que la lectura directa nunca produce. Caso «an empty token crossing elements» |
| R2-7 | Fable 4 | Baja | `locationsUnder` no tenía test para la rama de objetos (mutante O2) | **Confirmado.** `TestLocationsUnder` agrega el `valueQuantity` del elemento vecino |
| R2-8 | Fable 5 | Baja | Un comentario decía «ok» donde la función devuelve `error`; low y high con criterios distintos en `rawValueKeys` | Corregidos |

- **Mutaciones nuevas** C52 a C55, todas detectadas (`docs/evidence/2026-10-27-0155-mutations.md`), y C57 (sin la cuenta de tuplas) y C58 (objeto fuera de su elemento, el O2 de Fable).
- **Verificación:** las tres sondas de Codex pasan contra el repo. `TestGeneratedResources`, `TestCompositeReach` y el diferencial están en verde, y el dorado de clases no cambió.
- **Mutaciones completas tras la ronda 2** (`docs/evidence/2026-10-27-0206-mutations.md`): C44 y C52 quedaron sin detectar, porque la cuenta de tuplas de R2-5 enmascaraba la prueba de origen. Se agregó el caso «a twin tuple replaced by an invented one»: dos elementos iguales cubiertos por una misma tupla, con la segunda reemplazada por una inventada solo de texto, donde solo el origen la delata. Con él, las dos quedan detectadas (`docs/evidence/2026-10-27-0434-mutations.md`).

### 6.5 Ronda 3 (27-10-2026): no converge

Codex y Fable, con el diff desde la ronda 2 (`004r3.diff`) en `/private/tmp/claude-501/go-searchindex-004r3-{codex,fable}`. Las sondas de Codex (tag `reviewround3`) se corrieron contra el repo y reproducen sus cuatro hallazgos.

| # | Revisor | Sev. | Hallazgo | Estado |
| --- | --- | --- | --- | --- |
| R3-1 | Codex 1 | Media | Una tupla con un componente vacío pasa si el valor del componente no está en el parámetro simple (R5 `Device-specification-version`): con `want` vacío, `covers` da verdadero | Confirmado por la sonda |
| R3-2 | Codex 2 | Media | La clave de origen de un token sin claves toma `Display` si existe e ignora `Text`, así que un `Text` inventado pasa | Confirmado por la sonda |
| R3-3 | Codex 3 | Media | Falsa alarma del oráculo: la unión `Observation \| Observation.component` elimina dos componentes iguales (R5 §3.2.1.5.16 no lo cambia; FHIRPath, `\|` sin duplicados; anexo B), y `missedElements` exige las dos ubicaciones | Confirmado por la sonda; los generados de hoy no lo producen |
| R3-4 | Codex 4, Fable R3-3 | Baja | Falsa alarma del lector directo con un Period que solo tiene `end` | Confirmado por las dos sondas |
| R3-5 | Fable R3-1 | Baja | `rawValueKeys` da clave de texto aunque el coding, el concepto o el Identifier tengan otra clave; producción solo hace token sin claves cuando no hay nada más | Arreglo verificado en la copia de Fable |
| R3-6 | Fable R3-2 | Baja | `want` no exige los tokens sin claves de la lectura directa | Arreglo verificado en la copia de Fable |

Ninguno es de producción: todos están en el clasificador del diferencial, en el lector directo o en el oráculo. Fable no deja hallazgos medios. Por el tope de la skill (3 rondas), se consulta al usuario.

## 7. Rediseño de la verificación de composites (27-10-2026, decisión del usuario)

Tras la ronda 3, el usuario pidió la estrategia que escale y siga la especificación, y aprobó esta. Vuelve al paso 2 de la skill: este plan pasa por una ronda adversarial antes de implementarse. **Producción no cambia.**

### 7.1 Diagnóstico

Las tres rondas encontraron huecos en el mismo lugar: el diferencial y el alcance prueban que cada tupla propia es correcta **infiriendo** con reglas que se acumulan:

- la intersección con el parámetro simple (`want`, `covers`);
- las claves de origen de los textos (`originEntries`, `textKey`);
- la cuenta de tuplas por elemento;
- un segundo lector de valores por tipo (`rawValueKeys`), escrito a mano, que diverge de la ADR-001: el Period solo con `end` (R3-4), los textos junto a otras claves (R3-5) y los tokens sin claves (R3-6).

Cada regla aproxima la igualdad y cada ronda encuentra su borde (R3-1, R3-2). Tampoco escala: un tipo nuevo o una forma nueva de valor pide otro caso en el lector y otra regla en el clasificador. La otra pieza que falla (R3-3) es del oráculo de los generados, que no modela la unión de FHIRPath.

### 7.2 Lo que dice la especificación

R4 §3.1.1.4.17 y R5 §3.2.1.5.16: un composite es, por cada elemento que da su expresión, la tupla de sus componentes. Cada componente se evalúa con `component.expression` sobre ese elemento, y se lee con el tipo de `component.definition`. El composite no tiene reglas de valores propias. Hay tres piezas, y cada una se prueba con su propia referencia:

| Pieza | Qué la prueba | Independiente de producción |
| --- | --- | --- |
| 1. Selección: qué elementos da la expresión y qué valores da cada componente en cada elemento | El oráculo de los generados, con las hojas de `gen` (§6.2, R1-4; R2-3), más la unión de FHIRPath (§7.3, R3-3). Las ramas que no controla quedan en `TestCompositeSelectionCoverage` (§7.7, P7-2) | Sí, en las ramas controladas: las ubicaciones salen de `gen` |
| 2. Lectura de cada valor con el tipo de la definition | En los generados, la tabla del oráculo simple (`lv.expected`) aplicada a lo que da `select`; como apoyo, los oráculos y diferenciales de los parámetros simples (001 a 003), que no pasan por `select` (§7.7, P7-2) | Sí: ya está probado con mutaciones |
| 3. Composición: una tupla por elemento con todos sus componentes, exacta | **Nuevo:** la relación de composición (§7.3) en los ejemplos oficiales, en el diferencial y en el alcance; y en los generados, la igualdad exacta que ya existe | Es una relación metamórfica: compara dos caminos de producción (§7.5) |

### 7.3 Cambios

**A. La relación de composición, en vez de la lectura directa.** Por recurso y composite:

- Para cada elemento `i` de la expresión del composite (fhirpath con el modelo, como hoy) y cada componente `c`, los valores esperados son los que da `Extract` con un parámetro **simple** sintético:
  - del tipo de la `component.definition`, resuelta en el test;
  - con la expresión `(E)[i].select(c.expression)`;
  - la misma base, la misma zona, el mismo `QuantityCanonicalizer` y el mismo modelo.
- La tupla esperada de `i` existe si todos sus componentes tienen valores. El índice del composite tiene que ser **igual como multiconjunto** a las tuplas esperadas, comparando cada `Value` completo (`keyOfComposite`: token con `Text` y `Display`, intervalo de fecha, cantidad canónica, referencia parseada). No se usan claves de proyección, intersecciones, orígenes ni cuentas.
- **Implementación:**
  - Una `Definitions` de test que solo tiene los parámetros sintéticos. `AllSearchParameters` va vacío, así que `New` no revisa composites.
  - Un `Extractor` por `(URL del composite, n.º de elementos)`, en caché por versión, con un mismo parámetro por cada `(i, c)`.
  - El costo se mide antes y después (`TestCompositeReach`, `make check-server-diff`) y se registra.
- **Se borra:**
  - `composite_raw_test.go` (`rawValueKeys`, `textKey`, `rawDateStart`, `rawElementTuples`);
  - `checkElements`, `originEntries`, `inElement`, `keylessToken`, `covers` en su uso de `want`, y la cuenta de tuplas.
- **Lo usan:**
  - `compareComposite`, que primero exige la igualdad y, si falla, deja la diferencia sin explicar;
  - `TestCompositeReach`, igual que hoy con `checkElements`. `compositeLosses` queda solo como motivo de un composite vacío cuyos componentes tienen datos en el parámetro simple de su definition.

**B. El diferencial con `server` solo explica las filas de `server`.**

- Con lo propio ya probado exacto, la evidencia de cada clase sale de los valores esperados por elemento y componente de A, proyectados con `compositeValueKey` (la proyección que `server` puede tener). Esos valores incluyen los elementos incompletos, para `classCompDefinitionRows`.
- Las clases y sus pruebas no cambian: `RootShared` (ningún elemento tiene juntos los valores del grupo), `RootIndex`, `RootSingle`, `RootDiffer`, `DefinitionRows` (un valor que `component.expression` no lee en ningún elemento), `SimpleServer`, `SimpleOwn` y `Expression`.
- Un grupo de `server` que coincide con un elemento y no es tupla propia sigue sin explicación.
- El dorado de clases no debería cambiar. Si cambia, se revisa caso por caso.

**C. La unión de FHIRPath en el control de elementos (R3-3).**

- `missedElements` agrupa los elementos esperados (de las hojas de `gen`) en clases de igualdad según FHIRPath `=` (N1 §6.1.1). Dos elementos son iguales si tienen las mismas hojas relativas y cada par de hojas es igual:
  - un decimal, por valor (sin ceros finales);
  - una fecha, una fecha-hora o una hora, con la misma precisión y el mismo instante (precisiones distintas dan vacío, que no es igual);
  - lo demás, por texto exacto.
- Una expresión con unión (`|`) exige que fhirpath seleccione al menos un elemento de cada clase, el que sea: cuál sobrevive depende del orden (anexo B).
- Una expresión sin unión sigue exigiendo cada ubicación: la navegación no deduplica.
- La tabla de igualdad es la del FHIRPath normativo. Si fhirpath deduplica algo que esa tabla no iguala, o al revés, es un defecto de la librería, y se reporta.

### 7.4 Tests y mutaciones

- **`TestDiffCompositeClasses`:**
  - Se mantienen los casos negativos de corrupción del índice: `fabricate`, `invent`, `inventKeyless`, `cross`, `duplicate`, `emptyComponent`, `emptyToken`, `replaceTwin`, y las sondas de las rondas 1 a 3.
  - Se agregan las sondas de la ronda 3: R3-1, la tupla de Device con un componente vacío; R3-2, un `Text` inventado junto a un `Display`; R3-4, un Period solo con `end`, como positivo.
  - Se agrega un cambio de un solo campo que no se proyecta (`Text`, `Display`, el fin del intervalo de fecha, el canónico de una cantidad), que la igualdad exacta tiene que delatar.
- **Oráculo:**
  - `TestCompositeOracleUnionDedup`: la sonda de Codex R3-3 como positivo, y su variante sin unión como negativo.
  - Un caso con `1.0` y `1.00`, que son iguales.
  - Un caso con fechas de precisión distinta, que no son iguales.
- **Mutaciones:**
  - Se retiran las que apuntan a código borrado: C44, C45, C46, C47, C52, C53, C55 y C57.
  - Se reescriben C33 y C34 sobre la evidencia nueva.
  - Se agregan:
    - la relación con el elemento fijo en 0;
    - la comparación por conjunto en vez de multiconjunto;
    - la clave de la tupla sin `Text`;
    - el componente sintético con el tipo del valor y no de la definition;
    - la igualdad de la unión por texto (1.0 ≠ 1.00);
    - la igualdad de la unión que agrupa todo.
  - Todas las mutaciones de producción del 004 (C1 a C16, C42 y C43) tienen que seguir detectadas. Corrida completa antes de la ronda 4.

### 7.5 Riesgos y lo que no se cubre

- **La relación de composición compara producción consigo misma** (dos caminos: `%foco.select(c)` contra `(E)[i].select(c)` como parámetro simple). No ve:
  - Un defecto de la lectura de valores compartido por los dos caminos. Lo ven los oráculos y diferenciales de los parámetros simples.
  - Un defecto de fhirpath en la selección, compartido por los dos caminos. Lo ve el oráculo de los generados con las hojas de `gen`, no los ejemplos oficiales.

  Esto es deliberado: la skill prohíbe que el esperado salga de correr el código propio. Aquí el esperado no prueba la lectura, que tiene su propia referencia, sino la composición, que es una relación de la especificación. El oráculo de los generados sigue siendo independiente, con las hojas de `gen` y la tabla del oráculo simple.
- **Lo que pierden los ejemplos oficiales:** hoy la lectura directa prueba con un lector independiente que el valor sale del elemento. Con A, eso lo prueba solo `gen`. Los ejemplos oficiales quedan para la composición y para `server`.
- **El costo:** un `Extract` sintético por composite y recurso. Se mide.

### 7.6 Criterio de salida del rediseño

- `make check`, `make check-packages` y `make check-server-diff` en verde, y el dorado de clases sin cambios o con cada cambio explicado.
- Las sondas de las rondas 1 a 3 (las de Codex y Fable que quedan aplicables) fallan como negativos o pasan como positivos, según corresponda.
- Mutaciones completas, todas detectadas.
- La ronda 4 de code review converge, con Codex y Fable.

### 7.7 Ronda adversarial del §7 (27-10-2026)

Codex (`…-004p7-codex`, sondas en `.review-plan7/`) y Fable (`…-004p7-fable`), en paralelo, solo con el plan, la carta y las rutas. La primera corrida de los dos se cortó por una caída de red; Codex se relanzó desde cero.

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| P7-1 | Fable 3 | Alta | Con las `Definitions` sintéticas, una expresión `(E)[i].select(c)` que no compila va a `Unsupported`, y un error de evaluación a una advertencia: el esperado queda vacío y un composite sin tuplas pasa. Además `New` rechaza una versión FHIR distinta | **Aceptado.** La relación exige `Unsupported()` vacío en el extractor sintético, ninguna advertencia de error de evaluación, la versión real en las definiciones sintéticas, y por versión un piso de tuplas esperadas igual a la cuenta de composites del dorado |
| P7-2 | Codex 1, Fable 2 | Media | §7.2 y §7.5 exageran la independencia de la selección: `%resource`, ramas con funciones o variables, `selectionLosses`, uniones con filtro de tipo (`expectedElements` da `ok=false`), y en R4 y R4B los composites de MolecularSequence no se controlan. La lectura bajo `select` la prueba el oráculo de los generados (`lv.expected`), no los oráculos simples, que no pasan por `select` | **Aceptado.** Se corrige la tabla del §7.2: la lectura bajo `select` la prueba `lv.expected`, y los oráculos simples son apoyo. Nuevo `TestCompositeSelectionCoverage`: por versión y rama, qué componentes y expresiones el oráculo no controla, con su motivo, en un dorado escrito a mano. Una rama nueva sin control falla. Cada pérdida conocida (`value.as(DateTime)`) tiene un control de retiro: falla cuando fhirpath la corrige |
| P7-3 | Codex 2 | Media | «Al menos uno por clase» prueba presencia, no ausencia de duplicados: si fhirpath no deduplica, producción y el oráculo dan las dos tuplas y pasa | **Aceptado.** El oráculo exige **exactamente un** elemento seleccionado por clase en una unión, y ninguno fuera de las clases esperadas. Mutaciones: unión que no deduplica, unión que deduplica de más |
| P7-4 | Fable 5, Codex 3 | Media | La tabla de igualdad del §7.3 C no sigue N1 §6.1.1. Segundos y milisegundos son una sola precisión. Un mismo instante con otra zona es igual. Hay comparaciones que dan `false`, no vacío (`@2012 = @2013-01`). Faltan textos, orden de claves y de arreglos, extensiones de primitivos y la conversión de Quantity (FHIR §fhirpath, «using»). Fable midió que fhirpath compara los hijos de un objeto como texto (`ObjectValue.Equal`, `equalJSON`): no deduplica `10:00:00Z` con `12:00:00+02:00`, ni `Z` con `+00:00`, ni segundos con milisegundos | **Aceptado.** La tabla pasa a ser la igualdad tipada, recursiva y de tres valores de N1 §6.1.1, con los tipos de las hojas de `gen`. Solo `true` deduplica. Se agrega `TestUnionEquality`, un conjunto a mano que compara la cuenta de la unión de fhirpath con la tabla en los dos sentidos. Lo que difiera se verifica contra la especificación y, si es de fhirpath, se redacta el issue para el usuario (sin workaround: el caso queda como pérdida conocida con test). La conversión de unidades de Quantity se resuelve al implementar, con la sección citada |
| P7-5 | Codex 4 | Media | `shiftedIndex` solo mira la forma de los índices de `server`. Con las cantidades invertidas (3 en el índice 0 y 1 en el 1), la clase `RootIndex` lo acepta sin diferencia sin explicar | **Confirmado** por la sonda de Codex (`server-probe.log`). La clase exige que cada fila de `server` con raíz `b[k]` tenga el valor que está en la posición `k` de la lista aplanada de resultados del componente: los valores sintéticos por elemento, concatenados en el orden de los elementos (la huella de `extractValues`, §1.1) |
| P7-6 | Codex 5, Fable 1d | Baja | La igualdad «de `Value` completo» no lo es. `valueEntry` toma la primera variante no nula, y la clave de una cantidad Range omite `Value`. El mutante `q.Value = q.Low.Value` en un Range violó `index.go` y pasó todo | **Aceptado.** Una validación de forma antes de comparar: exactamente una variante por `Value`, y los invariantes de `index.go` (en un Range, `Value` y `Comparator` vacíos). Se aplica también al oráculo simple de quantity, porque el mismo mutante sobre el parámetro simple tiene el mismo hueco. Mutación nueva |
| P7-7 | Fable 1 | Baja | La relación no ve las advertencias (C43), la atomicidad (C14), ni el salto de un elemento `typeUnresolved` (`composite.go:115`), que ningún ejemplo ejercita | **Aceptado.** §7.5 los nombra con su cobertura: el oráculo de los generados para las advertencias, los casos a mano para la atomicidad, y un caso a mano nuevo con el modelo que no resuelve el tipo del elemento |
| P7-8 | Codex 6, Fable 6 | Baja | Costo: evaluar `E` una vez por elemento es cuadrático, la caché por cuenta de elementos crece, y el `CacheSize` por defecto es de 4096 por extractor. Fable propone un helper en `export_test.go` que llame a `x.value`, en lugar de las `Definitions` sintéticas | **Aceptado el costo:** un benchmark con 1, 10, 100 y 1000 elementos (tiempo, asignaciones, tamaño de la caché), con la cota de crecimiento registrada, y `CacheSize` igual a n×c. **Rechazado el helper:** las `Definitions` sintéticas pasan por `Extract`, la API pública, el mismo camino de los parámetros simples, y no exponen nada interno. El helper acopla el test a `x.value` y a `x.opts`. Si el benchmark muestra un costo injustificado, se reconsidera |
| P7-9 | Fable 4 | Baja | Proyecciones: un token sin claves se proyecta a `t||`, y un Period solo con `end`, a `d|0001-…`, lo que puede mover el dorado de clases | **Aceptado como nota** en §7.3 B. Un cambio del dorado por esa causa se revisa y se registra |

### 7.8 Implementación (27-10-2026)

- **La relación** (`composite_relation_test.go`):
  - `syntheticDefs` toma las definiciones de la versión real con solo los parámetros sintéticos.
  - `composition.results` cuenta los resultados con `(expr).count()` (un parámetro number sintético, con las mismas opciones de producción). Luego extrae `(expr)[k].select(s)` por resultado y selección, con un extractor en caché por expresión, cantidad y selecciones, y `CacheSize` igual a la cantidad de parámetros.
  - `elementValues` y `resultValues` se construyen sobre esa función.
  - Una expresión sintética que no compila o no evalúa es un error (P7-1, `TestCompositionRelationFailsLoudly`).
  - `checkComposition` valida la forma de cada `Value` (P7-6) y compara con `multisetDiff`.
- **Lo que se borró:** `composite_raw_test.go`, `checkElements`, `originEntries`, `entriesBy` y `textKey`.
- **El diferencial** exige la relación antes de clasificar, y toma la evidencia de los valores de la relación proyectados.
- **`RootIndex` (P7-5):** `server` numera la colección de la expresión de la **definition** (`extractValues`, `extractor.go:476-490`), no los elementos. La primera versión de la corrección contaba elementos, y dejó 13 diferencias sin explicar en R5 `context-type-value`: la definition de `context-type` es una unión sobre todos los recursos, y la unión elimina los Coding iguales, así que `server` numeró 4 códigos distintos para 6 elementos. La evidencia final es `resultValues`: la fila `b[k]` tiene los valores del `k`-ésimo resultado de la definition, leídos con la misma relación. Con eso el diferencial no deja diferencias sin explicar, y el dorado de clases no cambió.
- **El piso (P7-1):**
  - `TestOfficialExamples` registra ahora también los composites y los special en el dorado de los ejemplos; el diff solo agrega entradas.
  - `DocumentReference-relationship` pasa a `expected-gaps.json` en las tres versiones, con el motivo del §1.5.2.
  - `TestCompositeReach` exige que las tuplas de la relación por URL sean las del dorado.
- **La unión (P7-3, P7-4):**
  - `union_equality_test.go` contiene la tabla de N1 §6.1.1 (`leafEqual`, `elementsEqual`, `subtree`) y `TestUnionEquality`, con 14 pares.
  - fhirpath difiere de la tabla en tres: el mismo instante con otra zona, `Z` contra `+00:00`, y segundos contra milisegundos. Verificado: el `=` entre los primitivos sueltos da `true`, y entre los objetos da `false`. Es un defecto de fhirpath, redactado en el anexo C y registrado como pérdida conocida en `unionLosses`.
  - `missedElements` exige exactamente un elemento por clase en una unión, y ningún elemento seleccionado fuera de los esperados (`TestCompositeOracleUnionDedup`, con la sonda R3-3).
- **La cobertura (P7-2):** `TestCompositeSelectionCoverage` y `testdata/composite-selection-coverage.json`, con 7 entradas:
  - R4 y R4B: MolecularSequence (`%resource`) y `value.as(DateTime)`;
  - R5: los dos composites de Ingredient, con filtro de tipo en la expresión del composite.

  El control de retiro de `value.as(DateTime)` es el caso «known loss: code-value-date» de `composite_special_test.go`.
- **P7-6:** `valueShapeProblem`. `quantityKeyOf` marca un Range con `Value` o `Comparator`, y eso también endurece el oráculo simple de quantity.
- **P7-7:** `TestCompositeUnresolvedElement`, con un modelo que no tipa `Observation.component`.
- **P7-8:** `BenchmarkCompositionRelation`, en un M4 Pro:

  | Elementos | Tiempo por llamada | Memoria por llamada |
  | --- | --- | --- |
  | 1 | 0,64 ms | 0,2 MB |
  | 10 | 0,30 ms | 0,18 MB |
  | 100 | 3,1 ms | 2 MB |
  | 1000 | 41 ms | 49 MB |

  El crecimiento medido es casi lineal en tiempo y algo más que lineal en memoria. Cota aceptada: 1000 elementos por debajo de 100 ms.
- **Costo de las suites:**
  - `TestCompositeReach`: 6,7 s, antes 8,5 s.
  - `make check-packages`: 141 s y 1,12 GB de RSS, antes 168 s y 1,11 GB.
  - `make check-server-diff`: 122 s y 0,85 GB.
- **Mutaciones:**
  - Se retiran C44, C45, C47, C52, C53, C55 y C57, cuyo código ya no existe. C46 se mantiene, porque `inElement` sigue en la evidencia de las clases.
  - Se agregan C59 a C76.
  - `ORACLES` suma `TestCompositionRelation` y `TestUnionEquality`.
  - Primera corrida (`docs/evidence/2026-10-27-1009-mutations.md`): cinco sin detectar. C59, C62, C70 y C72 quedaron desfasadas con el refactor (no aplicaban o no compilaban) y se actualizaron. C32 (índice sin contigüidad) la enmascaraba la comprobación de valores de P7-5; el caso «a gap with values of the results» (un código repetido, valores de los resultados y un hueco en la numeración) la detecta.
  - Segunda corrida, completa y con 2 workers: [`docs/evidence/2026-10-27-2305-mutations.md`](../evidence/2026-10-27-2305-mutations.md), todas detectadas.

### 7.9 Ronda 4 de code review (28-10-2026): no converge

Codex y Fable, con el diff desde la ronda 3 (`004r4.diff`) en `/private/tmp/claude-501/go-searchindex-004r4-{codex,fable}`. Las tres sondas (`review_round4_test.go` de Codex y `probe_r4_fable_test.go` de Fable) fallan en la copia, y se verificaron corriéndolas.

| # | Revisor | Sev. | Hallazgo | Estado |
| --- | --- | --- | --- | --- |
| R4-1 | Codex 1 | Media | `RootSingle` explicaba por la forma de las raíces, sin valores: invertir las cantidades entre `b[0]` y `b[1]` pasaba | Corregido |
| R4-2 | Codex 2 | Media | `shiftedRows` comparaba por contención: mover un valor a otra raíz que ya lo tenía pasaba | Corregido |
| R4-3 | Fable 1 | Media | Una pérdida conocida de searchindex (R4 y R4B `code-value-date`, §1.5.9) se clasificaba como `DefinitionRows`, «server bug» | Corregido |
| R4-4 | Fable, baja | Baja | `RootSingle` no exigía un solo resultado | Lo cubre la corrección de R4-1 |
| R4-5 | Fable, baja | Baja | `TestCompositionRelation` y `TestDiffCompositeClasses` no tienen casos R4B | Pendiente; los diferenciales y oráculos corren las tres versiones |

**Correcciones:**
- **R4-1 y R4-2: `explainedRows`.** Reemplaza a `shiftedRows`, y la usan `RootSingle` y `RootIndex`. Bajo la base `b`, las filas de cada componente son exactamente las de una de las dos numeraciones de `server`:
  - `extractValues` (`extractor.go:477-490`): con un resultado de la definition, la raíz `b`; con más, `b[k]` con los valores del resultado `k`;
  - `extractWithArrayTracking` (`extractor.go:298-351`): `b[i]` con los valores del elemento `i`.

  Cada raíz se compara por igualdad, y cada resultado o elemento con valores tiene su raíz. `shiftedIndex` ya no exige contigüidad: la completitud de `explainedRows` es la regla exacta, y la contigüidad rechazaba un hueco legítimo (un resultado con valores que `server` no tiene en ninguna raíz). Por eso se retira C32.
- **R4-3: `knownLossClass`.** Un grupo que `component.expression` no lee, en una URL con «known loss» en `compositeLosses`, recibe la clase de la pérdida con su motivo. La relación lee con el mismo fhirpath que producción, así que no puede distinguir por sí sola una pérdida de selección; el motivo verificado está en `compositeLosses` (`TestCompositeReach`). Las URL con expresión más estrecha («narrower») siguen en `DefinitionRows`.
- **El dorado de clases:** solo se movieron cuentas de `DefinitionRows` a las dos pérdidas conocidas (§1.5.2 y §1.5.9), en las tres versiones, sin cambios en el total.
- **Casos nuevos en `TestDiffCompositeClasses`:** «a single-result root» y su versión invertida, «a counting index with a value in two results» y «a value moved to a root that has it», y «a known loss of searchindex». Con el clasificador anterior fallan las dos sondas de Codex.
- **Mutaciones:**
  - Se actualiza C30, y C70 pasa a ser «explained rows by containment».
  - Se agregan C77 (raíz faltante), C78 (`RootSingle` sin valores), C79 (`explainedRows` sin comprobar), C80 (pérdida conocida como «server bug») y C81 (cualquier motivo de `compositeLosses` como pérdida).
  - Cada una se probó a mano contra `TestDiffCompositeClasses`.
- **Mutaciones completas** con 2 workers: [`docs/evidence/2026-10-28-0410-mutations.md`](../evidence/2026-10-28-0410-mutations.md), 418 mutaciones, todas detectadas. Después cambiaron solo comentarios y los motivos que citan los issues (#240, #241, #242); las anclas de las mutaciones siguen aplicando, y `make check` y `make check-server-diff` están en verde, con la clave de la pérdida conocida actualizada en el dorado de clases.

### 7.10 Ronda 5 de code review (28-10-2026): no converge

Codex (el primer intento falló porque el modelo estaba sin capacidad, y se relanzó) y Fable, con `004r5.diff` en `/private/tmp/claude-501/go-searchindex-004r5-{codex,fable}`. Las sondas de los dos fallan en sus copias, y se verificaron corriéndolas.

| # | Revisor | Sev. | Hallazgo | Estado |
| --- | --- | --- | --- | --- |
| R5-1 | Codex 1, Fable F2 | Media | `explainedRows` acepta cualquiera de las dos numeraciones de `server`. `server` ejecuta una sola, que elige `needsPerElementEvaluation` (`extractor.go:146-200`): por elemento si la expresión cruza un arreglo de la StructureDefinition y tiene filtro de tipo (`.ofType(`, ` as `, `.where(`, `.value`); si no, por resultado. Mover la cantidad del tercer elemento a `component[1]` pasa como `RootIndex`. Los casos «an index that counts results» y «a counting index with a value in two results» numeran por resultado una cantidad que `server` numera por elemento | Confirmado (`TestProbeR5WrongNumbering`) |
| R5-2 | Codex 2, Fable F1 | Media | `knownLossClass` no exige que la correlación del grupo sea la que `server` escribe: cruzar las raíces de dos `relatesTo` pasa como la pérdida del §1.5.2 | Confirmado (`TestProbeR5KnownLossCrossedRoots`, `TestProbeR5KnownLossHidesSharedRoot`) |
| R5-3 | Fable, estilo | Baja | `rootIndex.ReplaceAllString(g.root, "")` se calcula tres veces | Corregido (`base`) |

**Severidad.** Fable califica R5-1 y R5-2 como bajos porque `server` no escribe esas filas en los volcados reales. Se dejan como medios: el clasificador explica con un patrón (dos numeraciones posibles) y no con la regla que la referencia ejecuta, que es lo que la carta §10 exige, y acepta corrupciones que una regresión de `server` o del volcado podría producir.

**Corrección** (aprobada por el usuario el 28-10-2026; cambia la herramienta del lado de `server`):
1. `tools/serverdump` registra, por línea, los parámetros que `server` evalúa por elemento. Usa el registro de `server` y una copia literal de `needsPerElementEvaluation`, `findArrayPathInExpression`, `extractBaseFHIRPath` y `hasTypeFiltering`, que no son exportadas, con las líneas citadas. `server` está congelado.
2. `explainedRows` prevé solo esa numeración.
3. `knownLossClass` exige además que la base del grupo cumpla `explainedRows`, y que el grupo no esté en la raíz `""` con más de un elemento.
4. Los casos de numeración por resultado pasan al mecanismo real: `context-type-value`, con una definition que es una unión que deduplica.

**Implementación:**
- **El volcado.** `tools/serverdump` escribe `perElement` (`path`, `base` y `sub`) en `raw` de cada parámetro que `server` evalúa elemento por elemento. Usa una copia literal de la regla de `server` (`extractor.go:146-148` y 170-435), incluido `buildSubExpression`: la previsión por elemento evalúa `(path)[i].select(sub)`, que es lo que `server` evalúa en el elemento `i`. En los volcados de R4 hay 167 combinaciones de recurso y parámetro con `perElement`. La regla depende de la primera rama de la unión: en R4, `context` se evalúa por elemento en CapabilityStatement y por resultado en CodeSystem.
- **`explainedRows`.** Recibe una sola previsión por componente, la de la numeración que `server` ejecutó.
- **La pérdida conocida.** Si la URL tiene una pérdida conocida y el grupo no está en las raíces que `server` escribe, ninguna clase lo explica: queda como problema, en vez de caer en `DefinitionRows`. La condición de la raíz `""` compartida se retiró, porque `explainedRows` ya la cubre: con más de un resultado prevé `b[k]`.
- **Los casos.**
  - Los casos a mano declaran la numeración que `server` ejecuta, con un control que falla si cambia la expresión R4 de `component-value-quantity`.
  - Los casos de índice que cuenta resultados usan los mecanismos reales: `component-code` sin código en un elemento, y R4 CodeSystem `context-type-value`, con la unión que elimina los Coding iguales.
  - Se agregan las sondas de la ronda 5: «a quantity numbered by result where server numbers elements», «the known loss with crossed roots» y «the known loss in a root shared by two elements».
  - Tres casos de la ronda 4 se rehicieron porque, con la numeración real, sus filas formaban las tuplas correctas y no había nada que explicar.
- **Mutaciones.** C79 tiene nueva ancla. Se agregan C82 (el volcado sin `perElement`) y C83 (la pérdida conocida con cualquier correlación). C30, C70, C77–C83 se probaron a mano contra `TestDiffCompositeClasses`, y todas fallan.
- **Verificación.** `make check` en verde. `make check-server-diff` en verde, en 149 s y con 0,85 GB, y el dorado de clases no cambia.
- **Mutaciones completas** (2 workers): 420, todas detectadas (`docs/evidence/2026-10-28-1602-mutations.md`).

### 7.11 Ronda 6 de code review (28-10-2026): no converge

Copias en `/private/tmp/claude-501/go-searchindex-004r6-{codex,fable}`, con el diff contra la ronda 5 (582 líneas). Los dos revisores compararon línea a línea la copia de la regla de `server` en `tools/serverdump` con `extractor.go:146-148` y 170-435, y no encontraron diferencias. Las sondas de los tres hallazgos se corrieron en su copia, y fallan como dicen los revisores.

| Id | Revisor | Severidad | Hallazgo |
| --- | --- | --- | --- |
| R6-1 | Codex | media | La previsión por resultado arma las raíces con la base que lee de las mismas filas que valida. `server` la calcula con `extractBasePath(usedExpr)` (`extractor.go:477-490` y 522-579); `usedExpr` es la expresión de `evaluateWithWorkaround`, que reescribe `as` a `ofType` ante un error de singleton (1278-1304). Si se cambian `relatesTo[0/1]` por `bogus[0/1]`, o se agregan grupos duplicados bajo `bogus`, el resultado sigue siendo la pérdida conocida. Lo mismo vale para RootSingle y RootIndex. |
| R6-2 | Fable | media | `shiftedIndex`, que exige cuentas distintas de raíces entre componentes, quedó redundante con la previsión exacta, y además rechaza filas que `server` escribe. Ejemplo: Observation con `[A,1]`, `[sin código,2]` y `[C,sin cantidad]`. Allí `component-code` se numera por resultado y la cantidad por elemento, las cuentas son iguales (2 y 2), y el grupo `component[1]` = (C,2) queda UNEXPLAINED. |
| R6-3 | Fable | media | Es el mismo defecto de R5-1, pero en el clasificador de parámetros simples (`diff_server_test.go:457` y 1255, `perElementTrigger`). La clase «per-element evaluation loses them», y también `unionLoss`, se asignan por el patrón de filtro de tipo, aunque el volcado ya trae `raw.perElement`. En R4 son 45 líneas, en 31 pares recurso/parámetro. Por ejemplo, en `Observation-eye-color.json` `code` es `{text}`: `server` lo evalúa por resultado y pierde el CodeableConcept que solo trae texto en `extractToken`. |

Bajos: nada ata el `perElement` declarado a mano en los casos con el del volcado real, y `PerElement` merece un tipo con nombre.

**Corrección propuesta (pendiente de aprobación):**
1. **R6-1.** `tools/serverdump` registra, en `raw`, la base que calcula `server` para la rama por resultado. Para eso copia literalmente `extractBasePath`, `isSingletonError` y `transformAsToOfType`, y la calcula sobre la expresión que `server` usó: la original, o la transformada si la original falla con un error de singleton. La previsión arma las raíces con esa base, y no con la de las filas. Las raíces bajo otra base quedan sin explicar.
2. **R6-2.** Se borra `shiftedIndex` de RootIndex y se agrega el caso de la sonda.
3. **R6-3.** `perElementTrigger` se reemplaza por `raw.PerElement != nil` y se borra. Se regenera el dorado de clases y cada línea que quede sin clase se explica con una regla de `server` verificada. Al menos una es la pérdida del CodeableConcept que solo trae texto en `extractToken`; si no hay regla, queda sin explicar.
4. Mutaciones para cada corrección, mutaciones completas y ronda 7.

### 7.12 Rediseño del diferencial: la especificación como vara, no un modelo de `server` (propuesto 28-10-2026)

**Por qué.** El objetivo de la librería (DESIGN §1) es calcular desde un recurso FHIR los valores de búsqueda de cada `SearchParameter`, con la semántica de la especificación, para que `server` la adopte y borre `internal/storage/index/extractor.go`. El diferencial contra `server` sirve para dos cosas:
- encontrar bugs de searchindex;
- documentar qué cambia para `server` al adoptarla (DESIGN §7).

Ninguna de las dos exige reproducir **por qué** falla `server`. Las rondas 4 a 6 sí lo exigieron. Clasificaban cada grupo de `server` según su mecanismo: numeración por resultado o por elemento, base de la raíz, reescritura de `as` a `ofType`. Para eso se fueron copiando funciones privadas de `server` en `tools/serverdump`: seis en la ronda 5, y otras tres propuestas para R6-1. Cada ronda encontró otro mecanismo que el clasificador adivinaba (R5-1, R5-2, R6-1, R6-2, R6-3). Ese camino termina en un modelo fiel de los defectos de un servidor congelado, que se va a borrar. El usuario lo señaló el 28-10-2026: «¿estamos apuntando a una solución definitiva o copiando los vicios del otro server?», «no olvidemos cuál es el objetivo de esta librería».

**Principio.** Una diferencia se clasifica comparando cada lado con la especificación, nunca con un modelo del mecanismo de `server`. Del lado de searchindex, la vara es la relación de composición (§7.3 A), que se exige antes de comparar y es exacta contra la especificación. Del lado de `server`, la evidencia son sus valores: sus filas y la evaluación `raw` de su fhirpath. Por qué falla `server` es diagnóstico: queda en la prosa del §1.1 y de DESIGN §7, no en el código del clasificador.

**Cambios.**
1. **`tools/serverdump`.** Se borra `perElement` y las seis funciones copiadas de `server`. `raw` queda como estaba antes de la ronda 5.
2. **Composite: grupos de `server` que no son tuplas de searchindex.**
   - **Problema (bug candidato de searchindex):** los valores del grupo están juntos en un elemento según la especificación (`inElement`) y el grupo no es una tupla de searchindex. Es como hoy.
   - **`DefinitionRows` (sin cambio):** un valor del grupo que `component.expression` no lee en ningún elemento.
   - **Pérdida conocida:** la URL tiene un motivo `known loss` en `compositeLosses` y los valores del grupo que la especificación lee en algún elemento están todos en el mismo elemento, en cualquier componente: las definitions intercambiadas (§1.5.2) cambian de componente los valores, no de elemento. Si no se cumple, el grupo queda sin explicar (R5-2), y la condición ya no depende de las raíces de `server`.
   - **Nueva clase, «tupla cruzada»:** cada valor lo lee su componente en algún elemento, pero ningún elemento tiene juntos los valores del grupo. Reemplaza a RootIndex (grupos) y RootShared. La evidencia son los valores del grupo de `server` contra los elementos de la especificación.
3. **Composite: tuplas de searchindex que `server` no tiene.** Se pide la tupla exacta de la relación, con cada valor de cada componente presente en las filas simples de `server` (`all`, como hoy). Nueva clase, «tupla que el JOIN no encuentra»: `server` indexa los valores y no los junta. Reemplaza a RootSingle, RootIndex (entradas) y RootDiffer.
4. **Se borran** `predicted`, `explainedRows`, `sameRows`, `shiftedIndex`, `bareAndIndexed`, `rootsOf`, `entryBases` y `rootsDiffer`, si quedan sin uso. Las raíces de `server` solo se usan para formar sus grupos (`joinRows`), que es lo que ve su JOIN.
5. **Parámetros simples (R6-3).**
   - «per-element evaluation loses them» pasa a llamarse «fhirpath yields values (raw) and the Extractor writes none», sin `perElementTrigger`.
   - `classUnion` pasa a «the Extractor writes fewer values than its fhirpath yields (raw)», sin el patrón `" | "` ni `perElementTrigger`.
   - La evidencia sigue siendo `allFromRaw` / `fromRaw`: cada valor propio de la clase sale de `raw`.
6. **Dorado de clases.** Se regenera. Las cuentas cambian solo por la fusión de clases; los totales por versión no cambian. Se revisa el diff.
7. **Tests y mutaciones.**
   - Los casos de `TestDiffCompositeClasses` pasan a las clases nuevas. Se conservan las sondas de las rondas 4 a 6 que son falsos verdes: raíces invertidas, valor movido, cruces y raíces inventadas. Ahora tienen que caer en problema por valores, no por raíces.
   - Se borran las mutaciones del mecanismo de raíces: C30, C70, C77–C79, C82 y C83.
   - Se agregan mutaciones de las clases nuevas: tupla cruzada sin exigir que ningún elemento la tenga; pérdida conocida sin exigir el elemento común; tupla no encontrada sin exigir los valores en `all`.
   - Después, mutaciones completas.

**Lo que se pierde.** El diferencial ya no distingue por qué `server` cruza o pierde una tupla (raíz `""`, índice que cuenta resultados, raíz `b` frente a `b[k]`). Esa información queda en la prosa.

**Riesgos que debe atacar la ronda adversarial.**
- **Un defecto común.** Si searchindex y `server` fallan igual, la diferencia desaparece. La relación de composición no depende de `server`, pero comparte fhirpath con producción. La cubren el diferencial de los parámetros simples (otra extracción y otro fhirpath, con el `raw` de `server`), el dorado y los veredictos de HL7.
- **Un bug propio que pasa por defecto de `server`.** Una tupla de `server` en un solo elemento que searchindex no tiene sigue siendo un problema. Una tupla propia que `server` no tiene se clasifica solo si la relación ya la probó exacta.
- **La pérdida conocida.** La condición de elemento común tiene que rechazar las sondas de R5-2 y R6-1 sin mirar raíces.

**Criterio de salida.**
- `make check`, `make check-server-diff` y las mutaciones completas en verde.
- El dorado de clases revisado.
- Ninguna función de `server` copiada en el repo.
- Ronda de code review con Codex y Fable sin hallazgos medios o mayores.

#### 7.12.1 Ronda adversarial del §7.12 (28-10-2026)

Revisaron Codex y Fable, cada uno en su copia de la ronda 6, sin el razonamiento del plan. Todas las sondas se corrieron en sus copias y reproducen lo que dicen los revisores.

| Id | Revisor | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| P12-1 | Codex y Fable | alta | La condición de la pérdida conocida (elemento común) se cumple por vacuidad. En §1.5.2 la relación no lee nada en R4, R4B ni R5: `[{},{}]` por elemento, porque `code` se lee como reference y `target` como token. En §1.5.9 solo queda el código. Pasan raíces cruzadas, raíz `""` con 2×2 pares e inventadas. La premisa «los valores cambian de componente» es falsa: los valores desaparecen. | **Aceptado.** Cada `known loss` de `compositeLosses` declara la lectura que pretende la especificación: §1.5.2, `code` como token y `target` como reference; §1.5.9, `value.ofType(DateTime) \| value.ofType(Period)`. La relación se evalúa con esa lectura, y el grupo de `server` tiene que ser `sameTuple` de una de esas tuplas. Una pérdida sin lectura declarada (R5 `Device-code-value-concept`, §1.5.8) no explica ningún grupo. La lectura vive solo en el oráculo: producción conserva la pérdida y la reporta. También es control de retiro: si fhirpath#241 se corrige, `TestCompositeReach` detecta que la pérdida ya no existe. |
| P12-2 | Codex | media (heredado) | `allFromRaw` prueba procedencia, pero no completitud. Ejemplo: `category` con dos CodeableConcept que solo traen texto. Si searchindex pierde el segundo, la clase lo atribuye a `server`. La clase actual de CodeableConcept textual también lo acepta, en las tres versiones. | **Aceptado**, con H3. |
| H2 | Fable | media | Sin `perElementTrigger`, la clase genérica de `paramClass` corta antes de la comparación por valor y absorbe 565 pares en R4: 393 de `classDate`, 94 de CodeableConcept textual, 84 de reference a Resource y 2 sin código. | **Aceptado.** La clase genérica va al final de la comparación por valor (rama `default`), no en `paramClass`. |
| H3 | Fable | media | `fromRaw` es un `strings.Contains` sobre el JSON de `raw`: `"MR"`, `"urn:mrn"` o un system de `type.coding` lo cumplen. Sin el patrón, `classUnion` se abre en 674 pares más en R4. | **Aceptado**, junto con P12-2. Se pide **evidencia por resultado huérfano**: cada valor propio de la clase se consume, con `tokenMatches`/`refMatches`, de un resultado de `raw` del que `server` no escribió ninguna fila. Además, cada resultado huérfano consume al menos un valor propio, o searchindex lo advierte sin valor (regla de su tipo). Esto da completitud sin reimplementar la extracción. |
| H4 | Fable | media | Las sondas de raíces de las rondas 4 a 6 no pueden fallar «por valores»: con los valores de `server` intactos, el §7.12 no las distingue. | **Aceptado.** Esas sondas alteran el lado de `server`, y con el principio del §7.12 un grupo de `server` que no es tupla de la especificación es defecto de `server`, sea cual sea el mecanismo. Se reetiquetan con las clases nuevas («tupla cruzada» o «tupla que el JOIN no encuentra»), salvo las de la pérdida conocida, que fallan por P12-1. Los falsos verdes que importan son los del lado de searchindex: las sondas y mutaciones nuevas alteran tuplas, valores y advertencias propias. |
| H5 | Fable | media | `perElementTrigger` también decide clases en `diff_server_dates_test.go:220,234,459` y `diff_server_quantity_test.go:388,418`. | **Aceptado.** Las cuatro clases pasan a la evidencia por resultado huérfano de H3, y `perElementTrigger` se borra. |
| — | Fable | baja | El orden puede poner `DefinitionRows` antes de la pérdida conocida (regresa R4-3). Siguen sin casos R4B (R4-5). | **Aceptado.** La pérdida conocida va primero; se agregan casos R4B. |

**Plan ajustado** (reemplaza los puntos 2, 5 y 7 del §7.12):
- **2.** Los grupos se evalúan en este orden:
  1. Problema si el grupo está en un elemento.
  2. Pérdida conocida con la lectura declarada (P12-1).
  3. `DefinitionRows`.
  4. Tupla cruzada.
- **5.** En los parámetros simples, de fechas y de quantity, toda clase de «`server` pierde valores que su fhirpath da» exige la evidencia por resultado huérfano (H3, P12-2). La clase genérica es la última rama de la comparación por valor (H2). `perElementTrigger` y `fromRaw` se borran (H5).
- **7.**
  - Las sondas de raíces se reetiquetan (H4).
  - Casos nuevos del lado propio:
    - una tupla propia corrupta con `server` correcto;
    - una pérdida conocida con raíces cruzadas;
    - dos CodeableConcept que solo traen texto, con uno perdido;
    - un Identifier sin `value` más un token espurio;
    - casos R4B.
  - Mutaciones nuevas:
    - la pérdida conocida sin lectura declarada;
    - el resultado huérfano sin completitud;
    - `fromRaw` por texto;
    - la clase genérica antes de la comparación por valor.

#### 7.12.2 Implementación (28-10-2026)

- **`tools/serverdump`** volvió a la versión de la ronda 5, sin `perElement` ni las funciones copiadas de `server`. En el repo no queda ninguna función de `server`.
- **Composite** (`diff_server_composite_test.go`). Se borraron `predicted`, `explainedRows`, `sameRows`, `shiftedIndex`, `bareAndIndexed`, `rootsOf`, `entryBases`, `rootsDiffer` y `rootIndex`, junto con `resultValues` y `selected` de la relación.
  - Las clases de raíz se reemplazan por dos:
    - `classCompCrossed`: el JOIN junta valores que ningún elemento tiene juntos.
    - `classCompMissed`: `server` indexa cada valor de la tupla y el JOIN no la encuentra.
  - La pérdida conocida usa `knownLossReadings`:
    - §1.5.2: la lectura sigue a las definitions, `target` como reference y `code` como token.
    - §1.5.9: la expresión de R5, `value.ofType(dateTime) | value.ofType(Period)`.
    - R5 `Device-code-value-concept` no tiene lectura declarada.
  - Orden de las reglas: problema si el grupo está en un elemento; pérdida conocida; `DefinitionRows`; tupla cruzada.
- **Simples** (`diff_server_test.go`).
  - Se borraron `perElementTrigger`, `fromRaw`, `unionLoss` y la clase genérica de `paramClass`.
  - `classLost` exige, con `consume`, que el valor salga de un resultado de `raw` que `server` no sirvió (`servedResults`, laxo a propósito).
  - En string, cada texto es una fuente (`stringNodes`), y las fuentes que ya usaron otras clases no se reutilizan.
  - La completitud (`unaccounted`) exige que cada resultado que `server` no sirvió dé un valor propio o tenga una de estas tres explicaciones:
    - una advertencia de searchindex con ese valor;
    - un tipo que searchindex reporta en Unsupported, según el modelo de la versión;
    - un valor que la expresión no da con el modelo (el fhirpath de `server` tipa por la forma del JSON).
  - URI recibió la misma evidencia.
- **Fechas y quantity.**
  - C7 y la rama perdida ya no dependen del patrón.
  - Las repeticiones de `server` se cuentan contra `raw` en cualquier expresión.
  - En quantity, un resultado tiene a lo sumo una fila de `server`, así que si falta, el resultado es huérfano.
  - Las clases se renombraron sin el mecanismo.
- **Tests.**
  - `TestDiffCompositeClasses` pasó a las clases nuevas.
  - Las sondas de raíces se reetiquetaron (H4).
  - Se agregaron casos R4B, la pérdida con parte de la tupla, con otras raíces y sin lectura.
  - `TestDiffLostNeedsOrphanResults` cubre H2, H3, P12-2 y la fuente servida.
  - `TestDiffKeylessCodingWarned` cubría la advertencia; en la ronda 7 pasó a `TestDiffSourceWarned` (§7.13).
  - Los casos que exigían el patrón («without the trigger») ahora esperan la clase.
- **Diferencial real.**
  - Ninguna diferencia queda sin explicar en las tres versiones.
  - En el dorado de clases, las cuentas de composites conservan sus totales; en R5 examples, dos pares tienen ahora dos clases.
  - Las simples cuentan por valor y no por par.
  - Por H2, los CodeableConcept que solo traen texto vuelven a su clase: en R4 examples pasan de 94 a 115.
- **Mutaciones.**
  - Se reescribieron F12, B13, C30, C31, C70, C77–C83 sobre el código nuevo, y se agregaron C84 (pérdida con cualquier fuente huérfana) y C85 (la clase genérica antes que la propia). Cada una se probó a mano y falla.
  - Se retiraron dos mutaciones equivalentes, K25 y B14:
    - **K25:** en quantity, cada resultado tiene a lo sumo una clave de `server`, así que «huérfano» y «falta la fila» son lo mismo. La condición se borró.
    - **B14:** en fechas, un nodo que `server` sirvió y queda sin usar deja su fila de `server` sin prueba. La condición `rows < read` no cambia nada; se borró, y el dorado no cambió.
- **Primera corrida completa** (`docs/evidence/2026-10-28-2213-mutations.md`): 7 sin detectar.
  - C82 y C85 las detectaban tests unitarios que no estaban en `ORACLES` del script. Ahora están, junto con los demás tests nuevos.
  - F11 y F24 (token vacío de `server` desde un objeto que no es un Coding sin clave) las enmascaraba la completitud: el caso fallaba porque searchindex no daba nada del resultado, no por la clase. Los casos ahora cumplen la completitud: el token `s|` en los dos lados, o una advertencia (`TestDiffEmptyServerTokenNeedsACoding`).
  - F58: la evidencia de huérfanos ya protege la unión simple. La resta de las fuentes emparejadas solo decide en la rama de campos omitidos, que ahora tiene su caso en `TestDiffRound5OmittedStringNeedsRawSource`.
  - F47 y F48 eran equivalentes. `allFromRaw` solo corría en la clase de fechas como token, donde no hay strings, uri ni references, así que esas ramas eran código muerto. Se borró, y la clase usa `provenFromRaw` sobre los tokens; F1 quedó igual a F41 y se retiró.
- **Verificación.** `make check` y el diferencial (138 s, 0,86 GB) en verde, y el dorado de clases sin cambios después de borrar `allFromRaw`.
- **Segunda corrida completa** (`docs/evidence/2026-10-29-0250-mutations.md`): 417, todas detectadas.
- **Ronda 7 de code review** (Codex y Fable, en paralelo, sobre copias separadas): no converge (§7.13).

### 7.13 Ronda 7 de code review (29-10-2026)

Primera ronda sobre el diseño del §7.12. Codex y Fable revisaron el diff contra la ronda 6, cada uno en su copia.

| Id | Revisor | Severidad | Hallazgo | Sonda | Resolución |
| --- | --- | --- | --- | --- | --- |
| R7-1 | Codex (1) y Fable (R7-1) | media | `servedResults` daba por servido un resultado si cualquier texto suyo coincidía con cualquier fila de `server`, aunque fuera de otro system o de otro campo, y esa laxitud también excusaba la completitud. | Codex: `urn:a|same` y `urn:b|same` con la segunda pérdida inyectada. Fable: un `{text:"vital-signs"}` igual al code de una fila. Las dos fallaban en R4, R4B y R5. | **Aceptado.** La completitud ya no usa `servedResults`. Los tokens se sirven por su clave (`servedTokens`: system y code o value de una fuente). Para los demás tipos, la regla laxa queda solo para `classLost`, donde restringe. |
| R7-2 | Codex (2); Fable la dejó baja | media | La completitud era existencial por resultado: un valor bastaba para todo el resultado. Un CodeableConcept con dos Coding podía perder uno. | Codex: un resultado huérfano con dos Coding y el segundo eliminado. Fallaba. | **Aceptado.** `unaccounted` es por fuente: cada fuente que por la especificación da un valor (`tokenRequired`, `refRequired`, `primRequired`, todas las de `stringNodes`) necesita un valor distinto de searchindex (`uncovered`, emparejamiento bipartito desde las fuentes), en todos los resultados, los sirva `server` o no. Cada fuente se explica sola: una advertencia con su valor, o un tipo del modelo que no se indexa o que va a Unsupported. |
| R7-3 | Fable (R7-2) | media | `typedRaw` devolvía un mapa vacío tanto sin valores como con un error de evaluación, y un mapa vacío excusaba todo resultado. | `typed` vacío y un resultado sin valor en ningún lado: explicado. | **Aceptado.** `typedRaw` devuelve `nil` sin expresión o con un error, y `nil` no excusa (`TestDiffTypedErrorExcusesNothing`). Con otra definición en `server` (sin expresión en el núcleo, o la de `raw` es otra), `raw` no lista las fuentes del parámetro y la completitud no corre, como ya pasaba en fechas y numéricos (R4 `birthOrderBoolean`). |

**Un defecto de producción que la completitud por fuente encontró.**
- **El defecto.** searchindex perdía, en los tipos complejos, los elementos `string` con forma de fecha o de hora: el código postal `3999` de cinco ejemplos oficiales por versión, y en general `1999`, `2020-01-01` o `12:00:00`. Ocurre en `adr001.go`, en `str`: `GetCollection` de fhirpath infiere el tipo por la forma del texto y devuelve un `Date`, que no es un `types.String`.
- **No es un defecto de fhirpath.** fhirpath ofrece `GetCollectionWithType` para leer con el tipo, y con el modelo tipa bien `Patient.address.postalCode` como `string`. El defecto es usar la lectura sin tipo cuando el modelo ya dice que el hijo es `string`.
- **La corrección.** Usar `GetCollectionWithType(name, typeString)`.
- **El test.** `TestStringAddressDateShapedElements` sale de §3.1.1.4.8 («the elements of type string») y falla sin la corrección en R4, R4B y R5.
- **El dorado.** Suma 5 valores por versión en los ejemplos y ninguno en los generados.
- **Por qué no se vio antes.** El oráculo de generados no lo vio porque sus textos no tienen forma de fecha. Tampoco el diferencial: la completitud por resultado lo daba por cubierto, porque el resultado tenía otros valores.

**La clase de los campos omitidos era un modelo de `server`.**
- Antes, la clase explicaba una string de un resultado servido solo si el campo estaba en una lista fija (`text`, `prefix`, `suffix`, `district`), que es la lista de lo que `server` omitía. El `3999` corregido quedaba fuera de esa lista y sin explicar.
- Ahora la clase es `classStringServed`: el valor sale, con fuente distinta, de un elemento string de §3.1.1.4.8 en un resultado del que `server` escribe filas, y `server` no lo tiene. Cuáles omite `server` es diagnóstico (§1.1).
- Se borraron `omittedStringFields`, `stringSources` y `stringFieldSources`, y F46 y F49 se reanclaron sobre `stringNodes` y la clase nueva.
- En el dorado de clases, el nombre cambia y las cuentas de los ejemplos suben de 32 a 37 en R4 y R4B, y de 36 a 41 en R5 (los `3999`); ninguna otra cuenta cambió.

**Otros cambios.**
- Tests: `TestDiffSourceCompleteness` (las sondas de los dos revisores, sobre índices de `Extract` con una pérdida inyectada, en R4, R4B y R5), `TestDiffSourceWarned` y `TestDiffTypedErrorExcusesNothing`.
- Casos corregidos según la especificación:
  - un CodeableConcept con dos Coding necesita sus dos tokens;
  - un Coding solo con `version` no da token (§3.1.1.4.10), así que el token vacío de `server` desde él es su clase.
- Mutaciones nuevas: C86 (completitud por resultado), C87 (servido por cualquier texto), C88 (`typed` vacío excusa), C89 (un Coding no se exige) y E15 (hijo string tipado por la forma). C83 se reancló. Cada una se probó a mano y falla.
- `make check` y el diferencial en verde, sin diferencias sin explicar en R4, R4B ni R5.
- Mutaciones completas (`docs/evidence/2026-10-29-1152-mutations.md`): 422, todas detectadas.
- **Ronda 8 de code review** (Codex y Fable, en paralelo, sobre el diff contra la ronda 7): no converge (§7.14).

### 7.14 Ronda 8 de code review (29-10-2026)

Codex y Fable encontraron, cada uno por su cuenta, los mismos dos huecos de la completitud por fuente. Los dos revisores verificaron la corrección de producción de `str()` en R4, R4B y R5 y no encontraron otras lecturas que tipen por la forma del texto.

| Id | Revisor | Severidad | Hallazgo | Sonda | Resolución |
| --- | --- | --- | --- | --- | --- |
| R8-1 | Codex y Fable | media | `tokenRequired` no exigía el Identifier que solo trae `type.text`. Lo había dejado fuera como «una clase», pero §3.1.1.4.10 lo incluye en `:text` y searchindex lo indexa (ADR-001). | El índice completo pasa; sin el token, la pérdida pasaba. Fallaba en R4, R4B y R5. | **Aceptado.** También se exige un objeto con `type.text`. |
| R8-2 | Codex y Fable | media | `refRequired` no exigía el elemento de tipo Resource (§3.1.1.4.12; `Bundle.entry[0].resource`). Fable mutó producción (`KindResource` desactivado), y el diferencial real de las tres versiones no dejó ninguna diferencia sin explicar: solo fallaba el dorado de cuentas. | La misma sonda, con la referencia `KindResource` eliminada. Fallaba en R4, R4B y R5. | **Aceptado.** Se exige un objeto con `resourceType` de un recurso, como en `refCandidates`. |
| R8-3 | Fable | baja | La completitud se apagaba si las dos expresiones diferían en el texto: `_id`, con `id` frente a `Resource.id`, en todos los recursos (R4: 143 pares). | — | **Aceptado.** Con otra expresión en `server`, la completitud corre si los resultados de `raw` son, como multiconjunto, los de la evaluación con el modelo (`sameValues`). |

- Tests: `TestDiffRequiredSources` y `TestDiffReferenceMetadataWarned` (las sondas de Codex), y `TestDiffCompletenessWithAnotherExpressionText`, con los mismos valores, otros valores y otra multiplicidad.
- Mutaciones nuevas: C90 (no se exige `type.text`), C91 (no se exige el Resource), C92 y C93 (otra expresión nunca o siempre lista las fuentes). Cada una se probó a mano y falla.
- `make check` y el diferencial real en verde, con el dorado de clases sin cambios.
- Mutaciones completas antes de la ronda 9. La primera corrida con 1 worker se cortó por falta de memoria y perdió la caché; desde entonces, `scripts/mutations.py` guarda la caché después de cada mutación juzgada. La segunda detectó 425 de 426 (`docs/evidence/2026-10-30-2234-mutations.md`): C89 no aplicaba, porque R8-1 movió su ancla; se reancló, y `TestDiffSourceCompleteness` la detecta. La clave de la caché dejó de incluir los archivos ocultos: un `.DS_Store` que reescribía Finder la invalidaba entera. La tercera corrida dejó las 426 detectadas (`docs/evidence/2026-10-31-0701-mutations.md`).

### 7.15 Ronda 9 de code review (01-11-2026)

Es la primera ronda solo con Codex: desde el 30-10-2026, por decisión del usuario, Fable no se usa. También es la tercera ronda sobre el diseño del §7.12, el tope del proceso. Sin la copia de la ronda 8 (el sistema limpió `/private/tmp`), Codex recibió el diff completo del incremento y los cambios del §7.14.

| Id | Severidad | Hallazgo | Sonda | Resolución |
| --- | --- | --- | --- | --- |
| R9-1 | media | `sameValues` empareja de forma voraz con `sameJSON`, que lee una clave como texto primitivo y también como JSON. Con los strings `alpha` y `"alpha"` (con comillas literales), el resultado depende del orden del mapa: rechaza multiconjuntos idénticos y apaga la completitud. | `TestReview9SameValuesQuotedStrings`: el borrado de los dos tokens pasa en 23 de 100 comparaciones. | Confirmado. Pendiente de la decisión del usuario. |
| R9-2 | media | `typedRaw` agrupa los resultados por texto y pierde el tipo de cada uno. En `Patient.name.given \| Patient.multipleBirthInteger`, el given `"1"` y el entero `1` quedan en `1:[string integer]`. Como `integer` está en `Unsupported`, también se excusa el string, que sí es indexable. | `TestReview9UnsupportedCollision`: el borrado del token pasa en R4, R4B y R5. | Confirmado. Pendiente de la decisión del usuario. |
| R9-3 | media | La clave de la caché de mutaciones no incluye los datos que leen los tests de los subpaquetes (`internal/hl7/testdata/judge-fixture.json`). Si se quitan los casos que detectan D38, la línea base sigue pasando, D38 deja de detectarse y su clave no cambia, así que la caché reutilizaría una detección que ya no vale. | `review9_cache_probe.py`. | Confirmado. Pendiente de la decisión del usuario. |

La ronda no converge. Por el tope se consulta al usuario. Las sondas están en la copia de la ronda 9 (`review9_probe_test.go`, `review9_cache_probe.py`).

## 8. La especificación como referencia de corrección; `server` como referencia informativa (propuesto 01-11-2026, decisión del usuario)

### 8.1 Motivo

`server` no es maduro ni está probado. Como referencia de corrección (carta §10, fila de `searchindex`), su diferencial exigía clasificar cada diferencia con evidencia. Eso hizo crecer un clasificador que no converge. Medido el 01-11-2026:

- **Rinde poco.** En todo el proyecto, el diferencial encontró un solo bug propio: el coding con solo `display`, en el 001. El defecto del «3999» (§7.13) lo encontró la completitud por fuente, que no depende de `server`. Donde `server` también falla, el diferencial no ve nada (el Identifier con solo `type.text`, 001f #7).
- **Cuesta mucho.**
  - Los `diff_server*_test.go` suman 6.155 líneas de test, más que toda la producción.
  - De las 426 mutaciones, 120 mutan el diferencial.
  - Las rondas 3 a 9 del 004 que no convergieron tuvieron hallazgos casi solo en el clasificador.
  - `TestDiffAgainstServerExtractor` toma unos 160 s y 0,83 GB.
- **No es necesario para detectar defectos de producción.** De las 92 mutaciones de producción (`adr001.go`, `composite.go`, `date.go`, `ucum/`, `datebounds/`, `extractor.go`…), ninguna la detecta solo un `TestDiff*` (`docs/evidence/2026-10-31-0701-mutations.md`).

### 8.2 Alcance

1. **Oráculo de completitud por fuente**, independiente de `server`. Va en `source_completeness_test.go`, sobre los ejemplos oficiales y los generados de R4, R4B y R5.
   - Por cada recurso y cada SearchParameter `token`, `string`, `uri` o `reference` con expresión, evalúa la expresión con el modelo de la versión (`fhirpath.WithModel`) y obtiene cada resultado con su tipo y su valor.
   - **Resultado no indexable:** si su tipo está en `Unsupported` para el parámetro (ADR-001), se excusa ese resultado y nada más.
   - **Resultado indexable:** se derivan sus fuentes obligatorias con las reglas de la especificación que hoy viven en el diferencial: `tokenRequired` (§3.1.1.4.10), `refRequired` (§3.1.1.4.12), `primRequired` y `stringNodes` (§3.1.1.4.8). Cada una exige un valor distinto de searchindex (emparejamiento bipartito, `uncovered`), o bien una advertencia con ese valor.
   - Falla ante cualquier fuente sin explicar.
   - Así, R9-1 y R9-2 desaparecen por construcción: no hay `raw` de `server`, no hay `sameValues`, y cada resultado conserva su tipo.
   - **Circularidad (declarada):** el oráculo usa la misma evaluación de FHIRPath que producción. Prueba la conversión de cada resultado a valores, que es lo que hace searchindex, no el motor FHIRPath. Los defectos de fhirpath se reportan en su repo (principio 10).
2. **`server` pasa a referencia informativa.**
   - `TestDiffAgainstServerExtractor` compara los dos lados y cuenta las diferencias por versión, tipo de parámetro y dirección (solo en `server`, solo en searchindex). El dorado de esas cuentas (`testdata/server-diff-classes.json`, con su formato nuevo) avisa de cualquier cambio. `SEARCHINDEX_UPDATE_DIFF_GOLDEN=1` lo regenera, y el diff se revisa a mano.
   - No falla por una diferencia sin explicar.
   - Se mantienen `tools/serverdump`, `scripts/server-diff.sh`, `make check-server-diff`, el manifiesto y la identidad de los volcados (`diff_server_input_test.go`).
   - Se eliminan los clasificadores: tokens, strings, references, fechas, number, quantity y composites. También sus tests de clases (`diff_server_*_unit_test.go`, `diff_server_round{3,4,5}_test.go`) y sus mutaciones.
   - Las diferencias conocidas y sus causas quedan como prosa en `docs/DESIGN.md` §5 y §7.
3. **R9-3:** la clave de la caché de mutaciones incluye el `testdata` de cada paquete, y se sube `CACHE_VERSION`.
4. **Carta y documentos.**
   - `NUCLEO.md` §10, fila de `searchindex`. Referencia de corrección: la especificación (oráculos del repo) y los ejemplos oficiales. `server`: revisión previa (principio 9), diferencial informativo y rival de rendimiento. HAPI como referencia externa de corrección queda pendiente, en un incremento propio con target aparte y el límite de 2 JVM.
   - También se actualizan `docs/DESIGN.md`, `CLAUDE.md` (la tabla de comandos y el tiempo real de `make mutations`) y el README de planes.

**Fuera de alcance:** HAPI; cambios de producción; los oráculos de fechas, quantity y composites, que ya salen de la especificación.

### 8.3 Mutaciones

- Se retiran las del diferencial que se elimina.
- La completitud se prueba con mutaciones nuevas en el oráculo: no exigir `type.text`, no exigir el Resource, que `Unsupported` excuse cualquier tipo, emparejamiento no bipartito y advertencias que excusan cualquier valor.
- Las mutaciones de producción que hoy detecta `TestDiffSourceCompleteness` (E2, E15) las tiene que detectar el oráculo nuevo.

### 8.4 Criterio de salida

- `make check`, `make check-packages` y `make check-server-diff` en verde. El oráculo de completitud, sin fuentes sin explicar en R4, R4B y R5.
- Las 92 mutaciones de producción, detectadas; las mutaciones completas, todas detectadas.
- Se mide antes y después: líneas de test del diferencial, número de mutaciones y duración de `make mutations` con 1 worker. Se espera bajar las mutaciones de 426 a unas 310.

### 8.5 Cómo se implementa

Un subagente Sonnet implementa con este plan (`~/.claude/CLAUDE.md`). La ronda de review la hace Codex, y yo verifico cada hallazgo.

### 8.6 Ronda adversarial del §8 (01-11-2026, Codex)

Las sondas (`plan8_probe_test.go`, en la copia de la ronda 9) pasan en R4, R4B y R5, y confirman los tres huecos.

| Id | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- |
| P8-1 | media | La completitud no prueba que las salidas sean correctas. `uncovered` deja pasar filas que sobran, y `stringMatches` solo mira `Exact`. La sonda acepta `Normalized="wrong"` y una fila inventada, que `compareStrings` rechazaba. | **Aceptado.** El oráculo es de ida y vuelta: cada fuente obligatoria tiene su valor, y cada valor de searchindex sale de una fuente válida. Los valores se derivan de la especificación (para string, `oracleNormalize` sobre `Exact`). |
| P8-2 | media | Producción puede justificar su propia pérdida. Una advertencia con el mismo valor, o un `Unsupported` espurio del mismo tipo, excusa borrar un string válido. | **Aceptado.** Los tipos indexables por tipo de parámetro salen de una tabla del test con sus secciones (§3.1.1.4.8 a §3.1.1.4.13), independiente de ADR-001. `Unsupported` solo excusa tipos que esa tabla deja fuera. Una advertencia excusa una fuente solo si la fuente falla la comprobación del test para su tipo (p. ej. la gramática de referencias). Mutaciones: cambiar una entrada válida por una advertencia, y un `Unsupported` espurio. |
| P8-3 | media | Los clasificadores que se eliminan también comprueban valores de los ejemplos oficiales que ningún otro oráculo cubre. En fechas, `silentDateDrops` solo mira la cardinalidad: un nacimiento corrido un año pasa. | **Aceptado.** Antes de eliminar cada clasificador (date, number, quantity, composite, special) se inventarían sus comprobaciones de valores. Cada una se traslada a un oráculo de la especificación sobre los ejemplos oficiales, con su mutación, o queda registrada con el oráculo que ya la cubre (comando y prueba). |
| — | baja | Las cuentas del diferencial informativo pueden compensarse. | **Aceptado.** El dorado guarda, por grupo, la cuenta y el SHA-256 de las diferencias ordenadas. |

**Cambio al criterio de salida (§8.4):** las sondas de P8-1 a P8-3 quedan como tests y fallan sin la corrección. El inventario del P8-3 queda en el plan, con el destino de cada comprobación.

### 8.7 Inventario del P8-3 y fase 1 (01-11-2026)

**Fase 1 (sin eliminar nada).** Se agregaron, sin tocar producción ni el diferencial:

- `source_completeness_test.go`: `TestSourceCompleteness`, el oráculo de ida y vuelta de §8.2 sobre los ejemplos oficiales y los generados de R4, R4B y R5. Evalúa con `fhirpath.WithModel` y un resolvedor propio (`specResolver`, con la gramática de `readReference`), conserva el tipo de cada resultado y compara cada fuente que la especificación indexa con un valor distinto, y cada valor con una fuente válida distinta. La tabla `indexableTypes` (R4 §3.1.1.4.8 a §3.1.1.4.13) es independiente de `adr001.go`: un resultado de otro tipo no aporta fuentes, pero tiene que figurar en `Unsupported` o en una advertencia. Una advertencia solo excusa una referencia literal que la gramática del test da por inválida. Para string, el `Normalized` sale de `oracleNormalize`.
- `source_completeness_probe_test.go`: las sondas de Codex como casos de corrupción (`Normalized` incorrecto, fila inventada, fila repetida, advertencia con el valor de un string válido, `Unsupported(string)` espurio, `alpha` frente a `"alpha"`, el entero 1 frente al string `"1"`, un tipo sin reportar), más la ida del Identifier solo con `type.text` y del elemento de tipo Resource, y el emparejamiento bipartito (`unpaired`).
- `source_values_test.go`: los traslados (b), `TestSourceValues` y `TestSourceValuesRejectCorruption`. Para date, number, quantity y special, cada resultado de los ejemplos oficiales tiene que dar las entradas que calcula el oráculo de los generados (`leaves.expected`), con las hojas del JSON aplanadas con las ubicaciones de fhirpath (`jsonLeaves`).
- `kindFits` (en `diff_server_test.go`) acepta ahora `rawNode.typ`: con el tipo del modelo no infiere el `Kind` de la estructura. El diferencial no lo usa (`typ` vacío).

Resultado sobre el corpus (sin diferencias): por versión, tantas fuentes exigidas como valores en las seis combinaciones (por ejemplo R4 ejemplos: 130.942 fuentes y 130.942 valores), y 0 problemas en date, number, quantity y special.

**Inventario.** Cada comprobación de valores que el diferencial aplica hoy a los ejemplos oficiales, y su destino. «Ya cubierta» cita el test y una mutación de producción que ese test detecta y que no es un `TestDiff*` (`docs/evidence/2026-10-31-0701-mutations.md`, columna de oráculos). «Trasladada» cita el oráculo nuevo y las mutaciones que detecta (verificadas a mano, ver abajo).

| # | Comprobación (archivo) | Qué verifica | Destino |
| --- | --- | --- | --- |
| 1 | `compareTokens`, `provenFromRaw`, `tokenMatches` (`diff_server_test.go`) | Cada token propio es la lectura de una fuente distinta, con system, code o value, display, text, `Types` y `Kind` | Trasladada: `TestSourceCompleteness` (vuelta). E5, E8, E13, E11, X3 |
| 2 | `unaccounted` con `tokenRequired` | Cada fuente que la especificación indexa tiene token, incluidos el Identifier solo con `type.text` y el segundo Coding | Trasladada: `TestSourceCompleteness` (ida) y `TestSourceCompletenessRequiredSources`. E2, E6, E11 |
| 3 | `compareStrings` (oráculo de normalización, fuentes por texto) | `Normalized == oracleNormalize(Exact)`, una fila por texto de HumanName, Address y string | Trasladada: `TestSourceCompleteness` (`stringRowMatches`). E15 (el «3999» de §7.13), S5 |
| 4 | `compareURIs`, `uriMatches` | Cada uri es un resultado primitivo distinto, y cada uno tiene su fila | Trasladada: `TestSourceCompleteness` |
| 5 | `compareReferences`, `refMatches`, `refRequired`, `compareRefFields` | Cada Reference sale de una fuente con Kind, Type, ID, Version, URL e identifier según `readReference` (ADR-002); el elemento de tipo Resource | Trasladada: `TestSourceCompleteness`. E4, E12, N4, N5, X7, X12 |
| 6 | Explicaciones por advertencia y por `Unsupported` (`unaccounted`, `unsupportedResult`) | Qué excusa una fuente sin valor | Reemplazada (P8-2): solo una referencia literal inválida, con advertencia; `Unsupported` no excusa nada y es obligatorio fuera de la tabla. S1, S2, S3, S8 |
| 7 | `compareDates`, fecha primitiva (`primitiveNode`, `readRawMoment`) | Intervalo y precisión de date, dateTime e instant | Trasladada: `TestSourceValues` (`leaves.expectedDate`, `oracleDateIn`). S9 y el nacimiento corrido un año en `TestSourceValuesRejectCorruption` |
| 8 | `compareDates`, Period (`periodNode`) | Límites abiertos, zona del otro límite, invertido descartado | Trasladada: `TestSourceValues` |
| 9 | `compareDates`, Timing (`timingNode`) | Envolvente de `event` y `repeat.boundsPeriod` | Trasladada: `TestSourceValues` |
| 10 | `compareNumbers` (`numberNode`) | Valor con su escala y el indicador de entero; integer64 sin indexar | Trasladada: `TestSourceValues` (`leaves.expectedNumber`) |
| 11 | `compareQuantities` (`quantityNode`): Quantity y derivados, Money, Range, SampledData | value, comparator, system, code, unit; currency; límites y unidades del Range; origin, factor y códigos E, L, U | Trasladada: `TestSourceValues` (`leaves.expectedQuantity`) |
| 12 | `canonicalClass`, `noRationalProof` | La forma canónica (valor y código) | Ya cubierta: `TestQuantityCanonical`, `TestCanonical` y los oráculos de `ucum/`. K7 (`TestCanonical`, `TestCanonicalMatchesReferenceConversions`), K13 (`TestQuantityCanonical`) |
| 13 | `compareComposite`, tuplas propias (`ownEntries`, `sameTuple`, `compositeLosses`) | Las tuplas de searchindex son exactamente las de la relación de composición, por ejemplo oficial | Ya cubierta: `TestCompositeReach` y `TestCompositionRelation`. C4 y C67 |
| 14 | `compareCoordinates` | latitude y longitude de `Location.position` | Ya cubierta y trasladada: `TestNear` (C13) y `TestSourceValues`, parámetro special |
| 15 | Clases que solo describen a `server` (`classDate`, `classLost`, `classCompCrossed`…) | Cómo falla `server`, no un valor de searchindex | No se traslada: es clasificación (§8.2 punto 2) |

El hueco que dejaba el diferencial en fechas (`silentDateDrops`, `TestNoDateValueDropped`, que solo cuentan) queda cerrado por el punto 7: un valor corrido falla.

**Verificación de las mutaciones (01-11-2026, a mano, en una copia del repo y solo con el test indicado).**

- `TestSourceCompleteness` y sus sondas detectan E2, E15, E5, E6, E8, E11, E13, X3, N1, N4, N5, E4, E12, X7, X12, P2 y P5. E2 y E15 (las de producción que hoy detecta `TestDiffSourceCompleteness`) las detecta el oráculo nuevo, sin el diferencial.
- Mutaciones nuevas del oráculo (`scripts/mutations.py`, S1 a S11), cada una detectada: S1 (`Unsupported` excusa un tipo admitido) y S8 (tipo sin reportar) por `TestSourceCompletenessRejectsCorruption`; S2 y S3 (advertencia que excusa cualquier fuente) por la misma y `TestSourceCompletenessWarnsOnlyInvalidSources`; S4 (emparejamiento goloso) por `TestSourceCompletenessUnpairedAugments`; S5 (`Normalized` sin comprobar), S6 (valores sin fuente) y S7 (fuentes sin valor) por las sondas; S9 (fechas de día corridas un año, en producción) por `TestSourceValues` sobre los ejemplos; S10 y S11 (el oráculo de valores ignora lo que sobra o lo que falta) por `TestSourceValuesRejectCorruption`.
- `TestSourceValues`, solo, detecta sobre los ejemplos oficiales S9, K1, K2, K4, K6, K10, K16, T1, T4 y T8. No detecta K9, T10 ni T11: los ejemplos no traen un Range con unidades distintas, un Timing con un límite abierto ni un Period invertido. Esos tres los cubren `TestQuantity`, `TestTiming` y `TestPeriod` (evidencia del 31-10-2026) y los generados.
- Las ya cubiertas se comprobaron con su test: C4 y C67 por `TestCompositeReach`, C13 por `TestNear`, K7 por `TestCanonical` (en `ucum/`) y K13 por `TestQuantityCanonical`.
- C90 y C91 (`tokenRequired` sin `type.text`, `refRequired` sin el elemento Resource) las detecta `TestSourceCompletenessRequiredSources`. Son reglas que comparte el diferencial; hoy viven en `diff_server_test.go` y el oráculo nuevo las usa. Al moverlas en la fase 2, hay que reapuntarlas.

### 8.8 Fase 2: registro (01-11-2026, sin commit)

**Qué se eliminó.**

- Los clasificadores del diferencial: clases, `compare*` de token, string, uri, reference, fechas, number, quantity, composite y `near`; `servedResults` y la lógica de «pérdidas» (`lostFromRaw`, `addLost`, `orphanNodes`); la lógica de tuplas de composites (`joinRows`, `sameTuple`, `knownLossReadings`…); `canonicalClass` y `noRationalProof`; el cargador de veredictos de HL7 que el diferencial usaba para agrupar; `cmpCtx`.
- Los archivos `diff_server_composite_test.go`, `diff_server_composite_unit_test.go`, `diff_server_dates_test.go`, `diff_server_dates_unit_test.go`, `diff_server_quantity_test.go`, `diff_server_quantity_unit_test.go` y `diff_server_round{3,4,5}_test.go`, y 68 tests (todos los `TestDiff*` de clases, `TestModelStringsOf`, `TestCompositeUnresolvedEntries`, `TestDiffSampledDataCodes`…).
- `TestDiffAgainstServerExtractor` ya no corre `TestGeneratedResources` como precondición: era la del clasificador, y ese oráculo corre en `make check-packages`.
- `testdata/server-diff-classes.json`, reemplazado por `testdata/server-diff.json`.

**Qué se movió.** `source_rules_test.go` (479 líneas) tiene las reglas compartidas, con sus comentarios: `rawNode`, `isSource`, `rawNodes`, `rawObjects`, `stringNodes`, `tokenMatches`, `tokenRequired`, `refRequired`, `primRequired`, `readReference`, `refCandidates`, `refMatches`, `uriMatches`, `oracleNormalize`, `unsupportedFor`, `packageResource`, `filter`. Dos reglas se simplificaron al moverlas, con el mismo resultado: `kindFits` solo compara con el tipo del modelo (la inferencia por estructura servía a `raw` sin modelo, que ya no existe) y `sameTypes` usa el emparejamiento bipartito `unpaired` en vez de `consume`. `uncovered` y `consume` se eliminaron: ningún oráculo los usa. `spByCode` y `obsCodes` pasaron a `composite_relation_unit_test.go`, y `compositeValueKey` y `float` a `composite_reach_test.go`.

**El diferencial informativo** (`diff_server_test.go`, `diff_server_input_test.go`, `diff_server_unit_test.go`).

- Compara, por recurso y parámetro, los valores de los dos lados como multiconjuntos de claves con los campos que los dos guardan (token `system|code`, string `Exact`, uri, reference `URL`, inicio de la fecha, number sin escala, quantity `valor|system|code`, coordenadas). Un composite no se compara: `server` lo resuelve en la consulta con un JOIN, no guarda filas.
- El dorado (`testdata/server-diff.json`) guarda, por versión, fuente y grupo «<tipo> <dirección>», la cuenta y el SHA-256 de las diferencias ordenadas. Las direcciones son `only-server`, `only-searchindex` y `server-error`, más `pairs` y `not-compared`.
- Solo se leen del volcado los campos de la clave (antes se leía todo, y `raw` entero).
- Los tests de la entrada (`TestDiffDumpIdentity`, `TestDiffManifest`, `TestDiffSourceProblems`) siguen, y se agregaron `TestDiffGolden` (nuevo formato; el mensaje nombra los grupos que cambiaron), `TestDiffCompareValues` y `TestDiffTallyHashIsOrdered`.

**Cifras (antes y después).**

| | Antes | Después |
| --- | --- | --- |
| Líneas de `diff_server*_test.go` | 6.164 (12 archivos) | 836 (3 archivos); más 768 en `source_rules*_test.go`, que son las reglas que usan los oráculos |
| Mutaciones | 437 (426 y S1 a S11) | 348 |
| `TestDiffAgainstServerExtractor`, binario de test | 127,8 s, 0,79 GB | 10,2 s, 0,46 GB |
| `go test -run TestDiffAgainstServerExtractor` | 126,5 s, 0,84 GB (con compilación) | 9,1 s, 0,68 GB con el GC por defecto |

El tiempo bajó por dos causas: no corre `TestGeneratedResources` ni los clasificadores. La memoria bajó con la lectura mínima del volcado y con `debug.SetGCPercent(25)` durante la prueba (los ejemplos de una versión son unos 150 MB vivos; el 25 % deja el pico en 0,46 GB con el mismo tiempo). Medido con `/usr/bin/time -l` el 01-11-2026.

**Mutaciones: 437 a 348.** Se retiraron 94 (todas de `diff_server_*_test.go`: 18 de composites, 27 de fechas, 13 de quantity y 36 de `diff_server_test.go`), se reapuntaron 24 a `source_rules_test.go` (F9, F14, F16 a F23, F27, F31 a F34, F36, F42 a F44, F46, F57, C89, C90 y C91), F3 y F4 siguen sobre `diff_server_input_test.go`, y se agregaron F60 a F64 sobre el diferencial nuevo. `scripts/mutations.py`: `ORACLES` sin los 68 tests eliminados, con `TestDiffCompareValues` y `TestDiffTallyHashIsOrdered`. R9-3: la clave de la caché incluye el `testdata` de cada paquete (`internal/hl7/testdata`…), y `CACHE_VERSION` subió a 2.

**Verificación a mano** (copia del repo, solo con los tests indicados):

- Las 24 reapuntadas, todas detectadas. Con los tests de la fase 1 solos, las que se probaron así (F9 a F21) **no** se detectaban: el oráculo comprobaba cada campo de un valor contra la fuente, pero ningún test probaba que una lectura relajada (el ID por prefijo, el Type ignorado, la versión ignorada…) se rechazara. Se agregó `source_rules_unit_test.go`: `TestSpecReferenceReading`, `TestSpecLiteralGrammar`, `TestSpecTokenReading` y `TestSpecSources`, con los casos que el clasificador probaba sobre esas reglas (rondas 3 a 5), y cada mutación las detecta (`TestSpec*`, `TestSourceCompletenessRequiredSources`).
- C60 (la relación de composición como conjunto) solo la detectaba `TestDiffCompositeClasses`: se agregó el caso «a repeated tuple» a `TestCompositionRelation`, y la detecta.
- F60 a F64 y F3 y F4, detectadas por `TestDiffGolden`, `TestDiffCompareValues`, `TestDiffTallyHashIsOrdered` y `TestDiffSourceProblems`.
- **Una mutación de producción que corrompe un valor hace fallar el dorado.** E5 (el code toma el display), P5 (un token duplicado por Coding) y S9 (fechas de día corridas un año), cada una con `SEARCHINDEX_SERVER_DIFF`, hacen fallar `TestDiffAgainstServerExtractor` con «testdata/server-diff.json changed» y los grupos que cambiaron (con E5, por ejemplo, `R4 examples token only-searchindex: 1001 -> 2408`). `make mutations` no las puede correr: no tiene los volcados y corre sin dorados. Por eso no están en `scripts/mutations.py`.
- Un chequeo textual (descartable) comprueba que el `old` de cada mutación aparece en su archivo: ninguna queda «NOT APPLIED».

**Mutaciones de producción que perdieron oráculos.** Ninguna perdió todos. Las 92 de producción tenían oráculos que no eran `TestDiff*` (§8.1), y las que tenían alguno entre los eliminados conservan los otros.

**Documentos.** `docs/DESIGN.md` §7 (el párrafo del diferencial y «Otras diferencias conocidas con `server`»), `CLAUDE.md` (tabla de comandos), `docs/adr/001` y `002` (la línea de verificación), `scripts/server-diff.sh` (comentario) y `NUCLEO.md` §10 (solo la fila de `searchindex`).

**Pendiente.** `make mutations` completo sobre las 348 (varias horas con 1 worker; no se corrió en esta fase); `make check-hl7` y `make hl7` no se tocaron; HAPI como referencia externa, en un incremento propio.

### 8.9 Mutaciones y costo (01-11-2026)

- **`scripts/mutations.py` corre primero los oráculos que detectaron cada mutación la última vez**, con `-failfast`, y solo si ninguno falla los corre todos. Una mutación queda «sin detectar» únicamente si pasan todos los oráculos, así que no se pierde detección.
- **Primera corrida completa (`docs/evidence/2026-11-01-0951-mutations.md`), 76 minutos: quedaron 18 sin detectar.** El lector de referencias y el de tokens (F9 a F44) y C89. La causa: los `TestSpec*` de la fase 2 no estaban en `ORACLES`. Se agregaron, y las 18 quedaron detectadas por `TestSpecReferenceReading`, `TestSpecTokenReading` y `TestSpecSources`.
- **Segunda corrida (`docs/evidence/2026-11-01-1136-mutations.md`): las 348 detectadas, en 29 minutos con 1 worker**, contra unas 8 horas de las 426 de antes del §8.

### 8.10 Ronda 10 de code review (01-11-2026, Codex)

Dos hallazgos medios, confirmados con sondas (`review10_probe_test.go`, en la copia de la ronda 10). Los dos son del oráculo de `source_rules_test.go`, no de producción. Quedan como tests, que fallan sin la corrección en R4, R4B y R5.

| # | Gravedad | Hallazgo | Sonda y resolución |
| --- | --- | --- | --- |
| R10-1 | media | `refCandidates` aceptaba para cualquier primitivo la lectura literal y la de canonical, aunque el oráculo conserva el tipo. Aceptaba un `canonical` leído como `KindAbsolute`, sin separar `\|version`, y un `uri` leído como `KindCanonical`. | **Corregido.** La lectura sale del tipo del nodo y de la herencia del modelo (`rawNode.canonical`, `isCanonicalType`): canonical separa `\|version` (R4 §3.1.1.4.12, «canonical»); uri y los demás usan la gramática literal (ADR-002). Test: `TestSpecReferenceTypeReading` (los dos cruces y un `uri` con barra, más sus lecturas válidas). Mutaciones: S12 (producción lee el canonical como literal; ahora la detecta `TestSourceCompleteness` sola) y S13 (el oráculo vuelve a aceptar las dos lecturas). |
| R10-2 | media | `refRequired` exigía una referencia si `identifier` tenía cualquier propiedad. Un Identifier con solo `type.text` no da clave para `:identifier`; producción devuelve 0 referencias, correcto, y el oráculo lo rechazaba. | **Corregido.** Se exige solo si `identifier.system` o `identifier.value` no están vacíos (R4 §3.1.1.4.12, «:identifier»). Test: `TestSpecReferenceWithoutKey` (`Patient.generalPractitioner.identifier.type.text`). Mutación: S14 (vuelve a exigir con cualquier propiedad). |

### 8.11 Ronda 11 de code review (01-11-2026, Codex)

Es la segunda ronda sobre el diseño del §8. No converge: Codex dejó dos hallazgos medios del oráculo, confirmados con sondas en R4, R4B y R5 (`review11_probe_test.go`, en la copia de la ronda 11). Producción no tiene defectos: la mutación de producción equivalente al R11-2 la detecta `TestGeneratedResources`.

| Id | Severidad | Hallazgo | Sonda | Resolución |
| --- | --- | --- | --- | --- |
| R11-1 | media | `tokenRequired` exige un token de un ContactPoint sin `value` (`{"system":"phone"}`). `value` es opcional, y sin él no hay token. Producción da cero, que es lo correcto, y el oráculo lo rechaza. | `TestRoundElevenContactPointWithoutValue` | Confirmado. |
| R11-2 | media | `tokenMatches` deja que un Coding sin `system`, `code` ni `display` justifique una fila con el texto que hereda del CodeableConcept, así que acepta dos filas donde corresponde una. | `TestRoundElevenConceptDuplicate` | Confirmado. |

Las rondas 10 y 11 encontraron, uno por uno, casos borde de las reglas por tipo del oráculo de tokens y referencias. Para no seguir así, antes de la ronda 12 (el tope) las reglas se auditan **sistemáticamente** contra la tabla de §3.1.1.4.10 (token) y §3.1.1.4.12 (reference). Cada tipo de dato y cada combinación de campos presentes o ausentes llevan un caso a mano con su sección.

### 8.12 Tabla de auditoría de las reglas de tokens y referencias (01-11-2026)

Se armó desde la especificación, no desde `adr001.go`: R4 search.html §3.1.1.4.10 (token) y §3.1.1.4.12 (reference), references.html §2.3 y bundle.html §3.3.1.4.2. Cada fila es un caso a mano en `source_rules_unit_test.go` (`TestSpecTokenTable`, 37 filas; `TestSpecReferenceTable`, 35 filas; más `TestSpecCodeableReferencePartGivesNoToken`), en R4, R4B y R5. Cada fila: el índice correcto pasa, cada fila de menos falla, una inventada y una repetida fallan. Los esperados están escritos en el test; después se compararon con la salida de producción, con una sonda descartable, y coincidieron todas las filas con un elemento de `Patient` que las lleva (sin diferencias de producción).

**Token (§3.1.1.4.10).** La tabla de tipos: Coding y CodeableConcept dan system y code, Identifier da system y value, ContactPoint da solo value, y code, boolean, string y uri dan su valor, sin system. `:text` busca en `CodeableConcept.text`, `Coding.display` e `Identifier.type.text`; `:of-type`, en `Identifier.type.coding` (system y code).

| Tipo | Campos | Filas que exige |
| --- | --- | --- |
| code, boolean, string, uri | el valor | 1, con `Code` = valor (`true` o `false` en boolean) |
| Coding | system, code, display | 1 si hay alguno de los tres (display, para `:text`); 0 con solo `version`, `userSelected` o vacío |
| CodeableConcept | text, coding[] | 1 por cada Coding que da fila, con `Text`; si ninguno da fila y hay `text`, 1 solo con `Text`; 0 sin `text` y sin Coding con fila. Un Coding sin system, code ni display no da fila, aunque herede el texto (R11-2). Dos Coding iguales dan 2 |
| Identifier | system, value, type.text, type.coding | 1 si hay system, value o `type.text`; `Types` = los `type.coding` con system o code; 0 con solo `type.coding`, `use` o `period` |
| ContactPoint | value | 1 con solo `Code` = value; 0 sin `value`, aunque haya `system` (R11-1) |
| CodeableReference (R4B, R5) | concept, reference | las del `concept` como CodeableConcept; el `reference`, aunque traiga `display`, no da token |

**Reference (§3.1.1.4.12).**

| Forma | Filas |
| --- | --- |
| `Type/id[/_history/v]` | 1, relative, con Type, ID y Version |
| `[base/]Type/id[...]` absoluta | 1, absolute, con Type, ID y Version si cumple la gramática; si no, absolute sin ellos |
| `urn:uuid:`, `urn:oid:` | 1, URN; otro `urn:` es absolute |
| `#id`, `#` | 1, contained (sin Type); `#` con id fuera de la gramática, unknown |
| condicional, `?` o `#` en la URL | 1, unknown |
| `Reference.type` | completa Type solo si es un tipo de recurso y la lectura no es contained ni unknown |
| `identifier` con system y/o value | 1, logical (con Type si es de recurso); con reference, la misma fila con el identifier |
| `identifier` sin system ni value, o Reference solo con `display` o `type` | 0 (R10-2) |
| canonical `url\|version` | 1, canonical, con Version si la trae |
| uri | 1, con la gramática literal; un `\|` no separa versión |
| elemento de tipo Resource | 1, resource, con Type e ID |
| CodeableReference (R4B, R5) | el `reference` da 1 fila; el `concept` ninguna |

**R4B y R5.** Las filas de token y de reference son las mismas. R4B y R5 agregan CodeableReference, y R5 agrega `id` a la tabla de tipos del token (`Resource.id` es `id` en R4B y R5, `string` en R4: ya lo cubre `Token.Kind`). **Diferencia sin cubrir, solo R5:** §3.2.1.5.5 dice que `:text` también busca en `Identifier.assigner.display`. R4 y R4B solo nombran `type.text`. Ni producción ni el oráculo lo exigen: un Identifier con solo `assigner.display` da 0 filas. No se corrigió (producción); queda como pendiente para una decisión, y no se encontró un ejemplo oficial que lo ejerza.

**Qué cambió.** De las 72 filas, cuatro cambiaron una regla de `source_rules_test.go`; todas eran del oráculo.

| Fila | Antes | Ahora | Mutación |
| --- | --- | --- | --- |
| ContactPoint solo con `system` (R11-1) | `tokenRequired` exigía un token | exige `value` | S15, por `TestSpecTokenTable` |
| CodeableConcept con `text` y un Coding solo con `version` (R11-2) | `tokenMatches` aceptaba una segunda fila con el texto heredado | un Coding sin system, code ni display no da fila | S16, por `TestSpecTokenTable` |
| CodeableReference con un `reference` con `display` | `tokenRequired` y `tokenMatches` lo leían como fuente de token (hallazgo nuevo de la auditoría) | el `reference` no da token | S17 (`TestSpecTokenTable` y `TestSpecCodeableReferencePartGivesNoToken`) y S18 (la segunda) |

Se quitó de `tokenRequired` un bloque redundante que se había agregado para el Coding (sin efecto: lo cubre el resto de la regla).

**F33 y C91** (no aplicaban desde la ronda 10). F33, ahora: el oráculo acepta también la lectura del canonical sin su versión (`{{Kind: canonical, URL: url, Version: version}, {Kind: canonical, URL: url}}`); la detecta `TestSpecReferenceTypeReading`, con un caso nuevo «canonical keeps its version». C91: `refRequired` no exige el elemento Resource (`if false {`); la detecta `TestSpecReferenceTable`. Un chequeo textual del `old` de las 355 mutaciones no encuentra ninguna sin aplicar. Las nuevas y las dos reubicadas se aplicaron a mano en el repo (solo `TestSpec*`) y todas se detectaron.

**`TestSourceCompleteness`** sobre los ejemplos oficiales y los generados (con packages): sin fuentes sin explicar. **Defectos de producción:** ninguno.

**Pendiente para decisión del usuario (fuera del 004).** R5 §3.2.1.5.5.13 dice que `:text` sobre token y reference busca en el texto asociado, «for example, `CodeableConcept.text`, `Coding.display`, `Identifier.type.text`, or `Identifier.assigner.display`». R5 agrega además `:text` para reference (`Reference.display`, §3.2.1.5.5). Hoy ni producción ni el oráculo indexan `Identifier.assigner.display` ni `Reference.display`. La lista es ilustrativa («for example»). Va en un incremento de token y reference, versionado (solo R5), no en el 004.

### 8.13 Ronda 12 de code review (01-11-2026, Codex)

Es la tercera ronda sobre el diseño del §8, el tope del proceso. No converge: Codex dejó dos hallazgos medios, confirmados con sondas en R4, R4B y R5 (`review12_probe_test.go`, en la copia de la ronda 12). Por el tope, se consulta al usuario.

| Id | Severidad | Hallazgo | Sonda | Estado |
| --- | --- | --- | --- | --- |
| R12-1 | media | `literalRef`, el lector del oráculo, no admite segmentos vacíos en la base (`http://example.org/fhir//Practitioner/p1/_history/v1`). La expresión regular de §2.3.0.2 los admite (`[...]*\/`). Producción lo indexa bien y el oráculo lo rechaza. | `TestRoundTwelveEmptyBaseSegment` | Confirmado: defecto del oráculo. |
| R12-2 | media (rebajado) | La sonda de Codex usa una URL **absoluta** con fragmento (`http://example.org/fhir/Organization/o1#gp1`), y R5 §2.1.3.0.10 dice que eso nunca es posible («never possible … by absolute or versioned reference»): ahí la advertencia de producción es correcta. Con la forma **relativa**, que es válida (`Organization/o1#gp1`, el ejemplo de §2.1.3.0.10), producción en R4, R4B y R5 guarda la fila con `Kind: unknown`, sin tipo ni id, y advierte. El oráculo no lo ve porque comparte la gramática de ADR-002. Sonda propia: `TestRoundTwelveRelativeContained`. | Confirmado en la forma relativa. Es una decisión de diseño de ADR-002 (qué tipo e id indexar para un contenido de otro recurso), del ámbito de reference, no del 004. |

Resolución del 01-11-2026: R12-1 corregido en el oráculo (`literalRef` admite segmentos vacíos en la base, sin tocar las restricciones del host ni del sufijo), con la fila «absolute with an empty base segment» en `TestSpecReferenceTable` (R4, R4B y R5) y la mutación S19 (vuelve a exigir segmentos no vacíos; la detecta `TestSpecReferenceTable` en las tres versiones, verificada a mano). R12-2 no se corrige: `TestSpecContainedInAnotherResourceIsUnknown` documenta la lectura actual (`Organization/o1#gp1` y la forma absoluta con fragmento, ambas `unknown` con advertencia) en R4, R4B y R5.

### 8.14 Cierre (01-11-2026)

**Qué quedó.**
- **Producción:** `composite.go` (una entrada por elemento, valores por componente, `Unsupported` desde `New` para lo que no resuelve), `near` en la ADR-001 (`Location.position`, decimales exactos) y la corrección de `str()` en `adr001.go` (`GetCollectionWithType`: el «3999» ya no se lee como fecha, ronda 7). `contains` y `section-text` (R5) en `Unsupported` (D3).
- **Verificación:** la referencia de corrección es la especificación (§8). `TestSourceCompleteness` y `TestSourceValues`, la tabla de auditoría a mano (`TestSpecTokenTable`, `TestSpecReferenceTable`, 72 filas y la del R12-1) y los oráculos de composites (`composite_*_test.go`). `server` es informativo: `TestDiffAgainstServerExtractor` y `testdata/server-diff.json`, sin clasificadores.
- **Mutaciones:** `make mutations` completo tras el cierre (1 worker, sin reutilizar caché): todas detectadas, 356 juzgadas en `docs/evidence/2026-11-01-1332-mutations.md`. `make check` y `make check-packages` en verde, reporte en `docs/evidence/2026-11-01-1419.md`.
- **Documentos:** DESIGN §4 (salida de composite y special), §5 (qué se tomó, mejoró y descartó de `server` y HAPI), §7 (composites por elemento, `server` sin filas de composite, el «3999»); ADR-001 (filas composite y special), ADR-002 (oráculo, base con segmentos vacíos, contenido en otro recurso); `CLAUDE.md` (estructura). Ninguna ADR ni DESIGN describía `perElement` ni las clases eliminadas como vigentes; solo la ADR-002 citaba `diff_server_test.go`, corregido. `tools/serverdump/main.go` sigue volcando `Root` y `raw` de `server`; el diferencial lee solo los campos de la clave.

**Evidencia por comando (01-11-2026).**
- `make check`: verde (gofmt, vet con y sin `-tags hl7`, tests, `TestCanonicalizerIsConcurrent` con `-race`).
- `SEARCHINDEX_PACKAGES=$PWD/.cache/packages go test -count=1 -run '^(TestSource|TestSpec)' .`: ok, 24 s y 0,88 GB de RSS (`/usr/bin/time -l`).
- S19 aplicada a mano (solo `TestSpecReferenceTable`): falla en R4, R4B y R5; sin la mutación, pasa.
- No corridos en el cierre: `make mutations`, `make hl7`, `make check-hl7`, `make check-server-diff`.

**Pendientes: pasan a un incremento futuro de reference y token.**
1. **R12-2:** recurso contenido en otro recurso (`Organization/o1#gp1`, R5 §2.1.3.0.10): qué tipo e id indexar (ADR-002).
2. **`:text` de R5** sobre `Identifier.assigner.display` y `Reference.display` (§3.2.1.5.5), solo R5 y versionado (§8.12).
3. **HAPI como referencia externa de corrección**, con target propio y el límite de 2 JVM (§8.2).

Siguiente incremento según la carta: el 005 (benchmark y adopción por el núcleo).
