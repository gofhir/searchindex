# Incremento 001c-2 — Cada recurso se valida en su propia corrida

**Estado:** paso 4, aprobación del usuario del plan ajustado · **Fecha:** 18-10-2026 · **Proceso:** `NUCLEO.md` §10
**Origen:** la ronda adversarial del 001d (Fable 2) encontró un defecto de validator_cli 7.0.2 que depende del orden del lote.
- **Qué pasa:** un recurso que pasa solo falla si va después de otro en la misma corrida.
- **Consecuencia:** los veredictos del 001c dependen de la composición de los lotes de 1.000, y esa composición cambia con la caché. No son reproducibles.
- **Decisión del usuario (18-10-2026), opción A:** validar cada recurso en su propia corrida, con varias corridas en paralelo.

## 1. Revisión previa

### 1.1 El defecto

Reproducido en `scratchpad/verify-001d/`. El mismo `Measure` (`criteria.language = text/cql`) da:

| Corrida | Resultado |
| --- | --- |
| Solo | `MEASURE_M_CRITERIA_CQL_NO_LIB` |
| Dos copias en un lote, la primera | `MEASURE_M_CRITERIA_CQL_NO_LIB` |
| Dos copias en un lote, la segunda | además, `UNABLE_TO_INFER_CODESYSTEM` y `Terminology_TX_NoValid_16`, dos veces |

Según Fable, desde ahí todo código `bcp:13` y `bcp:47` del lote falla. El issue queda redactado en el anexo A del 001c y no se publica sin la aprobación del usuario.

### 1.2 Mediciones

| Qué | Valor |
| --- | --- |
| Corrida de un archivo | ≈6 s de reloj, 9 s de CPU |
| Memoria por proceso (RSS) | 0,7–0,8 GB |
| Máquina | 12 núcleos, 24 GB |
| Población completa, con 8 procesos | 5.270 × 6 s / 8 ≈ 66 min desde cero; después, incremental por contenido (la caché del 001c). Estimación previa a la decisión de 2 procesos como máximo: medido después, 238 min con 2 (§5) |

### 1.3 Por qué no es un workaround (principio 10)

- **Qué cambia:** validar un recurso por corrida es el uso normal de validator_cli, el mismo que validar un recurso suelto. El lote era una optimización nuestra, y el defecto es que el validador arrastra estado de un recurso al siguiente.
- **Qué no cambia:** no se reescriben entradas ni salidas, y no se reintenta ante errores específicos. Cada veredicto pasa a ser una función del recurso y del ambiente, no de sus vecinos de lote.
- **Alternativa descartada:** el modo `-watch-mode` reutiliza el mismo motor, así que es de esperar que arrastre el mismo estado.

### 1.4 Del runner copiado de mutator

| Pieza | Decisión |
| --- | --- |
| `batch` (lotes de 1.000 y aislamiento de abortos) | **Descartar.** Con un archivo por corrida no hay a quién culpar: la excepción es de ese archivo |
| `parseLog` | **Tomar,** con la nueva forma: un archivo por log |
| `Cache` | **Tomar** sin cambios. La clave es el contenido |
| Timeout | **Mejorar:** de 15 min por lote a uno por archivo, configurable, con un default medido |

## 2. Alcance

**Dentro:**
1. **`Runner.Validate`** valida cada archivo en su propia invocación de validator_cli, con un pool de `Workers` procesos: **2 como máximo**, por decisión del usuario del 19-10-2026; `SEARCHINDEX_HL7_WORKERS` puede bajarlo a 1. Cada corrida tiene su propio `-output` y un `-txCache` compartido, que solo es caché de terminología y con `-tx n/a` está vacía. Mutator también lo compartía.
2. **Las excepciones:** cualquier excepción de una corrida es del único archivo de esa corrida. Si la corrida no escribe salida, el archivo queda sin veredicto, nunca como válido.
3. **La regeneración:** `make hl7` regenera todos los veredictos (`testdata/hl7`) con el runner nuevo. Se mide el tiempo y se compara el antes y el después por clase.
4. **El issue del defecto** va al anexo A del 001c.

**Fuera:** el 001d, que sigue después con su plan rehecho.

## 3. Criterio de salida

1. **Un test unitario con un `exec` falso** verifica que cada invocación recibe exactamente un archivo, que se respeta el máximo de `Workers` en paralelo y que una excepción queda solo en su archivo.
2. **Un test de independencia de orden con Java,** en `make hl7`: validar dos copias del repro de §1.1 da el mismo veredicto para las dos.
3. `make hl7` desde cero termina y se mide su tiempo con el máximo de 2 procesos (§2.1); después retoma desde la caché en minutos. `make check`, `make check-hl7` y `make mutations` en verde. **Corrección (ronda 2 del code review, Fable 4):** decía «menos de 90 min con 8 procesos», que quedó sin sentido con el máximo de 2 que decidió el usuario. Medido: 238 min desde cero con 2 y la máquina cargada; retoma en 2 min.
4. **El cambio de veredictos se reporta por clase.** Se espera que bajen `UNABLE_TO_INFER_CODESYSTEM` y `Terminology_TX_NoValid_16`. Cualquier otra diferencia se clasifica con evidencia.

## 4. Mutaciones nuevas

- Un pool que agrupa dos archivos por corrida.
- Un pool sin límite de procesos.
- Una excepción atribuida a otro archivo.
- Un archivo sin salida contado como válido.

## 5. Registro

**Ronda adversarial (18-10-2026)** con Codex (7 hallazgos, en modo escritura sobre una copia) y Fable (8). Verifiqué yo el central (`scratchpad/verify-001c2/`).

- **El defecto no es de lote; es de sesión** (Codex 1, Fable 1, alta; confirmado). La **primera repetición de un código contra `mimetypes`** en una misma corrida envenena la sesión del validador, y desde ahí falla todo código `bcp:13` y `bcp:47` posterior.
  - Ocurre dentro de un solo recurso: un `Measure` con el grupo duplicado falla en `group[1]`.
  - No lo disparan `image/png` repetido ni `en` repetido.
  - En R4 (4.0.1) no aparece.

  **Consecuencias:**
  - Aislar por recurso elimina la contaminación *entre* recursos, que es la que hace no reproducibles los veredictos. **Corrección (ronda 1 del code review, Fable 5):** no explicaba los errores de R5 de la población actual. Ahí `Terminology_TX_NoValid_16` sigue en casi todas las instancias, porque viene de `Resource.language` de relleno («Invalid displayLanguage: 'gen-…'»), y la divergencia de `mimetypes` explica 0 instancias generadas. El efecto real del cambio fue sobre `rng-2` en R4 y R4B. Esto le importa al 001d. No elimina la que ocurre *dentro* de un recurso.
  - Esa interna sí es reproducible, porque depende solo del recurso. Va como **divergencia** de la ADR-004: incompleta, nunca válida. Lleva su repro, el `Measure` con el grupo duplicado.
  - No se deduplica ni se reintenta (principio 10).
  - El issue del anexo A del 001c se reescribe con el disparador correcto.
- **Aceptados:**
  - **Caché del 001c** (Codex 2, alta): hoy reproduciría veredictos juzgados en lote. → La identidad de la caché incluye el protocolo de validación («un recurso por corrida»), y las entradas de lote se invalidan. Se prueba con una caché ya poblada.
  - **Progreso** (Codex 3, Fable 6): una corrida que falla no puede perder las terminadas. → Cada resultado se registra al terminar, con un único escritor; una corrida fallida queda sin veredicto. Se prueba la reanudación.
  - **Fallo operativo** (Codex 4): se distingue de una excepción del validador (`jvmState`: OOM y similares). Un fallo operativo no se guarda como veredicto del recurso.
  - **Concurrencia** (Fable 5): `-output` único por corrida, con test y mutación.
  - **Home y `-txCache` compartidos** (Codex 5, Fable 3 y 4): medido, 4 JVM simultáneas no modifican el home, y `-txCache` solo escribe `version.ctl`. → `Probe` en serie antes del pool, verificar al cerrar que el home no cambió y corregir el comentario de `Runner.Home`.
  - **Recursos** (Codex 6, Fable 7):
    - workers con mínimo de 1;
    - `-Xmx` acotado: el `Runner` acepta flags de la JVM;
    - timeout por archivo;
    - el tiempo se mide con 8 workers reales sobre 100 archivos. La estimación de Fable es ≈105 min desde cero, sobre el criterio de 90, así que el criterio se fija con esa medición.
  - **Tests** (Codex 7, Fable 8): un fixture con código repetido dentro de un recurso, con clasificación estable y explicada por la divergencia; un test con caché antigua; `Probe` en serie.
- **Principio 10** (Fable 2, Codex 7): una corrida por recurso es uso normal del validador, no un workaround. Su justificación queda acotada: el veredicto es función del recurso y del ambiente, y la contaminación interna se declara como divergencia.


**Implementación (19-10-2026):**
- **El pool,** con tests primero. Máximo de 2 JVM por decisión del usuario.
- **`make hl7`:**
  - desde cero, 238 min con 2 procesos y la máquina cargada por procesos ajenos;
  - 3 corridas de R4 fallaron por `No space left on device` y quedaron como fallo operativo, sin registrar, como se diseñó;
  - liberado el espacio, retomó desde la caché en 2 min.
- **Antes y después** (veredictos versionados del 001c contra los de ahora):
  - **R5:** 0 instancias cambian.
  - **R4 y R4B:** cambian 111 y 132, todas por `rng-2`. En lote, el invariante daba casi siempre su fallo ordinario (112 y 133); de a uno, da siempre el NPE ya declarado como divergencia (129 y 149). El resultado de `rng-2` también dependía del estado de la corrida, y ahora es determinista. Queda un `rng-2` ordinario por versión.
- **La divergencia de `mimetypes`:** `checkRepros` confirma que reproduce exactamente en R5 y en ninguna otra versión. `checkOrderIndependence` pasa.

**Code review, ronda 1 (19-10-2026),** con Codex (modo escritura) y Fable. Cada uno usó a lo sumo 1 Java. **No converge.**
- **Codex** trajo 3 hallazgos confirmados con tests, que verifiqué contra el código del repo y pasaron a `review_regression_test.go`:
  1. **(alto)** un OOM con salida escrita se guardaba como veredicto;
  2. **(medio)** un disco lleno se guardaba como excepción;
  3. **(medio)** una cancelación perdía lo ya terminado del tramo.

  Corrección: `operational(log)` (OOM, disco, `java.io.*`) se mira *antes* de aceptar la salida y manda a `Failed`. Medido: 0 de 20 corridas reales traen una señal operativa. La caché registra lo terminado antes de propagar la cancelación. Mutaciones Q7 y Q8.
- **Fable:**
  - **1 (medio):** la evidencia de mutaciones decía que Q1 no compilaba; ya estaba corregida, y se regenera. Faltaba la mutación «dos archivos por corrida»: es Q9.
  - **2 (medio):** el OOM atrapado sin aborto; lo cubre el arreglo de Codex 1.
  - **3 (bajo):** un timeout se clasificaba como excepción del archivo. Ahora es `errFileTimeout`, va a `Failed` y tiene test y mutación Q10.
  - **5 (bajo, documentación):** se corrigió la afirmación sobre R5, arriba.
  - **7 (bajo):** `copy` ya no tapa la función predefinida, y no hay `t.Fatal` fuera de la goroutine del test.

**Code review, ronda 2 (19-10-2026),** con Codex (modo escritura) y Fable, cada uno sobre su copia (`scratchpad/review2/`). Mutaciones antes de la ronda: 98 de 98 detectadas ([`2026-10-19-1132-mutations.md`](../evidence/2026-10-19-1132-mutations.md)). **No converge.**
- **Los dos (medio, confirmado):** el arreglo de la cancelación de la ronda 1 hacía **panic**. Si una corrida terminaba bien después de que otra cancelara el contexto, llegaba con `err` nulo a `err.Error()`. El test de la ronda 1 no lo veía porque usaba `Workers: 1`. → El plazo vencido y la cancelación se miran por separado, y la cancelación usa `ctx.Err()`. La corrida queda en `Failed` para retomarla. Test con 2 workers y mutación Q11.
- **Codex 2 (medio, confirmado):** `operational` buscaba sus señales en todo el log, incluidas las rutas. Un archivo llamado `java.io.IOException.json` quedaba en `Failed` para siempre; Codex lo reprodujo con validator_cli real. → Las rutas que el runner le pasó (el archivo y su directorio) se quitan del log antes de buscar. Test y mutación Q12. Fable verificó con Java que los textos del recurso no salen al log: van solo a `-output`.
- **Fable 2 (bajo):** una excepción fatal durante el archivo se perdía si había salida. → Se conserva como excepción del archivo. Test y mutación Q13.
- **Fable 3 (bajo):** el protocolo no estaba en la cabecera de `testdata/hl7/*.jsonl`, así que `make check-hl7` habría aceptado veredictos de lote. → `Header.Protocol`, obligatorio al leer y comparado en `Stale`; se agregó a las tres cabeceras versionadas. Tests y mutación Q14; H24 se ajustó a la línea nueva.
- **Fable 4 (bajo, documentación):** el criterio de §3.3 se corrigió, arriba.
- **Fable 5 (bajo, descartado):** registrar lo terminado antes de fallar por un archivo sin resultado. Choca con una decisión que ya tiene su test (`TestCacheRefusesAFileTheOracleDidNotJudge`): un oráculo que deja un archivo fuera está roto, y no se registra nada de su tramo. Con el `Runner` actual no se alcanza.
- **Verificación:** `make check` y `make check-hl7` en verde. Las mutaciones afectadas (Q6, Q7, Q10 a Q14 y H24) se detectan todas ([`2026-10-19-1305-mutations.md`](../evidence/2026-10-19-1305-mutations.md)).

**Code review, ronda 3 (19-10-2026),** con Codex y Fable (`scratchpad/review3/`). **No converge,** pero sin hallazgos en el código de producción: los dos de severidad media eran de la red de seguridad, y venían de la ronda 2.
- **Los dos (medio, confirmado):** en `TestReadVerdictsRejects`, la cabecera de los casos negativos no tenía `protocol`. Todos se rechazaban por eso antes de llegar al defecto que querían probar, así que H13 y H19 quedaban sin detectar. → `protocol` en esa cabecera y un caso «header without protocol».
- **Los dos (medio, confirmado):** H6, H16 y H21 ya no se aplicaban a las líneas cambiadas en la ronda 2. Pasó porque en la ronda 2 corrí solo el subconjunto de mutaciones que creí afectado. → Patrones actualizados y Q15 (cabecera sin `protocol` aceptada). Además, `scripts/mutations.py` termina con error si se le pasa un identificador que no existe; antes daba un reporte vacío que decía «todas detectadas».
- **Fable 3 (bajo):** si validator_cli anunciaba una excepción durante el archivo sin imprimir su clase, y la salida estaba escrita, el archivo quedaba juzgado limpio. → Excepción `unknownException` del archivo. Test y mutación Q16. Q13 se ajustó a la línea nueva.
- **Verificado por Fable sin hallazgos:** las correcciones de la ronda 2, incluida una corrida real de validator_cli. Quitar las rutas del log no oculta señales reales, y los textos del recurso no salen al log.
- **Verificación:** `make mutations` completo con las correcciones de los dos medios: 103 de 103 detectadas ([`2026-10-19-1454-mutations.md`](../evidence/2026-10-19-1454-mutations.md)). Después del arreglo de Fable 3, `make check` en verde y Q11, Q12, Q13 y Q16 detectadas ([`2026-10-19-1458-mutations.md`](../evidence/2026-10-19-1458-mutations.md)).
- **Ronda final (decisión del usuario):** una ronda más, corta, solo sobre las correcciones de la ronda 3, por encima del tope de 3.

**Code review, ronda final (19-10-2026),** con Codex y Fable (`scratchpad/review4/`), solo sobre las correcciones de la ronda 3. **Converge:** ninguno deja hallazgos de severidad media o mayor.
- **Lo verificaron los dos:** H6, H13, H16, H19, H21 y Q11 a Q16 se aplican y las detecta el oráculo esperado. Un identificador desconocido termina con error. Fable instrumentó los tests con tabla, y cada caso de `TestReadVerdictsRejects` se rechaza por la razón que dice su nombre. Con siete escenarios, la excepción sin clase no da falsos positivos ni pisa una excepción más informativa.
- **Codex 1 (bajo):** el caso «empty» escribía `"\n"`, así que lo rechazaba la cabecera y no el archivo vacío. → Ahora escribe un archivo de cero bytes.
- **Fable 1 (bajo):** el chequeo de identificadores corría después de la línea base, que tarda unos 30 s. → Va antes.
- **Fable 2 (bajo):** el nombre de Q13 ya no describía el defecto. → `Q13-fatal-class-with-output-lost`.
- **Fable 3 (informativo), asimetría deliberada:** una excepción anunciada sin su clase da resultados distintos según la corrida.
  - Si la corrida abortó (`err != nil`), el archivo va a `Failed`: es operativo y se reintenta.
  - Si escribió salida (`err == nil`), queda con `fatal: unknownException`: es sin veredicto y se registra.

  Las dos son conservadoras: ninguna da el archivo por válido.
- **Fable 4 (informativo, previo y fuera de alcance):** en `judge_test.go`, el caso «no message or pat» lo rechaza la regla de anclaje. No hay una regla propia de «messageId o pattern requerido». Queda como pendiente de la ADR-004.

**Cierre (paso 9, 19-10-2026).** Evidencia: [`2026-10-19-1514.md`](../evidence/2026-10-19-1514.md), con `make check`, los ejemplos oficiales, los generados, `gen`, los veredictos de HL7 y el diferencial con `server`, todo con estado 0. Mutaciones: el último `make mutations` completo dio 103 de 103 ([`2026-10-19-1454-mutations.md`](../evidence/2026-10-19-1454-mutations.md)). Las correcciones posteriores tocan solo Q13 y Q16, que se corrieron aparte ([`2026-10-19-1458-mutations.md`](../evidence/2026-10-19-1458-mutations.md)), un test y el script. Sin commit: se espera la decisión del usuario.
