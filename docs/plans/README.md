# Punto de reanudación — gofhir/searchindex

Se actualiza al terminar cada paso (carta `NUCLEO.md` §10). **Leer primero al reanudar.**

**Actualizado:** 20-10-2026

## Ahora

**Actualizado:** 20-10-2026, en la ronda 1 del code review del 001d.

- **Incremento activo:** **001d**, `gen` sin causas sistémicas de invalidez contra HL7. Plan: [001d-gen-valido.md](001d-gen-valido.md), rehecho el 19-10-2026 con las causas medidas en los veredictos del 001c-2 (§1.1).
- **Paso:** 001d cerrado el 20-10-2026 (commit local, sin push). Siguiente incremento: 001d-2, por planificar (paso 1, revisión previa).
- **Estado del árbol:** el 001d está en el commit local «Generate resources free of systemic HL7 invalidity causes (001d)», sin push.
- **Próximo paso concreto:** el usuario decide sobre los borradores de issues del plan 001d (anexo A, 1 a 6) y la limpieza de las copias de review. Después, el plan del 001d-2 con la skill `fhir-incremento`.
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
| 001d-2 | Reglas propias de cada tipo o recurso (Attachment, SimpleQuantity, invariantes FHIRPath, StructureDefinition y StructureMap, semántica por recurso), más C6 con CodeSystem `not-present` | Por hacer | — |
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
