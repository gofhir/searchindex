# Incremento 001d-2 — `gen` cumple los perfiles de tipo y Attachment

**Estado:** cerrado el 21-10-2026, sin commit. Evidencia: `docs/evidence/2026-10-21-0049.md`.

**Origen:** el 001d corrigió las causas sistémicas. Lo que dejó fuera (su §1.2, «Al 001d-2») son reglas propias de cada tipo o recurso. Este plan toma las que salen de la especificación de forma genérica y deja el resto fuera, con su motivo.

**Dueño:** `gen` vive en este repo hasta cerrar la tajada 0 (plan 001b §6), así que el incremento va aquí. Lo que se aprenda queda anotado para la migración a `go-fhir-mutator`.

## 1. Revisión previa (paso 1)

### 1.1 Lo que queda, medido

Veredictos de `testdata/hl7/*.jsonl` (commit `8de13c3`). Se miden los recursos de las variantes sanas: no se cuentan `_edges`, `_unsourced*` ni `_forms`, que rompen a propósito. La sonda es `scratchpad/001d2/families.txt`, y el comando que la reproduce entra al repo como C6 (§4).

| Familia | R4: recursos con ella / válidos si solo faltaba esa | R4B | R5 |
| --- | --- | --- | --- |
| Invariantes de recurso (`inv-1`, `qrs-1`, `lst-1`, `tsk-1`…) | 325 / +198 | 342 / +201 | 604 / +281 |
| Attachment: `size` y `hash` contra `data` | 234 / +113 | 220 / +93 | 525 / +126 |
| Perfil de tipo SimpleQuantity (`sqty-1`, `Validation_VAL_Profile_Maximum`) | 246 / +49 | 278 / +58 | 435 / +134 |
| Invariantes de tipos de dato (`drt-1`, `tim-10`…) | 194 / +39 | 198 / +49 | 347 / +72 |
| StructureDefinition y StructureMap (`sdf-*`, `eld-*`, `SD_*`, `SM_*`) | 109 / +79 | 108 / +80 | 69 / +46 |
| Semántica en prosa por recurso (IG, Questionnaire, CodeSystem, Measure…) | ≤ 24 cada una | ídem | ídem |
| Divergencias del validador (rng-2, ADR-004) | 109 | 129 | 158 |

- **Hoy hay válidos:** 443 de 1.262 en R4, 449 de 1.291 en R4B y 498 de 1.827 en R5.
- **Con las cuatro primeras familias resueltas:** la simulación da cerca de 977, 981 y 1.482.

### 1.2 Las invariantes, evaluadas con `gofhir/fhirpath` contra HL7

Sonda `scratchpad/001d2/zz_invariants_probe_test.go`, que en el paso 7 entra al repo como C5. Toma cada `constraint` de severidad `error` propia de un StructureDefinition base, la evalúa con `fhirpath.WithModel` sobre los recursos generados y la compara con los errores de HL7 de ese recurso y esa clave:

| | R4 | R4B | R5 |
| --- | --- | --- | --- |
| Invariantes evaluadas | 204 | 213 | 286 |
| No compilan | `txt-1`, `txt-2` | `txt-1`, `txt-2` | `txt-1`, `txt-2`, `eld-11` |
| Fallas (recurso, clave) en que coinciden | 2.051 | 2.162 | 3.248 |
| Solo fhirpath | 108 (`ref-1` 100) | 105 (`ref-1` 103) | 31 (`tst-6` 25) |
| Solo HL7 | 431 (`sqty-1` 304, perfil) | 399 (`sqty-1` 338) | 586 (`sqty-1` 514) |

Sin `sqty-1`, que es de un perfil y la sonda no lo evalúa, fhirpath reproduce cerca del 94 % de lo que reporta HL7, así que la reparación se puede hacer en el proceso, sin Java. Cada diferencia se clasifica en el paso 7: defecto de `fhirpath`, que se reporta; del validador, que pasa a ADR-004; o de la sonda.

### 1.3 Qué existe y qué se decide

- **`gofhir/server`:** no tiene generador. No hay nada que tomar.
- **`go-fhir-mutator`, `internal/seed/repair.go` → se mejora.**
  - `Seed.Repair` repara con el oráculo de por medio. Lee el texto del error de validator_cli, extrae la clave de la invariante y poda los elementos que nombra su expresión, leída como texto (`topLevelNames`).
  - Se toma la idea de podar el opcional más barato y volver a juzgar.
  - Se mejora en dos puntos:
    - el juez es la propia invariante, evaluada con `gofhir/fhirpath` en el proceso, sin Java ni texto de errores;
    - el orden de los candidatos sale de la expresión, pero la corrección la decide solo la reevaluación.
- **`gen` hoy:** no lee `ElementDefinition.type.profile`, solo `targetProfile` (`build.go:325`). Por eso un `Quantity` perfilado como SimpleQuantity sale con `comparator`, que el perfil deja en max 0.

### 1.4 Especificación

- **Invariantes:** R4 `conformance-rules.html` §2.1.0.3 y `ElementDefinition.constraint`. Una invariante de severidad `error` SHALL cumplirse, y su expresión es FHIRPath; `constraint.source` dice dónde se definió.
- **Perfiles de tipo:** `ElementDefinition.type.profile`. El valor SHALL conformar al menos a uno de los perfiles listados (R4 `elementdefinition-definitions.html#ElementDefinition.type.profile`). SimpleQuantity: R4 `datatypes.html#SimpleQuantity`.
- **Attachment:** R4 `datatypes.html#Attachment`. `size` es «the number of bytes of data that make up this attachment (before base64 encoding, if that is done)», y `hash` es «the calculated hash of the data using SHA-1. Represented using base64». Es prosa: no hay una invariante FHIRPath que lo diga.

## 2. Alcance (aprobado el 20-10-2026)

1. **R1, perfiles de tipo.** Cuando un elemento declara `ElementDefinition.type.profile`, `gen` construye el valor desde el snapshot de ese perfil, cargado de los packages por su URL, en lugar del snapshot del tipo base. Los hijos con `max = 0` no se escriben; las cardinalidades y los bindings son los del perfil. R5 `Bundle.issues` (un recurso embebido, con perfil OperationOutcome) queda fuera: `gen` no genera recursos embebidos (ADR-003). Era parte del alcance aprobado y se quitó en la ronda 1 del code review, al ver que no hay valor que construir. Si hay varios perfiles, se usa el primero que se pueda cargar; en los cores no hay elementos con más de uno (medido). Sin nombres en el código.
2. **R3, Attachment (ADR-007, D2).** Cuando `gen` escribe `data`, deriva `size` (bytes de `data` decodificado) y `hash` (SHA-1 de esos bytes, en base64). Sin `data`, no escribe ni `size` ni `hash`. Es una excepción a la regla 5, porque la regla está en prosa (`datatypes.html#Attachment`): va en `catalog.go`, con la sección citada y un test.

**Fuera, con motivo:**
- **R2, la reparación de invariantes por poda.** La ronda adversarial (§7) mostró que rompe otras invariantes, quita lo que se indexa (`code`, `id`, `name`) y agrega cerca de un 127 % al tiempo de los tests. Pasa al backlog de la migración a `go-fhir-mutator`. Antes hay que resolver tres cosas: la evaluación por nodo con `%context`, la semántica del resultado vacío y la protección de lo indexable.
- **La semántica en prosa de cada recurso**, **rng-2** (ADR-004) y **C6 con CodeSystem `not-present`**: igual que en la versión anterior del plan.

## 3. Criterio de salida

Sobre las variantes sanas (no cuentan `_edges`, `_unsourced*` ni `_forms`), después de `make hl7`:

1. **Ningún error de perfil de tipo ni de Attachment.** No queda `sqty-1`, ni `Validation_VAL_Profile_Maximum` o `_Minimum` en un elemento con `type.profile`, ni `TYPE_SPECIFIC_CHECKS_DT_ATT_*`. Sin excepciones listadas: un caso que quede detiene el cierre.
2. **El valor de cada elemento con `type.profile` cumple el snapshot del perfil**, verificado sin Java. Lo comprueba C1, con el perfil leído aparte del generador.
3. **La cobertura no baja respecto de `ef09a94`.** El diff del dorado (`make golden`) solo puede quitar `comparator` de los elementos perfilados y cambiar `size` y `hash` de Attachment. Cualquier otro cambio se explica en el registro.
4. **El costo se mide:** tiempo y RSS de la generación y de los tests con packages, antes y después.

Las cifras de válidos salen de `make evidence`, no de este plan.

## 4. Tests y datos (pasos 5 y 7)

- **C1, R1:** para cada elemento con `type.profile` de los tres cores, el valor generado cumple el snapshot del perfil: ningún hijo con `max = 0`. Los `min` no se comprueban: SimpleQuantity, el único perfil de tipo de los cores, no cambia ninguno (ronda 2 del code review). Casos a mano, con su sección:
  - `Observation.referenceRange.low` (SimpleQuantity) sin `comparator`, en R4, R4B y R5;
  - R5 `Bundle.issues` queda fuera: es un recurso embebido (`type.code` = `Resource`, con perfil OperationOutcome) y `gen` no genera recursos embebidos (`skippedTypes`, ADR-003). Ver la ronda 1 del code review.
- **C1b:** las invariantes del perfil (`sqty-1`) son verdaderas sobre esos valores, evaluadas con `fhirpath` sobre su nodo.
- **C4, R3:** `size` y `hash` desde `data`, con dos valores de `data` y sus resultados escritos a mano (SHA-1 de bytes conocidos, no ejecutando `gen`). Sin `data`, no hay `size` ni `hash`.
- **C6:** el reporte por familia del §1.1, como test con tag `hl7`, que verifica el criterio 1.
- **Datos:** los recursos generados de las tres versiones (cientos por versión) y `make hl7` con la caché, unas 3 h (hallazgo 10).
- **Mutaciones antes del review:**
  - un perfil ignorado;
  - un perfil que no quita los `max = 0`;
  - un `hash` calculado sobre otro valor;
  - un `size` en base64 en vez de en bytes;
  - un `size` sin `data`.

## 5. Costos y riesgos

- **`make hl7`:** unas 3 h con 2 JVM, una vez después de implementar.
- **El perfil puede tener bindings distintos de los del tipo base.** Se toman los del perfil, y los cubre C1.
- **Dependencias:** ninguna nueva.

## 6. Decisiones (resueltas el 20-10-2026)

- **Alcance:** solo R1 y R3. R2 pasa al backlog.
- **D2, Attachment:** calcular `size` y `hash` desde `data`.

## 7. Registro

### Paso 1 (20-10-2026)

Hecho: §1. Sondas en el scratchpad de la sesión (`001d2/`). La sonda de invariantes se corrigió una vez: al principio evaluaba las invariantes de recurso sobre todos los tipos.

### Paso 3: ronda adversarial (20-10-2026)

Revisores: Codex (`adv001d2-codex/probes/INFORME.md`) y Fable (`adv001d2/fable/probes/`), en paralelo y con sondas propias.

| # | Revisor | Sev. | Hallazgo | Verificación | Resolución |
| --- | --- | --- | --- | --- | --- |
| 1 | Codex | alta | La sonda evalúa con `rest.all(expr)`, y `%context` queda en la raíz; `ig-1` da otro resultado sobre su nodo | Confirmado: en R4, `ig-1` está en `ImplementationGuide.definition` y usa `%context` | **Aceptado:** cada invariante se evalúa sobre su nodo, con `%context` y `%resource` correctos |
| 2 | Fable | alta | `fhirpath` daría `false` en `low <= high` con unidades distintas (la especificación pide vacío) | **No se reproduce.** Con unidades incompatibles da `[]`; con `mg` y `kg` da `true`. El `false` viene de la sonda: `all()` toma un criterio vacío como no cumplido | **Rechazado como defecto de `fhirpath`.** Aceptado en lo que revela: hay que decidir, citando la especificación, cómo se juzga una invariante que da vacío |
| 3 | Codex, Fable | media | La coincidencia mezcla variantes sanas con las que rompen a propósito | Fable: en las sanas, `ref-1` «solo fhirpath» baja de 100 a 6 | **Aceptado:** se mide solo sobre las sanas, por ubicación, y con `contentReference` y recursos anidados |
| 4 | Codex, Fable | alta | La poda empeora: regresiones (`qty-3` al reparar `mqty-1`; `sdf-6` y `ele-1`), invariantes que piden agregar (`org-1`) y pérdida de lo que se indexa (`code`, `id`, `name`, `value`) | Fable lo simuló: 71, 70 y 104 regresiones, y entre 193 y 307 instancias con restos | **Aceptado.** Rehace R2 por completo (D1) |
| 5 | Codex, Fable | alta | El criterio se cumple listando todo en `gen-unrepaired` | Lectura del §3 | **Aceptado** |
| 6 | Fable | alta | El tope del 20 % no es realista: evaluar todas las invariantes agrega 50 s a una suite de 39 s (+127 %) | Codex mide lo mismo: entre 11 y 24 s por versión | **Aceptado** |
| 7 | Fable | media | La base `8de13c3` no existe: el amend la dejó en `ef09a94` | `git log` | **Aceptado:** la base es `ef09a94` |
| 8 | Codex, Fable | media | R1: 55, 61 y 63 elementos con `type.profile`. Todos son SimpleQuantity, salvo R5 `Bundle.issues` → OperationOutcome, que es un recurso y no un perfil. El perfil también trae sus invariantes | Medido por ambos | **Aceptado:** C1 cubre `Bundle.issues`, y se evalúan las invariantes del perfil |
| 9 | Fable | baja | Todo `base64Binary` es `aGVsbG8=`, así que el hash de C4 es una constante | `catalog.go:215` | **Aceptado:** C4 incluye un segundo valor |
| 10 | Fable | baja | R1 y R3 tocan entre el 56 % y el 67 % de las instancias, así que `make hl7` tardará unas 3 h | Medido | Registrado |

**Lo que se mide después de la ronda:** solo con R1 y R3, sin podar, los válidos pasan de 443 a 652 (R4), de 449 a 648 (R4B) y de 498 a 831 (R5) en las variantes sanas. La simulación usa los veredictos actuales.

### Pasos 5 y 6: tests e implementación (20-10-2026)

- **Tests primero.** Los tres fallaron con el código anterior, por la razón esperada:
  - `TestProfiledTypesFollowTheirProfile` (C1 y C1b): 821 valores perfilados con `comparator` en R4;
  - `TestAttachmentDigest` y `TestAttachmentSizeAndHashFromData` (C4): 706 Attachment con `size` o `hash` que no corresponden a `data`, en R4.
  - Los perfiles los lee el test del package, con structs propios.
- **C6, `TestNoProfileOrAttachmentErrors` (tag `hl7`).** Sobre los veredictos anteriores falla con 960, 996 y 1.920 errores.
- **R1.** `gen.typeSD` usa el perfil de `type.profile` si restringe el mismo tipo (derivation `constraint`). Se usa al construir el valor y en `childrenOf`. Sin nombres nuevos.
- **Hallazgo:** R5 `Bundle.issues` es de tipo `Resource`, que `gen` no genera (`skippedTypes`, ADR-003), así que R1 no lo toca. C1 ya no lo pide.
- **R3.** `deriveAttachment` y `attachmentDigest` están en `catalog.go` (ADR-007).
- **Costo**, toda la suite con packages:
  - en la base `ef09a94`, 51,7 s y 931 MB de RSS como máximo;
  - con el cambio, 55,6 s y 902 MB. Los +4 s son los dos tests nuevos, que regeneran las instancias.
- **El dorado no cambia:** `TestGeneratedResources` pasa sin regenerar, así que el índice esperado es el mismo.
- **Mutaciones nuevas, D65 a D69:**
  - D65: el perfil se ignora;
  - D66: el `hash` se calcula sobre el texto base64;
  - D67: el `size` es el del texto base64;
  - D68: `size` y `hash` se quedan sin `data`;
  - D69: el Attachment no se deriva.

  Se juzgan después de `make hl7`, porque la línea base exige que pasen los oráculos de HL7.
- **`make hl7`** corre en segundo plano.

### Paso 8: code review, ronda 1 (20-10-2026)

Codex y Fable en paralelo, en copias separadas. Cada hallazgo se verificó con un test que falla o se descartó con evidencia.

| # | Revisor | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex | alta | Sin `data`, `obj[keyData].(string)` da `""`, que es base64 válido: quedaban `size: 0` y el hash del vacío. D68 sobrevivía porque todo Attachment generado trae `data` | **Aceptado.** `deriveAttachment` exige la presencia de `data`. Test unitario `TestDeriveAttachmentWithoutData` y mutación D72 |
| 2 | Codex | alta | Un `type.profile` con `\|versión` no se encontraba, porque los SD se guardan por URL sin versión | **Aceptado** como caso posible, aunque ningún core lo trae. `typeSD` separa la URL y exige la versión si viene. `TestTypeSDVersionedProfile` (versión correcta, otra versión, sin versión, perfil ausente) y mutaciones D70 y D71 |
| 3 | Codex | alta | `coded`, `reference` y los bordes de `_edges` construyen su tipo sin pasar por `typeSD`; un perfil sobre esos tipos se ignoraría | **Parcial.** En los tres cores ningún perfil de tipo cae en esos constructores (todos son SimpleQuantity sobre Quantity). No se implementa sin caso; `TestNoProfileOnSpecialBuilders` falla si un package perfila Coding, CodeableConcept, Identifier, ContactPoint, Reference o CodeableReference, en vez de ignorarlo en silencio |
| 4 | Codex | media | C1 excluye R5 `Bundle.issues` → OperationOutcome, que el §2 aprobaba | **Rechazado.** Es un recurso embebido, y la ADR-003 excluye los recursos embebidos (`skippedTypes`); ninguna variante de Bundle trae `issues`, antes ni después. El error era del texto del §4, corregido |


**Fable:**

| # | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- |
| 5 | alta | C1b no evaluaba ninguna invariante: `sqty-1` no trae `source` en ningún core, y el filtro pedía `source` = URL del perfil | **Aceptado**, confirmado leyendo el package. Las propias son las sin `source` o con la URL del perfil; el test falla si un perfil no aporta ninguna. Una mutación que anula R1 y la comprobación de max 0 a la vez la detecta solo C1b |
| 6 | media | C1 solo veía los elementos perfilados por su ruta desde el recurso; se le escapaban los de tipos de dato (`Range.low`), los `[x]` y los `contentReference`: 47 a 62 % | **Aceptado.** Se busca también por el tipo del padre (`g.TypeOf`) y por el nombre JSON del `[x]`. Cobertura medida: 1.547, 1.731 y 2.352 valores en R4, R4B y R5, la misma que midió Fable sumando lo visto y lo omitido. **Incompleto:** la ronda 2 encontró que todavía se escapaban los perfilados dentro de BackboneElement y `contentReference` |
| 7 | media | D68 sobrevive, porque ningún Attachment generado viene sin `data` | **Aceptado**, igual que el hallazgo 1 de Codex: `TestDeriveAttachmentWithoutData` la detecta. Que la rama pudiera dejar un `{}` (ele-1) queda anotado: hoy no se alcanza |
| 8 | media | El §2 y el §4 seguían diciendo que `Bundle.issues` se genera | **Aceptado**, igual que el hallazgo 4 de Codex: los dos textos corregidos, y la desviación del alcance anotada en el §2 |
| 9 | baja | `deriveAttachment` recorría todas las hojas por cada Attachment | **Aceptado.** Recorre solo las que escribió el Attachment, desde el índice previo a `object` |
| 10 | baja | `profiledElements` devolvía un mapa sin uso | **Aceptado**, quitado |

- **Mutaciones**, aplicadas a mano en una copia porque la línea base de `mutations.py` exige veredictos de HL7 al día.
  - La primera prueba no valía: la copia no tenía `testdata/` y todo fallaba por eso. Se repitió con `testdata/` y con un control sin mutación, que pasa.
  - Con eso, D65 a D72 se detectan. D71 fallaba por compilación (una variable sin uso) y se reescribió para que la detecte su test.

### Paso 7: veredictos de HL7 (20-10-2026)

- **`make hl7`** juzgó solo lo que cambió: 1 h 43 min con 2 JVM y 1,2 GB de RSS como máximo. Las correcciones de la ronda 1 no cambian los recursos generados (`make check-hl7` pasa con los mismos hashes).
- **Criterio 1:** `TestNoProfileOrAttachmentErrors` (C6) pasa en R4, R4B y R5. No hay `sqty-1`, `Validation_VAL_Profile_*` ni `TYPE_SPECIFIC_CHECKS_DT_ATT_*` en las variantes sanas, y no hay excepciones listadas.
- **Contra el 001d (`HEAD`), por clave:**
  - de «invalid» a «valid»: 294 en R4, 282 en R4B y 417 en R5;
  - ninguna de «valid» a «invalid»;
  - ninguna clave nueva ni perdida.
  - Las 14 claves de R5 que `make hl7-causes` muestra como «invalid → no-verdict» contra `00e798e` ya eran «no-verdict» en el 001d.
- **Las cifras de la corrida** están en el informe de `make hl7-causes`, que entra en `make evidence`.

### Mutaciones completas antes de la ronda 2 (20-10-2026)

- **`make mutations`:** 176 mutaciones juzgadas, en 30 min con 3 workers y 1,8 GB de RSS como máximo. Informe: `docs/evidence/2026-10-20-2315-mutations.md`.
  - Quedaron cuatro como no detectadas (D68, D70, D71 y D72). Sus tests unitarios sí fallaban, pero el informe solo cuenta los tests de la lista `ORACLES`, y `TestDeriveAttachmentWithoutData` y `TestTypeSDVersionedProfile` no estaban en ella.
  - Se agregaron a `ORACLES`, junto con `TestNoProfileOnSpecialBuilders`, y las cuatro quedan detectadas: `docs/evidence/2026-10-20-2346-mutations.md`.
- **El informe completo**, sin pendientes, se regenera al cierre.

### Paso 8: code review, ronda 2 (21-10-2026)

Codex y Fable recibieron los hallazgos de la ronda 1, su resolución y el diff nuevo.

| # | Revisor | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex y Fable | media | La corrección del hallazgo 6 quedó incompleta. C1 todavía omitía 80, 90 y 104 valores perfilados en R4, R4B y R5: dentro de BackboneElement (`Dosage.doseAndRate.dose[x]`), por `contentReference` (`Observation.component.referenceRange.low`) y en `[x]` anidados. Codex quitó el perfil de `Dosage.doseAndRate` y C1 siguió pasando | **Aceptado.** C1 recorre el JSON junto con los snapshot leídos por el test (`defWalker`): sigue `[x]`, `contentReference`, los hijos en línea y los recursos embebidos, sin `g.TypeOf`. Falla si una clave queda sin definición o si un elemento perfilado del core no tiene ningún valor generado. Se excluyen los modelos lógicos (R5 `Product`), que `gen` no genera. Cobertura: 1.627, 1.821 y 2.456 valores; 55, 61 y 62 definiciones, que son todas. Mutación D73 (el perfil se ignora por debajo de la profundidad 1), detectada |
| 2 | Codex | media | El lector del test buscaba el canonical sin separar `\|versión`: `TestNoProfileOnSpecialBuilders` quedaba ciego ante un perfil versionado | **Aceptado.** `testSDs.profileFor` resuelve URL y versión como `typeSD`. `TestProfileForVersioned`, y una mutación del lector que ignora la versión, detectada |
| 3 | Fable | baja | El umbral `seen < 1000` era arbitrario | **Aceptado.** Lo reemplaza la cobertura por definición |
| 4 | Fable | baja | El §4 prometía «los `min` cumplidos» | **Aceptado.** Texto alineado |
| 5 | Fable | baja | `path` tapaba el package importado; `deriveAttachment` calculaba el digest de `""` antes de saber si había `data` | **Aceptado.** Nombres cambiados y `deriveAttachment` reordenado. D72 se reescribió sobre el código nuevo |

- **Sin hallazgos:** las demás resoluciones de la ronda 1 se sostienen. Los revisores revirtieron cada corrección y falló el test previsto. Los rechazos se sostienen con evidencia.
- **Sobre C6 (Fable):**
  - los ID coinciden con los que HL7 emite en `HEAD`;
  - `breaksOnPurpose` deja como sanas las variantes `_lists`, `_tN` y `_xN`;
  - `Validation_VAL_Profile_MatchMultiple` (8, ResearchElementDefinition, slicing) queda fuera del alcance; está en hapifhir #2771.
- **Mutaciones**, a mano en una copia, con un control sin mutación que pasa: D65 a D73 detectadas.
- **Mutaciones completas antes de la ronda 3:** se detectan las 177, en 30 min con 3 workers y 1,9 GB de RSS como máximo. Informe: `docs/evidence/2026-10-21-0004-mutations.md`.

### Paso 8: code review, ronda 3 (21-10-2026) — converge

| # | Revisor | Severidad | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex y Fable | baja | `defWalker` saltaba en silencio las claves `_` (extensiones de primitivos); un SimpleQuantity bajo `_status.extension` no se revisaba | **Aceptado.** Medido: `gen` no emite claves `_` (0 de 391.423, 450.348 y 646.334 en R4, R4B y R5). No se recorren, pero ahora quedan como sin resolver, así que el test falla si aparecen |
| 2 | Fable | baja, informativa | Volver en `childrenOf` a la definición sin perfil no cambia nada en los tres cores: es una mutación equivalente | **Anotado.** SimpleQuantity no cambia los hijos de Quantity, salvo `comparator` en max 0, que `children()` ya salta en el perfil; el valor lo construye `value()`, cubierto por D65 y D73. Sin mutación propia, porque ninguna sería observable |

- **Converge:** ningún revisor deja hallazgos de severidad media o mayor.
- **Verificado por los revisores:**
  - el experimento de la ronda 2: sin el perfil de `Dosage.doseAndRate` en `gen`, C1 falla en las tres versiones;
  - el tipo que resuelve `defWalker` coincide con `g.TypeOf` en los 110.986, 130.074 y 186.625 objetos generados;
  - la cobertura por definición: solo quedan fuera R5 `Product` (modelo lógico) y `Bundle.issues` (recurso embebido).

## 8. Cierre (21-10-2026)

- **Criterio 1:** `TestNoProfileOrAttachmentErrors` (C6) pasa en R4, R4B y R5, sin excepciones.
- **Criterio 2:** C1, C1b y C4 pasan. Cubren todas las definiciones perfiladas que `gen` genera.
- **Criterio 3:** `make golden` no cambia `testdata/golden/`.
- **Criterio 4:** la suite con packages tarda 48,9 s y usa 924 MB de RSS como máximo; en la base `ef09a94`, 51,7 s y 931 MB.
- **Mutaciones:** se detectan las 177 (`docs/evidence/2026-10-21-0004-mutations.md`). Los dos informes del 20-10 quedan como registro de la corrida anterior.
- **Evidencia:** el reporte de `make evidence` del cierre, enlazado abajo. C6 entra ahora en `make check-hl7` (CI) y en `make evidence`; antes no lo corría ningún target.
- **ADR-007:** queda en «Propuesto» hasta que CI corra su verificación, como las ADR-005 y 006.
- **`DESIGN.md`** no cambia: trata del extractor, y este incremento solo toca `gen`, que es de tests.
- **Fuera del alcance, al backlog:**
  - R2 (poda de invariantes, para la migración a `go-fhir-mutator`);
  - C6 con CodeSystem `not-present`;
  - la semántica de prosa por recurso;
  - `Validation_VAL_Profile_MatchMultiple` (hapifhir #2771);
  - compartir las instancias generadas entre tests, que es el costo por mutación.
- **Evidencia del cierre:** `docs/evidence/2026-10-21-0049.md` (`make evidence`, todos los comandos con exit 0).
