# ADR-002 — Gramática de referencias

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 19-10-2026 · **Plan:** `docs/plans/001-extract-token-string-uri-reference.md` §2.4

## Contexto

La forma de una referencia literal (`Type/id`, `/_history/`, URL absoluta, `#id`, `urn:uuid:` y `urn:oid:`) se define en prosa y con una expresión regular:
- R4 `references.html` §2.3.0.1 (literal) y §2.3.0.4 (contained);
- `bundle.html` §3.3.1.4.2 (`urn:`).

No viene en ninguna definición del package. El tipo sí sale del modelo (`Model.IsResource`).

## Decisión

`ParseReference` (`reference.go`) programa esa gramática:
- **Relativa:** exactamente `Type/id` o `Type/id/_history/vid`.
- **Absoluta:** solo `http` y `https` con `Type/id` al final de la ruta.
- **Id:** `[A-Za-z0-9\-\.]{1,64}`.
- **Todo lo demás es `unknown`:** las condicionales, las rutas incompletas y los prefijos relativos. Se conserva en `URL` y se advierte.

## Verificación

- `TestParseReference` y `FuzzParseReference` (`reference_test.go`).
- `TestReferenceForms`, `TestReferenceTypeValidated`, `TestReferenceContained` y `TestReferenceCanonical` (`extractor_test.go`).
- `make check-server-diff`: las referencias se comparan contra `server` campo a campo.
