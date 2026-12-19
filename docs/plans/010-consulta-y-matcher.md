# Plan 010 — Modelo de consulta y matcher en memoria (`searchindex/query`, D-3.1)

**Estado:** v4, después de las rondas adversariales 1, 2 y 3 (10, 5 y 3 hallazgos, §6.2 a §6.4). La ronda 3 no convergió y no hubo ronda 4 (regla de 3 rondas). **Aprobado por el usuario el 09-12-2026 con las correcciones de la ronda 3** (§6.5). Sin código.

**Fuentes:**
- `NUCLEO.md` §2 (principio 6: la unidad de completitud es el par tipo de parámetro y versión) y §10. La referencia de `searchindex` es la especificación núcleo; HAPI queda pendiente como referencia externa.
- `nucleo/LINEAMIENTOS.md`:
  - §3: el parser de valores de consulta va en `searchindex` y tiene que ser idéntico al de la escritura;
  - §3 y D-3.1: el modelo de consulta y el matcher, en el subpaquete `searchindex/query`;
  - §4.6: la completitud por tipo y versión, sin ensanchamiento silencioso;
  - D-3.5: lo que depende de terminología queda fuera solo si se cambia la carta;
  - D-3.9: `comparator`, ¿declaración o restricción?
- `nucleo/revision/06-busqueda.md`: la revisión del legacy, la especificación y la lista tomar, mejorar o descartar.
- La especificación: R4 `search.html` §3.1.1.4 y §3.1.1.5, R4B igual, y R5 `search.html` §3.2.1.5. Las secciones exactas van en cada test y en las ADR.

**Decisiones del usuario (09-12-2026):**
- **Alcance:** filtros sobre un recurso. Las cadenas, `_has`, `_include`, `_sort`, la paginación y los compartimentos necesitan otros recursos y van al 011.
- **Terminología:** `:in`, `:not-in`, `:above` y `:below` de token entran con una interfaz inyectada. Sin la interfaz, se responde con un error explícito, nunca con un ensanchamiento.

## 1. Revisión previa

### 1.1 El legacy (`gofhir/server`, congelado)

- **Matcher en memoria** (`internal/subscription/criteria.go:371-540`). **Se descarta:**
  - vuelve a evaluar FHIRPath sobre el JSON, en vez de usar el índice de la escritura;
  - compara las fechas, los números y las cantidades como texto (`EqualFold`), sin intervalos ni prefijos;
  - `:exact` pasa a minúsculas;
  - de un CodeableConcept solo mira `coding[0]`;
  - una referencia casa por sufijo (`123` casa con `Practitioner/123`);
  - los parámetros que no sabe evaluar van a la base de datos, con otra semántica.
- **Parser** (`internal/search/parser.go`):
  - se mejora la idea de un modelo independiente del motor;
  - se descartan la tabla de modificadores de R4 aplicada a R5 (`:41-68`), los prefijos escritos en el código (`:621-637`) y las tres copias del parseo de valores (06 §2.4.11).
- **Escapes** (`internal/search/escape`). **Se toman con sus tests y su fuzzing** (06 §5): son correctos y están probados.
- **Casos borde del legacy que se conservan** (06 §2.5):
  - `:not` con OR significa «ninguno de», e incluye los recursos sin valor;
  - `|code`, `sys|` y `code`;
  - los escapes y la barra ilegal;
  - fechas: `gt`/`lt` no son `sa`/`eb`, `eq` es el intervalo de la precisión, y `ap`.
- **Ensanchamientos silenciosos que no se pueden repetir** (06 §2.2): `:not` con varios valores, `:of-type` mal formado, `subject:Patient=123` sin el tipo, `:identifier=|` sin condición, `:missing=bogus` leído como `false` y un composite mal formado.

### 1.2 La especificación (lectura del 09-12-2026)

- **Modificadores.**
  - R4 y R4B: §3.1.1.4.4, y por tipo en §3.1.1.4.8 a §3.1.1.4.18. Composite no admite modificadores (§3.1.1.4.17).
  - R5: §3.2.1.5.5.1 a .16, con una tabla por tipo. Agrega `:code-text`, `:text-advanced`, `:contains` sobre uri, y `:text` y `:not-in` sobre reference. Varios llevan la marca TU.
  - R5 limita `:missing` a date, number, quantity, reference, string, token y uri, con valor `true` o `false`. Admite un solo modificador por parámetro.
- **Prefijos.**
  - R4 §3.1.1.4.5, R5 §3.2.1.5.6. Solo number, date y quantity, con `eq` por defecto.
  - `ap` vale el 10% del valor; en fechas, el 10% de la distancia hasta ahora.
  - R5 agrega «prefixes always test against values present in elements» y corrige la redacción de `eb` («does overlap not with» en R4).
- **Number:**
  - la precisión es implícita: `100` es `[99.5, 100.5)`;
  - los comparadores ignoran esa precisión.
  - Diferencia entre versiones: R4 y R4B dicen que `1e2` es `[95, 105)` y R5 dice `[50, 150)`.
- **Date:** el valor es un intervalo según su precisión. Sin zona, rige la del servidor; aquí, la del tenant (ADR-008). R5 agrega fracciones de segundo, marcadas TU.
- **String:** sin distinguir mayúsculas ni acentos. Por defecto «es igual o empieza con»; `:contains` y `:exact` como en la especificación.
- **Token:**
  - las formas son `code`, `sys|code`, `|code` y `sys|`;
  - es literal: no hay subsunción sin `:above` o `:below`;
  - `:not` incluye los recursos sin valor.
- **Reference:**
  - las formas son `[id]`, `[type]/[id]` y una URL absoluta, y la forma relativa coincide con la absoluta equivalente;
  - `:[type]` y `:identifier`;
  - R5: una entrada sin versión coincide con una referencia versionada; además, `[type]/[id]/_history/[v]` y `url|version` (TU).
- **Quantity:** `value`, `value|system|code` y `value||code`. Con un sistema, la comparación es precisa y puede ser canónica.
- **Uri:** coincidencia exacta, que distingue mayúsculas y acentos. `:above` y `:below` aplican a URL, no a URN, y en R5 operan por segmentos de ruta.
- **Composite:** los componentes se separan con `$`, sin modificadores.
- **AND y OR:**
  - repetir un parámetro es AND y la coma es OR;
  - el modificador aplica a todos los valores del OR y el prefijo solo al valor que lo lleva;
  - los escapes son `\,`, `\|`, `\$` y `\\`, iguales en las tres versiones.
- **`:missing`:**
  - `true` también casa con un elemento que solo trae extensiones;
  - `:missing=true` junto a un valor del mismo parámetro da vacío;
  - `:not` niega el conjunto, no cada entrada.

### 1.3 Mediciones en los packages (09-12-2026)

| | R4 | R4B | R5 |
| --- | --- | --- | --- |
| date/number/quantity con `comparator` | 142 de 147 | 139 de 144 | 103 de 103 |
| Prefijos de `comparator` | los 9 en todos | los 9 en todos | los 9 en todos |
| `SearchParameter.modifier` | 1 (`missing`) | 1 | 1 |
| `special` | 2 (`_filter` sin expression, `Location-near`) | 2 | 11 |

Los 5 de R4 y R4B sin `comparator`:
- cuatro son los `codesystem-extensions-*` y `valueset-extensions-*` sin `base`, que no entran al catálogo desde el 009;
- el quinto es `Patient-age`, sin `expression`.

En los packages núcleo, entonces, **todo parámetro indexable trae `comparator` con los 9 prefijos**, y D-3.9 solo importa para las guías. La tabla de modificadores no se puede leer del package (1 de 1.400): es prosa y va con ADR.

### 1.4 Lo que `searchindex` ya tiene para la consulta

- `Index`, con lo que el matcher necesita:
  - `String.Exact` y `String.Normalized`;
  - `Token.Display`, `Token.Text` y `Token.Types`, para `:text` y `:of-type`;
  - de cada referencia, `Kind`, `Type`, `ID`, `Version`, `URL` y su identifier;
  - `DateRange` con su precisión;
  - `Number` con `Integer` y su escala;
  - `Quantity`, con `Comparator`, `Range` y su forma canónica;
  - `Composite`, con una entrada por elemento;
  - `Coordinates`.
- `ParseReference`, `NormalizeString`, `DateValue.Range` (plan 008, sin la gramática del texto) y `QuantityCanonicalizer`.
- `internal/gen/valueset.go`: la composición de ValueSet de la ADR-006. Sirve para el fake de terminología de los tests.

## 2. Decisiones de diseño

**D1. Dónde vive cada pieza.**
- **El parser de valores, en `searchindex`:** fecha, número, cantidad, token, referencia y uri desde el texto de la consulta, con la misma aritmética que `Extract`. La gramática de fechas va sobre `DateValue`.
- **El modelo de consulta y el matcher, en `searchindex/query`.**
- **Los escapes, en `searchindex/query/escape`**, tomados del legacy con sus tests.

**D2. Datos que hoy faltan y que entran antes del matcher (010a; hallazgos 2 y 3).**
- `SearchParameter` gana `Comparator []string` y `Modifier []string`, leídos del package en `FromContext`, en `Data` y en los embebidos. La huella cambia. El dorado de `Extract` no cambia por esto.
- El `Index` gana dos campos, para `:text` de R5:
  - `Reference.Display`, de `Reference.display` (§3.2.1.5.5.13, TU sobre reference);
  - el texto de `Identifier.assigner.display` en el token de un Identifier (§3.2.1.5.5.13).
  Los dos se extraen en las tres versiones, porque el índice es el mismo, y solo los usa `:text` de R5.
- **Entradas nuevas (ronda 2, hallazgo 3).** Hoy una referencia con solo `display` y un Identifier con solo `assigner.display` no producen entradas (`adr001.go:154` y `:327`). Pasan a producirlas:
  - la referencia, con un `ReferenceKind` nuevo para el texto, que no casa con ninguna forma de id ni de URL;
  - el Identifier, con una entrada de token sin sistema ni código.
  Se actualizan las guardas de la ADR-001 y los oráculos de fuente (`refRequired`, `source_rules_test.go:423`).
- **Advertencias con una clase (ronda 2, hallazgo 1).** `Warning` gana `Kind`, un campo aditivo:
  - `no-value`: un elemento presente sin valor, por ejemplo con solo extensiones (`data-absent-reason`). Es una ausencia conocida;
  - `incomplete`: un error de evaluación, o un valor que no se pudo leer y se perdió, también cuando la entrada se armó con el resto (la envolvente de un Timing sin un event ilegible);
  - `note`: el valor está completo y la advertencia es informativa, como `reasonInvalidForm` y `reasonNoZone`, que conservan el intervalo (ronda 3, hallazgo 1).
  El matcher decide por `Kind` y nunca por el texto de `Reason`. Las razones que mezclan causas (`SampledNoData`, `RangeNoBound`) se separan en una por causa. `TestWarningKinds` recorre todas las razones y falla si alguna no tiene clase.
- **El dorado** cambia por los campos nuevos, las entradas nuevas y `Warning.Kind`. Se revisa el diff completo, y cada diferencia pertenece a una de esas tres clases.
- La ADR-001 se actualiza.

**D3. `Parse` resuelve todo lo que depende de la consulta.** `query.Parse(defs searchindex.Definitions, unsupported []searchindex.Unsupported, resourceType string, params []Param, opts ...ParseOption) (Query, error)`.
- `Param` es una clave y un valor ya decodificados del porcentaje, en el orden de la URL.
- Las opciones son:
  - `Location`, la zona del tenant;
  - `Now`, para `ap` de fechas;
  - `Base`, las URL base del servidor, para la equivalencia entre referencias relativas y absolutas.
- Los intervalos de fecha se calculan en `Parse` con `DateValue.Range`. `ErrNoLocalTime`, `ErrNoLocalDay` y `ErrZoneData` salen de `Parse`, y `Match` no los ve (hallazgo 8).
- `Query` tiene `Filters []Filter`, combinados con AND; cada `Filter` tiene `Values`, combinados con OR, ya parseados con su prefijo.

**D4. Cada clave de la entrada termina en uno de cuatro lugares (hallazgo 7). Ninguna se pierde.**
1. **Un `Filter`.**
2. **`Query.Unknown`:** el código no existe para el tipo en `Definitions`. Conserva la clave, el modificador y los valores tal como vinieron, para que el núcleo informe lo ignorado (`Prefer: handling` es suyo). `Match` no lo usa: no es un filtro.
3. **`ErrAmbiguous`:** el código tiene un conflicto sin resolver (`Definitions.Conflicts`, `ConflictUnresolved`). No se trata como desconocido.
4. **Un error tipado** (`errors.Is`):
   - un valor mal formado;
   - un modificador que no admite el tipo en esa versión;
   - un prefijo que no admite el parámetro (D6);
   - `:missing` con un valor distinto de `true` o `false`;
   - un parámetro sin `expression` o que el extractor dejó en `Unsupported`;
   - una cadena, `_has` o un parámetro de control (`ErrNotInThisIncrement`, que van al 011);
   - un modificador con estado «error» en la ADR-010.
`Parse` procesa todas las claves, aunque alguna falle (ronda 2, hallazgo 5):
- devuelve `Query` junto con `Errors []KeyError`, un error por clave con su posición, y `error`, que es `errors.Join` de esos errores;
- una `Query` cuyo parseo falló no se puede pasar a `Match`, que lo rechaza.
El invariante, que verifica un test, es: claves de la entrada = claves en filtros + claves en `Unknown` + claves con error.

**D5. Tabla de modificadores por tipo y versión: ADR-010, excepción a la regla 5.**
- Un solo archivo, con una fila por modificador, tipo y versión, y la sección de cada fila.
- Cada fila tiene uno de estos estados:
  - **en el 010**;
  - **terminología** (D9);
  - **011**: necesita otros recursos, como `:above` y `:below` sobre referencias circulares (§3.1.1.4.14) o `:iterate`;
  - **error**: el resultado lo define la implementación, como `:text-advanced`.
- `:below` sobre un canonical (R5 §3.2.1.6.2, R4 §3.1.1.4.13) va en dos filas (ronda 2, hallazgo 4):
  - **sin versión en la consulta**, casa con todas las versiones de esa URL. No necesita conocer el esquema de versiones y entra en el 010;
  - **con una versión parcial** (`|1`), la comparación depende del esquema de versiones del recurso destino (R5 §3.2.1.5.5.2.2), y conocerlo exige leer otro recurso. Va al 011, con un resolvedor. En el 010 da error tipado, lo que cumple «SHALL be either ignored or rejected».
- Los TU de R5 entran si su regla es determinista (`:code-text`, y `:text` sobre reference) y quedan marcados en la ADR.
- `:not-in` sobre reference da un error tipado (ronda 3, hallazgo 3). La tabla de R5 §3.2.1.5.5 lo lista para reference, pero §3.2.1.5.5.11 solo lo define para token, como pertenencia de un coding a un ValueSet. La contradicción se registra en la ADR-010 y se reporta como observación a HL7 (principio 10).

**D6. Prefijos desde `SearchParameter.comparator`: ADR-011 (hallazgo 3).**
- Si el campo está presente, es una restricción: un prefijo que no lista es un error.
- Si falta, no se admite ningún prefijo explícito; solo la igualdad implícita. La base es la definición del elemento en la StructureDefinition de SearchParameter de las tres versiones: «If no comparators are listed, clients should not expect servers to support any comparators».
- En los packages núcleo no hay ningún parámetro indexable sin `comparator` (§1.3).
- La ADR fija además:
  - la aritmética de cada prefijo sobre intervalos;
  - `ap`: el 10%, y en fechas con el `Now` de `Parse`;
  - la precisión implícita de number, con `1e2` como dato por versión (R4 y R4B `[95, 105)`, R5 `[50, 150)`);
  - cómo casa una cantidad guardada con `comparator` (`<5`) o como `Range`.

**D7. `:not` con varios valores, por versión (hallazgo 1).**
- **R4 y R4B** (§3.1.1.4.10): «Reverse the code matching … return all resources that do not have a matching item», con la negación «applies to the set». Sobre un OR, eso es «ninguno de los valores».
- **R5** (§3.2.1.5.5.10): «do not have any matching value» por valor, y advierte que con un OR «the union … will always contain all records». Es la unión de las negaciones, y no recomienda usarlo.
- **Decidido (usuario, 09-12-2026):** seguir el texto de cada versión, con la diferencia en la ADR-010 y tests derivados de ambas reglas.
- **Solo `:not` (ronda 2, §6.16):** la regla del conjunto es del texto de `:not`; `:not-in` con un OR es la unión de las negaciones por valor en todas las versiones.

**D8. El matcher.** `query.Match(res searchindex.Result, q Query, opts ...MatchOption) (bool, error)`.
- Recibe el `Result`, no solo el `Index`, para conocer las advertencias por parámetro (hallazgo 4).
- Los filtros van con AND y los valores con OR.
- **Completitud.** La decide `Warning.Kind` (D2):
  - `no-value` es una ausencia conocida: `:missing=true` casa, como pide R4 §3.1.1.4.18 y R5 §3.2.1.5.5.9 («elements present only with extensions»);
  - `incomplete` significa que el `Index` de ese parámetro puede estar incompleto o tener entradas armadas con datos parciales. Todo filtro sobre ese parámetro da `ErrIndeterminate`, positivo o negativo (ronda 3, hallazgo 2). Es la regla conservadora: un `true` tampoco es seguro, porque la entrada puede ser una envolvente parcial;
  - `note` no cambia nada.
- `:missing=true` casa si el parámetro no tiene entradas y no tiene advertencias `incomplete`. Junto a un valor del mismo parámetro, la consulta no casa (§1.2).
- **Referencias** (hallazgo 5):
  - sin `Base`, una referencia relativa y una absoluta no son equivalentes, y una URL absoluta casa solo de forma literal;
  - con `Base`, se aplica la equivalencia de R4 §3.1.1.4.12 y R5 §3.2.1.5.11;
  - las reglas de versión de R5 son dato por versión: una consulta sin versión casa con una referencia versionada, y una absoluta no casa con una relativa versionada;
  - el test cubre el mismo tipo e id en dos servidores.
- **Composite:** una misma entrada tiene que casar en cada componente, sin modificadores.
- `error` solo sale de `ErrIndeterminate` o de la terminología.

**D9. Terminología.** Una interfaz opcional, `query.Terminology`, que se pasa como `MatchOption`:
- `InValueSet(ctx, valueSet, system, code) (bool, error)`;
- `Subsumes(ctx, system, ancestor, code) (bool, error)`.
Sin la interfaz, `:in`, `:not-in`, `:above` y `:below` de token dan `ErrNoTerminology`, lo mismo que una falla de la interfaz. Los tests usan un fake desde los ValueSet y CodeSystem del package, con la composición de la ADR-006.

**D10. `near`** (special, `Location.position`): en el 010 queda con estado «error». Su distancia y sus unidades necesitan una decisión propia, en el 011. Decidido por el usuario el 09-12-2026.

**D11. Dos etapas, con un solo plan (hallazgo 10 y §5).**
- **010a:**
  - D2, el subpaquete `escape` y el parser de valores;
  - `Parse` con D3 a D7, y la ADR-010 y la ADR-011;
  - los criterios 1, 5, 6 y 9, y la parte de `Parse` de los criterios 7 y 8.
- **010b:** `Match` (D8 y D9) y el resto de los criterios.
- Cada etapa tiene su code review hasta converger.

## 3. Alcance

**Entra:**
- lo de D2;
- el parser de valores en `searchindex`;
- `query.Parse`, `query.Match` y el subpaquete `escape`;
- la ADR-010 y la ADR-011, y la ADR-001 actualizada;
- los 8 tipos con `expression`: number, date, string, token, reference, composite, quantity y uri, más `_id`, `_lastUpdated`, `_tag`, `_profile`, `_security` y `_source`;
- las tres versiones.

**Queda fuera:**
- cadenas, `_has`, `_include`, `_revinclude`, `_sort`, `_count`, `_total`, `_summary`, `_elements`, paginación y compartimentos, que van al 011;
- `:text-advanced`, `_filter`, `_text`, `_content`, `_list` y `_query`, que dan error;
- `near` (D10);
- el SQL, que es del núcleo;
- la comparación con HAPI, pendiente en la carta y con la JVM (máximo 2). Va en un target aparte cuando se abra.

**Dependencias nuevas:** ninguna. Los escapes se copian del legacy, con licencia MIT y del mismo autor.

## 4. Criterio de salida y tests

1. **Matriz de completitud** (`TestModifierMatrix`). Para cada fila de la ADR-010, en cada versión:
   - si está en el 010: un caso que casa y otro que no;
   - si es de terminología: uno con el fake y uno sin la interfaz;
   - si es del 011 o da error: el error tipado.
   Una fila que falta en la tabla hace fallar el test.
2. **Casos de la especificación escritos a mano** (`TestSpec*`). Cada uno cita su sección y su versión, y el esperado sale del texto. Cubren:
   - los ejemplos de cada sección: `100` y `1e2`, `2015-08-12`, `sys|`, `|code`, `code:text=headache` contra «Acute headache», `:not` con OR en cada versión, `:missing` con un valor, los escapes, `subject:Patient=123`, `questionnaire:below` sin versión y el error con `|1`, `:text` de R5 sobre una referencia con solo `display` y sobre un Identifier con solo `assigner.display`, y la referencia relativa contra la absoluta con y sin `Base`;
   - los bordes del intervalo para cada prefijo;
   - las formas que no salen de un `eq` sobre un valor: Period abierto, Timing, Range y cantidad con `comparator` (hallazgo 9).
3. **Oráculo independiente del índice** (hallazgo 9):
   - Fuente: los ejemplos oficiales, Synthea y los generados, en las tres versiones.
   - El esperado sale de leer el JSON del recurso con los oráculos de fuente del repo (`source_rules_test.go`, que no usan `Extract`), aplicando la regla de la especificación.
   - Lo que `Extract` omite también genera pruebas: un valor que el oráculo ve y el índice no tiene hace fallar.
   - La cobertura se mide y se informa por tipo, modificador, forma del valor y versión, con negativos certificados: consultas que el oráculo da por vacías.
   - Hacen falta cientos de casos por versión.
4. **Acuerdo entre escritura y lectura** (`TestRoundTrip`). Es un test de acuerdo, no de corrección:
   - cada valor del índice, escrito como consulta por un formateador que no usa el parser, tiene que casar con su recurso;
   - solo aplica a las formas con un `eq` equivalente; el resto se cubre en el criterio 2.
5. **Metamórficos:**
   - `q AND f ⊆ q`;
   - partir un OR en dos consultas y unir sus resultados da lo mismo que el OR, salvo `:not` (D7);
   - el orden de los parámetros no cambia el resultado;
   - escapar un valor y leerlo de vuelta da el mismo valor;
   - `:not=v` es el complemento de `=v` cuando el parámetro tiene a lo más una entrada y ninguna advertencia;
   - R4 y R4B dan lo mismo.
6. **Fuzzing:** `FuzzParse` y `FuzzEscape`. Nunca un pánico, y el invariante de D4 se cumple siempre.
7. **Sin ensanchamiento** (`TestNoSilentWidening`):
   - toda forma inválida de 06 §2.2 que aplica a un recurso da error;
   - una extracción `incomplete`, total o parcial, nunca da `true` ni `false` en `:missing`, `:not` ni `:not-in`;
   - `birthdate:missing=true` casa con `_birthDate` que solo trae una extensión, en las tres versiones;
   - `date=2020-01-15` sobre un Timing con `["2020-01-15","bad"]` da `ErrIndeterminate`.
8. **Mutaciones** en `scripts/mutations.py`, todas detectadas:
   - `ge` por `gt`, y `sa` por `gt`;
   - quitar la precisión implícita;
   - ignorar el sistema del token;
   - `:not` con la regla de la otra versión;
   - `:missing=true` con un valor que no da vacío;
   - ignorar `:[type]`;
   - `:exact` en minúsculas, y `:contains` como prefijo;
   - un composite que casa por componentes de entradas distintas;
   - `1e2` con la regla de la otra versión, y `ap` con otro porcentaje;
   - una fila borrada de la ADR-010, y un modificador de R5 aceptado en R4;
   - la terminología ausente como `true`;
   - un escape mal partido;
   - la advertencia ignorada en `:missing`;
   - `Comparator` vacío tratado como «todos»;
   - una clave de la entrada perdida, que rompe el invariante de D4;
   - `Base` ignorada;
   - `Reference.Display` sin extraer;
   - `:not-in` con una extracción `incomplete`;
   - `Warning.Kind` ignorado (`no-value` leído como `incomplete`, y al revés);
   - una clave con error que no se cuenta en `Errors`;
   - un positivo aceptado sobre un parámetro `incomplete`;
   - `note` leído como `incomplete`.
9. **Costo** (hallazgo 10): `BenchmarkParse` y `BenchmarkMatch` por versión, en procesos separados, con RSS y duración.
   - Las cargas son fijas y reproducibles: las consultas del criterio 3 sobre los ejemplos oficiales, con la proporción de aciertos informada, una consulta de un filtro y otra de cinco filtros con OR de tres valores.
   - Se miden por separado la construcción del fake de terminología, el parseo y el matching, con el número de llamadas a la terminología.
   - Va en `make bench`.
10. **ADR:** la ADR-010, la ADR-011 y la ADR-001 actualizada, con su «Verificación».
11. `make check`, `check-packages` y `check-hl7` en verde. El dorado cambia solo por las tres clases de D2, con el diff revisado.

## 5. Riesgos

- **El matcher es el oráculo del SQL:** un error suyo lo hereda el núcleo. Se cubre con los criterios 2, 3 y 8. HAPI queda pendiente y se registra.
- **El parser de consulta difiere del de la escritura** (06 §2.1): criterio 4.
- **Los modificadores TU de R5** pueden cambiar: van marcados en la ADR-010.
- **Tamaño:** dos etapas (D11), sin bajar el criterio de salida.

## 6. Registro

### 6.1 Revisión previa (09-12-2026)

Las secciones 1.1 a 1.4: el legacy leído por secciones, la especificación de las tres versiones (lectura del 09-12-2026) y las mediciones en los packages.

### 6.2 Ronda adversarial 1 (Codex, 09-12-2026)

Hubo 10 hallazgos, todos aceptados. El coordinador verificó cada uno en el código o en la especificación.

1. **Alta, `:not` con OR.** R5 §3.2.1.5.5.10 describe la unión de las negaciones; R4 §3.1.1.4.10 dice «no matching item» sobre el conjunto. Verificado con las citas textuales de las dos páginas. → D7, por versión, con la decisión del usuario.
2. **Alta, falta texto para `:text` de R5.** `Reference` no tiene `Display` (`index.go`, y `adr001.go:318-343` no lo lee), y el token de un Identifier no guarda `assigner.display` (R5 §3.2.1.5.5.13). → D2. Se permite el cambio del dorado por esos campos.
3. **Alta, los comparadores se pierden.** `SearchParameter` no tiene `Comparator` (`definitions.go:62`). La StructureDefinition dice que, sin `comparator`, no hay que esperar ninguno. → D2 y D6: si falta, no se admiten prefijos.
4. **Alta, `:missing` sin completitud.** `extractor.go:211-219` deja sin entradas tanto un error de evaluación como un recurso sin valor. → D8: `Match` recibe el `Result` y da `ErrIndeterminate`.
5. **Alta, referencias sin base.** → D3 (`Base`) y D8.
6. **Media, `:below` sobre un canonical.** → D5, en su propia fila en el 010.
7. **Alta, desconocidos y conflictos.** → D4: cuatro destinos para cada clave, con su invariante.
8. **Media, la zona y sus errores.** → D3: los intervalos se calculan en `Parse`.
9. **Alta, oráculo circular.** → criterios 3 y 4: el oráculo independiente lee el JSON con los oráculos de fuente; el acuerdo con la escritura queda aparte; las formas sin `eq` equivalente van en el criterio 2.
10. **Media, costo sin carga definida.** → criterio 9 y D11 (dos etapas).

### 6.3 Ronda adversarial 2 (Codex, 09-12-2026)

Hubo 5 hallazgos, todos aceptados. Codex confirmó como correcta la corrección del oráculo circular de la ronda 1. El coordinador verificó las sondas de los hallazgos 1 y 3 (`/Volumes/dev/tmp/si010-adv2/.tmp/probe-output.txt`): las mismas advertencias en R4, R4B y R5.

1. **Alta, una advertencia no siempre significa un índice incompleto.** `_birthDate` con solo `data-absent-reason` deja una advertencia y ninguna fecha, y la especificación exige que `:missing=true` case. → D2 (`Warning.Kind`) y D8.
2. **Alta, `:not-in` faltaba entre las negaciones protegidas.** → D8, criterio 7 y su mutación.
3. **Media, las referencias que solo tienen texto no producían entradas.** → D2: entradas nuevas, guardas y oráculos actualizados; el dorado cambia también por esto.
4. **Media, el esquema de versiones de un canonical.** → D5: sin versión entra en el 010; con versión parcial va al 011 y en el 010 da error.
5. **Media, el invariante no se podía cumplir con varios errores.** → D4: `Parse` procesa todas las claves y devuelve un error por clave.

### 6.4 Ronda adversarial 3 (Codex, 09-12-2026): no convergió

Hubo 3 hallazgos. Codex dio por correctos D4 (errores por clave), D5 (las dos filas de `:below`) y las entradas nuevas de texto. El coordinador verificó los tres en el código y en la especificación. Las correcciones ya están en la v4 y quedan **pendientes de la decisión del usuario**, porque no hay ronda 4.

1. **Media, `Warning.Kind` no clasifica todas las advertencias.** `reasonInvalidForm` y `reasonNoZone` (`adr001.go:451-454`) conservan el intervalo (`date_test.go:281-283`). → Clase `note`, razones separadas por causa y `TestWarningKinds`.
2. **Alta, un positivo no es seguro con una extracción parcial.** `timingRange` (`adr001.go:532-560`) arma la envolvente sin el event ilegible (`TestTiming/invalid event`). → Todo filtro sobre un parámetro `incomplete` da `ErrIndeterminate`.
3. **Media, `:not-in` sobre reference no tiene semántica definida.** La tabla de R5 lo lista y §3.2.1.5.5.11 solo lo define para token. → Error tipado y observación a HL7.

### 6.5 Aprobación (usuario, 09-12-2026)

- La v4 queda aprobada con las correcciones de la ronda 3 y sin ronda 4.
- D7: `:not` con OR sigue el texto de cada versión.
- D10: `near` espera al 011.
- La implementación empieza por la etapa 010a (D11), en la rama `feat/query-010`.

### 6.6 Implementación de la 010a (09-12-2026)

Rama `feat/query-010`, sin commit. Salidas largas en `/Volumes/dev/tmp/si010/`.

**Hecho**
- **D2 (datos que faltaban):** `SearchParameter.Comparator` y `Modifier` (se leen del `Raw` del package; `Data` pasa al formato 3; `make gendefs` regeneró los embebidos). `Reference.Display`, `Token.AssignerDisplay`, `KindDisplay` y las entradas nuevas (una referencia solo con `display`, un Identifier solo con `assigner.display`). `Warning.Kind` (`no-value`, `incomplete`, `note`) por `kindOfReason`, y la separación de `SampledNoData` (en `no-value` y `incomplete`) y de `RangeNoBound`. Guardas de la ADR-001 y oráculos de fuente (`refRequired`, `tokenRequired`) al día; `TestWarningKinds` recorre las constantes `reason*` por el AST.
- **`query/escape`:** tomado de `gofhir/server` (MIT, mismo autor), sin `TypeSplitsAgain` y compañía. Sus tests y fuzzing, más `FuzzEscape`.
- **Valores (`queryvalue.go`, `queryrules.go`):** fecha (a `DateValue`, con la fracción por versión), número con rango implícito (`1e2` por versión), cantidad, token, `of-type`, referencia y uri, con la misma aritmética que `Extract`.
- **`query.Parse`** (D3 y D4): tabla de modificadores (`query/rules.go`), cuatro destinos por clave y el invariante, prefijos desde `comparator`, `Location`, `Now` y `Base`.
- **ADR-010 y ADR-011**, con «Verificación»; ADR-001 actualizada.
- **Mutaciones QY1 a QY28** (`scripts/mutations.py`); se añadieron `./query` y `./query/escape` a los paquetes de oráculos, y se repararon 16 anclas que mi cambio rompió (nada cambia su intención). Primera corrida (`docs/evidence/2026-12-10-1001-mutations.md`): 21 detectadas, 5 que no compilaban (QY8, QY11, QY12, QY15 y QY19: defecto de la mutación, reescritas con el mismo defecto) y 2 sin detectar: QY16 (ningún test miraba `Query.Base`; se agregó `TestParseBase`) y QY21 (`TestWarningKinds` solo exigía alguna clase en los motivos con parte variable; ahora compara con la clase de D2). La corrida de esas 7 (`docs/evidence/2026-12-10-1037-mutations.md`) las detecta todas: QY1 a QY28, 28 de 28.
- **Benchmark** `BenchmarkParse` en `make bench` (sin correr): unos 3 µs y 11 KB por parseo de un filtro, 7 µs y 22 KB con cinco.

**Decisiones propias que el plan no fijaba (para la revisión)**
- `1e2` en R4 y R4B: la especificación solo da el ejemplo `1e2` = [95, 105). La regla (exponente positivo, una cifra menos) es mía para el resto de los exponentes. R5 es la escala del decimal (ADR-011).
- `ap` sobre fecha: cada límite se aleja el 10 % de su distancia a `Now`.
- R4 y R4B rechazan las fracciones de segundo en fechas (no las trata la §3.1.1.4.7); R5 las trunca al milisegundo.
- El nombre de un `[type]` se valida solo por su gramática, porque `Definitions` no tiene el modelo.
- Un valor vacío es un error; `near` y todo `special` dan `ErrUnsupportedParameter`.
- `uri` no se divide por `|`.
- Las secciones de los parámetros de control en R4 son genéricas.

**Dorado.** Cambió solo por las tres clases de D2: campos nuevos (los resúmenes de los 141, 142 y 150 parámetros de referencia y de 4, 4 y 8 de token), entradas nuevas (80, 80 y 96 advertencias «produced no entries» pasaron a entradas `display`; `values` y `resources` suben en 47, 47 y 52 parámetros) y `Warning.Kind` (el mapa `kinds`; sus totales igualan las advertencias que quedan, 11, 15 y 18). Los generados no cambian, ni `unsupported` ni los conteos de ejemplos.

**Defectos de otras librerías:** ninguno.


### 6.7 Code review de la 010a, ronda 1 (Codex, 10-12-2026)

Antes de la ronda: las 510 mutaciones detectadas (`docs/evidence/2026-12-10-1052-mutations.md`). Codex no pudo compilar (su sandbox negó la escritura en la copia): los hallazgos salen de leer el código. Cuatro de severidad media, los cuatro confirmados con una sonda en R4 y R5 y corregidos:

| # | Hallazgo | Corrección | Test y mutación |
| --- | --- | --- | --- |
| 1 | Los minutos de la zona no se validan: `+00:99` se lee como `+01:39` | horas 00–14, minutos 00–59, 14 solo con `:00` (gramática de dateTime) | `TestParseDateValue`; QY29 |
| 2 | `ap` sobre una fecha a más de unos 292 años de `Now` invierte el intervalo (`time.Duration` satura) | la distancia en nanosegundos con `math/big` (`awayFromNow`) | `TestParseDateApproxFarDates`, `TestParseDateApproxNeverInverts`; QY30 |
| 3 | `ap` numérico pierde la tolerancia bajo 1e-16 (`Div` redondea a 16 decimales) | `Shift(-1)`, exacto | `TestNumberApprox`; QY31 |
| 4 | `_type` y `_list` en R4 y `_graph`, `_maxresults` y `_score` en R5 caían en `Unknown`; la ADR-010 decía mal que `_list` salía como `ErrUnsupportedParameter` | los de resultado de R5 son de control (`ErrNotInThisIncrement`); los «parameters for all resources» sin definición en el catálogo dan `ErrUnsupportedParameter`, solo si el package no los define | `TestControlParametersR5Results`, `TestAllResourceParametersWithoutDefinition`; QY32 |

Antes de la ronda 2: `make check` en verde; las 514 mutaciones detectadas (508 en una corrida que terminó sin reporte y las 6 restantes en `docs/evidence/2026-12-10-1557-mutations.md` y `2026-12-10-1603-mutations.md`). QY6 y QY7 perdieron su ancla con las correcciones y QY32 se detectaba solo con un test fuera de `ORACLES`: las tres se corrigieron en `scripts/mutations.py`.

### 6.8 Code review de la 010a, ronda 2 (Codex, 10-12-2026)

Codex corrió esta vez con la copia como directorio de trabajo: compiló, corrió la suite y `go vet`, e inyectó ocho mutaciones, todas detectadas. Confirmó las cuatro correcciones de la ronda 1. Dos hallazgos, los dos confirmados en el repo en las tres versiones:

| # | Severidad | Hallazgo | Corrección |
| --- | --- | --- | --- |
| 1 | media | `:of-type` aceptaba el sistema vacío (`\|MR\|12345`); R4 §3.1.1.4.10 y R5 §3.2.1.5.5.12 exigen las tres partes | se rechaza cualquier parte vacía |
| 2 | baja | el respaldo de los «parameters for all resources» corría antes del chequeo de conflictos: `_filter` en R4B y R5 (conflicto sin resolver) daba `ErrUnsupportedParameter` en vez de `ErrAmbiguous` (D4) | el respaldo va después de los conflictos |

Además, quitar el `ap` de la cantidad no lo detectaba ningún test: se adoptaron los casos de borde del revisor.

Antes de la ronda 3: `make check` en verde y las 517 mutaciones detectadas (`docs/evidence/2026-12-10-1615-mutations.md`, 65 min con 1 worker).

### 6.9 Code review de la 010a, ronda 3 (Codex, 10-12-2026): convergió

Sin hallazgos nuevos. Codex confirmó las dos correcciones de la ronda 2, inyectó QY33 a QY35 y cuatro mutaciones propias (offsets ignorados, `ap` de fecha descartado, fracciones de segundo aceptadas en R4, `:of-type` desescapado dos veces), todas detectadas, y corrió `go test ./...` y `make check` en verde. La 010a queda cerrada; sigue la 010b (`Match`).

### 6.10 Implementación de la 010b, parte A: `query.Match` (10-12-2026)

Rama `feat/query-010`, sin commit. Cubre los criterios 1 (la mitad de `Match`), 2, 5, 7 y 8 (la parte de `Match`), 9 (`BenchmarkMatch`) y 10. Quedan para la parte B: el oráculo independiente (criterio 3), `TestRoundTrip` (criterio 4) y el code review.

**Hecho**
- `query/match.go` (despacho, completitud, string, uri, token, reference, composite), `query/matchnum.go` (la aritmética de fecha, number y quantity sobre intervalos), `query/matchrules.go` (las reglas por familia de versiones, como dato: `:not` con OR, referencias versionadas, `assigner.display` en `:text`, uri por segmentos; y los `comparator` de cantidad) y `query/terminology.go` (`Terminology`, `ErrIndeterminate`, `ErrNoTerminology`, `ErrInvalidQuery`). Opciones: `WithTerminology`, `WithContext` y `WithQuantities`.
- Tests, todos con el Extractor real y recursos escritos a mano, en las tres versiones (`match_helpers_test.go`):
  - 12 funciones `TestSpecMatch*` (number, date, quantity, string, token, `:not` con OR, missing, reference, canonical `:below`, uri, composite, terminología), unos 300 casos de tabla por versión, cada uno con su sección;
  - `TestModifierMatrix` ampliado (`matrix_match_test.go`): 26 filas con un caso que casa y otro que no; las de terminología, también sin la interfaz; una fila de la tabla sin caso hace fallar el test;
  - `TestNoSilentWideningMatch` (criterio 7: `incomplete`, `no-value` y `note` con Results a mano para tokens, y con el Extractor para `birthDate` con extensión, fecha ilegible y Timing `["2020-01-15","bad"]`);
  - 5 funciones `TestMatchMetamorphic*` (AND, OR partido, `:not` complemento, `:missing` complemento, R4 igual a R4B);
  - `BenchmarkMatch` (por versión: un filtro, cinco filtros con OR de tres, terminología con llamadas por operación y construcción del fake), cableado en `make bench` (`scripts/bench.sh`, `scripts/bench_report.py`); no se corrió. Medido a mano: unos 0,15 µs un filtro y 0,6 µs cinco filtros, 176 B y 1 alloc por `Match`.
- El fake de terminología es **escrito a mano, no compuesto desde los packages**: cargar un CodeSystem de verdad cuesta cientos de MB y los packages de terminología no entran al contexto. Su ValueSet y su jerarquía son sintéticos (el sistema `urn:ietf:bcp:47`, `en` subsume a `en-GB` por el prefijo de la etiqueta, la relación del ejemplo de `:code-text` de R5); un test lo dice.
- Mutaciones MT1 a MT35 en `scripts/mutations.py` (`TestMatch` agregado a `ORACLES`). Cada una se verificó a mano (aplicar, correr los tests dirigidos, ver el fallo, revertir): las 35 detectadas. No se corrió `make mutations`.

| Mutación | Detecta |
| --- | --- |
| MT1 `ge` como `gt` (fecha), MT2 `sa` como `gt`, MT21 Period abierto tratado como cerrado, MT30 `ap` de fecha con el rango del valor | `TestSpecMatchDate` |
| MT3 `ge` como `gt` (number) | `TestSpecMatchNumber` |
| MT22 unidad ignorada, MT23 `comparator` ignorado, MT29 unidad canónica ignorada | `TestSpecMatchQuantity` |
| MT4 sistema del token ignorado, MT25 `assigner.display` en R4, MT28 valor de `:of-type` ignorado | `TestSpecMatchToken` |
| MT5 `:not` con la regla de la otra versión | `TestMatchMetamorphicOR` (y `TestSpecMatchNotWithOr` en R4) |
| MT6 `:missing=true` casa con un parámetro presente | `TestMatchMetamorphicMissing` |
| MT7 `:[type]` ignorado, MT15 `Base` ignorada, MT20 id como sufijo, MT24 versionada en R4, MT27 absoluta contra relativa versionada | `TestSpecMatchReference` |
| MT8 `:exact` en minúsculas, MT9 `:contains` como prefijo, MT31 valor normalizado vacío casa con todo | `TestSpecMatchString` |
| MT10 composite entre entradas distintas | `TestSpecMatchComposite` |
| MT11 terminología ausente como `true`, MT32 `:not-in` sin negar, MT34 `Subsumes` al revés, MT35 un valor con error aunque otro case | `TestSpecMatchTerminology` |
| MT12 advertencia ignorada en `:missing`, MT13 `:not-in` con `incomplete`, MT14 `:not` con `incomplete`, MT16 positivo aceptado, MT17 `note` leída como `incomplete`, MT19 `incomplete` leída como `no-value` | `TestNoSilentWideningMatch` |
| MT18 `no-value` leída como `incomplete` | `TestSpecMatchToken` (el `:not` con solo una extensión) |
| MT26 uri por segmentos en R4 | `TestSpecMatchURI` |
| MT33 `:below` de canonical exige versión | `TestSpecMatchCanonicalBelow` |

**Decisiones propias que el plan no fijaba (para la revisión)**
1. **AND y OR en tres valores.** Un filtro falso con certeza gana a uno indeterminado; en un OR, un valor que casa gana al que dio error; sin ninguno que case, `errors.Join` de los errores. Es independiente del orden de los parámetros.
2. **Un decimal guardado es un punto.** `eq` es que el punto caiga en el rango implícito de la consulta (R4 §3.1.1.4.6: «[parameter]=100 ... values in the range [99.5 ... 100.5)»), no que el rango implícito del valor guardado quepa dentro del de la consulta (la otra lectura de «the range of the search value fully contains the range of the target value»). Con la segunda, `1e2` no casaría con 95, que el texto da como borde. Los prefijos de comparación usan el valor exacto de la consulta. Un integer es el mismo punto: «exact matches» sale solo.
3. **Aritmética de fecha:** `gt` es que T termina después del final de S; `lt`, que empieza antes del inicio; `sa`, que empieza donde S termina o después; `eb`, que termina donde S empieza o antes; `ge` y `le` son `gt` o `eq`, `lt` o `eq`. Está en la ADR-011. `ap` de number y de fecha son rangos cerrados.
4. **`comparator` de una cantidad guardada** (`<5` es todo lo menor que 5; `<=`, `>` y `>=` igual). Un comparator que no está en esa tabla (`ad`, R5) da `ErrIndeterminate`, porque «can never be ignored». Un Range tiene sus límites inclusivos y un límite ausente queda abierto.
5. **`WithQuantities` es una opción nueva** (no estaba en D8): el canonicalizador para convertir la unidad de la consulta y compararla con `Quantity.Canonical`. Sin ella solo casa la misma unidad. En la forma canónica no hay precisión implícita (el valor está redondeado).
6. **`:code-text`** busca en el código, en `Coding.display` y en `CodeableConcept.text` (la tabla de R5 §3.2.1.5.5 nombra los textos y el ejemplo de §3.2.1.5.5.3 el código); en una referencia, en `Reference.display`.
7. **`:of-type`** compara el valor del Identifier con igualdad exacta (la especificación dice «string match»).
8. **Terminología:** `:not-in` es la negación del conjunto como `:not`; sin la interfaz hay `ErrNoTerminology` aunque no haya entradas; el concepto mismo casa sin llamar a `Subsumes`; en `:below` y `:above`, una entrada de otro sistema que el de la consulta no casa.
9. **Referencias versionadas en R4:** la especificación no dice nada (solo habla de `_include` y de cadenas), así que R4 y R4B casan solo la forma exacta; R5, según su texto. Con R5, una consulta relativa sin versión casa también con una absoluta versionada de este servidor; una consulta absoluta sin versión nunca casa con una versionada.
10. **Canonical:** una consulta `url` sin versión casa solo con las entradas sin versión (la fila `:below` es la que casa con todas, como pide §3.1.1.4.13).
11. **uri `:below` y `:above`:** por prefijo de texto en R4 y por segmentos de ruta en R5 (dato por versión).
12. **Un valor de string que se normaliza a nada** (solo marcas combinantes) no casa con nada.
13. **Más errores de `Match` que ErrIndeterminate y la terminología:** `ErrInvalidQuery` para una `Query` con errores de `Parse`, de una versión desconocida o un filtro sin valores.
14. **Hallazgo, no corregido (fuera de alcance):** un token de un elemento `code` (por ejemplo `Patient.gender`) no lleva sistema en el índice (ADR-001), así que `gender=http://hl7.org/fhir/administrative-gender|male` no casa nunca. El `BenchmarkParse` de la 010a usa esa forma. Hay que decidir si el índice debe guardar el sistema del binding de un `code` (como ya hace `Money.currency`) o si la consulta con sistema sobre un `code` es un error.

**No hecho:** `make mutations`, `make bench`, `make check-packages` y `make check-hl7`; el oráculo independiente del criterio 3, `TestRoundTrip` y un `FuzzMatch`; el code review.

### 6.11 D12: el sistema implícito de un `code` (10-12-2026)

La parte A encontró que `gender=http://hl7.org/fhir/administrative-gender|male` nunca casa: el índice no guarda sistema para un token de un elemento `code`. R4 §3.1.1.4.10 y R5 §3.2.1.5.13 (tabla de token, fila `code`): «(implicit) … the system is defined in the value set». El usuario decidió que `Extract` lo complete desde el binding required (los datos ya están en `BindingSystems`, p. ej. `Patient.gender`). No se puede hacer sin rodear `gofhir/fhirpath`: un valor primitivo no expone la ruta del elemento de donde vino (`ObjectValue.ElementPath` sí; v1.16.8 y `main`). Reportado: [gofhir/fhirpath#283](https://github.com/gofhir/fhirpath/issues/283). Mientras, la pérdida queda conocida con un test que la documenta; D12 entra en su propio paso cuando fhirpath lo resuelva.

### 6.12 Implementación de la 010b, parte B (10-12-2026)

Rama `feat/query-010`, sin commit. Cubre los criterios 3 (oráculo independiente), 4 (`TestRoundTrip`) y 6 (`FuzzMatch`), la pérdida D12 documentada y las mutaciones MT36 a MT43. Queda el code review de la 010b.

**Archivos:** `match_oracle_test.go` (`TestMatchOracle`), `match_roundtrip_test.go` (`TestRoundTrip`), `query/match_known_loss_test.go` (`TestCodeImplicitSystemKnownLoss`), `FuzzMatch` en `query/fuzz_test.go`, `scripts/mutations.py`, `adr_test.go` y la «Verificación» de la ADR-010, `CLAUDE.md`. Un cambio mínimo en `generated_test.go` y `generated_composite_test.go`: `oracleRun.skipLeafControls` omite `missedLeaves` y `missedElements` de `expectedComposite` (los corre `TestGeneratedResources`; costaban unos 13 s por versión).

**Cómo funciona `TestMatchOracle`.** Por recurso (ejemplos oficiales y generados), por parámetro token, string, uri, reference, date, number, quantity y composite, el oráculo lee el JSON sin `Extract`: token, string, uri y reference con `rawNodes` y las reglas de `TestSourceCompleteness`; date, number y quantity con `valueEntries` (las hojas); composite con `expectedComposite`. Escribe consultas desde esos valores (formas: `code`, `sys|code`, `sys|`, `|code`, `:not`, `:text`, `:exact`, `:contains`, `Type/id`, `id`, `:Type`, URL, `url|version`, `:identifier`, los ocho prefijos con año, mes, día y segundo, número con una escala menos y una unidad más, `number|system|code` y `number||code`, composites con todos los componentes y con uno de otra entrada, `:missing`, OR de dos valores y AND de dos parámetros) y los negativos certificados (otro código, otro sistema, otro id, otro tipo, otra versión, fecha fuera del intervalo, número fuera del rango implícito, otra unidad, valor mezclado entre entradas). El esperado sale de funciones del test escritas desde la especificación sobre los valores que leyó (`matchToken`, `matchString`, `matchRef`, `matchDate` con las fechas lejanas como extremos abiertos, `matchNumber` sobre el texto de la consulta, `matchQuantity`), con un esperado de tres valores: lo que la especificación o el plan dejan sin decidir (`triUnknown`) se cuenta y no se compara. `ErrIndeterminate` solo se acepta si el recurso tiene una advertencia `incomplete` del parámetro. Piso: 100 positivos y 100 negativos certificados por tipo y versión.

**Cobertura** (positivos certificados / negativos certificados / sin juzgar / indeterminados; fallos: 0 en las tres versiones). `and` es el AND de dos parámetros.

| Tipo | R4 | R4B | R5 |
| --- | --- | --- | --- |
| token | 200.037 / 213.971 / 0 / 0 | 147.119 / 159.763 / 0 / 0 | 191.275 / 208.084 / 0 / 0 |
| string | 98.252 / 93.921 / 0 / 0 | 53.746 / 52.593 / 0 / 0 | 57.131 / 56.367 / 0 / 0 |
| uri | 51.446 / 65.530 / 0 / 0 | 33.783 / 43.577 / 0 / 0 | 25.277 / 32.345 / 0 / 0 |
| reference | 47.427 / 33.259 / 336 / 0 | 45.146 / 30.572 / 350 / 0 | 77.360 / 57.727 / 224 / 0 |
| date | 44.862 / 47.564 / 0 / 0 | 32.410 / 34.472 / 0 / 0 | 39.755 / 42.219 / 0 / 0 |
| number | 492 / 450 / 0 / 0 | 469 / 462 / 0 / 0 | 290 / 269 / 0 / 0 |
| quantity | 5.733 / 5.932 / 10 / 6 | 3.272 / 3.457 / 4 / 6 | 3.354 / 3.524 / 10 / 0 |
| composite | 647 / 118 / 1 / 0 | 647 / 120 / 1 / 0 | 882 / 123 / 0 / 0 |
| and | 4.741 / 14.596 / 10 / 0 | 2.960 / 9.454 / 12 / 0 | 3.489 / 10.567 / 5 / 0 |

La corrida imprime también la cobertura por modificador, forma del valor y prefijo (`t.Logf`; el repo no guarda estas tablas en `testdata` para los otros oráculos, así que tampoco esta). Poblaciones: R4 5.309 ejemplos y 1.575 generados; R4B 2.840 y 1.594; R5 2.822 y 2.167. Synthea no está en este repo (no hay carga en `examples_test.go` ni en `generated_test.go`): la población son los ejemplos oficiales y los generados. Pares que el oráculo no puede leer (se cuentan, no se omiten): R4 y R4B, 0; R5, 86 en ejemplos y 188 en generados, casi todos composites con un componente sin regla (273) y una evaluación que falla.

**Lista permitida** (una entrada, con motivo; todo lo demás es un fallo):
1. Un canonical con consulta o fragmento (`http://snomed.info/sct?fhir_vs`, `…part04/sect_B.5.html#table_B.5-1`; ConceptMap `source`, `target`, `source-scope`, `target-scope` y StructureDefinition `valueset`) es un valor válido (R4 §3.1.1.4.12, «canonical»), pero `ParseReferenceValue` lo rechaza porque la ADR-002 no lo reconoce como referencia literal. Sale en `parseAllowlisted` (oráculo y `TestRoundTrip`), 8 consultas en R4 y 10 en R4B y R5. **Hallazgo de la 010a, abierto:** hay que decidir si una consulta de referencia sobre un parámetro cuyo destino es canonical admite esas URL.

**Exclusiones por la pérdida D12.** El oráculo nunca escribe una consulta con sistema (`sys|code`, `sys|`, `|code`) desde un token que sale de un primitivo (un elemento `code`, `boolean`, `string`…), y si un parámetro mezcla primitivos y objetos, la consulta con sistema da `triUnknown` para el primitivo (`matchToken`). `TestCodeImplicitSystemKnownLoss` (en las tres versiones) afirma la pérdida de hoy: `gender=http://hl7.org/fhir/administrative-gender|male` y `…|` no casan con un Patient masculino y `gender=|male` sí casa; el test dice que los tres tienen que cambiar cuando `fhirpath#283` se resuelva. `BenchmarkParse` solo parsea esa forma (no hay match), así que no se tocó.

**`TestRoundTrip`.** Cada entrada del índice (token con `code`, `sys|code` o `sys|`; string en la forma por defecto y `:exact`; uri; referencia relativa con versión, URL, URN y canonical con versión, y `:identifier`; fecha con su precisión; number; quantity sin `comparator` ni Range con y sin unidad; composite con el primer valor de cada componente), escrita por un formateador que no usa el parser, casa con su recurso. R4 195.857 consultas de 181.146 entradas, R4B 129.236 de 123.087, R5 146.806 de 137.136. Sin forma `eq`, y contadas aparte: Period y Timing (`PrecisionNone`), hora y minuto, `comparator`, Range, solo display o text, y la fracción de segundo en R4 y R4B (solo R5 la admite en una consulta, ADR-008). Mismo hallazgo de la lista permitida (3 en R4 y R4B, 4 en R5).

**`FuzzMatch`.** Seis recursos (uno con una fecha ilegible, otro con un `comparator`), los modelos de las tres versiones, con y sin terminología: nunca un pánico, y un error siempre envuelve `ErrIndeterminate`, `ErrNoTerminology` o `ErrInvalidQuery`. 20 s de fuzzing locales sin hallazgos.

**Mutaciones** (verificadas a mano con `go test -count=1 -run … -failfast`, revertidas; no se corrió `make mutations`). «Solo el oráculo» significa que `TestSpec*`, `TestModifierMatrix`, `TestMatchMetamorphic*` y `TestNoSilentWideningMatch` pasan con la mutación.

| Mutación | Detecta |
| --- | --- |
| MT36 el código de un token se compara también con su display | `TestMatchOracle` (solo el oráculo) |
| MT38 `eq` de fecha ignora el final del valor guardado | `TestMatchOracle` (solo el oráculo) |
| MT42 `number\|\|code` ignora el texto de la unidad | `TestMatchOracle` (solo el oráculo) |
| MT37 el sistema de la unidad ignorado, MT39 `eq` de number sin el rango implícito, MT40 el tipo de la referencia ignorado, MT43 la versión de un canonical ignorada | `TestMatchOracle` y los `TestSpecMatch*` |
| MT41 solo se lee la primera entrada | `TestMatchOracle`, `TestRoundTrip` y los `TestSpecMatch*` |

Una mutación intentada que el oráculo **no** vio: el `assigner.display` de `:text` en R5 ignorado (la población de R5 no trae un Identifier con `assigner.display` como inicio de una consulta `:text` que lo distinga); los `TestSpecMatch*` sí la ven, y no se agregó a `mutations.py`. Tampoco se usó la mutación «id de la referencia sin distinguir mayúsculas»: la definición de `id` en las tres versiones dice «Ids are case-insensitive» (RFC 4122), así que no es un negativo certificado.

**Costo** (medido el 10-12-2026 con otros procesos corriendo en la máquina): `TestMatchOracle` en las tres versiones, 33 s (R4 11 s, R4B 9 s, R5 13 s); `TestRoundTrip`, 10 s; juntos, 44 s y 817 MB de RSS máximo (`/usr/bin/time -l`), con los ejemplos y los generados cargados uno a la vez y soltados. Sin los packages (`make check`) se omiten.

**Decisiones propias que el plan no fijaba (para la revisión):**
1. Los esperados de tres valores (`triUnknown`) en lo que el plan decidió sin que la especificación lo diga: una consulta relativa o `:[type]` sin versión contra una referencia versionada (solo `Type/id` en R5 está certificado), una referencia relativa contra una absoluta sin `Base` (D8), y una cantidad con `comparator` o Range.
2. `skipLeafControls` en `oracleRun` (arriba).
3. La muestra por parámetro: hasta 2 o 3 entradas elegidas con una semilla fija por recurso y parámetro (determinista), no todas.
4. `:text` sobre una referencia solo se prueba en R5 (ADR-010).

**No hecho:** `make mutations`, `make bench`, `make check-hl7`, el code review de la 010b.

### 6.13 Verificación previa al code review de la 010b (11-12-2026)

`make check`, `make check-packages` (325 s; 1,2 GB de RSS máximo) y `make check-hl7` en verde. `make mutations` con 1 worker: las 560 detectadas, en 2 h 48 min con 1,9 GB de RSS máximo (`docs/evidence/2026-12-10-2218-mutations.md`). La ronda 1 del code review no se hizo: Codex respondió con su límite de uso agotado, sin revisar nada. Queda para cuando se reponga.

### 6.14 Code review de la 010b, ronda 1 (Codex, 16-12-2026)

Cinco hallazgos, todos confirmados y corregidos, cada uno con test a mano en R4, R4B y R5 y con mutación nueva (MT44 a MT53, verificadas a mano: se aplica, falla el test, se revierte; no se corrió `make mutations`).

1. **Cantidad canónica con un sistema ajeno** (`query/matchnum.go`, `canonicalQuantity`). `5.4|http://example.org/custom-units|mg` casaba con un `5.4 mg` de UCUM almacenado. La vía canónica ahora exige `HasSystem` y `System == types.UCUMSystem` (la regla de `Extract`, `adr001.go`). **Decisión sobre `number||code`:** sin sistema no se convierte. La especificación (R4 §3.1.1.4.11, R5 §3.2.1.5.10) deja `||code` abierto a cualquier sistema; convertirlo como UCUM ensancharía la consulta a unidades no pedidas, y el principio es que lo más estrecho es lo seguro: `||code` casa por el código o la unidad tal cual. Ningún test existente afirmaba lo contrario (los casos canónicos usaban el sistema de UCUM). `TestSpecMatchQuantityCanonicalSystem`; MT44 y MT45.
2. **`ap` ignoraba los extremos abiertos** (`numMatch`). Un `<9 mg` o `>11 mg` casaba con `ap10||mg` (rango cerrado [9, 11], ADR-011). Ahora el solapamiento respeta `endpoint.closed` (`overlapsBelow`, `overlapsAbove`). El oráculo no tenía el defecto: `matchNumber` no escribe consultas `ap`. `TestSpecMatchQuantityApproxOpenEndpoints`; MT46 y MT47.
3. **Token sobre `string` distinguía mayúsculas.** R4 §3.1.1.4.10 y R5 §3.2.1.5.13: «If the underlying data type is `string` then the search is not case sensitive». `tokenMatches` compara el código con `strings.EqualFold` cuando `Token.Kind` es exactamente `string`; el predicado es `TokenCaseInsensitive` en `adr001.go` (ADR-001, con su fila y su Verificación). `code`, `id` y demás subtipos quedan exactos. El oráculo (`matchToken`) recibió la misma regla (`oTok.str`) y genera la forma `string-case-variant` (el código en mayúsculas) para los tokens de tipo string. `TestSpecMatchTokenOnStringIsCaseInsensitive`; MT49 y MT50.
4. **Canonical con `?` o `#` no consultable.** `ParseReferenceValue` lee una URL absoluta con consulta o fragmento (que `ParseReference` rechaza solo por eso) como `KindCanonical`, URL tal cual y sin versión, igual que `Extract` la guarda para un canonical; casa por la URL exacta, y `:below` la acepta como cualquier canonical sin versión (`query/parse.go`). Nada más se ensancha: `#id` sigue contenido; `Type/id#x`, `Patient?identifier=x` y una URL sin host siguen en error. Enmienda en la ADR-011 (la ADR-002 no cambia: en el índice un uri no canonical con `?` o `#` sigue siendo `unknown`). Se quitó `parseAllowlisted` del oráculo y del round-trip: esos casos ahora pasan. `TestParseReferenceValue`, `TestSpecMatchCanonicalWithQueryOrFragment`; MT51 a MT53.
5. **Hueco de test en la cantidad canónica.** La mutación `if prefix == "ap" { return false, nil }` en `canonicalQuantity` sobrevivía. `TestSpecMatchQuantityCanonicalPrefixes` cubre `ap`, `eq`, `ne`, `gt`, `lt`, `ge`, `le`, `sa` y `eb` tras una conversión (5,4 mg contra gramos; esperados a mano desde UCUM: 1 mg = 10^-3 g), y exige que sin canonicalizador no case. MT48.

**Próximo paso:** ronda 2 del code review (Codex) sobre la copia actualizada.

### 6.15 Verificación previa a la ronda 2 (16-12-2026)

`make check`, `check-packages` y `check-hl7` en verde. La corrida completa de mutaciones (`docs/evidence/2026-12-16-1639-mutations.md`; 98 min, 3,6 GB de RSS máximo) dejó MT4 y MT36 sin aplicar: la corrección del hallazgo 3 cambió `tokenMatches` y movió su ancla. Reancladas a `same(e.Code, t.Code)`, las dos se detectan (`docs/evidence/2026-12-16-1818-mutations.md`, que reusa las otras 568): las 570 detectadas. Ronda 2 con Codex en curso, sobre la copia `/Volumes/dev/tmp/si010/review-b2`.

### 6.16 Code review de la 010b, ronda 2 (Codex, 16-12-2026)

Cuatro hallazgos, confirmados contra la especificación y corregidos, cada uno con test a mano en R4, R4B y R5 y con mutación nueva (MT54 a MT63, verificadas a mano: se aplica, falla un test, se revierte; no se corrió `make mutations`).

1. **`:not-in` con OR** (`query/match.go`, `filter`). La regla del conjunto (`matchRules.notNegatesSet`, «ninguno de los valores») se aplicaba también a `:not-in`, pero sale solo del texto de `:not` (R4 §3.1.1.4.10; D7, decisión del usuario sobre `:not`). `:not-in` se define como «tests whether the coding is not in the specified value set»; con varios valores rige la regla general (R4 §3.1.1.5: la coma es «cualquiera»). Ahora `notNegatesSet` vale solo para `:not`, y `language:not-in=A,B` casa si el código está fuera de A o fuera de B en las tres versiones. ADR-010 corregida. `TestSpecMatchNotInOR`; MT54 (la regla del conjunto de vuelta a `:not-in`) y MT55 (la mutación del revisor: `:not-in` con más de un valor da falso).
2. **Segmentos vacíos en `:below`/`:above` de R5** (`descends`). `TrimRight(parent, "/")` colapsaba los vacíos, y `url:below=http://acme.org/a//` casaba con `.../a/b`. RFC 3986 §3.3 admite segmentos vacíos y R5 §3.2.1.5.5.2.4 compara por segmentos. Ahora se quita a lo sumo un «/» final (un padre que termina en «/» es la misma ruta que sin él: los casos `http://acme.org/fhir/` y `http://acme.org/` de los tests existentes siguen verdes). `:above` usa la misma función con los papeles invertidos y tenía el mismo defecto; los casos de los dos modificadores están en `TestSpecMatchURI` (falso en las tres versiones: R4 compara por prefijo y `a//` tampoco lo es de `a/b`). MT56.
3. **`:in` y `:not-in` sobre boolean en R5.** R5 §3.2.1.5.5.7 y §3.2.1.5.5.11: «only tokens targeting value sets are allowed (e.g., a boolean token parameter target is not allowed)»; R4 y R4B no lo dicen. **Opción tomada: rechazar en `Match`, no en `Parse`.** `SearchParameter` (definitions.go) trae la expresión pero no los tipos del elemento, y deducirlos en `Parse` exigiría evaluar la expresión contra el modelo (nombres FHIR fuera de la ADR-001). `Token.Kind` ya dice el tipo del valor. Regla por versión `matchRules.inRejectsBoolean` (solo R5) y predicado `searchindex.TokenIsBoolean` en `adr001.go` (fila y Verificación de la ADR-001). Límite conocido, documentado en la ADR-010: un recurso sin ningún valor del parámetro no tiene entradas, y no se puede juzgar, así que no se rechaza. `TestSpecMatchInOnBooleanToken`; MT57 a MT60.
4. **URL canonical mal formada** (`queryvalue.go`, `isURLWithQueryOrFragment`). Aceptaba `1://host?x` y `http:///path?x`. Ahora el esquema sigue RFC 3986 §3.1 (`validURLScheme`) y la autoridad (hasta el primer `/`, `?` o `#`) no es vacía. Se escribió a mano porque `net/url` acepta `1://` y las rutas sin autoridad. `TestParseReferenceValue` (los dos casos de rechazo más `-a://`, `a_b://` y un esquema con `+-.`, y los válidos de siempre); MT51 y MT52 reancladas, MT61 a MT63. El literal `"/?#"` entró a la lista de formato de `TestFHIRNamesOnlyInADR001`.
5. **Hueco de test del hallazgo 1:** cubierto por `TestSpecMatchNotInOR` (la mutación del revisor la detecta).

Anclas reparadas tras las ediciones: MT5, MT51 y MT52. Las demás anclas de `scripts/mutations.py` siguen aplicando (dos con más de una coincidencia, G2 y D60, ya estaban así y no tocan este código).

**Próximo paso:** corrida completa de `make mutations` y la ronda 3 (la última).

### 6.17 Verificación previa a la ronda 3 (16-12-2026)

`make check`, `check-packages` y `check-hl7` en verde. La corrida completa (`docs/evidence/2026-12-16-1847-mutations.md`; 100 min, 2,9 GB de RSS máximo) dejó MT62 sin compilar (la mutación dejaba `i` sin usar); reescrita como `i < 0`, se detecta (`docs/evidence/2026-12-16-2028-mutations.md`, que reusa las otras 579): las 580 detectadas. La ronda 3 no se hizo el 16-12-2026 por el límite de uso de Codex; se hizo el 18-12-2026 (§6.18).

### 6.18 Code review de la 010b, ronda 3 (Codex, 18-12-2026): no convergió

Codex confirmó correctas las correcciones 1 y 3 de la ronda 2 (la 3, aceptable con su límite documentado) y dejó siete hallazgos medios y uno bajo, cada uno con reproducción en la copia (`docs/evidence/2026-12-18-review-010b-r3-repros.log`). Es la tercera ronda: por la regla del máximo de rondas, se detiene y decide el usuario.

1. El rechazo de `:in`/`:not-in` sobre boolean en R5 se salta si otro filtro del AND ya dio falso (`query/match.go:78`): `active:in=A&gender=female` da `false, nil`.
2. R5 limita `:in`/`:not-in` a los tokens que apuntan a un value set; boolean es solo el ejemplo. Un Identifier hoy pasa: `identifier:not-in=A` da `true, nil` (R5 §3.2.1.5.5.7, §3.2.1.5.5.11).
3. Jerarquía de uri en R5 (`query/match.go:349`): `/a/` casa con `:below=…/a//` y `/a//` con `:above=…/a/`; la parte de consulta (`?lang=en`) se compara como texto de ruta.
4. Un sufijo `_history/7` de una URL se lee como versión de un canonical (`query/match.go:503`, las tres versiones): `questionnaire=U` no casa con un valor guardado igual a `U`, y sí con `U|7`. En un canonical solo `|` da versión (R5 §3.2.1.6.2).
5. `ge`/`le` de cantidad en un extremo cerrado (`query/matchnum.go:101`): `<=5 mg` casa con `ge5||mg`, aunque `gt5` y `eq5` dan falso. El test `match_spec_test.go:186` («<= ge edge») lo espera así: es una lectura del texto de `ge` que hay que decidir.
6. `active=|true` casa en las tres versiones (`query/match.go:370`). Codex lee que un boolean solo admite el código sin `|`; el texto de `|code` («sin sistema») permite la otra lectura: hay que decidir.
7. `ParseReferenceValue` acepta `http://:80/path?x` (autoridad sin host) y, con versión, `1://host?x|2` y `http:///path?x|2`: la rama `url|version` no valida la URL (`queryvalue.go:365`, `:396`).
8. (bajo) Los tests de `:not-in` con OR no detectan una implementación que solo mira el último valor.

### 6.19 Correcciones de la ronda 3 (18-12-2026)

El usuario decidió corregir los ocho hallazgos de §6.18 sin abrir una ronda 4. Cada uno con test a mano en R4, R4B y R5 (el esperado sale del texto citado, no de correr el código) y mutación nueva (MT64 a MT85, verificadas a mano: se aplica, falla un test, se revierte; no se corrió `make mutations`).

1 y 6. **La validez de la consulta no depende del orden.** `Match` juzga todos los filtros contra las entradas del recurso (`matcher.validate`) antes de evaluar ninguno; el cortocircuito del AND ya no la salta (`active:in=A&gender=female` da `ErrInvalidQuery` en R5, en los dos órdenes). También se movió ahí el filtro sin valores. Se mantiene el límite documentado (sin entradas no se juzga) y se actualizó el texto de la ADR-010. `TestSpecMatchInvalidQueryIsOrderIndependent`; MT72.
2. **`:in`/`:not-in` en R5 solo sobre tokens que apuntan a un value set.** Boolean era el ejemplo. De la tabla de §3.2.1.5.13 (Coding, CodeableConcept, Identifier, ContactPoint, code, boolean, id, uri, string) apuntan a un value set Coding, CodeableConcept y code, más CodeableReference (indexa su `concept`). `searchindex.TokenTargetsValueSet` (`adr001.go`, fila y Verificación de la ADR-001) reemplaza a `TokenIsBoolean`; la regla por versión es `matchRules.inNeedsValueSet`. `TestSpecMatchInNeedsValueSet` (Identifier, ContactPoint y boolean se rechazan en R5; code y CodeableConcept no; R4 y R4B aceptan todo); MT57 a MT60, MT64 a MT66 y MT85.
3. **Jerarquía de uri en R5.** `descends` ahora separa la consulta (`?`) y el fragmento (`#`) de la ruta, exige que sean iguales en los dos valores, y quita un solo «/» final **de los dos lados**, así que `/a/` ya no cae bajo `/a//` ni `/a//` sobre `/a/`. **Decisión:** R5 §3.2.1.5.5.2.4 habla solo de «URL path segments» y no dice nada de la consulta; leerla como texto de ruta casaba `a?x=1/b` bajo `a?x=1`. La igualdad exigida es mi lectura (no hay texto que diga otra cosa); documentada en la ADR-010. R4 conserva el prefijo de texto. `TestSpecMatchURI`; MT56, MT73 a MT75.
4. **`_history/N` en un canonical.** De un canonical solo `|` da versión (R4 §3.1.1.4.13, R5 §3.2.1.6.2). `Extract` guarda la URL entera (`Version` vacía), así que el matcher compara una entrada canonical con la versión de la consulta solo si la consulta era `url|version`. Las referencias literales conservan su `_history` (ADR-002). `TestSpecMatchCanonicalHistorySuffixIsPartOfTheURL`; MT76 (y MT43 sigue válida).
5. **`ge`/`le` en extremos cerrados.** Definición formal (R4 §3.1.1.4.5, R5 §3.2.1.5.6): `ge` es «the range above the search value intersects ... or the range of the search value fully contains the range of the target value». Como en `gt`, el rango de arriba excluye el valor; el rango de la consulta es el punto (§3.1.1.4.6). `numMatch` usa `gt` (o `lt`) más `isPoint`. **Consecuencias en tests:** `<=5 mg` ya no casa con `ge5` (la expectativa de `match_spec_test.go` era la contraria), `>=5 mg` no casa con `le5`, y el Range `[1,5]` de SampledData ya no casa con `ge5` ni `le1`. Fechas: ya seguían la definición (`gt` o `eq`), sin cambio. El oráculo trabaja con puntos (`ge` es `≥`, equivalente) y no juzga comparators ni Range: sin cambio. MT3 reanclada, MT82 y MT83.
6 (bis). **Forma con `|` sobre ContactPoint, uri y boolean** (R4 §3.1.1.4.10; R5 §3.2.1.5.13 suma `id`). El texto dice «SHALL NOT», no «`|code` sin sistema»: `active=|true`, `active=sys|true` y `sys|` dan `ErrInvalidQuery` en las tres versiones. Lista por familia como dato (`pipeForbiddenOnID`); los nombres en `adr001.go` (`TokenPipeForbidden`). Son los tipos exactos: un subtipo de uri (`url`, `canonical`) no está en el texto y no se rechaza. `TestSpecMatchPipeForbidden`; MT67 a MT71. El oráculo generaba `|código` para ContactPoint: ahora lo trata como primitivo.
7. **`ParseReferenceValue`.** La URL absoluta exige esquema (RFC 3986 §3.1) y host no vacío (autoridad sin `userinfo@` ni `:puerto`, con IP literal); lo valida también la rama `url|version`, que debe ser una URL absoluta o una URN, y una URL absoluta sin consulta (`http:///Patient/1`). Antes la rama `url|version` aceptaba cualquier texto. `TestParseReferenceValue`; MT51, MT52 reancladas, MT77 a MT81.
8. **Hueco en `:not-in` con OR.** `TestSpecMatchNotInOR` suma el orden inverso (`otro,A`) y otras combinaciones; MT84 es una implementación que solo mira el último valor y ahora se detecta.

Anclas reparadas: MT3, MT51, MT52, MT56, MT57, MT58 y MT60 (las otras anclas aplican una sola vez, salvo G2 y D60, ya así). MT4, MT5 y MT36 se verificaron a mano (MT36 con `TestMatchOracle`). `make check` en verde (`/Volumes/dev/tmp/si010/check9.txt`) y `TestMatchOracle` y `TestRoundTrip` con los packages en verde.

**Próximo paso:** corrida completa de `make mutations`, `make check-packages`, `make check-hl7` y el cierre del 010. No hay ronda 4 (decisión del usuario, 18-12-2026).

### 6.20 Verificación de cierre (18-12-2026)

- `make check`, `make check-packages` y `make check-hl7` en verde.
- La primera corrida completa de `make mutations` dejó una sin detectar: MT43. La corrección 4 de §6.19 reescribió la comparación del canonical, y el ancla de MT43 pasó a caer en la rama de URL absoluta y URN. Esa rama compara `URL` y `Version`, pero `URL` es el texto original (`reference.go`), con el `_history` incluido, así que quitar la versión es una mutación equivalente y no se puede detectar. MT43 se reancló a la rama del canonical (`e.Version == version`, con `_ = version` para que compile) y la detectan `TestSpecMatchCanonicalBelow`, `TestSpecMatchCanonicalWithQueryOrFragment` y `TestSpecMatchCanonicalHistorySuffixIsPartOfTheURL`. `TestSpecMatchReference` suma tres casos de una URL de otro servidor con versión (misma versión, otra versión, consulta versionada contra entrada sin versión), que la especificación no deja ambiguos.
- Corrida completa final: las 602 mutaciones detectadas, `docs/evidence/2026-12-18-2124-mutations.md` (75 minutos con 1 worker).
- `DESIGN.md`: fila del subpaquete `query` y, en §5, lo que se tomó, se mejoró y se descartó de `server`. `CLAUDE.md`: sin `parseAllowlisted`, que ya no existe.

## 7. Cierre (18-12-2026)

**El 010 queda cerrado, sin commit**, en la rama `feat/query-010`.

- La 010a convergió en la ronda 3 de Codex (§6.9).
- La 010b no convergió en la ronda 3 (§6.18). El usuario decidió corregir los ocho hallazgos sin ronda 4 (18-12-2026). Están corregidos (§6.19) y verificados (§6.20).

**Pendiente:**
- D12, el sistema implícito de un `code`: espera a gofhir/fhirpath#283. Queda documentado con `TestCodeImplicitSystemKnownLoss` (§6.11).
- Dos lecturas propias, registradas en la ADR-010, que una ronda 4 no revisó:
  - en R5, la jerarquía de uri exige que la consulta y el fragmento de los dos valores sean iguales;
  - `:in` y `:not-in` no se juzgan sobre un recurso sin entradas del parámetro.
- Lo que el plan dejó fuera del 010 va al 011: las cadenas, `_has`, `_include`, `_sort`, la paginación y los compartimentos.
- El commit y la publicación, cuando el usuario los pida.
