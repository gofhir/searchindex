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

**Texto para `:text` de R5 y clases de advertencia (plan 010, D2):**
- **`Reference.display`.** La entrada de una referencia guarda `Reference.display` (`Reference.Display`), que `:text` busca (R5 §3.2.1.5.5.13, TU). Una referencia con solo `display` pasa a producir una entrada, con `ReferenceKind` `display`: no casa con ninguna forma de id ni de URL, y `Reference.type` no la completa. Antes era un valor sin entradas.
- **`Identifier.assigner.display`.** El token de un Identifier guarda `Identifier.assigner.display` (`Token.AssignerDisplay`), que `:text` también busca (R5 §3.2.1.5.5.13). Un Identifier con solo `assigner.display` pasa a producir un token sin sistema ni código.
- Los dos se extraen en las tres versiones, porque el índice es el mismo; solo los usa `:text` de R5.
- **`Warning.Kind`.** Cada advertencia lleva una clase, y quien consulta decide por ella y nunca por el texto de `Reason`: `no-value` (un elemento presente sin valor, como el que solo trae `data-absent-reason`: una ausencia conocida), `incomplete` (un error de evaluación, o un valor que no se pudo leer y se perdió, también cuando la entrada se armó con el resto) y `note` (el valor está completo, como la fecha sin zona que conserva su intervalo). Las razones que mezclaban causas se separan: `SampledData` sin valores (`no-value`) contra con datos o factor que no son decimales (`incomplete`), y un Range sin ningún límite con valor (`no-value`) contra uno con un valor ilegible (la razón de ese límite, `incomplete`).

**Fila `token` y el tipo `string` (plan 010, ronda 1 de la 010b):** «If the underlying data type is `string` then the search is not case sensitive» (R4 §3.1.1.4.10, R5 §3.2.1.5.13). El matcher compara el código de un token sin distinguir mayúsculas solo cuando `Token.Kind` es exactamente `string` (`TokenCaseInsensitive`, el único lugar con ese nombre); `code`, `id`, `markdown` y los demás subtipos de string tienen su propia semántica y siguen comparándose de forma exacta. El sistema siempre se compara exacto.

**Fila `token`, `:in`/`:not-in` y la forma con `|` (plan 010, rondas 2 y 3 de la 010b):** R5 §3.2.1.5.5.7 y §3.2.1.5.5.11: «only tokens targeting value sets are allowed (e.g., a boolean token parameter target is not allowed)»; boolean es solo el ejemplo. De los tipos de la tabla de tokens (R5 §3.2.1.5.13: Coding, CodeableConcept, Identifier, ContactPoint, code, boolean, id, uri, string) apuntan a un value set Coding, CodeableConcept y code (y CodeableReference, que indexa su `concept`); `Match` rechaza `:in` y `:not-in` en R5 cuando una entrada tiene otro `Token.Kind` (`TokenTargetsValueSet`, el único lugar con esos nombres); R4 y R4B no lo restringen. Además, R4 §3.1.1.4.10: «For token parameters on elements of type ContactPoint, uri, or boolean, the presence of the pipe symbol SHALL NOT be used - only the [parameter]=[code] form is allowed»; R5 §3.2.1.5.13 le suma `id`. `Match` rechaza cualquier valor con `|` (`|code`, `sys|code`, `sys|`) sobre una entrada de esos tipos (`TokenPipeForbidden`; `id` solo en R5, un dato por familia en `matchrules.go`). Son los tipos exactos: un subtipo de uri (`url`, `canonical`...) no está en la lista del texto y no se rechaza.

**Compartimentos y recursos contenidos (plan 011a, [ADR-012](012-busqueda-entre-recursos.md) D10).** Los únicos nombres de FHIR nuevos, todos en `adr001.go`:
- `CompartmentDefinition`, el tipo de recurso que `cmd/gendefs` lee de los packages (R4 §5.6, R5 `compartmentdefinition.html`), y `{def}`, el valor de los packages para «el recurso que define el compartimento» (no aparece en el texto de la especificación; se lee de las instancias).
- `http://hl7.org/fhir/CompartmentDefinition/patient`, el canonical del compartimento Patient núcleo, del que depende la regla de los pacientes enlazados de R4 y R4B (R4 §5.6.2: «When a patient is linked to another patient, all the records associated with the linked patient are in the compartment associated with the target of the link»; en R5 no). La regla va por el canonical y no por el `Code` ni la forma de las filas, porque no se puede deducir de los datos.
- `contained`, `id` y `resourceType`, para indexar los recursos contenidos (R4 §3.1.1.5.5, R5 §3.2.1.7.8.4: las cadenas se evalúan dentro de ellos).

Los subtipos (`url` → `uri`, `code` → `string`) se reconocen con el modelo (`Model.IsSubtype`), y los hijos de tipo `string` de un tipo complejo salen del modelo (`ElementOrder` + `TypeOf`).

## Verificación

- `extractor_test.go`: un test por fila, en R4, R4B y R5. La fila `date`, en `date_test.go` y `TestDateParamTypesCovered` (ADR-008).
- Plan 011a: `TestSpecCompartmentLinkedRuleFollowsTheCanonical`, `TestSpecCompartmentSelf` y `TestExtractContainedIndexesEachContained` (ver ADR-012).
- `composite_special_test.go` (`near`) y `composite_*_test.go` (composites), con `TestSourceValues` para las coordenadas.
- `normalize_test.go` y `FuzzNormalizeString`.
- `make check-packages` (`TestOfficialExamples*`): dorado, cobertura y metamórficos sobre los ejemplos oficiales.
- `TestReferenceDisplay` y `TestIdentifierAssignerDisplay`: el texto para `:text` y las entradas nuevas, en las tres versiones; el oráculo de fuente (`refRequired`, `tokenRequired`) las exige.
- `TestWarningKinds` recorre las constantes `reason*` por el AST y falla si alguna no tiene clase; `TestWarningKindsByCase` fija la clase de cada causa con datos reales.
- `source_completeness_test.go` (`TestSourceCompleteness`): cada fuente que la especificación indexa tiene su valor, y cada valor sale de una fuente válida (plan 004 §8). 
- `TestSpecMatchTokenOnStringIsCaseInsensitive`: `TokenCaseInsensitive` en R4, R4B y R5 (un string no distingue mayúsculas, un code sí); `TestMatchOracle` genera las variantes de caja de los tokens de tipo string (`string-case-variant`). Mutaciones MT49 y MT50.
- `TestSpecMatchInOnBooleanToken`, `TestSpecMatchInNeedsValueSet`, `TestSpecMatchPipeForbidden` y `TestSpecMatchInvalidQueryIsOrderIndependent`: `TokenTargetsValueSet` y `TokenPipeForbidden` en R4, R4B (se acepta) y R5 (`ErrInvalidQuery`). Mutaciones MT57 a MT60 y MT64 a MT72, MT85.
