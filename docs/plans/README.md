# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 18-10-2026

## Ahora

- **Incremento activo:** ninguno. El 001c está cerrado; falta el commit local, que tiene que pedir el usuario.
- **Evidencia del cierre:** `docs/evidence/2026-10-18-1729.md` y `docs/evidence/2026-10-18-1729-mutations.md` (89/89).
- **Próximo paso concreto:**
  1. El commit local del 001c, si el usuario lo pide.
  2. Subir fhirpath a v1.16.6 como paso aparte, con su commit. Cierra #214 y trae #219, #218 y #225. Cambia los dorados del 001b-2, el test de la pérdida conocida de #214 y los motivos de `expected-gaps.json`. Medir el antes y el después y clasificar cada diferencia.
  3. El 001d: corregir `gen` por causa sistémica, guiado por el reporte de `make check-hl7`. Primero: canonical en `example.org` (todas las instancias), `language` de R5 y la decisión del usuario sobre `Resource.id` de R4.

## Decisiones pendientes del usuario

- **R4 `Resource.id`:** el package lo declara `string` y el validador exige `id`. Decidir en el 001d entre dejarlo como pérdida conocida o hacer una ADR.
- Las anteriores siguen sin decisiones abiertas. La comparación de las filas «decisión ADR-001» contra HAPI va en la tajada 3: se tomó la recomendación, porque el usuario aprobó el plan sin elegir.

## Incrementos

| # | Tema | Estado | Plan |
| --- | --- | --- | --- |
| 001 | `Extract`: token, string, uri, reference | Cerrado (commit `988637d`) | [001](001-extract-token-string-uri-reference.md) |
| 001b | Generador de recursos de prueba | Cerrado con R3-1 a R3-3 abiertos, que pasan al 001b-2 (commit `832c68f`) | [001b](001b-generador-de-recursos.md) |
| 001b-2 | Oráculo de índice esperado | Cerrado (converge en la ronda 3; commit `a6ef4ad`) | [001b-2](001b-2-oraculo-de-indice-esperado.md) |
| 001c | Runner de HL7, caché de veredictos, veredicto por instancia | Cerrado; falta el commit | [001c](001c-validez-hl7.md) |
| 001d | Correcciones de `gen` por causa sistémica | Por hacer | — |
| 001e | Cobertura validada por nodo | Por hacer | — |
| 001f | Diferencial con `server` sobre los generados | Por hacer | — |
| 002 | Fechas | Por hacer | — |

## Evidencia

`docs/evidence/`: el reporte más reciente de `make evidence` y de `make mutations`, por fecha y hora.

## Pendientes fuera de este repo

- `validator_cli` 6.10.2 y 7.0.2 abortan la corrida con dos entradas: un Error en `fetchResourceVersions` y un NPE «errList is null». El issue está redactado en el anexo A del plan del 001c; **por decisión del usuario no se publica**.

- `gofhir/fhirpath#214`: **cerrado en v1.16.6** (18-10-2026). Subirlo después del 001c (ver arriba).
- `go-fhir-mutator`: sus tests fallan solo por los cambios del usuario sin commit; con ellos, la grabación de HL7 quedó desactualizada. Con Go 1.27.2, en `HEAD` pasan.
- **El usuario debe revocar el token de GitHub en texto plano de `~/.claude/settings.json`.**
