# Incremento 001c — Validez contra HL7, cobertura validada y diferencial sobre los generados

**Estado:** cerrado. El plan lo aprobó el usuario el 18-10-2026, y el code review convergió en la ronda 3 · **Fecha:** 18-10-2026 · **Proceso:** `NUCLEO.md` §10
**Origen:** el 001b dejó la cobertura «de alcance», con instancias sin validar (plan 001b, H5). Antes de decidir si `gen` repara contra HL7, hay que medir la tasa de inválidas.

## 1. Revisión previa (paso 1)

### 1.1 Qué hay

| Pieza | Dónde | Decisión preliminar |
| --- | --- | --- |
| Runner de `validator_cli` con caché de veredictos por contenido (`.jsonl`), `user.home` aislado, `-tx n/a`, lotes de 1000 y timeout por lote | `go-fhir-mutator` `internal/hl7` (`hl7.go`, `cache.go`), commit `f39eafa` | **Tomar y mejorar.** Hoy solo conoce R4 (`Probe`: `ids` con `4.0.1`); hay que agregar R4B y R5. Es `internal`: se copia citando el archivo, la función y el commit, igual que con `gen` |
| Aislamiento de abortos: si `validator_cli` aborta, anota la instancia como excepción, la saca y revalida el resto | mutator `Runner.batch` | **Tomar.** La medición lo necesitó (§1.2) |
| `serverdump` | `tools/serverdump` | **Mejorar:** que acepte un directorio, no solo un `.tgz` (plan 001b, H11) |
| `validator_cli` | `~/tools/validator_cli.jar` 6.10.2 (Git `d06577dbc5c6`), Java 24 | Referencia de validez (carta §10) |

### 1.2 Medición: tasa de inválidas

**Sonda (scratchpad, no es evidencia del repo):**
- Exportación de `g.Instances(rt, Hints{})`: R4 1.352, R4B 1.372 y R5 1.735 instancias. Sin `Hints` hay menos variantes `_t` que en `TestGeneratedResources`.
- `validator_cli -version <v> -tx n/a`, con aislamiento de abortos como en mutator. 38 minutos en total.
- El comando y los datos del 001c tienen que quedar en el repo (§3).

**Resultado: 100 % de inválidas en las tres versiones**, con errores concentrados en pocas causas sistémicas del generador:

| Clase | R4 | R4B | R5 | Causa en `gen` |
| --- | --- | --- | --- | --- |
| `TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE` | 1.340 | 1.362 | 1.725 | `canonicalBase` en `example.org` (`meta.profile` y otros canonical): HL7 lo rechaza en ese contexto |
| `Resource_RES_ID_Malformed_Chars` | 1.340 | — | — | **No es de `gen`:** el package R4 declara `Resource.id` como `string` (en R4B y R5 es `id`), y el validador aplica el regex de `id` (§3.7) |
| `INVALID_DISPLAY_NAME` y `Terminology_TX_NoValid_16` | — | — | 1.725 | R5: `Resource.language` y `meta.security` con relleno; binding `required` a `all-languages`, que no se expande |
| «Unexpected internal condition - unsupported code system…» | 1.050 | 1.082 | 1.411 | `meta.tag` con `version` de relleno sobre un CodeSystem conocido. El mensaje sin formatear (`{0}`) parece un defecto del validador; falta verificarlo |
| Display de un código del binding | 422 | 426 | (en R5, la fila de arriba) | El `display` es de relleno, no el del CodeSystem |
| `SimpleQuantity` con `comparator` (`sqty-1`) | 282 | 316 | 466 | Se llena un elemento que el perfil prohíbe (max = 0) |
| `Attachment.size` y `hash` | 272 | 246 | 388 | Valores de relleno incoherentes con `data` |
| Invariantes (`drt-1`, `rng-2`, `tim-10`, `drq-*`, `tsk-1`, `age-1`, `sdf-*`, `eld-*`, …) | ~150 c/u | ~150 c/u | ~220 c/u | Restricciones FHIRPath que `gen` no evalúa |

El detalle por versión (clases, conteos y un ejemplo de cada una) está en la sonda; el comando del repo lo regenera (§3).

### 1.3 Defectos de otros (principio 10)

1. **`validator_cli` 6.10.2 aborta toda la corrida** (sin reporte) ante dos entradas, en lugar de reportar un issue y seguir:
   - `java.lang.Error: at fetchResourceVersions, but a version is found in the uri - should not happen ('http://terminology.hl7.org/CodeSystem/v2-0360|2.7')`. R4: `Practitioner.json` y `Practitioner_lists.json`.
   - `FHIRException: NullPointerException: Cannot invoke "java.util.List.add(Object)" because "errList" is null`. Todas las variantes de `ValueSet`, en las tres versiones.

   Entradas reducidas por borrado (sonda `reduce.py`). **Se reproducen también en 7.0.2** (Git `de3463393298`, 15-10-2026), la última versión:
   - **Crash 1:** `{"resourceType":"Practitioner","qualification":[{"code":{"coding":[{"system":"http://terminology.hl7.org/CodeSystem/v2-0360|2.7","version":"…"}]}}]}`. Hace falta el `version`: sin él no se reproduce.
   - **Crash 2:** cualquier `ValueSet.compose.include` o `exclude` con un `valueSet` que no se resuelve, sea `localhost` o `example.org`.

   No hay duplicados en `hapifhir/org.hl7.fhir.core` (búsqueda del 18-10-2026). El issue está redactado (anexo A). **Decisión del usuario (18-10-2026): no se publica; queda anotado.**
2. **Package R4 core 4.0.1:** 6 `CodeSystem.url` llevan la versión pegada (`…/v2-0360|2.7`, `|2.3.1`; `v2-0006|2.4`, `|2.1`; `v2-0391|2.6`, `|2.4`), y sus ValueSet las incluyen así. `gen` las copia en `Coding.system`.
   - R4 no tiene un invariante que lo prohíba.
   - R5 agregó `cnl-1` («URL should not contain | or #»), con severidad warning.
   - En R4B y R5 ya no vienen en el package.
   - Es un dato de la especificación publicada: va como observación a HL7, no se rodea. La decisión sobre `gen` la toma el usuario en el plan.

## 2. División (ajustada por la ronda adversarial, hallazgo 11)

Medir por nodo sobre instancias 100 % inválidas mide sobre todo cascadas: en R5, el 81 % de los errores sale de un solo `Resource.language` (hallazgo 1). Por eso primero se mide por instancia y por clase, después se corrige `gen`, y la cobertura por nodo viene al final.

| Incremento | Alcance |
| --- | --- |
| **001c** (este) | Runner de HL7, caché de veredictos versionada, veredicto **por instancia y por clase**, reporte reproducible |
| 001d | Correcciones de `gen` por causa sistémica, ordenadas con el reporte del 001c |
| 001e | Cobertura validada por nodo, sobre instancias ya corregidas. Requisitos que ya trae: hallazgos 4, 5, 6 y 13 (§6) |
| 001f | Diferencial con `server` sobre los generados (`serverdump` con directorio) |

## 3. Alcance del 001c

**Dentro:**
1. **`internal/hl7` e `internal/verdict`**, solo para tests, copiados de mutator en `f39eafa`, citando el archivo y la función (R1-7):
   - `Runner`, `Cache`, `verdict.Issue`, `verdict.Divergence` y la normalización que ya existe (`NormalizeHL7`, que viene de `go-validator` `hl7diff`).
   - **Idioma:** los comentarios en inglés del código copiado se conservan, para compararlo con el origen. Cada archivo lleva una cabecera en español con la cita. Es una excepción a la regla «comentarios en español», solo para el código copiado.
   - **Mejora: lectura estricta** de la salida (R2-C8). Hay que comprobar el tipo de cada recurso del Bundle, la severidad dentro del conjunto conocido y los campos obligatorios. Ante un dato ambiguo, falla; nunca lo deja como «cero errores».
2. **Versiones desde la especificación** (R1-10, R2-C1, R2-F3):
   - El `-version` y el id de core se leen del `package.json` de cada `.tgz` fijado. Se aceptan las dos claves, `fhir-version-list` (R4) y `fhirVersions` (R4B, R5); si las dos están y difieren, o no hay una versión única, falla.
   - Hay un test sobre los tres `.tgz` oficiales.
3. **Ambiente cerrado y fijado** (R1-9, R2-C5, R2-C6, R2-F4, R2-F5):
   - El jar va con su SHA-256 y su URL de release en `scripts/validator.sha256`. `make hl7` se niega si el jar no coincide, salvo con un flag explícito de cambio de línea base.
   - Los 8 packages de la corrida van con su SHA-256 en `scripts/packages.sha256`: core, `hl7.terminology*`, `uv.extensions*` y `xver-extensions`. El `user.home` aislado se puebla desde esos `.tgz`, y el validador corre siempre con `-no-http-access`. Fable midió que así termina con el mismo `Package Summary`.
   - La caché de terminología (`default-tx-cache`, hoy en el `TMPDIR` del sistema) se aísla con `-txCache=<dir>` dentro del ambiente. Verificado el 18-10-2026 con 6.10.2: el log dice `Terminology Cache at <dir>` y, con `-no-http-access` y el home poblado, termina con exit 0 y el mismo `Package Summary`.
   - El hash del ambiente excluye lo que el validador escribe al instalar (`.index.json`, `packages.ini`).
4. **Qué se versiona** (R1-8, R1-12, R2-C2, R2-F8):
   - **Repo:** `testdata/hl7/<versión>.jsonl`, con una línea por instancia y la clave `<tipo>/<variante>`. Cada línea trae el hash del contenido, la clase y las identidades de error ordenadas: message-id, o el texto normalizado cuando falta (6/5/3 errores sin message-id). Lleva una cabecera con el SHA del jar y el hash del ambiente. Pesa decenas de KB y el diff se puede revisar, porque muestra instancias y no hashes.
   - **`.cache/hl7/`:** la caché completa por issue, que no se versiona y es la que usa `make hl7` para no revalidar.
   - **Test:** clasificar desde una corrida real y desde la caché tiene que dar exactamente lo mismo.
   - `make hl7` poda las claves que ya no se generan y registra el tiempo de cada lote en su log (R2-F11).
5. **Población:** la del oráculo. `make hl7` y el test usan la misma función que `TestGeneratedResources` (`hintsFor`) (R1-3).
6. **Clases: conformidad y completitud por separado** (R1-2, R2-C3, R2-C4, R2-F6, R2-F7):
   - **Conformidad:**
     - **inválida** si queda algún error que no sea una divergencia;
     - **válida** si no queda ninguno;
     - **sin veredicto** si el validador lanzó cualquier excepción, aunque haya seguido.
   - **Completitud:** un atributo aparte. Se marca cuando un issue coincide con una divergencia conocida del validador.
   - Las divergencias se modelan como `verdict.Divergence` de mutator, con `Reason` y su issue (anexo A). La firma es un message-id más un patrón exacto, no «contiene `{0}`». **El criterio va en una ADR (ADR-004)**: una divergencia no suprime errores ni reemplaza una regla FHIR.
   - Hoy las divergencias son `{0}` y el NPE dentro de `rng-2` y `ratrng-2`. Quedan como pérdidas conocidas, con su entrada reducida, la regla aplicable y el resultado esperado.
   - Hay un fixture escrito a mano en `testdata` con una instancia por combinación de clases.
7. **Pérdidas conocidas, cada una con su test** (principio 10.3; R2-F2, R2-F9):
   - R4 `Practitioner` y `Practitioner_lists`: sin veredicto por el `system` `|2.7` del package (§1.3).
   - Todas las variantes de `ValueSet`: sin veredicto por el NPE de `compose.valueSet`.
   - **R4 `Resource.id`:** el package de R4 lo declara `string` (extensión `structuredefinition-fhir-type`), y R4B y R5 lo declaran `id`. Falta verificar qué dice la página `resource.html` de R4. `gen` sigue la regla 5, y el validador aplica el regex de `id`. Validador y package no coinciden: es una pérdida conocida (principio 10.4). Se reclasifica en §1.2; qué hacer en el 001d lo decide el usuario.
8. **Reporte por versión**, en `make evidence`. Es **informativo, sin umbrales**, mientras no haya instancias válidas (R2-F10). Trae:
   - las instancias por clase;
   - las clases de error por cantidad de instancias, distinguiendo las sistémicas;
   - la cobertura «validada sin terminología».
9. **Targets** (R2-C7, R2-F1):
   - `make check` no depende de las definiciones ni de Java. Corre los tests unitarios de `internal/hl7` y `verdict` y el fixture.
   - **`make check-hl7`**, sin Java y con los packages, lo corre `ci`. Exige un veredicto por instancia y la cabecera fijada. Si falta un prerrequisito, falla, no se salta.
   - `make hl7`, con Java, actualiza.
10. **Tests y mutaciones:** casos de normalización con el esperado escrito a mano a partir de la salida real; el fixture del punto 6; una corrida real contra la caché. Mutaciones:
    - una lectura que acepta una severidad desconocida;
    - un Bundle con un recurso de otro tipo;
    - una excepción que no deja la instancia sin veredicto;
    - una divergencia que suprime un error real;
    - una cabecera que no se compara;
    - una poda que borra claves vigentes.

**Fuera:** las correcciones de `gen` (001d), la cobertura por nodo (001e), el diferencial (001f) y la terminología real.

## 4. Criterio de salida

1. `make check` en verde sin packages ni Java. `make check-hl7` en verde en `ci`. `make hl7` en verde con Java, con el jar y los packages fijados y `-no-http-access`.
2. El reporte de R4, R4B y R5 sale de un comando del repo y está en `make evidence`.
3. Cada mutación de §3.10 la detecta un oráculo.
4. La ADR-004 está escrita, y las pérdidas conocidas de §3.7 tienen su test y su entrada en el anexo A.

## 5. Riesgos declarados

- **El costo:** unos 40 minutos desde cero. La caché por issue en `.cache/` lo hace incremental por contenido. El 001d va a cambiar todas las instancias, así que conviene poder correr `make hl7 RT=<tipo>`.

## 6. Requisitos que pasan al 001e (cobertura por nodo)

- **Hallazgo 4:** los errores en la raíz se atribuyen a los elementos que nombra la `expression` del constraint, leída de la StructureDefinition. Un error de raíz sin un nodo claro invalida la instancia.
- **Hallazgo 5:** un valor queda validado si no hay error sobre las hojas que el oráculo consume ni sobre sus ancestros.
- **Hallazgo 6:** a los primitivos ambiguos se les busca la ubicación del elemento (`ElementOf` en fhirpath 1.16.5). Si no se encuentra, quedan «sin atribución».
- **Hallazgo 13:** un oráculo entre librerías con mutantes de mutator, de un solo defecto y confirmados por HL7, sobre instancias válidas.

## 7. Registro

**Ronda adversarial 1 (18-10-2026),** con un revisor Opus independiente (R1-n): 3 hallazgos altos, 9 medios y 1 bajo/medio. Se verificaron con los datos: los conteos de 1 y 2 coinciden exactamente (94.987 `displayLanguage` de 116.888 en R5; `{0}` 1.231/1.695; NPE en constraint 256/14), y la importación de `verdict` y el `nodes[0]` están en el código. **Todos aceptados:**
- 3, 7, 8, 9, 10, 12 → §3.
- 2 → §3.6, con una clase «dudosa».
- 11 → §2: el orden se invierte.
- 1, 4, 5, 6, 13 → la cobertura por nodo pasa al 001e con esos requisitos (§6); 13 también aporta tests al 001c.

**Ronda adversarial 2 (18-10-2026),** con dos modelos distintos en paralelo sobre el plan ajustado: Codex, 8 hallazgos (R2-C1 a C8), y Fable, 11 (R2-F1 a F11).
- Verificados con datos: R4 trae `fhir-version-list` y no `fhirVersions`; la caché de terminología está en `/var/folders/…/T/default-tx-cache`; `make check` se salta los generados sin `SEARCHINDEX_PACKAGES`; el package R4 declara `Resource.id` como `string`, y R4B y R5 como `id`.
- **Todos aceptados**, consolidados en §3:
  - C1/F3 → §3.2.
  - C5, C6, F4 y F5 → §3.3.
  - C2/F8 → §3.4.
  - C3, C4, F6 y F7 → §3.6, con la ADR-004.
  - F2/F9 → §3.7.
  - F10 → §3.8.
  - C7/F1 → §3.9.
  - C8 → §3.1 y §3.10.
  - F11 → §3.4.
- **Conflicto entre revisores:** C7 pide que `make check` no se salte nada, y F1 pide que no dependa de servicios externos. Se resuelve con `check-hl7` en `ci`, que falla si falta un prerrequisito, y con `make check` libre de dependencias.

**Implementación (pasos 5 y 6, 18-10-2026).** Desvíos del plan, cada uno con su test:
- **Jar:** se fija validator_cli **7.0.2**, la última versión, y no la 6.10.2 de la sonda. Reproduce los mismos defectos (anexo A).
- **`parseLog`** (copiado de mutator) solo reconocía el aborto `Exception in thread "main"`. La 7.0.2 también aborta con «Encountered an exception during validation»: se agregó ese marcador (`TestParseLogInfrastructureAbort`). **Pasa a mutator** en la migración.
- **`Probe`** devuelve el Package Summary sin corchetes: `CheckSummary` acepta las dos formas.
- **Las divergencias llevan `fhirVersions`:** con 7.0.2, el NPE de `rng-2` ocurre en R4 y R4B, no en R5 (en la caché: 18/18/0). En 7.0.2, el message-id del `{0}` es el texto de la plantilla. Las dos cosas las detectó la revalidación de los repro (ADR-004 §4).
- **Un error que explica una divergencia** se versiona como `divergence:<identidad>`, para no confundirlo con el mismo message-id sin la divergencia (R2-C2).
- **`Stale` y `Lines`** salieron del test a `internal/hl7`. Así la cabecera, la poda y las instancias sin salida tienen tests con discrepancias escritas a mano; dentro del test, con datos coherentes, una mutación ahí nunca fallaba.
- **El tamaño versionado** es 0,7/0,7/1,0 MB, no decenas de KB, porque cada línea trae sus identidades. Bajará con el 001d.
- **Límite conocido:** la revalidación de los repro necesita Java y corre en `make hl7`, no en `make mutations`.
- **Comentarios del código copiado:** se conservan en inglés para compararlo con el origen (§3.1).

**Code review, ronda 1 (18-10-2026),** con Codex y Fable en paralelo:
- **Codex:** 4 hallazgos medios. Su sandbox no le permitió copiar el repo y los entregó sin verificar; **los verifiqué yo** y los 4 eran reales:
  1. `Read` aceptaba un OperationOutcome sin issues o un issue sin `code`. `issue` es 1..* y `code` 1..1 en R4, R4B y R5; las tres salidas reales no tienen ninguno de los dos casos. → rechazo, y el fake CLI de los tests copiados ahora da un issue informativo.
  2. Las divergencias no estaban atadas a los veredictos: borrar una dejaba `check-hl7` en verde (confirmado en una copia). → `Header.Policy` = `PolicyHash` de las divergencias de la versión, comparado en `Stale`. Verificado en una copia: ahora falla.
  3. El ambiente de cada lote no se comparaba con el de la sonda. → `Lines` exige el mismo Package Summary por archivo.
  4. El home reusado podía conservar archivos ajenos. → `BuildHome` arma `.fhir/packages` desde cero.
- **Fable:** H1 es el Codex 2. Además:
  - **H2 (media, confirmado):** la clase no se contrastaba con las identidades; una línea `valid` con errores reales se aceptaba. → `consistent` en `ReadVerdicts`. Así `TestHL7Verdicts` también vigila los datos versionados.
  - **H3 (media, confirmado con un test):** `parseLog` perdía la excepción de infraestructura si la corrida terminaba. → sin `continue`.
  - **H4 (baja):** cada repro tiene que reproducir exactamente en sus `fhirVersions`. → `checkRepros` lo exige en las tres versiones; verificado: el NPE de `rng-2` no aparece en R5.
  - **H5 (baja):** la ADR-004 ahora nombra `fhirVersions` y `Policy`.
  - **H8 (baja):** el `ctx` va primero; «sistémico» se mide contra las instancias con veredicto.
  - **H6 (baja), parcial:** el Package Summary por versión no se puede derivar de la especificación, porque lo decide el validador. Queda cubierto por la comparación de cada lote con la sonda (Codex 3) y por la cabecera.
  - **H7 (baja), anotado:** en 7.0.2, el mensaje ordinario de `rng-2` e `inv-2` termina en `null`, otro defecto de formato que no cambia el veredicto, y R5 trae 12 `SM_NAME_INVALID` «The name null». Va al anexo A cuando se reduzca.
- Mutaciones nuevas H14-H20, todas detectadas.

**Code review, ronda 2 (18-10-2026):** no converge; quedan dos hallazgos medios confirmados, ya corregidos.
- **Codex (medio, confirmado):** la mutación H6 buscaba la condición vieja, sin `Policy`, y ya no se aplicaba. `make mutations` la habría marcado «NOT APPLIED». → patrón corregido; H6 se detecta.
  - Su sandbox no le permitió copiar el repo en ninguna de las dos rondas: sus revisiones fueron estáticas, y cada hallazgo lo reproduje yo.
- **Fable:**
  - **R2-1 (medio, confirmado):** una cabecera sin `policy` no la rechazaba ningún oráculo; la mutación R2H sobrevivía. → `ReadVerdicts` exige `fhirVersion` y `policy`, y `TestStale` tiene el caso «empty policy».
    - Al agregar ese caso, el `replace` falló en silencio por la alineación de `gofmt`. Lo destapó la mutación H24. Después verifiqué que todas las ediciones de las rondas 1 y 2 estuvieran en los archivos.
  - **R2-2 (bajo):** `TestPolicyHash` distingue también el message-id y las versiones.
  - **R2-3 (bajo):** una entrada de caché sin Package Summary se revalida en vez de romper la corrida. En la caché real no hay ninguna (0 de 5.270).
- Mutaciones nuevas H21-H24, todas detectadas. `ORACLES` ahora incluye `TestCache*`.

**Code review, ronda 3 (18-10-2026): converge.** Ni Codex ni Fable dejan hallazgos confirmados de severidad media o mayor.
- **Fable:** 3 mutaciones nuevas sobre R2-1 a R2-3, todas detectadas. Confirmó que las 89 mutaciones se aplican al código actual.
- **Codex:** revisión estática; su sandbox no le permitió compilar. Hizo la misma comprobación de aplicabilidad.
- **Bajo, al backlog:** `mutations.py` debería fallar si el texto a mutar aparece más de una vez (G2 y N10 del 001b), para que una mutación no cambie de blanco cuando el código se reordena.

**Cierre, primera corrida completa de `make mutations` (`docs/evidence/2026-10-18-1650-mutations.md`): 7 sin detectar.**
- **2 reales, H2 y H11:** las correcciones de la ronda 1 las enmascararon. Los casos negativos rompían dos reglas a la vez: «otro tipo» traía `issue: []` y «sin salida» no traía Package Summary, así que los rechazaba una regla nueva y no la que la mutación anulaba. → cada caso rompe una sola regla. Las dos se detectan.
- **5 transitorias, H10 y H15-H18:** «DOES NOT COMPILE» en esa corrida; solas compilan y se detectan. Como `mutations.py` no guardaba el error de `go vet`, ahora el reporte lo trae.
- **Lección de proceso:** entre rondas del review hay que correr `make mutations` completo, no solo las mutaciones nuevas.

**Cierre (18-10-2026).** Evidencia:
- `docs/evidence/2026-10-18-1729.md` (`make evidence`): check, ejemplos oficiales, generados, generador, veredictos de HL7 y diferencial con server, los 6 comandos con exit 0.
- `docs/evidence/2026-10-18-1729-mutations.md`: las 89 mutaciones, todas detectadas por un oráculo sin dorado.
- **Criterio de salida §4:**
  1. `make check` sin packages ni Java, `make check-hl7` y `make hl7` en verde.
  2. El reporte por versión está en `make evidence`.
  3. Las mutaciones de §3.10 y las de las rondas (H1-H24) se detectan.
  4. ADR-004 escrita; las pérdidas conocidas tienen test (las instancias sin veredicto son exactamente Practitioner R4 y las variantes de ValueSet), y los defectos están en el anexo A.
- **Pendiente para el 001d:** con 0 instancias válidas, la cobertura «validada sin terminología» es 0 en las tres versiones. Es la cifra con que se va a medir la corrección de `gen`.

## Anexo A — Borrador del issue para `hapifhir/org.hl7.fhir.core` (no publicado)

Está en inglés, como en el repo destino. El texto queda tal como se redactó.

> Title: validator_cli aborts the whole run on two inputs (Error in fetchResourceVersions; NPE "errList is null" on unresolvable compose valueSet)
>
> **Version:** validator_cli 7.0.2 (Git# de3463393298); also 6.10.2 (Git# d06577dbc5c6). Java 24, macOS.
> **Command:** `java -jar validator_cli.jar -version 4.0.1 -tx n/a -output out.json <files>`
>
> When validating a batch, either input below aborts the entire run, so no outcome is written for any file. I'd expect an error issue on the offending resource, with the other files still validated.
>
> ### 1. `java.lang.Error` when a `Coding.system` contains `|version` and the Coding has `version`
>
> ```json
> {"resourceType":"Practitioner","qualification":[{"code":{"coding":[{"system":"http://terminology.hl7.org/CodeSystem/v2-0360|2.7","version":"1"}]}}]}
> ```
>
> ```
> Exception in thread "main" java.lang.Error: at fetchResourceVersions, but a version is found in the uri - should not happen ('http://terminology.hl7.org/CodeSystem/v2-0360|2.7')
> ```
>
> The URL comes from the R4 core package itself (4.0.1): `CodeSystem-v2-2.7-0360.json` has `url` = `http://terminology.hl7.org/CodeSystem/v2-0360|2.7`, and `ValueSet-v2-2.7-0360.json` (the binding of `Practitioner.qualification.code`) includes that system. Five other R4 CodeSystems are affected the same way: `v2-0360|2.3.1`, `v2-0006|2.4`, `v2-0006|2.1`, `v2-0391|2.6` and `v2-0391|2.4`. An instance that copies the system from the package therefore crashes the validator. It should get an issue instead. R5 `cnl-1` treats `|` in a canonical URL as a warning.
>
> ### 2. `NullPointerException` ("errList" is null) when a ValueSet compose references a ValueSet that cannot be resolved
>
> ```json
> {"resourceType":"ValueSet","status":"draft","compose":{"include":[{"valueSet":["http://localhost/fhir/ValueSet/x"]}]}}
> ```
>
> (The same happens with `compose.exclude`, and with an `example.org` URL.)
>
> ```
> Validation Infrastructure fail validating org.hl7.fhir.validation.ValidatorUtils$SourceFile@…: Cannot invoke "java.util.List.add(Object)" because "errList" is null
> org.hl7.fhir.exceptions.FHIRException: java.lang.NullPointerException: Cannot invoke "java.util.List.add(Object)" because "errList" is null
> ```
>
> It reproduces with `-version 4.0.1`, `4.3.0` and `5.0.0`. Expected: an error or warning saying the ValueSet could not be resolved.
>
> Found while validating generated test instances for gofhir/searchindex.
>
> ### 3. Repeating a mimetypes code poisons the validation session
>
> Within one run, the first time a code is checked again against `http://hl7.org/fhir/ValueSet/mimetypes`, it fails, and from then on every `urn:ietf:bcp:13` and `urn:ietf:bcp:47` code in the run fails too. It happens inside a single resource. A Measure with `group[0].population[0].criteria.language = text/cql` passes, but with that group duplicated, `group[1]` gets `UNABLE_TO_INFER_CODESYSTEM` and `Terminology_TX_NoValid_16`, `-version 5.0.0 -tx n/a -no-http-access`. It also happens across files of the same run. Repeating `image/png` or `en` does not trigger it, and it does not appear with `-version 4.0.1`. Expected: the same code gets the same verdict every time.

