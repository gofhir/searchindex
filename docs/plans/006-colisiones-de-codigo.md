# Plan 006: SearchParameter distintos para el mismo tipo y el mismo código

**Versión 4, 03-11-2026.** Issue: gofhir/searchindex#1. Origen: la ronda adversarial 1 del plan del perfil de índices del núcleo (`health-platform/workspace/nucleo/modelo/plan-perfil-indices.md`, hallazgo A2), que el usuario decidió arreglar aquí primero. Las versiones 2 y 3 incorporan las rondas adversariales 1 y 2 de este plan (§7).

## 1. Revisión previa

**El defecto.** `Set.SearchParameters(type)` (`definitions/definitions.go`) recorre el tipo y su cadena `baseDefinition` y se queda, por cada `code`, con el primero que encuentra: primero los del tipo, después los de sus bases, y dentro de una base, por orden de URL (`packages.go`). La cascada de `LoadPackages` resuelve solo **la misma URL** en varios packages. Dos URL distintas para el mismo `(tipo, code)` no se detectan, y `Overrides()` no las lista. Dentro de una base, la elección depende del orden ASCII de las URL, no de la especificación.

**Medición** (sondas en el scratchpad; la ronda 1 rehízo los conteos):

| Conjunto | `(base, code)` con más de una URL | Cuáles / notas |
| --- | --- | --- |
| R4 4.0.1 | 2 | `Condition:subject` (`Condition-subject` y `example-reference`), `Resource:_id` (`Resource-id` y `example`) |
| R4B 4.3.0 | 3 | las dos anteriores y `Resource:_filter` (`Resource-filter`, tipo `token`, y `filter`, `special`) |
| R5 5.0.0 | 3 | las mismas; en R5 las dos de `_filter` son `special` |
| R4 + US Core 6.1.0 | 93 | 91 no se resuelven con `experimental`; p. ej. Observation `patient`, `code`, `date`, `status` |
| R4 + CARIN BB 2.0.0 | 10 | 8 sin resolver con `experimental`, 6 de ellos en parámetros que el CapabilityStatement de CARIN no declara |

- **Además de las colisiones en una base, hay sombras por herencia:** `us-core-patient-id` tiene `base: [Patient]` y `Resource-id`, `base: [Resource]`. No colisionan en la misma base; gana el del tipo por la regla «el tipo gana sobre su base» (`definitions.go`, contrato en `searchindex/definitions.go`). Esa regla tampoco aparece en ningún registro, y un CapabilityStatement que elige `Resource-id` para Patient (AU Core, CARIN BB) no puede ganarle.
- En el núcleo gana hoy la definición correcta **por suerte**: `Condition-subject` < `example-reference` y `Resource-id` < `example`. Los perdedores son `experimental: true`.
- `_filter` no tiene expresión en ninguna de sus definiciones.
- Cargar R4 + US Core tarda 0,28 s.

**Especificación.**
- No define precedencia entre SearchParameter distintos con el mismo `code` para un tipo. Quien elige es el servidor: `CapabilityStatement.rest.resource.searchParam.definition`, por tipo (R4 `capabilitystatement.html`, igual en R4B y R5). `derivedFrom` dice de qué definición parte, no que la reemplace.
- `experimental`: «for testing purposes (or education/evaluation/marketing) and is not intended to be used for genuine usage» (`SearchParameter.experimental`, R4, R4B y R5). En R5, `meaningWhenMissing`: «If absent, this resource is treated as though it is not experimental»; R4 y R4B no lo dicen.
- LINEAMIENTOS del núcleo: los `base:code` repetidos son conflictos que piden su propia decisión.

**`gofhir/server`** (`internal/fhircontext/registry.go`, alrededor de la línea 2020): gana la última cargada, salvo que una `experimental` no pisa a una que no lo es.
- **Descartar** «gana la última cargada»: depende del orden de carga.
- **Tomar** la regla de `experimental`, como regla escrita con su ADR y su cita.

## 2. Alcance

**La unidad es `(tipo, code)` efectivo:** el conjunto de SearchParameter que aplican a un tipo concreto con ese `code`, por su `base` o por la cadena `baseDefinition` (`Resource`, `DomainResource`). Los tipos son los StructureDefinition `kind = resource`, no abstractos, del conjunto cargado.

1. **Registro.** `Set.Conflicts() []Conflict`: cada `(tipo, code)` con más de una URL candidata, ordenado por tipo y código, con todas las URL, la resolución y su motivo. Se registran también las resoluciones por herencia.
2. **Resolución, en este orden (ADR-009):**
   1. **Selección del llamador** (`Select`, punto 3).
   2. **R1, `experimental`:** si entre los candidatos hay no experimentales, los `experimental: true` pierden. `experimental` ausente cuenta como no experimental: lo dice R5 (`meaningWhenMissing`), y en R4 y R4B se aplica lo mismo, declarado en la ADR. Si todos son experimentales, R1 no decide.
   3. **R0, «el más cercano en la cadena `baseDefinition` gana»** (la regla de hoy, ahora escrita en la ADR y registrada): el tipo concreto gana a `DomainResource`, y `DomainResource` a `Resource`. Así `_text` (`DomainResource-text` contra `Resource-text`, R4B y R5) queda como hoy. Dos candidatos del mismo nivel no los decide R0.
   4. **Sin resolver:** no se elige ninguno. El código va a `Unsupported` con el motivo «conflicting SearchParameter definitions» y las URL. **La carga no falla:** fallar cerrado aquí es no indexar por una elección arbitraria, y el motivo queda a la vista. Así se cargan guías como CARIN BB, SDC o HRex, cuyos CapabilityStatement no eligen todos los códigos en conflicto. `_filter` (sin expresión en las dos) cae aquí, sin regla aparte.
3. **Selección por el llamador.** `definitions.LoadPackagesWith(Options{Select: []Selection{{Type, URL}}}, paths...)`. Son pares `(tipo, url)`, como los da el CapabilityStatement por `rest.resource`. El núcleo junta los de todos los CapabilityStatement del deployment. Una selección le gana a R1 y a R0. Por ejemplo, `(Patient, Resource-id)` le gana a `us-core-patient-id`.

   **Una selección inválida no hace fallar la carga,** porque los CapabilityStatement publicados las traen. La ronda 2 midió cl-core 1.9.4, IPA, AU Core, SDC, mCODE sin US Core, y US Core junto con CARIN BB. Cada una queda en `Set.Selections()` con su diagnóstico y no cuenta:
   - una URL que no existe;
   - un tipo al que la URL no aplica, ni por `base` ni por herencia;
   - dos URL distintas para el mismo `(tipo, code)`: el código queda sin resolver (punto 2.4) y en `Unsupported`.

   El llamador decide qué hacer con los diagnósticos: el generador del núcleo falla cerrado si un `definition` de su CapabilityStatement no quedó elegido.
4. **Los perdedores** se quitan solo de `SearchParameters(tipo)`, en el tipo donde pierden. Siguen en `AllSearchParameters` y en `SearchParameterByURL`, porque los composites resuelven sus componentes por URL (`Observation-code-value-*` usa `clinical-code`, `composite.go`). `checkComposites` sigue igual. La documentación de `AllSearchParameters` lo dice.
5. **Canal hacia el Extractor.** `Conflicts()` entra en la interfaz `searchindex.Definitions`. No es una aserción opcional: un envoltorio del núcleo que no la implemente perdería en silencio los códigos sin resolver, y así no compila. `New` agrega a `Unsupported` **una entrada por conflicto sin resolver** (mismo `code` y mismo conjunto de URL), no una por tipo. `Unsupported` suma dos campos, con `omitempty` para que las entradas existentes no cambien en el JSON: `ResourceTypes` (los tipos afectados, ordenados) y `URLs` (todas las candidatas, ordenadas). En esas entradas `URL` queda vacío. La clave interna pasa a incluir el código y las URL (hoy es `{url, valueType}`, `extractor.go`), y el orden de salida queda fijado por `(Param, URLs)`. Los implementadores de prueba (`date_substitution_test.go` y `quantity_substitution_test.go`) se actualizan.
6. **`experimental` en los datos.** Se agrega como campo exportado de `Data`, `Experimental []string`, con las URL experimentales. Un campo privado no sobrevive a JSON (ronda 2, N3). No va en el tipo público `SearchParameter`. Los datos embebidos se regeneran. **Diff esperado:**
   - `Experimental` con 24 URL en R4, 24 en R4B y 101 en R5;
   - en los dorados de R4B y R5, `_filter` deja «SearchParameter without expression» y queda **una** entrada con «conflicting SearchParameter definitions», sus dos URL y sus tipos (141 en R4B, 158 en R5, medidos en la ronda 3); las demás entradas no cambian en ningún dorado, R4 incluido;
   - nada más. Cualquier otro cambio del dorado es un error del incremento.

**Fuera:** la regla «un IG no pisa el núcleo» (es de `fhirpkg`, D-1.1b) y leer el CapabilityStatement (lo hace el núcleo, que pasa los pares).

## 3. Tests

**Casos a mano.** Llevan la especificación o el dato del package en el comentario. El ganador esperado se lee del JSON del package o del CapabilityStatement, no del código.
- **Núcleo R4, R4B y R5:**
  - `Condition:subject` y `_id` se resuelven por R1;
  - `_filter` queda sin resolver, con sus dos URL.
- **R4 + US Core 6.1.0 sin `Select`:**
  - Observation `patient`, `code` y `date` en `Unsupported` por conflicto;
  - Patient `_id`, `us-core-patient-id` por R0, registrado.
- **R4 + US Core 6.1.0 con `Select`:** los pares de todos los `definition` del CapabilityStatement de servidor.
  - Observation `patient` es `us-core-observation-patient`.
  - `Observation-code-value-quantity` se sigue extrayendo.
  - Sin conflictos sin resolver en los tipos y códigos que el CapabilityStatement declara.
- **`(Patient, Resource-id)` elegido:** le gana a `us-core-patient-id`.
- **R4 + CARIN BB 2.0.0 con los pares de `CapabilityStatement-c4bb`:** carga, y los 6 códigos que no declara quedan en `Conflicts()` y en `Unsupported`.
- **mCODE 4.0.0:** su `Condition-code` experimental pierde por R1 contra `clinical-code`, registrado.
- **Una guía R5** de `~/.fhir/packages` (la que fije la implementación, con SHA-256 fijado) con al menos una colisión.
- **`experimental` ausente:** R4 y R5, cuenta como no experimental.
- **Diagnósticos de `Select`** con los CapabilityStatement publicados: cl-core 1.9.4 (Practitioner → `individual-birthdate`), AU Core (RelatedPerson), mCODE sin US Core y US Core + CARIN BB (`_id` de Patient, Practitioner y RelatedPerson). La carga no falla y `Selections()` lista cada diagnóstico.
- **`_text` en R4B y R5:** queda `DomainResource-text` por R0, igual que hoy.

**Metamórficos:**
- invertir el orden de los packages y de los archivos dentro del package;
- renombrar URL para invertir su orden ASCII, con packages sintéticos que son fixtures de test, no packages publicados.

En todos, la resolución tiene que ser la misma.

**Oráculo independiente.** Es un script sin `definitions`:
- calcula los `(tipo, code)` con más de una candidata, con la herencia leída de los StructureDefinition;
- aplica R1 y R0;
- tiene que coincidir con `Conflicts()` en el núcleo de las tres versiones y en R4 con US Core, CARIN BB y mCODE.

Los ganadores con `Select` no los da el oráculo: salen de los casos a mano.

**Mutaciones** (en `scripts/mutations.py`):
- volver a «el primero gana»;
- R1 invertida;
- R1 que mira `status`;
- R1 aplicada cuando todas son experimentales;
- «ausente = experimental»;
- R0 antes de `Select`;
- R0 antes de R1;
- sin R0;
- R0 por base y no por cercanía;
- `Experimental` sin serializar;
- un diagnóstico de `Select` convertido en error;
- `Select` ignorado;
- `Select` aplicado solo a la primera `base`;
- aceptar una URL inexistente;
- aceptar un tipo que no aplica;
- quitar el perdedor de `SearchParameterByURL`;
- `Conflicts()` sin ordenar;
- `New` sin el canal de `Unsupported`.

Todas tienen que detectarse.

**Lo que ya existe:**
1. primero los tests del paquete `definitions` y los dorados;
2. después `make check`, `make check-packages`, `make check-hl7` y `make mutations`: las mutaciones afectadas primero y la suite completa al final.

## 4. Criterio de salida

- Los tests de §3 en verde en R4, R4B y R5; el oráculo coincide.
- El diff de los datos embebidos y de los dorados es exactamente el de §2.6.
- ADR-009 escrita, con su verificación.
- Mutaciones: todas detectadas.
- DESIGN y README («Cargar packages») actualizados; issue #1 con el commit que lo cierra.

## 5. Excepciones a la regla 5

Ninguna: R1 y R0 leen `experimental`, `base` y `baseDefinition` de los packages.

## 6. Dependencias y packages

Ninguna dependencia nueva. Packages de prueba que se agregan a `scripts/packages.sha256`, descargados de packages.fhir.org con su SHA-256 (no armados desde `~/.fhir`):
- `hl7.fhir.us.core` 6.1.0;
- `hl7.fhir.us.carin-bb` 2.0.0;
- `hl7.fhir.us.mcode` 4.0.0;
- la guía R5.

## 7. Registro

**Ronda adversarial 1 (03-11-2026, Opus porque Codex está sin cupo).** Informe: `docs/revision/2026-11-03-006-ronda-1.md`. Dictamen: no converge (1 alto y 5 medios). Todos se aceptan:
- **H1 (alta):** fallar cerrado al cargar bloqueaba CARIN BB, SDC y HRex aun con `Select`. **Cambio:** un conflicto sin resolver va a `Unsupported` y no hace fallar la carga (§2.2.4).
- **H2:** Patient `_id` era una sombra por herencia y no una colisión. Verificado: `us-core-patient-id` tiene `base: [Patient]`. **Cambio:** la unidad es `(tipo, code)` efectivo; R0 se escribe y se registra, y `Select` le gana.
- **H3:** `experimental` no estaba en los datos. Verificado: no aparece en `definitions/`. **Cambio:** campo privado de `Data` y diff declarado (§2.6).
- **H4:** **cambio:** los perdedores siguen resolviéndose por URL (§2.4), con test del composite.
- **H5:** **cambio:** R2 se elimina; el canal hacia `Unsupported` es `Conflicts()` por aserción de tipo (§2.5), y el diff del dorado queda declarado.
- **H6:** **cambio:** `Select` por pares `(tipo, url)`.
- **Bajos:**
  - H7: el ausente cuenta como no experimental, con la cita de R5;
  - H8: mCODE pasa a ser un caso;
  - H9: suma las mutaciones y los casos entre guías y R5.
- **SHA-256:** el del tgz de la sonda no es el del package publicado. El issue #1 cita uno armado localmente, y se corrige con un comentario cuando se fije el oficial.

**Ronda adversarial 2 (03-11-2026, Opus).** Informe: `docs/revision/2026-11-03-006-ronda-2.md`; no converge (1 alto y 4 medios). Confirma corregidos H2, H4, H6, H7 y H8, y H1 en la carga sin `Select`. Verifiqué N2 (`DomainResource-text` y `Resource-text` existen en R4B y R5), N3 (`Data` se serializa a JSON) y N4 (`Unsupported` no tiene tipo y lleva una sola URL). Todos se aceptan:
- **N1 (alta):** los CapabilityStatement publicados traen selecciones inválidas. **Cambio:** diagnósticos en `Selections()`, sin error (§2.3).
- **N2:** **cambio:** R0 es «el más cercano en la cadena».
- **N3:** **cambio:** `Data.Experimental` exportado, con el diff real.
- **N4:** **cambio:** `Unsupported` suma `ResourceType` y `URLs`, y el diff del dorado nombra las entradas nuevas.
- **N5:** **cambio:** `Conflicts()` entra en la interfaz, sin aserción opcional.
- **Bajos:** las mutaciones de R0 y el universo de tipos (§2).

**Ronda adversarial 3 (03-11-2026, Opus).** Informe: `docs/revision/2026-11-03-006-ronda-3.md`; no converge por un medio, ningún alto. Confirma con sondas N1 a N5 corregidos: `_text` queda por R0 en 138 y 155 tipos sin cambiar ganadores; las 24, 24 y 101 URL; `_filter` sin resolver en 141 y 158 tipos; los diagnósticos de las guías publicadas.
- **M1 (media), verificado** (`Unsupported` sin tags JSON; la clave `unsupportedKey{url, valueType}` no lleva el tipo): el diff «nada más» no se podía cumplir. **Cambio (v4):** una entrada por conflicto con `ResourceTypes` y `URLs` en `omitempty`, clave y orden fijados (§2.5) y conteos declarados (§2.6).
- **Bajos:** quedan para la implementación. Son los fixtures sintéticos de dos mutaciones, el origen de cada `Selection`, que solo cuentan los CapabilityStatement del servidor, `_id` sin indexar con US Core + CARIN (correcto: el conflicto es real) y AU Core sin `au.base`.

Tope de 3 rondas alcanzado: v4 corrige el único medio sin abrir una cuarta ronda; la decisión es del usuario.

**Aprobación (03-11-2026):** el usuario aprueba la versión 4 sin una cuarta ronda. Implementación: subagente Sonnet.

## 8. Registro de implementación (03-11-2026, subagente Sonnet)

**Un punto en que el plan se queda corto, y cómo se resolvió.** §2 define la unidad por los tipos «no abstractos» y §2.6 declara el diff de los datos como solo `Experimental`. Pero el dato embebido no guardaba `StructureDefinition.abstract`, y sin él no se distingue un tipo abstracto sin hijos de uno concreto: en R5, `CanonicalResource` y `MetadataResource` (kind `resource`, abstractos, sin ningún tipo que derive de ellos) cuentan como concretos si se infiere de `baseDefinition`, y salen 160 tipos con `_filter` sin resolver en vez de los 158 de la ronda 3, y 157 con `_text` en vez de 155. **Se agregó `Data.Abstract`** (`omitempty`; 1 tipo en R4 y R4B, 4 en R5) en vez de dejar los números mal. Es el único cambio de los datos embebidos fuera de §2.6, y el único campo que se agregó a ese formato además de `Experimental`; comprobado contra `HEAD`: ninguna clave existente cambió.

**Nombres de las reglas.** `experimental` y `selection` como valor de `Conflict.Rule` chocaban con la regla 5 (`TestFHIRNamesOnlyInADR001`: `experimental` es un elemento de FHIR). Los valores son `selected`, `not-experimental`, `closest-base` y `unresolved`, etiquetas de la librería; sus literales y el del motivo están en la lista de formato del guardián.

**Selección.** `Selection` suma `Source` (el origen, que solo se copia a los diagnósticos: lo pedía el bajo B2 de la ronda 3); `Set.Selections()` devuelve un resultado por cada selección, sin deduplicar, ordenado por `(Type, URL, Source)`.

**Packages agregados a `scripts/packages.sha256`,** descargados de `packages.fhir.org` con el registro y verificados contra el `shasum` (SHA-1) que publica: `hl7.fhir.us.core` 6.1.0, `hl7.fhir.us.carin-bb` 2.0.0, `hl7.fhir.us.mcode` 4.0.0, y, para los casos que el plan pide y no listaba en §6: `hl7.fhir.cl.clcore` 1.9.4 y `hl7.fhir.au.core` 2.0.0 (diagnósticos de los CapabilityStatement publicados) y `hl7.fhir.uv.extensions.r5` 5.2.0 como la guía R5 (ya estaba en `hl7-packages.sha256`; trae `(CodeSystem, effective)` y `(ValueSet, effective)` sin resolver). El JSON de metadata del registro para US Core trae un carácter de control: `scripts/fetch-packages.sh` lo lee con `strict=False`.

### Code review, ronda 1 (04-11-2026, Codex; correcciones de Sonnet, verificadas por Opus)

Tres hallazgos medios, confirmados. Cada test nuevo se vio fallar antes de la corrección.

1. **`Set.Equal` ignoraba `abstract` y la resolución efectiva.** Dos conjuntos que solo diferían en un tipo abstracto o en una selección daban `Equal=true`. **Corrección:** `Equal` compara además los tipos concretos, los parámetros efectivos por tipo, los conflictos y las selecciones (comparación directa de estructuras ya construidas, sin recalcular). Test: `TestEqualComparesAbstractAndEffectiveResolution` (rojo: «sets differing only in Abstract/the selection must not be Equal»; verde después). `TestEmbeddedMatchesPackages` sigue verde: embebido y packages siguen siendo iguales.
2. **`Extractor.Unsupported()` compartía `URLs` y `ResourceTypes` con el mapa interno.** **Corrección:** `slices.Clone` de ambos. Test: `TestUnsupportedResultIsACopy` (R5, entrada `_filter`; rojo: «a caller mutation leaked into later calls»).
3. **`make check-packages` solo corría `TestEmbeddedMatchesPackages` en `./definitions/`:** los tests de conflictos con guías (US Core, CARIN BB, mCODE, diagnósticos) y el oráculo Python no corrían en ningún objetivo. **Corrección:** corre toda la suite de `./definitions/` con `SEARCHINDEX_PACKAGES`. Verificado inyectando `sys.exit("injected")` en `scripts/oracle_conflicts.py`: `make check-packages` falla en `TestConflictsMatchIndependentOracle` (exit 2); revertido.

**Mutaciones nuevas** (`scripts/mutations.py`, `TestEqualComparesAbstract` agregado a `ORACLES`): M33 (`Equal` sin la resolución efectiva), M34 (`Unsupported` comparte `URLs`), M35 (comparte `ResourceTypes`); las tres detectadas por el test nuevo. A2 se reancló (el código que ancla cambió). Corrida completa `MUTATION_FRESH=1 make mutations`: 411 mutaciones, 411 detectadas (A2 en su re-corrida); evidencia `docs/evidence/2026-11-04-0807-mutations.md` y `2026-11-04-0826-mutations.md`. Borrados los informes parciales `2026-11-03-1027` (M1 no compilaba) y `2026-11-04-0625` (2 filas).

**Verificación:** `make check`, `make check-packages` y `make check-hl7` en verde.


### Code review, ronda 2 (04-11-2026, Codex): converge

Sin hallazgos de severidad media o mayor. Codex verificó con mutaciones en una copia las tres correcciones de la ronda 1 (M33, M34 y M35 detectadas; un fallo inyectado en el oráculo Python hace fallar `TestConflictsMatchIndependentOracle`) y revisó lo que la ronda 1 no cubrió: determinismo (metamórficos y permutaciones de selecciones ambiguas), entradas vacías (sin packages es error; `Select` nil o vacío no cambia el resultado; tipo o URL desconocidos son diagnósticos), orden y copias de `Conflicts()`, regla 5, idioma y estilo (guardián, `go vet`, `gofmt`, `git diff --check`). Costo de `Set.Equal`: de 0,9 a 1,7 ms en R4 y de 0,8 a 2,1 ms en R5 por llamada; no es hallazgo porque `Equal` solo se usa en tests (`TestEmbeddedMatchesPackages`). `make check` en verde después de la ronda (Opus).
