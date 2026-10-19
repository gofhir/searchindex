# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 19-10-2026

## Ahora

**Actualizado:** 19-10-2026, al cerrar el 001c-2.

- **Incremento activo:** **001c-2**, cada recurso se valida en su propia corrida. Plan: [001c-2-validacion-por-recurso.md](001c-2-validacion-por-recurso.md). Registro completo en su §5.
- **Paso:** 9, cerrado el 19-10-2026. El code review converge en la ronda final, que el usuario pidió por encima del tope de 3. El registro de las cuatro rondas está en el plan §5. Evidencia: `docs/evidence/2026-10-19-1514.md`; el último `make mutations` completo, `2026-10-19-1454-mutations.md`, dio 103 de 103.
- **Estado del árbol:** sin commit. Los cambios del 001c-2 están en el árbol de trabajo (`git status`). Los veredictos de `testdata/hl7/` ya se regeneraron con una corrida por recurso: `make hl7` en verde.
- **Reportes intermedios de mutaciones** (`0448`, `0528`, `1132`, `1305`, `1458`): son pasos de las rondas y los cita el plan §5. El que vale para el cierre es `1454`.
- **Próximo paso concreto:**
  1. Pedirle al usuario el commit local del 001c-2. Sin commit hasta que lo pida.
  2. Pendiente menor que dejó el review (Fable 4 de la ronda final): en `judge_test.go`, el caso «no message or pat» lo rechaza la regla de anclaje. Falta una regla propia de la ADR-004.
  3. Después, **retomar el 001d** (plan `001d-gen-valido.md`, en pausa). El plan se rehace con su §6, la ronda adversarial con Codex y Fable:
     - sin C6;
     - códigos de gramática tomados de los ValueSet del package;
     - terminología `hl7.terminology#7.4.0` por encima del core, en las tres versiones;
     - procedencia y versiones en `gen.Load`;
     - el oráculo con displays ambiguos;
     - las causas sistémicas que faltaban.

     Dato del 001c-2: los errores de R5 vienen del `Resource.language` de relleno, no del defecto del validador.
- **Reglas acordadas en esta sesión** (también en la memoria):
  - a lo sumo **2 Java** a la vez;
  - todo lo que se le escribe al usuario va **en español**, incluida la descripción de los comandos;
  - el review y la ronda adversarial se hacen con dos modelos;
  - las sondas, sobre una muestra;
  - los scripts, probados con 2 o 3 archivos antes de lanzarlos.

## Decisiones pendientes del usuario

- Las anteriores siguen sin decisiones abiertas. La comparación de las filas «decisión ADR-001» contra HAPI va en la tajada 3: se tomó la recomendación, porque el usuario aprobó el plan sin elegir.

## Incrementos

| # | Tema | Estado | Plan |
| --- | --- | --- | --- |
| 001 | `Extract`: token, string, uri, reference | Cerrado (commit `988637d`) | [001](001-extract-token-string-uri-reference.md) |
| 001b | Generador de recursos de prueba | Cerrado con R3-1 a R3-3 abiertos, que pasan al 001b-2 (commit `832c68f`) | [001b](001b-generador-de-recursos.md) |
| 001b-2 | Oráculo de índice esperado | Cerrado (converge en la ronda 3; commit `a6ef4ad`) | [001b-2](001b-2-oraculo-de-indice-esperado.md) |
| 001c | Runner de HL7, caché de veredictos, veredicto por instancia | Cerrado (commit `91e00af`) | [001c](001c-validez-hl7.md) |
| 001c-2 | Un recurso por corrida del validador | Cerrado, sin commit | [001c-2](001c-2-validacion-por-recurso.md) |
| 001d | Correcciones de `gen` por causa sistémica | En pausa: plan por rehacer | [001d](001d-gen-valido.md) |
| 001e | Cobertura validada por nodo | Por hacer | — |
| 001f | Diferencial con `server` sobre los generados | Por hacer | — |
| 002 | Fechas | Por hacer | — |

## Evidencia

`docs/evidence/`: el reporte más reciente de `make evidence` y de `make mutations`, por fecha y hora.

## Pendientes fuera de este repo

- `validator_cli` 6.10.2 y 7.0.2 abortan la corrida con dos entradas: un Error en `fetchResourceVersions` y un NPE «errList is null». El issue está redactado en el anexo A del plan del 001c; **por decisión del usuario no se publica**.

- `gofhir/fhirpath#214`: cerrado en v1.16.6. `searchindex` ya lo usa.
- `go-fhir-mutator`: sus tests fallan solo por los cambios del usuario sin commit; con ellos, la grabación de HL7 quedó desactualizada. Con Go 1.27.2, en `HEAD` pasan.
- **El usuario debe revocar el token de GitHub en texto plano de `~/.claude/settings.json`.**
