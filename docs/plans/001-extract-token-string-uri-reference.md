# Incremento 001 — `Extract`, token, string, uri y reference

**Estado:** cerrado (18-10-2026) · **Fecha:** 18-10-2026 · **Proceso:** `NUCLEO.md` §10
**Diseño:** `docs/DESIGN.md` (§3-§7 y la revisión del 18-10-2026 en §5)

## 1. Alcance

**Dentro:**
1. `searchindex.New(Config) (*Extractor, error)` y `(*Extractor).Extract(resourceType string, resource []byte, loc *time.Location) (Result, error)`.
2. `Result{Index, Warnings}`, con `Index.Tokens`, `Index.Strings`, `Index.URIs` e `Index.References`. Los demás campos del `Index` del diseño se agregan en sus incrementos.
3. Despacho por tipo de parámetro (`token`, `string`, `uri`, `reference`) y, dentro de cada uno, **por el tipo FHIR del valor según el modelo** (`Value.Type()`), nunca por las claves del JSON.
4. ADR-001: tabla de tipos de dato por tipo de parámetro (excepción a la regla 5).
5. Resolvedor sintético para `resolve()`.
6. Caché de expresiones acotada: `fhirpath.ExpressionCache` (LRU), con `Config.CacheSize`. Nunca `DefaultCache` global (`Document.Evaluate` la usa, así que se llama a `EvaluateWithOptions`).
7. `searchindex.NormalizeString`, exportada. El *query builder* tiene que usar la misma función que la escritura.

**Fuera, con su incremento:** fechas (002); `number` y `quantity` (003); composites y `special` (004); benchmark (005).

## 2. Comportamiento

### 2.1 `New`
- Error si faltan `Definitions` o `Model`, o si el modelo no implementa `fhirpath.ElementOrder`, que necesita la búsqueda `string`.
- Error si el modelo implementa `fhirpath.VersionedModel` y su `FHIRVersion()` no es igual a `Definitions.FHIRVersion()`.
- Las expresiones se compilan la primera vez que se usan.

### 2.2 `Extract` y advertencias
- **Único caso de error:** el JSON no es un objeto, o su `resourceType` no coincide con el argumento.
- Parsea el recurso una vez y evalúa cada `SearchParameter` de `Definitions.SearchParameters(resourceType)` con `WithModel` y el resolvedor.
- **Dos niveles de reporte** (R8: nada se descarta en silencio):
  - **`Result.Warnings`** (por recurso): son problemas del dato.
    - Errores de evaluación.
    - **Valores que no producen ninguna entrada.** La expresión devolvió algo, pero ninguna regla le sacó un valor. Ejemplos: un primitivo sin valor (solo `_x`), un `Coding` sin `code` ni `system`, o un `Extension` entero, como en `Patient.extension('…mothersMaidenName')`.
    - Una colección vacía no produce advertencia.
  - **`Extractor.Unsupported()`** (por extractor, se registra una vez por par parámetro-tipo de valor): es un problema de la definición.
    - Un tipo de valor que la ADR-001 no admite para ese tipo de parámetro (p. ej. `reference` sobre `id` en R5 `Resource-in` = `Resource.id`).
    - Un `SearchParameter` sin expresión.
    - No se repite en cada recurso.

### 2.3 Reglas por tipo (ADR-001)

Las fuentes son R4 §3.1.1.4.8 (`string`), §3.1.1.4.9 (`uri`), §3.1.1.4.10 (`token`), §3.1.1.4.12 (`reference`) y §3.1.1.4.13 (versiones), más la matriz de tipos de R5 §3.2.1.11 donde R4 no dice nada.

Los subtipos se reconocen con el modelo (`Model.IsSubtype`, p. ej. `url` → `uri`), no con listas de nombres. `Token.Kind` es el tipo FHIR del valor, y la consulta lo necesita (R5: sin `|` para `id`, `ContactPoint`, `uri` y `boolean`).

| Parámetro | Tipo del valor | Resultado | Fuente |
| --- | --- | --- | --- |
| token | `Coding` | `{System, Code, Display}`. Se indexa aunque falte `code` (para `system\|`) o falte `system` | §3.1.1.4.10 |
| token | `CodeableConcept` | Un token por `coding`, con `Text` = `CodeableConcept.text`. Sin ningún `coding` pero con `text`: un token sin código, solo con `Text` | §3.1.1.4.10, `:text` |
| token | `Identifier` | `{System, Code: value, Text: type.text}`. `Types` es la lista de todos los `type.coding`, porque `:of-type` coincide con cualquiera. Se indexa aunque falte `value` | §3.1.1.4.10, `:of-type` («any of the type codes»), `:text` («Identifier.type.text») |
| token | `ContactPoint` | `{Code: value}`, **sin sistema**. Cambia la última fila del §7 del diseño | §3.1.1.4.10: columna de sistema vacía para ContactPoint |
| token | `CodeableReference` (R4B, R5) | Los tokens de su `concept` (como `CodeableConcept`) | R5 §3.2.1.11: «searches either refer to .concept or .reference» |
| token | subtipos de `string` o `uri`, `code`, `id`, y el tipo de sistema `System.String` (p. ej. `Resource.id` en R4) | `{Code: valor}` | §3.1.1.4.10 |
| token | `boolean` y `System.Boolean` (p. ej. `Patient.deceased.exists() and …`) | `{Code: "true"\|"false"}` | §3.1.1.4.10 |
| string | subtipos de `string` (incluye `markdown`) y `System.String` | `{Exact, Normalized}` | §3.1.1.4.8. La matriz de R5 dice que `markdown` «no se usa», pero hay `SearchParameter` oficiales que apuntan a él y la definición manda (regla 5). La contradicción queda documentada |
| string | `HumanName`, `Address` | Un `String` por cada hijo de tipo `string` según el modelo (`ElementOrder` + `TypeOf`) | §3.1.1.4.8 |
| string | otro tipo complejo | Igual que la fila anterior. Si no aporta ningún valor, es una advertencia | Se extiende R4 con R5 §3.2.1.5.12 («as selected by the implementation») |
| uri | subtipos de `uri` | El valor tal cual | §3.1.1.4.9 |
| reference | `Reference` | Se analiza `reference` (§2.4). Si falta el tipo, se toma de `Reference.type`. `identifier` va en la **misma** entrada; si solo hay `identifier`, `Kind = logical` | §3.1.1.4.12, `references.html` §2.3.0.1 |
| reference | `canonical` | `{Kind: canonical, URL}`. `\|versión` va en `Version`; `#fragmento` se conserva | §3.1.1.4.13 |
| reference | subtipos de `uri` | Se analiza como referencia literal | §3.1.1.4.12 |
| reference | `CodeableReference` | Su `reference` (como `Reference`) | R5 §3.2.1.11 |
| reference | `Resource` (`Bundle.entry[0].resource`: parámetros `composition` y `message`) | `{Kind: resource, Type: resourceType, ID: id}` del recurso contenido | §3.1.1.4.12: «also used to search resource elements of type Resource» |

Todo lo que no está en la tabla (p. ej. `token` sobre `Quantity`, `Attachment` o `BackboneElement`, que aparecen en R4B y R5) va a `Unsupported()`. El conteo por versión queda en el archivo dorado (§4).

**Normalización de `string` (`NormalizeString`)**, según §3.1.1.4.8 («insensitive to casing and included combining characters, like accents»):
1. Descomposición NFD.
2. Se eliminan todas las marcas combinantes: categorías Unicode Mn, Mc y Me.
3. Minúsculas con `unicode.ToLower`. No se hace *case folding*: ß no pasa a ss. Lo dejo documentado.
4. Espacios: se recortan los extremos y las secuencias se colapsan a uno.

La puntuación **no** se elimina, aunque §3.1.1.4.8 dice que «should» hacerse: es una decisión que se deja escrita. Quitarla haría que `O'Brien` coincida con `obrien`, y escritura y búsqueda tendrían que cambiar juntas; se puede revisar con la migración de `server`.

### 2.4 Análisis de referencias

La fuente es `references.html` §2.3.0.1 (literal), §2.3.0.4 (contained, `#`) y los `urn:` de Bundle (`bundle.html` §3.3.1.4.2). El tipo debe ser un recurso del modelo (`Model.IsResource`), y el id debe cumplir `[A-Za-z0-9\-\.]{1,64}`.

| Entrada | `Kind` | Type / ID / Version |
| --- | --- | --- |
| `Patient/1` | relative | Patient / 1 / — |
| `Patient/1/_history/2` | relative | Patient / 1 / 2 |
| `http(s)://…/Patient/1[/_history/2]` | absolute | Patient / 1 / (2) |
| `#p1` | contained | — / p1 / — |
| `#` | contained | — (el contenedor) |
| `urn:uuid:…`, `urn:oid:…` | urn | — |
| URL absoluta de otro esquema, o sin tipo/id reconocible | absolute | Type desde `Reference.type`, si existe |
| `Patient?identifier=…` (condicional), `Patient/`, `/Patient/1`, `Patient/1/_history/`, `123` | unknown | Se conserva en `URL` y se emite una advertencia |

### 2.5 Resolvedor de `resolve()`

Devuelve `{"resourceType": T, "id": I}` armado con `encoding/json`, cuando el análisis da un tipo.

**Limitación de la especificación, no de `fhirpath`:** en los `where(resolve() is X)` (28, 30 y 18 parámetros en R4, R4B y R5, incluidos los `patient`), una referencia lógica no se indexa, aunque traiga `Reference.type`.
- FHIR R4 `fhirpath.html` define `resolve()` así: «The items in the collection may also represent a Reference, in which case the Reference.reference is resolved… If the item does not resolve to a resource, the item is ignored».
- `fhirpath` v1.16.3 cumple esa definición (`funcs/fhir.go:85`).
- Sin workaround (carta, principio 10): un test documenta la pérdida, y se reporta al usuario como posible observación a HL7 sobre las expresiones de los `SearchParameter`.
- `server` pierde lo mismo.

## 3. Criterio de salida

1. `make check` en verde.
2. **Tests por fila de la ADR-001 y de §2.4**, en R4, R4B y R5, con entradas que cubren los bordes de cada fila: sin valor, solo extensión, código sin sistema, sistema sin código. El valor esperado sale de la regla escrita en la spec, aplicada a mano.
3. **Archivo dorado versionado** (`testdata/golden/{r4,r4b,r5}.json`). Por versión y parámetro registra: los valores producidos sobre los ejemplos oficiales, las advertencias por motivo, las entradas de `Unsupported()` y los ejemplos con cero valores. Todo cambio en el dorado se revisa en el diff.
4. **Cobertura mínima:** cada `SearchParameter` de los cuatro tipos cuya expresión devuelve algo en los ejemplos oficiales produce al menos un valor, **o** figura en `testdata/expected-gaps.json` con su motivo (un `SearchParameter` defectuoso de la spec, la pérdida de §2.5, una decisión de la ADR-001). Un parámetro sin valores y sin motivo hace fallar el test.
5. **Diferencial contra el `Extractor` de `server`** en verde (§4), con cada diferencia clasificada.
6. Metamórficos y fuzzing en verde.

## 4. Tests y datos

| Fuente | Uso | Dónde |
| --- | --- | --- |
| Casos de la spec | Tabla ADR-001 y §2.4 | `make check` |
| `hl7.fhir.{r4,r4b,r5}.examples` (4.0.1 / 4.3.0 / 5.0.0), SHA-256 en `scripts/packages.sha256` | Archivo dorado, cobertura mínima y metamórficos | `make check-packages` (red) |
| Recursos generados desde `StructureDefinition` (`go-fhir-mutator`) | Elementos que los ejemplos no traen: cada `SearchParameter` debe tener al menos un recurso generado que le dé un valor | `make check-packages` |
| Metamórficos | (a) Reordenar las claves no cambia el `Index`. (b) Agregar una extensión desconocida en la raíz no lo cambia. (c) Un ejemplo idéntico en R4 y R4B, con el mismo `SearchParameter` (misma URL y expresión), da lo mismo | `make check-packages` |
| Synthea (sintético, en `SEARCHINDEX_SYNTHEA`) | Volumen: 0 errores en ~164.000 recursos R4 | Opcional |
| Fuzzing | `FuzzParseReference`: ningún pánico, y si hay `Type`, es un recurso del modelo. `FuzzNormalizeString`: es idempotente y la salida no tiene marcas combinantes | Semillas en `make check` |

**Diferencial contra el `Extractor` de `server`:**
- Se hace en este incremento, como exige la carta (§10, paso 7).
- `internal/storage/index` no se puede importar desde otro módulo. Además, importar `searchindex` en `server` subiría su `fhirpath` y cambiaría el Extractor viejo. Por eso el Extractor de `server` corre en su propio módulo: `scripts/server-diff.sh` (`make check-server-diff`) crea un worktree temporal **sin rama** de `go-fhir-server` en su `HEAD` y copia `tools/serverdump`. El programa escribe un NDJSON por versión, con la salida del Extractor y la evaluación directa de cada expresión con el `fhirpath` de `server` (evidencia `raw`). Después borra el worktree. La comparación es `diff_server_test.go`, en este repo.
- Corre sobre los ejemplos oficiales de R4, R4B y R5, solo para token, string, uri y reference.
- Cada diferencia se clasifica en una de tres: diferencia deliberada (DESIGN §7), bug de `server` o bug de `searchindex`.
- `server` sigue congelado: no se crea ninguna rama, no se toca su código y no se hace commit. El commit usado queda en `.cache/server-diff/server-commit` y el test lo registra.

## 5. Excepciones a la regla 5

- **ADR-001:** la tabla de §2.3, incluida la normalización de `string`. Los nombres de tipo aparecen solo en `adr001.go`, con un test por fila.
- **ADR-002:** la gramática de referencias de §2.4, que viene de la prosa de `references.html` y `bundle.html`.

## 6. Dependencias

| Dependencia | Para qué | Justificación |
| --- | --- | --- |
| `github.com/gofhir/fhirpath` v1.16.3, **v1.16.5 desde el 18-10-2026** | Evaluación | Versión publicada. Al subir a v1.16.5 se volvió a correr todo: `make check`, `make check-packages` (el dorado no cambió: valores idénticos en los 10.971 ejemplos), `make check-server-diff` y Synthea (los mismos 19.854.282 valores). `BenchmarkExtractOfficialExamples` en tres rondas alternadas dio 257–315 µs con v1.16.3 y 272–285 µs con v1.16.5, con las mismas asignaciones: sin regresión medible. El defecto de `extension(url)` sigue presente en v1.16.5 |
| `golang.org/x/text` (`unicode/norm`) | NFD para `string` | La biblioteca estándar no normaliza Unicode |
| `github.com/gofhir/models/{r4,r4b,r5}/v2` v2.10.0 | Modelos en los tests | Solo tests |

## 7. Registro

**Revisión previa (paso 1):** `docs/DESIGN.md` §5, revisión del 18-10-2026. Sondas en el scratchpad: tipos con modelo en R4, R4B y R5; evaluación por elemento; `as` sobre colecciones; hijos de tipo `string` en el modelo.

**Ronda adversarial (paso 3, 18-10-2026)**, con un revisor independiente. Verifiqué yo mismo los hallazgos 1, 2 y 8 contra los packages y `fhirpath`.

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| 1 | Alta | Un tipo complejo sin hijos `string` (p. ej. `Extension`) da cero valores sin advertencia. Hay 9 parámetros `extension('…')` sin `.value` en R4 y 9 en R4B | **Aceptado:** advertencia por valor sin entrada (§2.2) |
| 2 | Alta | Faltan `Resource`, `CodeableReference` (también R4B), `System.String` y `System.Boolean`; `_in` de R5 es `Resource.id` | **Aceptado:** filas nuevas; lo estructural va a `Unsupported()`, una vez por extractor |
| 3 | Alta | Criterio de salida no verificable («explicado») | **Aceptado:** archivo dorado, cobertura mínima con `expected-gaps.json` |
| 4 | Alta | Falta la diferencial contra `server` y `go-fhir-mutator` | **Aceptado**, en una rama de `server` (requiere tu aprobación) |
| 5 | Media | La propiedad «más corto en runas» del fuzz es falsa (hangul); Mc y Me; puntuación | **Aceptado:** propiedades nuevas; se eliminan Mn, Mc y Me; la puntuación se conserva como decisión escrita |
| 6 | Media | `:of-type` con solo el primer `coding`; falta `Identifier.type.text` | **Aceptado** |
| 7 | Media | `Token.Kind` sin definir | **Aceptado:** `Kind` = tipo FHIR del valor |
| 8 | Media | `Reference.type` ignorado; las referencias lógicas se pierden en `where(resolve() is X)` | **Aceptado:** `Reference.type` llena `Type`. La pérdida se documenta con un test. **Corrección mía:** no es un defecto de `fhirpath`, que cumple la definición de `resolve()`; es una limitación de las expresiones de HL7 |
| 9 | Media | Bordes de la gramática (`#`, condicional, `Patient/`, id inválido, otros esquemas) y primitivos sin valor | **Aceptado:** `Kind = unknown` y filas nuevas |
| 10 | Media | `markdown`, `oid`, `url` y `uuid` según la matriz de R5; subtipos | **Aceptado:** subtipos con `Model.IsSubtype`; `markdown` se indexa porque la definición lo pide, con la contradicción documentada |
| 11 | Media | ContactPoint contradice el §7 aprobado | **Aceptado:** corregir DESIGN §7 (requiere tu aprobación) |
| 12a | Baja | DESIGN §5 cita §3.1.1.4.9 para reference (es §3.1.1.4.12) | **Aceptado:** se corrige |
| 12b | Baja | `example-extension` es un ejemplo del package que se carga como definición | **Rechazado:** es un `SearchParameter` del package oficial y la regla 5 manda cargar el package completo. Se marca en el dorado |
| 12c | Baja | `FHIRVersion()` con igualdad exacta; un adaptador podría devolver «R5» | **Rechazado por ahora:** hoy no hay adaptador; cuando `server` lo tenga, se normaliza ahí. Las dos fuentes actuales dan «4.0.1» |

**Aprobación (paso 4, 18-10-2026):** aprobado por el usuario, con las tres opciones recomendadas:
1. Diferencial en una rama de `server`.
2. `ContactPoint` sin sistema.
3. Puntuación conservada.

**Sonda sobre los ejemplos oficiales** (18-10-2026; 5.309 / 2.840 / 2.822 recursos en R4 / R4B / R5; `fhirpath` v1.16.3, `models` v2.10.0):
- **0 errores de evaluación** en las expresiones `token`, `string`, `uri` y `reference` de las tres versiones. Confirma que el workaround `as` → `ofType` sobra.
- **`Model.IsSubtype` reconoce:**
  - `url`, `canonical`, `oid` y `uuid` como subtipos de `uri`;
  - `code`, `id` y `markdown` como subtipos de `string`.
- **Tipos fuera de la tabla, que van a `Unsupported()`:**
  - `reference ← Attachment` (`Consent-source-reference`, R4 y R4B);
  - `reference ← BackboneElement` (`Ingredient-manufacturer`, R4B);
  - `reference ← id` (`Resource-in`, R5, uno por recurso).
- **`reference ← <recurso>`:** solo lo producen `Bundle-composition` y `Bundle-message` (`Bundle.entry[0].resource`), y en R5 `example-constraint`. Va a la fila `Resource`.

**Defecto de otra librería, reportado al usuario (principio 10). Issue: https://github.com/gofhir/fhirpath/issues/214 (18-10-2026), creado a pedido del usuario y verificado contra FHIR R4 `fhirpath.html` §2.9.1.5. Sigue presente en v1.16.5:**
- `fhirpath` v1.16.3: `extension(url)` devuelve los valores con tipo `Object` en lugar de `Extension`.
  - Entrada mínima: `{"resourceType":"Patient","extension":[{"url":"http://e/x","valueString":"Lorena"}]}`.
  - Resultado: `Patient.extension('http://e/x') is Extension` = `false`, mientras que `Patient.extension.where(url = 'http://e/x') is Extension` = `true`.
  - FHIR R4 `fhirpath.html` define `extension(url)` como «a syntactical shortcut for .extension.where(url = string)», así que deben coincidir.
- Afecta, en los ejemplos, a `token ← Object` (`observation-genetic-Observation-gene-identifier`, R4 y R4B) y a `string ← Object` (`patient-extensions-Patient-mothersMaidenName`, R4B).
- Sin workaround: el valor sin tipo resuelto queda como advertencia. Aunque se corrija, un `Extension` entero no aporta valores a `token` ni a `string` según la ADR-001, así que la advertencia se mantiene: el `SearchParameter` debió terminar en `.value`.

**Defecto de la especificación, reportado al usuario (principio 10):**
- En el package `hl7.fhir.r4.core` 4.0.1, el `SearchParameter` `patient-extensions-Patient-mothersMaidenName` tiene la expresión `Patient.extension('http://hl7.org/fhir/StructureDefinition/patient-extensions-Patient-mothersMaidenName')`.
- La extensión real es `http://hl7.org/fhir/StructureDefinition/patient-mothersMaidenName`, así que el parámetro nunca encuentra nada. R4B (4.3.0) lo corrige.
- No se rodea: con la definición de R4 el resultado es vacío.
- El test usa la URL de la expresión de cada versión.

**Implementación y validación (pasos 5-7, 18-10-2026):**

| Prueba | Comando | Resultado |
| --- | --- | --- |
| Tests de la ADR-001 y la ADR-002 en R4, R4B y R5 | `make check` | Verde |
| Fuzzing | `go test -fuzz FuzzNormalizeString` (60 s) y `FuzzParseReference` (30 s) | Verde, con 1,3 M y 0,9 M entradas. Encontró un bug: el UTF-8 inválido hacía que NFD no descompusiera el carácter siguiente, y la función dejaba de ser idempotente. Se corrigió con `strings.ToValidUTF8`; el caso queda en `testdata/fuzz` |
| Ejemplos oficiales, con archivo dorado y cobertura | `make check-packages` | 5.309 / 2.840 / 2.822 ejemplos sin errores. Ninguna advertencia de «valor sin entradas» tiene contenido buscable, según un oráculo independiente que revisa cada advertencia de cada ejemplo |
| Metamórficos (a) y (b) | `make check-packages` | Claves reordenadas y extensión desconocida: el `Index` es idéntico en los 10.971 ejemplos |
| Metamórfico (c) | `make check-packages` | Los 5.309 ejemplos de R4 por los extractores de R4 y de R4B: 0 diferencias en 151.245 pares de parámetro, sin contar `Token.Kind` (`Resource.id` es `System.String` en R4 e `id` en R4B) |
| Synthea (1.129 Bundles R4) | `SEARCHINDEX_SYNTHEA=… go test -run TestSyntheaVolume` | 1.828.315 recursos, 0 errores, 19,85 M valores, 106 µs por recurso |
| **Diferencial contra el `Extractor` de `server`** | `make check-server-diff` | 157.379 / 94.132 / 103.304 pares ejemplo-parámetro, **0 diferencias sin explicar**. Clases en `diff_server_test.go` |

**Bugs de `server` que demostró la diferencial** (agregados al backlog):
1. **Sin modelo pierde valores.** `fhirpath` sin modelo lee como `Date` un texto con forma de fecha, como `"6326"` o `"2018-08-12"`, y `server` lo descarta en `token`. Afecta a 782 / 56 / 37 valores de los ejemplos: `Identifier.value`, `code` y `_id` numéricos, `version`.
2. **La evaluación por elemento** (`needsPerElementEvaluation` + recorte de la expresión como texto, `extractor.go:146-148, 299-351`) pierde expresiones enteras con `.where(`, ` as `, `.ofType(` o `.value` sobre un array. Son 38 / 53 / 26 casos, más la rama de una unión en `depends-on`. `fhirpath` v1.14.0 sin modelo sí evalúa esas expresiones: la pérdida está en `server`.
3. **Otros:** `_history` como tipo; R5 `_in` indexado como una referencia vacía en todos los recursos; `contained` sin id; `canonical` con un Type y un id inventados.

**Bug propio que demostró la diferencial:** un `coding` con solo `display` no producía token. R4 §3.1.1.4.10 dice que `:text` busca en «Coding.display». Se corrigió y tiene test; el oráculo ahora incluye `display`.

**Reportes al usuario (principio 10):**
- Defecto de `fhirpath`: `extension(url)` devuelve los valores sin el tipo `Extension`.
- Defecto del package R4: `mothersMaidenName` tiene la URL de la extensión equivocada.
- Ninguno se rodea en el código.

**Decisiones del usuario sobre los pendientes (18-10-2026):**
- **`MaxCollectionSize`:** el valor por defecto es 1.000.000, y sigue siendo configurable.
  - En Synthea desaparece la advertencia de los 37 `Provenance`, pero no se agregan valores: sus `target` son `urn:uuid:` del bundle `transaction`, y el resolvedor no les puede dar un tipo para `where(resolve() is Patient)`.
  - El efecto real es para recursos ya guardados, con referencias `Type/id`.
- **Referencias condicionales:** quedan como requisito de la tajada 4 del núcleo (backlog).
- **`go-fhir-mutator`:** ver el plan 001b.

**Pendientes tal como estaban antes de la decisión:**
- **`go-fhir-mutator`:** sus semillas usan valores de relleno (`CodeableConcept` con solo `text`, referencias con solo `display`) y existen solo para Observation y Patient. Generarlas para todos los recursos exige el validador HL7, solo funciona en R4 y el repo tiene cambios del usuario sin commit. No se usó en este incremento.
- **`MaxCollectionSize`:** el límite por defecto de `fhirpath` (10.000) hace perder `Provenance.patient` en 37 recursos de Synthea con más de 10.000 `target`. Queda como advertencia, y la opción existe.
- **Requisito para la migración de `server`:** resolver las referencias condicionales (`Practitioner?identifier=…`) del bundle `transaction` antes de indexar. Hoy cada una produce una advertencia `unknown`.

**Code review (paso 8, 18-10-2026)**, con un revisor independiente. Verificó con mutaciones en una copia del repo. **Convergió en la ronda 3**, dentro del tope de la carta.

| Ronda | Hallazgos | Resultado |
| --- | --- | --- |
| 1 | 4 altos, 4 medios y 5 bajos | Los 4 altos, verificados: (H1) el dorado estaba desactualizado y el registro decía «verde»; (H2) la cobertura no evaluaba los parámetros que solo tenían `Unsupported`; (H3) el clasificador de la diferencial aceptaba IDs corruptos (M1), la normalización desactivada (M7), los hijos `code` en `string` (M2) y un resolvedor que siempre responde Patient (M6); (H4) el dorado guardaba solo conteos. Se corrigieron los 13. El volcado de `server` trae la evaluación `raw`, y cada clase exige evidencia. M1, M2, M6 y M7 hacen fallar el test |
| 2 | 1 medio y 5 bajos | Quedaron cerrados 11 de 13. Hallazgo nuevo medio (N1): la clase «evaluación por elemento» no verificaba el contenido. Corrección: `raw.values` y `allFromRaw`. Con valores «BAD» en `depends-on` y `context` el test falla, y ningún valor corrupto cae en una clase de bug de `server`. Se corrigieron también N2, N3, N5 y N6; N4 queda documentado |
| 3 | 0 medios o mayores; 2 bajos | N1, N2, N3 y N5 quedan cerrados, verificados con mutaciones nuevas: Type e ID corruptos en cinco parámetros; System y Code intercambiados. Los bajos B1 y B2 (`fromRaw` reconoce el valor, pero no el campo del que salió, en unos 113 pares) se **aceptan como conocidos**, porque el digest del dorado los detecta |

**Cierre (paso 9, 18-10-2026):**
- `make check`, `make check-packages` y `make check-server-diff` en verde.
- Synthea: 1.828.315 recursos, 0 errores, 104 µs por recurso.
- La ADR-001 y la ADR-002 están en `docs/adr/` como **Propuestas**: el repo no tiene CI.
- DESIGN §4-§7 y `CLAUDE.md` al día.
- Sin commit: el repo no tiene git.
