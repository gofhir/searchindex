# Incremento 002 — Parámetros `date`

**Estado:** 002a cerrado el 22-10-2026, sin commit. **002b:** el usuario aprobó el diseño (§11) el 22-10-2026; paso 5, tests primero. El usuario aprobó el plan general el 22-10-2026.

## 1. Revisión previa (paso 1)

### 1.1 La especificación

- **R4 search.html §3.1.1.4.7 y R5 §3.2.1.5.8 (`date`).** La prosa de búsqueda es la misma en las dos versiones; los tipos no (ver abajo). Un parámetro `date` busca sobre:
  - **date:** el día, el mes o el año escrito;
  - **dateTime:** el intervalo de su precisión («2013-01-10» es todo el día 10);
  - **instant:** un punto «con un intervalo menor que la precisión del sistema», es decir, de ancho efectivo 0;
  - **Period:** un intervalo explícito, al que le puede faltar un límite. Un límite que falta es «menor (o mayor) que cualquier fecha»;
  - **Timing:** «se ignoran los detalles del calendario y solo importan los límites externos».

  Las fechas no tienen zona: «where possible, the system should correct for time zones». R5 agrega que el servidor puede ignorar las fracciones de segundo.
- **datatypes.html:** un `dateTime` con hora DEBE tener zona («SHALL»), un `instant` siempre la tiene y un `date` nunca. Cada tipo trae su regex en la StructureDefinition del package (la usa `TestPrimitiveValuesMatchRegex`).
- **Lo que cambia entre versiones** (regex de los packages, verificado por los dos revisores):
  - `dateTime`: R4 y R4B aceptan cualquier número de dígitos de fracción y exigen zona con hora; R5 limita la fracción a 9 dígitos y su regex deja la zona opcional (la prosa la sigue exigiendo);
  - `instant` exige zona en las tres;
  - la invariante `per-1` de Period: `start <= end` en R4 y R4B (vacío, y por lo tanto válido, entre precisiones distintas); `start.lowBoundary() <= end.highBoundary()` en R5;
  - las regex aceptan fechas fuera del calendario (`2020-02-30`): la conformidad léxica no basta.
- **FHIRPath N1 define DateTime hasta el milisegundo.** `fhirpath` v1.16.6 guarda la fracción como milisegundos (`types/datetime.go`): `.1Z` y `.100Z` llegan iguales y `.123456789Z` llega como `.123Z`. Cumple la especificación de FHIRPath, así que no es un defecto que reportar. R5 search permite ignorar las fracciones («MAY»). Lee el segundo intercalar (`23:59:60`) como el segundo siguiente. Un valor que no puede leer llega como texto con el tipo FHIR (`object.go`).

### 1.2 Sonda: qué dan las expresiones (scratchpad `002/types.txt`)

Evalué cada parámetro `date` de las tres versiones con su modelo, sobre los ejemplos oficiales y los generados:
- **Tipos:** date, dateTime, instant, Period y Timing en las tres versiones.
- **Valores que no son fecha:**
  - `string` en R4 y R4B: `CarePlan.activity.detail.scheduled[x]` e `Immunization.occurrence[x]`, con textos como «daily», «January 2012» y algún dateTime escrito como texto;
  - `Age` y `Range`: `Procedure.performed[x]` en R4 y R4B, solo en los generados.
- **Formas en los ejemplos:**
  - año, año-mes, día, dateTime con `Z` o con offset, y fracciones de 3 dígitos en dateTime e instant;
  - Period sin `start` o sin `end`;
  - Timing solo con `repeat` y sin `bounds`, es decir, sin límites absolutos.
- **No aparece ningún dateTime con hora y sin zona.**
- **Los generados tienen un único valor por tipo** (`catalog.go`: `2020-01-15`, `2020-01-15T10:30:00Z`, `2020-01-15T10:30:00.000Z`), así que hoy no prueban ni precisiones ni zonas.

### 1.3 `server` (`internal/storage/index/extractor.go:852-1150`)

| Pieza | Decisión |
| --- | --- |
| Leer los campos de calendario desde el texto y no desde el instante normalizado. Se usa `StartOfLocalDay`, `LocalDayBounds` y `NextCalendarDay`: el DST a medianoche de Chile hacía que el 06-09 se indexara como el 05-09 | **Se toma, con sus tests** (`date_location_test.go`, `extractor_tenant_tz_test.go` y los DST de `sql/date_dst_test.go` y `mongodb/query_builder_dst_test.go`), en el subpaquete `datebounds` (DESIGN §4). **Se mejora:** `StartOfLocalDay` da el 29 para el 30-12-2011 de `Pacific/Apia`, un día que no existe (sonda de Codex); se agregan tests de días inexistentes y de medianoche repetida (`America/Havana`) |
| Period como un solo intervalo, con el límite superior al final de la precisión de `end` | **Se toma** (`extractor_period_test.go`) |
| Period sin un límite: centinelas (año 1000 y 9999-12-31) | **Se mejora:** `OpenStart` y `OpenEnd`, sin centinelas (DESIGN §4). Los centinelas son esquema de almacenamiento |
| `dateTime` con segundos como un punto (`start = end`) | **Se mejora:** el intervalo de su precisión (decisión 2, DESIGN §9) |
| Intervalo cerrado con `end = next - 1ns` | **Se mejora:** semiabierto `[Start, End)` (DESIGN §4) |
| Un `string` que se puede leer como fecha se indexa | **Se descarta:** la §3.1.1.4.7 no define `date` sobre `string` («daily» es texto libre). Va a `Unsupported`, como el token sobre Quantity del 001f |
| Timing: el objeto pasa por `extractPeriod`, no tiene `start` ni `end`, y no produce nada sin aviso | **Se descarta:** se indexan sus límites externos (§1.4) |
| Una fecha que no se puede leer, o un Period que termina antes de empezar: solo `slog.Warn` | **Se mejora:** advertencia en `Result.Warnings` (R8) |
| `MinuteBounds` y `ApproximateDateMargin` (lado de la búsqueda) | **Fuera del 002:** se mueven a `datebounds` cuando `server` adopte la librería, junto con sus *query builders* |

### 1.4 Otras implementaciones: HAPI (`BaseSearchParamExtractor`; el commit queda fijado en el test que lo cita)

- **date, dateTime e instant:** un valor y su texto; la precisión se resuelve al buscar.
- **Period:** sin un límite, usa un «principio» o un «fin del tiempo» configurables (centinelas).
- **Timing:** el `event` más temprano y el más tardío, más `repeat.boundsPeriod`. Ignora `boundsDuration` y `boundsRange`. Si hay `event`, un `boundsPeriod` abierto no abre el intervalo, «para que un Period sin límite no se vuelva un comodín».
- **`string`, `Quantity` y `Range`:** se ignoran sin aviso.

## 2. Alcance

El 002 se parte en dos (§8, hallazgo F11). **No se cierra hasta cerrar los dos.**
- **002a:** el contrato de `DateRange`, la lectura de cada tipo, `datebounds`, los oráculos independientes, la ADR-008 y la fila `date` de la ADR-001.
- **002b:** el diferencial con `server` y la sustitución de formas (§4.3).

**Dentro:**
1. **`Index.Dates map[string][]DateRange`**, con `DateRange{Start, End time.Time; OpenStart, OpenEnd bool; Precision}`.
   - El intervalo es semiabierto `[Start, End)` y siempre `Start < End` entre límites cerrados: ningún valor indexado es vacío.
   - Un límite abierto lleva `time.Time{}` en su campo.
   - `Precision` es la del valor primitivo: Year, Month, Day, Minute, Second o Millisecond. `Minute` se agrega a DESIGN §4 por la fila `hh:mm` de DESIGN §7. En Period y Timing, `Precision` queda en cero, porque sus límites vienen de valores con precisiones distintas.
   - Los tiempos se guardan en UTC. Los tests comparan con `Equal`.
2. **Por tipo de valor** (ADR-001, fila `date`; ADR-008):
   - **date y dateTime sin hora:** el año, el mes o el día, en la zona `loc` de la llamada (UTC si es nil), con los límites de `datebounds`. **Un día que no existe en `loc`** (`Pacific/Apia`, 30-12-2011): sin entrada y con advertencia.
   - **dateTime con hora:** `[t, t + 1 s)`, o `[t, t + 1 ms)` si trae fracción, cualquiera sea el número de dígitos (§1.1, decisión 2 de DESIGN §9). Las precisiones de hora o minuto (`10:30`, inválidas en FHIR) se indexan con su precisión y llevan advertencia (DESIGN §7). **Sin zona** (R5 lo permite su regex, la prosa no): se lee en `loc` y lleva advertencia. Una hora que no existe en `loc` (salto de DST) no produce entrada; una hora repetida da la envolvente de sus dos lecturas.
   - **instant:** el intervalo de su precisión, como el dateTime: `[t, t + 1 ms)` con fracción y `[t, t + 1 s)` sin ella (decisión del usuario, 22-10-2026; §8, F1). El «ancho efectivo 0» de la §3.1.1.4.7 se cumple a la precisión del sistema, que es el milisegundo.
   - **Period:** desde `Start` de su `start` hasta `End` de su `end`, cada uno expandido según su precisión.
     - Un límite ausente da `OpenStart` u `OpenEnd`; sin los dos, no hay entrada y queda advertencia.
     - **Zona mixta:** si un límite tiene zona y el otro no, el que no la tiene se lee en el offset del otro y no en `loc`. Es la mejor evidencia de la zona del dato, y así un Period que cumple `per-1` nunca se descarta (ejemplo de Fable: `start=2020-01-15T22:00:00-10:00`, `end=2020-01-15`).
     - **Invertido** solo si, ya expandido, `End(end) <= Start(start)`: sin entrada y con advertencia.
   - **Timing:** la envolvente de cada `event` y de `repeat.boundsPeriod`, expandidos según su precisión. Un `boundsPeriod` abierto abre la envolvente (diferencia deliberada con HAPI). `boundsDuration` y `boundsRange` no son absolutos. Un `event` que no se puede leer da advertencia y no impide la envolvente de los demás. Sin `event` ni `boundsPeriod`, no hay entrada y se registra con un `Reason` propio («no absolute bounds»), que el dorado cuenta aparte: es un dato válido y frecuente.
   - **Un valor de tipo date, dateTime o instant que `fhirpath` no pudo leer** (llega como texto con el tipo FHIR) y una fecha fuera del calendario: advertencia «unparseable».
   - **Cualquier otro tipo** (`string`, `Age`, `Range`…): va a `Unsupported`, con su `ValueType`.
3. **`datebounds`:** `StartOfLocalDay`, `NextCalendarDay`, `LocalDayBounds` y `LocalDayBoundsForPeriod`, tomados de `server` con sus tests, más los días inexistentes y la medianoche repetida.
4. **Qué decide el modelo y qué la ADR (F9).** Los tipos y cardinalidades de cada ubicación salen del modelo. La ADR solo nombra la regla semántica de cada tipo de valor y los campos que la §3.1.1.4.7 elige (`start`, `end`, `event`, `repeat.boundsPeriod`). `TestDateParamTypesCovered` recorre por versión las hojas de cada expresión `date` con el modelo y exige que cada tipo posible tenga fila en la ADR-001 o esté en la lista de `Unsupported` esperados.
5. **002b, el diferencial con `server`:**
   - `serverdump` vuelca `DateValue` (inicio, fin inclusivo y precisión);
   - `compareDates` exige que cada intervalo salga de una fuente distinta de raw, con la misma regla del 001f;
   - las clases son solo etiquetas: dateTime como punto en `server`, centinelas, Timing, `string` leída como fecha, Period invertido y fracción de más de 3 dígitos (`server` usa nanosegundos);
   - corre en UTC, porque `serverdump` no fija zona. Las zonas y el DST se prueban en `datebounds` y en el oráculo independiente, no en el diferencial.
6. **Los oráculos del 001b-2 cubren `date`:** el índice esperado de los generados y el dorado de los ejemplos (`make golden`). El dorado es regresión, no corrección: sale de `Index`.

**Fuera:**
- el lado de la búsqueda (prefijos, `ap`, `MinuteBounds`);
- `number`, `quantity`, `composite` y `special`;
- sumar Synthea y las sustituciones al diferencial (§8, F11): ya las cubre el oráculo independiente.

## 3. Criterio de salida

1. **Corrección contra un oráculo independiente.** Los casos escritos a mano (§4.1) y el oráculo de la sustitución (§4.3) traen los límites esperados calculados a mano desde la regla. Ese oráculo no importa `datebounds` ni el lector del extractor, así que una mutación de esos dos es visible.
2. **Nada se pierde en silencio.** Cada valor de un parámetro `date`, en R4, R4B y R5, sobre los ejemplos oficiales, los generados, Synthea y la sustitución, termina en un `DateRange`, una advertencia o `Unsupported` (`TestNoDateValueDropped`). Este test solo detecta pérdidas, no valores mal calculados: eso es el punto 1.
3. **Ninguna advertencia inesperada.** Las advertencias de fechas sobre los ejemplos y los generados tienen su dorado por motivo; una nueva falla. Una implementación que lo convierte todo en advertencias no pasa.
4. **`TestDateParamTypesCovered`** en verde en las tres versiones.
5. **002b:** `make check-server-diff` no deja diferencias sin explicar en `date`, en las seis fuentes, y el dorado de clases está al día.
6. **Mutaciones detectadas** (`make mutations`), entre ellas: todo da advertencia, la fracción se pierde, una rama de la expresión se omite, `datebounds` corre un día y la zona mixta se lee en `loc`.
7. La ADR-001 tiene la fila `date` con su test; la ADR-008 cubre `datebounds`, `instant`, la zona mixta, la envolvente de Timing y la lectura sin zona. `make check` y `make evidence` en verde.

## 4. Tests y datos

### 4.1 Escritos a mano, desde la especificación

Cada caso cita su sección. Los valores esperados se calculan a mano desde la regla, en las tres versiones.
- **Tabla de la §3.1.1.4.7:** el ejemplo «2013-01-10», año, año-mes, día, dateTime con `Z` y con offset, fracción de 1, 3, 9 y 10 dígitos (todas dan 1 ms), instant, Period completo, abierto por cada lado, invertido, vacío, con precisiones distintas y con zona mixta, y Timing con `event`, con `boundsPeriod` abierto y cerrado, con los dos, con un `event` inválido, con `boundsDuration` y solo con `repeat`.
- **Límites:** año 0001 y 9999 (con `End = 10000-01-01`, anotado como riesgo de almacenamiento), `+14:00` y `-12:00`, segundo intercalar (`23:59:60Z`), `2020-02-30`, hora y minuto sin segundos, fin de mes y de año.
- **Zonas:** `loc` nil, UTC, `America/Santiago` (el DST a medianoche del 06-09-2026, el día de 23 h y el de 25 h de abril), `America/Havana` (medianoche repetida: días contiguos, sin hueco ni solape) y `Pacific/Apia` (día inexistente). Horas inexistentes y repetidas en un dateTime sin zona.
- **Los tests de `server`** de §1.3.

### 4.2 Datos

- Ejemplos oficiales (dorado y advertencias por motivo).
- Generados (oráculo de índice esperado).
- Synthea (`synthea_test.go`).

### 4.3 Sustitución de formas (002b)

Recorre las hojas date, dateTime e instant de los generados, ubicadas con `gen.TypeOf`, y las reemplaza por cada forma de una tabla tomada de §1.1:
- precisiones;
- `Z` y offsets;
- fracciones;
- días de DST.

Cada forma se valida con la regex **de su versión** y con el calendario, y se espera un veredicto distinto por versión donde la regex cambia. Además, una muestra pequeña de la tabla (una forma por fila y versión) se juzga con `validator_cli`, a lo sumo con 2 JVM. El resultado se compara contra el oráculo independiente. No cambia los generados, así que no hace falta volver a correr `make hl7` entero (unas 5 horas).

### 4.4 Metamórficos

- El mismo instante escrito con distintos offsets da el mismo `[Start, End)`.
- La misma fracción escrita con 3 a 9 dígitos (relleno de ceros) da lo mismo.
- Reordenar las claves no cambia el resultado.
- Una extensión desconocida no cambia el resultado.
- Con fechas sin zona, cambiar `loc` entre dos zonas sin DST desplaza el intervalo exactamente en la diferencia de offset. Con DST no hay un desplazamiento único, y esos casos van en §4.1.

### 4.5 Fuzzing y mutaciones

- **`FuzzDateRange`:** ningún pánico, y siempre `Start < End` entre límites cerrados, o una advertencia.
- **Mutaciones:** las del criterio §3.6, más las de la regla de cada tipo y las clases del diferencial.

## 5. Excepciones a la regla 5 y dependencias

- **ADR-001, fila `date`:** los nombres de tipo date, dateTime, instant, Period y Timing, y los campos `start`, `end`, `event`, `repeat` y `boundsPeriod`. La especificación los elige en prosa (§3.1.1.4.7); tipos y cardinalidades salen del modelo (§2.4).
- **ADR-008:**
  - los límites del calendario (`datebounds`);
  - la lectura de instant;
  - el milisegundo como precisión máxima;
  - la zona mixta de un Period y su inversión;
  - la envolvente de Timing;
  - la lectura de un dateTime sin zona en `loc`, con horas inexistentes y repetidas.
- **Sin dependencias nuevas:** basta `time` de la biblioteca estándar.

## 6. Riesgos

- **Escritura y lectura cambian juntas.** dateTime pasa a ser un intervalo, Period deja los centinelas y llega Timing. Los *query builders* de `server` cambian en la migración (decisión 1, DESIGN §9), no en este incremento.
- **Año 9999:** `End` cae en el año 10000. Lo tiene que soportar el almacenamiento de `server` cuando migre.
- **`loc` nil.** Si `Extract` recibe nil, se usa UTC. Un llamador que olvide pasar la zona del tenant indexa los días en UTC. Queda documentado en `Extract`.

## 7. Registro

### Paso 1: revisión previa (22-10-2026)
§1.

### Paso 3: ronda adversarial (22-10-2026)
§8.

### Paso 4: aprobación (22-10-2026)
El usuario aprobó el plan y eligió `instant` como intervalo de su precisión.

### Pasos 5 a 7 del 002a: tests, implementación y validación (22-10-2026)

- **Tests primero:** `date_test.go` (casos a mano en las tres versiones) y `datebounds/datebounds_test.go`, escritos antes del código.
- **`datebounds` mejora a `server`:** el día era el primer instante cuya fecha local es ese día, por bisección. El helper de `server` deja vacío el 29-12-2011 de Apia; el test de contigüidad lo detectaba (mutación T23). La ronda 1 del review reemplazó la bisección (§9).
- **Hallazgo al implementar:** el 0001-01-01T00:00:00Z cerrado es el valor cero de `time.Time`, así que un límite abierto se reconoce por `OpenStart`/`OpenEnd`, no por `IsZero`. Queda en el comentario de `DateRange`.
- **Dorados:** en los ejemplos salen solo los `Unsupported` «not implemented yet» de tipo date (109, 106 y 84) y entran los parámetros date (89, 89 y 79); ningún parámetro existente cambia. El digest agrega las fechas solo cuando hay, para no tocar los demás. En los ejemplos, la única advertencia de fecha es `Timing has no absolute bounds`.
- **Oráculo independiente de los generados:** coincide con el extractor en las tres versiones. Los resultados ambiguos suben (338 → 1.867 en R4) porque `gen` escribe una sola fecha por tipo: es lo que resuelve la sustitución del 002b.
- **`TestDateParamTypesCovered`:** R5 no da tipos sin regla; R4 y R4B dan `string`, `Age` y `Range` en `clinical-date` y `string` en `CarePlan-activity-date`.
- **Synthea** (1.129 Bundles, 1.828.315 recursos): 0 errores, ninguna advertencia de fecha, ningún valor perdido; los valores pasan de 19,85 M a 21,98 M.
- **Fuzzing:** `FuzzDateRange`, 60 s y 346.000 ejecuciones sin fallas.
- **Mutaciones T1 a T27** (`scripts/mutations.py`): en la primera corrida, T2 no compilaba y T26 (el oráculo no abre los límites de un Period) no se detectaba, porque `gen` siempre escribe los dos límites. Se corrigió T2 y se agregó `TestOracleExpectedDate`, con hojas armadas a mano; ahora las 27 se detectan.
- **Review (paso 8):** tres rondas (§9). La ronda 3 dejó un solo hallazgo de severidad media, de oráculo (R3-1). Se corrigió, y el usuario decidió cerrar sin una ronda 4.

### Paso 9: cierre del 002a (22-10-2026)

- **Evidencia:** [`docs/evidence/2026-10-22-1746.md`](../evidence/2026-10-22-1746.md): `make check`, la raíz con los packages, `gen`, HL7 y el diferencial con `server`. Todos los pasos terminan con estado 0.
- **Mutaciones sin caché:** [`docs/evidence/2026-10-22-1638-mutations.md`](../evidence/2026-10-22-1638-mutations.md), todas detectadas por un oráculo.
- **Las cifras de Synthea y del fuzzing** del registro de los pasos 5 a 7 vienen de corridas a mano: `TestSyntheaVolume` necesita el corpus local de Synthea y no entra en `make evidence`. Las cifras de tzdata de §9 vienen de sondas y de los logs de `TestLocalDayBoundsMatchBruteForce`.
- **Pérdidas conocidas**, con tests:
  - golang/go#81583, con la tzdata «fat» como requisito de despliegue hasta Go 1.28 (ADR-008);
  - gofhir/fhirpath#231.
- **Sigue el 002b:** el diferencial de fechas con `server` (serverdump DateValue) y la sustitución de formas del §4.3.

## 8. Ronda adversarial

Revisores: Codex (C) y Fable (F), en paralelo, solo con el plan, la carta y las rutas. Sus sondas quedaron en `/private/tmp/claude-501/go-searchindex/adv002/.review002/`. Severidad: A alta, M media, B baja.

| # | Hallazgo | Quién | Resolución |
| --- | --- | --- | --- |
| F1 | `instant` con `Start = End` es un intervalo vacío en `[Start, End)`: nada lo encuentra | C5 (A), F1 (A) | **Aceptado.** Se elimina. C propone un punto con discriminante, F el intervalo de su precisión. El usuario eligió el intervalo el 22-10-2026: una sola forma de `DateRange` y ningún caso aparte en los *query builders* |
| F2 | `fhirpath` guarda la fracción en milisegundos: el ancho `10⁻ⁿ` no es implementable, y reparsear el JSON sería rodear la librería | C1 (A), C2 (A), F2 (A) | **Aceptado.** Precisión máxima de 1 ms (FHIRPath N1, R5 «MAY ignore»), igual que DESIGN §9. No es defecto de `fhirpath`, que cumple FHIRPath. La pérdida queda con test (§4.1) y metamórfico (§4.4). La representación exacta de C2 ya no hace falta |
| F3 | Period con precisiones o zonas distintas se descartaba aunque cumple `per-1` | C4 (A), F3 (A) | **Aceptado.** Inversión tras expandir; el límite sin zona toma el offset del otro (§2.2) |
| F4 | La regex no prueba validez (`2020-02-30`) y cambia entre versiones | C3 (A), F4 (M) | **Aceptado.** §1.1 registra las diferencias; §4.3 valida por versión y con calendario, más una muestra con `validator_cli` |
| F5 | Valores que `fhirpath` no lee (texto tipado), precisiones de hora o minuto y segundo intercalar sin regla | F5 (M), C8 (M) | **Aceptado.** Tres reglas con test (§2.2) y `Minute` en `Precision` |
| F6 | Horas inexistentes o repetidas en un dateTime sin zona; el metamórfico de `loc` no vale con DST | C7 (A) | **Aceptado.** Regla en §2.2; el metamórfico se limita a zonas sin DST |
| F7 | Días inexistentes (Apia) y medianoche repetida (Havana) sin test; el helper de `server` falla en Apia | C11 (M), F8 (M) | **Aceptado.** Tests en `datebounds` y regla de día inexistente |
| F8 | El criterio de salida aprueba una implementación que solo advierte; el dorado sale del código | C10 (A), F6 (M) | **Aceptado.** Oráculo independiente, dorado de advertencias por motivo y mutación «todo advierte» (§3) |
| F9 | La excepción a la regla 5 abarcaba de más; los tipos de cada expresión salían de los datos y no del modelo | C9 (M), F6 (M) | **Aceptado.** `TestDateParamTypesCovered` desde el modelo (§2.4) |
| F10 | El diferencial corre en UTC y su oráculo podría importar `datebounds`; `server` usa nanosegundos | F7 (M) | **Aceptado.** Se declara UTC, se agrega la clase de fracción y el oráculo no importa nada del extractor |
| F11 | El diferencial no incluye Synthea ni las sustituciones | C11 (M) | **Rechazado.** El diferencial explica diferencias con `server` (DESIGN §7). La corrección sobre esas fuentes la da el oráculo independiente (§3.1), y sumarlas al diferencial solo agregaría clases ya conocidas |
| F12 | El incremento es demasiado grande | C11 (M), F11 (B) | **Aceptado** con dos partes (002a y 002b, §2), no las cuatro de C: cada parte necesita su review, y la semántica no se puede partir sin dejar el contrato a medias |
| F13 | Timing: falta la tabla de combinaciones y los hijos inválidos; HAPI citado sin commit | C6 (M) | **Aceptado.** Tabla en la ADR-008 y casos en §4.1; el commit de HAPI queda fijado en el test. No se corre HAPI: necesitaría un servidor Java y un paso fuera del repo |
| F14 | Timing solo con `repeat` como advertencia es ruido | F10 (B) | **Aceptado.** `Reason` propio, contado aparte (§2.2) |
| F15 | Representación sin definir: límites abiertos, `Precision` de Period, zona del dorado, año 9999 | F9 (B), C8 (M) | **Aceptado.** §2.1 y §6 |

## 9. Code review

### Ronda 1 (22-10-2026)

Revisores: Codex (C) y Fable (F), en paralelo, sobre el diff del 002a, con copia en `/private/tmp/claude-501/go-searchindex/rev002a-r1/`. Severidad: M media, B baja. Cada hallazgo se verificó con una sonda o un test que falla antes de la corrección. Cada corrección tiene su mutación R1–R10 en `scripts/mutations.py`.

| # | Hallazgo | Quién | Resolución |
| --- | --- | --- | --- |
| R1-1 | La fecha local no es monótona: la bisección de `StartOfLocalDay` supone lo contrario | C1 (M), F6 (B) | **Confirmado** con una sonda: hay 107 transiciones de tzdata en que la fecha retrocede, entre ellas Goose Bay y Terranova hasta 2010 (fin del DST a las 00:01), Guam 1969 y Arizona 1944. El día pasa a ser la envolvente de sus instantes, tramo por tramo de offset (`ZoneBounds`). Un año o un mes va del primer día al último, inclusive. Tests: Goose Bay, Guam y Phoenix (cruza el año), más `TestLocalDayBoundsMatchBruteForce`, que compara los 9.296 días vecinos a una transición que cambia la fecha, en las 598 zonas de 1850 a 2100, contra un recorrido minuto a minuto (0,8 s). Mutaciones R1 (bisección) y R6 (el período termina donde empieza el siguiente) |
| R1-2 | `fhirpath` acepta formas que la regex de `dateTime` rechaza | C2 (M), F7 (B) | **Confirmado: defecto de `fhirpath`**, §10. Sin workaround: queda como pérdida conocida con `TestFhirpathInvalidFormsKnownLoss`, que fija la salida de hoy y avisa cuando se corrija |
| R1-3 | `silentDateDrops` cuenta los valores advertidos con un conjunto: dos valores idénticos y advertidos ocultaban la pérdida de uno | C3 (M), F5 (M) | **Confirmado.** Agrupa por JSON con multiplicidad: cada grupo tiene un múltiplo de su tamaño en advertencias, y el número de entradas tiene que ser una suma alcanzable. Test `TestSilentDateDropsSeesIdenticalValues`; mutación R4 |
| R1-4 | `TestDateParamTypesCovered` no detecta que falte un tipo en el corpus generado | C4 (M) | **Confirmado.** Los tipos esperados salen del modelo: cada rama de la expresión se resuelve con `gen.ElementTypes` (`TestElementTypes`) y su filtro. Los ramas de un supertipo (`Resource.meta.lastUpdated`) se aplican con `IsSubtype`, y otra sintaxis hace fallar el test. Mutación R10 (`gen` no escribe `Age`) |
| R1-5 | `TestDateFormsMatchRegex` solo exige «alguna advertencia» | F1 (M) | **Confirmado.** Exige los motivos exactos; se agrega el `instant` sin zona. Mutación R9 (`instant` sin zona válido) |
| R1-6 | Sin test de un día inexistente como límite de Period | F2 (M) | **Confirmado.** Dos casos en Apia; mutación R8 |
| R1-7 | Sin test de un `boundsPeriod` sin `start` en la envolvente | F3 (M) | **Confirmado.** Caso en `TestTiming`; mutación R7 |
| R1-8 | Sin test de la lectura que usa el offset de un día antes | F4 (M) | **Confirmado.** Madrid, 25-10-2026 02:30; mutación R5 |
| R1-9 | `checkDates` acepta advertencias de más (busca un fragmento) | F8 (B) | **Confirmado.** Compara la lista exacta de motivos |
| R1-10 | Zona mixta más DST en un Period: el límite sin zona toma un offset fijo | F9 (B) | **Aceptado como limitación documentada** de la ADR-008 (zona mixta): el offset escrito es la mejor evidencia de la zona del dato |
| R1-11 | El ordenamiento de `wallReadings` es código muerto | F10 (B) | **Confirmado.** Se reemplaza por el mínimo y el máximo de las lecturas, que no depende del orden |

**Hallazgos propios al corregir:**
- **golang/go#81583** (`ZoneBounds` en años bisiestos regidos por la regla del pie del TZif): el oráculo de fuerza bruta colgó `dayHull`. El defecto ya estaba reportado y se corrigió en master (CL 834605, commit `4f25c33`), sin backport: llega en Go 1.28. Aquí corre Go 1.27.2. Sin workaround: `datebounds` devuelve `ErrZoneBounds` cuando `ZoneBounds` viola su contrato, y el valor queda sin entrada y con advertencia (`TestZoneBoundsDefect`, `TestZoneDataDefectIsReported`; mutaciones R2 y R3). El alcance quedó subestimado hasta la ronda 2 (§9, R2-2).
- **`make check-packages` no corría** `TestNoDateValueDropped`, `TestDateParamTypesCovered` ni `TestDateFormsMatchRegex`: solo los corrían las mutaciones. Ahora el target y `make evidence` corren toda la raíz con los packages (51 s).

### Ronda 2 (22-10-2026)

Antes de la ronda, las mutaciones completas detectaron las 269 (`docs/evidence/2026-10-22-1135-mutations.md`). Codex no dejó hallazgos y Fable dejó dos de severidad media, así que la ronda no converge.

| # | Hallazgo | Quién | Resolución |
| --- | --- | --- | --- |
| R2-1 | Una mutación en que un `event` ilegible corta los siguientes sobrevive: el único caso ponía el ilegible al final, y `silentDateDrops` acepta que un grupo advertido no produzca | F (M) | **Confirmado** aplicando la mutación. Casos con el ilegible primero y en medio en `TestTiming`; mutación R11. El oráculo de pérdidas no se cambia: distinguir motivos que producen de motivos que descartan lo acoplaría a la regla que verifica |
| R2-2 | golang/go#81583 tiene más alcance del que decía la ADR. El oráculo de fuerza bruta abandonaba la zona en el primer defecto. Con una tzdata «slim», `TestLocalDaysCoverTheirDate` falla y se pierden fechas reales | F (M) | **Confirmado** con una sonda: con la tzdata «fat» son 8.478 días en 190 zonas entre 2038 y 2100 (el 30-12, el 31-12 y el 01-01 de cada año bisiesto), no 34. Un año o un mes que los contenga también se pierde. Con la tzdata «slim» de Fable, el 30 y el 31-12-2024 de Santiago devuelven `ErrZoneBounds`. La fuerza bruta ahora salta el día y no la zona: 12.566 días, 510 de ellos sin límites. `TestLocalDaysCoverTheirDate` acepta el error solo donde se confirma el defecto. ADR y plan corregidos. **El usuario decidió (22-10-2026) dejarlo como pérdida conocida**, con la tzdata «fat» como requisito de despliegue hasta Go 1.28 (ADR-008) |
| R2-3 | `TestZoneDataDefectIsReported` sondeaba un solo instante | F (B) | **Corregido:** recorre la misma ventana que `datebounds` |
| R2-4 | Si `fhirpath` se corrige, el test de pérdida conocida solo lo registra | F (B) | **Corregido:** falla, para que se pode la lista |
| R2-5 | El comentario decía que las zonas salían de la tzdata de Go, pero `LoadLocation` usa la del sistema | F (B) | **Corregido** el comentario |

### Ronda 3 (22-10-2026)

Antes de la ronda, las mutaciones completas detectaron las 270 (`docs/evidence/2026-10-22-1259-mutations.md`). Codex no dejó hallazgos de severidad media o mayor, y Fable dejó uno de oráculo. Ninguno toca el código de producción. Por la regla de las tres rondas, se consulta al usuario.

| # | Hallazgo | Quién | Resolución |
| --- | --- | --- | --- |
| R3-1 | `zoneBoundsDefect` acepta el error por ventana: un cambio que extienda la pérdida al 29-12 o al 02-01 pasa con la tzdata «fat» | F (M) | **Confirmado** con esa mutación. `TestZoneBoundsDefectEdges` fija el borde en Chicago 2040; mutación R12 |
| R3-2 | La viñeta «slim» de la ADR omitía días, años y meses perdidos | F (B) | **Corregido** con la sonda de Fable |
| R3-3 | La caché de `go test` no ve `ZONEINFO` | F (B) | **Documentado** en la ADR: `-count=1` |
| R3-4 | La fuerza bruta no afirma nada sobre el número de días perdidos | F (B) | **Cubierto por R3-1**: el borde queda fijado en un test |
| R3-5 | Las cifras de la pérdida «fat» dependen de la tzdata: 8.658 días en 194 zonas con el `zoneinfo.zip` de Go | C (B) | **Corregido:** la ADR da las dos cifras con su fuente |

## 10. Defectos de otras librerías

### `gofhir/fhirpath` v1.16.6: DateTime acepta formas con «T» incompletas

**Estado:** publicado con la aprobación del usuario: [gofhir/fhirpath#231](https://github.com/gofhir/fhirpath/issues/231) (22-10-2026). No había un issue igual; el más cercano es #145, sobre fechas fuera del calendario. Verificado contra la especificación: la gramática de FHIRPath sí admite `@2020-01T…` como literal, pero un valor del modelo FHIR se rige por la gramática de su tipo FHIR.

> **Title:** DateTime parsing accepts forms the FHIR `dateTime` grammar rejects (`2020-01T10:30:00Z`, `2020T`, `2020-01-15T`)
>
> **Version:** v1.16.6
>
> **Repro:** evaluate `Observation.effective` on `{"resourceType":"Observation","effectiveDateTime":"2020-01T10:30:00Z"}` (also `2020T10:30:00Z`, `2020T`, `2020-01T`, `2020-01-15T`).
>
> **Actual:** a `types.DateTime`. `2020-01T10:30:00Z` and `2020T10:30:00Z` become 2020-01-01T10:30:00Z with second precision; `2020T`, `2020-01T` and `2020-01-15T` become year, month and day precision.
>
> **Expected:** a FHIR `dateTime` or `instant` value follows the FHIR grammar: the `regex` extension of `dateTime.value` in the three core packages, and the R4 `datatypes.html` text. That grammar allows a time only after a full date and requires the seconds (`YYYY-MM-DDThh:mm:ss…`), and it does not allow a trailing `T`. A value outside it should not become a DateTime. The library already returns such values as a typed `String`, as it does for `2020-02-30`.
>
> **Cause:** `parseTypedString` (`types/object.go`) reads the model's `dateTime` and `instant` with `NewDateTime`, whose `dateTimePattern` is the FHIRPath *literal* grammar. In that grammar `@2015-02T` and `@2015-02T10:30:00Z` are valid DateTime literals (`fhirpath.g4`: `'@' DATEFORMAT 'T' (TIMEFORMAT TIMEZONEOFFSETFORMAT?)?`). That is right for literals but not for FHIR model values.
>
> **Proposed fix:** in `parseTypedString`, check the FHIR grammar of the declared type before `NewDateTime`: full date before `T`, and `hh:mm:ss` after it. Return the typed `String` otherwise. Literals keep the FHIRPath grammar. Add the five inputs to the model-value tests.

**Impacto en searchindex:** esas formas se indexan con la precisión que les da `fhirpath` y sin advertencia, en vez de `unparseable date value` sin entrada. La especificación las rechaza, así que solo aparecen en datos inválidos.

## 11. Diseño del 002b (22-10-2026)

### 11.1 Revisión previa: `server` en `35459972` (`internal/storage/index/extractor.go:852-1157`)

- **`extractDate`:** `Date`, `DateTime` y `String` pasan por `parseDateRange(texto, loc)`. Un objeto pasa por `extractPeriod`.
  - El fhirpath de `server` evalúa sin modelo, así que cualquier texto con forma de fecha llega como `Date` o `DateTime`, incluso un `string`.
  - Una fecha que no se puede leer solo deja un `slog.Warn`.
- **`parseDateRange`:** prueba layouts de Go en orden: con zona, sin zona (en `loc`), día, mes y año. Año, mes y día dan `[inicio, siguiente − 1 ns]` con su `datebounds`. Un dateTime da un punto: `start = end = t`.
  - El layout de Go acepta fracciones de cualquier largo y las guarda en nanosegundos.
  - Rechaza la hora o el minuto sin segundos: `String()` imprime `T10:30`, y ningún layout lo acepta (`types/datetime.go:313`).
- **`extractPeriod`:**
  - un límite ausente o ilegible queda en su centinela (`1000-01-01T00:00:00Z` y `9999-12-31T23:59:59Z`);
  - la precisión es la de `start`, o la de `end` si `start` falta o no se puede leer;
  - sin ninguno legible, no hay entrada;
  - si `upper < lower`, no hay entrada (con iguales sí la hay).
  - Un Timing no tiene `start` ni `end`, así que no produce nada.
- **`DateValue`:** `DateStart`, `DateEnd` (inclusivo) y `Precision`, que puede ser `Y`, `YM`, `YMD` o `YMDT`.

### 11.2 `serverdump`

Agrega `Dates []date` con `Param`, `Start` y `End` en RFC 3339 con nanosegundos, y `Precision`. Corre en UTC, porque `serverdump` no fija zona (§2.5).

**Raw ya viene normalizado.** El fhirpath de `server` (v1.14.0) entrega `DateTime.String()`: la fracción truncada a 3 dígitos y `+00:00` escrito como `Z` (`types/datetime.go:127-141, 313-336`). Toda prueba desde raw de un valor primitivo lee ese texto. Los límites dentro de un objeto (Period, Timing) conservan el JSON original.

### 11.3 `compareDates` (revisado tras la ronda adversarial, §11.6)

**Emparejamiento.** Por parámetro, con multiplicidad:
1. Se quitan los pares iguales.
2. A cada sobrante, de cualquiera de los dos lados, se le asigna un valor de raw distinto que lo pruebe. Es una asignación inyectiva, como en el 001f: un valor de raw no justifica dos intervalos.
3. Un sobrante sin prueba es una diferencia sin explicar, y el test falla.

**Igual** compara todos los campos:
- `Start` igual, y `End = DateEnd + 1 ns`;
- la precisión de un primitivo: `Y` con Year, `YM` con Month y `YMD` con Day;
- en un Period, la precisión de `server` tiene que ser la del primer límite legible de raw, leído aparte; la de `searchindex` es siempre None.

**Clases.** Cada una se prueba límite por límite: el otro límite tiene que coincidir. La prueba lee raw con su propio parser (`time.Parse` más las reglas de la ADR-008 escritas aparte, sin el extractor) y recalcula los dos lados. Cada clase tiene un caso positivo y uno negativo escritos a mano, y su mutación.

| Clase | Prueba desde raw | Por qué es deliberada |
| --- | --- | --- |
| C1. Fin de un valor con hora | El límite tiene hora en raw, `t = time.Parse(texto)`; `server` da `DateEnd = t` y `searchindex` da `End = t + ancho` (1 s, o 1 ms con fracción). El inicio coincide, y en un primitivo la precisión es `YMDT` contra Second o Millisecond | DESIGN §9, decisión 2; ADR-008 |
| C2. Centinela contra límite abierto | El objeto de raw no trae ese límite con valor; `server` da exactamente `1000-01-01T00:00:00Z` o `9999-12-31T23:59:59Z`, y `searchindex` lo deja abierto. El otro límite coincide. Hay controles cerrados con los años reales 1000 y 9999 | DESIGN §4 |
| C3. Period semiabierto que `server` descarta por su centinela | Con un solo límite cuyo valor queda más allá del centinela (`end` antes de 1000, o `start` después del 9999-12-31T23:59:59Z), `server` no da nada y `searchindex` da el intervalo abierto, recalculado desde raw | DESIGN §4 |
| C4. Timing | El objeto de raw se recalcula entero: la envolvente de `event` y `repeat.boundsPeriod`, con las reglas de la ADR-008 (límite abierto, `event` ilegible). `server` no da nada, y `searchindex` da exactamente esa envolvente o advierte «no absolute bounds» | ADR-008 (§3.1.1.4.7) |
| C5. Period invertido por menos del ancho | Los dos límites se leen; `upper < lower` en `server`, pero `End(end) > Start(start)` ya expandidos. `server` no da nada y `searchindex` da el intervalo recalculado | ADR-008 |
| C6. Zona mixta en un Period | Un límite trae offset y el otro no. `searchindex` lee el que no lo trae en el offset del otro, y `server` en UTC. Los dos lados se recalculan | ADR-008 |
| C7. Pérdida por evaluación por elemento | La clase del 001f (`perElementTrigger`): raw da valores, `server` no da ninguno y cada intervalo de `searchindex` sale de un valor de raw | Defecto de `server` (001f) |

**Fuera de la tabla, a propósito:**
- La fracción de más de 3 dígitos (antes D2): `server` nunca la ve, como se explica en §11.2.
- El `string` leído como fecha, el límite de Period ilegible y la hora o el minuto sin segundos (antes D5 a D7): no aparecen en ninguna de las seis fuentes (sonda de Fable). Si un día aparecen, quedan como diferencia sin explicar, que es lo seguro. Su comportamiento se prueba en los casos a mano del 002a.

**Cobertura del diferencial.** Los generados traen cada Period con los dos límites iguales, y ninguno abierto: el diferencial sobre ellos ejercita casi solo C1. C2 sale de los ejemplos oficiales. El dorado de clases cuenta cada clase por fuente; una cuenta que llega a cero falla.

### 11.4 Sustitución de formas (revisado, §11.6)

- **Dónde:** las hojas date, dateTime e instant que alcanza una expresión `date`. La muestra se toma por estrato: recurso, tipo y contexto (primitiva del parámetro, `start` o `end` de un Period, `event` de un Timing), con una hoja por estrato.
- **Qué:** cada forma de la tabla de §4.3, más la fracción de 10 dígitos y el segundo 60, y pares de Period con límites de precisión y zona distintas.
- **Contra qué:** antes de usarlo, el oráculo independiente se amplía. `oracleDate` tiene que leer la hora o el minuto sin segundos y la hora sin zona. `expectedDate` tiene que seguir con los demás `event` cuando uno no se puede leer (ADR-008).
- **Costo:** la sustitución extrae solo los parámetros `date`. Se mide y se anota (hoy, `TestGeneratedResources` tarda 9,8 s con 754 MB).
- **HL7:** la tabla entera, por tipo y por versión, porque cuesta unos 4 s de carga más 0,02 s por recurso (sonda de Fable). Los veredictos esperados se escriben desde la prosa de `datatypes.html`, no desde la regex. Por ejemplo, el validador de R5 rechaza la hora sin zona aunque su regex la permita. Las verificaciones de regex, calendario y prosa quedan separadas de los errores del recurso. Una diferencia con lo esperado necesita la evidencia de la ADR-004.

### 11.5 Criterio de salida del 002b

- `make check-server-diff` no deja diferencias `date` sin explicar en ninguna fuente, y el dorado de clases por fuente está al día.
- La sustitución coincide con el oráculo ampliado en las tres versiones.
- La muestra de HL7 coincide con los veredictos esperados, salvo las divergencias de la ADR-004, cada una con su evidencia.
- Las mutaciones detectan:
  - una clase sin su prueba desde raw;
  - un raw que justifica dos intervalos;
  - un emparejamiento que pierde, duplica o permuta un intervalo, o que ignora `End` o la precisión;
  - un veredicto esperado cambiado.

### 11.6 Ronda adversarial del diseño (22-10-2026)

Codex (C) y Fable (F), en paralelo. Copia y sondas en `/private/tmp/claude-501/go-searchindex/adv002b/`. Codex tuvo que relanzarse: en el primer intento terminó sin revisar.

| # | Hallazgo | Quién | Resolución |
| --- | --- | --- | --- |
| A1 | D2 no puede ocurrir: el fhirpath de `server` trunca la fracción, y raw viene normalizado | C (A), F (A) | **Aceptado**, verificado en `fhirpath@v1.14.0/types/datetime.go:334` (`.%03d`). Se elimina D2, y §11.2 documenta la normalización de raw |
| A2 | El emparejamiento no está definido (multiplicidad, una prueba que se reutiliza) | C (A), F (M) | **Aceptado.** Pares iguales primero, luego una asignación inyectiva de raw; mutaciones de duplicar, perder y permutar |
| A3 | D4 y D8 prueban solo una parte | C (A), F (M) | **Aceptado.** Las clases se prueban límite por límite, y Timing se recalcula entero (C1, C4) |
| A4 | D5 no prueba la procedencia del `string` | C (A) | **Aceptado** al sacar D5: no aparece en ninguna fuente (A7) |
| A5 | D3 no cubre lo que el centinela descarta, ni los años reales 1000 y 9999 | C (A), F (M) | **Aceptado.** C2 exige el centinela exacto con controles cerrados, y C3 cubre lo que el centinela descarta |
| A6 | La sustitución está sesgada (una hoja por tipo), y el oráculo rechaza formas de la tabla | C (A), F (M) | **Aceptado.** Muestra por estrato, y el oráculo se amplía antes de usarlo |
| A7 | D5, D6 y D7 tienen cero ocurrencias en las seis fuentes | F (A) | **Aceptado.** Salen de la tabla; quedan como diferencia sin explicar si aparecen, y en los casos a mano del 002a |
| A8 | Falta la clase del Period invertido por menos del ancho | F (A) | **Aceptado:** C5 |
| A9 | La precisión de un Period, los límites iguales y el solapamiento de clases no tienen contrato | C (M) | **Aceptado.** «Igual» compara todos los campos; las clases se aplican por límite |
| A10 | La zona mixta en un Period difiere aunque todo corra en UTC | C (M) | **Aceptado:** C6 |
| A11 | La muestra de HL7 está poco definida: falta la fracción de 10 dígitos, faltan pares de Period, y los veredictos deben salir de la prosa | C (M), F (M) | **Aceptado.** La tabla entera, con los esperados desde la prosa |
| A12 | Los Period generados tienen los dos límites iguales y ninguno abierto | F (M) | **Aceptado.** Se declara en §11.3, y el dorado cuenta las clases por fuente |
| A13 | D6 contradice a `searchindex` cuando `fhirpath` sí lee el límite | F (M) | **Aceptado** al sacar D6 (A7) |
| A14 | Falta la clase del 001f de evaluación por elemento | F (M) | **Aceptado:** C7 |
| A15 | Costo de la sustitución | F (B) | **Aceptado.** Solo los parámetros `date`, y se mide |
| A16 | La causa del rechazo de la hora sin segundos está mal citada | F (B) | **Aceptado:** es `String()`, que imprime `T10:30` |

### 11.7 Primera corrida del diferencial con fechas (22-10-2026)

**Hecho:**
- los casos a mano de `compareDates`, en `diff_server_dates_unit_test.go`: positivo y negativo por clase, y el emparejamiento;
- `compareDates`, en `diff_server_dates_test.go`;
- `serverdump` con `Dates`.

**Resultado:** la primera corrida dejó 71 diferencias sin explicar, de tres causas. Cada una se verificó en raw y en el código o las definiciones de `server`, y quedó como clase con sus casos a mano (`TestDiffDateClassesFromTheFirstRun`):

| Causa | Dónde | Evidencia | Clase |
| --- | --- | --- | --- |
| `server` carga `effective` de `hl7.fhir.uv.extensions` 5.2.0, con otra expresión: `CodeSystem.extension('…codesystem-effectiveDate').value`, y lo mismo para ValueSet. Raw da 0 valores | R5, CodeSystem y ValueSet | `serverdump` ahora escribe en raw la expresión que evaluó `server` (`rawEval.Expression`). La clase exige que sea distinta de la del núcleo | Definición distinta |
| La evaluación por elemento de `server` pierde una rama de la unión: raw trae el `boundsPeriod`, y `server` solo da el `event` | R5 `combo-date` (MedicationRequest-medrx0318) | Raw trae más valores que `server`, y la expresión tiene unión y `.ofType(`. El intervalo de `searchindex` es la lectura recalculada de ese valor de raw | Rama de la unión perdida (la `unionLoss` del 001f) |
| `server` lee como fecha un `scheduledString`, `"2011-06-27T09:30:10+01:00"`, y `searchindex` lo reporta en Unsupported (§3.1.1.4.7: un `string` no tiene semántica de fecha) | R4 y R4B `activity-date` (CarePlan f001 a f003) | `searchindex` reportó un `string` en Unsupported para esa URL, como en la clase E del 001f, y el valor de `server` es la lectura recalculada de ese valor de raw | String leído como fecha |

**Corrección del diseño:** §11.3 sacaba el `string` leído como fecha (D5) porque no aparecía en ninguna fuente. Esa sonda estaba equivocada: aparece en tres ejemplos oficiales de R4 y R4B. Vuelve como clase.

Las lecturas alternativas de un mismo valor de raw (la rama perdida, el `string`) comparten la asignación inyectiva: una asignación usa a lo sumo una.

**Segunda corrida:** quedó una sola diferencia, en el generado `MedicationRequest_lists` de R5 (`combo-date`). El recurso trae 13 `dosageInstruction` con el mismo `event`. La unión de FHIRPath (`|`) quita los duplicados, así que raw y `searchindex` dan el valor una vez; la evaluación por elemento de `server` lo da 13 veces. La clase «copia repetida por la evaluación por elemento» exige una unión con disparador por elemento, y cuenta solo las copias de `server` que exceden las de raw (`TestDiffDateUnionRepeat`).

**Tercera corrida:** ninguna diferencia `date` sin explicar en las seis fuentes. El dorado de clases (`testdata/server-diff-classes.json`) solo agrega las clases de fecha; las cuentas anteriores no cambian. C3, C5 y C6 no aparecen en ninguna fuente, y las cubren los casos a mano. Costo de `make check-server-diff`: 109 s y 753 MB de RSS máximo.

### 11.8 Oráculo ampliado y sustitución (22-10-2026)

**Oráculo** (`generated_test.go`):
- `oracleDateIn` lee también la hora y el minuto sin segundos, la hora sin zona (en la zona que se le pasa), la fracción larga y el segundo 60;
- `oracleDateReasons` da las advertencias de cada forma por tipo, desde la tabla de la ADR-008, escrita aparte de `validForm`;
- `expectedDate` lee el límite sin zona en el offset del otro, advierte la forma de cada límite y sigue con los demás `event` cuando uno no se puede leer.

Sus casos a mano están en `TestOracleDate`, `TestOracleDateReasons` y `TestOracleExpectedDate`. Con él, `TestGeneratedResources` y `TestOfficialExamples` siguen en verde.

**Sustitución** (`TestDateFormSubstitution`, `date_substitution_test.go`):
- **Muestra:** una hoja por estrato (recurso, tipo y contexto: primitiva, `start` o `end` de un Period, `event` de un Timing), entre las que alcanza una expresión `date`.
- **Ubicación con sonda:** la hoja recibe un valor único y se evalúan las expresiones. Los resultados que la contienen (la hoja o el Period o Timing que la trae) son los que cambian.
- **Formas:** la tabla de `dateForms`, más la fracción de 10 dígitos, el segundo 60 y un offset negativo. En cada `start` de un Period con `end`, seis pares: zona mixta en los dos sentidos, día sin zona contra offset, precisiones distintas, e invertido por menos del ancho y por más.
- **Contrato:** cada resultado que contiene la hoja pasa de la lectura del oráculo con la sonda a la lectura con la forma, y nada más cambia, ni las entradas ni las advertencias. La lectura con la sonda también se compara con el índice.
- **Extracción:** solo los parámetros `date` (`dateOnly`).

**Corrida:** R4 da 320 estratos y 4.092 sustituciones; R4B, 309 y 3.942; R5, 346 y 4.422. Todas coinciden con el oráculo.

**Costo:** 4,2 s y 700 MB de RSS máximo, casi todo en los generados.
- La primera versión tardaba 44 s. Sondeaba en cada instancia las hojas que ninguna expresión alcanza; ahora las rutas sin alcance se guardan.
- Además, el oráculo ya no reconstruye las hojas, y el JSON de cada caso sale de reemplazar la sonda en los bytes.

**Sonda de detección:** se anuló a mano la lectura en el offset del otro límite en `periodRange`. La sustitución dio 69 diferencias, y el código se restauró. Las mutaciones formales van en `scripts/mutations.py`.

### 11.9 Muestra de HL7 de la tabla de formas (22-10-2026)

**`TestHL7DateForms`** (`hl7_dateforms_test.go`, tag `hl7`):
- **Población:** por versión, cada forma de la sustitución en un `date` (`Patient.birthDate`), un `dateTime` (`Patient.deceasedDateTime`) y un `instant` (`Patient.meta.lastUpdated`), más los seis pares de Period (`Patient.name.period`). Son 42 recursos.
- **Juicio:** `validator_cli` en el ambiente fijado, a través de `judgeHL7`, que se generalizó desde `updateVerdicts`. No se rehacen los repro ni la prueba de orden.
- **Veredictos:** en `testdata/hl7/date-forms-{r4,r4b,r5}.jsonl`.
- **Lo esperado** sale de la definición de cada tipo en el package núcleo y de la expresión de per-1. Una forma inválida tiene que dar su error en el elemento que la lleva.
- **Makefile:** `make check-hl7` lo verifica sin Java, y `make hl7` lo juzga.

**Corrida:** 384 s con 2 JVM, 1 GB de RSS máximo. Todo coincide con lo esperado, y confirma dos diferencias entre versiones:
- la regex de R5 limita la fracción a 1–9 dígitos (`(\.[0-9]{1,9})?`), y HL7 rechaza la de 10 en R5 y la acepta en R4 y R4B;
- R5 rechaza la hora sin zona, aunque su regex la permite.

**Dos expectativas mías estaban mal; HL7 tenía razón:**
- **«2020» contra «2020-01» en R4 y R4B:** `start <= end` compara precisiones distintas con el año igual y da vacío. Un invariante tiene que dar verdadero, así que es inválido.
- **«2020-01-16» contra «2020-01-15» en R5:** per-1 de R5 es `start.lowBoundary() <= end.highBoundary()`. Un dateTime sin zona toma +14:00 en su `lowBoundary` y −12:00 en su `highBoundary`, así que se cumple. Lo invertido por menos del ancho también se cumple en R5.

**Hallazgos para decidir (usuario):**

| # | Hallazgo | Efecto en `searchindex` | Opciones |
| --- | --- | --- | --- |
| H1 | En R5, per-1 acepta Periods cuyos límites, leídos en la zona de la llamada o en el offset del otro, quedan invertidos: entre dos días sin zona, hasta unas 26 h, y con un límite sin zona frente a uno con offset | `periodRange` los descarta con «Period ends before it starts». La ADR-008 (y `adr001.go:456`) afirma que un Period que cumple per-1 nunca se descarta con zona mixta, y en R5 no es cierto | (a) Seguir descartándolos con su advertencia: la lectura en la zona de la llamada sí está invertida. Se corrige la afirmación de la ADR y se agrega un caso. (b) Indexarlos, por ejemplo con la envolvente de los dos límites. Cambia la semántica, y tendría que ser igual para las tres versiones |
| H2 | La regex de R5 admite de 1 a 9 dígitos de fracción | `searchindex` indexa la fracción de 10 dígitos de R5 al milisegundo y sin advertir la forma inválida. La tabla de la ADR-008 no mira la versión | (a) Dejarlo así y documentarlo: el valor se lee igual. (b) Leer la regex del package para advertir la forma, como dato de la versión |

Recomendación: (a) en los dos. En H1, (b) inventaría un intervalo que la lectura en la zona no da. En H2, la advertencia no cambia el índice.

**Decisión del usuario (22-10-2026): (a) en los dos.**
- H1: la ADR-008 y el comentario de `periodRange` ya no dicen que un Period que cumple per-1 nunca se descarta. Hay dos casos nuevos en `date_test.go`: los días invertidos y el límite invertido en el offset del otro, los dos válidos en R5. La ronda 1 (Fable F2) corrigió el segundo: tenía un dateTime con hora y sin zona, inválido en sí mismo. Ahora es un día sin zona frente a un offset, y ese par se agregó a la muestra de HL7.
- H2: queda documentado en la ADR-008.
- Además se corrigió el comentario del caso «mixed precision»: HL7 lo rechaza en R4 (per-1 da vacío).

### 11.10 Mutaciones del 002b (22-10-2026)

En `scripts/mutations.py` hay 21 mutaciones nuevas, de B1 a B21: `compareDates` (igualdad, emparejamiento y prueba de cada clase), el oráculo ampliado y el veredicto esperado de HL7. Los oráculos nuevos entran en `ORACLES`.
- Primera corrida (`docs/evidence/2026-10-22-1943-mutations.md`): 20 de 21 detectadas.
- **B4** (un valor de raw que justifica dos intervalos) no se detectó. En los casos a mano, cada nodo con lado de `server` consume un valor de `server`, así que la reutilización fallaba por otro lado. Se agregaron dos casos sin lado de `server`: un Timing y un valor C7 usados dos veces.
- Con esos casos, B4 se detecta (`docs/evidence/2026-10-22-1950-mutations.md`).
- Mutaciones completas antes de la ronda 1 (`docs/evidence/2026-10-22-1952-mutations.md`): todas detectadas, salvo T25, que no se aplicó porque apuntaba al código del oráculo anterior. Actualizada al código nuevo, se detecta (`docs/evidence/2026-10-22-2112-mutations.md`).

### 11.11 Ronda 1 del code review (22-10-2026)

Codex (`codex:codex-rescue`, con escritura en una copia) y Fable, en paralelo y sin mi razonamiento. Cada hallazgo confirmado tiene un test que fallaba antes de corregirlo (`TestDiffDateRound1` y casos nuevos en `TestDiffDateClasses`), y cada corrección tiene su mutación (B22 a B29).

| # | Hallazgo | Sev. | Resolución |
| --- | --- | --- | --- |
| C1 | El valor de raw de un par igual seguía libre y podía probar otro intervalo | M | **Confirmado y corregido:** el par igual marca usado su nodo (B22) |
| C2 | El lector de raw aceptaba días fuera del calendario, la hora 24 y el segundo 60 en `server` | M | **Confirmado y corregido:** el lector y el oráculo validan el calendario; `server()` no lee el segundo 60, como `time.Parse` (B23 a B25) |
| C3 | La sustitución comparaba solo los parámetros que contienen la hoja; un cambio en otro pasaba sin verse | M | **Confirmado y corregido:** compara todos los parámetros date del recurso. Sin mutación propia: haría falta un defecto de producción que toque solo otro parámetro, y las mutaciones de fechas existentes ya lo ejercitan |
| C4 = F1 | C6 sola (zona mixta sin otra clase) quedaba sin explicar | M | **Confirmado y corregido** (B26), con el caso «C6 alone» de fin en día |
| F2 | El caso «inverted in the other offset, valid in R5» usaba un dateTime con hora y sin zona, inválido en sí mismo; la ADR-008 afirmaba lo mismo | M | **Confirmado.** El caso es ahora un día sin zona frente a un offset, la ADR y §11.9 se corrigieron, y el par entra en `periodPairs` y en la muestra de HL7 (`TestHL7DateForms`), que lo juzga |
| F3 | La clase «string read as date» se activa por parámetro, no por valor | B | **Límite documentado:** `Unsupported` es un conjunto por `Extractor` (`extractor.go:56`), sin cuenta por recurso. La alternativa solo explica un valor que falta del lado de `searchindex` |
| F4 | Faltan los bordes de la inversión: límites en el mismo instante e invertido por exactamente el ancho | M | **Aceptado:** tres casos nuevos y las mutaciones B27 y B28 |
| F5 | El lector de raw no documentaba el calendario | B | Corregido con C2; comentario de `rawDateForm` al día |
| F6 | La clase de definición distinta compara la expresión como texto | B | **Límite documentado:** `server` carga además `hl7.fhir.uv.extensions` y su expresión es otra cadena; una diferencia de texto sin efecto en la semántica también entraría en la clase, pero la clase exige que `server` haya evaluado otra expresión |
| F7 | La sustitución salta las rutas sin alcance sin contarlas | B | **Aceptado:** el log las cuenta |
| F8 | C7 le cambiaba la clase a un Timing del mismo parámetro | M | **Confirmado y corregido:** «C7 with a Timing» (B29) |

**Mutaciones antes de la ronda 2:**
- Primera corrida (`docs/evidence/2026-10-22-2136-mutations.md`): todas detectadas salvo **B24** (el lector de raw acepta la hora 24). Ningún caso tenía una hora 24. Se agregó «hour 24 is no proof» a `TestDiffDateRound1`.
- Segunda corrida (`docs/evidence/2026-10-22-2303-mutations.md`): todas detectadas.
- `make hl7` juzgó el par nuevo de Period: válido en R5, inválido en R4 y R4B, como se esperaba.

### 11.12 Ronda 2 del code review (22-10-2026)

Solo los hallazgos de la ronda 1, el registro y el diff nuevo, con tope de palabras. Codex no deja hallazgos de severidad media o mayor: aplicó B22 a B29 una por una, y cada una hace fallar un oráculo. Fable deja uno medio y dos bajos.

| # | Hallazgo | Sev. | Resolución |
| --- | --- | --- | --- |
| R2-1 | El límite F3 estaba subestimado. `Unsupported` se agrupa por URL, y `clinical-date` es una URL para muchos recursos: un `performedString` de Procedure hacía que la clase string explicara un dateTime de Observation que `searchindex` perdiera | M | **Confirmado** con el experimento de Fable y `TestDiffDateRound2`. **Corregido sin tocar producción:** la clase exige ahora la prueba por valor. `modelStringsOf` evalúa la expresión con el modelo de la versión sobre el recurso, y cada texto que el modelo tipa `string` explica a lo sumo tantos valores como da (B30, B31; `TestModelStringsOf` en las tres versiones). Se descartó la opción (a) de Fable, un Warning por valor no soportado en `Result`: es un cambio de producción y de diseño, y la prueba se puede obtener en el test. El dorado de clases no cambia, y sin la prueba R4 y R4B dejan diferencias sin explicar: los strings reales sí se prueban. El test sigue en unos 800 MB de RSS con la prueba y sin ella |
| R2-2 | C6 se marcaba aunque el límite con zona tuviera offset cero («Z»), donde las dos lecturas coinciden | B | **Corregido:** con offset cero no hay zona mixta. Caso «C6 with Z is no mixed zone» y mutación B32 |
| R2-3 | «Solo un día sin zona» frente a un offset: un año o un mes tampoco llevan zona | B | **Corregido** en la ADR-008, `hl7_dateforms_test.go` y `date_test.go` |

F6 queda verificado con los volcados: las únicas expresiones date distintas son las de `CodeSystem.effective` y `ValueSet.effective` en R5, definiciones realmente distintas.

**Mutaciones antes de la ronda 3:**
- Primera corrida (`docs/evidence/2026-10-23-0039-mutations.md`): todas detectadas, salvo B15, que no se aplicó porque R2-1 cambió la condición. Al actualizarla, se agregó a `TestDiffDateRound2` el caso «string typed by the model, not reported»: la prueba del modelo sola no basta, el string tiene que estar en `Unsupported`.
- Segunda corrida (`docs/evidence/2026-10-23-0222-mutations.md`): todas detectadas.

### 11.13 Ronda 3 del code review (23-10-2026): converge

Solo los hallazgos de la ronda 2, el registro y el diff nuevo. **Ninguno de los dos revisores deja hallazgos de severidad media o mayor.**
- **Codex:** pasan los tests de fechas, `make check` y el diferencial real. B15, B30, B31 y B32 se detectan, y sus sondas sobre la prueba por valor y el offset cero no encuentran nada.
- **Fable:** verificó la alineación de `texts` con los nodos y el consumo de la prueba. Simuló sobre los volcados que `searchindex` pierde todo valor de `clinical-date`: con la prueba quedan 198 diferencias sin explicar en los generados de R4; sin ella, 35, porque un string ajeno enmascaraba 163 dateTime. R2-2 se cumple con `Z`, `+00:00` y `-00:00`.

| # | Hallazgo | Sev. | Resolución |
| --- | --- | --- | --- |
| R3-1 | La prueba por valor se consume en el orden de raw, y el paso de pares iguales marca el nodo por clave. Si una expresión diera, en un recurso, un string y un dateTime con el mismo texto, quedaría una diferencia sin explicar espuria (nunca una máscara) | B | **Límite documentado:** Fable verificó en los SearchParameter de R4, R4B y R5 que hoy no se alcanza. Toda unión dentro de un recurso, en un parámetro date, filtra un único choice con `as` u `ofType`, y los elementos repetibles no mezclan string y dateTime. Si apareciera, el diferencial falla: es ruido conservador |

### 11.14 Cierre del 002b (23-10-2026)

- **Criterio de salida (§11.5): se cumple.**
  - `make check-server-diff` no deja diferencias `date` sin explicar, y el dorado de clases está al día.
  - La sustitución coincide con el oráculo en las tres versiones.
  - La muestra de HL7 coincide con los veredictos esperados.
  - Las mutaciones detectan cada clase sin su prueba, el raw reutilizado, los errores de emparejamiento y los veredictos cambiados.
- **Evidencia:** `docs/evidence/2026-10-23-0345.md` (`make check`, packages, generador, HL7 con `TestHL7DateForms`, causas y diferencial; `make evidence` ahora corre también `TestHL7DateForms`).
- **Mutaciones sin caché:** `docs/evidence/2026-10-23-0350-mutations.md`, todas detectadas.
- **Code review:** converge en la ronda 3 (§11.11 a §11.13).
- **Docs:** DESIGN §7 (qué prueba el diferencial con fechas, filas C5 y C6), CLAUDE.md (`check-hl7` y `check-server-diff`), ADR-008 (H1, H2 y la redacción de zona mixta).
- **Límites documentados:** F3/R2-1 (la clase string, ahora con prueba por valor), F6 (la clase de definición, por texto) y R3-1 (string y dateTime con el mismo texto en una expresión: hoy no ocurre).
- Sin commit, salvo que el usuario lo pida.
