# ADR-007 — `Attachment.size` y `Attachment.hash` derivados de `data`

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 20-10-2026 · **Plan:** `docs/plans/001d-2-invariantes-y-perfiles.md`, R3 · **Decisión del usuario:** 20-10-2026 (D2)

## Contexto

- **La regla está en prosa** (R4 `datatypes.html#Attachment`, igual en R4B y R5):
  - `size` es «the number of bytes of data that make up this attachment (before base64 encoding, if that is done)»;
  - `hash` es «the calculated hash of the data using SHA-1. Represented using base64».

  Ninguna invariante FHIRPath lo expresa, así que no sale de las definiciones.
- **`gen` llenaba `size` y `hash` como primitivos sueltos**, sin relación con `data`. validator_cli los rechaza con `TYPE_SPECIFIC_CHECKS_DT_ATT_SIZE_CORRECT` y `_HASH_MISMATCH`, en 234, 220 y 525 recursos sanos de R4, R4B y R5 (plan 001d-2 §1.1).

## Decisión

- Después de construir un valor cuyo tipo es la constante `typeAttachment` del catálogo:
  - si tiene `data`, `size` pasa a ser la cantidad de bytes de `data` decodificado y `hash` su SHA-1 en base64;
  - si no tiene `data`, no se escriben ni `size` ni `hash`.
- **Los nombres** (`Attachment`, `data`, `size`, `hash`) son constantes de `catalog.go`, el único archivo de `gen` con nombres FHIR (ADR-003).
- **`size` conserva su forma JSON:** número en R4 y R4B (`unsignedInt`), string en R5 (`integer64`). Las hojas (`Instance.Nodes`) se reescriben con los mismos valores.

## Verificación

- `TestAttachmentDigest` (`internal/gen`): dos valores de `data` con su tamaño y su SHA-1 calculados aparte (`base64 -d`, `openssl dgst -sha1`), y un `data` que no es base64.
- `TestAttachmentSizeAndHashFromData`: en cada Attachment generado de R4, R4B y R5, `size` y `hash` corresponden a `data`; sin `data` no aparecen.
- `make check-hl7`: corre TestNoProfileOrAttachmentErrors (tag hl7), y HL7 no reporta `TYPE_SPECIFIC_CHECKS_DT_ATT_*` en las variantes sanas.
- Mutaciones D66, D67 y D68 en `make mutations`.
