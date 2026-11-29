# ADR-008 — Lectura de los valores de fecha

**Estado:** Aceptado (22-10-2026). Su verificación corre en `make check` y `make check-packages`; evidencia en `docs/evidence/2026-10-22-1746.md`.
**Fecha:** 22-10-2026 · **Plan:** `docs/plans/002-fechas.md` §2 · **Decisión del usuario:** 22-10-2026 (`instant` como intervalo de su precisión)

## Contexto

- **R4 `search.html` §3.1.1.4.7 (R5 §3.2.1.5.8, mismo texto) define en prosa** qué cubre un parámetro `date` según el tipo del valor:
  - `date` y `dateTime`: el intervalo de su precisión;
  - `instant`: «an interval with an effective width of 0»;
  - `Period`: un intervalo al que le puede faltar un límite;
  - `Timing`: «only the outer limits matter».
- **`datatypes.html` define las formas válidas en prosa.** Las regex de los packages no alcanzan:
  - aceptan fechas fuera del calendario (`2020-02-30`);
  - la de `dateTime` de R5 deja opcional la zona, que la prosa exige con hora.
- **Ninguna `StructureDefinition` dice cómo convertir un valor en un intervalo**, ni cómo leer una fecha sin zona. Es una excepción a la regla 5 de `NUCLEO.md`, como la ADR-001.

## Decisión

### Intervalos

Cada valor da un intervalo semiabierto `[Start, End)` en UTC (`DateRange`).

| Valor | Intervalo | Precision |
| --- | --- | --- |
| Año, año-mes o día | Del primer instante cuya fecha local está en el período hasta el último, inclusive (`datebounds`) | Year, Month, Day |
| Hora con segundos | `[t, t + 1 s)` | Second |
| Hora con fracción | `[t, t + 1 ms)`, con la fracción truncada al milisegundo | Millisecond |
| `instant` | Igual que la hora: es el intervalo de su precisión | Second o Millisecond |
| Hora o minuto sin segundos (inválido) | `[t, t + 1 h)` o `[t, t + 1 min)` | Hour, Minute |
| `Period` | Desde `Start` de su `start` hasta `End` de su `end`; un límite sin valor queda abierto | None |
| `Timing` | La envolvente de cada `event` y de `repeat.boundsPeriod` | None |

- **El largo de la fracción no se valida por versión.** La regex de R5 admite de 1 a 9 dígitos (`(\.[0-9]{1,9})?`); las de R4 y R4B, cualquier largo. `searchindex` lee igual una fracción de 10 dígitos, truncada al milisegundo, y no advierte la forma inválida en R5. HL7 la rechaza en R5 (`TestHL7DateForms`; decisión del usuario, plan 002 §11.9, H2).
- **El milisegundo es la mayor precisión.** FHIRPath N1 define DateTime hasta el milisegundo y `fhirpath` guarda así la fracción. R5 search permite ignorar las fracciones («MAY»).
- **`instant`:** el «effective width of 0» se cumple a la precisión del sistema. Un punto `Start = End` sería un intervalo vacío y ninguna búsqueda lo encontraría.
- **El segundo intercalar** (`23:59:60`) es el segundo que sigue a `23:59:59` (datatypes.html: «gracefully»).

### Zonas

- **Un valor sin zona se lee en la zona de la llamada** (`Extract(…, loc)`, UTC si es nil).
- **Los días salen de `datebounds`:** la envolvente de los instantes cuya fecha local es ese día, calculada tramo por tramo de offset (`time.Time.ZoneBounds`). Cubre:
  - el DST a medianoche (Chile);
  - la medianoche repetida (Cuba);
  - el día que no existe (Samoa, 30-12-2011);
  - la fecha local que retrocede. Goose Bay y Terranova terminaron el horario de verano a las 00:01 hasta 2010, volviendo a las 23:01 del día anterior; lo mismo Guam en 1969 y Arizona el 01-01-1944. En tzdata hay 107 transiciones así. Ese día empieza dos veces: su intervalo es la envolvente y se solapa con el vecino. Un año o un mes va del inicio de su primer día al fin del último, así que 1943 en Phoenix termina después de que empieza 1944.
- **Pérdida conocida, golang/go#81583** (corregido en Go 1.28, sin backport): `ZoneBounds` da un fin anterior al instante cerca del fin de un año bisiesto regido por la regla del pie del TZif. Esos días quedan sin límites: el 30-12, el 31-12 y el 01-01 siguiente. El valor queda sin entrada y con advertencia, y un año o un mes que contenga uno de esos días también. No se adivina ni se rodea (`NUCLEO.md`, principio 10).
  - Con una tzdata «fat», como la de Go o la de Debian y Ubuntu, pasa después de 2037. Entre 2038 y 2100, son 8.478 días en 190 zonas con la tzdata del sistema de macOS (2026e) y 8.658 en 194 con el `zoneinfo.zip` de Go 1.27.2. La cifra depende de la fuente y la versión de la tzdata.
  - Con una tzdata «slim», como la de Alpine (el formato por defecto de `zic` desde 2020b), la regla del pie rige desde años recientes y se pierden fechas reales. En Madrid y Chicago, el 30-12, el 31-12 y el 01-01 siguiente de 2020, 2024 y 2028, y con ellos los años 2020, 2021, 2024, 2025, 2028 y 2029 y los meses de diciembre y enero que los contienen. En Santiago, desde 2024.
  - `TestZoneBoundsDefectEdges` fija el borde: en Chicago se pierden el 30-12-2040, el 31-12-2040 y el 01-01-2041; el 29-12 y el 02-01 tienen límites. Para verificar con otra tzdata (`ZONEINFO=…`), correr con `go test -count=1`: la caché de `go test` no ve `ZONEINFO`.
  - **Requisito de despliegue (decisión del usuario, 22-10-2026):** hasta Go 1.28, una tzdata «fat», por ejemplo `ZONEINFO` apuntando al `zoneinfo.zip` de Go. Con Go 1.28, `TestZoneBoundsDefect` y `TestZoneDataDefectIsReported` verifican el día correcto y la pérdida desaparece.
- **Un `dateTime` con hora y sin zona** se lee en `loc` y lleva advertencia, porque la prosa exige la zona:
  - si la hora local no existe (salto de DST), no hay entrada y queda una advertencia;
  - si se repite, el intervalo cubre sus dos lecturas.
- **Un día que no existe en `loc`** no produce entrada y lleva advertencia. Como límite de un Period, vale el primer instante del día siguiente.
- **Zona mixta en un Period:** si un límite tiene zona y el otro no, el otro se lee en ese offset, porque es la mejor evidencia de la zona del dato.
- **Period invertido:** se descarta con advertencia si, ya expandido en esa lectura, termina antes de empezar. Puede pasar con un Period que `per-1` de R5 acepta, porque `per-1` (`start.lowBoundary() <= end.highBoundary()`) da al límite sin zona los offsets extremos, +14:00 y −12:00. Por ejemplo, de «2020-01-16» a «2020-01-15» sin zona, o de «2020-01-16» sin zona a «2020-01-15T23:00:00+05:00». Con zona mixta, solo una fecha sin hora (año, mes o día, que no lleva zona) frente a un offset puede cumplir `per-1`: un dateTime con hora y sin zona es inválido en sí mismo. Leído en la zona de la llamada, ese Period sí está invertido, y no se inventa un intervalo (decisión del usuario, plan 002 §11.9, H1). La muestra de HL7 lo confirma (`TestHL7DateForms`).

### Intervalo de un valor ya descompuesto (plan 008)

El intervalo de un valor de fecha descompuesto está exportado y es el mismo cálculo: `DateValue.Range(loc)` convierte el valor a `moment` y llama a `expand`, el camino de `Extract`, sin copia. La gramática del texto de una consulta (R4 search.html §3.1.1.4.7, R5 §3.2.1.5.7) no entra: es de quien interpreta la consulta.

- **Validación, solo en `Range`.** Año 1 a 9999, calendario gregoriano sin normalizar (el 31-02 es error), mes, día, hora 0-23, minuto 0-59, segundo 0-60 y milisegundo 0-999 hasta la precisión; los campos más finos valen cero; offset de -14:00 a +14:00, y cero sin `HasZone`. `Extract` no cambia: conserva sus pérdidas conocidas, sus advertencias y el día que no existe como límite de un Period.
- **`Hour` y `Minute` no bastan para los primitivos `dateTime` e `instant`**, como en la tabla de intervalos. En una consulta, la hora con minutos y sin segundos es válida; la hora sola no, porque la búsqueda exige los minutos si hay hora, y rechazarla es del consumidor.
- **Errores, con `errors.Is`:** `ErrInvalidDateValue` primero. Después, con precisión de año, mes o día, un día que no existe en la zona da `ErrNoLocalDay`; con hora, la misma fecha da `ErrNoLocalTime` (Apia, 30-12-2011). `ErrZoneData` es la falla de golang/go#81583, no de la entrada (error del servidor, no del cliente). Con error, el `DateRange` es el cero.
- **Límites de la salida:** el año 0001 en UTC empieza en `time.Time{}`; el 9999 termina en el año 10000; `9999-12-31T23:59:60Z` es válido aquí y su intervalo termina después, aunque `fhirpath` rechace ese texto (aquí no hay texto).

### Validez y advertencias

**Tabla de formas.** Las formas `[hora]` y `[minuto]` no son válidas en ningún tipo.

| Tipo | Formas válidas |
| --- | --- |
| `date` | Año, año-mes, día |
| `dateTime` | Año, año-mes, día, o segundo con zona |
| `instant` | Segundo con zona |

**Motivos de las advertencias:**
- **Valor que `fhirpath` no puede leer** (llega como texto con su tipo FHIR): `unparseable date value`, sin entrada.
  - **Pérdida conocida:** `fhirpath` v1.16.6 lee como DateTime formas que la regex de `dateTime` rechaza, como `2020-01T10:30:00Z`, `2020T` o `2020-01-15T`. Se indexan con la precisión que les da, sin advertencia. Está reportado a `fhirpath` (plan 002 §8) y no se rodea.
- **Forma que su tipo no admite:** se indexa con su precisión y se advierte.
- **Period:**
  - sin `start` ni `end`: sin entrada y con advertencia;
  - invertido, es decir, `End(end) <= Start(start)` ya expandidos: sin entrada y con advertencia;
  - un límite que no se puede leer deja todo el Period sin entrada.
- **Timing:**
  - un `boundsPeriod` abierto abre la envolvente aunque haya eventos (diferencia deliberada con HAPI);
  - `boundsDuration` y `boundsRange` no son absolutos;
  - un `event` que no se puede leer se advierte y no impide la envolvente de los demás;
  - sin `event` ni `boundsPeriod`, la advertencia es `Timing has no absolute bounds`. Es un dato válido y frecuente (una posología).

**Nombres FHIR.** Los nombres de tipo (`date`, `dateTime`, `instant`, `Period`, `Timing`) y de campo (`start`, `end`, `event`, `repeat`, `boundsPeriod`) están en `adr001.go`. La aritmética (`date.go`, `datebounds`) no tiene nombres FHIR.

## Verificación

- **Casos escritos a mano** en R4, R4B y R5:
  - `TestDatePrecisionIntervals`, `TestDateTimeWithTime`, `TestInstant`;
  - `TestDateFormsInvalidForTheirType`, `TestUnparseableDates`;
  - `TestDatesInTheCallZone`, `TestPeriod`, `TestTiming`;
  - `TestDateOnStringIsUnsupported`, `TestDateOnAgeIsUnsupported`.
- **`datebounds`:**
  - `TestLocalDayBounds`, `TestLocalDaysBounds` y `TestNextCalendarDay`, con Santiago, Havana, Apia, Goose Bay, Guam y Phoenix;
  - `TestLocalDaysCoverTheirDate`, sobre diez zonas de 2005 a 2027;
  - `TestLocalDayBoundsMatchBruteForce`: cada día vecino a una transición que cambia la fecha local, en todas las zonas que nombra la tzdata de Go, de 1850 a 2100, contra un recorrido minuto a minuto. Un día sin límites por golang/go#81583 se cuenta aparte, y solo vale si se confirma el defecto;
  - `TestZoneBoundsDefect` y `TestZoneDataDefectIsReported`, para golang/go#81583.
- **Tabla de formas:** `TestDateFormsMatchRegex` la contrasta con la regex de cada versión, con la divergencia de R5 declarada, y con los motivos exactos de las advertencias del extractor.
- **Tipos y pérdidas:**
  - `TestDateParamTypesCovered`: los tipos de cada expresión `date` salen del modelo (`gen.ElementTypes`, `TestElementTypes`), y los generados tienen que dar exactamente esos;
  - `TestNoDateValueDropped` y `TestSyntheaVolume`: ningún valor se pierde en silencio. El oráculo cuenta los valores idénticos (`TestSilentDateDropsSeesIdenticalValues`).
- **Pérdida conocida de `fhirpath`:** `TestFhirpathInvalidFormsKnownLoss`.
- **Oráculo independiente:** `TestGeneratedResources`, con `oracleDate` y `expectedDate` (regex y `time.Parse`, sin `datebounds`).
- **Metamórficos y fuzzing:** `TestDateMetamorphicEquivalentForms`, `TestDateMetamorphicZoneShift` y `FuzzDateRange`.
- **Intervalo de un valor descompuesto (plan 008):**
  - `TestDateValueMatchesExtract` y `TestDateValueMatchesExtractOfficialExamples` comprueban el adaptador (el texto leído por un lector propio del test, contra `Extract`), no la aritmética, que comparten;
  - `TestDateValueSpecCases`, `TestDateValuePrecisionsAndOffsets` y `TestDateValueZones`: esperados escritos a mano, por precisión, offset y zona;
  - `TestDateValueValidation`, `TestDateValueOutputLimits` y `TestDateValueErrors`: validación por campo, límites de la salida y cada error con `errors.Is`;
  - `TestDateValueExtractUnchanged`: `Extract` no cambia;
  - `FuzzDateValueRange`.
- **Mutaciones** de `make mutations` (plan 002 §8).
