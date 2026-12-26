# ADR-002 — Gramática de referencias

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 18-10-2026 · **Plan:** `docs/plans/001-extract-token-string-uri-reference.md` §2.4

## Contexto

La forma de una referencia literal (`Type/id`, `/_history/`, URL absoluta, `#id`, `urn:uuid:` y `urn:oid:`) se define en prosa y con una expresión regular:
- R4 `references.html` §2.3.0.2 (literal) y §2.3.0.8 (contained);
- `bundle.html` §3.3.1.4.2 (`urn:`).

No viene en ninguna definición del package. El tipo sí sale del modelo (`Model.IsResource`).

## Decisión

`ParseReference` (`reference.go`) programa esa gramática:
- **Relativa:** exactamente `Type/id` o `Type/id/_history/vid`.
- **Absoluta:** solo `http` y `https` con `Type/id` al final de la ruta.
- **Id:** `[A-Za-z0-9\-\.]{1,64}`.
- **Base de la absoluta:** cualquier host y ruta. La expresión regular de §2.3.0.2 restringe los caracteres de la base, pero dice cuándo una referencia «es coherente con una API FHIR» y no que las demás no sean referencias. Una base como `http://example.org/fhir_r4/` conserva su `Type/id`.
- **Contained (§2.3.0.8):** `#` es el contenedor y `#id`, un recurso contenido con un id según su gramática. `#` con otro texto es `unknown`.
- **urn (bundle.html §3.3.1.4.2):** solo `urn:uuid:` y `urn:oid:`. Otro `urn:`, como cualquier texto con esquema y sin `//` (`mailto:`), es una URI absoluta opaca.
- **Todo lo demás es `unknown`:** las condicionales (un `?` o un `#` después del inicio), las rutas incompletas y los prefijos relativos. Se conserva en `URL` y se advierte.

**Literales.** `_history`, `urn:uuid:` y `urn:oid:` viven en `reference.go`, junto a la gramática que los usa, y no en `adr001.go` (que es la ADR-001, tipos por tipo de parámetro). `TestFHIRNamesOnlyInADR001` los acepta en `grammarLiterals`, con su fuente (decisión del usuario, 01-11-2026, plan 005 §9).

El oráculo (`readReference` y `literalRef` en `source_rules_test.go`, planes 001f y 004 §8) lee las referencias con estas mismas reglas, escritas aparte del parser. La base de la absoluta admite segmentos vacíos (`http://example.org/fhir//Practitioner/p1`), como la expresión regular de §2.3.0.2 (`([A-Za-z0-9\-\\.\:\%\$]*\/)+`); el oráculo los rechazaba (plan 004 §8.13, R12-1).

**Recurso contenido en otro recurso (límite conocido, plan 004 §8.13, R12-2).** R5 references.html §2.1.3.0.10 permite referirse a un recurso contenido en otro por la forma relativa (`Organization/o1#gp1`), y dice que es «never possible» con una referencia absoluta o con versión. Esta gramática lee las dos formas como `unknown`, sin tipo ni id, con la advertencia «not a valid literal reference»: la absoluta es inválida y la advertencia es correcta; la relativa es válida y queda sin tipo ni id. Qué tipo e id indexar para ella se decide en un incremento de reference. `TestSpecContainedInAnotherResourceIsUnknown` documenta el comportamiento actual. Plan 011a ([ADR-012](012-busqueda-entre-recursos.md) D5): una cadena no sigue esa referencia (es política documentada, no un `false` certificado); `TestSpecChainReferenceToAnotherResourcesContained` lo documenta en R5.

## Verificación

- `TestParseReference` y `FuzzParseReference` (`reference_test.go`).
- `TestSpecReferenceTable` (`source_rules_unit_test.go`): las 36 filas a mano de la tabla de §3.1.1.4.12 y §2.3, incluido el segmento vacío en la base.
- `TestReferenceForms`, `TestReferenceTypeValidated`, `TestReferenceContained` y `TestReferenceCanonical` (`extractor_test.go`).
- `TestFHIRNamesOnlyInADR001` (`fhirnames_test.go`): ningún literal de esta gramática fuera de `reference.go` sin decisión.
- `TestSourceCompleteness` (`source_rules_test.go`: `readReference`): cada Reference sale de una fuente válida, campo a campo, con esta gramática (plan 004 §8). 
