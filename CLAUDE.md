# gofhir/searchindex

Librería que calcula los valores de búsqueda de cada `SearchParameter` desde un recurso FHIR en JSON, sin saber nada de almacenamiento. Diseño: `docs/DESIGN.md`.

**Al reanudar o después de una compactación, leer primero [`docs/plans/README.md`](docs/plans/README.md)** (punto de reanudación) y actualizarlo al cerrar cada paso.

## Reglas

Este repo se rige por `~/projects/personal/health-platform/workspace/NUCLEO.md`. Leerla antes de trabajar aquí. Lo más importante para esta librería:

- **Todo sale de la especificación FHIR.** Parámetros, herencia (`baseDefinition`), cardinalidades y tipos se leen de los packages. Ningún nombre de recurso, elemento o parámetro escrito en el código de producción; cada excepción es un ADR con su sección de la especificación y su test.
- **Solo packages oficiales** de `packages.fhir.org`, con SHA-256 fijado en `scripts/packages.sha256`.
- **Versión FHIR como dato:** nada específico de R4, R4B o R5 en el código; los tests cubren las tres.
- **Revisar `gofhir/server` antes de implementar** (`internal/storage/index/`): tomar, mejorar o descartar, y registrarlo en `docs/DESIGN.md` §5 y §7.
- **Cada incremento sigue el proceso de la carta §10** (skill `fhir-incremento`): plan con ronda adversarial, tests desde la especificación con cientos de ejemplos variados (ejemplos oficiales de HL7, Synthea, generados, metamórficos, fuzzing), code review hasta converger.
- **Las comparaciones son código del repo** (contra la especificación núcleo y, cuando exista, HAPI), reproducibles con un comando.

## Comandos

| Comando | Qué hace |
| --- | --- |
| `make check` | `gofmt`, `go vet`, tests unitarios, `TestCanonicalizerIsConcurrent` y `TestExtractIsConcurrent` con `-race` (planes 003 y 005), y el guardián de la regla 5. Correr antes de dar algo por terminado |
| `make check-packages` | Descarga los packages oficiales, núcleo y ejemplos, y los de `scripts/hl7-packages.sha256`, que el generador usa desde el 001d, con los checksums verificados. Comprueba que las definiciones embebidas son idénticas a cargarlas en tiempo de ejecución, y corre todos los tests de la raíz con los packages: el dorado, la cobertura, los metamórficos y los oráculos de fechas. Necesita red |
| `make gendefs` | Regenera `definitions/data/` desde los locks de `definitions/locks/` y los packages oficiales |
| `make golden` | Regenera `testdata/golden/`: el dorado de los ejemplos oficiales y de los generados, y los bindings que `gen` no puede resolver (`gen-unresolved-*.json`). Revisar siempre el diff |
| `make evidence` | Escribe `docs/evidence/<fecha>.md`, con el commit, los comandos y su resumen. Los registros de incremento enlazan este reporte, no copian cifras |
| `make bench` | Benchmarks (plan 005): extracción por versión, por tamaño de recurso y en paralelo, y construcción en frío, cada medición en un proceso nuevo, con la mediana y el rango de varias rondas (`BENCH_ROUNDS`, `BENCH_TIME`). Escribe `docs/evidence/<fecha>-bench.md`. Informativo, sin umbrales; unos 7 minutos con 5 rondas |
| `make check-hl7` | Sin Java: verifica que cada recurso generado tenga su veredicto de HL7 en `testdata/hl7/`, juzgado en el ambiente fijado: el jar de `scripts/validator.sha256`, los packages de `scripts/hl7-packages.sha256` y las divergencias de `testdata/hl7/divergences.json` (ADR-004). También corre el criterio de salida del 001d-2 (`TestNoProfileOrAttachmentErrors`) y la muestra de formas de fecha y pares de Period (`TestHL7DateForms`, `testdata/hl7/date-forms-*.jsonl`). Lo corre CI |
| `make hl7` | Con Java: actualiza esos veredictos con `validator_cli` (`-no-http-access`), poda lo que ya no se genera y revalida los repro de las divergencias. Desde cero, cerca de 5 horas con 2 JVM (`HL7_TIMEOUT`, por defecto 8h; `HL7_WORKERS`, de 1 a 2). Con la caché de `.cache/hl7/`, solo se juzga lo que cambió |
| `make hl7-causes` | Sin Java: clasifica los errores de HL7 por causa y compara con la corrida base (`00e798e`). Corre el criterio §3.3 del plan 001d sobre las reglas escritas a mano (`TestForbiddenRulesJudgeLocations`). Entra en `make evidence` |
| `make mutations` | Prueba los oráculos con las mutaciones de `scripts/mutations.py`. Cada mutación corre en una copia del repo, solo con los paquetes que la pueden ver, en 3 workers (`MUTATION_WORKERS`). Reutiliza una detección si no cambió nada de lo que la puede afectar, incluido el `testdata` de cada paquete (`.cache/mutations.json`); Primero corre los oráculos que detectaron la mutación la última vez (caché o último reporte), con `-failfast`; solo si ninguno falla corre todos, así que «sin detectar» sigue exigiendo que pasen todos. `MUTATION_FRESH=1` ignora la caché, no las pistas. Medido el 01-11-2026 con 1 worker: las 348 en 29 minutos (`docs/evidence/2026-11-01-1136-mutations.md`), contra unas 8 horas antes. Escribe `docs/evidence/<fecha>-mutations.md` |

## Estructura

| Ruta | Contenido |
| --- | --- |
| `README.md` | Uso, contrato de `Extract`, carga de packages y enlaces; su ejemplo es `example_test.go` y lo verifica `make check` |
| `definitions.go` | Interfaz `Definitions` y tipos `SearchParameter`, `Component` |
| `definitions/` | `Definitions` desde un `fhirpkg.Context`: embebidas (R4, R4B, R5; ya decididas, con huella) y `FromContext` en tiempo de ejecución. `fromcontext.go` traduce la precedencia de fhirpkg (la ADR-009 original está reemplazada), `data.go` es el formato embebido (hoy el 7), `locks/` los locks de las tres versiones; `canonical.go` (los tipos canónicos de la versión, plan 011b D6) y `hierarchy.go` (las jerarquías de `structuredefinition-hierarchy`, D7) |
| `cmd/gendefs`, `scripts/` | Generación de los datos embebidos y descarga de packages |
| `extractor.go`, `index.go` | `New`, `Extract`, `Unsupported` y los tipos del índice |
| `composite.go` | Composites (plan 004): una entrada por elemento de la expresión, con los valores de cada componente leídos con la regla de su tipo. `near` (special) está en `adr001.go` |
| `warning.go` | `Warning.Kind` (`no-value`, `incomplete`, `note`) y la clase de cada razón (plan 010, D2) |
| `queryvalue.go`, `queryrules.go` | Plan 010a: los valores de consulta (fecha, número con rango implícito, cantidad, token, referencia, uri) con la misma aritmética que `Extract`, y las reglas por versión (ADR-011); `queryrules.go` está exento de la regla 5 |
| `query/`, `query/escape/` | `query.Parse` (modificadores por tipo y versión, prefijos desde `comparator`; ADR-010 y ADR-011), `query.Match` (010b: el recurso ya extraído contra una `Query`, con `Terminology` inyectada y la completitud por `Warning.Kind`; reglas por versión en `matchrules.go`, intervalos en `matchnum.go`) y los escapes de valores, tomados de `gofhir/server` |
| `query/chain.go`, `query/compartment.go`, `query/matchchain.go`, `query/resources.go` | Plan 011a (ADR-012): cadenas y `_has` (`Parse`), compartimentos (`InCompartment`, validado contra la fila del tipo), su juicio en `Match` con `Identity`, `WithResources` y `WithNotes`, y la interfaz `Resources` con `MemoryResources` para tests. `extractor.go` indexa los recursos contenidos (`Result.Contained`, `ContainedIndexed`); `definitions/compartments.go` lee las `CompartmentDefinition` de los packages (embebidas en el formato 4 de `Data`) |
| `query/near.go`, `query/canonical.go`, `query/include.go`, `query/hierarchy.go` | Plan 011b (ADR-013): `near` (haversine con el radio medio IUGG, unidades UCUM; fase A), la versión de un canonical y su fragmento (`url|1.2`, parcial solo en R5; fase A), `Include` para `_include`, `_revinclude` y `:iterate` sobre `Resources` con topes (fase C1) y la jerarquía `:above`/`:below` de una referencia (D7), leída de las definiciones |
| `query/contained.go` | Plan 011b, fase C2 (ADR-013, D8): `MatchContained` (juzga los contenidos de un `Result` con `_contained`, con `Identity` e `IdentityVersion` del contenedor), `ContainedRef` y `ContainedMatch` (contenedor e hijo, por id o posición), `Query.SortedContained` e `Identified.Contained` para ordenar e incluir. `Extract` indexa los contenidos sin id en `Result.ContainedAt` (`ContainedByPosition`); `TestChainOracle` tiene la clase «contained search» |
| `query/sort.go`, `sort_oracle_test.go` | Plan 011b, fase B (ADR-013): `Query.Sort` (`Parse` lee `_sort`), `SortKeys` (las columnas tipadas de cada clave, con la ausencia como columna previa) y `CompareSorted` (orden total que termina en tipo e id). `TestSortOracle` calcula el orden esperado desde el JSON con los oráculos de fuente (sin `Extract`), con parejas de claves y metamórficos; necesita los packages (`make check-packages`) |
| `adr001.go`, `reference.go`, `normalize.go` | ADR-001 (tipos por tipo de parámetro: único lugar con nombres FHIR), ADR-002 (gramática de referencias) y la normalización de `string` |
| `ucum/` | El `QuantityCanonicalizer` sobre gofhir/ucum, exacto (plan 003, D1), con sus oráculos: `ucum-essence.xml`, la multiplicatividad y `UcumFunctionalTests.xml` |
| `date.go`, `datebounds/` | ADR-008: de un valor de fecha a su intervalo `[Start, End)`, y los límites del día local (DST a medianoche, medianoche repetida, días que no existen, fechas que retroceden) |
| `internal/gen` | Generador de recursos de prueba desde `StructureDefinition` (solo para tests). Se migra a `go-fhir-mutator` (plan 001b §6). `catalog.go` es la ADR-003 y la ADR-007 (`size` y `hash` de Attachment); `valueset.go`, la composición de ValueSet (ADR-006); `typeof.go`, el tipo FHIR de una ubicación |
| `internal/hl7`, `hl7_*_test.go` | Veredictos de `validator_cli` por recurso generado, divergencias del validador (ADR-004) y el criterio de causas del 001d (`hl7_causes_test.go`) |
| `source_*_test.go` | Oráculos de la especificación (plan 004 §8): `source_completeness_test.go` (`TestSourceCompleteness`: ida y vuelta de tokens, strings, uri y reference), `source_values_test.go` (`TestSourceValues`: date, number, quantity y special), `source_rules_test.go` (las reglas por tipo, compartidas) y `source_rules_unit_test.go` (`TestSpec*`: la tabla de auditoría a mano) |
| `composite_*_test.go` | Oráculos de composites: la relación de composición, el alcance en los ejemplos oficiales, los generados y `near` |
| `match_oracle_test.go`, `match_roundtrip_test.go` | Plan 010b, parte B (criterios 3 y 4): `TestMatchOracle` lee el JSON de los ejemplos oficiales y de los generados con los oráculos de fuente (sin `Extract`), escribe consultas con negativos certificados, calcula el esperado con la regla de la especificación y lo compara con `query.Match(Extract(...), Parse(...))`; `TestRoundTrip` escribe cada valor del índice como consulta y exige que case. Necesitan los packages (`make check-packages`); `oracleAllowlist` son las divergencias conocidas, con su motivo |
| `testdata/` | Dorado por versión, `expected-gaps.json` (motivos escritos a mano) y corpus de fuzzing |
| `chain_oracle_test.go`, `contained_test.go` | Plan 011a: `TestChainOracle` lee las aristas entre recursos del JSON (ejemplos y generados) con los oráculos de fuente, sin `Extract` ni `MemoryResources`, y compara cadenas, `_has` y compartimentos (con `CompartmentDefinition` sintéticas para las filas encadenadas) con pisos por versión; `contained_test.go` prueba `Extract` de contenidos y el `Result` serializado. Necesitan los packages (`make check-packages`) |
| `include_oracle_test.go`, `canonical_spec_test.go` | Plan 011b: `TestIncludeOracle` lee las aristas del JSON (ejemplos y generados) con los oráculos de fuente, sin `Extract`, y compara `_include`, `_revinclude`, `:iterate`, ciclos y topes; `canonical_spec_test.go` prueba la versión y el fragmento de un canonical. Necesitan los packages (`make check-packages`) |
| `adr_test.go`, `adr_check_test.go` | Plan 007: `TestADRsHaveVerification` comprueba que cada ADR de `docs/adr` tiene una sección «Verificación» (gramática Markdown chica) cuyas citas, fragmentos de código completos `TestX`, `FuzzX`, `TestX*` y `make <t>`, existen: tests que Go corre con la configuración por defecto (los que solo existen con el tag `hl7` se citan por su comando, `make check-hl7`) y reglas literales del `Makefile`. Casos sintéticos en `TestADRVerification*` |
| `docs/DESIGN.md`, `docs/plans/` | Diseño, decisiones y diferencias deliberadas con el `Extractor` de `server` (congelado: solo revisión previa); un plan por incremento, con su registro |
