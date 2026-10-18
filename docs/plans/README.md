# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 18-10-2026

## Ahora

- **Incremento activo:** ninguno. El 001c está cerrado (commit `91e00af`). La subida de fhirpath a v1.16.6 está hecha. Sigue el 001d.
- **Evidencia del cierre:** `docs/evidence/2026-10-18-1729.md` y `docs/evidence/2026-10-18-1729-mutations.md` (89/89).
- **Próximo paso concreto:**
  1. ~~El commit local del 001c~~: hecho, `91e00af`.
  2. ~~Subida de fhirpath a v1.16.6~~: hecha. `gene-identifier` pasó a `Unsupported` y `mothersMaidenName` R4B a advertencia sin entradas; no queda ningún `Object`. Evidencia: `docs/evidence/2026-10-18-1824.md` (6/6) y `-1824-mutations.md` (89/89). La pregunta de diseño de string sobre `Extension` quedó en el backlog.
  3. El 001d: corregir `gen` por causa sistémica, guiado por el reporte de `make check-hl7`. Primero: canonical en `example.org` (todas las instancias), `language` de R5 y `Resource.id` de R4: **decidido por el usuario (18-10-2026), opción 3**. Es la ADR-005 del catálogo de `gen`: `Resource.id` es de tipo `id` en las tres versiones (R4 `resource.html` §2.26.3; los packages de R4B y R5). El regex se lee del package, y un test muestra que en R4B y R5 la excepción no cambia nada. La inconsistencia del package R4 queda como observación para HL7, sin publicar.

## Decisiones pendientes del usuario

- Las anteriores siguen sin decisiones abiertas. La comparación de las filas «decisión ADR-001» contra HAPI va en la tajada 3: se tomó la recomendación, porque el usuario aprobó el plan sin elegir.

## Incrementos

| # | Tema | Estado | Plan |
| --- | --- | --- | --- |
| 001 | `Extract`: token, string, uri, reference | Cerrado (commit `988637d`) | [001](001-extract-token-string-uri-reference.md) |
| 001b | Generador de recursos de prueba | Cerrado con R3-1 a R3-3 abiertos, que pasan al 001b-2 (commit `832c68f`) | [001b](001b-generador-de-recursos.md) |
| 001b-2 | Oráculo de índice esperado | Cerrado (converge en la ronda 3; commit `a6ef4ad`) | [001b-2](001b-2-oraculo-de-indice-esperado.md) |
| 001c | Runner de HL7, caché de veredictos, veredicto por instancia | Cerrado (commit `91e00af`) | [001c](001c-validez-hl7.md) |
| 001d | Correcciones de `gen` por causa sistémica | Por hacer | — |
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
