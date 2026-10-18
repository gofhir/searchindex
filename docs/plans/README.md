# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 18-10-2026

## Ahora

- **Incremento activo:** 001c, validez contra HL7. Plan: [001c-validez-hl7.md](001c-validez-hl7.md). El 001b-2 está cerrado, pero su commit local sigue pendiente de la confirmación del usuario.
- **Paso:** 1, revisión previa. La medición está hecha: 100 % de inválidas, por causas sistémicas de `gen` (plan §1.2).
- **Próximo paso concreto:**
  1. Terminar la reducción de los dos crashes de `validator_cli` (sonda en el scratchpad, `c001c/repro/`) y redactar el issue.
  2. Escribir el plan (§2): reparar las causas sistémicas en `gen`, más una cobertura validada por nodo para la cola de invariantes. Después, ronda adversarial y aprobación del usuario.

## Decisiones pendientes del usuario

- Ninguna abierta. La comparación de las filas «decisión ADR-001» contra HAPI va en la tajada 3: se tomó la recomendación, porque el usuario aprobó el plan sin elegir.

## Incrementos

| # | Tema | Estado | Plan |
| --- | --- | --- | --- |
| 001 | `Extract`: token, string, uri, reference | Cerrado (commit `988637d`) | [001](001-extract-token-string-uri-reference.md) |
| 001b | Generador de recursos de prueba | Cerrado con R3-1 a R3-3 abiertos, que pasan al 001b-2 (commit `832c68f`) | [001b](001b-generador-de-recursos.md) |
| 001b-2 | Oráculo de índice esperado | Cerrado (converge en la ronda 3); falta el commit local | [001b-2](001b-2-oraculo-de-indice-esperado.md) |
| 001c | Validez contra HL7, cobertura validada, diferencial sobre los generados | Paso 1 | [001c](001c-validez-hl7.md) |
| 002 | Fechas | Por hacer | — |

## Evidencia

`docs/evidence/`: el reporte más reciente de `make evidence` y de `make mutations`, por fecha y hora.

## Pendientes fuera de este repo

- `gofhir/fhirpath#214`: `extension(url)` sin el tipo `Extension`. Reportado; el usuario lo está resolviendo (18-10-2026). Al salir la versión: subirla y regenerar los dorados.
- `go-fhir-mutator`: sus tests fallan solo por los cambios del usuario sin commit; con ellos, la grabación de HL7 quedó desactualizada. Con Go 1.27.2, en `HEAD` pasan.
- **El usuario debe revocar el token de GitHub en texto plano de `~/.claude/settings.json`.**
