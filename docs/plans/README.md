# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 20-10-2026

## Ahora

**Actualizado:** 20-10-2026, en la ronda 1 del code review del 001d.

- **Incremento activo:** **001d**, `gen` sin causas sistémicas de invalidez contra HL7. Plan: [001d-gen-valido.md](001d-gen-valido.md), rehecho el 19-10-2026 con las causas medidas en los veredictos del 001c-2 (§1.1).
- **Paso:** 001d-2 cerrado el 21-10-2026, sin commit. La ronda 3 del code review convergió. Evidencia: `docs/evidence/2026-10-21-0049.md`; mutaciones: `docs/evidence/2026-10-21-0004-mutations.md` (177 de 177).
- **Estado del árbol:** el 001d está en el commit local «Generate resources free of systemic HL7 invalidity causes (001d)», sin push.
- **Próximo paso concreto:** que el usuario decida el commit del 001d-2 y de las herramientas (caché de mutaciones). Después, elegir el siguiente incremento del backlog: R2 (poda de invariantes, con la migración a `go-fhir-mutator`), C6 con CodeSystem `not-present`, la semántica de prosa por recurso, o compartir las instancias generadas entre tests (el costo por mutación).
- **Pendiente menor del 001c-2:** en `judge_test.go`, el caso «no message or pat» lo rechaza la regla de anclaje. La ADR-004 no tiene una regla propia para exigir messageId o pattern.
- **Reglas acordadas en esta sesión** (también en la memoria):
  - a lo sumo **2 Java** a la vez;
  - todo lo que se le escribe al usuario va **en español**, incluida la descripción de los comandos;
  - el review y la ronda adversarial se hacen con dos modelos;
  - las sondas, sobre una muestra;
  - los scripts, probados con 2 o 3 archivos antes de lanzarlos.

## Decisiones pendientes del usuario

- Ninguna. El 20-10-2026 el usuario eligió el arreglo de raíz (`gen.TypeOf`) con una ronda 4 acotada, y `From` con la versión.

## Incrementos

| # | Tema | Estado | Plan |
| --- | --- | --- | --- |
| 001 | `Extract`: token, string, uri, reference | Cerrado (commit `988637d`) | [001](001-extract-token-string-uri-reference.md) |
| 001b | Generador de recursos de prueba | Cerrado con R3-1 a R3-3 abiertos, que pasan al 001b-2 (commit `832c68f`) | [001b](001b-generador-de-recursos.md) |
| 001b-2 | Oráculo de índice esperado | Cerrado (converge en la ronda 3; commit `a6ef4ad`) | [001b-2](001b-2-oraculo-de-indice-esperado.md) |
| 001c | Runner de HL7, caché de veredictos, veredicto por instancia | Cerrado (commit `91e00af`) | [001c](001c-validez-hl7.md) |
| 001c-2 | Un recurso por corrida del validador | Cerrado (commit `00e798e`) | [001c-2](001c-2-validacion-por-recurso.md) |
| 001d | Correcciones de `gen` por causa sistémica | Cerrado (converge en la ronda 4; commit local «Generate resources… (001d)») | [001d](001d-gen-valido.md) |
| 001d-2 | Perfiles de tipo y Attachment en `gen` | Cerrado (sin commit) | [001d-2](001d-2-invariantes-y-perfiles.md) |
| 001e | Cobertura validada por nodo | Por hacer | — |
| 001f | Diferencial con `server` sobre los generados | Por hacer | — |
| 002 | Fechas | Por hacer | — |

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
