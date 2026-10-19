# Incremento 001d — `gen` sin causas sistémicas de invalidez contra HL7

**Estado:** paso 3. La ronda adversarial obliga a rehacer el plan, y hay una decisión del usuario pendiente (§6) · **Fecha:** 18-10-2026 · **Proceso:** `NUCLEO.md` §10
**Origen:**
- El 001c dejó el veredicto de HL7 de cada recurso generado: 0 válidas en R4, R4B y R5 (`docs/evidence/2026-10-18-1824.md`).
- Este incremento corrige las causas que afectan a casi todas las instancias.
- La cifra que mide el avance es la cobertura «validada sin terminología» del reporte de `make check-hl7`.

## 1. Revisión previa (paso 1)

### 1.1 Sondas

Están en `scratchpad/d001/`: se aplican las correcciones al JSON de la población real, sin tocar `gen`, y se valida en el ambiente fijado del 001c.

| Sonda | R4 | R4B | R5 |
| --- | --- | --- | --- |
| Hoy | 0/1.544 | 0/1.563 | 0/2.114 |
| 1: `id` R4, canonical a `localhost`, sin versiones inventadas, `language` R5 = «ar» | 66 (4,3 %) | 67 (4,3 %) | 0 |
| 2: además, el display del CodeSystem del package **core** y R5 sin `Resource.language` | 448 (29,0 %) | 97 (6,2 %) | 55 (2,6 %) |

Después de la sonda 2 quedan:
- **El display de los CodeSystems que no están en el core:** R4B 1.130 instancias, R5 1.800.
  - Desde R4B, la mayoría de los CodeSystems v2/v3 viven en `hl7.terminology`: el core tiene 1.062 CodeSystems en R4, 540 en R4B y 448 en R5.
  - El validador carga `hl7.terminology`, que es uno de los 8 packages fijados; `gen` solo lee el core.
  - Ejemplo: `v2-0203` concentra 6.584 errores en R4B.
- **R5, elementos con binding `required` a una gramática:** `Terminology_TX_NoValid_16` y `UNABLE_TO_INFER_CODESYSTEM`, 927 instancias. Ejemplos: `mimetypes` en `Attachment.contentType` y `Expression.language`, y `all-languages`. Con `-tx n/a` ningún código de esos ValueSet se puede comprobar.
- **Fuera de este incremento:**
  - `Attachment.size` y `hash` incoherentes con `data` (≈20 %);
  - `SimpleQuantity` con `comparator` (≈20 %);
  - invariantes FHIRPath (`drt-1`, `rng-2`, `tim-10`, `drq-*`, …).

### 1.2 Hechos verificados

1. **El canonical.** El validador rechaza `example.org` en *todo* canonical (`TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE`): `meta.profile`, `instantiatesCanonical`, `relatedArtifact.resource`, `dataRequirement.*`, `type.profile` y otros. Con `-no-http-access`, un canonical en `http://localhost/fhir/gen/…` deja solo una advertencia («has not been checked because it could not be found»); se probó en 5 contextos.
2. **`Resource.id` en R4:** ADR-005, decisión del usuario del 18-10-2026. R4 `resource.html` §2.26.3 lo declara `id`. El package R4 declara `fhir-type string` en todos los snapshots; R4B y R5 declaran `id`. El regex del tipo `id` del package es `[A-Za-z0-9\-\.]{1,64}`, y 5.308 de los 5.309 ejemplos R4 lo cumplen.
3. **`Coding.version`.** `gen` escribe una versión inventada en todo coding, también en los de CodeSystems reales; eso dispara la divergencia `{0}` de la ADR-004. Se escribe a propósito (mutación E9 del 001b: la versión no se indexa).
4. **El display.** El display real del CodeSystem pasa, incluso con `language` = «ar»; omitirlo también pasa.
5. **`language`:**
   - En R4 y R4B, `Resource.language` tiene binding `preferred` a `languages`, que enumera códigos BCP-47.
   - En R5 es `required` a `all-languages`, que solo nombra `urn:ietf:bcp:47`. Ningún código se comprueba sin servidor de terminología.
   - Los packages enumeran códigos BCP-47 en `languages` y `written-language(s)`.

### 1.3 `go-fhir-mutator` (f39eafa): tomar, mejorar, descartar

| Pieza | Decisión | Por qué |
| --- | --- | --- |
| `placeholderURL = http://localhost/fhir/example` para las `url` | **Tomar** (ya en el 001b) | — |
| `canonicalBase` en `example.org` | **Descartar** | El motivo de mutator (HL7 reintenta descargar un canonical en `localhost`) no aplica con `-no-http-access`, que el 001c fija (hecho 1) |
| `grammars` (`bcp:47 → "en"`, `bcp:13 → application/fhir+json`) | **Descartar** | Es una tabla fija. Con `-tx n/a` un código de gramática igual no se comprueba (hecho 5) |
| `skippedOnResource` (`language`, `text`, `meta`, `id`, `contained`) | **Mejorar** | No se omite por nombre: se omite lo que no se puede validar sin terminología (§3, C6), con una regla que sale del package |
| `unvalidatable` (`urn:ietf:bcp:13`) | **Mejorar** | La misma regla dinámica de C6 en lugar de la lista |

`gofhir/server` no genera recursos: no aplica.

## 2. Alcance

**Dentro:**

| # | Corrección | De dónde sale | Excepción a la regla 5 |
| --- | --- | --- | --- |
| C1 | `Resource.id` con el regex del tipo `id` del package, en las tres versiones | R4 `resource.html` §2.26.3; packages R4B y R5 | **ADR-005**. Un test muestra que en R4B y R5 no cambia nada |
| C2 | Los canonical con base `placeholderURL` (`localhost`) | Hecho 1. Depende de `-no-http-access`, fijado por el 001c | Actualizar la ADR-003 |
| C3 | `Coding.version` solo en los codings con el system de relleno de `gen`; ninguno en los de un CodeSystem real | Hecho 3. E9 sigue cubierta por los codings de relleno | Actualizar la ADR-003 |
| C4 | `gen.Load(core, terminology…)`: los CodeSystem y ValueSet del package de terminología de la versión se cargan, para expandir y para el display | Hecho 4; plan 001b §2 (`gen.Load(packages...)`) | — |
| C5 | El display de un código de CodeSystem real sale de su `concept.display`. Si el concepto no tiene display, no se escribe | Hecho 4 | — |
| C6 | Un elemento **opcional** con binding `required` a un ValueSet que incluye un system sin conceptos enumerados en ningún package cargado (una gramática) se omite en las variantes base y va en una variante propia, `_unverifiable`. Así se conserva la cobertura de alcance | Hechos 5 y §1.1 | — (regla dinámica) |

Qué package de terminología usa cada versión es una pregunta abierta para la ronda adversarial. El summary del validador para R4 carga `hl7.terminology.r4#6.2.0`, `hl7.terminology#7.4.0` y `hl7.terminology.r5#7.1.0`. Se propone tomar el de la versión: `.r4` en R4 y R4B, `.r5#6.2.0` en R5. Una sonda medirá cuál da los displays que acepta el validador.

**Fuera** (al 001d-2): Attachment, SimpleQuantity, invariantes. También la cobertura por nodo (001e) y la diferencial sobre los generados (001f).

## 3. Criterio de salida

1. `make check`, `make check-packages`, `make check-hl7` y `make hl7` en verde. `TestGeneratedResources` sigue en igualdad exacta en R4, R4B y R5.
2. En el reporte de `make check-hl7`, **ninguna** instancia tiene errores de estas clases:
   - `TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE`;
   - `Resource_RES_ID_Malformed_Chars`;
   - la divergencia `{0}`;
   - `Display_Name_for__should_be_one_of__instead_of` y `NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR` sobre un código de un CodeSystem cargado;
   - `UNABLE_TO_INFER_CODESYSTEM` en las variantes base.

   Lo verifica un test sobre `testdata/hl7/*.jsonl`, no una cifra copiada.
3. La cobertura «validada sin terminología» queda registrada en `make evidence`. No hay umbral: la línea de la sonda 2 es una referencia, no un objetivo.
4. ADR-005 escrita y ADR-003 actualizada, cada una con su test.

## 4. Tests

- **C1:** en las tres versiones, todo `Resource.id` generado cumple el regex del tipo `id` de su package. En R4B y R5, la ADR-005 no cambia ningún valor.
- **C2:** ningún nodo de tipo `canonical` tiene host `example.org`.
- **C3:** ningún coding de un CodeSystem cargado tiene `version`. La mutación E9 sigue detectada.
- **C4 y C5:** el display de un código de CodeSystem cargado es su `concept.display`. Casos escritos a mano desde los packages, por ejemplo `v2-0203#DL` = «Driver's license number» en R4B.
- **C6:** la regla de gramática marca `all-languages` y `mimetypes` en R5 a partir del package, sin nombres. La variante `_unverifiable` los contiene.
- **Oráculo:**
  - `TestGeneratedResources`, `TestNodesResolve`, `TestTextValuesUniquePerPath`, `TestBindingNodesComeFromTheirValueSet`, `TestEdgesHaveEveryForm` y los dorados regenerados, con el diff revisado.
  - **Riesgo:** con C5 el display deja de ser único por ruta. Hay que revisar `TestTextValuesUniquePerPath` y el rastreo por valor del oráculo: un display ambiguo cuenta en `ambiguous`, no se oculta.
- **Mutaciones nuevas** en `make mutations`, una por corrección revertida: id de texto, canonical en `example.org`, version en códigos reales, display de relleno, regla de gramática desactivada.

## 5. Riesgos

- **El 001d cambia todas las instancias:** la caché de `make hl7` se invalida, y la primera corrida tarda cerca de 1 hora (la sonda 2 tardó 3 h 48 con la máquina cargada).
- **C2 ata la validez a `-no-http-access`.** Si alguien valida en línea, el validador reintentará `localhost`. El ambiente fijado del 001c lo impide.
- **C4 agrega packages a `gen`.** Los de terminología ya están fijados en `scripts/hl7-packages.sha256`, así que no hay dependencias nuevas.

## 6. Registro

**Ronda adversarial (18-10-2026)** con Codex (9 hallazgos, en modo escritura sobre una copia: la corrección de su sandbox funciona) y Fable (8). Verifiqué yo, en `scratchpad/verify-001d/`, los hallazgos que cambian el plan:

- **El hecho 5 era falso, y C6 era un workaround encubierto** (Fable 1, Codex 4). Con `-tx n/a` el validador *sí* comprueba las gramáticas: `language = ar` pasa si el archivo va solo. **C6 se retira.**
  - Reemplazo (regla 5): para un system sin CodeSystem en los packages, los códigos salen de los ValueSet del package que lo enumeran. Por ejemplo, `languages` enumera `bcp:47`, y `expression-language` en R5 enumera `bcp:13`.
  - Un system sin enumeración (ISO 4217) conserva el relleno, que ya pasa.
- **Defecto del validador que depende del orden del lote** (Fable 2, confirmado): el mismo `Measure` pasa solo, pero repetido en un lote, el segundo falla con `UNABLE_TO_INFER_CODESYSTEM` y `Terminology_TX_NoValid_16`. Es la causa real de los errores de gramática de la sonda.
  - **Afecta al 001c:** los veredictos dependen de la composición del lote, que cambia con la caché. → **Decisión del usuario.** Va un issue redactado al anexo, sin publicar.
- **El package de terminología** (Codex 1 y Fable 3, confirmado): el validador acepta el display de `hl7.terminology#7.4.0` y rechaza el de `.r4#6.2.0` y el del core R4, por ejemplo `v2-0203#JHN` y `state-change-reason#death`. → En las tres versiones, la precedencia es 7.4.0 > core.
  - `gen.Load` necesita una regla de precedencia explícita y conservar versión y procedencia: hay 709 CodeSystems y 821 ValueSets con la misma URL en los dos, y hoy se pisan en silencio (Codex 2).
  - Los 9 StructureDefinition `ext-mif-*` de terminología no se cargan como tipos.
- **El oráculo y los displays ambiguos** (Codex 6, Fable 5): el display va con `FromBinding`, con binding = la URL del CodeSystem, y se verifica igual a `concept.display`. En un valor ambiguo, el oráculo exige que *todas* las candidatas sean aceptables, no la primera.
- **Causas sistémicas que faltaban** (Codex 9, Fable 4), por medir y decidir en el plan:
  - `Unknown_Code_in_Version`;
  - `SM_NAME_INVALID`;
  - `ContactPoint.use` inventado en `_edges`;
  - displays con espacio final en el core R4 (`Display_Name_WS_…`, 362);
  - `INVALID_DISPLAY_NAME`;
  - `Terminology_TX_NoValid_1_CC` sobre bindings que se expanden desde los packages cargados.
- **El criterio de salida** (Codex 5, Fable 4): hoy no se puede verificar con lo versionado (identidades sin ruta ni system). → Contexto por issue en `testdata/hl7`, ningún `no-verdict` nuevo, y la cobertura sobre una población fija.
- **Bajos y medios aceptados:**
  - E9 con un caso explícito de un system real (Codex 7, Fable 6);
  - el test de C2 verifica la base configurada, y su alcance offline va a la ADR-003 (Codex 8);
  - ValueSet sigue sin veredicto por el crash 2 del 001c, sin relación con `localhost` (Fable 7);
  - un test por versión lista los bindings que siguen sin expandirse después de C4 (Fable 8).

