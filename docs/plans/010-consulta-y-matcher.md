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
