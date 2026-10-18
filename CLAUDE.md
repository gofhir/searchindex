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
- **Las comparaciones son código del repo** (contra el `Extractor` de `server` y otras implementaciones), reproducibles con un comando.

## Comandos

| Comando | Qué hace |
| --- | --- |
| `make check` | `gofmt`, `go vet`, tests unitarios. Correr antes de dar algo por terminado |
| `make check-packages` | Descarga los packages oficiales, núcleo y ejemplos, con los checksums verificados. Comprueba que las definiciones embebidas son idénticas a cargarlas en tiempo de ejecución, y corre el dorado, la cobertura y los metamórficos sobre los ejemplos de HL7. Necesita red |
| `make gendefs` | Regenera `definitions/data/` desde los packages oficiales |
| `make golden` | Regenera `testdata/golden/` (dorado de los ejemplos oficiales). Revisar siempre el diff |
| `make evidence` | Escribe `docs/evidence/<fecha>.md`, con el commit, los comandos y su resumen. Los registros de incremento enlazan este reporte, no copian cifras |
| `make check-server-diff` | Prueba diferencial contra el `Extractor` de `gofhir/server`. Usa la copia local de `go-fhir-server` en un worktree temporal y sin rama; no la modifica |
| `make check-hl7` | Sin Java: verifica que cada recurso generado tenga su veredicto de HL7 en `testdata/hl7/`, juzgado en el ambiente fijado: el jar de `scripts/validator.sha256`, los packages de `scripts/hl7-packages.sha256` y las divergencias de `testdata/hl7/divergences.json` (ADR-004). Lo corre CI |
| `make hl7` | Con Java: actualiza esos veredictos con `validator_cli` (`-no-http-access`), poda lo que ya no se genera y revalida los repro de las divergencias. Unos 11 minutos desde cero; con la caché de `.cache/hl7/`, cerca de un minuto |

## Estructura

| Ruta | Contenido |
| --- | --- |
| `definitions.go` | Interfaz `Definitions` y tipos `SearchParameter`, `Component` |
| `definitions/` | `Definitions` desde packages FHIR: embebidas (R4, R4B, R5) y `LoadPackages` en tiempo de ejecución |
| `cmd/gendefs`, `scripts/` | Generación de los datos embebidos y descarga de packages |
| `extractor.go`, `index.go` | `New`, `Extract`, `Unsupported` y los tipos del índice |
| `adr001.go`, `reference.go`, `normalize.go` | ADR-001 (tipos por tipo de parámetro: único lugar con nombres FHIR), ADR-002 (gramática de referencias) y la normalización de `string` |
| `internal/gen` | Generador de recursos de prueba desde `StructureDefinition` (solo para tests). Se migra a `go-fhir-mutator` (plan 001b §6). `catalog.go` es la ADR-003 |
| `testdata/` | Dorado por versión, `expected-gaps.json` (motivos escritos a mano) y corpus de fuzzing |
| `tools/serverdump`, `scripts/server-diff.sh` | El lado `server` de la prueba diferencial (no compila dentro de este módulo) |
| `docs/DESIGN.md`, `docs/plans/` | Diseño, decisiones y diferencias deliberadas con el `Extractor` de `server`; un plan por incremento, con su registro |
