# ADR-001 — Tipos de dato por tipo de parámetro de búsqueda

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación; el repo aún no tiene CI.
**Fecha:** 18-10-2026 · **Plan:** `docs/plans/001-extract-token-string-uri-reference.md` §2.3

## Contexto

La regla 5 de `NUCLEO.md` prohíbe escribir en el código nombres de tipos o elementos FHIR. La especificación no define en ninguna `StructureDefinition` qué tipos de dato admite cada tipo de `SearchParameter`, ni qué elementos de cada tipo aportan al índice. Lo define en prosa:
- R4 `search.html` §3.1.1.4.7 (`date`, desde el plan 002), §3.1.1.4.8 (`string`), §3.1.1.4.9 (`uri`), §3.1.1.4.10 (`token`), §3.1.1.4.12 (`reference`) y §3.1.1.4.13 (versiones);
- la matriz de tipos de R5, §3.2.1.11, para los tipos que R4 no menciona (`CodeableReference`).

## Decisión

La tabla del plan 001 §2.3 se programa en un único archivo, `adr001.go`. Es el único lugar del código de producción con nombres de tipos o elementos FHIR; incluye la normalización de `string`, `NormalizeString`.

**Fila `date` (plan 002):** `date`, `dateTime` e `instant` dan el intervalo de su precisión; `Period`, desde su `start` hasta su `end`; `Timing`, la envolvente de sus `event` y de `repeat.boundsPeriod`. Cualquier otro tipo (`string`, `Age`, `Range`) va a `Unsupported`. Cómo se lee cada valor está en la ADR-008.

**Filas `composite` y `special` (plan 004):**
- **`composite`** no tiene reglas propias: cada componente se lee con la fila del tipo de su `component.definition` (token, string, uri, reference, date, number o quantity). Un componente `special` o `composite` no tiene fila, y el composite entero va a `Unsupported`.
- **`special`:** solo `near`, por la ruta de elemento `Location.position` (R4 §3.1.1.4.21, R5 §3.2.1.5.15; la descripción de `Location-near` en las tres versiones). `latitude` y `longitude` se leen como decimales exactos, con su escala; `altitude` no entra. Cualquier otro valor, incluidos `contains` y `section-text` de R5, va a `Unsupported`. `str()` lee los elementos `string` de un tipo complejo con el tipo del modelo, no con el que infiere la forma del texto: «3999» es un string y no una fecha.

Los subtipos (`url` → `uri`, `code` → `string`) se reconocen con el modelo (`Model.IsSubtype`), y los hijos de tipo `string` de un tipo complejo salen del modelo (`ElementOrder` + `TypeOf`).

## Verificación

- `extractor_test.go`: un test por fila, en R4, R4B y R5. La fila `date`, en `date_test.go` y `TestDateParamTypesCovered` (ADR-008).
- `composite_special_test.go` (`near`) y `composite_*_test.go` (composites), con `TestSourceValues` para las coordenadas.
- `normalize_test.go` y `FuzzNormalizeString`.
- `make check-packages` (`TestOfficialExamples*`): dorado, cobertura y metamórficos sobre los ejemplos oficiales.
- `source_completeness_test.go` (`TestSourceCompleteness`): cada fuente que la especificación indexa tiene su valor, y cada valor sale de una fuente válida (plan 004 §8). `make check-server-diff` cuenta las diferencias con `server`, solo como información.
