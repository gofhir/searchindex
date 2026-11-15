# 007 — Verificación de los ADR sin huecos (issue #2)

**Fuentes:** carta `~/projects/personal/health-platform/workspace/NUCLEO.md` §3 («ADRs que se cumplen») y §10; [issue #2](https://github.com/gofhir/searchindex/issues/2); ADR-006 de `gofhir/paitoserver` (`docs/adr/006-verificacion-de-adr-en-ci.md`), que encontró los huecos.

## 1. Revisión previa

- **`gofhir/server`:** no tiene una pieza equivalente (es gobierno del repo, no indexación): no aplica.
- **Especificación FHIR:** no gobierna esta pieza; no hay sección que citar.
- **Otra implementación:** `paitoserver/internal/adrcheck` (ADR-006). **Tomar:** la sección acotada al siguiente `## ` fuera de bloques de código, el nombre exacto, el rechazo de `Benchmark` y `Example`, el patrón de target con dígitos, `_` y `.`, la regla real del `Makefile` (no basta `.PHONY`). **Descartar por ahora:** el bloque `adr-verification` y el modo CI. Los 9 ADR escriben su verificación en prosa; pasarlos al bloque y juzgar en CI es otro incremento, que conviene hacer cuando `adrcheck` sea una librería que este repo pueda importar (en vez de copiar su código).
- **Medido el 09-11-2026 sobre `e5bb7a4`** (los 9 ADR): solo el hueco 3 afecta a un ADR actual: la «Verificación» de ADR-004 cita `` `make hl7` `` y no se comprueba (`` `make check-hl7` `` aparece en su «Decisión», no en la verificación: corrección de la ronda adversarial, A5). Los huecos 1 y 2 no afectan hoy a ninguno; ningún test citado depende del prefijo.

## 2. Alcance

`TestADRsHaveVerification` (`adr_test.go`) corrige los tres huecos del issue y nada más:

1. **Sección acotada, con una gramática Markdown chica y explícita** (A2). Se normalizan los finales de línea CRLF. Encabezados: solo ATX (`#` a `######`, con los `#` finales opcionales quitados); un encabezado setext (`===` o `---` bajo un texto) en un ADR es error. Bloques de código: cercados con ``` o `~~~` (tres o más, sangría de hasta 3 espacios; se cierran con el mismo carácter y al menos el mismo largo); una línea con 4 o más espacios no abre ni cierra nada. «Verificación» es el encabezado de nivel 2 cuyo texto es exactamente `Verificación`, fuera de un bloque; va hasta el siguiente encabezado de nivel 1 o 2 fuera de un bloque. Ausente o repetido es error.
2. **Citas exactas** (A3). Dentro de la sección, una cita es un fragmento de código en línea completo: `` `TestX` ``, `` `FuzzX` `` o `` `TestX*` `` (familia explícita). Un fragmento que empieza con `Test`, `Fuzz`, `Benchmark` o `Example` y no es exactamente una de esas formas (p. ej. `` `TestA/sub` ``, `` `BenchmarkX` ``, `` `ExampleX` ``) es error. Los nombres sueltos en prosa no cuentan. `Benchmark` y `Example` se rechazan por política: un `Example` con salida esperada sí corre en `go test`, pero este repo verifica con tests y fuzz (A6).
3. **Tests que Go corre** (A1). El inventario sale de los `_test.go` que `go/build` selecciona en la configuración por defecto (desde §7.9: un test que solo existe con el tag `hl7` no se cita por nombre, sino por su comando, `` `make check-hl7` ``, ADR-007). Se saltan los módulos anidados (§7.4, R1-2). Se excluyen `testdata/`, `vendor/` y los directorios que empiezan con `.` o `_`, como hace `go`. Cada función se lee con `go/parser` y cuenta solo con la firma exacta: sin receptor, sin parámetros de tipo, un único parámetro `*testing.T` (o `*testing.F` para `Fuzz`). Sin `*`, el nombre tiene que existir exacto; con `*`, al menos una función con ese prefijo.
4. **Targets: solo reglas literales e incondicionales** (A4). Una cita `` `make <t>` `` (fragmento completo; `<t>` con letras, dígitos, `_`, `.` y `-`) debe ser una regla literal del `Makefile`: una línea `<t>:` o `<t>::` fuera de una receta (línea con tabulación), fuera de `define … endef` y fuera de todo condicional (`ifeq`, `ifneq`, `ifdef`, `ifndef` … `endif`). `.PHONY` no cuenta como regla. Un target que solo existe por `include`, por patrón o por una variable se rechaza con un error que lo dice («unsupported»): no se implementa un parser de make.

**Queda fuera:** el bloque estructurado, el juicio en CI de los ADR Aceptados (la carta lo exige; queda registrado como pendiente con este plan como referencia), la comprobación del paquete de cada test (la prosa no lo nombra con la ruta de import).

## 3. Decisiones

- Sin dependencias nuevas: `go/parser`, `go/ast` y `regexp` de la biblioteca estándar.
- Sin excepciones a la regla 5: el test no nombra recursos, elementos ni parámetros FHIR; los literales `## Verificación` y `**Estado:**` son encabezados de los ADR en español (carta §3), como hoy.
- El test sigue en `make check`, sin red.

## 4. Criterio de salida

1. `make check` en verde con los 9 ADR del repo.
2. El test se reorganiza en una función que recibe un directorio (ADR, `Makefile` y `_test.go`) y devuelve los problemas y **las citas extraídas por ADR**, para afirmar las dos cosas. Casos sintéticos en `t.TempDir()`, cada uno visto fallar con la lógica de hoy cuando aplica:
   - **sección:** un test **existente** citado solo después de la sección (en `## Consecuencias`) no cuenta (A5); encabezado ausente o repetido; `## Verificación falsa`; `## Verificación` con `#` finales; dentro de bloques ``` y `~~~` de distinto largo; con sangría de 4 espacios; encabezado setext → error; CRLF;
   - **citas:** `` `TestA/sub` `` → error; `TestX` en prosa sin comillas no cuenta; `` `BenchmarkX` `` y `` `ExampleX` `` → error; `` `TestFoo` `` con solo `TestFooBar` → error; `` `TestFoo*` `` con `TestFooBar` → pasa; `` `TestFoo*` `` sin ninguno → error;
   - **inventario:** un `TestGhost` en `testdata/`, en `vendor/`, en `_x/` y detrás de un tag que no se corre → no existe; el mismo detrás del tag `hl7` → no existe (desde §7.9); firma `*testing.B`, receptor, parámetros de tipo → no existe;
   - **targets:** `` `make hl7` `` con `hl7:` → pasa; con `hl7::` → pasa; con `_` y `.` en el nombre → pasa; sin regla, con solo `.PHONY`, dentro de una receta, de `define`, de un condicional, por `include` o por patrón → error.
3. Los 9 ADR del repo: el test afirma, para cada uno, la lista de citas extraídas escrita a mano en el test (no sacada de correr el código), así la medición del §1 queda como test. ADR-004 cita `make hl7`.
4. Mutaciones (§5), todas detectadas.

## 5. Mutaciones

En `scripts/mutations.py`, con `TestADRsHaveVerification` y sus casos agregados a los oráculos que el arnés reconoce (hoy no está entre ellos: A5): la sección vuelve a llegar hasta el final; se ignora el cierre por bloque de código (cada carácter de cerca); se acepta setext; se extraen nombres de la prosa; el prefijo sin `*` basta; `Benchmark` y `Example` aceptados; el inventario incluye `testdata`/`vendor`/tags no corridos; firma, receptor o parámetros de tipo no comprobados; el patrón de target vuelve a `[a-z-]+`; `.PHONY`, recetas, `define` o condicionales cuentan como regla.

## 6. Tests y datos

Casos sintéticos a mano (son reglas de formato, no datos FHIR) más los 9 ADR reales como caso positivo. No aplican los ejemplos oficiales, Synthea ni la comparación con una referencia (carta §10): no hay comportamiento FHIR.

## 7. Registro

### 7.1 Ronda adversarial (09-11-2026, Codex): 1 alto, 4 medios, 1 bajo, todos aceptados

Informe: `/Volumes/dev/tmp/codex-si007-plan.md`; experimentos en `/Volumes/dev/tmp/plan-si007/go-searchindex/.review/`.

| # | Severidad | Hallazgo | Cambio |
| --- | --- | --- | --- |
| A1 | alta | `go/parser` solo acepta tests de `testdata/`, `vendor/` y archivos detrás de un tag que no corre | Inventario con `go/build` en las configuraciones que el repo corre (por defecto y `hl7`); firma completa (§2.3) |
| A2 | media | Bloques `~~~` o con sangría, `## Verificación falsa` y encabezados setext rompen el límite | Gramática Markdown chica y explícita; setext es error (§2.1) |
| A3 | media | `` `TestADRsHaveVerification/missing` `` pasa porque se extrae el padre; nombres en prosa son ambiguos | Solo fragmentos de código completos; los mal formados son error (§2.2) |
| A4 | media | Una regla textual no es una regla de make (dentro de `define` o de un condicional); `include`, patrones y variables sí lo son | Solo reglas literales e incondicionales; lo demás, «unsupported» (§2.4) |
| A5 | media | La medición de ADR-004 estaba mal (`check-hl7` está en «Decisión»); el arnés no reconoce este test como oráculo; faltaban casos | Medición corregida, citas extraídas afirmadas, el test entra en los oráculos del arnés, casos completos (§1, §4, §5) |
| A6 | baja | Un `Example` con salida esperada sí corre en `go test` | Se rechaza por política, con ese motivo (§2.2) |

### 7.2 Aprobación (09-11-2026)

El usuario aprobó el plan corregido (§2, §4 y §5) el 09-11-2026. Implementación: subagente Sonnet.

### 7.3 Implementación (09-11 al 14-11-2026, Sonnet)

**Archivos:** `adr_check_test.go` (nuevo: `checkADRs(root)`, que devuelve `adrReport{Problems, Citations}`; `scanMarkdown`, `verificationSection`, `codeSpans`, `testInventory`, `makeTargets`), `adr_test.go` (`TestADRsHaveVerification` sobre el repo, con `wantADRCitations` escrito a mano leyendo los 9 ADR, y los casos sintéticos `TestADRVerificationSection`, `TestADRVerificationCitations`, `TestADRVerificationInventory` y `TestADRVerificationTargets`, 95 subtests en `t.TempDir()`), `scripts/mutations.py` (62 mutaciones `V1` a `V63`, sin `V32`; los 5 oráculos nuevos en `ORACLES`; `ADR_ORACLES` como pista inicial de las mutaciones de `adr_check_test.go`, para no correr todos los oráculos del repo en cada una), `CLAUDE.md` (fila nueva en la estructura).

**Sin texto de ADR corregido:** los 9 ADR pasan las reglas nuevas tal como estaban; las citas extraídas coinciden con las escritas a mano (ADR-004 cita `make hl7`).

**Decisiones de detalle:**
- El problema de un target dice siempre «unsupported» (recetas, `define`, condicionales, `include`, patrones y variables son el mismo caso para quien cita).
- Un encabezado setext en el ADR es un error del ADR entero: no se extraen citas de él.
- Los fragmentos de código se reconocen por línea (el que cruza líneas no cuenta); rachas de N acentos graves abren y cierran, y se quita un espacio a cada lado.
- `make <t>` con otros argumentos (`make hl7 X=1`) no es cita (el plan no lo pide).
- Un nombre con minúscula tras el prefijo (`Testfoo`) no existe, como en `go test`.
- Un `Makefile` ausente es un conjunto vacío de targets.

**Casos vistos en rojo con la lógica de antes** (portada tal cual como `checkADRs` y corrida con los casos; salida en `/Volumes/dev/tmp/s7/red.txt`): 63 de los primeros 89 subtests fallaron, y también `TestADRsHaveVerification` (las citas extraídas no coinciden) y los 4 padres. Rojos: sección que solo nombra el test después de ella, repetida, `## Verificación falsa`, nivel 3, encabezado dentro de un bloque, `#` finales con espacios, cierre por cerca más larga, bloque de 4 espacios que no abre, setext (`---` y `===`), CRLF, nivel 1, estado ausente; citas `TestX/sub`, nombre suelto en prosa, `Benchmark` y `Example`, spans mal formados, solo el prefijo, familias (`TestX*` no se reconocía como cita exacta ni se distinguía de la exacta), bloque dentro de la sección, sección sin citas; inventario en `testdata`, `vendor`, `_x`, `.hid`, tags no corridos, firmas (`*testing.B`, sin parámetros, dos parámetros, `a, b`, `Fuzz` con `*testing.T`, `Test` con `*testing.F`) y familias en `testdata` o con tag; y todos los de targets (la lógica de antes no extrae `make hl7`, con dígito). **Verdes con la lógica de antes** (ya las cumplía por casualidad): sección ausente, `#` finales sin espacio, `##Verificación`, las cercas que ocultan un encabezado, las que no se cierran con otro carácter o con una más corta, el cierre con sangría de 4, tres espacios, nivel 3 que no termina la sección, raya de separación, acentos dobles, citas repetidas, y del inventario: tag `hl7`, `!hl7`, directorio profundo, paquete externo, receptor, parámetros de tipo y parámetro sin nombre. Los casos agregados después de esa corrida (`setext` con CRLF, `Testghost`, `.PHONY` como target, `:::=`, línea continuada con y sin CRLF, y el de la cerca más larga, reescrito) no se corrieron contra la lógica de antes; los detectan sus mutaciones.

**Corrida completa** (14-11-2026): la del 09-11 se cortó en la V55 sin escribir reporte (el implementador cayó por un error de red); se completó reutilizando la caché: [`docs/evidence/2026-11-14-1704-mutations.md`](../evidence/2026-11-14-1704-mutations.md), las 473 detectadas. `make check` en verde (medido con `/usr/bin/time -l`: 28 s, 1,77 GB de RSS máximo).

### 7.4 Code review, ronda 1 (14-11-2026, Codex): 4 medios y 1 bajo, todos confirmados

Informe: `/Volumes/dev/tmp/codex-si007-r1.md`; reproducciones en `/Volumes/dev/tmp/review-si007/go-searchindex/.review/round1/`.

| # | Severidad | Hallazgo | Cambio |
| --- | --- | --- | --- |
| R1-1 | media | `ghost: MODE = verify` (variable específica de un target) cuenta como regla; `make -n ghost` dice «No rule» | Una línea `<t>:` o `<t>::` seguida de una asignación (`=`, `:=`, `::=`, `?=`, `+=`, `!=`) no es regla (§2.4) |
| R1-2 | media | El inventario entra en módulos anidados (`nested/go.mod`), que `go test ./...` no corre | Se salta todo directorio con `go.mod` distinto de la raíz (§2.3) |
| R1-3 | media | Un test que solo existe con el tag `hl7` se acepta aunque nada lo corra: `check-hl7` filtra con `-run` | Precisión de §2.3: un test que solo existe con `hl7` cuenta si lo alcanza el patrón `-run` de alguna línea de receta `go test -tags hl7` del `Makefile` (sin `-run`, todos), con la semántica de regexp de Go |
| R1-4 | media | `import tt "testing"` hace rechazar una firma válida | Se resuelve el nombre local del import `testing` de cada archivo; un import con punto o en blanco es «unsupported» |
| R1-5 | baja | No se comprueban los resultados: `func TestX(t *testing.T) int` se acepta | La firma exacta exige cero resultados |

### 7.5 Correcciones de la ronda 1 (14-11-2026, Sonnet)

Casos nuevos en `TestADRVerificationInventory` y `TestADRVerificationTargets` (`adr_test.go`), escritos desde las reglas de §7.4 y vistos en rojo antes de corregir; el arreglo está en `adr_check_test.go`.

- **R1-1:** `makeTargets` descarta una línea `<t>:`/`<t>::` cuyo texto tras los dos puntos, hasta un `;`, contiene `=` (cubre `=`, `:=`, `::=`, `?=`, `+=`, `!=`). `ghost: dep` y `ghost: dep; echo a=b` siguen siendo reglas.
- **R1-2:** el recorrido salta todo directorio con `go.mod` distinto de la raíz; el de la raíz no la salta.
- **R1-3:** `testInventory` separa los archivos de la configuración por defecto de los que solo existen con `hl7`; estos cuentan si `hl7RunFilter` los alcanza: lee las líneas de receta (con continuaciones) que son `go test` con `-tags hl7`/`-tags=hl7`; sin `-run`, todos; con `-run`, `regexp.MatchString` sin anclar sobre el patrón anterior al primer `/`. Límites: no expande variables ni sigue scripts; no distingue paquetes. Los tests de la configuración por defecto no cambian. `TestNoProfileOrAttachmentErrors` sigue contando por `check-hl7`.
- **R1-4:** se resuelve el nombre local del import `testing` de cada archivo; con punto o en blanco, problema «unsupported» y sus tests no cuentan.
- **R1-5:** la firma exige cero resultados.

**Mutaciones nuevas (V64 a V79, 16):** variable de target como regla (V64, V65 sin espacios, V66 receta tras `;`), módulos anidados recorridos (V67) y la raíz saltada (V68), filtro `-run` ignorado (V69), anclado (V70), con la parte tras `/` (V71), sin exigir el tag (V72), sin `-run` como ninguno (V73), continuación sin unir (V74), comillas sin quitar (V75), forma `-run=` ignorada (V76), alias no resuelto (V77), import con punto aceptado (V78), resultados sin comprobar (V79). Se reescribieron V39, V47, V59, V60 y V63 por el código nuevo. Todas las 78 V detectadas: [`docs/evidence/2026-11-14-1733-mutations.md`](../evidence/2026-11-14-1733-mutations.md).

`make check` en verde: 9 s, 642 MB de RSS máximo (`/usr/bin/time -l`).

**Antes de la ronda 2** (14-11-2026): mutaciones completas, las 489 detectadas ([`docs/evidence/2026-11-14-1740-mutations.md`](../evidence/2026-11-14-1740-mutations.md), 23 minutos: el cambio en `adr_test.go` invalida la caché del paquete raíz); `make check` en verde.

### 7.6 Code review, ronda 2 (14-11-2026, Codex): 5 medios, confirmados

Informe: `/Volumes/dev/tmp/codex-si007-r2.md`; reproducciones en `/Volumes/dev/tmp/review-si007-r2/go-searchindex/.review/round2/`. Cuatro vienen de interpretar recetas y patrones: seguir parchando caso por caso es escribir un parser de make. Se cierra hacia el lado seguro (como §2.4): lo que no es la forma simple soportada es «unsupported».

| # | Severidad | Hallazgo | Cambio |
| --- | --- | --- | --- |
| R2-1 | media | `# go test -tags hl7 -run TestGhost .` en una receta cuenta como si corriera | Solo cuenta una línea de receta que, quitados `@`, `-` y asignaciones `VAR=valor` iniciales, empieza con `go test` y lleva `-tags hl7` |
| R2-2 | media | `-run '^TestGhost$'` se acepta, pero make se come el `$` y la receta falla | El patrón de `-run` debe ser una lista de nombres literales separados por `\|`, entre comillas simples o sin comillas; cualquier otra forma (metacaracteres, `$`, clases) es «unsupported». Un nombre de la lista alcanza a los tests que empiezan con él (semántica de `-run` sin anclas) |
| R2-3 | media | `ghost: # mode=verify` se rechaza como asignación, y es una regla | Se quita el comentario (`#` hasta el final; un `\#` es «unsupported») antes de reconocer reglas y asignaciones |
| R2-4 | media | Un import de `testing` escrito con comillas invertidas no se reconoce | La ruta del import se lee con `strconv.Unquote` |
| R2-5 | media | Partir el patrón en el primer `/` rompe dentro de una clase `[^/]` | Lo absorbe R2-2: una clase ya no es una forma soportada |

**V32 (`test-and-fuzz-share-a-set`) es equivalente:** los prefijos `Test` y `Fuzz` son disjuntos, también en las familias; con un solo conjunto, todos los casos siguen pasando (`.review/round2/v32.txt`). Se retiró con razón.

### 7.7 Correcciones de la ronda 2 (14-11-2026, Sonnet)

Casos nuevos en `TestADRVerificationInventory` y `TestADRVerificationTargets` (`adr_test.go`), escritos desde las reglas de §7.6 y vistos en rojo antes de corregir; el arreglo está en `adr_check_test.go`. Se corrigieron los casos que usaban `'^TestGhost$'`, `/sub`, comillas dobles en `-run` y `-run Ghos` (subcadena), que bajo la regla nueva son «unsupported» o ya no alcanzan.

- **R2-1:** `hl7RunFilter` solo cuenta una línea de receta que, quitados `@`, `-` y las asignaciones `VAR=valor` iniciales, empieza con `go test` y lleva `-tags hl7`; comentarios, `echo` y comandos tras `&&` no cuentan.
- **R2-2 y R2-5:** el `-run` debe ser una lista de identificadores literales separados por `|`, entre comillas simples o sin comillas; cualquier otra forma (metacaracteres, `$`, clases, comillas dobles, `/`, vacío, alternativa vacía) se registra como no soportada. Un nombre de la lista alcanza a los tests que empiezan con él. Un test que solo existe con `hl7` y no alcanza ninguna línea soportada, habiendo una no soportada, hace que su cita (exacta o familia) falle con «unsupported»; el patrón ya no se compila como regexp.
- **R2-3:** `makeTargets` quita el comentario (`#` hasta el final) antes de reconocer condicionales, reglas y asignaciones; una línea con `\#` no es regla («unsupported»).
- **R2-4:** la ruta del import se lee con `strconv.Unquote` (comillas invertidas y escapes).

**Mutaciones nuevas (V80 a V94, 15):** línea de comentario como comando (V80), asignaciones iniciales sin saltar (V81), comando tras `&&` (V82), `@`/`-` sin quitar (V83), comillas dobles aceptadas (V84), alternativa vacía aceptada (V85), `-run` no soportado olvidado (V86) o que selecciona todo (V87), nombre como subcadena (V88), comentario sin quitar (V89), `\#` como regla (V90), import sin `Unquote` (V91), familia (V92) y cita exacta (V93) no soportadas que pasan, `-run ''` como todos (V94). Se reescribieron V69, V70 y V71 por el código nuevo. Las 93 V detectadas (V32 retirada): [`docs/evidence/2026-11-14-1817-mutations.md`](../evidence/2026-11-14-1817-mutations.md).

`make check` en verde: 10,8 s, 637 MB de RSS máximo (`/usr/bin/time -l`).

**Antes de la ronda 3** (14-11-2026): mutaciones completas, las 504 detectadas ([`docs/evidence/2026-11-14-1824-mutations.md`](../evidence/2026-11-14-1824-mutations.md)); `make check` en verde.

### 7.8 Code review, ronda 3 (14-11-2026, Codex): 4 medios, confirmados; no converge

Informe: `/Volumes/dev/tmp/codex-si007-r3.md`; reproducciones en `/Volumes/dev/tmp/review-si007-r3/go-searchindex/.review/round3/` (reproducidas por Opus: `/Volumes/dev/tmp/s7/r3-repro.txt`). En todos, el comprobador devuelve `problems=[]`:

| # | Severidad | Hallazgo |
| --- | --- | --- |
| R3-1 | media | `-run TestOther\|TestGhost` sin comillas es una tubería del shell: `TestGhost: command not found` (el caso positivo lo bendice) |
| R3-2 | media | Recetas dentro de un condicional falso o de un `define` cuentan para `hl7`: make dice «Nothing to be done» |
| R3-3 | media | Otras opciones anulan la corrida: `-skip TestGhost`, `-count=0`, `-c`, un segundo `-tags` → `[no tests to run]` |
| R3-4 | media | Una cita `make -n` pasa si hay una regla `-n:`; make la toma como opción |

Tope de 3 rondas alcanzado (carta §10): se detiene y se consulta al usuario. Diagnóstico: R1-3, R2-1/2/5 y R3-1/2/3 vienen de deducir desde las recetas del `Makefile` qué tests del tag `hl7` se corren; cada ronda encuentra otra forma en que la receta no hace lo que parece. Es un problema de diseño, no de casos.

### 7.9 Decisión del usuario (14-11-2026): sacar `hl7` del inventario

Cambia §2.3: el inventario usa solo la configuración por defecto de `go/build`; no se leen recetas del `Makefile`. Un test que solo existe con el tag `hl7` no es citable por nombre: se cita su comando, `` `make check-hl7` ``, que es una regla literal comprobable (§2.4). ADR-007 cambia su cita `TestNoProfileOrAttachmentErrors` por `` `make check-hl7` `` (mismo sentido: es el target que corre ese test). Cierra R3-1, R3-2 y R3-3 por diseño, y retira lo agregado por R1-3 y R2-1/2/5. R3-4: una cita `make <t>` con `<t>` que empieza con `-` es error. Después, una ronda corta de Codex sobre este cambio (autorizada por el usuario como cuarta).

### 7.10 Implementación de la decisión (14-11-2026)

- **Retirado** de `adr_check_test.go`: `hl7RunFilter`, `hl7Run` (`selects`), `shellWords`, `makeAssignment`, `runNames`, el conjunto `unsure` (de `testInventory` y `verifyCitation`), el segundo recorrido con `{"hl7"}` y el import `slices`. `testInventory` usa solo `build.Default`. Un test que solo existe con el tag `hl7` citado por nombre da el problema normal «is not a function that go test runs».
- **ADR-007**: la cita `TestNoProfileOrAttachmentErrors` (tag `hl7`) pasó a `` `make check-hl7` `` (el nombre del test queda en prosa, sin comillas invertidas); `wantADRCitations` actualizada a mano.
- **R3-4**: `make <t>` con `<t>` que empieza con `-` es error, aunque exista una regla literal `-n:` (casos `-n`, `-`; `a-n` sigue válido).
- **Se conserva** lo no ligado a las recetas: variable específica de objetivo no es regla (R1-1), módulos anidados (R1-2), alias de `testing` y `strconv.Unquote` (R1-4, R2-4), cero resultados (R1-5), comentarios del Makefile y `\#` no soportado (R2-3).
- **Pruebas primero**: los casos hl7 pasaron a «no existe» (con o sin receta); se quitaron los casos que solo existían por el filtro `-run`; los casos nuevos fallaron antes del cambio de código.
- **Mutaciones**: retiradas V69–V76, V80–V88 y V92–V94 (viejas, del filtro y de `unsure`). V39–V41 se reescribieron sobre `build.Default.ImportDir`; V40 es ahora «hl7 tag read again». Nueva V92-dash-target-is-a-make-target (R3-4). Resultado: las 74 detectadas (primera corrida de 74 con 3 mutaciones que no compilaban, corregidas y rejuzgadas); evidencia: [`docs/evidence/2026-11-14-1911-mutations.md`](../evidence/2026-11-14-1911-mutations.md) (las demás reutilizadas de la corrida completa, ya borrada).
- **`make check`**: verde, 10,35 s, RSS máximo 644 MB.
- **Líneas de `adr_check_test.go`**: 686 antes, 522 después.

**Antes de la ronda 4** (14-11-2026): mutaciones completas, las 485 detectadas ([`docs/evidence/2026-11-14-1914-mutations.md`](../evidence/2026-11-14-1914-mutations.md)); `make check` en verde.

### 7.11 Code review, ronda 4 (14-11-2026, Opus independiente, por pedido del usuario): converge

Codex no corrió por su límite de uso; el usuario pidió un revisor Opus independiente. Sin hallazgos de severidad media o mayor. R3-1 a R3-4 quedan cerrados por el diseño de §7.9; la inyección a mano de V92 la detecta `TestADR`. Bajos:

- §2.3 y §4.2 seguían diciendo que el inventario lee el tag `hl7`: corregidos.
- Conocido, sin cambio: `build.Default` no lee el archivo de `go env` (con `GOENV` que fija `CGO_ENABLED=0`, un test tras `//go:build cgo` se aceptaría). El repo no tiene tests con cgo.
- Conocido, sin cambio: un target especial (`make .SUFFIXES`) es una regla literal para el comprobador. El repo no los cita.

Pruebas en `/Volumes/dev/tmp/r4probe`.

### 7.12 Cierre (14-11-2026)

`make check` en verde; mutaciones completas, las 485 detectadas ([`docs/evidence/2026-11-14-1914-mutations.md`](../evidence/2026-11-14-1914-mutations.md)); los 9 ADR pasan con sus citas escritas a mano. Pendiente, como se dijo en §2: el juicio en CI de los ADR Aceptados, cuando `adrcheck` sea una librería importable. Sin commit.
