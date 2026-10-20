# ADR-006 — Composición de ValueSet en el generador y su referencia

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 19-10-2026 · **Plan:** `docs/plans/001d-gen-valido.md`, §2.1 a §2.3 · **Aprobada por el usuario:** 19-10-2026

## Contexto

`gen` toma los códigos de un elemento de la expansión de su binding. Antes del 001d trataba los `include.valueSet` como unión, ignoraba `exclude` y `version` y daba por buenos códigos que no eran miembros. La especificación define la composición en R4 y R4B `valueset.html` §4.9.5 y en R5 §4.9.6:

- los `include` se suman y los `exclude` se restan;
- dentro de un `include`, sus criterios se intersecan: el `system`, con sus `concept` o `filter`, y cada `valueSet` («Codes are 'selected' for inclusion if they are in all the referenced value sets»);
- un `include` con `system` y sin `concept` ni `filter` incluye todos los códigos del system;
- qué versión de un CodeSystem usar, si la pedida no está, queda a criterio del servidor.

En R4 y R4B, la definición del elemento `ValueSet.compose.include.valueSet` dice «unión», en contra del texto de §4.9.5; R5 la corrige a intersección. La expansión oficial de R4 (`hl7.fhir.r4.expansions`) sigue el texto: `action-participant-role`, un solo include con dos ValueSet sin códigos comunes, se expande vacío. Queda como observación a HL7 (borrador en el plan, sin publicar).

## Decisión

1. **Reglas de `gen`** (`internal/gen/valueset.go`):
   - unión entre `include`, intersección dentro de cada uno y resta de los `exclude`;
   - un `filter` no se evalúa: sus códigos quedan fuera. Un `exclude` que no se puede evaluar quita todo su system;
   - un `exclude` de un `valueSet` que `gen` no expande del todo también quita los systems donde esa expansión es parcial: los de un `filter` o un CodeSystem incompleto, también anidados, o todos si el ValueSet no está cargado o hay un ciclo. Un ciclo se identifica por «url|versión» resuelta: dos versiones de una URL son definiciones distintas, y `A|2` que excluye `A|1` no es un ciclo. Así se resuelve el hallazgo 1 de Codex en la ronda 1 del code review: la resta usaba los códigos conocidos como si fueran todos;
   - un `include`, o un binding, con versión usa esa versión si está cargada. Si no, usa la cargada y lo registra en `Generator.VersionFallbacks()`, como hacen el validador y el publicador de HL7. En R4 y R4B, el core pide `v3-NullFlavor` y `v3-EntityNameUseR2` en la versión del core, y `hl7.terminology` trae la 3.0.0;
   - un `include` de system entero sin CodeSystem cargado toma los códigos que los ValueSet cargados enumeran para ese system sin versión, en orden de URL de ValueSet y de código (C6). Sin candidatos, la expansión queda vacía y el elemento va a la variante `_unsourced` (C9).
2. **Qué se carga:** el core y los packages de terminología de `testdata/gen-packages.json`. De la terminología, solo ValueSet y CodeSystem. Ante una URL repetida gana el package posterior, y la URL queda registrada en `Generator.Overrides()`.
3. **La referencia:** las expansiones oficiales `hl7.fhir.r4.expansions#4.0.1`, `hl7.fhir.r4b.expansions#4.3.0` y `hl7.fhir.r5.expansions#5.0.0`, fijadas en `scripts/packages.sha256`. Con solo el core cargado, todo código que `gen` expande para un ValueSet tiene que estar en su expansión oficial. Las expansiones marcadas `limitedExpansion` están truncadas y quedan fuera de la comparación. Las vacías y no limitadas sí cuentan: todo código que `gen` ponga en ellas está fuera. La fracción de la expansión oficial que alcanza `gen` se informa sin umbral.
4. **Con la terminología encima,** que es lo que `gen` usa, la expansión puede tener códigos que la expansión oficial no tiene. Es la precedencia del punto 2, la misma que usa el validador: `hl7.terminology` agrega o redefine CodeSystem del core (R4: `verificationresult-validation-process` toma `validation-process#manual`). La referencia sigue siendo el ValueSet publicado solo en la configuración del core. Con la terminología, el oráculo exige que todo código fuera de la expansión oficial venga de un CodeSystem o ValueSet de un package posterior al core, y el test informa la cifra.

## Verificación

- `internal/gen/load_test.go`: `TestGenPackagesArePinned`, `TestLoadPrecedence`, `TestTerminologyDefinesNoTypes`, `TestVersionedIncludeFallsBack`, `TestExpansionWithinOfficialExpansion`, `TestExcludeIsApplied`, `TestExcludeOfAPartialValueSet`, `TestExcludeOfAnotherVersionIsNoCycle`, `TestBindingVersionFallbackIsRecorded`, `TestFallbackOfANonWinningVersionIsRecorded`, `TestIncludeIntersectsItsValueSets` y `TestIncludeOfValueSetsOnlyIntersects`.
- `internal/gen/unloaded_test.go`: `TestWholeSystemOfUnloadedCodeSystem`, `TestLanguageAndMimeTypeFromEnumeratedCodes` y `TestNotWholeSystem`.
- Mutaciones D1 a D5, D12 a D15, D45 a D47, D52, D53, D55, D56 y D58 en `make mutations`.
