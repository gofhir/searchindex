# Plan 008 — El intervalo de un valor de fecha, exportado

**Estado:** v2 (17-11-2026), después de la ronda adversarial del §5. Aprobado por el usuario el 17-11-2026. Los cambios de la v2 están marcados con «v2».
**Origen:** plan 005 de `gofhir/paitoserver` (historial), decisión D1 del usuario (17-11-2026): `_at` usa la aritmética de fechas de esta librería (ADR-008) en lugar de una segunda implementación. La tajada 3 (búsqueda) usará lo mismo para los valores de los parámetros `date`.

## 0. Revisión previa

- **Hoy:** la aritmética está en `date.go` sin exportar: `moment` (los campos de calendario, la precisión y el offset) y `moment.expand(loc)`, que da un `span` con tres fallas posibles (`noDay`, `noTime`, `zoneErr`). `Extract` llega a ella por `momentOf`, que lee un valor de `fhirpath`, y `primitiveRange` traduce las fallas a advertencias. `datebounds` sí está exportado, pero solo da los límites de días locales.
- **`gofhir/server`** (congelado): `parseAtParam` probaba layouts de Go en la zona configurada. No tiene la regla del día local (DST a medianoche, medianoche repetida, días que no existen): **descartar**.
- **Especificación:** la gramática de un valor de búsqueda es prosa (R4 search.html §3.1.1.4.7, R5 §3.2.1.5.7): «yyyy-mm-ddThh:mm:ss[Z|(+|-)hh:mm]», precisión desde la izquierda, minutos obligatorios si hay hora, segundos opcionales, zona recomendada («SHOULD»); sin zona, la del servidor. **No coincide con la regex de `dateTime`** (que exige segundos con hora y zona con hora), y tampoco con la gramática de `fhirpath` (que acepta `2015T`). Por eso **la gramática no entra en esta librería**: es del que interpreta la consulta (el núcleo), que ya tiene que leerla para la búsqueda. Aquí se exporta solo la aritmética, que es lo que ADR-008 decide.

## 1. Decisiones

1. **API nueva**, sin cambiar la existente:
   ```go
   // DateValue es un valor de fecha ya descompuesto: sus campos de calendario,
   // su precisión y, si lo trae, su offset.
   type DateValue struct {
       Year, Month, Day                      int
       Hour, Minute, Second, Millisecond     int
       Precision                             Precision
       HasZone                               bool
       OffsetMinutes                         int
   }
   // Range da el intervalo [Start, End) del valor según ADR-008.
   func (v DateValue) Range(loc *time.Location) (DateRange, error)
   ```
   - `Range` convierte a `moment` y llama a `expand`: **el mismo camino que `Extract`**, sin copia.
   - Errores, distinguibles con `errors.Is`: `ErrInvalidDateValue` (campos fuera de rango, una precisión `None`, o campos más finos que la precisión con valor distinto de cero), `ErrNoLocalTime` (la hora local no existe), `ErrNoLocalDay` (el día no existe en la zona) y `ErrZoneData` (la base de zonas no da los límites, golang/go#81583). Son las tres fallas de `span` más la validación de la entrada.
   - v2 (hallazgo 2): `Precision` `Hour` y `Minute` son **capacidad aritmética**, como en ADR-008, no formas FHIR válidas. La búsqueda admite minutos sin segundos («Time can consist of hours and minutes with no seconds»), pero exige los minutos si hay hora («the minutes SHALL be present if an hour is present», R4, R4B y R5): rechazar la hora sola es del consumidor, que valida la gramática. `Range` no es un validador FHIR, y su documentación lo dice. Se actualiza también el comentario de `Precision` en `index.go`.
   - v2 (hallazgo 4): **contrato de los errores.** La validación de la entrada va primero (`ErrInvalidDateValue`). Después, la falla depende de la precisión: con precisión de día, mes o año, un día que no existe en la zona da `ErrNoLocalDay`; con hora, la misma fecha da `ErrNoLocalTime`, porque lo que no existe es la hora local (medido: Apia, 2011-12-30). `ErrZoneData` es una falla de la base de zonas, no de la entrada: el consumidor responde 500 y no 400. Con error, el `DateRange` devuelto es el cero. Cada error tiene su test con `errors.Is` y su mutación.
   - v2 (hallazgo 5): **`Extract` no cambia.** La validación nueva vive solo en `Range`; `Extract` sigue entrando por `momentOf` → `expand` como hoy, con sus pérdidas conocidas (`2020T10:30:00Z`), sus advertencias y el día inexistente como límite de un `Period`. Tests de regresión fijan esos tres comportamientos.
   - Sin zona y con `loc` nil, UTC, como `Extract`.
2. **Validación por precisión** (v2, hallazgo 1: la v1 exigía mes y día aunque la precisión fuera año, y `momentOf` da mes y día 0 para `2020`). Precisiones admitidas: `Year`, `Month`, `Day`, `Hour`, `Minute`, `Second` y `Millisecond`; `None` u otro valor es `ErrInvalidDateValue`. Los campos hasta la precisión tienen que estar en rango: año 1–9999 (la regex de `dateTime`), mes 1–12, día válido del mes en el calendario proléptico gregoriano (sin normalizar: el 31-02 es error, no el 03-03), hora 0–23, minuto 0–59, segundo 0–60 (el 60 se trata como en ADR-008), milisegundo 0–999. Los campos más finos que la precisión tienen que ser 0. Offset entre −14:00 y +14:00; con `HasZone` falso, `OffsetMinutes` tiene que ser 0.
   - v2 (hallazgo 6): **límites de la salida**, documentados y probados: el año 0001 empieza en `time.Time{}` (UTC) y el 9999 termina en el año 10000. `9999-12-31T23:59:60Z` es válido aquí y su intervalo termina después del 10000, aunque `fhirpath` rechace ese texto: es una divergencia deliberada (aquí no hay texto) y queda escrita.
3. **ADR-008:** se agrega a «Verificación» el test del §2, y una línea en «Decisión»: el intervalo de un valor descompuesto está exportado y es el mismo cálculo.
4. **Sin dependencias nuevas.**

## 2. Tests

1. **Equivalencia con `Extract`** (metamórfico). v2 (hallazgo 3): **comprueba el adaptador, no la aritmética**, porque las dos rutas terminan en `expand` y un defecto compartido conserva la igualdad. El `DateValue` se construye desde el texto con un lector propio del test, no con `momentOf`, y el dominio es el común: los valores que `Extract` indexa sin pérdida conocida. para cada valor de fecha de los corpus que ya usan los oráculos de fechas (`testdata/hl7/date-forms-*.jsonl` y los ejemplos oficiales de los tres packages, con `make check-packages`), el `DateRange` que da `Extract` es igual al de `DateValue.Range` construido desde el mismo texto, en UTC y en tres zonas con DST (Santiago, Habana, Apia). Lo que `Extract` rechaza con `noTime`, `noDay` o `zoneErr`, `Range` lo rechaza con el error que corresponde.
2. **Casos de la especificación**, a mano y citados: «2013-01-10» cubre de las 00:00 del 10 a antes de las 00:00 del 11 (R4 §3.1.1.4.7); hora y minuto sin segundos da un minuto; el segundo intercalar; un valor con zona ignora `loc`.
2b. v2 (hallazgo 3): **esperados externos por precisión**, escritos a mano: cada precisión de año a milisegundo, una fracción, offsets positivos y negativos (`+14:00`, `-12:00`, `+05:30`), una hora repetida y una que no existe. Son los que tienen que fallar cuando se inyecta un defecto en la aritmética compartida (§3).
3. **Zonas:** los casos de `datebounds` (DST a medianoche en Chile, medianoche repetida en Cuba, Samoa 30-12-2011, Phoenix 1944) a través de `Range`, con sus valores esperados escritos a mano.
4. **Validación:** cada campo en su borde y uno fuera; precisión `None`; un campo más fino que la precisión distinto de cero.
4b. v2: **límites de la salida** (§1.2) y **errores**: cada uno con `errors.Is`, incluido `ErrZoneData` (con el borde de `TestZoneBoundsDefectEdges`, Chicago 30-12-2040) y la clasificación por precisión de Apia.
4c. v2 (hallazgo 5): **regresión de `Extract`**: `2020T10:30:00Z` se sigue indexando sin advertencia (pérdida conocida), las advertencias de forma inválida siguen, y un `Period` con un límite en el día que no existe sigue empezando el día siguiente.
5. **Fuzzing:** `FuzzDateValueRange`: ningún pánico; si no hay error, `Start < End` salvo con el día que no existe (que es error), y `Range` en UTC de un valor con zona no depende de `loc`.
6. **Ejemplo** en `example_test.go` y en el README.

## 3. Mutaciones

| Mutación | Debe detectarla |
| --- | --- |
| `Range` con una copia de la aritmética que ignora la medianoche repetida | 1, 3 |
| `HasZone` ignorado | 1, 2, 5 |
| `ErrNoLocalDay` devuelto como intervalo vacío sin error | 1, 3 |
| validación que acepta el mes 13 o el offset +15:00 | 4 |
| precisión `Minute` tratada como `Hour` | 2, 2b |
| v2: defecto en la aritmética compartida (ancho del milisegundo igual al del segundo) | 2b (y **no** 1, que es el adaptador) |
| v2: signo del offset invertido | 2b, 5 |
| v2: precisión devuelta distinta de la de entrada | 2b |
| v2: `OpenStart` u `OpenEnd` verdaderos | 2b |
| v2: calendario inválido normalizado (31-02 como 03-03) | 4 |
| v2: `ErrNoLocalTime` y `ErrNoLocalDay` intercambiados, o `ErrZoneData` como `ErrInvalidDateValue` | 4b |
| v2: la validación nueva aplicada también en `Extract` | 4c |

## 4. Fuera del 008

- La gramática de un valor de búsqueda y sus prefijos (núcleo, tajada 3; para `_at`, plan 005 de `paitoserver`).
- Cambiar `Extract` o `momentOf`.

## 5. Registro

### 5.1 Ronda adversarial del plan v1 (Codex, `task-mwkpc6ix-rhyt4a`, 17-11-2026)

Salida: `/Volumes/dev/tmp/codex-si008-adv1.md`. Codex corrió `go test ./...` en verde y sondas dirigidas (zonas, Apia, extremos), sin `make check-packages`.

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| 1 | alta | Validación que exige mes y día aunque la precisión sea año; precisiones fuera de rango sin definir; offset con `HasZone` falso | **Aceptado.** Validación por precisión (§1.2) |
| 2 | media | La búsqueda **no** admite la hora sin minutos | **Aceptado.** `Hour` es capacidad aritmética; rechazarla es del consumidor (§1.1) |
| 3 | media | La equivalencia con `Extract` es circular como prueba de la aritmética | **Aceptado.** Se acota al adaptador, con esperados externos por precisión y una mutación de la aritmética compartida (§2.1, §2.2b, §3) |
| 4 | media | Errores sin contrato: Apia da `noDay` con día y `noTime` con minuto; `ErrZoneData` sin test | **Aceptado.** Contrato por precisión, precedencia y cero con error; tests y mutaciones (§1.1, §2.4b) |
| 5 | media | Compartir el cálculo no debe cambiar `Extract` | **Aceptado.** La validación vive solo en `Range`; regresiones fijadas (§1.1, §2.4c) |
| 6 | media | Extremos de la salida (0001, 9999, segundo 60 en 9999-12-31) | **Aceptado.** Documentados y probados (§1.2) |


### 5.2 Aprobación (17-11-2026)

El usuario aprobó el plan v2. Lo implementa un subagente Sonnet.

### 5.3 Implementación (17-11-2026, subagente Sonnet)

**Qué quedó.** `datevalue.go` (`DateValue`, `Range`, los cuatro errores y `validate`); el comentario de `Precision` en `index.go`; los tests de `datevalue_test.go` (§2: 1, 2, 2b, 3, 4, 4b, 4c y 5; el 6 está en `example_test.go` y en el README); ADR-008 («Decisión» y «Verificación») y su inventario en `adr_test.go`; 16 mutaciones `DV1` a `DV16` en `scripts/mutations.py`, con `TestDateValue|FuzzDateValueRange` en `ORACLES`. `date.go`, `momentOf` y `Extract` no cambiaron.

**Tests.** `TestDateValueMatchesExtract` (45 textos distintos: las formas y los pares de Period de `testdata/hl7/date-forms-*.jsonl`, las tablas `dateForms` y `periodPairs` y unos casos de borde; en UTC y tres zonas, en las tres versiones), `TestDateValueMatchesExtractOfficialExamples` (los valores con forma de fecha de los ejemplos oficiales: unos 1.100 distintos por versión, 4 zonas; necesita packages), `TestDateValueSpecCases`, `TestDateValuePrecisionsAndOffsets`, `TestDateValueZones`, `TestDateValueValidation`, `TestDateValueOutputLimits`, `TestDateValueErrors`, `TestDateValueExtractUnchanged`, `FuzzDateValueRange`. Duración medida: los tests de `DateValue` sin packages, 0,6 s en total; con packages, los ejemplos oficiales añaden unos 5 s (casi todo es leer los `.tgz`) y 0,5 GB de RSS en el proceso de test.

**Desviaciones y hallazgos.**
1. **Cláusula muerta.** La v2 del §1.1 pedía clasificar por precisión (`noDay` con hora da `ErrNoLocalTime`). `expand` ya devuelve `noTime` con hora, y `noDay` solo existe con día, mes o año, así que la cláusula `s.noDay && m.hasTime()` era inalcanzable: la mutación que la quitaba salía sin detectar (mutante equivalente, corrida `2026-11-17-1027`, descartada). Se quitó la cláusula; el contrato del §1.1 se cumple igual y la mutación `DV15` pasó a ser «una hora en el día que no existe da `ErrNoLocalDay`».
2. **Guardián de la regla 5.** `TestFHIRNamesOnlyInADR001` marca todo literal de cadena de un archivo de producción fuera de `adr001.go`. Los literales de `datevalue.go` (los cuatro mensajes de error, dos formatos y los nombres de campo `year`, `offset`, `precision`, `offset without a zone`) se agregaron a la lista de formato de `fhirnames_test.go`, que es el camino que el propio test indica; ninguno es un nombre FHIR.
3. **Prefijo de las mutaciones.** `D1`..`D16` y `W1`..`W4` ya existen en `mutations.py` (los ids se eligen por el prefijo antes del primer guion), así que las nuevas son `DV1`..`DV16`.
4. **Lector del test 1.** El test usa su propio lector de la gramática de `dateTime` (regex), y rechaza los valores fuera de ella (`2020T10:30:00Z`, `2020T`), que son la pérdida conocida de `fhirpath`: quedan fuera del dominio común, como pedía el plan, y los fija `TestDateValueExtractUnchanged`.
5. `HasZone` con precisión de año, mes o día se acepta (el offset desplaza el límite del día local); el plan no lo decía.

**Mutaciones (16, todas detectadas).** `docs/evidence/2026-11-17-1033-mutations.md`. El defecto de la aritmética compartida (`DV7`, el ancho del milisegundo igual al del segundo) lo detecta `TestDateValuePrecisionsAndOffsets` (2b); medido a mano, **el test 1 no lo detecta**, ni con los ejemplos oficiales, como esperaba el plan; el que figura primero en el reporte, `TestDateFormSubstitution`, es otro oráculo preexistente.

**Verificación.** `make check` en verde (14 s). `make check-packages`: ver la entrada de `docs/plans/README.md`.


### 5.4 Code review (Codex, 17-11-2026) y cierre

Las tres rondas dejaron solo hallazgos de cobertura de tests: ninguna encontró un defecto de producción ni una regresión de `Extract`.

| Ronda | Tarea | Hallazgos | Corrección |
| --- | --- | --- | --- |
| 1 | `task-mwkqwing-jcoyzj` | (media) faltan minuto y segundo negativos; (baja) el comentario de `Hour`/`Minute` | Casos en `TestDateValueValidation`, DV17 y DV18; comentario y ADR-008 aclarados |
| 2 | `task-mwkr8lwl-mkmdl4` | (media) faltan campos negativos más finos que la precisión (el mutante `> 0` sobrevivía) | Seis casos, DV19 |
| 3 | `task-mwksa6so-pphahg` | (media) el caso de precisión mayor que el máximo no aislaba la condición; (media) falta el offset negativo sin zona | Caso con campos válidos y caso `-60` sin zona, DV20 y DV21 |

- **La ronda 3 no convergió.** El usuario eligió corregir sin abrir una ronda 4 (17-11-2026).
- **Mutaciones:** antes de las rondas 2 y 3 se corrió `make mutations` completo, sin ninguna sin detectar (`docs/evidence/2026-11-17-1058-mutations.md` y `-1127`). Las nuevas, DV17 a DV21, se detectan (`-1054`, `-1123` y `-1228`).
- **Suites:** `make check` en verde después de la última corrección. `make check-packages` en verde en la implementación. Los cambios posteriores son solo de tests que no usan packages.

**El 008 queda cerrado, sin commit.** Pendiente: el commit y la publicación (push y, quizás, un tag), que paitoserver necesita para dejar su `go.work` local. Lo decide el usuario.
