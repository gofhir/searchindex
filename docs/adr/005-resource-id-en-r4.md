# ADR-005 — `Resource.id` con la gramática de `id` en R4

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 19-10-2026 · **Plan:** `docs/plans/001d-gen-valido.md`, C1 · **Decisión del usuario:** 18-10-2026

## Contexto

- R4 `resource.html` §2.26.3 declara `Resource.id` del tipo `id`.
- El package `hl7.fhir.r4.core#4.0.1` lo declara `http://hl7.org/fhirpath/System.String`, con la extensión `structuredefinition-fhir-type` = `string`. R4B y R5 la tienen en `id`.
- `gen` toma el tipo del package (regla 5), así que en R4 escribía un `string` de relleno, con espacios y acento. validator_cli lo rechaza con `Resource_RES_ID_Malformed_Chars`: 1.542 recursos de R4 en los veredictos del 001c-2.
- El regex de `id.value` (`[A-Za-z0-9\-\.]{1,64}`) es el mismo en las tres versiones, y lo cumplen 5.308 de los 5.309 ejemplos oficiales de R4.

## Decisión

- En la raíz del recurso (profundidad 0), el elemento cuyo nombre es la constante `keyID` del catálogo recibe un valor de la tabla del tipo `id`, en las tres versiones. En `build.go` no hay literal: se usa la constante.
- **Cambia el valor, no el tipo del nodo.** El nodo conserva el tipo que declara el package (`string` en R4). El oráculo calcula la expectativa con ese tipo, que es el que ven fhirpath y el extractor con el modelo de R4.
- En R4B y R5 no cambia ningún valor: el tipo declarado ya es `id`.

## Verificación

- `TestResourceIDHasTheIDGrammar` (`internal/gen`): todo `Resource.id` cumple el regex de `id.value` leído del package, y su nodo lleva el tipo declarado para `Resource.id`, en R4, R4B y R5.
- `TestFHIRNamesOnlyInCatalog`: sin literales nuevos fuera de `catalog.go`.
- Mutación `D20-c1-text-resource-id` en `make mutations`.
