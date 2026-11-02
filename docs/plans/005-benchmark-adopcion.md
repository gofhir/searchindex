# 005 — Benchmark y adopción por el núcleo

**Estado:** cerrado (01-11-2026), sin commit (§12). El usuario aprobó el plan ajustado (§8) y pidió retirar el diferencial con `server` (pieza G): «ahora todo se compara con el spec core». El code review convergió en la ronda 2 (§11).

Cierra la tajada 0 de la carta (`NUCLEO.md` §6): «005 benchmark y adopción por el núcleo preparada». El destino de `searchindex` es el núcleo, no `server` (decisión del usuario, 21-10-2026).

## 1. Revisión previa

### 1.1 Qué pide la carta

- **§3, «Adoptar una librería»:** se corren todas sus validaciones (tests, conformidad, comparaciones y benchmark) y el resultado queda en el registro.
- **§4:** antes de que el núcleo adopte una librería, se analiza en cuatro ejes (dinamismo, comparación, orden de la documentación, pruebas escritas), y el resultado queda como una **revisión fechada en su propio repo**.
- **§7:** el rendimiento se **genera desde mediciones**, con fecha; el registro enlaza el reporte y no copia cifras. La tabla de la carta todavía nombra al `Extractor` de `server` como rival de rendimiento, pero **no hay comparaciones con `server`** (decisión del usuario, 01-11-2026): esa fila de la carta se actualiza en este incremento.
- **`nucleo/LINEAMIENTOS.md`:**
  - §5 (línea 118): el modelo dinámico de `fhirpkg` (tajada 1) se acepta corriendo `BenchmarkExtractOfficialExamples` con ambos modelos. El benchmark tiene que aceptar cualquier `fhirpath.Model`.
  - §7 (línea 144): `Extract` corre **dentro de la transacción**, sin I/O, y se mide cuánto alarga el `FOR UPDATE` con recursos grandes.
  - §8.1 y fila 0 de la tabla de tajadas (línea 217): dos defectos de `definitions.LoadPackages` se corrigen en este repo. Toma la versión FHIR solo del primer package, sin validar que las IG coincidan. Ante una URL repetida gana el primero, al revés que `internal/gen` (gana el último, plan 001d §2.1).
  - D-1.1b: `fhirpkg` reemplaza `definitions.LoadPackages` en la tajada 3. La corrección de este incremento es la mínima: un contrato que `fhirpkg` herede, no un cargador nuevo.

### 1.2 Estado medido del repo

- **Benchmarks:** `BenchmarkExtractOfficialExamples` (solo R4, una iteración por ejemplo) y `BenchmarkCompositionRelation`. No hay benchmark por tamaño de recurso, ni concurrente, ni de construcción (`New` más las definiciones).
- **Concurrencia:** el comentario de `Extractor` dice «seguro para uso concurrente». Ningún test llama a `Extract` desde varias goroutines; `make check` corre con `-race` solo `TestCanonicalizerIsConcurrent` (plan 003).
- **Regla 5 en producción:** `internal/gen` tiene su guardián (`TestFHIRNamesOnlyInCatalog`, ADR-003). El paquete raíz no: la afirmación de que `adr001.go` es el único lugar con nombres FHIR no tiene test.
- **Synthea:** `TestSyntheaVolume` (opcional, `SEARCHINDEX_SYNTHEA`) mide volumen y errores, no rendimiento comparable.

### 1.3 `server` (`internal/storage/index/`, congelado)

No tiene benchmark del `Extractor`: sus benchmarks son de piezas (`BenchmarkExtractBasePath`, `BenchmarkIndexBuilder_WithExpressionRoot`, `BenchmarkComboExtractor_*`) sobre índices armados a mano. **Descartar:** no miden la extracción desde JSON. No hay comparaciones con `server` (decisión del usuario, 01-11-2026).

## 2. Alcance

| # | Pieza | Qué entrega |
| --- | --- | --- |
| B | Benchmarks | Por versión, por tamaño de recurso, concurrente (`RunParallel`) y de construcción (cargar definiciones y `New`), con tiempo, asignaciones y RSS. `BenchmarkExtractOfficialExamples` acepta cualquier `fhirpath.Model` (para `fhirpkg`). `make bench` escribe `docs/evidence/<fecha>-bench.md` |
| C | Concurrencia probada | `TestExtractIsConcurrent`: muchas goroutines sobre un `Extractor` compartido dan el mismo `Result` que la corrida secuencial. Entra en `make check` con `-race` |
| D | Contrato de `LoadPackages` | Versión FHIR: cada package es compatible con la del núcleo, o error. URL repetida con contenido distinto: error, nunca una elección silenciosa (§3.4) |
| E | Guardián de la regla 5 | `TestFHIRNamesOnlyInADR001`: ningún archivo de producción del paquete raíz fuera de `adr001.go` tiene literales con nombres FHIR (como `TestFHIRNamesOnlyInCatalog`) |
| G | Retiro del diferencial con `server` | Se eliminan `make check-server-diff`, `scripts/server-diff.sh`, `tools/serverdump`, `diff_server*_test.go`, `testdata/server-diff.json` y sus mutaciones y oráculos en `scripts/mutations.py`. La referencia de corrección es la especificación núcleo: los oráculos del repo y los ejemplos oficiales. Las filas de `searchindex` en la carta §7 y §10 se actualizan; el DESIGN §5 conserva la lectura de `server` (tomar, mejorar o descartar), que es revisión previa, no comparación |
| F | Revisión de adopción | `docs/revision/<fecha>-adopcion.md`: los cuatro ejes de la carta §4, cada afirmación con su comando o test. Las cifras se enlazan a los reportes, no se copian |

**Fuera:**

- HAPI como referencia de corrección, R12-2 (contenido en otro recurso) y el `:text` de R5: incremento propio de reference y token.
- `fhirpkg` y el retiro de `LoadPackages` (tajada 3, D-1.1b).
- El parser de valores de consulta y el matcher (tajada 3, D-3.1).
- Toda comparación con `server`, de rendimiento o de valores nuevos, y la migración de `server` (DESIGN §8): el destino es el núcleo.
- Umbrales de rendimiento que fallen la build: el benchmark es informativo hasta que el núcleo fije un presupuesto (tajada 2, el `FOR UPDATE`).

## 3. Diseño

### 3.2 Benchmarks propios (B)

- `BenchmarkExtract/{R4,R4B,R5}`: los ejemplos oficiales de cada versión; el de R4 conserva el nombre `BenchmarkExtractOfficialExamples` para no romper el criterio de `LINEAMIENTOS.md`.
- `BenchmarkExtractBySize`: los ejemplos en cuartiles de tamaño en bytes, más el recurso más grande de cada versión. Es lo que alarga el `FOR UPDATE`.
- `BenchmarkExtractParallel`: `RunParallel` con el mismo `Extractor`, para ver si la caché de expresiones o el mapa de `Unsupported` serializan.
- **Construcción en frío** (P-5): `definitions.R4()`, `R4B()` y `R5()` usan `sync.Once`, así que repetirlas en un mismo proceso mide la reutilización. Cada medición de construcción corre en un proceso nuevo (`go test -run` con un test de medición por versión, lanzado una vez por ronda) y reporta por separado: tiempo de cargar las definiciones, tiempo de `New`, heap retenido después de un GC y RSS máximo del proceso. La extracción se mide en otro proceso, para que su RSS no incluya la carga ni el calentamiento de otra medición.
- El modelo se inyecta con una función (`benchModel(version)`), para correr el mismo benchmark con el modelo dinámico de `fhirpkg`.
- **Medición:** calentamiento con una pasada completa (compila las expresiones) y varias rondas, porque el ruido entre corridas es de ±15 % (comentario de `BenchmarkExtractOfficialExamples`); el reporte da la mediana y el rango, sin `benchstat`. El RSS máximo (`syscall.Getrusage`) es del proceso entero, así que se reporta solo junto a lo que ese proceso hizo.
- `make bench` corre todo y escribe `docs/evidence/<fecha>-bench.md`, con la versión de Go, `GOMAXPROCS`, el commit y las versiones de `fhirpath` y `models`. Sin umbrales: sirve para comparar `searchindex` consigo mismo (versiones de dependencias, el modelo de `fhirpkg`).

### 3.3 Concurrencia (C)

`TestExtractIsConcurrent`, en R4, R4B y R5, **sin packages** (P-3: `make check` no define `SEARCHINDEX_PACKAGES` y un test con packages se saltaría). Usa las definiciones embebidas y recursos escritos a mano en el test que ejercitan todo el estado compartido del `Extractor`:

- la caché de expresiones, fría al empezar;
- `resolve()` (referencias contenidas y relativas en expresiones con `where(resolve() is ...)`);
- el canonicalizador real de `ucum/`;
- las escrituras de `Unsupported` (un valor de un tipo que el parámetro no admite) mientras otras goroutines leen `Unsupported()`;
- zonas horarias distintas por llamada (`loc`).

El esperado es la corrida secuencial con un `Extractor` nuevo. 8 goroutines arrancan juntas con una barrera y extraen en órdenes distintos con un `Extractor` compartido; cada `Result` es igual al esperado (`reflect.DeepEqual`) y `Unsupported()` también. Corre con `-race` en `make check`; se mide su costo antes de agregarlo.

### 3.4 Contrato de `LoadPackages` (D)

**Versión FHIR** (P-1). Medido en los packages de `.cache/packages`: `hl7.fhir.r4.core`, `r4.examples` y `r4.expansions` 4.0.1 no declaran `fhirVersions`; los de R4B y R5 y las IG (`uv.extensions*`, `terminology*`, `xver-extensions`) sí, con una sola versión cada uno.

- El primer package es el núcleo y fija la versión: su `fhirVersions` o, si no lo declara, su propia `version` (el caso de los packages núcleo de R4, que es lo que hace hoy `manifest`).
- Cada package posterior es compatible si la versión del núcleo pertenece a su `fhirVersions`, comparando mayor y menor (4.0.0 y 4.0.1 son la misma serie). Un package sin `fhirVersions` solo se acepta si es de la familia del núcleo (`hl7.fhir.r4.*` con la misma `version`); cualquier otro es error.
- Una IG multiversión (`fhirVersions` con varias) se acepta si alguna coincide.
- Tests con núcleo, IG y expansiones reales en R4, R4B y R5, y con manifiestos sintéticos para los casos de error.

**URL repetida** (P-2; decisión del usuario, 01-11-2026). Medido con `.cache/packages`: el núcleo R4 4.0.1 y `hl7.fhir.uv.extensions.r4` 5.2.0 comparten 13 URL de SearchParameter, todas con contenido distinto (`codesystem-extensions-CodeSystem-*`, `valueset-extensions-ValueSet-*`, `patient-extensions-Patient-{age,birthOrderBoolean,mothersMaidenName}`). En el núcleo son `draft` y, por ejemplo, `Patient-age` no tiene expresión; en la IG son `active` (`Patient.birthDate`). En R4B, esas IG se rechazan por versión. En R5, el núcleo no repite URL con las IG; `uv.extensions.r5` 5.2.0 y `uv.extensions` 5.3.0 comparten 19. `terminology*` y `xver-extensions` no traen SearchParameter. Hoy gana el primero en silencio.

Regla: la cascada de canónicos de `LINEAMIENTOS.md` §4.2 (línea 116), recortada a lo que este incremento necesita:

1. contenido idéntico: se conserva uno;
2. `status`: `active` gana sobre `draft`, y `draft` sobre `retired` o `unknown`;
3. `version`: gana la mayor, si las dos son semver; si alguna no lo es y difieren, error;
4. el publicador y `lastUpdated` de la cascada no se aplican todavía: si los pasos 2 y 3 empatan, es error con la URL y los dos packages.

`Set.Overrides()` lista cada decisión (URL, package que queda, package descartado, paso que decidió). En los 13 casos de R4 gana la IG. Esto contradice la línea 117 de los lineamientos («un IG no pisa un parámetro del núcleo»); la contradicción se anota en los lineamientos para `fhirpkg`, que guardará todas las versiones (D-1.1b). Tests con los packages reales (R4 núcleo + `uv.extensions.r4`: 13 decisiones, `Patient-age` con expresión) y con manifiestos sintéticos para cada paso y el empate.

`internal/gen` mantiene «gana el último» para ValueSet y CodeSystem (plan 001d §2.1): es solo de tests, para terminología, y su lista de reemplazos ya es visible (`Overrides`). Queda registrado en el DESIGN §3 como diferencia deliberada, con la referencia a §4.2 de los lineamientos y a D-1.1b.

### 3.5 Guardián de la regla 5 (E)

Como `TestFHIRNamesOnlyInCatalog`: escanea los literales de los `.go` de producción del paquete raíz y de `ucum/` y `datebounds/`, fuera de `adr001.go`. Una lista de literales de formato permitidos, escrita a mano. Cada literal que no esté en la lista falla con su posición. Si aparecen nombres FHIR fuera de `adr001.go`, se informan al usuario antes de moverlos (pueden necesitar un ADR).

### 3.6 Revisión de adopción (F)

`docs/revision/<fecha>-adopcion.md`, con los cuatro ejes de la carta §4:

- **Dinamismo:** qué sale de los packages y qué está escrito, con el enlace a ADR-001, ADR-002 y el guardián (E).
- **Comparación:** las referencias de la carta §7 y su estado: oráculos de la especificación (verdes), HAPI pendiente. El rendimiento, enlazado al reporte de B.
- **Documentación:** que `README`, `CLAUDE.md`, DESIGN y ADR describan el estado real; los ADR aceptados con su verificación.
- **Pruebas escritas:** las reglas de evidencia del §10, con el enlace a las mutaciones.
- **Lo que el núcleo necesita saber:** el contrato de `Extract` (sin I/O, concurrente, la zona del tenant, qué es error y qué advertencia), lo que no hace (hashes, combos) y los pendientes.

## 4. Tests y fuentes de datos

| Test | Fuente | Qué prueba |
| --- | --- | --- |
| `TestExtractIsConcurrent` | Definiciones embebidas y recursos escritos a mano, R4, R4B, R5 | C |
| `TestLoadPackagesVersion`, `TestLoadPackagesDuplicateURL` | Manifiestos sintéticos escritos por el test, más los packages reales en R4, R4B y R5 | D |
| `TestFHIRNamesOnlyInADR001` | Código fuente | E |
| `Benchmark*` | Ejemplos oficiales y generados; Synthea opcional | B (informativo) |

**Mutaciones** (en `scripts/mutations.py`):

- quitar el lock de `Unsupported` y el de cualquier otro estado compartido de `Extract` (C, con `-race`);
- `LoadPackages` sin la comprobación de versión, aceptando un package sin `fhirVersions` de otra familia, y conservando la primera o la última de una URL repetida (D);
- un literal FHIR nuevo fuera de `adr001.go` (E).

## 5. Criterio de salida

- `make check` en verde, con `TestExtractIsConcurrent` bajo `-race`, D y E.
- `make check-packages` y `make check-hl7` en verde (P-6): el contrato de D puede cambiar los datos embebidos y los dorados sin que `make check` lo vea. Sus reportes, en `make evidence`.
- `make bench` escribe su reporte, con las tres versiones.
- La fila de `searchindex` en la carta §7 sin `server` (ni como referencia ni como rival).
- G hecho: `grep -rn server-diff\|serverdump\|TestDiff` sin resultados fuera de `docs/plans` y `docs/evidence` (historial), y `make mutations` sin mutaciones del diferencial.
- La revisión de adopción, fechada, con cada afirmación enlazada a un comando, test o reporte.
- Las mutaciones nuevas, detectadas, y la corrida completa en verde.
- DESIGN, `CLAUDE.md` y el punto de reanudación al día.

## 6. Dependencias nuevas

Ninguna. El RSS sale de `syscall.Getrusage`; las estadísticas, de la biblioteca estándar.

## 7. Excepciones a la regla 5

Ninguna prevista. Si E encuentra nombres FHIR fuera de `adr001.go`, cada uno se mueve a la ADR-001 o se documenta.

## 8. Ronda adversarial (Codex, 01-11-2026)

Sobre la versión del plan que todavía tenía la pieza A (benchmark contra `server`), retirada por decisión del usuario antes de recibir los hallazgos.

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| P-1 | Alta | El contrato de versión exigía `fhirVersions`, que los packages R4 oficiales no declaran; faltaban IG multiversión | **Aceptado**, verificado con una sonda sobre los manifiestos de `.cache/packages`. §3.4 |
| P-2 | Alta | «Gana el último» contradice `LINEAMIENTOS.md` §4.2 (un IG no pisa un parámetro del núcleo) y puede perder una definición que un `canonical\|version` necesita | **Aceptado**, verificado en `LINEAMIENTOS.md` líneas 116-117. La medición mostró 13 repeticiones reales en R4; el usuario eligió la cascada de canónicos (estado, versión; empate es error). §3.4 |
| P-3 | Media | El test de concurrencia dependía de los packages, que `make check` no tiene, y no aseguraba ejercitar `resolve()`, el canonicalizador ni `Unsupported` | **Aceptado.** Recursos escritos a mano con definiciones embebidas, barrera de arranque y lectores de `Unsupported()`. §3.3 |
| P-4 | Media | Igualar `fhirpath` y `models` no iguala el trabajo de `server` | **No aplica:** la pieza A salió del plan |
| P-5 | Media | `sync.Once` y el RSS máximo del proceso falsean la medición de construcción y memoria | **Aceptado**, verificado (`definitions.go:41`). Construcción en frío en procesos nuevos y métricas separadas. §3.2 |
| P-6 | Media | El criterio de salida no exigía `check-packages` ni `check-hl7` | **Aceptado.** §5 |

## 9. Registro de implementación (01-11-2026)

**Medición de duplicados (D).** Con `.cache/packages`, el núcleo R4 y `uv.extensions.r4` comparten 13 URL de SearchParameter, todas con contenido distinto; el usuario eligió la cascada de §3.4. Mediciones nuevas al implementar, con los packages de ejemplos que la primera sonda no leyó: `hl7.fhir.r4.examples` repite los 1.400 SearchParameter del núcleo (idénticos en lo que se indexa: solo difiere `text`), y `hl7.fhir.r4b.examples` repite 25, 21 de ellos con `version` `4.3.0-cibuild` contra `4.3.0` del núcleo: gana el núcleo por semver (release sobre prerelease). R5 sin diferencias. Ninguna combinación real termina en error.

**D.** `definitions/packages.go`: versión FHIR del núcleo y compatibilidad por serie, cascada de URL repetida y `Set.Overrides()` (campo `Data.Overrides`, no se embebe). Tests: `TestLoadPackagesVersionSynthetic`, `TestLoadPackagesDuplicateURL` (paquetes sintéticos, un caso por paso y por empate) y `TestLoadPackagesRealSets` (R4, R4B y R5 reales, con las 13 decisiones de R4). Los datos embebidos no cambian. Nota en `LINEAMIENTOS.md` junto a la línea 117. DESIGN §3.

**G.** Retirados `make check-server-diff`, `scripts/server-diff.sh`, `tools/serverdump`, `diff_server*_test.go` y `testdata/server-diff.json`; `scripts/evidence.sh` ya no corre el diferencial. `TestWriteGeneratedForServerDiff` salió con su archivo; `generatedInputs` (lo usa `TestSourceCompleteness`) pasó a `generated_test.go`. En `scripts/mutations.py`, F3, F4, F60 a F64 y los oráculos `TestDiff*`. CLAUDE.md, DESIGN §5 y §7, las ADR-001 y 002 y la fila de `searchindex` de `NUCLEO.md` §7 actualizados.

**C.** `TestExtractIsConcurrent` (`concurrency_test.go`): 8 goroutines con barrera, órdenes distintos, 5 zonas, 2 lectores de `Unsupported()`, recursos a mano de R4, R4B y R5 con definiciones embebidas. Entra en `make check` con `-race`.

**E.** `TestFHIRNamesOnlyInADR001` (`fhirnames_test.go`): raíz, `ucum/` y `datebounds/`. Literales con nombres FHIR fuera de `adr001.go`, hoy, (lista `grammarLiterals`, cada uno con su fuente): `"resourceType"` (`extractor.go`, json.html), `"_history"`, `"urn:uuid:"` y `"urn:oid:"` (`reference.go`, gramática de la ADR-002). El usuario decidió (01-11-2026) dejarlos junto al código que los usa: no son tipos por tipo de parámetro (ADR-001). La ADR-002 lo registra.

**B.** `bench_test.go` (`BenchmarkExtract`, `BenchmarkExtractBySize`, `BenchmarkExtractParallel`, `BenchmarkExtractOfficialExamples` intacto, `benchModel` inyectable), `bench_construct_test.go` (construcción en frío), `scripts/bench.sh` y `scripts/bench_report.py`; `make bench`. Reporte: `docs/evidence/2026-11-01-1527-bench.md`.

**Mutaciones nuevas** (verificadas con `scripts/mutations.py` por prefijo, las 20 detectadas): A1 a A5 (concurrencia, con `-race`: `RACE_ORACLES` corre aparte y solo cuenta como detección un `WARNING: DATA RACE` o un `fatal error: concurrent map`, que mata el proceso sin línea `--- FAIL`; ver §10, R1-4), L1 a L13 (`LoadPackages`) y J1 y J2 (regla 5). Falta la corrida completa.

**Costo en `make check`.** `TestExtractIsConcurrent` con `-race`: unos 2,6 s y 160 MB de RSS (binario ya compilado); los tests nuevos de `definitions` y el guardián, menos de 1 s. `make check` completo: 8 s y 629 MB de RSS (el de `go test`, con la compilación). `make bench`: unos 7 minutos.

**Verificación.** `make check`, `make check-packages` y `make check-hl7` en verde; `make bench` escribe su reporte. Falta `make evidence`.

**Recurso más grande.** El recurso más grande de cada versión es `Bundle-resources.json` (35 a 43 MB, medido en los packages). Su extracción es dos órdenes de magnitud más lenta que el cuartil superior, con pocas asignaciones (reporte de bench): el costo crece con los bytes que se leen, no es una anomalía. Es lo que alarga el `FOR UPDATE` en la tajada 2.

**F.** Revisión de adopción en `docs/revision/2026-11-01-adopcion.md`, escrita por Opus. Encontró dos brechas para el núcleo: no hay `README`, y el CI (`make ci`) existe pero el repo no tiene remoto, así que los ADR siguen «Propuestos».

## 10. Code review, ronda 1 (Codex, 01-11-2026)

Cuatro hallazgos de severidad media, todos reproducidos (`.review005/` de la copia de Codex) y corregidos.

| # | Hallazgo | Verificación | Corrección |
| --- | --- | --- | --- |
| R1-1 | La cascada de URL repetida dependía del orden de los packages: dos `draft` empatadas antes de una `active` fallaban; en otro orden pasaban | `TestReview005Order` falló | `ReadPackages` reúne los candidatos de todos los packages y `resolveURL` decide después: los idénticos cuentan como uno; entre los de máximo status gana la mayor versión semver; error si dos distintos empatan en versión o si hay una versión no semver y difieren. `Overrides` lista cada descartado (`identical`, `status` o `version`) en orden determinista; el conservado de un grupo idéntico es el de menor `nombre@versión`. Test: `TestLoadPackagesOrderIndependent` (todas las permutaciones de IG sintéticas, con el caso de Codex). Consecuencia: los packages `examples` y `expansions` de R4 ahora figuran también como descartados por `status` cuando una guía gana; `TestLoadPackagesRealSets` los excluye |
| R1-2 | `compareSemver` aceptaba `1.0.0-01` y saturaba números mayores que uint64 (empate falso) | `TestReview005Semver` falló | SemVer 2.0.0 estricto (sin ceros a la izquierda, tampoco en el prerelease); los números se comparan por longitud y luego lexicográficamente; precedencia de la §11. Test de tabla `TestCompareSemver` (los ejemplos de semver.org §11 en orden, los de Codex, build, inválidos) |
| R1-3 | El guardián saltaba todo literal que empezara con `json:`, así que ``const x = `json:Patient.birthDate` `` pasaba | Reproducido | Extracción con `go/parser`: solo se saltan `ast.ImportSpec` y `ast.Field.Tag`; todo otro `STRING` se revisa. `TestStringLiteralsGuard`, con un fuente sintético |
| R1-4 | `race_run` contaba como detección cualquier salida distinta de cero tras `=== RUN`, aunque fuera de infraestructura | La sonda con `fatal error: newosproc` devolvía una detección | Solo `WARNING: DATA RACE` o `fatal error: concurrent map` cuentan; lo demás es «INFRASTRUCTURE ERROR», sin detección ni caché (como «DOES NOT COMPILE»). Sonda adaptada: infraestructura, carrera, map (escritura y lectura), `--- FAIL` y pass dan lo esperado |

**Mutaciones nuevas** (verificadas con `scripts/mutations.py` por prefijo; L1 a L16, J1 a J3 y A1 a A5, todas detectadas): L14 (empate comprobado por pares en orden de lectura, R1-1), L15 (acepta ceros a la izquierda, R1-2), L16 (compara con uint64 truncado, R1-2), J3 (el guardián vuelve a saltar `json:`, R1-3). L3, L4, L5, L7, L8, L9 y L12 se reescribieron sobre `resolveURL`/`compareNum`. Los oráculos nuevos entran en `ORACLES`. No hay mutación para R1-4 (es del arnés; lo cubre la sonda).

**Verificación.** `make check` y `make check-packages` en verde. Falta la corrida completa de mutaciones y la ronda 2.

## 11. Code review, ronda 2 (Opus, 01-11-2026)

Revisor Opus, por excepción del usuario: Codex agotó su límite hasta el 04-11-2026. Sin hallazgos medios: converge. Cuatro bajos, corregidos.

| # | Hallazgo | Corrección |
| --- | --- | --- |
| R2-1 | En un grupo de definiciones idénticas el representante era el package de menor id: una guía `de.basisprofil.r4` con copia idéntica de un SearchParameter del núcleo dejaba `Overrides {Kept: la guía, Dropped: hl7.fhir.r4.core, Step: identical}` | `resolveURL` ordena primero el package que viene primero en la lista (el núcleo) y después por id; el representante de un grupo idéntico es el más temprano y el resultado sigue sin depender del orden de las guías entre sí. Test: `TestLoadPackagesIdenticalKeepsCore` (guía sintética `aa.guide`, de id menor que el núcleo) |
| R2-2 | Ningún test exigía que los descartados idénticos de un grupo perdedor quedaran en `Overrides` | Caso «two identical drafts and an active» en `TestLoadPackagesOrderIndependent`, con los `Dropped/Step` esperados en todas las permutaciones |
| R2-3 | El orden de `Overrides` no se verificaba | Caso «order of overrides by Dropped»: grupos perdedores {b, d} y {c}; sin el orden por `Dropped`, d iría antes que c. Se compara la lista exacta |
| R2-4 | Un INFRASTRUCTURE ERROR se sumaba a «Undetected» en el reporte de `scripts/mutations.py` | Lista aparte «Infrastructure errors»; la corrida sigue fallando (código 1) |

**Mutaciones nuevas** (verificadas por prefijo con `scripts/mutations.py`, detectadas): L17 (representante por menor id, R2-1), L18 (los idénticos perdedores no se registran, R2-2), L19 (sin orden por `Dropped`, R2-3). `TestLoadPackagesIdenticalKeepsCore` entra en `ORACLES`. R2-4 es del arnés; no tiene mutación.

## 12. Cierre (01-11-2026)

- **Verificación final** (tras los bajos de la ronda 2): `make check`, `make check-packages` y `make check-hl7` en verde; `make mutations` completo, todas detectadas (`docs/evidence/2026-11-01-2130-mutations.md`); `make evidence` en `docs/evidence/2026-11-01-2201.md`; benchmarks en `docs/evidence/2026-11-01-1527-bench.md`.
- **Revisión de adopción:** `docs/revision/2026-11-01-adopcion.md`.
- **Revisores:** ronda adversarial y ronda 1 con Codex; ronda 2 con un subagente Opus independiente, por excepción del usuario (Codex agotó su límite de uso hasta el 04-11-2026).
- **Criterio de salida (§5):** cumplido. La fila de `searchindex` en `NUCLEO.md` §7 quedó sin `server`.
- **Pendientes para el núcleo:**
  - ~~un `README` con la API, el contrato de `Extract` y un ejemplo~~: hecho el 01-11-2026 (`README.md`, `example_test.go`);
  - publicar el repo para que CI corra `make ci` y los ADR pasen a «Aceptados»;
  - el incremento de reference y token: recurso contenido en otro recurso (R12-2, ADR-002) y el `:text` de R5 sobre `display`;
  - `fhirpkg` reemplaza `LoadPackages` en la tajada 3 (D-1.1b), heredando la cascada y `Overrides()`.
