# Incremento 001f — Diferencial con `server` sobre los recursos generados

**Estado:** paso 8, code review. Plan aprobado el 21-10-2026; pasos 5 a 7 hechos el mismo día.

**Origen:** el plan 001c, §2, lo dejó como 001f: «Diferencial con `server` sobre los generados (`serverdump` con directorio)». El 21-10-2026 el usuario aprobó el orden: 001f, después 002 (fechas). El 001e baja de prioridad o se reduce a lo que necesite el 002.

**Dueño:** este repo. La prueba diferencial es código de `searchindex` (CLAUDE.md: «las comparaciones son código del repo»). `server` está congelado y no se modifica: `tools/serverdump` corre en un worktree temporal, como hoy.

## 1. Revisión previa (paso 1)

### 1.1 Cómo funciona hoy

- **`make check-server-diff`** corre `scripts/server-diff.sh`:
  - crea un worktree temporal de `go-fhir-server` en su `HEAD`;
  - le copia `tools/serverdump` como `cmd/indexdump`;
  - lo corre sobre los packages de ejemplos de R4, R4B y R5, que escribe en `.cache/server-diff/<v>.ndjson`;
  - borra el worktree.
- **`TestDiffAgainstServerExtractor`** (`diff_server_test.go`) recorre los ejemplos, extrae con `searchindex` y compara con lo que extrajo `server`, parámetro por parámetro.
  - Cada diferencia tiene que caer en una clase con evidencia: una corrección deliberada (DESIGN §7, plan 001 §2.3-2.4), verificada campo a campo, o un bug de `server`, demostrado con `raw` (la evaluación directa de la expresión con el fhirpath de `server`).
  - Una diferencia sin clase hace fallar el test.
- **Defectos del test actual que el 001f tiene que corregir:**
  - un recurso que falta en el volcado de `server`, o que `server` no pudo extraer (`!ok || o.Error != ""`), se salta en silencio;
  - el volcado se ata al commit de `server`, pero no al contenido de la entrada.

  Con los ejemplos oficiales, que no cambian, no importaba. Con los generados, que cambian con cada incremento de `gen`, un volcado viejo pasaría.

### 1.2 Sonda: el diferencial sobre los generados (scratchpad `001f/`)

Una copia del repo hace tres cosas:
- vuelca las instancias de `gen` (todas las variantes, con los `Hints` del test dorado) a un NDJSON por versión;
- una copia de `serverdump` con la opción `-ndjson` las lee;
- el test diferencial las compara en lugar de los ejemplos.

| | R4 | R4B | R5 |
| --- | --- | --- | --- |
| Recursos generados | 1.575 | 1.594 | 2.167 |
| Pares recurso-parámetro comparados | 36.172 | 41.832 | 63.580 |
| Diferencias sin explicar | 580 | 607 | 648 |

**Costo medido:**
- el volcado de `gen` tarda 5 s y usa 524 MB de RSS, y deja 14, 15 y 24 MB;
- `serverdump` tarda de 3 a 6 s por versión, incluida la compilación;
- la comparación, 6 s.

**Las diferencias sin explicar caen en 6 patrones.** Cada uno es una hipótesis, que el paso 7 verifica antes de clasificar:

| # | Patrón | Casos (R4 / R4B / R5) | Ejemplo | Hipótesis |
| --- | --- | --- | --- | --- |
| A | Coding solo con `display` (`_forms`): `searchindex` emite un token sin código con `Display`; `server`, nada | 339 / 329 / 360 | `Account_forms` `_security` | Corrección deliberada, análoga a la del CodeableConcept solo con `text` (DESIGN §7): `:text` busca en `Coding.display` (R4 search.html §3.1.1.4.10, modificador `:text`). Falta la fila en DESIGN §7 y la clase |
| B | Referencia `urn:uuid:` con `Reference.type` (`_edges`): `searchindex` da `Kind: urn` y `Type` de `Reference.type`; `server`, un `Type/ID` vacío («/») | 162 / 168 / 193 | `AdverseEvent_edges` `location` | Corrección deliberada (references.html §2.3.0.1, ADR-002). Las clases de hoy cubren el caso en que `server` no da fila, no el de la fila vacía |
| C | Coding sin `system` ni `code` (solo `version`, en `_edges`): `server` emite un token vacío «\|»; `searchindex`, nada | 79 / 82 / 93 | `Account_edges` `type` | Corrección deliberada: un token sin sistema ni código no se puede buscar (las filas vacías de la tabla de la ADR-001) |
| D | `contraindication-reference`, `effect-reference` e `indication-reference` sobre un CodeableReference (R4B; la expresión es `ClinicalUseDefinition.contraindication.diseaseSymptomProcedure`): solo `searchindex` da la referencia | — / 27 / 0 | `ClinicalUseDefinition` | Por verificar con `raw`: bug de `server` si su fhirpath devuelve el valor y el Extractor lo pierde. En R5 no aparece |
| E | Token `characteristic` sobre `value[x]` = Quantity: solo `server` da `system\|code` | — / 1 / 1 | `MedicinalProductDefinition_x1` | Por verificar. La ADR-001 no acepta Quantity para token (R4 §3.1.1.4.10 no lo lista), así que se esperaría la clase de `Unsupported`. Hay que ver por qué no casó |
| F | `AuditEvent.purposeOfEvent` con solo `text`: el `Text` difiere | — / — / 1 | `AuditEvent_edges` `purpose` | Por verificar |

### 1.3 Qué se toma, mejora o descarta

- **`tools/serverdump` → se mejora.** Se le agrega la entrada NDJSON (`-ndjson`, una línea `{name, resource}`). El cuerpo por recurso se mueve a una función, sin cambiar lo que escribe. Se descarta el «directorio» del plan 001c: un archivo por versión es más simple y se lee en un paso.
- **`diff_server_test.go` → se mejora.**
  - Compara dos fuentes, los ejemplos y los generados, con conteos separados por fuente.
  - Un recurso de la entrada sin línea en el volcado, o con error de `server`, se cuenta y hace fallar el test (hoy se salta).
  - El volcado de los generados lleva el SHA-256 de la entrada que leyó; el test regenera las instancias, calcula el mismo hash y falla si difieren.
- **Las clases → se toman.** Las clases nuevas (A, B, C y lo que resulte de D a F) siguen la regla de hoy: corrección deliberada verificada campo a campo, con su sección de la especificación y su fila en DESIGN §7, o bug de `server` demostrado con `raw`. Un patrón no basta.

## 2. Alcance (ajustado tras la ronda adversarial, §6)

1. **Volcado de los generados.** Un test de este repo con variable de entorno (`SEARCHINDEX_GEN_DUMP=<dir>`) escribe `gen-<v>.ndjson`. No es código de producción. Lo invoca `scripts/server-diff.sh`.
2. **`serverdump -ndjson`.** Falla si una línea no trae `name` y `resourceType`, en vez de saltarla. Escribe un manifiesto con:
   - el SHA-256 de la entrada que leyó;
   - cuántos recursos leyó y cuántos escribió;
   - el SHA-256 de su propio código;
   - el commit de `server`.
3. **`TestDiffAgainstServerExtractor`:**
   - **Identidad:** claves únicas en el volcado, `resourceType` igual al de la entrada, e igualdad de inventario en los dos sentidos.
   - **Vigencia:** compara el manifiesto con lo que ve el test (el hash de las instancias que regenera, el de `tools/serverdump/main.go` y el commit de `server`).
   - **Errores:** un `Error` de `server` en un recurso, o un `raw.Error` en un parámetro, falla con diagnóstico; no cuenta como igualdad.
   - **Conteo honesto:** solo se cuentan los pares de los tipos que se comparan (token, string, uri y reference), con el reparto por tipo. Los demás se cuentan aparte, como «no comparados».
   - **Emparejamiento:** los tokens sin `system` ni `code` se comparan como multiconjunto de `Text` y `Display`, no por posición. Así F desaparece.
4. **El lado `searchindex` en los generados lo prueba el oráculo de índice esperado (001b-2),** que es independiente del extractor y exacto por multiconjunto. En los generados, el test exige que `searchindex` sea igual al oráculo (precondición), y cada diferencia con `server` es una desviación de `server` respecto de la especificación. Se agrupa por patrón, y cada patrón tiene su fila en DESIGN §7 (corrección deliberada) o su prueba de bug con `raw`.
5. **Las clases para los ejemplos oficiales** (donde no hay oráculo) se endurecen: `allFromRaw` pasa a exigir la asociación campo a campo y la multiplicidad (hallazgo 1 de Codex).
   - Un token tiene su `system` y su `code` del mismo objeto de `raw`.
   - Una referencia tiene `Type` e `ID` que salen de su propio `reference`, y `Kind` coherente con el prefijo.
   - Ningún valor aparece más veces que en `raw`.
6. **Corrección propia, `:text` en Identifier.** Un Identifier solo con `type.text` produce un token sin `system` ni `code`, con `Text`, como ya lo hacen el Coding solo con `display` y el CodeableConcept solo con `text` (R4 search.html §3.1.1.4.10: `:text` busca en «CodeableConcept.text, Coding.display, or Identifier.type.text»). Se corrige en `adr001.go` y en la tabla del oráculo, que comparte el defecto (hallazgo 4 de Fable).
7. **E, el token sobre Quantity** (decisión del usuario, 21-10-2026). Se mantiene en `Unsupported` (ADR-001), y una clase exige esa entrada exacta: misma URL y `ValueType` igual al tipo del valor en `raw`. Se redacta una observación a HL7: la definición es token sobre `value.ofType(Quantity)`, pero la prosa de §3.1.1.4.10 no da la proyección. Sin workaround.
8. **DESIGN §7:** las filas de A (Coding solo con `display`), B (`urn:uuid` con `Reference.type`), C (Coding sin `system` ni `code`) y D (CodeableReference en R4B, bug de `server`).
9. **`make evidence`** registra la duración de `make check-server-diff`, para poder comparar antes y después.

**Fuera:**
- cambiar `gen` o `server`;
- los tipos que `searchindex` aún no extrae (002 en adelante);
- el 001e;
- decidir `:missing` y `:not` para un Coding solo con `version` (va al incremento que implemente esos modificadores; queda anotado).

**Excepciones a la regla 5:** ninguna nueva en producción.

**Dependencias nuevas:** ninguna.

## 3. Criterio de salida

1. **Cero diferencias sin explicar** en R4, R4B y R5, sobre los ejemplos oficiales y sobre todos los generados.
2. **En los generados, `searchindex` es igual al oráculo de índice esperado** en cada par comparado. Toda diferencia con `server` cae en un patrón con su fila en DESIGN §7 o su prueba de bug.
3. **Conteo dorado por clase, versión y fuente,** en `testdata/server-diff-classes.json`. Un cambio en cualquier cifra hace fallar el test hasta que se revisa y se regenera, así que ensanchar una clase no pasa en silencio.
4. **Inventario e identidad:** se compara cada recurso de la entrada, sin duplicados ni saltos, y el manifiesto coincide.
5. **El reporte separa** los pares por veredicto de HL7 (`valid`, `invalid`, `no-verdict`). El caso positivo de cada clase nueva sale de un recurso `valid`.
6. **Costo medido** con `make evidence`, antes y después.

## 4. Tests y datos (pasos 5 y 7)

- **Datos:** los 5.336 recursos generados y los ejemplos oficiales de las tres versiones.
- **D1, identidad e inventario:** volcados sintéticos con un recurso faltante, uno duplicado, un `resourceType` distinto y un `Error` de `server`. Cada uno falla.
- **D2, vigencia:** el manifiesto con otro hash de entrada, de `serverdump` o de commit falla.
- **D3, clases:** cada una con un caso positivo (de un recurso `valid`) y negativos que fallan. Por ejemplo:
  - A con un Coding que trae `code`;
  - B con `Type` distinto de `Reference.type`;
  - C con `system` presente;
  - los casos de corrupción de las sondas de Codex: referencia con `Type`/`ID` corruptos, token con `system` y `code` intercambiados, duplicados y texto inventado. Hoy pasan y tienen que fallar.
- **D4, emparejamiento:** los dos tokens «|» de F (uno vacío y uno con `Text`) contra uno con `Text` se resuelven como C más igualdad.
- **D5, Identifier con `type.text`:** el caso a mano en R4, R4B y R5 con su cita, en los tests del extractor y en el oráculo.
- **Mutaciones:**
  - una clase que acepta todo;
  - el emparejamiento por posición;
  - el inventario sin comprobar;
  - el manifiesto ignorado;
  - un `raw.Error` aceptado;
  - el dorado de clases ignorado;
  - la regla de Identifier revertida (tiene que fallar el oráculo o el test del extractor).

## 5. Riesgos

- **El dorado de clases agrega mantenimiento:** cada incremento de `gen` cambia las cifras. Es el costo de que ensanchar una clase no pase en silencio. Se regenera con `SEARCHINDEX_UPDATE_DIFF_GOLDEN=1 make check-server-diff`, y su diff se revisa. Tiene su propia variable para no reescribir de paso el dorado de `TestGeneratedResources`, que corre en el mismo `go test`.
- **El diferencial necesita la copia local de `go-fhir-server`** y no corre en CI, igual que hoy.

## 6. Registro

### Paso 3: ronda adversarial (21-10-2026)

Codex y Fable en paralelo, cada uno en su copia, con la sonda del §1.2. Cada hallazgo se verificó en el código o con su sonda.

| # | Revisor | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex | alta | Las clases que ya existen excusan valores corruptos: `allFromRaw` solo busca cada texto en algún lugar de `raw`. Ejecutado: aceptan una referencia con `Type`/`ID` corruptos, tokens con `system`/`code` intercambiados y duplicados, y texto inventado | **Aceptado**, verificado en `diff_server_test.go` (`fromRaw`, `allFromRaw`). En los generados, el lado `searchindex` lo prueba el oráculo de índice esperado (§2.4). En los ejemplos, las clases exigen asociación y multiplicidad (§2.5). Las sondas pasan a D3 |
| 2 | Codex y Fable | alta | E: la definición R5 de `MedicinalProductDefinition-characteristic` es token sobre `value.ofType(Quantity)`; `searchindex` lo deja en `Unsupported` (ADR-001), y `paramClass` solo acepta `Unsupported` de tipo `id` | **Aceptado como conflicto** entre la definición y la prosa de §3.1.1.4.10, que no da la proyección de un Quantity a token. Va a decisión del usuario (§2.7) |
| 3 | Codex y Fable | alta / media | F no es un patrón: es un artefacto del emparejamiento por posición con clave «\|». La expresión es `AuditEvent.authorization \| AuditEvent.agent.authorization`, no `purposeOfEvent` | **Aceptado.** Emparejamiento por multiconjunto (§2.3) y D4. El §1.2 tenía mal la expresión |
| 4 | Codex | alta | `readOld` colapsa duplicados y acepta un `resourceType` distinto (ejecutado); el hash de la entrada no ata el dumper | **Aceptado.** Identidad, inventario y manifiesto (§2.2, §2.3) |
| 5 | Codex | alta | Un `raw.Error` con salidas vacías pasa como igualdad (ejecutado). `server` no convierte en `line.Error` los errores por parámetro | **Aceptado.** Los errores fallan con diagnóstico (§2.3) |
| 6 | Fable | alta | «Pares comparados» infla la cifra: cuenta tipos sin rama de comparación (18 % en R4, 35 % en R5) | **Aceptado.** Conteo por tipo comparado (§2.3) |
| 7 | Fable | media | `searchindex` es inconsistente con `:text`: Identifier solo con `type.text` no da nada, aunque §3.1.1.4.10 lo nombra. `server` también lo pierde, así que el diferencial no lo ve | **Aceptado**, verificado en `adr001.go:115`. Es un defecto propio, y el oráculo lo comparte (`generated_test.go:17`). Se corrige (§2.6, D5) |
| 8 | Fable | media | B: un `urn` sin `Reference.type` pasa como «mismo Type/ID» sin verificar `Kind` | **Aceptado.** La clase B exige `Type` = `Reference.type` en `raw` y `Kind` coherente (D3) |
| 9 | Fable | media | C: «las filas vacías de la ADR-001» no es una cita de la especificación; falta decidir `:missing`/`:not` | **Aceptado en parte.** La clase C verifica en `raw` que no hay `system` ni `code`. La justificación es que un token sin sistema ni código no tiene nada que comparar (§3.1.1.4.10). `:missing` y `:not` quedan fuera, anotados |
| 10 | Fable | media | D: bug de `server` confirmado (`extractReference` exige `reference` string, y en CodeableReference es un objeto). La clase de hoy exige `perElementTrigger` | **Aceptado.** Clase propia, demostrada con `raw` |
| 11 | Fable | media | `serverdump` salta en silencio las líneas sin `resourceType` | **Aceptado.** Falla, y su manifiesto trae el conteo (§2.2) |
| 12 | Fable | media | Las clases anchas cumplen el criterio con etiquetas | **Aceptado.** Dorado de conteos por clase (§3.3) |
| 13 | Codex y Fable | media / baja | Las variantes inválidas se mezclan con la conformidad; cerca del 52 % de las diferencias está en recursos `invalid` | **Aceptado.** Se compara todo, se reporta por veredicto de HL7, y el positivo de cada clase sale de un `valid` (§3.5) |
| 14 | Codex y Fable | baja | Los +20 s eran una estimación; la evidencia no registra la duración de `check-server-diff` | **Aceptado** (§2.9). Medido por Fable: volcado 5,06 s y 526 MB, comparación 3,66 s |
| 15 | Fable | baja | Atar el hash de `tools/serverdump/main.go` | **Aceptado** (§2.2) |

**Sin hallazgos:** A conserva `display` para `:text`; B concuerda con `Reference.type` en las tres versiones; el volcado es determinista (dos corridas, mismo SHA); `-ndjson` no altera lo que escribe; no hay dependencias nuevas.

### Paso 4: aprobación (21-10-2026)

El usuario aprobó el plan ajustado, con la corrección de Identifier dentro del 001f. Para E eligió mantener `Unsupported` y reportar a HL7.

### Pasos 5 a 7: tests, implementación y validación (21-10-2026)

**Qué quedó:**

- `tools/serverdump` lee `-ndjson`. Una línea sin `name` ni `resourceType` es un error. Junto al volcado escribe `<out>.manifest.json`: el SHA-256 de la entrada, cuántos recursos leyó y escribió, y el SHA-256 de su código, que le pasa `scripts/server-diff.sh` con `-dumper-sha`.
- `scripts/server-diff.sh` escribe los generados con `TestWriteGeneratedForServerDiff` y vuelca ejemplos y generados. Después corre `TestGeneratedResources` y `TestDiffAgainstServerExtractor` juntos.
- `diff_server_input_test.go` contiene la lectura estricta (`readDump`), el inventario, el manifiesto (`sourceProblems`) y el volcado de los generados.
- `diff_server_test.go` compara dos fuentes por versión y cuenta los pares por tipo comparado y los no comparados. Un `raw.Error` es una diferencia sin explicar. Los tokens sin clave se emparejan como multiconjunto (`compareKeyless`). `allFromRaw` asocia los valores campo por campo y respeta la multiplicidad (`tokenSources`, `refSources`). Las clases nuevas son A, C, Identifier `type.text`, B, D y E, cada una verificada en `raw`. El reporte se separa por veredicto de HL7, y el dorado de clases está en `testdata/server-diff-classes.json`.
- La corrección de Identifier (§2.6) está en `adr001.go` y en el oráculo, y los dorados de los generados están regenerados.
- DESIGN §7 tiene las filas A a E.

**Hallazgos de la implementación:**

- **E era más ancha de lo que el plan pedía.** La primera versión aceptaba cualquier entrada de `Unsupported` con `ValueType` para la URL. Como `Unsupported` se acumula en el extractor, el `Quantity` de `MedicinalProductDefinition_x1` explicaba en R4B el token vacío de `_edges`, que es un Coding solo con `version`, o sea C. Ahora `rawHasChoiceOf` exige que el valor de `raw` sea el de un elemento del recurso cuyo nombre termina en ese tipo (formats.html §2.6.0.1.2: nombre más tipo en los elementos de elección). `raw` no trae tipos, porque fhirpath sin modelo no los sabe. El dorado registró el cambio: E pasó de 2 a 1 y C de 81 a 82 en R4B. Esto prueba que el dorado detecta un movimiento entre clases.
- **E existe en R4B y en R5**, no solo en R5. En R4B la expresión es `characteristic.value`; en R5, `value.ofType(Quantity) | value.ofType(CodeableConcept)`.
- **B sí tiene positivos válidos** (108 / 107 / 94). La nota de la sonda, que lo ubicaba solo en `_edges`, era incorrecta.
- **Desvío del criterio §3.5 para D.** Los 9 ClinicalUseDefinition generados de R4B son `invalid`, por `cud-1` (una regla semántica del recurso, que está en el backlog del 001d) y por la divergencia `rng-2`. Ningún error está en el `CodeableReference`, y los ejemplos oficiales de R4B no traen el caso. El positivo de D es el test escrito a mano (`TestDiffReferenceClasses`) más esas 27 instancias. Se cumplirá con un recurso `valid` cuando `gen` respete `cud-1`.
- **Las cifras de los ejemplos no cambiaron:** las 16 / 17 / 16 clases tienen las mismas cuentas que la evidencia `2026-10-21-0049`. Las reglas endurecidas no perdieron nada que ya estuviera explicado.
- **Tres reglas de la primera versión eran demasiado estrictas** y dejaban 9 diferencias sin explicar. Son estas, y se corrigieron con su sección:
  1. una referencia `contained` con `#id` (references.html §2.3.0.8);
  2. un canonical, que es un primitivo con su versión;
  3. un `urn:` en un elemento canonical, que es canonical (§3.1.1.4.13).

**Tests (paso 5)**, en `diff_server_unit_test.go`, que corren en `make check`:

| Test | Cubre |
| --- | --- |
| `TestDiffDumpIdentity` | D1: un duplicado, sin name, sin resourceType, un faltante, uno de sobra, otro tipo y un Error de server |
| `TestDiffManifest`, `TestDiffSourceProblems` | D2: otra entrada, lectura o escritura corta, otro serverdump y un manifiesto ausente, sobre archivos |
| `TestDiffKeylessTokenClasses` | D3: A, Identifier `type.text`, CodeableConcept y C, con sus negativos: un Coding con code, un Identifier con value, un texto inventado y un `system` presente |
| `TestDiffKeylessPairing` | D4: F, que da C más una igualdad |
| `TestDiffReferenceClasses` | D3: B con otro tipo, `urn` sin Kind urn, y D con otro id |
| `TestDiffClassesRejectCorruption` | Las sondas de Codex: una referencia corrupta, tokens intercambiados y duplicados. Con las clases anteriores pasaban |
| `TestDiffRawErrorIsNotEqual` | Un error de fhirpath de server no es una igualdad |
| `TestDiffUnsupportedQuantityToken` | E: otro code y un valor de otro tipo |
| `TestDiffGolden` | El dorado de clases detecta otra cifra |
| `TestTokenIdentifier` | D5 |

**Mutaciones (paso 7):** F1 a F13 en `scripts/mutations.py`. Cada una falla al menos un oráculo. F10 no compilaba en la primera versión (una variable sin uso) y se corrigió. La corrida completa dejó dos sin aplicar, X19 y Y11, que apuntaban al bloque de Identifier cambiado por §2.6. Se actualizaron con la misma intención: un token vacío agregado y la advertencia silenciada. Ya no las detectaba el oráculo de los generados, porque el Identifier de borde de `gen` trae solo `type.text` y ahora se indexa. Las detecta `TestSubtypesAndValuelessRows`, el test escrito a mano del Identifier vacío, que se agregó a `ORACLES`. El camino del Identifier sin `system`, `value` ni `type.text` queda cubierto por ese test y no por los generados. La corrida completa está en la evidencia del cierre.

**Costo:** `make check-server-diff` tarda unos 98 s de reloj, con 795 MB de RSS máximo (`/usr/bin/time -l`). La comparación misma tarda 8,6 s y `TestGeneratedResources`, 10,3 s; el resto es compilar y correr `serverdump`. La cifra que vale es la de la evidencia del cierre.

**Observación a HL7 (E), borrador para el Jira (FHIR Specification Feedback).** Se publica solo con la aprobación del usuario:

> **Title:** MedicinalProductDefinition-characteristic is a token parameter over Quantity values
>
> In R4B (4.3.0) the search parameter `MedicinalProductDefinition-characteristic` is `type: token` with expression `MedicinalProductDefinition.characteristic.value`, and `characteristic.value[x]` is `CodeableConcept | Quantity | date | boolean | Attachment`. In R5 (5.0.0) the expression is `MedicinalProductDefinition.characteristic.value.ofType(Quantity) | MedicinalProductDefinition.characteristic.value.ofType(CodeableConcept)`, so the `Quantity` branch is selected on purpose. The token section of search.html (§3.1.1.4.10 in R4) defines how token searches match Coding, CodeableConcept, Identifier, ContactPoint, code, boolean, uri and string, but not Quantity. Quantity values are searched with the quantity type (`[prefix][number]|[system]|[code]`). As published, a server has to invent semantics (for example, match `system|code` of the unit and ignore the value), and implementations differ. Suggested fix: drop the Quantity branch from the token parameter and add a separate quantity parameter (for example `characteristic-quantity`), or a composite of `characteristic-type` and a quantity value, as other resources do for `value[x]`.


### Paso 8: code review, ronda 1 (21-10-2026)

Codex y Fable revisaron en paralelo, cada uno en su copia. Ninguno dejó hallazgos de severidad alta. Cada hallazgo se confirmó con un test que falla antes de corregirlo (`TestDiffClassesRejectCrossedFields`, `TestDiffIdentifierTextFromRaw` y `TestDiffClassesNeedTheirRawSource`).

| # | Revisor | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex y Fable | media | La clase «Identifier.type.text» (de antes del 001f) aceptaba cualquier texto | **Aceptado.** El texto tiene que ser el `type.text` del mismo Identifier en `raw` |
| 2 | Codex | media | `allFromRaw` aceptaba el `Text` de otro objeto y un token sin clave dos veces | **Aceptado.** `tokenMatches` asocia el texto a su contexto: el text del CodeableConcept de un Coding, o el `type.text` de un Identifier. `consume` asigna cada valor a un objeto distinto |
| 3 | Codex y Fable | media | `refSources` aceptaba IDs que son prefijo (`strings.Contains`) y un `Kind` incompatible | **Aceptado.** `refParts` descompone el texto según references.html §2.3.0.2, sin el parser de searchindex, y exige Type, ID, versión y Kind exactos |
| 4 | Fable | media | Varias clases no miraban `raw`: referencia lógica, cada `type.coding`, `system\|` y un CodeableConcept solo con texto junto a uno con código | **Aceptado.** Toda clase de referencia exige `src`, que vale si la referencia sale de un objeto de `raw` o, en un elemento uri o canonical, si es el primitivo con su Kind. Las de token exigen `tokenSources` o `identifierTypesFromRaw`, y `rawTextSource` exige que no haya Coding con clave |
| 5 | Fable | baja | Un token vacío de server se atribuía a una Quantity o a una Reference | **Aceptado.** Un resultado de primer nivel cuenta como Coding solo si trae `version`, `display` o `userSelected` |
| 6 | Fable | baja | El camino solo de texto de `allFromRaw` aceptaba cualquier texto | **Ya cubierto** por la corrección 2 |
| 7 | Fable | baja | Citas equivocadas: contained es §2.3.0.8 y elección de tipos es formats.html §2.6.0.1.2 | **Aceptado**, verificado en hl7.org/fhir/R4. También `refParts` citaba §2.3.0.1 para la gramática, que es §2.3.0.2 |
| 8 | Fable | baja | Si el diferencial corre solo, los generados quedan sin oráculo (§2.4) | **Aceptado.** `TestDiffAgainstServerExtractor` corre `TestGeneratedResources` como subtest y se detiene si falla. El script corre un solo test |
| 9 | Fable | baja | `scripts/server-diff.sh` descartaba la salida del volcado de los generados | **Aceptado.** Muestra el log si falla |
| 10 | Fable | baja | `os` sombreaba el paquete (de antes del 001f) | **Aceptado.** Ahora es `olds` |

Al exigir `src` aparecieron 2 diferencias sin explicar en los ejemplos y 13 por versión en los generados: `source-uri` y `target-uri` de ConceptMap, parámetros reference sobre un `uri`, donde `raw` trae un primitivo. Se aceptan con el primitivo exacto y su Kind. Con todas las correcciones, el dorado de clases no cambió: las reglas más estrictas no dejaron de explicar ningún par real.

Mutaciones nuevas: F14 a F25, una por regla corregida. La corrida completa previa a la ronda 2 está en la evidencia de mutaciones más reciente.

### Paso 8: code review, ronda 2 (21-10-2026)

Fable no terminó: el límite de gasto de la organización cortó su corrida. Codex dejó 6 hallazgos de severidad media, todos reproducidos con un test que falla (`TestDiffRound2*`).

| # | Hallazgo | Resolución |
| --- | --- | --- |
| 1 | Un Coding solo con `code` (legítimo) quedaba sin explicar: `allFromRaw` lo trataba como primitivo | **Aceptado.** Los primitivos de `raw` son fuentes (`rawNodes`), y cada token se empareja con un objeto o un primitivo |
| 2 | `consume` era goloso y rechazaba una asignación válida | **Aceptado.** Ahora es un emparejamiento bipartito con caminos de aumento |
| 3 | Una referencia `Unknown` con ID vacío y versión inventada se aceptaba | **Aceptado.** Ver abajo |
| 4 | Con un primitivo `uri`, se aceptaban `Type` y `Version` inventados | **Aceptado.** Ver abajo |
| 5 | «every type.coding» aceptaba que faltara un Coding | **Aceptado.** Tiene que ser el multiconjunto completo de los Coding con clave |
| 6 | Un `system\|` duplicado reutilizaba la misma fuente | **Aceptado.** Las clases individuales exigen tantas fuentes como valores iguales (`>= len(ns)`; en referencias, `need`) |

**Cambio de diseño (3 y 4).** Las correcciones por campo no convergían, así que la verificación en `raw` cambió de forma. `refCandidates` deriva de cada objeto o primitivo de `raw` las referencias completas posibles, sin el parser de searchindex, y un valor se explica solo si es igual a una de ellas en todos sus campos. Las lecturas posibles son:
- la literal de references.html §2.3.0.2, con un tipo que es recurso del modelo de la versión (`isResource`);
- la opaca, sin Type/id inventados, cuando el texto no es literal;
- contained (§2.3.0.8), urn y logical;
- canonical con `|version` (§3.1.1.4.13).

Al exigir el tipo de recurso apareció un caso real: `OrganizationAffiliation-orgrole1.json network` con `.../Network/patriotppo`. `Network` no es un recurso, y searchindex acierta al leerlo como opaco.

El dorado de clases cambió en un par de R5. `PlanDefinition_x1 definition` es un canonical de `action.definition` que `server` pierde. Antes caía en «se pierde una rama de la unión» por una coincidencia de texto; ahora cae en «el Extractor pierde los valores», porque el primitivo de `raw` es exactamente el canonical de searchindex. Es la clase con la prueba más estricta, y el dorado quedó revisado así.

Mutaciones nuevas: F26 a F31. `TestDiffLiteralNeedsAResourceType` cubre la regla del tipo de recurso, que los tests unitarios no ejercitaban.

### Paso 8: code review, ronda 3 (21-10-2026), sin convergencia

Revisó Opus en lugar de Fable, que estaba cortado por el límite de gasto. Codex se relanzó dos veces: la primera, el disco del sistema se llenó; la segunda, su tarea anterior seguía abierta. Opus dejó **8 hallazgos de severidad media**, cada uno con su sonda que falla (`scratchpad/rev001f-r3-opus/repo/diff_r3probe_test.go`), y un parche que los corrige sin cambiar el dorado (`r3-hardening.patch`).

- **Clases que todavía no se prueban contra `raw`:**
  1. `KindResource`, con `fromRaw` por texto;
  2. la de rama de la unión, con `fromRaw` por texto;
  3. la de fecha (`dates`), que no verifica el `system`;
  4. el token de CodeableReference, sin ninguna verificación;
  5. `_history` más `resolve()`, que no verifica Type/ID: la fuente tiene que ser el recurso, porque `raw` la pierde;
  6. la rama de Type/ID iguales, que no verifica Kind ni versión.
- **Casos legítimos que quedan sin explicar:**
  7. `need` cuenta referencias de la misma URL, no valores iguales;
  8. lo mismo con `system|` y displays distintos.
- **Bajos:** el canonical sin multiplicidad, los strings tomados de cualquier campo y el emparejamiento sin clave por texto combinado.

**Diagnóstico.** Cada ronda encontró otra clase que se verificaba por su cuenta, con su propia regla. El defecto es de diseño: hay N clases y N verificaciones, en vez de una sola verificación. Se consultó al usuario (tope de 3 rondas, skill paso 8).

Codex también terminó su ronda 3, con 6 hallazgos de severidad media:
- `need` cuenta pares de la misma URL, no valores iguales;
- la multiplicidad no se exige en canonical ni en CodeableReference;
- un Identifier recortado a su primer `type.coding` pasa;
- la lectura del Type de una referencia no sigue la ADR-002 (un `urn` con un modelo lógico en `Reference.type`, o una condicional con `type`);
- `mailto:` se rechaza;
- un primitivo literal puede perder Type/ID.

**Decisión del usuario (21-10-2026): rediseño con una sola regla.**

### Rediseño tras la ronda 3: una sola verificación contra `raw`

**Antes.** Cada clase verificaba por su cuenta que el valor de searchindex saliera de `raw`, con su propia regla (substring, `tokenSources > 0`, `need`, `src`…). Cada ronda encontró una clase cuya regla estaba incompleta.

**Después.** Por cada par recurso-parámetro, antes de comparar con `server`:

1. **Una sola prueba, `provenFromRaw`.** El multiconjunto completo de valores token y reference de searchindex tiene que tener un emparejamiento bipartito completo con las fuentes. Cada valor es igual en todos sus campos a la lectura de una fuente distinta.
   - **Fuentes:** los objetos y primitivos de `raw` y, cuando la expresión usa `resolve()`, los objetos Reference del recurso. `raw`, sin modelo, pierde lo que filtra `resolve()`.
   - **Si falla:** la diferencia queda sin explicar, nombrando el valor que no tiene fuente. Ninguna clase puede saltársela.
2. **Las clases del lado de searchindex son solo etiquetas.** Por ejemplo: display solo, `type.text`, urn con `Reference.type`, versionada, contained, canonical, lógica, `KindResource`, unión y por elemento. Ya no verifican nada por su cuenta: `need`, `src` y los `tokenSources > 0` de cada clase se eliminan.
3. **Los valores que solo trae `server`** siguen con su evidencia en `raw`: el token vacío desde un Coding sin clave, E desde `Unsupported` más el tipo del valor, y la contraparte de ContactPoint.

**La lectura de cada fuente es única y determinista.** Se escribe desde la ADR-002 y la especificación, no desde el código de searchindex.
- **Referencia, según el texto:**
  - `#id` es contained (references.html §2.3.0.8);
  - `urn:` es urn;
  - `http(s)://…` con Type/id[/_history/v] al final, con un Type que es recurso del modelo, es absoluta literal;
  - otro texto con esquema (`x://…` o `mailto:`) es absoluta opaca;
  - exactamente `Type/id[/_history/v]` es relativa (§2.3.0.2);
  - lo demás es unknown.
- **Type desde `Reference.type`:** solo si es un tipo de recurso del modelo, y nunca en contained ni unknown (§2.3.0.1).
- **Sin `reference` y con `identifier`:** es lógica.
- **Un objeto con `resourceType` de recurso:** es `KindResource` (§3.1.1.4.12), con Type y el id.
- **Un primitivo:** su lectura literal y, además, como canonical, `url|version` (§3.1.1.4.13).
- **Token:** `system` y `code` o `value`, `display`, el texto de su contexto y, en un Identifier, el multiconjunto exacto de sus `type.coding` con clave. El de ContactPoint es solo `value` (DESIGN §7). Un primitivo es su valor.

**Fuera de la regla:** los `string`, que tienen su propio oráculo desde el recurso (normalización, §3.1.1.4.8), y el emparejamiento sin clave por texto combinado (bajo, Opus). Quedan registrados como limitación.

**Tests primero:** las sondas de Opus (`diff_r3probe_test.go`) y de Codex (`review_round3_test.go` y `review_r3_extra_test.go`) pasan al repo como `TestDiffRound3*`. Los valores esperados se fijan contra la ADR-002 y la especificación, no contra lo que produce el extractor. Las mutaciones F que apuntaban a reglas eliminadas se reescriben contra `provenFromRaw` y la lectura única.

La ADR-002, `reference.go`, `reference_test.go` y `internal/gen/catalog.go` citaban §2.3.0.1 para la gramática literal y §2.3.0.4 para contained. Son §2.3.0.2 y §2.3.0.8, y quedaron corregidas en este cambio. Las citas de §2.3.0.1 que hablan de `Reference.type` son correctas.

#### Implementación del rediseño (21-10-2026)

- **Fuentes por estructura (`isSource`).** Un valor sale de un resultado de la expresión, de un Coding de un CodeableConcept o del `concept` o el `reference` de un CodeableReference (§3.1.1.4.10 y §3.1.1.4.12). Un objeto más adentro no es fuente. Ejemplo: el `type` de un Identifier servía de fuente a un token de solo texto y se aceptaba un Identifier con value como «text-only». Lo detectó `TestDiffKeylessTokenClasses`.
- **E compara solo system y code.** Su evidencia la tomaba de `tokenMatches`, que ahora exige display y text exactos, y `server` no guarda display. `tokenSources` quedó sin uso y se eliminó.
- **Diferencial real:** ninguna diferencia sin explicar en las seis fuentes. El dorado de clases movió una etiqueta en los ejemplos de R4 y de R4B. En `AuditEvent-example-disclosure` `patient`, el valor versionado se prueba ahora desde el recurso, porque `resolve()` lo deja fuera de `raw`. Así, el par completo queda como «per-element» en vez de llevar dos etiquetas (unión y `_history`). Las etiquetas no deciden nada.
- **Mutaciones:**
  - **Reescritas** contra `provenFromRaw`, `tokenMatches`, `sameTypes`, `readReference` y `refCandidates`: F1, F14, F18, F20 a F23, F25 y F27 a F31.
  - **Nuevas:** F32 (fuentes a cualquier profundidad), F33 (canonical sin versión), F34 (ContactPoint con cualquier value) y F35 (E con cualquier token de `server`).
  - **Eliminadas:** F10 y F13. Solo cambiaban una etiqueta, que ya no decide nada.
  - **Huecos que dejaron F20, F22, F30 y F34:** se cubrieron con `TestDiffRedesignFieldExactness` y dos filas nuevas en `TestDiffRound3ReferenceReading`.
- **Corrida completa de mutaciones:** se detectaron 207 de 210. F22, F30 y F34 seguían vivas porque sus negativos no discriminaban: sin fila de `server`, el valor quedaba sin explicar de todos modos. Se reescribieron con la misma fila en `server`, de modo que solo `provenFromRaw` puede rechazarlas, y ahora se detectan.

### Paso 8: code review, ronda 4 (21-10-2026), sobre el rediseño, sin convergencia

Revisaron Codex (`diff_server_round4_test.go`) y Fable (`diff_server_round4_fable_test.go`, con un parche para 1 y 2). Las once pruebas fallan en el repo, así que todos los hallazgos están confirmados.

| # | Revisor | Severidad | Hallazgo |
| --- | --- | --- | --- |
| 1 | Codex y Fable | media | La clase de fecha de `paramClass` decide antes de `provenFromRaw`: acepta un system inventado y una fuente usada dos veces |
| 2 | Codex y Fable | media | El rescate con `resolve()` toma toda Reference versionada del recurso, sin mirar la ruta de la expresión ni el `is X` |
| 3 | Codex | media | Una Reference versionada que ya está en raw entra dos veces como fuente |
| 4 | Codex (media) y Fable (baja) | media | `Kind` no se verifica: con `Kind: ContactPoint`, un Identifier pierde su system como si fuera deliberado |
| 5 | Fable | baja | `readReference` diverge de la ADR-002: `urn:` que no es uuid ni oid, un condicional absoluto, `#id` con un id inválido y la base del regex de §2.3.0.2 |
| 6 | Fable | baja | Un primitivo tiene dos lecturas, canonical y literal: un canonical indexado como literal pasa |
| 7 | Fable | baja | `rawKeylessCodings` no filtra con `isSource` |
| — | Fable | sospecha | En la clase por elemento, una `string` se acepta si aparece en cualquier campo de raw, sin normalizar |

Es la ronda extra después del tope de 3. Se consulta al usuario.

**Decisión del usuario (21-10-2026):** corregir todo y hacer una ronda 5. El 6 queda como limitación.

**Correcciones de la ronda 4:**
1. **Fecha:** la clase exige `allFromRaw`, como toda clase.
2. **Rescate de `resolve()`** (`resolvedSources`, sobre el parche de Fable, más estricto):
   - recorre la ruta completa de cada rama `Tipo.ruta.where(resolve() is X)` desde la raíz del recurso (`followPath`), no una clave a cualquier profundidad;
   - exige que la lectura tenga el tipo X;
   - descuenta las ocurrencias que raw ya trae, porque la unión de FHIRPath no repite valores (hallazgo 3).
3. **`Kind` (`kindFits`):** se acota con la estructura de raw.
   - un primitivo tiene un tipo en minúscula;
   - un Coding bajo un resultado es CodeableConcept, y bajo `concept`, CodeableReference;
   - con `code`, Coding; con `coding` o solo `text`, CodeableConcept;
   - con `value`: un ContactPoint tiene `system` sin «:», porque es un code de contact-point-system, y no tiene `type` ni `assigner`; un Identifier no tiene `rank`.
   - De paso, corrigió una prueba de la ronda 3 que ponía `Kind: Coding` a los Coding de un CodeableConcept (ADR-001 dice CodeableConcept).
4. **Lectura de referencias:** se alineó con la ADR-002:
   - `urn:` solo uuid y oid;
   - una condicional es unknown;
   - `#` con un id según su gramática;
   - la base de una absoluta puede ser cualquiera.

   La ADR-002 ahora escribe esas reglas: antes no las mencionaba. En la base se aparta deliberadamente de la regex de §2.3.0.2, que «es verdadera si la referencia es coherente con una API FHIR», verificado en hl7.org/fhir/R4. El parser no cambió.
5. **`rawKeylessCodings`** filtra con `isSource`.
6. **Limitación:** un primitivo tiene dos lecturas, canonical y literal. Que searchindex lea un canonical como literal lo detecta solo el oráculo de índice esperado de los generados, que conoce el tipo del elemento.
7. **La sospecha de las `string`** en la clase por elemento se confirmó: `rawStrings` aceptaba cualquier texto de raw, como `HumanName.use`, sin normalizar. Ahora `stringSources` exige:
   - un resultado primitivo, o un campo de HumanName o Address de los que lista search.html §3.1.1.4.8;
   - la normalización del oráculo;
   - una fuente sin repetir.

   La clase de unión de `compareStrings` usa las mismas fuentes. Prueba: `TestDiffRound4StringSources`. Mutaciones: F46 a F48. El diferencial real no cambió.

La P4 de Fable comparaba con `ParseReference`. Se reescribió con valores esperados desde la ADR-002 (`TestDiffRound4ReadingFollowsADR`). La P5 no se tomó, por ser el punto 6. El diferencial real sigue sin diferencias sin explicar y sin cambios en el dorado. Las mutaciones nuevas son F36 a F45, y F27 y F30 se reanclaron.

**Mutaciones tras la ronda 4:** corrida completa con `MUTATION_FRESH=1` (`docs/evidence/2026-10-21-2118-mutations.md`): se detectaron 222 de 223. F31 seguía viva porque la condicional sale antes del paso de `Reference.type`. Se cubrió con una ruta incompleta con `type` en `TestDiffRound3ReferenceReading`, y ahora se detecta.

### Paso 8: code review, ronda 5 (21-10-2026)

Revisan Codex y Fable sobre copias nuevas. Verifican las correcciones de la ronda 4 y buscan hallazgos nuevos.

Resultado, sin convergencia. Las 7 correcciones de la ronda 4 están verificadas, pero hay hallazgos nuevos. Todos son sintéticos: ninguno aparece en los corpus, y el diferencial real sigue verde.

| # | Revisor | Severidad | Hallazgo |
| --- | --- | --- | --- |
| 1 | Codex | media | `kindFits`: un Identifier con system sin «:» (`local-mrn`) pasa como ContactPoint y pierde su system |
| 2 | Codex | media | Rescate de `resolve()`: una rama repetida da dos veces la misma ocurrencia, y el descuento por URL quita una Reference distinta con otro identifier |
| 3 | Codex y Fable | media | `compareStrings`: la clase de fecha y la de unión reutilizan fuentes, y la clase «omitida» buscaba en todo el recurso (`stringsUnder`), no en raw. Fable lo corrigió en su copia |
| 4 | Codex | media | CodeableConcept `{"text":"T","coding":[{"display":"D"}]}`: se acepta un token de solo texto además del de display |
| 5 | Codex | baja | `kindFits` acepta cualquier tipo en minúscula, como `notAFHIRType` |
| 6 | Codex | baja | `compareRefFields` contradice la lectura corregida (urn no uuid y opaca con tipo) |
| 7 | Codex | baja | `resolveBranch` ignora un `.where(...)` posterior |
| 8 | Fable | baja | `kindFits` deja que un tipo encaje en campos que no tiene (`text`, `display`). Corregido en su copia |

Pruebas: `diff_server_round5_test.go` de Codex, las nueve fallan en el repo. Las correcciones de Fable están en `scratchpad/rev001f-r5-fable/repo`, con F49 a F51.

**Decisión del usuario (21-10-2026):** corregir los hallazgos de la ronda 5 y cerrar el 001f sin otra ronda. El alcance del diferencial queda escrito más abajo.

**Correcciones de la ronda 5.** Todas tienen su prueba en `diff_server_round5_test.go` y su mutación.
1. **ContactPoint:** el system tiene que ser uno de los códigos del binding requerido de `ContactPoint.system`. Los códigos se leen del package núcleo de cada versión, siguiendo elemento → binding → ValueSet → CodeSystem (`contactPointSystems`); no están escritos en el test. Sin ese conjunto, en las pruebas unitarias, nada es ContactPoint. Prueba: `TestDiffContactPointFromItsBinding`. Mutación: F52. F37 se eliminó, porque F52 cubre su regla.
2. **`resolve()`:**
   - cada rama de la unión tiene que ser exactamente `Tipo.ruta.where(resolve() is X)`, así que un `where` posterior no rescata;
   - una ocurrencia alcanzada por dos ramas cuenta una vez;
   - lo que raw ya trae se descuenta por el objeto completo, no por la URL.

   Mutaciones: F53 a F55.
3. **`string`** (Fable lo corrigió en su copia; se tomó):
   - la clase «omitida» usa los campos de los resultados de raw (`stringFieldSources`), no el recurso entero (se eliminó `stringsUnder`);
   - fecha, unión y omitida consumen un presupuesto por ocurrencia;
   - la unión descuenta las fuentes ya emparejadas con `server`.

   Mutaciones: F49, F51 y F58.
4. **Respaldo de texto del CodeableConcept:** solo si ningún Coding produce token, y un Coding con display sí lo produce (ADR-001; `hasIndexableCoding`). Mutación: F57.
5. **Kind primitivo:** además, un tipo que el modelo conoce (`ParentType` no vacío, medido en R4, R4B y R5). Mutación: F56.
6. **`compareRefFields`:** ya no infiere `Kind`, que ya probó `provenFromRaw`.
7. **`kindFits`** (Fable): un tipo no encaja en campos que no tiene. Mutación: F50.

El diferencial real sigue sin diferencias sin explicar y el dorado no cambió.

**Alcance del diferencial (cierre).** El diferencial explica por qué searchindex difiere de `server`. No es el oráculo de corrección de searchindex: ese papel lo cumple el oráculo de índice esperado (`TestGeneratedResources`), que corre antes como precondición. Probar desde raw, que llega sin modelo, es una reconstrucción estructural. Sus límites conocidos:
- un primitivo tiene dos lecturas, canonical y literal;
- distinguir Identifier de ContactPoint depende del system (un Identifier con system `phone` pasaría);
- el rescate de `resolve()` reconoce solo la forma `Tipo.ruta.where(resolve() is X)`;
- las cotas estructurales de `kindFits`.

Las rondas 4 y 5 encontraron solo casos sintéticos, ninguno en los corpus.

**Mutaciones finales:** 232 de 232 detectadas.
- En la corrida completa con `MUTATION_FRESH=1` (`docs/evidence/2026-10-21-2247-mutations.md`), F30 y F58 no compilaban, y F53 y F55 no hacían nada:
  - F53 quitaba solo el `^`, y el `$` igual rechazaba el `where` posterior;
  - F55 cambiaba solo un lado del descuento.
- Reescritas, las cuatro se detectan (`docs/evidence/2026-10-21-2327-mutations.md`).

## 7. Cierre (21-10-2026)

- **Evidencia:** [`docs/evidence/2026-10-21-2332.md`](../evidence/2026-10-21-2332.md), de `make evidence`, con duración y RSS por paso: `make check`, ejemplos oficiales, generados, generador, veredictos y causas de HL7, y `make check-server-diff` sobre las seis fuentes.
- **Review:** cinco rondas.
  - Las rondas 1 y 2 se corrigieron.
  - La ronda 3 no convergió, y el usuario eligió el rediseño a una sola regla.
  - Las rondas 4 y 5 dejaron solo casos sintéticos. Se corrigieron, y el usuario decidió cerrar tras la 5. Los límites conocidos están en «Alcance del diferencial».
- **Pendientes fuera del repo:**
  - la observación a HL7 de la clase E, que el usuario sube a Jira;
  - el ticket de la errata de R4B.
- **Commit:** el usuario lo pidió el 22-10-2026.
