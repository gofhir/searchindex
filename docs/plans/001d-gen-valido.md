# Incremento 001d — `gen` sin causas sistémicas de invalidez contra HL7

**Estado:** paso 5, tests primero. El plan se ajustó con la ronda adversarial 2 (§7) y el usuario lo aprobó el 19-10-2026, con D1 y D2 según la recomendación · **Fecha:** 18-10-2026; rehecho el 19-10-2026 · **Proceso:** `NUCLEO.md` §10

**Origen:**
- El 001c dejó el veredicto de HL7 de cada recurso generado. El 001c-2 lo hizo reproducible: un recurso por corrida.
- Hoy hay 0 instancias válidas en R4, R4B y R5 (`testdata/hl7/*.jsonl`, commit `00e798e`).
- Este incremento corrige las causas que afectan a muchas instancias a la vez.
- La cifra que mide el avance es la cobertura «validada sin terminología» del reporte de `make check-hl7`, sobre una población fija (§3).

## 1. Revisión previa (paso 1)

### 1.1 Las causas, medidas sobre los veredictos del 001c-2

**Cómo se midió:** la caché per-file-1 de `.cache/hl7/` guarda la ruta y el texto de cada error. Las cifras son instancias (claves `Tipo/Variante`) con al menos un error de la clase. Las sondas son de la ronda 2:
- la mía: `scratchpad/d001-plan/causes.py`;
- la de Fable: `adv001d/fable/probe_causes.py`;
- la de Codex: `adv001d/codex/review-probes/`.

El comando que reproduce la tabla es C8, que entra al repo.

| Causa | R4 (1.554) | R4B (1.573) | R5 (2.143) | Corrección |
| --- | --- | --- | --- | --- |
| `Resource.id` con espacios y acento (`Resource_RES_ID_Malformed_Chars`) | 1.542 | 0 | 0 | C1 |
| Canonical en `example.org` (`TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE`) | 1.542 | 1.563 | 2.114 | C2 |
| `Coding.version` inventada en un system real. Da cuatro clases: la divergencia `{0}` en `meta.tag`, `VALUESET_VALUE_MISMATCH` («version … in the ValueSet include is different»), `UNKNOWN_CODESYSTEM_VERSION` («version 'gen-…-v' could not be found») y su `Terminology_TX_NoValid_1_CC` | 1.252; 153; 47; 34 | 1.283; 193; 51; 29 | 1.800 (`{0}`) | C3 |
| Display de relleno sobre un código real (`Display_Name_for__…`, `NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR`) | 480 + 28 | 484 + 22 | oculto por C6 | C4, C5 |
| Código del core que la definición de `hl7.terminology#7.4.0` no tiene (`Unknown_Code_in_Version`, p. ej. `ex-revenue-center#0420` en 1.0.1) | 5 | 6 | 0 | C4 |
| **R5: `Resource.language` de relleno** (`gen-…`) | — | — | 2.113 | C6 |
| Gramáticas de R5 en otros elementos (`mimetypes`, `all-languages`) | — | — | ≥ 293 | C6 |
| Systems obligatorios sin códigos en ningún package (`currencies`, `timezones`, `country` como `CodeableConcept`) | sin medir | sin medir | 169; 14; 11 | C9 |
| `ContactPoint.use` inventado en `_edges` (`UNABLE_TO_INFER_CODESYSTEM` sobre `contact-point-use`) | 45 | 46 | — | C7 |
| **Construcción:** un objeto cortado por profundidad que solo lleva `Element.id`, o una `Narrative` sin `div` (`ele-1`) | 40 | ~40 | 47 | C10 |
| **Construcción:** códigos repetidos en una lista que supera la expansión (p. ej. `Meta_RES_Security_Duplicate`) | 41 | sin medir | sin medir | C11 |
| **Construcción:** los recursos `contained` de `_forms` llevan solo `resourceType` e `id` (`Validation_VAL_Profile_Minimum`, `org-1`) | 51 | 53 | 81 | C12 (decisión D1) |

**El hallazgo central de R5.** Un `Resource.language` inválido envenena todo el recurso:
- cada coding da «Invalid displayLanguage: 'gen-…'» (`INVALID_DISPLAY_NAME`, 2.113);
- códigos válidos de bindings expandidos desde el package fallan con `Terminology_TX_NoValid_16`, como `identifier.use = usual` (1.756).

Las cifras de R5 que dependen de la terminología solo se atribuyen después de C6.

**La proyección,** solo como referencia y no como umbral. Fable quitó de la caché exactamente lo que prometen C1 a C7, y quedan sin error:

| R4 | R4B | R5 |
| --- | --- | --- |
| 474 (30,5 %) | 491 (31,2 %) | 537 (25,1 %) |

C8 vuelve a calcular esta proyección y la corrida real se compara contra ella.

**Fuera de este incremento** (al 001d-2), porque son reglas propias de cada recurso o tipo:
- `Attachment.size` y `hash` contra `data` (R4: 298);
- `SimpleQuantity` con `comparator` (R4: 295);
- los invariantes FHIRPath (`drt-1`, `rng-2`, `tim-10`, `drq-*`, `inv-1`, `act-*`);
- la semántica de `StructureMap` (`SM_*`) y de `StructureDefinition` (`sdf-*`, `eld-*`, `SD_*`).

### 1.2 Hechos verificados

1. **El canonical.** El validador rechaza `example.org` en *todo* canonical. Con `-no-http-access`, uno en `http://localhost/fhir/gen/…` deja solo una advertencia, en R4 y en R5 (ronda 1 en 5 contextos; Fable 5 en la ronda 2).
2. **`Resource.id` en R4:** ADR-005, decisión del usuario del 18-10-2026.
   - R4 `resource.html` §2.26.3 lo declara `id`, pero el package R4 declara `fhir-type string`.
   - El regex del tipo `id` lo cumplen 5.308 de los 5.309 ejemplos de R4.
3. **`Coding.version`** se escribe a propósito en todo coding: la mutación E9 del 001b comprueba que la versión no se indexa.
4. **El display.** El validador acepta el display de `hl7.terminology#7.4.0` y rechaza el de `hl7.terminology.r4#6.2.0` y el del core R4. El validador prefiere el último package que carga, que es 7.4.0 (Fable). Omitir el display también pasa.
5. **Las gramáticas.**
   - Con `-tx n/a` el validador comprueba las gramáticas, y `language = ar` pasa si el recurso va solo.
   - `ar` no invalida los displays correctos: en R4 y R5 solo da información (Fable 5).
   - Hay fuente para `bcp:13`: en R4, `consent-content-class`; en R5, `capability-format-type`.
   - Hay fuente para UCUM: `age-units`.
6. **Las colisiones de URL** entre el core y `hl7.terminology#7.4.0` (medido; corrige la cifra del plan anterior):

   | | CodeSystem | ValueSet |
   | --- | --- | --- |
   | R4 | 746 | 603 |
   | R4B | 177 | 0 |
   | R5 | 0 | 0 |

   Terminología trae además 9 StructureDefinition `ext-mif-*`, que no son tipos del modelo.
7. **Las versiones fijadas:**
   - Cada package tiene 6 o 7 `compose.include` con `version`. Por ejemplo, `task-code` del core R4 exige `task-code|3.6.0`, y el package trae la 4.0.1.
   - `hl7.terminology#7.4.0` declara FHIR 5.0.0.
   - En 7.4.0 hay 409 ValueSet con `exclude`; en el core R4, 23.
   - Hoy `gen` ignora `version` y `exclude` (Codex 1 y 2).
8. **El costo de `Load` con 7.4.0:** ≈ 200 ms y ≈ 2 MB más de heap por versión (Fable 6).

### 1.3 `go-fhir-mutator` (f39eafa): tomar, mejorar, descartar

| Pieza | Decisión | Por qué |
| --- | --- | --- |
| `placeholderURL` para las `url` | **Tomar** (ya en el 001b) | — |
| `canonicalBase` en `example.org` | **Descartar** | El motivo de mutator no aplica con `-no-http-access` (hecho 1) |
| `grammars` (tabla fija) | **Mejorar** | Los códigos salen de los ValueSet del package (C6) |
| `skippedOnResource` (`language`, `meta`, `id`) | **Descartar** para esos tres | Se generan con valores válidos (C1, C6). `text` y `contained` en la raíz siguen fuera |
| `unvalidatable` (`urn:ietf:bcp:13`) | **Descartar** | Se puede validar (hecho 5) |

`gofhir/server` no genera recursos: no aplica.

## 2. Alcance

**Dentro:**

| # | Corrección | De dónde sale | Excepción a la regla 5 |
| --- | --- | --- | --- |
| C1 | `Resource.id` con un valor del tipo `id` en las tres versiones | R4 `resource.html` §2.26.3 | **ADR-005**. El elemento se reconoce con la constante del catálogo (`keyID`), sin literal en `build.go`. En R4B y R5 no cambia ningún valor |
| C2 | Todo canonical con base `placeholderURL`; se borra `canonicalBase` | Hecho 1 | Actualizar la ADR-003, con el alcance offline |
| C3 | `Coding.version` solo en los codings del system de relleno; E9 se mantiene con ellos | Hecho 3 | Actualizar la ADR-003 |
| C4 | `gen.Load` con precedencia, procedencia y versiones (§2.1) | Hechos 4, 6 y 7 | — |
| C5 | El display de un código sale de `concept.display` en la definición resuelta por C4; sin display en el concepto, no se escribe | Hecho 4 | — |
| C6 | Los códigos de un system sin CodeSystem cargado (§2.2) | Hecho 5 | — (regla dinámica) |
| C7 | `ContactPoint.use` del borde `contactpoint-no-value` toma un código de su binding | Su binding `required` | — |
| C8 | `make hl7-causes`: cuenta las causas por clase, ruta y clave `Tipo/Variante`. Une la caché y `testdata/hl7` por hash, controla el ambiente, calcula la proyección y su salida va a `make evidence` | Codex 7, Fable 4 | — |
| C9 | Un elemento **opcional** con binding `required` cuya expansión C4 y C6 no pueden resolver con ningún código se omite en las variantes base y va en una variante propia, `_unsourced`, que conserva la cobertura de esas rutas | Fable 2; D2, aprobada | — (regla dinámica) |
| C10 | Un objeto que, por el corte de profundidad, quedaría solo con `Element.id` (o sin ningún hijo con valor) no se escribe. Una `Narrative` lleva su `div` obligatorio | `ele-1` (`element.html`); `Narrative.div` min 1 | — |
| C11 | Una lista no repite códigos: tiene a lo sumo tantos ítems como códigos distintos dé la expansión | `Meta_RES_Security_Duplicate`; plan 001b H6 | — |
| C12 | Los `contained` de `_forms` se generan con sus elementos obligatorios, con el mismo constructor que una instancia base | Codex 4, Fable 1a; D1, aprobada | — |

### 2.1 C4: qué carga `gen`, con qué precedencia y con qué versión

- **Los packages de `gen` son un dato versionado:** `testdata/gen-packages.json`, por versión FHIR, en orden de precedencia.
  - En las tres versiones: el core, y encima `hl7.terminology#7.4.0`.
  - Es el mismo orden en que el ambiente fijado los carga en el validador (hecho 4), y se enlaza su evidencia.
  - Un test exige que cada package esté fijado por SHA-256.
- **`gen.Load(core string, terminology ...string)`:** del core lee StructureDefinition, ValueSet y CodeSystem; de terminología, solo ValueSet y CodeSystem.
- **La resolución es por URL y versión** (corregida en el paso 5 y aprobada por el usuario, §7):
  - Una referencia con versión (`url|v`, o `include.version`) se resuelve con esa versión si está cargada.
  - Si no está, se resuelve con la versión cargada, y la sustitución queda registrada en `Generator.VersionFallbacks()`. Así lo hacen las dos referencias de HL7:
    - el validador acepta `task-code#fulfill` (4.0.1) bajo el `include` que fija la 3.6.0, y solo marca el display;
    - el publicador expande `task-code` en `hl7.fhir.r4.expansions`.
  - La especificación lo deja «a criterio del servidor» (R4 `valueset.html` §4.9.5; R5 §4.9.6).
  - `version = *` toma cualquier versión cargada.
  - Una referencia sin versión se resuelve por precedencia: gana el package posterior de la lista.
- **Cada definición guarda su procedencia** (`package#versión`). `Generator.Overrides()` lista las URL pisadas; un test compara su número con el conteo que hace el test leyendo los packages.
- **La expansión sigue las reglas de composición** (§2.3, ADR-006) y aplica `exclude`. El código actual no lo hace, y es un defecto de hoy.

### 2.3 Las reglas de composición de un ValueSet (ADR-006)

Es semántica que la especificación da en prosa (principio 2): R4 y R4B `valueset.html` §4.9.5, «Composition Rules»; R5 §4.9.6. El texto es el mismo en las tres versiones:
- **Entre `include`:** los `include` se suman (unión).
- **Dentro de un `include`:** se aplican todos sus criterios (intersección). Con varios `valueSet`, un código entra si está en todos. Con `system` y `valueSet`, si lo selecciona el system (después de `concept` o `filter`) y está en todos los `valueSet`.
- **El system:** sin `concept` ni `filter`, entran todos sus códigos; con `concept`, solo los enumerados. Con `filter`, `gen` no los evalúa: ese `include` no da códigos.
- **Los `exclude`** quitan códigos. Un `exclude` que `gen` no puede evaluar (con `filter`) quita todos los códigos de su system.
- **Garantía:** todo código que `gen` expande es miembro del ValueSet. Lo que no se puede decidir se deja fuera, no se adivina.

**Inconsistencia de la especificación.** En R4 y R4B, la definición del elemento `ValueSet.compose.include.valueSet` dice «unión» para varios `valueSet`, y contradice §4.9.5. R5 la corrigió a «intersección». Se sigue §4.9.5. Se registra como observación a HL7, aunque ya está resuelta en R5.

**La referencia:** los packages oficiales de expansiones de HL7, `hl7.fhir.r4.expansions#4.0.1`, `hl7.fhir.r4b.expansions#4.3.0` y `hl7.fhir.r5.expansions#5.0.0`, con 548, 652 y 769 ValueSet expandidos.
- Son una **dependencia nueva de datos de prueba**: 3 a 4 MB cada uno, fijados por SHA-256 en `scripts/packages.sha256`.
- La justificación: es la única referencia independiente de la expansión. La alternativa era el validador, que cuesta minutos por código.

### 2.2 C6: qué códigos se toman para un system sin CodeSystem

1. **Solo un `include` que pide el system entero** cuenta como «todos los códigos del system»: con `system` y sin `concept`, `filter`, `valueSet` ni `version`.
   - Fuera de ese caso, C6 no aplica.
   - Si el ValueSet tiene un `exclude` de ese system, también se aplica.
   - Se cita la sección de `valueset.html` en R4, R4B y R5 en el paso 5.
2. **Los candidatos** son los `concept` que **otros** ValueSet cargados enumeran para ese system, sin `version`, en orden de URL de ValueSet y de código.
3. **Si no hay candidatos,** la expansión queda no resuelta y va a C9. Ya no se escribe un relleno que se sabe inválido.

**Fuera** (al 001d-2):
- Attachment;
- SimpleQuantity;
- los invariantes;
- `StructureMap` y `StructureDefinition`.

También quedan fuera la cobertura por nodo (001e) y el diferencial sobre los generados (001f).

## 3. Criterio de salida

1. **Comandos en verde:** `make check`, `make check-packages`, `make check-hl7` y `make hl7`. `TestGeneratedResources` sigue en igualdad exacta en R4, R4B y R5.
2. **El contexto de cada error en `testdata/hl7`:** cada identidad de error guarda sus **ubicaciones con índices**, tal como las da el validador. La ruta sin índices se calcula solo para agrupar.
   - Lo que cambia junto:
     - `Lines` y `WriteVerdicts` (orden determinista);
     - `ReadVerdicts` y `consistent()`, que exigen ubicaciones para cada identidad, también para las `divergence:`;
     - los fixtures de `internal/hl7/testdata`, `review_regression_test.go` y `read_strict_test.go`.
   - Un archivo viejo se rechaza (`DisallowUnknownFields`).
   - `Stale`, `Protocol` y la caché no cambian.
3. **Ninguna instancia tiene estos errores,** según un test sobre `testdata/hl7/*.jsonl`. El test une cada ubicación con el nodo de `gen` que la produjo; no compara contra una cifra copiada.
   - `TYPE_SPECIFIC_CHECKS_DT_URL_EXAMPLE`;
   - `Resource_RES_ID_Malformed_Chars`;
   - las cuatro clases de C3, cuando el texto nombra una versión `gen-…-v` o el error está en un coding de system real;
   - `Display_Name_for__…` y `NO_VALID_DISPLAY_FOUND_NONE_FOR_LANG_ERR` sobre un nodo con display de un CodeSystem cargado;
   - `Unknown_Code_in_Version`;
   - en R5, `INVALID_DISPLAY_NAME`;
   - `Terminology_TX_NoValid_16` o `_1_CC` sobre un nodo cuyo código `gen` tomó de una expansión resuelta;
   - `UNABLE_TO_INFER_CODESYSTEM` en `ContactPoint.use`;
   - `ele-1` sobre un objeto de `gen`;
   - `Meta_RES_Security_Duplicate`;
   - `Validation_VAL_Profile_Minimum` dentro de un `contained` (si D1 lo incluye).
4. **Ningún `no-verdict` nuevo** respecto de `00e798e`, por clave de instancia.
5. **La cobertura** «validada sin terminología» queda registrada en `make evidence`, sobre las claves de `00e798e` y junto a la proyección de C8. No hay umbral.
6. **Lo que queda se clasifica** en el registro con `make hl7-causes`:
   - al 001d-2;
   - como defecto del validador o de un package, que se reporta (principio 10);
   - o como causa nueva de `gen`, que vuelve al paso 2.

   Si C5 saca a la luz displays con espacio final, el display se escribe tal como viene en el package, sin recortarlo.
7. **ADR-005** y **ADR-006** escritas y **ADR-003** actualizada, cada una con su test.

## 4. Tests

Los valores esperados salen de los packages y de la especificación, nunca de correr `gen`. Todos corren en R4, R4B y R5.

- **C1:** todo `Resource.id` cumple el regex del tipo `id` del package. En R4B y R5 no cambia ningún valor. `TestFHIRNamesOnlyInCatalog` sigue sin excepción: se usa la constante del catálogo.
- **C2:** ningún nodo `canonical` tiene otra base que la del catálogo.
- **C3:**
  - ningún coding de un CodeSystem cargado lleva `version`, y los de relleno sí;
  - E9 sigue detectada;
  - un caso explícito de un system real, `v2-0203` en R4B.
- **C4:**
  - precedencia, procedencia y `Overrides()` contra un conteo independiente;
  - `ext-mif-*` no son tipos;
  - `gen-packages.json` fijado por SHA-256;
  - **versiones:** `task-code|3.6.0` en R4 se expande con la 4.0.1 y aparece en `VersionFallbacks()`; con la versión cargada, se usa esa;
  - **`exclude`:** un ValueSet con `exclude` de 7.4.0 no da ningún código excluido; un caso escrito a mano desde el package;
  - **intersección:** un `include` con `valueSet` en R5, como `audit-event-type`, da solo códigos de la intersección;
  - **contra la referencia (ADR-006):** con solo el core cargado, cada código que `gen` expande para un ValueSet está en su expansión oficial (`hl7.fhir.*.expansions`), en las tres versiones. Se informa, sin umbral, qué fracción de la expansión oficial alcanza `gen`;
  - **los limitados:** un ValueSet que la expansión oficial marca como `limitedExpansion` no sirve de referencia, porque su `contains` está truncado, y se deja fuera de la comparación.
- **C5:**
  - casos escritos desde los packages: `v2-0203#DL` = «Driver's license number» (7.4.0) y `usage-context-type#gender` = «Gender»;
  - un concepto sin display no lleva display;
  - un código igual a su display: `v3-GTSAbbreviation#TID`.
- **C6:**
  - `Resource.language` y `Attachment.language` en R5 reciben un código enumerado de `urn:ietf:bcp:47`;
  - `Attachment.contentType` recibe uno de `urn:ietf:bcp:13`;
  - **negativos:** un `include` con `valueSet`, `version` o `filter`, y un `exclude` del mismo system, no cuentan como «system entero»;
  - todo sin nombres en el código.
- **C7:** el `use` del borde está en la expansión de su binding.
- **C9:**
  - en R5, `currencies`, `timezones` y `country` dejan sus elementos opcionales fuera de las variantes base y dentro de `_unsourced`;
  - un test por versión lista los systems y bindings no resueltos, y su cambio aparece en el diff.
- **C10:**
  - ningún objeto generado queda solo con `id`;
  - toda `Narrative` generada lleva `div`.
- **C11:** ninguna lista de códigos repite un código.
- **C12:** cada `contained` de `_forms` lleva los elementos obligatorios de su StructureDefinition.
- **El oráculo:**
  - `TestGeneratedResources`, `TestNodesResolve`, `TestTextValuesUniquePerPath`, `TestBindingNodesComeFromTheirValueSet`, `TestEdgesHaveEveryForm` y los dorados regenerados, con el diff revisado.
  - **El display deja de ser único por ruta.** Va con un campo propio del nodo, `DisplayOf` (la URL y la versión del CodeSystem), y no con `Binding`, que sigue verificándose contra un ValueSet. Un test exige `DisplayOf` igual a `concept.display`.
  - **Un valor ambiguo:** el oráculo exige que *todas* las candidatas den la **misma expectativa completa** (tipo de hoja y token), no solo que sean aceptables. Si difieren, cuenta en `ambiguous` y no se oculta. Hay un caso con código igual al display (`TID`).
- **Metamórfico:** cambiar el orden de lectura de los archivos de los packages, con la misma precedencia declarada, da los mismos bytes. Como dentro de un package ninguna definición repite URL y versión, la propiedad se verifica con esa guarda: `TestNoDefinitionRepeatsInAPackage` (ronda 1 del code review, hallazgo 7 de Fable).
- **Mutaciones nuevas** en `make mutations`, una por corrección revertida o rota:
  - `id` de texto en R4;
  - canonical en `example.org`;
  - `version` en un código real;
  - display de relleno;
  - precedencia invertida;
  - versión ignorada;
  - `exclude` ignorado;
  - C6 que acepta un `include` con `valueSet`;
  - C9 que escribe el relleno;
  - un objeto solo con `id`;
  - códigos repetidos;
  - `contained` vacío;
  - la procedencia del display intercambiada entre `code` y `display`;
  - las ubicaciones de los errores ignoradas al leer.

## 5. Datos y fuentes

- **La población generada de R4, R4B y R5:** 5.270 instancias, a las que se suman las de `_unsourced`.
- **Los packages:** el core de cada versión y `hl7.terminology#7.4.0`, ya fijados. Se suman los tres de expansiones como referencia de los tests (§2.3), fijados por SHA-256.
- **Los veredictos de HL7,** en el ambiente fijado del 001c, con un recurso por corrida.
- **Los ejemplos oficiales,** como control de C6: los códigos `bcp:47` y `bcp:13` que usan pasan el validador.

## 6. Riesgos

- **El 001d cambia todas las instancias,** así que `make hl7` arranca sin caché.
  - Desde cero, con 2 JVM, tardó 238 min, y el `Makefile` fija `-timeout 4h`.
  - El timeout pasa a ser un parámetro (`HL7_TIMEOUT`), junto al número de workers.
  - Primero se mide una muestra con C4 aplicado.
  - La caché por tramos retoma si se corta.
- **C2 ata la validez a `-no-http-access`.** Queda escrito en la ADR-003.
- **C4:** se miden RSS y tiempo de `Load` (hecho 8) y se registran.
- **C6 y C9 dependen de lo que los packages enumeren.** El test de systems no resueltos muestra cualquier cambio en el diff.
- **El formato de `testdata/hl7`** cambia en la escritura y en la lectura a la vez (§3.2).
- **El alcance creció** con C9 a C12, y por eso van como decisiones D1 y D2 del usuario.

## 7. Registro

**Ronda adversarial 1 (18-10-2026),** sobre el plan original, con Codex (9 hallazgos) y Fable (8). La incorporó el plan rehecho:
- C6 original retirado (era un workaround encubierto);
- el defecto de sesión del validador, aislado por el 001c-2;
- `hl7.terminology#7.4.0` sobre el core;
- el oráculo con displays ambiguos;
- las causas que faltaban;
- el criterio verificable.

**Ronda adversarial 2 (19-10-2026),** sobre el plan rehecho, con Codex (7 hallazgos, en modo escritura) y Fable (9). Verifiqué yo los que cambian cifras o reglas: colisiones, `exclude`, versiones, `task-code`.

- **Codex 1 (alto, confirmado):** C6 aceptaba un `include` con `valueSet` o `version` como «system entero» e ignoraba los `exclude`. Medido: R5 tiene 4 `include` con system y `valueSet`; 7.4.0 tiene 409 ValueSet con `exclude`. → §2.2, con tests negativos. La expansión actual también ignora `exclude`, y se corrige en C4.
- **Codex 2 (alto, confirmado):** la precedencia por URL no respeta versiones. `task-code` del core R4 exige 3.6.0. → §2.1: resolución por URL y versión, la versión ausente queda no resuelta y va como observación a HL7.
  - Se rechaza la parte que pide no usar 7.4.0 en R4 por declarar FHIR 5.0.0: el ambiente fijado del validador lo carga en R4 y prefiere sus displays (hecho 4), y el objetivo es la validez en ese ambiente.
- **Codex 3 (alto, aceptado):** las rutas sin índices no bastan para unir el error con su nodo. → §3.2: ubicaciones con índices, y §3.3: el test une la ubicación con el nodo.
- **Codex 4 y Fable 1 (altos, confirmados con sus sondas):** causas de construcción que el plan no veía.
  - El corte de profundidad deja objetos solo con `id`. → C10.
  - Las listas repiten códigos. → C11.
  - Los `contained` vacíos de `_forms`. → C12, decisión D1.
- **Fable 2 (alto, aceptado):** el relleno de un system sin enumeración no es neutro. R5 da `_1_CC` en `currencies` (169), `timezones` (14) y `country` (11). → C9, decisión D2.
- **Codex 5 (medio, aceptado):** «todas las candidatas aceptables» no estaba definido. → Igualdad de la expectativa completa, el caso `TID` y una mutación.
- **Codex 6 y Fable 6 (medio, aceptado):** el timeout de 4 h está al límite. → `HL7_TIMEOUT` y una muestra primero. El costo de memoria de `Load` es menor que lo que suponía el plan (hecho 8).
- **Codex 7 (bajo, aceptado):** el script contaba hashes y no claves. Dos claves de R5 comparten contenido. → C8 cuenta claves.
- **Fable 3 (medio, confirmado):**
  - faltaban `UNKNOWN_CODESYSTEM_VERSION` y su `_1_CC` en C3;
  - C7 se midió: 45 y 46 instancias;
  - las colisiones del hecho 6 estaban mal: son 746 y 603 en R4, 177 y 0 en R4B, 0 y 0 en R5.

  → §1.1, §1.2 y §3.3.
- **Fable 4 (medio, aceptado):** la proyección, en §1.1.
- **Fable 5 (bajo, a favor):** `ar` es válido; hay fuentes para `bcp:13` y UCUM. → Hecho 5.
- **Fable 7 (bajo, aceptado):** la lista de lo que rompe el cambio de formato, en §3.2.
- **Fable 8 (bajo, aceptado):** `DisplayOf` en vez de reutilizar `Binding`.
- **Fable 9 (bajo):**
  - se acepta que la ADR-005 cubra C1;
  - se rechaza la excepción en `TestFHIRNamesOnlyInCatalog`: `build.go` usa `keyID`, que ya está en el catálogo, y no necesita ningún literal nuevo.

**Decisiones del usuario (paso 4):**
- **D1, C12 (`contained` con sus obligatorios):** entra en el 001d o pasa al 001d-2. Recomendación: que entre. Es construcción de `gen` (la misma de una instancia base), y deja inválidas cerca de 150 variantes `_forms` por versión.
- **D2, C9 (elementos sin fuente de códigos):** se omiten en las variantes base y van en la variante `_unsourced`. La alternativa es omitirlos del todo, con lo que se pierde la cobertura de búsqueda de esas rutas. Recomendación: la variante, que es inválida a sabiendas y está marcada.

**Aprobación (19-10-2026):** el usuario aprobó el plan.
- **D1:** C12 entra en el 001d.
- **D2:** C9 va con la variante `_unsourced`.

**Paso 5, al escribir los tests de C4 (19-10-2026).** Dos hallazgos cambian lo aprobado. Se presentan al usuario antes de seguir:
1. **La composición de un ValueSet es semántica en prosa.** Va a una ADR nueva, la ADR-006 (§2.3).
   - La definición de `include.valueSet` se contradice entre R4 («unión») y R5 («intersección»). La prosa de §4.9.5 y §4.9.6 es la misma en las tres versiones, y manda intersección.
   - La referencia independiente son los packages oficiales de expansiones de HL7, una dependencia nueva de datos de prueba.
2. **La versión ausente:** se rechaza la parte de Codex 2 de la ronda 2 que dejaba la expansión sin resolver.
   - El validador aceptó `task-code#fulfill` 4.0.1 bajo el `include` que fija la 3.6.0 (`.cache/hl7`, R4: el único error en `Task.code` es el display).
   - El publicador de HL7 expande `task-code` en `hl7.fhir.r4.expansions`.
   - La especificación lo deja a criterio del servidor.
   - → Se resuelve con la versión cargada y la sustitución se registra (§2.1).

**Aprobación de los cambios del paso 5 (19-10-2026):** el usuario aprobó la ADR-006, con los packages de expansiones como referencia, y la resolución con la versión cargada. Los tres packages quedaron fijados en `scripts/packages.sha256`, y el SHA-256 coincide entre dos descargas independientes: la directa y la de `dist.tarball` por `fetch-packages.sh`.

### Pasos 5 y 6: C4 (19-10-2026)

- **Tests** (`internal/gen/load_test.go`): `TestGenPackagesArePinned`, `TestLoadPrecedence` (las URL pisadas se cuentan leyendo los packages en el test), `TestTerminologyDefinesNoTypes`, `TestVersionedIncludeFallsBack` (task-code de R4 fija 3.6.0), `TestExpansionWithinOfficialExpansion` (ADR-006 contra `hl7.fhir.*.expansions`, sin los `limitedExpansion`), `TestExcludeIsApplied`, `TestIncludeIntersectsItsValueSets` y `TestIncludeOfValueSetsOnlyIntersects`. Este último existe porque la mutación D2 (los `valueSet` de un include sin system como unión) no la detectaba ningún otro test: hay un solo include así en los cuatro packages, `action-participant-role` de R4, cuya expansión oficial es vacía.
- **Implementación:** `gen.Load(core, terminology...)` con precedencia y procedencia `nombre#versión` (`Overrides`, `VersionFallbacks`), y la expansión en `internal/gen/valueset.go`: unión entre include, intersección dentro de cada include, `exclude` aplicado (un exclude que gen no puede evaluar quita su system entero), `filter` sin expandir y versión con fallback registrado. Los tests de `internal/gen` y del paquete raíz cargan lo que declara `testdata/gen-packages.json`.
- **Contra la expansión oficial**, solo con el core: 0 códigos de gen fuera de la oficial en las tres versiones. La cobertura de la oficial y el número de ValueSet comparados los imprime el test (`-v`).
- **Mutaciones D1 a D5** en `scripts/mutations.py`: probadas una por una, todas detectadas. La corrida con el script queda para el paso 7, porque su línea base necesita los veredictos de HL7 al día. Hoy `TestHL7Verdicts` falla porque los recursos generados cambiaron (R4: 300 veredictos obsoletos, R4B: 1433), y eso es lo esperado: `make hl7` se corre una vez, al final de todas las causas (§6).
- **Costo**, medido con `/usr/bin/time -l` sobre `go test ./internal/gen` con packages. En `00e798e`: 19 s y 101 MB de RSS. Ahora: 28 s y 260 MB. Una carga con terminología pica en 52 MB y tarda 0,65 s. El heap retenido al final de la suite es de 76 MB (`-memprofile`); el resto del pico es lo que se asigna mientras corre. Se comparte un `Generator` por core entre tests (sin eso, 62 s de CPU), las expansiones se guardan por referencia y la caché de lectura del test guarda solo la composición de cada ValueSet.

### Pasos 5 y 6: C5 (19-10-2026)

- **Tests:** `TestDisplayFromConcept` (DL, gender, TID y un concepto sin display, `v3-AcknowledgementDetailType#ERR`, en las tres versiones) y `TestDisplayNodesMatchTheirConcept` (todo display con `DisplayOf` es el `concept.display` leído por el test; un código del binding va sin display solo si ninguna versión cargada lo tiene). En el oráculo, `TestOracleAmbiguousValue`.
- **Implementación:** `Node.DisplayOf` («url|versión»), `Generator.display` y `builder.displayLeaf`. Los codings de relleno, los bordes y las formas siguen con display de relleno.
- **El oráculo de candidatos:** si un valor primitivo está en varias hojas, se descartan las de otro tipo FHIR que el valor (fhirpath lo da con el modelo: `code` o `string`), y las que quedan tienen que dar la misma expectativa completa; si no, falla. Sin el filtro por tipo, el oráculo nuevo falló en 37 resultados: un display real igual a un código en otra ruta («low» en `meta.security.display` y en `criticality`). Antes se tomaba el primer candidato sin mirar.
- **Mutaciones D6 a D11** (display de relleno en un código real, display igual al código, sin display, display del primer package, oráculo sin filtro de tipo, oráculo que toma el primer candidato): todas detectadas, una por una.

### Pasos 5 y 6: C6 (19-10-2026)

- **Tests** (`internal/gen/unloaded_test.go`): `TestWholeSystemOfUnloadedCodeSystem` (para cada include de system entero sin CodeSystem cargado, gen da exactamente los códigos que el test calcula desde los packages, en orden), `TestLanguageAndMimeTypeFromEnumeratedCodes` (`all-languages` y `mimetypes` en las tres versiones; `Basic.language` en R5) y `TestNotWholeSystem` (con definiciones en memoria: un include con `valueSet`, `version` o `filter` no cuenta, y un `exclude` quita sus códigos).
- **Implementación:** `Generator.enumerate` (en `Load`) y `wholeSystem` en `valueset.go`.
- **Aclaración de la regla del §2.2:** los candidatos salen de todos los ValueSet que ganan, no solo de «otros». Un código que el mismo ValueSet enumera para el system también es miembro, así que el resultado es el mismo.
- **Alcance medido**, más amplio que los systems del plan: R4 resuelve 27 includes de system entero y deja 46 sin resolver, que van a C9; R4B, 26 y 47; R5, 22 y 41. Entre los resueltos están LOINC, UCUM, ISO 3166, bcp:47, bcp:13 y, en R5, SNOMED, siempre con códigos enumerados por los propios packages. Contra la expansión oficial: 0 códigos fuera en las tres versiones.
- **El oráculo:** los resultados ambiguos de R5 pasan de 642 a 1469, porque los mismos códigos de idioma aparecen en varias rutas. Todos dan la misma expectativa; si no, el oráculo fallaría (C5).
- **Mutaciones D12 a D15** (C6 que acepta un include con `valueSet`, que toma enumeraciones con versión, C6 desactivada y candidatos sin ordenar): todas detectadas.
- **Costo** de `go test ./internal/gen`: 20 s y 316 MB de RSS.

### Pasos 5 y 6: C9 (19-10-2026)

- **Tests** (`internal/gen/unsourced_test.go`):
  - `TestUnsourcedElementsOnlyInTheirVariant`: los casos de R5 del plan (`Account.currency`, `Money.currency` en `Invoice.totalNet`, `Appointment.recurrenceTemplate.timezone`, `SubstanceDefinition.sourceMaterial.countryOfOrigin`) no se escriben en ninguna variante salvo `_unsourced`.
  - `TestUnsourcedVariantAddsSomething`: `_unsourced` existe solo si agrega nodos a la base.
  - `TestUnsourcedOnlyOptionalRequired`: con una definición en memoria, un obligatorio required y un opcional preferred sin códigos siguen en la base. Existe porque D18 y D19 no los detectaba nada: en los packages no hay ningún obligatorio required sin códigos.
  - `TestUnresolvedBindingsGolden`: el dorado `testdata/golden/gen-unresolved-<versión>.json`, regenerado por `make golden`. Hoy tiene 2 bindings en R4 y R4B (`Money.currency` y un ValueSet de LOINC) y 5 en R5.
- **Implementación:** `Generator.unsourced`, `variant.unsourced` y `builder.skipped`, en `build.go`, y la constante `bindingRequired` en el catálogo.
- **Resultado:** 13 tipos de recurso con `_unsourced` en R4 y R4B y 16 en R5. La cobertura de parámetros de `TestGeneratedResources` no cambia: R4 1183/1193, R4B 1219/1230, R5 1093/1098.
- **Mutaciones D16 a D19** (C9 que escribe el relleno, sin variante, sin mirar la fuerza del binding, que omite obligatorios): todas detectadas.

### Pasos 5 y 6: C1 a C3 y los ADR (19-10-2026)

- **Tests** (`internal/gen/values_test.go`):
  - `TestResourceIDHasTheIDGrammar` (C1): el regex de `id.value` y el tipo declarado de `Resource.id` se leen del package crudo. El nodo conserva el tipo declarado: `string` en R4 e `id` en R4B y R5.
  - `TestCanonicalsUseThePlaceholderBase` (C2).
  - `TestCodingVersionOnlyOnFillers` (C3), con el caso `v2-0203` en R4B. Las Quantity, que tienen `system` y `code` pero también `value`, quedan fuera.
- **Implementación:**
  - el valor de `Resource.id` con `typeID` en la raíz;
  - `canonicalBase` borrado: `primitive` y `canonicalTo` usan `placeholderURL`;
  - `Coding.version` solo en los codings de relleno.
- **Un hallazgo de C3 que venía de antes:** el segundo coding de relleno (`coding[1]` de la variante de listas) nunca llevaba versión. Ahora la lleva, como los demás codings de relleno.
- **Mutaciones D20 a D22** (el `id` de texto en R4, el canonical en `example.org` y la versión en un código real): todas detectadas. E9 sigue detectada (`TestGeneratedResources`).
- **ADR:** se escribieron la ADR-005 (`docs/adr/005-resource-id-en-r4.md`) y la ADR-006 (`docs/adr/006-composicion-de-valuesets.md`), y se actualizó la ADR-003 (canonical, versión, `required` y `_unsourced`).

### Pasos 5 y 6: C7, C10 y C11 (19-10-2026)

- **C7:** `TestContactPointEdgeUseFromBinding`. El binding de `ContactPoint.use` y los códigos de `contact-point-use` se leen del package crudo. El borde toma un código de la expansión, con un relleno solo si el binding no da ninguno. Mutación D23.
- **C10:**
  - `TestNoObjectOnlyWithID`: antes había 83 objetos solo con `id` en R4, 160 en R4B y 147 en R5; ahora ninguno. `builder.object` descarta el objeto y los nodos que había registrado.
  - `TestNarrativeHasDiv`: las rutas de tipo Narrative salen de las definiciones (p. ej. `Composition.section.text`). `xhtml` sale de `skippedTypes` y la tabla de primitivos le da un `div` con el namespace de XHTML. Hay que actualizar la ADR-003: la narrativa en la raíz sigue fuera, pero ya no la de las secciones.
  - Mutaciones D24 y D25.
- **C11:** `TestListsDoNotRepeatCodes`. Antes había 4.989 repeticiones en R4, sobre todo en `meta.tag`, porque `common-tags` tiene un solo código. Ahora:
  - la lista de un elemento con binding tiene a lo sumo un ítem por código distinto;
  - el `coding[1]` de un CodeableConcept es de relleno si la expansión tiene un solo código.

  Los ítems de una lista de CodeableConcept se comparan por su `coding[0]`: el `coding[1]` de un ítem puede ser el `coding[0]` de otro, y eso no repite un ítem. Mutaciones D26 y D27.
- `TestGeneratedResources` pasa sin perder cobertura.

### Pasos 5 y 6: C12 (19-10-2026)

- **Test:** `TestContainedHaveTheirMandatoryElements`. Cada `contained` de `_forms` lleva los elementos de primer nivel con min ≥ 1 de su StructureDefinition, su `id` y una referencia `#id` que lo apunta (dom-3), y no lleva `meta` (dom-4 y dom-5). Hoy son 300 contenidos en R4, 139 de ellos con elementos obligatorios.
- **Implementación:** `builder.containedResource` arma el contenido con un `builder` propio y el mismo `fill`. En su raíz van solo los obligatorios (`mandatoryRoot`); debajo, la profundidad de siempre. Con solo obligatorios en todos los niveles, un obligatorio con hijos opcionales (`DocumentReference.content`, `SupplyRequest.quantity`) quedaba vacío y C10 lo descartaba. Los nodos se ubican en `<Tipo>.contained[k]`.
- **Mutaciones D28** (contenido vacío) **y D29** (opcionales en su raíz): detectadas.
- **Oráculo:** pasa con la misma cobertura. Las entradas comparadas bajan (R4: de 40.848 a 38.955) porque C10 y C11 escriben menos objetos e ítems.

### Paso 7 (inicio): la muestra, los obligatorios y el formato de `testdata/hl7` (19-10-2026)

- **El formato de `testdata/hl7` (§3.2):** `Line.Errors` es una lista de `ErrorAt{id, at}`. `at` son la `location` normalizada (con los índices del validador y el nombre del tipo elegido, como las ubicaciones de `gen`) y las `also` de cada issue. `WriteVerdicts` junta y ordena; `ReadVerdicts` y `consistent()` exigen ubicaciones en cada identidad, también en las `divergence:`, e identidades y ubicaciones ordenadas y sin repetir. Un archivo con el formato viejo se rechaza (`cannot unmarshal`). Ahora `TestReadVerdictsRejects` exige el motivo de cada rechazo, no solo que el archivo se rechace.
- **La muestra:** 52 instancias de R4 y 58 de R5, juzgadas con el runner y la caché de siempre (lo que juzgó, `make hl7` lo reutiliza). Quedan sin errores 20 de R4 (38 %) y 12 de R5 (21 %). Lo que queda es en su mayoría del 001d-2 (`Attachment.hash` y `size`, `SimpleQuantity` con `comparator`, invariantes) o de las variantes que rompen a propósito (`_forms`, `_edges`, `_unsourced`).
- **Un hallazgo de C10 en la muestra:** `Validation_VAL_Profile_Minimum` en `referenceStrength[0].strength`. Un Ratio obligatorio, con hijos solo opcionales que caen fuera de `MaxDepth`, quedaba solo con `id` y C10 lo descartaba. Corrección: `fill` informa si escribió todos los obligatorios que sabe construir. Un objeto opcional incompleto no se escribe. Uno obligatorio se vuelve a llenar con sus opcionales hasta `hardDepth` (`builder.unbounded`). Test: `TestMandatoryChildrenWritten`, que recorre el JSON junto a las definiciones (68 faltantes en R4 antes de la corrección, sobre todo en la recursión de `Contract.term.group`). Mutaciones D30 y D31.
- **El tiempo de `make hl7`:** la muestra tardó unos 3,3 s por recurso con 2 JVM, así que desde cero son unas 5 horas. `HL7_TIMEOUT` (por defecto 8h) y `HL7_WORKERS` pasan a ser parámetros del `Makefile` (§6).
- **Mutaciones que el 001d dejó sin aplicar:** G3, G5 y X9, que apuntaban a código movido, ya están actualizadas. D24 no compilaba y ya se corrigió.
- **Dorados:** se regeneraron con `make golden`. En ninguna versión se pierde un parámetro con valores. En R4, 27 parámetros tienen menos valores (C11) y 169 tienen más.

### Paso 7: el criterio §3.3 y C8, escritos mientras corre `make hl7` (19-10-2026)

- **`hl7_causes_test.go`** (tag `hl7`):
  - `forbiddenRules`: las clases del §3.3. Cada error de `testdata/hl7` se juzga en su ubicación con los nodos de gen. Un error en un hijo de un coding se juzga en el coding.
  - Las condiciones: «coding real» (algún nodo debajo salió del binding), «display de un CodeSystem cargado» (`DisplayOf`) y «dentro de un `contained`».
  - Una ubicación de una clase que mira nodos y no lleva a ningún nodo hace fallar el test: no se puede juzgar.
  - El texto del issue no se usa, porque `testdata/hl7` guarda identidades y ubicaciones; la condición de C3 queda solo como «coding real».
  - `checkForbidden` corre dentro de `TestHL7Verdicts`, así que también lo corre `make check-hl7`, sin Java.
- **`TestForbiddenRulesJudgeLocations`:** las reglas condicionales, con nodos escritos a mano. Mutaciones D32 a D34.
- **C8, `TestHL7Causes`** (`make hl7-causes`, que también entra en `make evidence`):
  - las 40 causas principales por identidad y ruta sin índices, contadas por clave;
  - las transiciones de clase por clave respecto de `00e798e`, leída con `git show`;
  - el criterio §3.4, que falla si una clave queda sin veredicto cuando en la base lo tenía;
  - la proyección: las claves base inválidas cuyos errores, leídos de la caché por hash y ambiente con `Cache.Recorded`, eran todos de clases del §3.3. Las condiciones se aplican solo por clase, porque los nodos de la corrida base ya no existen.
- Pendiente: correr ambos sobre los veredictos nuevos cuando termine `make hl7`.

### Paso 7: la corrida de `make hl7` desde cero (20-10-2026)

- **Primera corrida:** de 21:43 a 01:16, 3 h 33 min, con 2 JVM y 1,2 GB de RSS como máximo.
  - R4 pasó completa, con el criterio §3.3 (`checkForbidden`) en verde.
  - En R4B y R5, 381 corridas fallaron con `No space left on device`: el disco del equipo se llenó, sin relación con el repo. No se registraron, y la caché las retoma.
  - Se liberó espacio borrando las copias del repo de las revisiones cerradas, y se relanzó `make hl7`.
- **Segunda corrida:** 15 min, 1,9 GB de RSS. Juzgó lo que faltaba, sin fallos de ejecución. La primera corrida no tenía `checkForbidden`: compiló antes de que existiera. El §3.3 se evaluó por primera vez sobre esta.

### Paso 7: el §3.3 sobre los veredictos nuevos (20-10-2026)

**Correcciones a las reglas del test**, para que digan lo que dice el §3.3:
- **«Un nodo cuyo código gen tomó de una expansión»:** la regla exige un nodo `code` del binding. Antes bastaba con el `system`, y así contaba los codings sin `code` de `_edges` (bordes de la ADR-001: solo `system`, `system` y `display`, o solo `version`), que rompen el binding a propósito.
- **Los bordes no quedan exentos:** el ContactPoint de `_edges` lleva un `use` del binding (C7).
- **C7 solo en `ContactPoint.use`,** como dice el §3.3.
- Mutaciones D32, D35 y D36.

Con las reglas corregidas, R4 cumple el §3.3. Lo que queda:

1. **R4B, `Display_Name_for__…` en `therapy-relationship-type#indicated-only-before`:** defecto del package.
   - El core oficial de R4B define ese código dos veces, con dos displays distintos. Eso viola `csd-1` («Within a code system definition, all the codes SHALL be unique», StructureDefinition CodeSystem).
   - `gen` tomaba el último display; el validador, el primero.
   - Sin workaround: `gen` no elige un display para un código definido más de una vez (`conceptDisplays`). Queda como pérdida conocida, documentada por `TestRepeatedCodeHasNoDisplay`, que busca los repetidos en los packages sin pasar por `gen`. En los tres cores y en `hl7.terminology` 7.4.0 hay un solo caso. Mutación D37.
   - Se reporta a HL7 (borrador en el anexo).
2. **R5, `version-independent-all-resource-types` (104 ubicaciones):** defecto del validador.
   - Afecta a `GraphDefinition.node.type`, `SearchParameter.base` y `target`, y `OperationDefinition.resource`.
   - `Account` y los demás códigos están en la expansión oficial (`hl7.fhir.r5.expansions`, system `http://hl7.org/fhir/fhir-types`, sin `limitedExpansion`).
   - El validador lanza `Cannot invoke "String.equals(Object)" because "system" is null`. Lo reproduce un recurso mínimo: `{"resourceType":"GraphDefinition","name":"G","status":"draft","node":[{"nodeId":"n1","type":"Account"}]}`.
   - Va como divergencia de la ADR-004, con su repro.
3. **R5, `urn:ietf:bcp:13` (MIME) y `urn:ietf:bcp:47` (idioma), en elementos `code`:** el validador deduce mal el system.
   - Con el mismo código, el mismo elemento y el mismo binding, la primera aparición en el recurso da `information` («could not be validated in the absence of a terminology server») y la segunda da error («The System URI could not be determined»).
   - Repro de MIME: dos `ChargeItemDefinition.applicability[].condition.language` con `text/cql`.
   - Repro de idioma, obtenido reduciendo la instancia real (503 corridas, una JVM): `{"resourceType":"ChargeItemDefinition","applicability":[{"condition":{"language":"text/cql"}}],"propertyGroup":[{"applicability":[{"condition":{"language":"text/cql"}},"relatedArtifact":{"document":{"language":"ar"}}}]}]}`. Es mínimo: quitar cualquier parte, incluido el primer `text/cql`, hace desaparecer el error.
   - `ar` solo falla después de un MIME repetido que ya falló. Solo, repetido o bajo `contentReference`, da `information`. Es el mismo defecto: un estado que el validador arrastra dentro de una corrida.
   - Va como divergencia de la ADR-004, con los dos repro (pendiente de la aprobación del usuario).

### Paso 7: divergencias, `make hl7` y C8 (20-10-2026)

- **El usuario aprobó registrar los dos defectos del validador como divergencias de la ADR-004.** Se agregaron tres a `testdata/hl7/divergences.json`, solo para 5.0.0, con los repro `all-languages-after-mimetypes.json` y `resource-types-npe.json`.
  - Sobre la caché, los patrones cubren 142, 142 y 104 issues. No queda ningún texto del defecto sin cubrir.
  - Los patrones no tapan errores reales: un idioma inexistente da solo `information` (sin servidor de terminología, el validador no revisa BCP 47), y un tipo de recurso inexistente da otro mensaje, sin la excepción.
- **`make hl7`** (5 min, 1,1 GB de RSS) y **`make check-hl7`**: verdes. El §3.3 se cumple en R4, R4B y R5, y los repro reproducen su divergencia solo en las versiones declaradas.
- **`make hl7-causes`:** las claves válidas pasan de 0 en `00e798e` a 549 (R4), 556 (R4B) y 590 (R5). La proyección por clase acierta: de las proyectadas como válidas, lo son 539 de 542, 549 de 553 y 584 de 589.
- **El §3.4 falla en R5:** 14 claves `_forms`, inválidas en `00e798e`, quedan sin veredicto.
  - El validador lanza `NullPointerException: Cannot invoke "String.equals(Object)" because "d" is null`, en `InstanceValidator.checkTypeValue`.
  - Lo dispara el StructureDefinition que C12 pone en `contained`, con solo sus elementos obligatorios.
  - Reducción mínima (97 corridas): `{"resourceType":"Library","contained":[{"resourceType":"StructureDefinition","type":"http://localhost/fhir/gen/f3574fc7"}]}`.
  - También falla un StructureDefinition de primer nivel con `type` URL, y un modelo lógico completo (`kind: logical`, `type` = su URL). En un modelo lógico, la especificación permite una URL absoluta en `type`, así que es un defecto del validador.
  - El modelo lógico aborta en 4.0.1, 4.3.0 y 5.0.0 (`make hl7` lo midió al revalidar el repro). El StructureDefinition mínimo de `gen` aborta solo en 5.0.0, y con `type: Patient` no aborta.
  - Las excepciones dejan siempre la clave sin veredicto: la ADR-004 no las cubre. Queda pendiente la decisión del usuario.

- **Decisión del usuario sobre el §3.4: extender la ADR-004.**
  - Una divergencia con `exception: true` explica el texto de una excepción. Va sin `messageId`, nunca explica un issue, y una de issue nunca explica una excepción.
  - La instancia sigue sin veredicto, pero con `incomplete`. `consistent()` lo acepta, siempre sin errores, y `PolicyHash` incluye la marca.
  - El §3.4 de `TestHL7Causes` solo reclama los `no-verdict` nuevos sin `incomplete`.
  - La divergencia del NPE de StructureDefinition se declara en 4.0.1, 4.3.0 y 5.0.0: `make hl7` midió que el repro (un modelo lógico) aborta en las tres. Corrige una prueba manual mía en R4, que abortaba porque el home tenía solo el core de R5 (`BuildHome` lo rearma por versión), no por el defecto.
  - Tests: casos de excepción en el fixture de `Judge`, `TestLoadDivergencesRejects`, `TestReadVerdictsAcceptsExplainedNoVerdict` y `TestPolicyHashSeesExceptionFlag`. Mutaciones D38 a D43. La ADR-004 queda al día.
  - Resultado: `make hl7`, `make check-hl7` y `make hl7-causes` en verde. R5 queda con 15 `no-verdict (incomplete)`.

### Paso 7: el §3.6, lo que queda (20-10-2026)

Recorrido completo de `testdata/hl7`, no solo las 40 causas de `make hl7-causes`. Por clase:

- **Al 001d-2:**
  - Attachment (`hash`, `size`);
  - `SimpleQuantity` (`sqty-1` y `Validation_VAL_Profile_Maximum`; según la caché, sus 1.938, 2.124 y 3.007 issues son todos de SimpleQuantity);
  - las invariantes (`drt`, `tim`, `drq`, `trd`, `tsk`, `inv-1`, `que-1c`, `cmd-6` y otras);
  - StructureDefinition y StructureMap (`SD_*`, `SM_*`, `eld-*`);
  - la semántica propia de cada recurso: `Q_EnableWhen_NoTarget`, `MEASURE_M_CRITERIA_CQL_NO_LIB`, `OPDEF_PROFILE_NOT_FOUND`, `Bundle_*`, `CODESYSTEM_CS_*`, `IG_DEPENDENCY_INVALID_PACKAGEID`, `CONCEPTMAP_GROUP_TARGET_PROPERTY_INVALID`, `ED_SEARCH_EXPRESSION_ERROR` y `Type_Specific_Checks_DT_URL_Resolve`.
- **Las variantes que rompen a propósito:** `_edges` y `_unsourced` (`TX_NoValid_1_CC`), y `_forms` (`TX_Code_ValueSet`: «No code provided» con solo `text` o `display`).
- **Una causa nueva de `gen`, ya corregida (C12):**
  - En `Bundle_forms`, `gen` escribía `contained` en Bundle, que deriva de Resource y no lo define. El validador daba «Unrecognized property 'contained'» y `REF_CantResolve` en `Bundle.signature.who`.
  - Corrección: la forma de referencia a un `contained` de `_forms` se usa solo si la StructureDefinition de la raíz define `<tipo>.contained` (`definesContained`). Si no, se usa la URL absoluta.
  - Test: `TestContainedOnlyWhereDefined`, que lee los snapshots del package sin `gen`, en una sola pasada (1,6 s). Mutación D44.
  - Dorados regenerados: ningún parámetro perdido.
- **Un defecto del validador, reportado y sin divergencia:**
  - Un elemento de tipo elegible `x[x]` junto a un hermano cuyo nombre empieza por `x` (`participantEffective[x]` y `participantEffectiveDescription` en ResearchElementDefinition de R4 y R4B; `target[x]` y `targetClassifier` en Citation de R4B; `amount[x]` en SubstanceSpecification de R4; `value[x]` y `valueSet` en ConceptMap de R5).
  - En R4, el mínimo da «Element matches more than one slice» en cualquier orden.
  - En R5, `{"valueSet":…,"valueString":…}` da «Unrecognized property 'valueString'», y con el orden inverso no. El orden de las claves no es significativo en JSON (RFC 8259) y la especificación permite los dos elementos juntos.
  - No va como divergencia, porque «Unrecognized property» no trae message-id y su patrón taparía propiedades realmente desconocidas (como el `contained` de Bundle). Las instancias quedan inválidas, que es lo conservador. Borrador: anexo A, ítem 5.

### Paso 7: las mutaciones completas (20-10-2026)

- **Primera corrida:** 2 h 31 min. Solo H23 quedó sin aplicar: apuntaba al formato viejo de `PolicyHash`. Se actualizó y se detecta.
- **El costo, medido:** unos 61 s por mutación. De eso, 30 a 40 s eran compilación y enlace de los tests de todos los paquetes, aunque la mutación no pudiera afectarlos.
- **Cambios en `scripts/mutations.py`:**
  - corre solo los paquetes cuyos tests importan el paquete mutado (`go list -deps -test`, con y sin el tag `hl7`). Si muta un archivo que no es Go, corre todos;
  - usa 3 workers en paralelo (`MUTATION_WORKERS`), cada uno con su ruta de copia fija, para que sirva la caché de compilación;
  - usa un `GOCACHE` propio y temporal, porque la caché del usuario creció de 2,7 a 8,2 GB (unos 17 MB por mutación).
- **Segunda corrida:** 21 min 45 s, 830 MB de RSS como máximo. Las 148 mutaciones se detectan (su reporte se borró por error; ver el incidente de la ronda 1). Esta corrida todavía usó la caché del usuario; el `GOCACHE` propio rige desde la próxima.

### Paso 8: code review, ronda 1 (20-10-2026)

Codex y Fable en paralelo, cada uno en su copia, sin mi razonamiento; encargo en el scratchpad (`review001d/PROMPT.md`). Cada hallazgo se verificó con un test o una medición propia.

| # | Revisor | Sev. | Hallazgo | Verificación | Resolución |
| --- | --- | --- | --- | --- | --- |
| 1 | Codex | alta | Un `exclude` de un `valueSet` parcial (filter, también anidado) conserva códigos que puede excluir | `TestExcludeOfAPartialValueSet` falla en sus tres casos | **Aceptado.** `expandRef` y `rule` devuelven los systems donde la expansión es parcial; el exclude los quita enteros (ADR-006). El índice dorado no cambia, pero el recurso sí: en R5, `Consent.provision.code` (binding example a `consent-content-code`, include LOINC entero y exclude LOINC con filter) tomaba `LA27975-4` por C6 y ahora lleva relleno. Ningún SearchParameter lee ese elemento (corrección de Fable en la ronda 2). D45 |
| 2 | Codex | media | `_unsourced` solo sale de la base: un elemento sin código que solo existe bajo otro tipo de `[x]` se pierde (R5 `Coverage.costToBeneficiary.valueMoney.currency`) | Caso agregado a `TestUnsourcedElementsOnlyInTheirVariant` | **Aceptado.** Una `_unsourced_x<k>` por tipo k que omite una ubicación que las anteriores no recuperan: 8 variantes nuevas por versión. D48 |
| 3 | Codex | media | Un binding con versión no cargada se resuelve sin registrar el fallback | Medido: R4 2 y R4B 3 bindings (`v3-NullFlavor|4.0.1` → 3.0.0); R5 0 | **Aceptado.** `versionFallbacks` recorre también los bindings; el campo `ValueSet` pasa a `From`. `TestBindingVersionFallbackIsRecorded`, D47 |
| 4 | Codex | media | El oráculo de expansiones oficiales salta las vacías no limitadas | Medido: 1 por versión (`message-events`); la mutación de Codex sobrevivía | **Aceptado.** Solo se saltan las `limitedExpansion`. D46 |
| 5 | Fable | media | `CachePath` hashea la ruta absoluta del home: otra copia no encuentra la caché y `TestHL7Causes` falla | Reproducido por los dos revisores | **Aceptado.** Un home dentro del directorio de caché cuenta por su ruta relativa; los tres archivos de caché se renombraron, sin rejuzgar. La primera versión fallaba con dir relativo y home absoluto, como lo llaman los tests (`filepath.Rel` no los relaciona), y un `make hl7` interrumpido escribió en el nombre viejo; ahora ambos se llevan a absolutos, el test cubre esa mezcla y los veredictos nuevos se unieron a la caché buena (el archivo viejo queda como `.merged`). `TestCachePathFollowsAMovedCheckout`, D51 |
| 6 | Fable | media | Las reglas C5 y C7 del §3.3 leen las marcas de gen (`DisplayOf`, `FromBinding`): una regresión sin la marca no se cuenta | Casos nuevos de `TestForbiddenRulesJudgeLocations` | **Aceptado.** C5 se juzga por el código del binding; C7, por el `use` del borde de ContactPoint, salga o no del binding. D49, D50 |
| 7 | Fable | media | Con la terminología cargada, gen expande códigos fuera de la expansión oficial (R4 360, R4B 118, R5 84) y la ADR-006 no lo dice | Medido con el oráculo nuevo: todos vienen de un CodeSystem o ValueSet de un package posterior al core | **Aceptado como decisión documentada** (ADR-006 punto 4): es la precedencia del §2.1, la misma del validador. El oráculo exige esa explicación para cada código fuera |
| 8 | Fable | media | La regla «exclude con filter quita su system» no tenía test | Caso directo en `TestExcludeOfAPartialValueSet` | **Aceptado.** D52 |
| 9 | Fable | baja | C6 no aplica a un CodeSystem cargado sin contenido (`not-present`, `fragment`): SNOMED en R4 y R4B | Solo afecta la cobertura de 4 bindings `example` | **Diferido** al 001d-2: cambia qué se genera y exige rejuzgar; no afecta la validez |
| 10 | Fable | baja | El README del punto de reanudación estaba atrasado | — | **Aceptado**, actualizado |
| 11 | Fable | baja | El metamórfico del §4 no existía | Medido: 0 definiciones repetidas por package | **Aceptado:** `TestNoDefinitionRepeatsInAPackage` |

**Incidente:** al probar D45–D52 la línea base falló (faltaban los veredictos de las variantes nuevas) y el script no escribió reporte; un `rm` del «último reporte» borró `docs/evidence/2026-10-20-0944-mutations.md`, que no estaba en git. Su log queda en el scratchpad; el reporte se rehace con las mutaciones completas previas a la ronda 2. Desde ahora no se borra ningún reporte por posición.

**Mutaciones antes de la ronda 2.** En la primera corrida completa (`docs/evidence/2026-10-20-1225-mutations.md`), D17, D35 y D36 quedaron sin detectar, y las tres venían de cambios de la ronda 1:
- **D17:** apuntaba al código viejo de `_unsourced`; al rehacerla, no compilaba.
- **D35:** se volvió letra muerta, porque C7 ya no usaba el parámetro `valueSet` de `boundCodeIn`. El parámetro se eliminó y `boundCodeIn` quedó dentro de `boundCoding`. Además, D35 no compilaba, y el script no lo veía porque corría `go vet` sin el tag `hl7`; ahora lo corre con `-tags hl7`.
- **D36:** el test había perdido su único caso de un borde con código real. Se agregaron ese caso y uno de un `use` fuera de ContactPoint.

En la segunda corrida (`docs/evidence/2026-10-20-1251-mutations.md`), D32 quedó sin aplicar: apuntaba a `boundCodeIn`. Se reapuntó y se detecta (`docs/evidence/2026-10-20-1252-mutations.md`). Resultado: 156 de 156 detectadas.

### Paso 8: code review, ronda 2 (20-10-2026)

El encargo llevó los hallazgos de la ronda 1, la lista de cambios y el diff completo (`review001d-r2/PROMPT.md` en el scratchpad). No hubo diff exacto de la ronda 1, porque la copia anterior se perdió al cambiar el scratchpad. El sandbox de Codex no le permitió escribir en su copia, así que sus hallazgos son inferencias. Cada uno se verificó con un test escrito antes de corregir.

| # | Revisor | Sev. | Hallazgo | Verificación | Resolución |
| --- | --- | --- | --- | --- | --- |
| 1 | Codex | media | El oráculo con terminología toma una procedencia vacía (un CodeSystem no cargado) como explicación | En una copia, inyectar un código sin procedencia solo con terminología pasaba con el predicado viejo | **Aceptado.** La explicación exige una procedencia no vacía distinta del core; las cifras no cambian (360, 118, 84). D55 |
| 2 | Codex | media | Un `[x]` con dos tipos codificados registra la misma ubicación omitida y no recupera el segundo | `TestUnsourcedRecoversEveryCodedChoice` fallaba (`valueCodeableConcept`) | **Aceptado.** La ubicación lleva el nombre con el tipo. Sin casos en los packages: el dorado no cambia. D54 |
| 3 | Codex | media | Los ciclos se detectan por URL: `A|2` que excluye `A|1` se vacía | `TestExcludeOfAnotherVersionIsNoCycle` fallaba (`[]`, se esperaba `b`) | **Aceptado.** `visiting` usa «url|versión» resuelta; un ciclo real sigue cortándose. D53 |
| 4 | Codex | baja | Los fallbacks solo se buscan en la versión que gana | `TestFallbackOfANonWinningVersionIsRecorded` | **Aceptado.** Se recorren todas las versiones cargadas. D56 |
| 5 | Fable | media | `codingOf` recorta `.code` también de un elemento CodeableConcept llamado `code` (`Observation.code`): la regla mira todo el recurso y un coding de relleno cuenta como C3–C5 | Casos nuevos de `TestForbiddenRulesJudgeLocations` fallaban | **Aceptado.** Solo se recorta una hoja que gen escribió; una hoja no escrita queda sin juzgar y el test falla a la vista. Sobre los veredictos reales, 0 sin juzgar. D57 |
| 6 | Fable | media | Lo que el `exclude` propio de un ValueSet deja parcial no tenía oráculo | Caso nuevo de `TestExcludeOfAPartialValueSet`; sin la línea, fallaba | **Aceptado.** D58 |
| 7 | Fable | baja | El registro decía que el dorado no cambiaba por el hallazgo 1 de la ronda 1; el recurso Consent de R5 sí cambia | Medido por Fable | **Aceptado**, texto corregido |
| 8 | Fable | baja | La resta es más conservadora de lo necesario (exclude con concept y valueSet faltante; include parcial en otro system) | Medido: ningún exclude oficial lo ejerce | **Rechazado por ahora:** sin caso real, y quitar de más nunca da un código inválido |
| 9 | Fable | baja | Hay fallbacks con `Used: ""` (stub SNOMED sin versión) | — | **Rechazado:** es verdad, una sustitución hacia una definición sin versión; vacío es el valor del package |
| 10 | Fable | baja | `TestUnsourcedVariantAddsSomething` no comparaba `_unsourced_x<k>` con `_x<k>` | — | **Aceptado:** compara cada una con la suya (21, 21 y 24 variantes) |
| 11 | Fable | baja | Comentario en español en `cache.go`, entre comentarios de doc en inglés | — | **Rechazado:** la regla del repo pide comentarios en español; los de doc en inglés son anteriores |

El hallazgo 9 de la ronda 1 (C6 con `not-present`) sigue diferido: Fable midió que ningún binding `required` queda vacío por esa causa.

**Mutaciones antes de la ronda 3** (`docs/evidence/2026-10-20-1519-mutations.md`): de 162, solo D46 quedó sin aplicar, porque apuntaba a `visiting[url]`. Se reapuntó y se detecta (`docs/evidence/2026-10-20-1521-mutations.md`). Además pasan `make check`, `make check-hl7` y `make hl7-causes`.


### Paso 8: code review, ronda 3 (20-10-2026)

Es la última ronda permitida. La copia de Codex se puso en `/private/tmp`, porque su sandbox no escribe en `/Volumes/dev`.

| # | Revisor | Sev. | Hallazgo | Verificación | Resolución |
| --- | --- | --- | --- | --- | --- |
| 1 | Codex | media | `codingOf` recorta `.code` también de un elemento primitivo (`ConceptMap.group.element.code`): el error se atribuye al binding de un hermano (`target.equivalence` en R4 y R4B, `target.relationship` en R5) | Codex lo ejecutó en una copia: un error inyectado en ConceptMap generados de las tres versiones se clasificaba como C4/C6. Se agregó el caso «primitive code beside a bound sibling» | **Aceptado.** `codesAt`: un error en una hoja `.code` se juzga en ese code; en `.system`, `.display` o `.version`, solo en el `.code` hermano directo; fuera de una hoja, en los descendientes. Sobre los veredictos reales no cambia nada. D59; D33 y D57 se reapuntaron |
| 2 | Fable | media | El mismo defecto, por otro camino: el recorte por sufijo toma hojas que no son de un Coding (`ContactPoint.system` junto a un `use` del binding; `compose.include.version`; un `code` de nivel superior) | Su sonda fallaba 3 de 3 con el `codingOf` de la ronda 2; Fable midió que ningún veredicto actual cae en esas hojas | **Aceptado**, cubierto por la corrección del hallazgo 1. Los tres casos se agregaron al test y pasan |
| 3 | Fable | baja | La ADR-006 no decía que un ciclo se identifica por «url|versión», ni listaba los tests nuevos | — | **Aceptado**, ADR al día |
| 4 | Fable | baja | `VersionFallback.From` no lleva la versión que pidió el fallback; dos versiones con el mismo pedido se unen en una entrada | Inferencia; sin casos en los packages (R4 2, R4B 3, R5 0, sin colisión) | **Pendiente,** a decidir junto con el cierre |

**Resultado:** la ronda 3 no converge, porque dejó un hallazgo medio confirmado (el 1 y el 2 son el mismo defecto), aunque quedó corregido. Se llegó al tope de 3 rondas: el incremento se detiene para consultar al usuario (carta §10).

**Decisión del usuario (20-10-2026):**
- arreglar la raíz y hacer una ronda 4 acotada a ese cambio;
- `VersionFallback.From` con la versión.

**El arreglo de raíz:** el criterio §3.3 dejó de adivinar el tipo del padre leyendo la ruta.
- `gen.Generator.TypeOf(resource, location)` (`internal/gen/typeof.go`) resuelve el tipo FHIR de una ubicación desde las StructureDefinition: elementos `[x]` por su sufijo, `contentReference` y `contained` por su `resourceType`. Lo cubren `TestTypeOf`, con casos a mano en las tres versiones, y `TestTypeOfMatchesGeneratedLeaves`: para cada hoja de todas las instancias, el tipo que resuelve es el `Type` con que la escribió el constructor. Coinciden 300.408 hojas en R4, 343.507 en R4B y 488.804 en R5; cuesta 10 s y 208 MB de RSS.
- Cada `generatedInstance` lleva su `typeOf`. `codesAt` juzga así:
  - una hoja cuyo padre es un `Coding`, por el `code` de ese Coding;
  - cualquier otra hoja, por sí misma;
  - lo que no es una hoja, por sus descendientes.
- Sobre los veredictos reales no cambia ninguna clasificación. Se agregó el caso de una hoja de un Quantity junto a un `code` del binding.
- Mutaciones: D33, D57 y D59 se rehicieron; D60 y D61 son de `TypeOf`; D62 es de `From`.
- **`From`:** para un ValueSet es «url|versión»; para un binding, la URL de la StructureDefinition.
- **Mutaciones antes de la ronda 4:** se detectan las 166 en una corrida completa (`docs/evidence/2026-10-20-1614-mutations.md`; 29 min, 1,86 GB de RSS como máximo).

### Paso 8: code review, ronda 4, acotada (20-10-2026)

| # | Revisor | Sev. | Hallazgo | Verificación | Resolución |
| --- | --- | --- | --- | --- | --- |
| 1 | Codex | baja | `TypeOf` da `""` para la colección `contained` sin índice (el SD declara `Resource`) | Codex lo ejecutó: 118, 114 y 139 colecciones en R4, R4B y R5; no afecta al §3.3, que las juzga por sus descendientes | **Aceptado:** el `resourceType` se lee solo al seleccionar un elemento. Casos en `TestTypeOf`, D63 |

Codex revisó también 1.474.825 hojas de 5.336 instancias con hints, 71 ubicaciones reales de errores condicionales, `[x]` compuestos, `contentReference` anidados, extensiones, tipos de sistema, fallbacks y la regla 5, sin hallazgos.
| 2 | Fable | baja | Una hoja de un Coding sin `code` (bordes `coding-system-only`, `coding-version-only`) quedaba juzgada sin nodos: un error futuro ahí pasaría en silencio | Ningún veredicto actual cae ahí (medido por Fable) | **Aceptado:** sale como sin juzgar. Caso nuevo, D64 |
| 3 | Fable | baja | `TestTypeOfMatchesGeneratedLeaves` usa `Hints{}`, no la población del §3.3 (`hintsFor`) | La sonda de Fable cubrió esa población (390.162, 428.050 y 656.613 hojas) sin diferencias | **Registrado:** las poblaciones difieren; no queda hueco |
| 4 | Fable | baja | `gofhir/models` da `Timing.repeat` como `BackboneElement`; el SD dice `Element` | Reproducido en R4, R4B y R5 | **Defecto de otra librería:** borrador 6 del anexo A, sin rodearlo |

**La ronda 4 converge:** ningún revisor deja hallazgos de severidad media o mayor.

### Paso 9: cierre (20-10-2026)

- **Mutaciones finales:** se detectan las 168 (`docs/evidence/2026-10-20-1655-mutations.md`).
- **Evidencia:** `docs/evidence/2026-10-20-1657.md`: `make check`, los ejemplos oficiales, los recursos generados, el generador, `make check-hl7`, `make hl7-causes` y `make check-server-diff`, todos con salida 0. `make check-packages` también salió con 0.
- **Documentos:** `CLAUDE.md` (comandos `make hl7-causes` y `make mutations`; estructura de `internal/gen` e `internal/hl7`), ADR-004 y ADR-006 al día. Las ADR 003 a 006 siguen como «Propuesto» hasta que CI corra su verificación, como las anteriores. `DESIGN.md` no cambia: §5 y §7 tratan del `Extractor` de `server`, que no tiene generador.
- **Pendiente fuera del incremento:**
  - los borradores 1 a 6 del anexo A, que se publican con la aprobación del usuario y después de buscar duplicados;
  - el hallazgo 9 de la ronda 1 (C6 con CodeSystem `not-present`), diferido al 001d-2;
  - en la ronda 2, los hallazgos 8 y 9 de Fable, rechazados con su motivo.

## Anexo A. Borradores de issues

Se publican solo con la aprobación del usuario y después de buscar duplicados.

**Publicación (20-10-2026, aprobada por el usuario).** La búsqueda de duplicados no encontró ninguno; 7.0.2 es la última versión de validator_cli y v2.10.0 la de `models`. Antes de publicar, cada repro se corrió de nuevo con el jar fijado (una JVM a la vez):
- **1:** [hapifhir/org.hl7.fhir.core#2769](https://github.com/hapifhir/org.hl7.fhir.core/issues/2769). El texto se corrigió: la composición del ValueSet no tiene un solo system (incluye `all-resource-types` y `fhir-old-types`).
- **4:** [#2770](https://github.com/hapifhir/org.hl7.fhir.core/issues/2770). La causa quedó confirmada. `checkTypeValue` hace `d.equals(...)` con `derivation`, que es 0..1, y con `derivation` el mismo archivo ya no aborta.
- **5:** [#2771](https://github.com/hapifhir/org.hl7.fhir.core/issues/2771). **El borrador estaba equivocado en dos puntos**, y los controles lo mostraron:
  - En R4, `participantEffectiveDescription` falla solo, sin el hermano `[x]`. La causa es `nameMatches`, que empareja un `[x]` por prefijo (`InstanceValidator.java:6024`).
  - En R5, el caso con los dos hermanos es inválido de todos modos por `cmd-6`. El defecto es que el veredicto depende del orden de las claves.
- **6:** [gofhir/models#87](https://github.com/gofhir/models/issues/87). Son 44 elementos, no solo `Timing.repeat`: todos los anidados de tipo `Element` (14, 13 y 17). La causa es `IsBackboneElement` y `FHIRType` fijo.
- **2:** [#2773](https://github.com/hapifhir/org.hl7.fhir.core/issues/2773), aprobado por el usuario el 20-10-2026. Incluye la repetición en mimetypes (el punto 3 del borrador del 001c), con un repro limpio de ChargeItemDefinition y sus controles: sin la repetición, `text/cql` y `ar` dan solo `information`.
- **3:** es una errata de la especificación, para el Jira de HL7 (FHIR Specification Feedback). El texto está listo en inglés, y se verificó en el package: R4B tiene `indicated-only-before` dos veces, y R5 tiene `indicated-only-after` en el primero. El CodeSystem es el binding `preferred` de `ClinicalUseDefinition.contraindication.otherTherapy.relationshipType`. **Lo publica el usuario, con su cuenta;** el Jira no permite buscar duplicados sin sesión.

1. **validator_cli 7.0.2: NullPointerException con `version-independent-all-resource-types` (R5).**
   - Entrada: `testdata/hl7/repro/resource-types-npe.json`, con `-version 5.0.0 -tx n/a -no-http-access`.
   - Obtenido: `Terminology_TX_NoValid_16`, «The value provided ('Account') was not found … (error message = Cannot invoke "String.equals(Object)" because "system" is null)».
   - Esperado: sin error. `Account` está en la expansión oficial del ValueSet (`hl7.fhir.r5.expansions` 5.0.0, system `http://hl7.org/fhir/fhir-types`). Con un código que no es tipo de recurso, el mensaje es otro y no aparece la excepción.
   - Causa probable: al inferir el system de un `code` sin system, una rama compara contra un `system` nulo.
   - Propuesta: inferir el system desde la composición del ValueSet o, si no se puede, informar que no se pudo, sin la excepción.
2. **validator_cli 7.0.2: después de un chequeo MIME repetido que falla, también falla un idioma válido (R5).**
   - Es el mismo defecto que el ítem 3 del anexo A del plan 001c, extendido a otro ValueSet.
   - Entrada: `testdata/hl7/repro/all-languages-after-mimetypes.json`.
   - Obtenido: `UNABLE_TO_INFER_CODESYSTEM` y `Terminology_TX_NoValid_16` para `ar` en `all-languages`.
   - Esperado: `information` («could not be validated in the absence of a terminology server»), lo mismo que da `ar` solo, repetido o bajo `contentReference`.
   - Causa probable: un estado de la inferencia de system que se arrastra entre chequeos dentro de la misma corrida.
3. **hl7.fhir.r4b.core 4.3.0: `therapy-relationship-type` viola `csd-1`.**
   - El CodeSystem define `indicated-only-before` dos veces, con los displays «Indicated only if the other therapy is planned to be given afterwards (prep)» y «… was given before (follow-up)».
   - `csd-1`: «Within a code system definition, all the codes SHALL be unique».
   - En R5 (`hl7.fhir.r5.core` 5.0.0) el primer display es de `indicated-only-after`. En R4B ese código quedó mal escrito como `indicated-only-before`.
   - Efecto: un consumidor no puede saber qué display es el válido. `gen` no escribe ninguno (`TestRepeatedCodeHasNoDisplay`).
4. **validator_cli 7.0.2: NullPointerException con un StructureDefinition cuyo `type` es una URL absoluta (R5).**
   - Entrada: `{"resourceType":"StructureDefinition","url":"http://example.org/StructureDefinition/L","name":"L","status":"draft","kind":"logical","abstract":false,"type":"http://example.org/StructureDefinition/L"}`, con `-version 5.0.0 -tx n/a -no-http-access`.
   - Obtenido: la validación aborta con `Cannot invoke "String.equals(Object)" because "d" is null` (`InstanceValidator.checkTypeValue`, línea 3894).
   - Esperado: un veredicto. La definición de `StructureDefinition.type` admite URL absolutas para los modelos lógicos. Aborta igual con 4.0.1 y 4.3.0.
5. **validator_cli 7.0.2: un elemento `x[x]` junto a un hermano `xPalabra`.**
   - Entradas, en R5: un ConceptMap con `dependsOn: {"attribute":"p","valueSet":"http://x/vs","valueString":"v"}`. En R4: un ResearchElementDefinition con `characteristic: {"definitionCodeableConcept":{"text":"x"},"participantEffectiveDescription":"d","participantEffectivePeriod":{"start":"2020-01-01"}}`.
   - Obtenido: en R5, «Unrecognized property 'valueString'» solo si `valueSet` va antes; en R4, «Element matches more than one slice» en `participantEffectiveDescription`, en cualquier orden.
   - Esperado: el parser resuelve `value[x]` solo con los nombres de tipo permitidos, y no depende del orden de las claves.

6. **gofhir/models v2.10.0: `FHIRPathModel().TypeOf` da `BackboneElement` para `Timing.repeat` (R4, R4B y R5).**
   - **Reproducción:** `r4.FHIRPathModel().TypeOf(m.ResolvePath("Timing.repeat"))`, y lo mismo con `r4b` y `r5`, devuelve `"BackboneElement"`.
   - **Esperado:** `"Element"`. En `StructureDefinition-Timing.json` de `hl7.fhir.r4.core#4.0.1`, `hl7.fhir.r4b.core#4.3.0` y `hl7.fhir.r5.core#5.0.0`, `Timing.repeat` tiene `type[0].code = "Element"`. Los elementos anidados de un tipo de datos son `Element`; `BackboneElement` es para los de un recurso (datatypes.html, Timing).
   - **Causa probable:** el generador de `models` asigna `BackboneElement` a todo elemento anidado con hijos, sin leer `type.code` del snapshot.
   - **Impacto en searchindex:** ninguno, porque el 001d resuelve los tipos con `gen.TypeOf`, desde el package. Lo encontró la sonda de Fable en la ronda 4, que comparó 12.896, 12.917 y 17.498 hojas bajo `…Timing.repeat`, y se reprodujo el 20-10-2026. Se reporta a `models`, sin rodearlo.

