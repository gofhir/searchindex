# ADR-009 — Varios SearchParameter para el mismo tipo y el mismo código

**Estado:** Reemplazado (07-12-2026) por la ADR-003 de `gofhir/fhirpkg` (v0.3.0), que es dueña de la precedencia. Este repo solo la traduce (plan 009, D1). El texto original queda abajo como historia, hasta «Verificación», que apunta a los tests nuevos.
**Fecha original:** 03-11-2026 · **Plan:** `docs/plans/006-colisiones-de-codigo.md`; reemplazo en `docs/plans/009-adopcion-de-fhirpkg.md` · **Issue:** gofhir/searchindex#1 · **Decisión del usuario:** 03-11-2026 y 02-12-2026 (precedencia única en `fhirpkg`)

## Reemplazo

La precedencia de un `(tipo concreto, code)` es la de `fhirpkg` (ADR-003 §2, plan 006 de `fhirpkg`): selección del llamador, no experimental en todos los niveles, nivel más cercano en la cadena `baseDefinition`, el del núcleo, sin resolver. `definitions.FromContext` la lee de un `fhirpkg.Context` y `searchindex.Conflict` traduce cada paso uno a uno (`selected`, `not-experimental`, `closest-base`, `core-first`, `unresolved`). Un paso que la tabla no conoce es un error. La selección se da al construir el `Context` (`fhirpkg.WithSelection`) y sus diagnósticos están en `Context.Selections()`.

Lo que cambia frente a la decisión original:

| Tema | ADR-009 original | Ahora |
| --- | --- | --- |
| Quién decide | `definitions` (`LoadPackagesWith`, `Options{Select}`) | `fhirpkg`; `definitions` traduce |
| R1 y R0 | R1 entre todos los niveles, antes que R0 | igual |
| Candidatas del mismo nivel | sin resolver | decide el núcleo si una es suyo (`core-first`, regla nueva: `ConflictCore`) |
| Canónico sin resolver (varias definiciones de una URL que ningún paso separa) | error al cargar | bloquea su código: queda `unresolved`, también con una sola URL candidata |
| Datos embebidos | `Experimental`, `Abstract`, `Overrides` y una segunda precedencia al leer | el resultado ya decidido (`Params`, `Conflicts`), sin decidir al leer, con huella (`Set.Fingerprint`) |
| Dos versiones de una URL en el catálogo | la cascada propia | `FromContext` falla cerrado (límite documentado en el README) |

Sin cambio: `Definitions.Conflicts`, el canal a `Unsupported` («conflicting SearchParameter definitions», una entrada por código y conjunto de URL) y que los perdedores sigan en `AllSearchParameters` y `SearchParameterByURL`.

## Historia: la decisión original

## Contexto

- La especificación no define qué hacer cuando dos SearchParameter distintos tienen el mismo `code` para un mismo tipo. Quien elige es el servidor: `CapabilityStatement.rest.resource.searchParam.definition`, por tipo (R4 `capabilitystatement.html`, igual en R4B y R5). `derivedFrom` dice de qué definición parte un SearchParameter, no que la reemplace.
- Hasta ahora `Set.SearchParameters(tipo)` se quedaba con el primero que encontraba al recorrer el tipo y su cadena `baseDefinition`, y dentro de una base por orden ASCII de URL. Esa elección no estaba escrita ni registrada: en el núcleo salía bien por suerte (`Condition-subject` < `example-reference`, `Resource-id` < `example`), y con una guía no (R4 + US Core 6.1.0: 93 pares `(base, code)` con más de una URL; CARIN BB 2.0.0: 10).
- La unidad del problema no es la `base` sino el `(tipo, code)` efectivo: el conjunto de SearchParameter que aplican a un tipo concreto, por su `base` o por heredar de `DomainResource` y `Resource`. `us-core-patient-id` (`base: [Patient]`) y `Resource-id` (`base: [Resource]`) no colisionan en la misma base, pero sí para Patient.
- `gofhir/server` (congelado) ganaba con «la última cargada», salvo que una `experimental` no pisa a una que no lo es. Se descarta «la última cargada», porque depende del orden de carga, y se toma la regla de `experimental`, escrita aquí con su cita.

## Decisión

La unidad es el `(tipo, code)` para cada tipo concreto del conjunto cargado: los `StructureDefinition` con `kind = resource` que no son `abstract` (`Data.Abstract` los lista; `Resource` no tiene `baseDefinition`). Un código con una sola candidata no es un conflicto. Las candidatas se juntan por URL: un SearchParameter con varias `base` cuenta una vez, en el nivel más cercano de la cadena.

El orden de precedencia es **Select > R1 > R0 > sin resolver**:

1. **Selección del llamador** (`definitions.LoadPackagesWith(Options{Select: []Selection{{Type, URL}}}, …)`). Son pares `(tipo, url)`, como los da `CapabilityStatement.rest.resource.searchParam.definition`; el núcleo junta los de todos los CapabilityStatement de servidor del deployment. Le gana a R1 y a R0 (p. ej. `(Patient, Resource-id)` le gana a `us-core-patient-id`). Una selección inválida **no hace fallar la carga**, porque los CapabilityStatement publicados las traen (cl-core 1.9.4, AU Core, mCODE sin US Core, US Core con CARIN BB): queda en `Set.Selections()` con su diagnóstico y no cuenta. Son inválidas la URL que no existe (o con `|versión` distinta), el tipo que no es un recurso concreto, el tipo al que la URL no aplica ni por `base` ni por herencia, y dos URL distintas para el mismo `(tipo, code)`: en ese caso el código queda sin resolver y cada diagnóstico nombra el `Source` de la otra selección. El llamador decide qué hacer con los diagnósticos.
2. **R1, `experimental`.** Si entre las candidatas hay alguna que no es experimental, las `experimental: true` pierden. Cita: `SearchParameter.experimental`, en R4, R4B y R5: «This SearchParameter is authored for testing purposes (or education/evaluation/marketing) and is not intended to be used for genuine usage». **Un `experimental` ausente cuenta como no experimental.** R5 lo dice en `meaningWhenMissing`: «If absent, this resource is treated as though it is not experimental»; R4 y R4B no lo dicen y se aplica lo mismo, porque el elemento es el mismo y tratar el ausente al revés haría que casi toda definición de una guía perdiera. Si todas son experimentales, R1 no decide.
3. **R0, el más cercano en la cadena `baseDefinition`.** Entre las que quedan, gana la del nivel más cercano al tipo: el tipo concreto, luego `DomainResource`, luego `Resource`. Es la regla de hoy, ahora escrita y registrada. Así `_text` (`DomainResource-text` contra `Resource-text`, en R4B y R5) queda como siempre, y `us-core-patient-id` le gana a `Resource-id` para Patient sin selección. Dos candidatas del mismo nivel no las decide R0.
4. **Sin resolver.** No se elige ninguna: el código sale de `SearchParameters(tipo)` y va a `Unsupported` con el motivo «conflicting SearchParameter definitions». **La carga no falla.** Fallar cerrado aquí es no indexar por una elección arbitraria, y el motivo queda a la vista; así se cargan guías como CARIN BB, SDC o HRex, cuyos CapabilityStatement no eligen todos los códigos en conflicto. `_filter` (sin expresión en las dos definiciones de R4B y R5, mismo nivel) cae aquí, sin una regla aparte.

**Registro.** `Set.Conflicts()` lista cada `(tipo, código)` con más de una URL candidata, ordenado por tipo y código, con todas las URL, el ganador y la regla que lo decidió (`selected`, `not-experimental`, `closest-base` o `unresolved`). Está en la interfaz `searchindex.Definitions` y no es una aserción opcional: un envoltorio del núcleo que no la implemente perdería en silencio los códigos sin resolver. `New` agrega a `Unsupported` una entrada por conflicto sin resolver (mismo `code` y mismo conjunto de URL), con `ResourceTypes` y `URLs` (con `omitempty`, así las entradas existentes no cambian en el JSON) y `URL` vacío.

**Los perdedores** se quitan solo de `SearchParameters(tipo)` y solo del tipo donde pierden. Siguen en `AllSearchParameters` y en `SearchParameterByURL`, porque los composites resuelven sus componentes por URL (`Observation-code-value-*` usa `clinical-code`).

**`experimental` en los datos.** Se agrega a `Data` como `Experimental []string` (las URL con `experimental: true`), y se regeneran los datos embebidos: 24 URL en R4, 24 en R4B y 101 en R5. Un campo privado no sobrevive al JSON. Además, `Data.Abstract` (1 tipo en R4 y R4B, 4 en R5: `Resource`, `DomainResource`, y en R5 `CanonicalResource` y `MetadataResource`), porque sin `StructureDefinition.abstract` no se puede distinguir un tipo abstracto sin hijos de uno concreto (ver el plan 006, §8).

**Fuera:** la regla «un IG no pisa el núcleo» (de `fhirpkg`) y leer el CapabilityStatement (lo hace el núcleo, que pasa los pares).

## Verificación

- Traducción desde `fhirpkg` (`definitions/fromcontext_test.go`): `TestFromContextTranslates` (tres núcleos, CARIN BB y US Core 6.1.0 con su lock íntegro, sin y con las selecciones de sus `CapabilityStatement`: los parámetros por tipo igual a la lectura mínima del `Raw`, los conflictos igual a la tabla de D1 escrita en el test, ida y vuelta con la misma huella), `TestEveryStepIsTranslatedOrFails`, `TestMatchesFhirpkgOracle` (el oráculo independiente del `fhirpkg` fijado en `go.mod`, `scripts/oracle_conflicts.py` de su módulo, contra `FromContext` y contra `Load`), `TestLoadRespectsParamsAsGiven` y `TestTwoVersionsOfAURLFailClosed`.
- Casos de precedencia con packages sintéticos (`definitions/conflicts_synth_test.go`, con la cita de la regla): `TestResolutionRules`, `TestCoreWinsAmongTheSameLevel`, `TestBlockedPairWithOneCandidateIsKept`, `TestSelectionDiagnostics`, `TestLoserOnlyLeavesTheTypeWhereItLoses`, `TestSingleCandidateIsNotAConflict`, `TestAbsentExperimentalIsNotExperimentalPerSeries`, `TestResolutionMetamorphic`, `TestEqualComparesEffectiveResolution`.
- Casos del núcleo y de guías reales (`definitions/conflicts_core_test.go`, `definitions/conflicts_packages_test.go`, con packages): `TestCoreConflictsResolvedByExperimental`, `TestCoreFilterIsUnresolved`, `TestCoreTextIsResolvedByClosestBase`, `TestCoreConflictCodes`, `TestUSCoreWithoutSelection`, `TestUSCoreWithSelection`, `TestSelectResourceIDOverUSCorePatientID`, `TestCARINBB`, `TestR5Guide`.
- Los embebidos contra el oro anterior al cambio, con la lista de diferencias: `TestEmbeddedAgainstGoldBefore009`, `TestEmbeddedMatchesLocks`, `TestArraysAndBindingsMatchASpecReader`.
- El canal hacia `Unsupported` (raíz): `TestUnsupportedFilterConflict`, `TestNewReportsUnresolvedConflicts`, `TestUnsupportedJSONOmitsNewFields`, `TestUnsupportedFromContextEqualsTheMinimalReading`, `TestUSCoreCoreFirstIndexesTheCode`, `TestCARINUnresolvedCodeGoesToUnsupported`, `TestUSCoreSelectIndexesTheCode`.
- `TestFHIRNamesOnlyInADR001`: los nombres de las reglas son etiquetas de la librería, no nombres de FHIR.
- Mutaciones de `scripts/mutations.py` (`make mutations`): `AF1` a `AF20` del plan 009 (la traducción y los datos ya decididos).
