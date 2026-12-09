# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 03-11-2026

## Ahora

**Actualizado:** 09-12-2026. **Incremento activo: 010, modelo de consulta y matcher en memoria (`searchindex/query`, D-3.1)** ([plan](010-consulta-y-matcher.md)). Decisiones del usuario: el 010 cubre los filtros sobre un recurso (las cadenas, `_has`, `_include`, `_sort`, la paginación y los compartimentos van al 011), y la terminología entra con una interfaz inyectada. **Paso actual:** plan v4 **aprobado** (09-12-2026, §6.5; D7 por versión, `near` al 011). Implementación de la etapa 010a con un subagente Sonnet, en la rama `feat/query-010`. **Próximo paso:** verificar la 010a (`make check`, dorado, mutaciones) y su code review con Codex.

**Actualizado:** 07-12-2026. **Incremento 009 (adopción de `gofhir/fhirpkg` v0.3.0, D-1.1b, primer paso de la tajada 3) cerrado y publicado**: PR #3, merge squash `ffa82db` en `main` con CI en verde (07-12-2026) ([plan](009-adopcion-de-fhirpkg.md) §6.8 a §6.10). El code review convergió en la ronda 3 con Codex: en la ronda 1 hubo un hallazgo alto y uno medio, y en la ronda 2 uno medio, todos corregidos. La copia profunda en los accesores tiene un costo por `Extract` que el usuario aceptó. `make check`, `check-packages` y `check-hl7` en verde, y las 482 mutaciones detectadas (`docs/evidence/2026-12-07-1736-mutations.md`). **Próximo paso:** el incremento 010 (el matcher en `searchindex/query`) y, más adelante, la tajada 3 de paitoserver, en su propia sesión. Pendientes de fhirpkg: el pico de RSS de `NewContext` y que el `Context` exponga sus packages (plan §6.10).

**Actualizado:** 17-11-2026. **Incremento 008 (`DateValue.Range`, el intervalo de un valor de fecha exportado) cerrado, sin commit** ([plan](008-intervalo-exportado.md) §5.4). El code review hizo 3 rondas con Codex, todas con hallazgos solo de cobertura de tests; la 3 no convergió y el usuario eligió corregir sin ronda 4. Mutaciones sin ninguna sin detectar y `make check` en verde. **Próximo:** el commit y la publicación cuando el usuario lo pida. Lo necesita `paitoserver` (plan 005, `_at`), que hoy compila con un `go.work` local.

**Actualizado:** 14-11-2026. **Incremento 007 (verificación de los ADR sin huecos) cerrado, sin commit** ([plan](007-verificacion-de-adr.md) §7.12, [issue #2](https://github.com/gofhir/searchindex/issues/2)). 3 rondas de Codex sin converger; el usuario eligió sacar `hl7` del inventario (§7.9); ronda 4 con Opus independiente por pedido del usuario: converge (§7.11). 485 mutaciones detectadas (`docs/evidence/2026-11-14-1914-mutations.md`). **Próximo:** commit si el usuario lo pide; luego la tajada 2 de paitoserver.

**Actualizado:** 04-11-2026. **Incremento 006 convergido en code review (ronda 2, Codex), sin commit** ([plan](006-colisiones-de-codigo.md) §8, [ADR-009](../adr/009-colisiones-de-codigo.md)). Ronda 1: tres medios corregidos (`Set.Equal` incompleto, `Unsupported()` compartía slices, `check-packages` no corría los tests con guías); 411 mutaciones detectadas (`docs/evidence/2026-11-04-0807-mutations.md` y `-0826`). `make check`, `check-packages` y `check-hl7` en verde. Desviación del plan: `Data.Abstract` (necesario para «tipos no abstractos» del plan; Codex lo dio por correcto), pendiente de confirmación del usuario. **Próximo paso:** commit cuando el usuario lo pida (cierra el issue #1) y comentario en el issue #1 con el SHA-256 oficial de US Core 6.1.0 (`ec096f29bc4ce8f04117dfc4ef82e7289c67a7e2188892e86288c45389d158d9`). Después se retoma el plan del perfil de índices en health-platform (`nucleo/modelo/plan-perfil-indices.md`, v2).

**Actualizado:** 01-11-2026. **Plan 005 (benchmark y adopción por el núcleo) cerrado, sin commit** ([plan](005-benchmark-adopcion.md) §12). Con él se cierra la tajada 0 de la carta. El diferencial con `server` se retiró: todo se compara con la especificación núcleo. Code review: ronda 1 con Codex (R1-1 a R1-4, corregidos) y ronda 2 con Opus por excepción del usuario (converge; bajos corregidos). Verificación final: `make check`, `make check-packages` y `make check-hl7` en verde; mutaciones, todas detectadas (`docs/evidence/2026-11-01-2130-mutations.md`); evidencia `docs/evidence/2026-11-01-2201.md`; revisión de adopción `docs/revision/2026-11-01-adopcion.md`. El 005 quedó en el commit `5d10864`. Después: `README.md` con `ExampleExtractor_Extract` (`example_test.go`, verificado por `make check`), sin commit. **Próximo paso:** el usuario elige entre publicar el repo (CI y ADR aceptados), la tajada 1a (`gofhir/fhirpkg`, repo nuevo) o el incremento de reference y token.

**Actualizado:** 01-11-2026. **Incremento activo: 005, benchmark y adopción por el núcleo** ([plan](005-benchmark-adopcion.md)). El 004 quedó en el commit `22c87e1`, sin push. Pasos 2 y 3 hechos: el plan (sin comparaciones con `server`, decisión del usuario), con cinco piezas (benchmarks, concurrencia de `Extract`, contrato de `LoadPackages`, guardián de la regla 5 y revisión de adopción). La ronda adversarial dejó P-1 a P-6, todos verificados (§8). **Próximo paso:** aprobación del usuario.


**Actualizado:** 01-11-2026. **Plan 004 (`composite` y `special`) cerrado, sin commit** (plan 004 §8.14). Tras la ronda 12 el usuario decidió cerrar. R12-1 (el oráculo no admitía segmentos vacíos en la base de una referencia absoluta) se corrigió con la mutación S19; R12-2 (recurso contenido en otro recurso) queda documentado en `TestSpecContainedInAnotherResourceIsUnknown`. Verificación final: `make check` y `make check-packages` en verde (`docs/evidence/2026-11-01-1419.md`); `make mutations` completo, las 356 detectadas (`docs/evidence/2026-11-01-1332-mutations.md`).

- **Siguiente incremento según la carta:** el 005, benchmark y adopción por el núcleo.
- **Incremento propio de reference y token (pendientes del 004):** R12-2 (contenido en otro recurso, ADR-002); `:text` de R5 sobre `Identifier.assigner.display` y `Reference.display`; HAPI como referencia externa de corrección (target aparte, máximo 2 JVM).
- **Próximo paso:** el usuario decide el commit del 004 y el siguiente incremento.

Lo que sigue es el historial del 004, de lo más nuevo a lo más viejo.

**Auditoría de tokens y referencias (01-11-2026, sin commit):** plan 004 §8.12. Tabla desde R4 §3.1.1.4.10 y §3.1.1.4.12, con 72 filas a mano (`TestSpecTokenTable`, `TestSpecReferenceTable`) en R4, R4B y R5. Cuatro reglas del oráculo cambiaron (R11-1, R11-2 y el `reference` de un CodeableReference, dos reglas); mutaciones S15 a S18; F33 y C91 reubicadas. Sin defectos de producción. Pendiente de decisión: `Identifier.assigner.display` en `:text` (solo R5).

**Actualizado:** 01-11-2026. **Plan 004 §8, fases 1 y 2 hechas, sin commit** (plan 004 §8.7 y §8.8). Fase 1: `source_completeness_test.go`, `source_values_test.go` y las mutaciones S1 a S11. Fase 2: se eliminaron los clasificadores del diferencial contra `server` y sus 68 tests (`diff_server*_test.go`: de 6.164 a 836 líneas); las reglas compartidas viven en `source_rules_test.go`, con sus casos a mano en `source_rules_unit_test.go`; `TestDiffAgainstServerExtractor` es informativo, con el dorado `testdata/server-diff.json` (cuenta y SHA-256 por versión, fuente, tipo y dirección; 10 s y 0,46 GB, antes 128 s y 0,79 GB); `scripts/mutations.py` pasó de 437 a 348 mutaciones, con R9-3 (`CACHE_VERSION` 2); DESIGN §5 y §7, `CLAUDE.md` y la fila de `searchindex` en `NUCLEO.md` §10 actualizados. **Pendiente:** `make mutations` completo sobre las 348 (varias horas con 1 worker), la ronda de review de Codex del §8.5 y el commit que pida el usuario; HAPI como referencia externa, en un incremento propio.


**Actualizado:** 26-10-2026, al empezar el 004.

- **Incremento activo:** **004** (`composite` y `special`), paso 5, tests primero ([004](004-composite-special.md)). El usuario pidió seguir mientras se resuelven gofhir/ucum#54 y gofhir/fhirpath#232. El **003** (`number` y `quantity`) quedó cerrado el 25-10-2026, en su commit local, sin push (plan 003 §8). El usuario aprobó el plan [003](003-number-quantity.md) el 24-10-2026, con D1 a D3 (§4).
- **Estado del árbol:** el 001f está en el commit local `3f7b72f`, sin push. El 002 (002a y 002b) está en el commit local `a1762de` (24-10-2026, pedido por el usuario), sin push.
- **Cierre del 002a:**
  - tres rondas de review (plan §9);
  - evidencia en `docs/evidence/2026-10-22-1746.md`;
  - mutaciones sin caché, todas detectadas (`docs/evidence/2026-10-22-1638-mutations.md`);
  - pérdidas conocidas, con tests: golang/go#81583 (requisito de tzdata «fat», ADR-008) y gofhir/fhirpath#231.
- **Próximo paso concreto:** 004, pasos 5 y 6 en curso (26-10-2026), con el plan aprobado con D1 a D3 (plan 004 §4) y la evaluación de componentes con `%foco.select(...)` (decisión del usuario, plan 004 §4).
  - **Hecho:** `SearchParameter.Version`, `AllSearchParameters` y canonicals con `|version` (`definitions`, datos regenerados); `Composite`, `Value` y `Coordinates` en `index.go`; `composite.go` (revisión en `New`, extracción por elemento, atómica); `near` en la ADR-001; casos a mano (`composite_special_test.go`); el oráculo de los generados (`generated_composite_test.go`, con `(E)[i].select(...)`); el alcance en los ejemplos (`composite_reach_test.go`, con los motivos); dorados regenerados; gaps de `section-text` y `contains`. `make check` y `make check-packages` en verde.
  - **Hecho también (26-10-2026):**
    - el diferencial de composites y `near` contra `server`, con `serverdump` (`ExpressionRoot` y coordenadas), las clases verificadas y sus casos a mano (`TestDiffCompositeClasses`); `make check-server-diff` está en verde y el dorado de clases al día;
    - los metamórficos (`TestCompositeMetamorphic`);
    - el registro en el plan 004, §5, con los hallazgos: el índice de `server` que cuenta resultados, confirmado; la unión que deduplica decimales de distinta precisión, para el anexo de HL7; el límite de colección en la navegación de fhirpath.
  - **Paso 8, code review (26-10-2026):** la ronda 1 (Codex y Fable) dejó cuatro hallazgos medios confirmados, R1-1 a R1-4, y cuatro bajos (plan 004 §6.1). Están corregidos (§6.3): evaluación directa en el diferencial y en el alcance, y oráculo controlado por las hojas de `gen` (R1-4, decisión del usuario). `make check`, `make check-packages` y el diferencial están en verde.
  - **Mutaciones completas tras la ronda 1:** todas detectadas (`docs/evidence/2026-10-26-2321-mutations.md`; E3, Y5 y T19 adaptadas en `docs/evidence/2026-10-27-0145-mutations.md`).
  - **Ronda 2 (27-10-2026):** Codex dejó R2-1 a R2-3 (medios) y Fable un medio, el mismo que R2-1, más cuatro bajos. Todos están confirmados y corregidos (plan 004 §6.4), y `make check` pasa.
  - **Mutaciones tras la ronda 2:** todas detectadas, después del caso de los elementos gemelos para C44 y C52 (plan 004 §6.4).
  - **Ronda 3 (27-10-2026): no converge.** Codex dejó tres medios y Fable ninguno (plan 004 §6.5). Todos son de los clasificadores, del lector directo y del oráculo, no de producción. Por el tope de 3 rondas se consultó al usuario, que el 27-10-2026 aprobó rediseñar la verificación de composites (plan 004 §7): la relación de composición exacta en vez de la lectura directa, un diferencial que solo explica las filas de `server`, y la unión de FHIRPath en el oráculo. Producción no cambia. La ronda adversarial del §7 (§7.7) dejó un hallazgo alto (P7-1) y cuatro medios (P7-2 a P7-5), todos aceptados. El usuario aprobó el §7 ajustado (27-10-2026). **Implementado** (§7.8): `make check`, `make check-packages` y `make check-server-diff` en verde, con el dorado de clases sin cambios. fhirpath compara como texto los hijos de fecha de un objeto: issue redactado en el anexo C, sin publicar. Primera corrida de mutaciones (`docs/evidence/2026-10-27-1009-mutations.md`): cinco sin detectar. C59, C62, C70 y C72 quedaron desfasadas con el refactor (no aplicaban o no compilaban) y se actualizaron; C32 (índice sin contigüidad) la enmascaraba la comprobación de valores de P7-5, y se agregó el caso «a gap with values of the results», que la detecta. Segunda corrida completa: todas detectadas (`docs/evidence/2026-10-27-2305-mutations.md`). **Ronda 4 (28-10-2026): no converge** (plan 004 §7.9). Codex dejó dos medios, R4-1 y R4-2, de la evidencia de raíces del diferencial; Fable dejó uno, R4-3: una pérdida conocida se clasificaba como bug de server. Los tres están corregidos, con `make check` y `make check-server-diff` en verde; el dorado de clases solo movió cuentas a las pérdidas conocidas. Los issues de fhirpath se publicaron el 28-10-2026: anexo C como #240, y anexo A como #241, #242 y #243. El anexo B (HL7) queda sin publicar, por decisión del usuario. Mutaciones completas: 418, todas detectadas (`docs/evidence/2026-10-28-0410-mutations.md`). Los motivos y comentarios citan ahora #240, #241 y #242. **Ronda 5 (28-10-2026): no converge** (plan 004 §7.10). R5-1: el clasificador acepta las dos numeraciones de `server`, pero `server` ejecuta una sola. R5-2: la pérdida conocida no exige la correlación de `server`. Los dos son medios. El usuario aprobó la corrección y está implementada (§7.10): `make check` y `make check-server-diff` en verde, con el dorado de clases sin cambios. Mutaciones completas: 420, todas detectadas (`docs/evidence/2026-10-28-1602-mutations.md`). **Ronda 6 (28-10-2026): no converge** (plan 004 §7.11). Codex dejó R6-1: la base de las raíces sale de las filas que se validan. Fable dejó R6-2 (`shiftedIndex` rechaza filas reales) y R6-3 (la clase simple «per-element» usa el patrón y no `raw.perElement`). Los tres son medios y están confirmados con sondas. El usuario cuestionó el rumbo: el clasificador estaba copiando los vicios de `server`. Se propone el rediseño del §7.12, que clasifica contra la especificación y no contra un modelo del mecanismo de `server`; reemplaza la corrección del §7.11. Ronda adversarial del §7.12 (§7.12.1): un hallazgo alto (P12-1: la pérdida conocida se cumplía por vacuidad) y cinco medios, todos confirmados con sondas y aceptados. El usuario aprobó el §7.12 ajustado (28-10-2026), y está implementado (§7.12.2): en el repo no queda ninguna función de `server`; `make check` y el diferencial están en verde, sin diferencias sin explicar; el dorado de clases se regeneró y se revisó. La primera corrida completa de mutaciones dejó 7 sin detectar; están corregidas o retiradas por equivalentes (§7.12.2). La segunda corrida dejó las 417 detectadas (`docs/evidence/2026-10-29-0250-mutations.md`). La ronda 7 (29-10-2026) no convergió: hubo tres hallazgos medios, todos confirmados y corregidos (§7.13). La completitud pasó a ser por fuente, y con ella apareció un defecto de producción, corregido: los elementos `string` con forma de fecha (`adr001.go`, `GetCollectionWithType`). La clase de campos omitidos ya no es un modelo de `server`. Las mutaciones completas dejaron las 422 detectadas (`docs/evidence/2026-10-29-1152-mutations.md`). La ronda 8 no convergió: los dos revisores encontraron los mismos dos huecos medios de la completitud por fuente (`Identifier.type.text` y el elemento de tipo Resource), y Fable uno bajo (`_id`). Están confirmados y corregidos (§7.14). La primera corrida completa con 1 worker se cortó (30-10-2026, sin memoria, a las 142 mutaciones), y esa corrida perdió la caché; desde entonces, `scripts/mutations.py` guarda la caché después de cada mutación juzgada. La corrida siguiente (`docs/evidence/2026-10-30-2234-mutations.md`) detectó 425 de 426; C89 no aplicaba, porque la ronda 8 movió su ancla, y se reancló (detectada a mano por `TestDiffSourceCompleteness`). Además, la clave de la caché incluía los archivos ocultos: un `.DS_Store` reescrito por Finder la invalidaba entera. Ahora se excluyen, porque Go no los compila ni los embebe. Mutaciones completas: 426, todas detectadas (`docs/evidence/2026-10-31-0701-mutations.md`). **Ronda 9 (01-11-2026), solo con Codex: no converge** (plan 004 §7.15). Quedaron tres hallazgos medios, confirmados con sondas: R9-1 (`sameValues`, emparejamiento voraz y ambiguo), R9-2 (`typedRaw` pierde el tipo, y un `Unsupported` excusa un string con el mismo texto) y R9-3 (la clave de la caché de mutaciones no incluye el `testdata` de los subpaquetes). Es el tope de 3 rondas sobre el §7.12. El usuario decidió (01-11-2026) que la especificación sea la referencia de corrección y `server` una referencia informativa: plan 004 §8. La completitud por fuente pasa a un oráculo propio, el diferencial queda como reporte de cuentas sin clasificadores, R9-3 se corrige y la carta §10 se actualiza. Ronda adversarial del §8 (§8.6): tres medios confirmados y aceptados (P8-1 oráculo de ida y vuelta, P8-2 sin autojustificación por advertencias ni `Unsupported`, P8-3 trasladar las comprobaciones de valores de los clasificadores antes de eliminarlos). El usuario aprobó el §8 ajustado (01-11-2026). Fases 1 y 2 del §8 hechas y verificadas (§8.7, §8.8): `make check`, los oráculos con packages y `make check-server-diff` en verde; 348 mutaciones. `scripts/mutations.py` corre primero los oráculos que detectaron cada mutación la última vez (`-failfast`) y solo si ninguno falla, todos: de unos 96 s a 4-13 s por mutación. Mutaciones completas: 348, todas detectadas, en 29 minutos (`docs/evidence/2026-11-01-1136-mutations.md`; §8.9). **Ronda 10 (01-11-2026, Codex)** (plan 004 §8.10): dos hallazgos medios del oráculo de referencias, ambos corregidos con test en R4, R4B y R5 (R10-1: la lectura de un primitivo depende de su tipo, canonical o literal; R10-2: un Identifier sin system ni value no exige referencia). Tres mutaciones nuevas (S12 a S14), verificadas a mano; falta una corrida completa de `make mutations`. Rondas 10 a 12 sobre el §8 (§8.10 a §8.13), solo con Codex: la 12, que es el tope, no converge. R12-1 es un defecto del lector del oráculo (segmentos vacíos en la base). R12-2: en la forma relativa `Organization/o1#gp1`, producción guarda la fila sin tipo ni id; es una decisión de ADR-002. **Próximo paso:** decisión del usuario (tope de rondas): cerrar el 004 corrigiendo R12-1 y llevando R12-2 y el `:text` de R5 a un incremento de reference y token, o hacer otra ronda.
  - **Paso 7 cerrado el 24-10-2026:** las mutaciones K1 a K35 (plan 003 §6) y todas las del repo sin caché quedaron detectadas (`docs/evidence/2026-10-24-1653-mutations.md`).
  - **Paso 6 cerrado el 24-10-2026,** con `make check` en verde y el diferencial sin diferencias sin explicar. El registro está en el plan 003, §5:
    - tipos, reglas, `BindingSystem` y `ucum/`;
    - el oráculo, la sustitución y el diferencial, con sus tests unitarios;
    - DESIGN §4, §5 y §7, y CLAUDE.md.
  - **Pendiente para el usuario:** el siguiente incremento. Del 003 se publicaron gofhir/ucum#54 y gofhir/fhirpath#232 (anexo B, `DecimalDigits`). Revisión previa y plan en el plan 003, §1 y §2; issue redactado para `gofhir/ucum` (anexo A). Historia del 002b (plan §11):
  - **Hecho:** `compareDates` con sus casos a mano y `serverdump` con fechas y con la expresión que evaluó `server`. `make check-server-diff` no deja diferencias `date` sin explicar, y el dorado de clases está al día. Hay cuatro clases nuevas, salidas de la corrida (plan §11.7).
  - **Hecho también:** el oráculo ampliado y la sustitución por estratos, `TestDateFormSubstitution` (plan §11.8).
  - **Hecho también:** la muestra de HL7 de la tabla de formas (`TestHL7DateForms`, plan §11.9). Coincide con lo esperado.
  - **Decidido por el usuario el 22-10-2026 (plan §11.9):**
    - H1: seguir descartando el Period invertido; se corrigieron la ADR-008 y `adr001.go`, y se agregaron casos;
    - H2: documentar la fracción de más de 9 dígitos en R5.
  - **Hecho también:** las mutaciones B1 a B21 y la corrida completa, todas detectadas (plan §11.10).
  - **Hecho también:** la ronda 1 del code review (plan §11.11): todos los hallazgos se corrigieron o quedaron documentados, con las mutaciones B22 a B29.
  - **Hecho también:** `make hl7` con el par nuevo y las mutaciones completas, todas detectadas (`docs/evidence/2026-10-22-2303-mutations.md`).
  - **Hecho también:** la ronda 2 (plan §11.12). Codex no dejó hallazgos; Fable dejó R2-1 (medio), corregido con la prueba por valor de la clase string sin tocar producción, y dos bajos.
  - **Hecho también:** las mutaciones completas, todas detectadas (`docs/evidence/2026-10-23-0222-mutations.md`).
  - **Hecho también:** la ronda 3 converge (plan §11.13): ningún hallazgo de severidad media o mayor.
  - **Cerrado el 23-10-2026, sin commit** (plan §11.14): evidencia en `docs/evidence/2026-10-23-0345.md`; mutaciones sin caché en `docs/evidence/2026-10-23-0350-mutations.md`, todas detectadas.
- **Pendiente menor del 001c-2:** en `judge_test.go`, el caso «no message or pat» lo rechaza la regla de anclaje. La ADR-004 no tiene una regla propia para exigir messageId o pattern.
- **Reglas acordadas** (también en la memoria):
  - a lo sumo **2 Java** a la vez;
  - todo lo que se le escribe al usuario va **en español**, incluida la descripción de los comandos;
  - el review y la ronda adversarial se hacen con dos modelos;
  - las sondas, sobre una muestra;
  - los scripts, probados con 2 o 3 archivos antes de lanzarlos;
  - no editar el código mientras corren las mutaciones: `scripts/mutations.py` copia el repo en cada una.

## Decisiones pendientes del usuario

- El 22-10-2026 el usuario dejó golang/go#81583 como pérdida conocida, con la tzdata «fat» como requisito de despliegue (ADR-008), y aprobó publicar gofhir/fhirpath#231.

## Incrementos

| # | Tema | Estado | Plan |
| --- | --- | --- | --- |
| 001 | `Extract`: token, string, uri, reference | Cerrado (commit `988637d`) | [001](001-extract-token-string-uri-reference.md) |
| 001b | Generador de recursos de prueba | Cerrado con R3-1 a R3-3 abiertos, que pasan al 001b-2 (commit `832c68f`) | [001b](001b-generador-de-recursos.md) |
| 001b-2 | Oráculo de índice esperado | Cerrado (converge en la ronda 3; commit `a6ef4ad`) | [001b-2](001b-2-oraculo-de-indice-esperado.md) |
| 001c | Runner de HL7, caché de veredictos, veredicto por instancia | Cerrado (commit `91e00af`) | [001c](001c-validez-hl7.md) |
| 001c-2 | Un recurso por corrida del validador | Cerrado (commit `00e798e`) | [001c-2](001c-2-validacion-por-recurso.md) |
| 001d | Correcciones de `gen` por causa sistémica | Cerrado (converge en la ronda 4; commit local «Generate resources… (001d)») | [001d](001d-gen-valido.md) |
| 001d-2 | Perfiles de tipo y Attachment en `gen` | Cerrado (commit local «Build profiled types…») | [001d-2](001d-2-invariantes-y-perfiles.md) |
| 001e | Cobertura validada por nodo | Por hacer | — |
| 001f | Diferencial con `server` sobre los generados | Cerrado sin commit (5 rondas; el usuario decidió cerrar tras la 5) | [001f](001f-diferencial-sobre-generados.md) |
| 002 | Fechas | Cerrado: 002a (3 rondas) y 002b (converge en la ronda 3); commit local `a1762de` | [002](002-fechas.md) |
| 003 | `number` y `quantity` | Cerrado, commit local | [003](003-number-quantity.md) |
| 004 | `composite` y `special` | Paso 8, ronda 1 corregida | [004](004-composite-special.md) |

## Herramientas (20-10-2026)

- **`make mutations` incremental.** Cada mutación tiene una clave: la mutación, los oráculos, el ambiente (Go, `go.mod` y `go.sum`, packages fijados, `testdata/`) y los paquetes del módulo que compilan sus tests. Una detección con la misma clave se reutiliza; lo no detectado se juzga siempre. El reporte marca cada fila con «now» o «reused». Se probó en cuatro casos con D61, D63, D64 y E1:
  - sin cambios, reutiliza todo, en 49 s;
  - cambiando solo un documento, también reutiliza todo;
  - cambiando `internal/hl7`, juzga las cuatro de nuevo.
- **El límite:** casi toda mutación corre oráculos del paquete raíz, que compila `gen` y `hl7`. Por eso un cambio de código vuelve a juzgar casi todas, y el ahorro llega solo en las rondas que no tocan código.
- **El cierre de un incremento corre `MUTATION_FRESH=1`.**
- **Workers:** con 18 mutaciones desde cero, 367 s con 3 y 329 s con 6. Con 6, cada mutación tarda casi el doble, así que no escala, y queda 3.
- **Pendiente:** el costo por mutación (~60 s) está en los oráculos del paquete raíz, que regeneran las instancias por separado.

## Evidencia

`docs/evidence/`: el reporte más reciente de `make evidence` y de `make mutations`, por fecha y hora.

## Pendientes fuera de este repo

- `validator_cli` 6.10.2 y 7.0.2 abortan la corrida con dos entradas: un Error en `fetchResourceVersions` y un NPE «errList is null». El issue está redactado en el anexo A del plan del 001c; **por decisión del usuario no se publica**.

- `gofhir/fhirpath#214`: cerrado en v1.16.6. `searchindex` ya lo usa.
- `go-fhir-mutator`: sus tests fallan solo por los cambios del usuario sin commit; con ellos, la grabación de HL7 quedó desactualizada. Con Go 1.27.2, en `HEAD` pasan.
- **El usuario debe revocar el token de GitHub en texto plano de `~/.claude/settings.json`.**
