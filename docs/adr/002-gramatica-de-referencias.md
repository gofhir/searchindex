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

El oráculo del diferencial con `server` (`readReference` en `diff_server_test.go`, plan 001f) lee las referencias con estas mismas reglas, escritas aparte del parser.

## Verificación

- `TestParseReference` y `FuzzParseReference` (`reference_test.go`).
- `TestReferenceForms`, `TestReferenceTypeValidated`, `TestReferenceContained` y `TestReferenceCanonical` (`extractor_test.go`).
- `make check-server-diff`: las referencias se comparan contra `server` campo a campo.
