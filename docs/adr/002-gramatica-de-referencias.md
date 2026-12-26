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
- **Todo lo demás es `unknown`:** las condicionales (un `?` o un `#` después del inicio, salvo `Tipo/id#hijo` en R5, abajo), las rutas incompletas y los prefijos relativos. Se conserva en `URL` y se advierte.

**Literales.** `_history`, `urn:uuid:` y `urn:oid:` viven en `reference.go`, junto a la gramática que los usa, y no en `adr001.go` (que es la ADR-001, tipos por tipo de parámetro). `TestFHIRNamesOnlyInADR001` los acepta en `grammarLiterals`, con su fuente (decisión del usuario, 01-11-2026, plan 005 §9).

El oráculo (`readReference` y `literalRef` en `source_rules_test.go`, planes 001f y 004 §8) lee las referencias con estas mismas reglas, escritas aparte del parser. La base de la absoluta admite segmentos vacíos (`http://example.org/fhir//Practitioner/p1`), como la expresión regular de §2.3.0.2 (`([A-Za-z0-9\-\\.\:\%\$]*\/)+`); el oráculo los rechazaba (plan 004 §8.13, R12-1).

**Recurso contenido en otro recurso (enmienda del plan 012, D3; [ADR-014](014-contenidos-historia-y-fragmentos.md)).** R5 references.html §2.1.3.0.12: «To reference a contained resource in a different entry within a Parameters or Bundle (or anywhere else), the reference must include the containing resource. E.g. Observation/123#pat». Hasta la 011b esta gramática leía la forma como `unknown`. Ahora, **solo en R5** (el dato es `qualifiedContained` en `versionRules`, `queryrules.go`; no hay una rama por versión):
- `Tipo/id#hijo` y `Tipo/id/_history/v#hijo` son una referencia relativa con `Fragment` (el hijo); `Type`, `ID` y `Version` son los del **contenedor**, y `URL` el texto entero. `Tipo/id#hijo/_history/v` es inválida («this is invalid»): `unknown`. Un fragmento vacío o con un id inválido, o una consulta (`?`), también.
- La URL absoluta `http(s)://base/Tipo/id#hijo` es `absolute` con la misma lectura; se guarda tal cual y si la base es del servidor lo decide quien consulta, como con cualquier URL absoluta. Un valor de consulta con una URL absoluta y fragmento sigue leyéndose como un canonical con fragmento (R4 §2.3.0.6, R5 §2.1.3.0.8) y `query.Parse` lo convierte en esta forma cuando la base es del servidor.
- `Reference.type` es el tipo del **hijo**: va en `TargetType`, nunca en `Type` (que es el del contenedor).
- El resolvedor de `resolve()` solo ve el texto: no tipa al hijo. Un parámetro con filtro de tipo (`resolve() is X`) no puede decidir esas entradas y recibe una advertencia `incomplete`.
- Un contenido que referencia a su contenedor o a un hermano debe escribir `#`/`#id`: «it's never possible to point to the container or a contained resource within it by absolute or versioned reference». La forma calificada no se resuelve al contenedor.
- R4 y R4B (§2.3.0.8: «References to contained resources are never resolved outside the container resource») no la entienden: `unknown`, sin tipo ni id y con la advertencia, como antes.
- Las firmas públicas `ParseReference` y `ParseReferenceValue` no cambian (leen como R4); `ParseReferenceFor` y `ParseReferenceValueFor` reciben la versión de FHIR.
- Un `Result` escrito antes (la entrada como `unknown` con la URL entera) se lee igual: no casa con nada, y su clave de `_sort` es la URL entera, la misma que la entrada nueva. Se recomienda reextraer.

## Verificación

- `TestParseReference` y `FuzzParseReference` (`reference_test.go`).
- `TestSpecReferenceTable` (`source_rules_unit_test.go`): las 36 filas a mano de la tabla de §3.1.1.4.12 y §2.3, incluido el segmento vacío en la base.
- `TestReferenceForms`, `TestReferenceTypeValidated`, `TestReferenceContained` y `TestReferenceCanonical` (`extractor_test.go`).
- `TestFHIRNamesOnlyInADR001` (`fhirnames_test.go`): ningún literal de esta gramática fuera de `reference.go` sin decisión.
- `TestSourceCompleteness` (`source_rules_test.go`: `readReference`): cada Reference sale de una fuente válida, campo a campo, con esta gramática (plan 004 §8). 
- `TestSpecReferenceFragmentForms`, `TestSpecReferenceValueFragment`, `TestSpecReferenceFragmentExtract` y `TestSpecReferenceFragmentOldResult` (`reference_fragment_test.go`): la tabla por forma y versión, el valor de consulta, `Extract` con y sin `Reference.type` y la ida y vuelta del `Result` viejo.
- `TestSpecContainedInAnotherResourceIsUnknown` (`source_rules_unit_test.go`): R5 la lee como un contenido de otro recurso, R4 y R4B como `unknown`, con el oráculo de fuente (`readReferenceFor`).
- `TestChainOracle` e `TestIncludeOracle`, con `make check-packages`: su clase `fragment` en R5 y su negativo en R4 y R4B.
