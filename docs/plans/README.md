# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 23-10-2026

## Ahora

**Actualizado:** 25-10-2026, al cerrar el 003.

- **Incremento activo:** ninguno. El **003** (`number` y `quantity`) quedó cerrado el 25-10-2026, en su commit local, sin push (plan 003 §8). El usuario aprobó el plan [003](003-number-quantity.md) el 24-10-2026, con D1 a D3 (§4).
- **Estado del árbol:** el 001f está en el commit local `3f7b72f`, sin push. El 002 (002a y 002b) está en el commit local `a1762de` (24-10-2026, pedido por el usuario), sin push.
- **Cierre del 002a:**
  - tres rondas de review (plan §9);
  - evidencia en `docs/evidence/2026-10-22-1746.md`;
  - mutaciones sin caché, todas detectadas (`docs/evidence/2026-10-22-1638-mutations.md`);
  - pérdidas conocidas, con tests: golang/go#81583 (requisito de tzdata «fat», ADR-008) y gofhir/fhirpath#231.
- **Próximo paso concreto:** que el usuario publique el anexo B del plan 003 (texto listo; el clasificador bloqueó `gh issue create`); después, elegir el siguiente incremento de la carta §6. Evidencia del cierre: `docs/evidence/2026-10-25-1434.md` y `docs/evidence/2026-10-25-1250-mutations.md`.
  - **Paso 7 cerrado el 24-10-2026:** las mutaciones K1 a K35 (plan 003 §6) y todas las del repo sin caché quedaron detectadas (`docs/evidence/2026-10-24-1653-mutations.md`).
  - **Paso 6 cerrado el 24-10-2026,** con `make check` en verde y el diferencial sin diferencias sin explicar. El registro está en el plan 003, §5:
    - tipos, reglas, `BindingSystem` y `ucum/`;
    - el oráculo, la sustitución y el diferencial, con sus tests unitarios;
    - DESIGN §4, §5 y §7, y CLAUDE.md.
  - **Pendiente para el usuario:** el anexo B del plan 003, un borrador de issue para `gofhir/fhirpath` sobre `DecimalDigits`, sin publicar. gofhir/ucum#54 ya está publicado. Revisión previa y plan en el plan 003, §1 y §2; issue redactado para `gofhir/ucum` (anexo A). Historia del 002b (plan §11):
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
