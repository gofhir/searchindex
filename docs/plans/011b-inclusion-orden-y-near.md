# Plan 011b: `_include`/`_revinclude`, `_sort`, `near` y versión parcial de canonical

**Estado:** v4, después de las tres rondas adversariales (Codex: 8, 7 y 10 hallazgos; §6.2 a §6.4). La tercera no convergió y el usuario decidió aplicar sus resoluciones sin ronda 4 (24-12-2026). Espera la aprobación del usuario. Sigue a la 011a (plan 011, ADR-012; PR #5).

**Fuentes:** `NUCLEO.md` §2 y §10; `nucleo/LINEAMIENTOS.md` §4.6 (contrato de `_sort`: «orden total (mínimo para ASC, máximo para DESC, `NULLS LAST`)»; búsqueda e `_include` en un mismo snapshot) y D-3.5 (`near` entra completo); plan 010 (D4: cada parámetro termina en `Filters`, `Unknown` o `Errors`) y plan 011 (D1 a D10, `Resources`, `Identity`, `WithNotes`).

**Decisiones del usuario (24-12-2026):**
- **`_include`/`_revinclude`:** la librería calcula los incluidos (no solo los parsea), con `Resources`, como la 011a.
- **`_sort`:** la librería da la clave de orden por tipo y el comparador.
- **Versión parcial de un canonical:** solo R5 (dato por familia); R4 y R4B, exacta, salvo `:below`.
- **`near`:** distancia esférica (haversine) con el radio medio IUGG, documentada en un ADR.
- **`:above`/`:below` jerárquico sobre una referencia (D7):** entra en la 011b.
- **`_contained` y `_containedType` (D8):** entran.
- **Ronda 3 sin converger:** aplicar sus resoluciones sin ronda 4; en R4 y R4B, los tipos con `url|versión` salen de la lista de references (§2.3.0.5), como excepción a la regla 5.

## 1. Revisión previa

### 1.1 `gofhir/server` (congelado)

Revisado `internal/search/parser.go`, `internal/storage/sql/adapter_include.go`, `search_builder.go`, `search_builder_special.go`, `internal/search/canonical_version.go` y los equivalentes de `mongodb/` (lectura de código, sin sondas).

| Pieza | Cómo lo hace `server` | Defectos vistos | Decisión |
| --- | --- | --- | --- |
| `_include`/`_revinclude` | `parseInclude` (`parser.go:802`): `Source:param[:Target]`, valida tipo, parámetro reference y `:Target` contra `target`; `*` se expande a todos los reference (`:890`). SQL: `maxIncludeIterations=3`, `maxIncludedResources=1000`, `includeTracker` contra ciclos | `:iterate` en SQL parte solo de lo incluido en la fase 1 (Mongo sí siembra con las coincidencias): los dos backends divergen. Filtra por id sin tipo (`Patient/1` y `Group/1` se mezclan). `:Target` de `_revinclude` se valida pero no se aplica. Topes fijos que cortan en silencio. `_include=*` a secas y `*:*` fallan | Mejorar: tomar el parseo y el seguimiento de ciclos; sembrar `:iterate` con las coincidencias, comparar tipo e id, aplicar `:Target`, tope explícito con aviso |
| `_sort` | `parseSort` (`parser.go:725`): claves separadas por comas, `-` descendente; solo el primer `_sort`. SQL: MIN ascendente / MAX descendente, faltantes al final, desempate `last_updated DESC, resource_id DESC` | Reference, composite y special caen en `sp_string`: orden indefinido en silencio. Fecha descendente usa `MAX(date_start)`, no el extremo superior. Token sin sistema; quantity sin normalizar. Claves desconocidas se ignoran sin aviso | Mejorar: tomar faltantes al final y desempate; clave de orden por tipo desde el intervalo (ADR-008) y la cantidad canónica; avisar lo ignorado |
| `near` | Indexa `latitude`/`longitude` (`index/extractor.go:1424`); haversine con `acos`, radio 6371 km; `lat|lon[|dist[|units]]`, 5 km por defecto | Solo reconoce `mi` (lo demás es km); distancia inválida vuelve a 5 km en SQL; `acos` sin acotar; sin `near-distance`; no ordena por distancia | Mejorar: unidades UCUM con gofhir/ucum, validar, acotar el cálculo |
| Versión de canonical | `url=X|v` → `url=X` AND `version=v` exacto, solo el parámetro `url` | `1.2` no casa con `1.2.3`; no se aplica a references a canonical; con OR el `|v` queda literal | Mejorar: según la regla de la especificación (§1.2) |

### 1.2 Especificación

Texto de `search.html`, `location.html` y `references.html` de R4, R4B y R5 guardado en `.cache/spec-011b/` (no versionado). En estos temas R4 y R4B son idénticos (diff).

**`_include` / `_revinclude`** (R4/R4B §3.1.1.5.4; R5 §3.2.1.7.8.1, §3.2.1.5.5.8, §3.2.1.3.4.2, §3.2.1.7.8.2):
- Tres partes: tipo origen, parámetro «which must be of type reference», tipo destino opcional. Los valores no se separan por comas: «the parameters are repeated».
- `*` como parámetro: «any search parameter of type=reference». R5 agrega `*` solo y `[resource]:*` («TU»), y «the list of search parameters supported for _include or _revinclude is not the same as the list of supported search parameters».
- Iteración «if (and only if) the modifier :iterate is included»; R5: por defecto «only on the initial results». Profundidad a discreción: «Servers are expected to limit the number of iterations… and are not obliged to honor requests». `:recurse` no está en la search.html de R4.
- `entry.search.mode = include`; `Bundle.total` no cuenta incluidos; R5: `_count` «only applies to resources with entry.search.mode = match» y el orden es filtrar, ordenar, paginar e incluir por página.
- Una referencia que no se resuelve: «the resource is omitted, and no error is returned». Versión en la referencia: «the specified version SHOULD be provided» (R4 §3.1.1.4.13); R5 igual con SHOULD.
- Contenidos y canonical como destinos de `_include`: la especificación no dice nada.

**`_sort`** (R4/R4B §3.1.1.5.1; R5 §3.2.1.7.1; conformidad R4 §3.1.1.6, R5 §3.2.1.9):
- Lista separada por comas en orden de prioridad, `-` descendente.
- Repetidos: R4 «based on the item … that comes earliest in the specified sort order»; R5 «Servers have discretion… for both repeated elements and complex elements».
- string: «SHOULD be performed on a case-insensitive basis. Accents may either be ignored or sorted as per realm convention».
- date (solo R5): un Period «is server-defined… most reference implementations search by the start of the period».
- token y reference (solo R5): «MAY include the text modifier».
- quantity, recursos sin valor y desempates: no están definidos. «Servers can choose how to sort… though they SHOULD honor the _sort parameter».
- Location R5 §8.7.6.1.1: ordenar por `near` exige el parámetro `near` (el ejemplo escribe `_sortby`).

**`near`** (R4 §3.1.1.4.21 y Location §8.7.5.1; R5 §3.2.1.5.15 y §8.7.6.1.1):
- `[latitude]|[longitude]|[distance]|[units]` (WGS84); el ejemplo de las tres versiones (`-83.694810|42.256500|…`) parece longitud primero: contradice la descripción.
- Sin unidades, km; sin distancia, «the server can use its own discretion». R5: «SHALL support the unit string 'km'… SHOULD support '[mi_us]'», otras opcionales; unidad no entendida «MIGHT return … 400».
- El algoritmo de distancia no está definido (R5: «geographic point to point, or path via road»).
- `near-distance`: la prosa de R4 lo da por deprecado, la tabla de parámetros de R4/R4B todavía lo nombra, R5 lo quitó.
- Sin modificadores ni prefijos («The general modifiers and comparators do not apply»).

**Versión de un canonical** (R4/R4B §3.1.1.4.13 y references §2.3.0.5; R5 §3.2.1.6.1.5, §3.2.1.6.2 y references §2.1.3.0.6–7):
- `url|version` es una búsqueda por la versión de negocio, en las tres; sin coincidencia exacta, no casa.
- `:below` con canonical «to control whether the version is considered»: `|1` casa con 1.0 y 1.1 (R4/R4B, con una errata en el ejemplo; R5 lo explica como «major version»). `:below` ya está en el 010 sobre la URL sin versión.
- Solo R5: `:above`/`:below` como búsqueda de versión «only allowed if the version scheme for the resource is known… unknown versioning schemes SHALL be either ignored or rejected (TU)».
- Solo R5 (references §2.1.3.0.7): «A partial verion was specified e.g. …|1.2 matches both versions 1.2.1 and 1.2.3-draft»; el algoritmo de la última versión no está definido. R4 y R4B no tienen esa regla.

### 1.3 Lo que queda pendiente en el código

- `controlParameters` (`query/rules.go`) rechaza `_sort`, `_include` y `_revinclude` con `ErrNotInThisIncrement`, junto con `_count`, `_summary`, `_elements`, `_total`, `_contained`, `_containedType`, `_format`, `_pretty`, `_graph`, `_maxresults` y `_score`.
- `:below` sobre una referencia con versión (parcial o no) o con una jerarquía, y `:above` sobre una referencia (`stateDeferred`, `rules.go:115` y `:138`), también son `ErrNotInThisIncrement`.
- `near` es `ErrUnsupportedParameter` en `Parse` (`parse.go:228`, special); `Extract` ya lo indexa como `Coordinates` (plan 004).
- Ningún package (R4, R4B, R5) trae un SearchParameter `near-distance`: es un parámetro desconocido, como cualquier otro (`Unknown`).

## 2. Decisiones de diseño

**D1. `_include` y `_revinclude` en `Parse`.** Cada valor (sin comas: «the parameters are repeated») es `Source:param[:Target]`, con `:iterate` como modificador de la clave. Queda en `Query.Includes []Include{Rev, Iterate bool; Source string; Params []SearchParameter; Target string}`.
- `Source` es un tipo con parámetros en esta versión; `param` es de tipo reference, o `*` (todos los reference de `Source`, R4 §3.1.1.5.4); `Target` está en sus `target`. Lo demás es `ErrInvalidValue` en `Errors`, por parámetro (plan 010, D4).
- Sin `:iterate`, `_include` exige `Source` igual al tipo buscado y `_revinclude` exige que el tipo buscado esté entre los destinos del parámetro: si no, nunca incluye nada y es un error, no un silencio. Con `:iterate` se admite cualquier tipo.
- R5: `_include=*` y `[resource]:*` («TU») se aceptan como dato por familia (`matchRules`); en R4 y R4B, `*` solo es nombre de parámetro.
- `:recurse` no está en la especificación de R4 (§1.2): es un modificador inválido, no un sinónimo.

**D2. `Include(ctx, q, page, opts...)`.** Recibe la página de coincidencias (`[]Identified`, ya filtrada, ordenada y paginada: R5 «filters are applied, then … sorted, then paging… then included resources… are added for each page») y devuelve los incluidos, sin repetir ni las coincidencias ni entre sí.
- `_include`: por cada recurso de tipo `Source`, las entradas del parámetro en su `Result`; cada referencia local se resuelve con `Resources.Get`, comparando tipo e id (`Patient/1` y `Group/1` son distintos). Una referencia con versión pide esa versión («SHOULD be provided», §3.1.1.4.13); sin ella, la actual con un `Note` (`Fallback`).
- `_revinclude`: `Resources.Referencing(Source, param, tipo, id, base)` por cada recurso; `:Target` filtra el tipo referido (el legacy lo ignoraba).
- **Canonical** (hallazgo 3): un parámetro reference cuyo valor es un canonical se incluye si el recurso está en este servidor. R5 references §2.1.3.0.7: «SHOULD first try to resolve the reference using the canonical reference (e.g. search on a known registry…)». `Resources` gana una interfaz opcional, `Canonicals` (`ByCanonical(ctx, url, version) ([]Identified, error)` y su inversa `ReferencingCanonical`), con la regla de versión de D6. Con una versión parcial u omitida pueden casar varios: se incluyen todos los que casan (R5 references §2.1.3.0.7: «it is a matter of policy»; la política es no elegir una «última», que la especificación no define), y la inversa es simétrica. Un canonical `url|v#frag` apunta al contenido `frag` del recurso `url|v`: se incluye el contenedor (hallazgo 4 de la ronda 2). Si quien llama no la implementa, la arista se omite con un `Note` (`CanonicalNotResolved`), nunca en silencio. Las cadenas de la 011a no cambian (su política sigue en ADR-012).
- Se omiten sin error (spec: «the resource is omitted, and no error is returned»): referencias que no existen, externas (fuera de `Base`) y contenidas (`#x`: son parte del contenedor, que ya está en el resultado). Un error de `Resources` sí se devuelve.
- **Versiones** (hallazgo 4): R5 §3.2.1.7.8.1: «Servers SHOULD resolve _include and _revinclude requests for version-specific references by resolving the version named in the reference». En `_include`, la versión nombrada; en `_revinclude`, un referente cuya referencia nombra otra versión del recurso de la página no se incluye. `Referencing` devuelve hoy los referentes sin distinguir versión y corta en la primera referencia (`resources.go:156`): pasa a devolver aristas (referente, versión nombrada), una por referencia, y el filtro por versión va antes de deduplicar (hallazgo 5 de la ronda 2).
- **Operaciones por lote:** `Get` y `Referencing` son unitarias; las interfaces opcionales `GetMany` y `ReferencingMany` (con adaptadores sobre las unitarias para quien no las implementa), y `Include` hace una llamada de cada una por nivel y por parámetro. El tope de recursos se respeta aunque una sola frontera lo exceda: el nivel se deduplica y se ordena (tipo, id y versión como desempate), se toma el cupo restante y se da `IncludeTruncated` (hallazgo 6 de la ronda 3). Las operaciones de lote, también las de canonical (`ByCanonicalMany` y su inversa), son interfaces opcionales con un adaptador sobre las unitarias, con cada resultado asociado a su solicitud: `Resources` no gana métodos obligatorios y sus implementaciones actuales siguen compilando (hallazgo 7 de la ronda 3).
- **Recorrido traducible a SQL:** por niveles (BFS), un lote por iteración: la frontera de cada nivel son los recursos nuevos del nivel anterior, identificados por tipo, id y versión; dentro del nivel, orden determinista (el de la página, luego tipo e id); el tope se aplica al terminar un nivel completo, nunca a la mitad. Todo en el mismo snapshot que la página (LINEAMIENTOS §4.6): es contrato de quien implementa `Resources`.
- `*`: se expande a los reference del tipo y `:Target` se aplica a cada arista con varios destinos (R5 §3.2.1.7.8.1).
- `:iterate`: se repite sobre las coincidencias más lo incluido (R5 §3.2.1.5.5.8; el legacy SQL solo partía de lo incluido) hasta que no aparece nada nuevo o se llega al tope `WithIncludeLimit(iteraciones, recursos)`. Sin opción, un tope por defecto documentado en el ADR; alcanzarlo da un `Note` (`IncludeTruncated`), nunca un corte silencioso.
- El orden de salida es determinista (orden de la página, luego de la consulta), para que dos corridas den lo mismo.

**D3. `_sort` en `Parse`.** `Query.Sort []SortKey{Param SearchParameter; Desc bool; Text bool}`: claves separadas por comas en orden de prioridad, `-` descendente; un segundo `_sort` repetido es `ErrInvalidValue` (la especificación da una sola lista; el legacy usaba el primero en silencio).
  - **Cambio del 24-12-2026 (decisión del usuario):** un `_sort` repetido se acepta y concatena sus claves en el orden de aparición (`_sort=a&_sort=-b` es `_sort=a,-b`). Motivo: la tabla resumen de las tres versiones dice «can repeat for inner sort orders» y §3.1.1.5.1 / §3.2.1.7.1 dan una lista con comas; así valen las dos. Una clave repetida es una clave más. Lo anterior queda como estaba escrito.
- Tipos ordenables: number, date, string, token, quantity, uri, reference y `near` (D5); `_id` y `_lastUpdated` son SearchParameter de los packages (token y date) y siguen la regla de su tipo. `_score` (R4/R4B §3.1.1.5.1 y R5 §3.2.1.7.1, sin parámetro) queda en su posición de la lista como una clave delegada (`SortKey.Delegated`), sin columnas propias: el servidor la llena con su puntuación y su prioridad se conserva (`_sort=date,-_score,status`; hallazgo 6 de la ronda 2). composite y special que no sea `near`: `ErrUnsupportedParameter`. Un parámetro desconocido va a `Unknown`, como en un filtro.
- `:text` sobre token y reference solo en R5 (dato por familia); otro modificador, `ErrInvalidModifier`.

**D4. La clave y el comparador** (hallazgo 5). `q.SortKeys(r searchindex.Result) []Key` (la consulta lleva el punto de `near`) y `CompareSorted(a, b Sorted) int`, donde `Sorted` es la identidad (tipo, id) más las claves. Cada clave de `_sort` se publica como una lista fija de columnas tipadas, en orden, cada una con su dirección (hallazgo 6 de la ronda 2): token = (system, code); quantity = (unidad canónica o código, valor); date = (instante, con −∞/+∞ como valores propios, no como ausente); string y uri = (texto normalizado); reference = (texto); number = (decimal). La ausencia es una columna booleana previa (`NULLS LAST`). `CompareSorted` recorre las columnas con la dirección de cada `SortKey`; así se replica columna a columna en un `ORDER BY`. La colación del texto es la normalización de string, binaria después de normalizar; así el servidor la reproduce. Con la aritmética de `Extract`:
- Varios valores: ascendente el mínimo, descendente el máximo (R4: «the item … that comes earliest in the specified sort order»; LINEAMIENTOS §4.6). R5 lo deja a criterio del servidor: se usa la misma regla en las tres.
- date: el intervalo `[Start, End)` de ADR-008; ascendente por `Start`, descendente por `End` (el máximo de un intervalo es su fin). Un extremo abierto (Period sin `start` o sin `end`) es −∞ o +∞, no ausente. R5 nota que «most reference implementations search by the start of the period»: diferencia deliberada, en el ADR.
- string: la normalización de búsqueda de string (`normalize.go`: sin mayúsculas ni acentos), «case-insensitive» y «Accents may … be ignored».
- token: `system`, luego `code`; `:text`, el display normalizado. reference: la referencia relativa `Tipo/id` (o la URL); `:text`, el display. uri: el texto.
- quantity: la cantidad canónica (UCUM) si la hay; sin canónica (sin unidad o sin UCUM), por el código de la unidad tal como está y luego el valor. Clave: (unidad canónica o código, valor). Un comparador (`<5`) se ordena por su valor; un `Range`, por su mínimo en ascendente y su máximo en descendente; un extremo que falta es −∞ o +∞ con la unidad del otro extremo (hallazgo 8 de la ronda 3). number: el decimal, por su valor central.
- Sin valor: al final en las dos direcciones (`NULLS LAST`, LINEAMIENTOS). Un valor `incomplete` (Warning.Kind) se ordena con lo que hay y da `Note`.
- Orden total: el comparador termina en tipo e id (`Identity`), para que la paginación sea estable.

**D5. `near`.** Valor `lat|long|distance|units` (WGS84).
- latitud en [-90, 90] y longitud en [-180, 180]; fuera de rango, `ErrInvalidValue`. Se sigue la descripción (latitud primero), no el ejemplo de la especificación, que parece invertido (§1.2): queda en el ADR.
- Unidades: cualquier unidad UCUM de longitud, convertida a metros con gofhir/ucum (R5: «SHALL support … 'km'», «SHOULD support '[mi_us]'»). Sin unidades, km (spec). Otra dimensión o una unidad desconocida: `ErrInvalidValue`.
- Sin distancia: la especificación lo deja al servidor y las unidades «are irrelevant» (hallazgo 6): se ignoran. `WithNearDefault(distance)` en `Parse`; sin esa opción es `ErrInvalidValue`, no un número escondido (el legacy usaba 5 km). Distancia negativa: `ErrInvalidValue`; cero: igualdad geográfica, sin tolerancia (los dos polos con cualquier longitud son el mismo punto; −180° y +180° también), hallazgo 7 de la ronda 2.
- Sin modificadores ni prefijos (spec): cualquiera es `ErrInvalidModifier` o `ErrInvalidValue`.
- `Match`: alguna `Coordinates` del recurso a distancia ≤ la pedida más una tolerancia de 1 mm (el redondeo de haversine: −180° y +180° en el ecuador dan 1,56×10⁻⁹ m, sonda de Codex), (solo con radio mayor que cero; con 5×10⁻⁹° de longitud la diferencia es 0,556 mm, así que la tolerancia nunca sustituye la igualdad) por haversine con el radio medio IUGG (6 371 008,8 m), con el seno acotado a [0, 1] para que nunca falle. Varios puntos: casa si alguno está cerca; la clave de orden es la distancia mínima entre las posiciones válidas del recurso y todos los puntos pedidos (`near=A,B`; hallazgo 9 de la ronda 3). Encadenado (`location.near=…`) funciona como hoja de una cadena. El ADR registra el error máximo contra el elipsoide (~0,5 %).
- Coordenadas guardadas fuera de rango (`Extract` hoy las acepta, `adr001.go:903`): no casan y dan `Note`. La validación de rango es una sola función, compartida por la consulta y la extracción; `Extract` además agrega un Warning `no-value` (cambio de escritura, junto con la lectura); un `Result` viejo con coordenadas fuera de rango da `Note` al leerse. El oráculo de extracción de composites (`generated_composite_test.go:444`) gana límites escritos aparte y distingue fuera de rango (`no-value`) de falta latitud o longitud (`incomplete`; `generated_composite_test.go:523`); el mismo `Note` con índices nuevos y viejos (hallazgo 10 de la ronda 3).
- La distancia mínima de cada recurso se expone (`NearDistance(r, q)`) para la extensión `location-distance` del servidor.
- `_sort=near` (R5 Location §8.7.6.1.1): la clave es la distancia mínima al punto de `near`; sin un `near` en la consulta es `ErrInvalidValue` («Bad Request»). En R4 y R4B, sin esa regla, también es error: no hay punto de referencia.

**D6. Versión de un canonical.**
- `url|version` sobre reference (canonical) y uri: busca por la versión de negocio, en las tres versiones FHIR. R4 y R4B: coincidencia exacta.
- Solo sobre los elementos uri «that act as canonical URL's» (references, las tres versiones; hallazgo 2 de la ronda 1). Qué tipos lo son (hallazgo 4 de la ronda 3: `Device.url` de R5 es una dirección, no un canonical): en R5, los que implementan `CanonicalResource` o una interfaz derivada (`MetadataResource`), por la extensión `structuredefinition-implements` de los packages; en R4 y R4B, que no tienen esa interfaz, la lista de references §2.3.0.5 (decisión del usuario; excepción a la regla 5, con un test que la compara con el texto de la especificación). En esos tipos, el parámetro `url` con el parámetro `version` (sus códigos, excepción en ADR-013 y D9). `url=X|v` es `url=X` AND `version` con la regla de versión: no cambia lo que `Extract` escribe y un `Result` viejo sirve igual, porque `version` ya se indexa (hallazgo 3 de la ronda 2). Si el tipo no tiene el parámetro `version`, `|v` es `ErrUnsupportedParameter`. Vale también con las expresiones de `url` que son uniones. En los parámetros reference, la versión es la del canonical (`|v`), que el índice ya guarda. En otro uri, `|` es parte del texto, como hoy. Cada valor de un OR se separa por su cuenta (`A|1,B|2` no casa con `A|2`).
- R5 (references §2.1.3.0.7, dato por familia): versión parcial, «1.2 matches both versions 1.2.1 and 1.2.3-draft». Regla (hallazgo 1 de la ronda 1 y 3 de la ronda 2): una versión de la consulta con uno o dos segmentos numéricos separados por `.` (la forma parcial de semver: `1`, `1.2`) casa con la igual o con las que empiezan con ella seguida de `.`; cualquier otra (`1.2.0`, `2023-Q1`, `1.2.0.1`) solo casa consigo misma. `1.2` no casa con `1.20` ni con `1.2-draft`; `1.2.0` no casa con `1.2.0.1` ni con `1.2.0-draft`. Comparación exacta de caracteres (sin plegar mayúsculas). R4 y R4B: solo igual.
- `:below` con versión: `|1` casa con `1.0` y `1.1` (R4/R4B §3.1.1.4.13; R5 §3.2.1.6.2, «major version»), con la misma regla de segmentos. R5 §3.2.1.5.5.2.2 define además `:below` como «less than» según un esquema conocido y manda ignorar o rechazar los desconocidos: contradicción de la especificación. Se sigue la sección de canonical (§3.2.1.6.2), más específica, y la contradicción va al ADR (hallazgo 1).
- Un canonical con fragmento (`url|1.0#vs1`, R5 references §2.1.3.0.6–8) hoy se indexa con versión `1.0#vs1` (`adr001.go:332`) y el oráculo de fuente repite el error (`source_rules_test.go:316`): la versión es `1.0` y el fragmento va aparte. Es un defecto del 010 que se corrige aquí, con esperado literal escrito a mano. El fragmento se separa en los tres lugares (hallazgo 5 de la ronda 3): al escribir (`URL` sin `#x` y `Version` sin `#x`, con el fragmento en su propio campo), al parsear la consulta (`queryvalue.go:369` y `:383`) y al leer un `Result` viejo (`U#x` en `URL` o `v#x` en `Version`). La comparación conserva el fragmento: `U|v#x` solo casa con `#x`. Tests con `U#x`, `U|v#x` y `#x`, en búsqueda e inclusión.
- R5 `:above` sobre canonical como comparación de versiones exige un esquema conocido: el índice no lo guarda, así que se rechaza con `ErrUnsupportedParameter`.

**D7. `:above`/`:below` jerárquico sobre una referencia** (R4 §3.1.1.4.14, R5 §3.2.1.5.6.1). Entra (usuario, 24-12-2026). La jerarquía es del tipo destino (hallazgo 1 de la ronda 2): el elemento que la define lleva la extensión `structuredefinition-hierarchy = true` en su tipo (Location.partOf en R4, R4B y R5, leído de los packages; el canonical de la extensión es la excepción a la regla 5). `Procedure?location:below=Location/42` (R4 §3.1.1.4.14, R5 §3.2.1.6.3) casa con la Procedure cuyo `location` es Location/42 o un descendiente suyo por ese elemento; `:above`, un ancestro. La coincidencia exacta cuenta en las dos direcciones. Un parámetro cuyos destinos no tienen esa extensión: `ErrInvalidModifier` (un `Patient.link` circular no es jerarquía). Con `Resources` (`Referencing` hacia abajo, `Get` hacia arriba), por niveles, con detección de ciclos por tipo, id y versión, y el mismo tope: si el tope impide decidir, `ErrIndeterminate` (no un `false`). `Definitions` publica la relación jerárquica del destino (el elemento y su parámetro), para que el servidor la traduzca igual (hallazgo 1 de la ronda 3).

**D8. Los otros parámetros de control** (hallazgo 8), clasificados por lo que hacen:
- De presentación o de página (`_count`, `_summary`, `_elements`, `_total`, `_format`, `_pretty`, `_maxresults`, `_score`, `_graph`): no cambian qué recursos casan. `Parse` los entrega sin interpretar en `Query.Control []Param`.
- `_contained` y `_containedType` (R4 §3.1.1.5.5, R5 §3.2.1.7.8.4) sí cambian qué se busca: «false (default): Do not search and return contained resources; true: search and return only contained resources; both». Entran (usuario, 24-12-2026): `Query.Contained` (`false`, `true`, `both`) y `Query.ContainedType` (`container`, `contained`). `MatchContained(r, q)` juzga cada entrada de `Result.Contained` con su propio índice y su tipo (el tipo buscado), y devuelve las que casan. Un contenido sin id también es buscable (hallazgo 2 de la ronda 2: el ejemplo oficial trae un `Provenance` sin id que referencia `#`): `Extract` lo guarda por posición, en un espacio de claves aparte que ningún `#x` resuelve, y marca la cobertura nueva (`ContainedByPosition`). Un `Result` de la 011a no tiene esa marca: `MatchContained` sobre él da `ErrIndeterminate`, no un falso negativo, hasta reextraer (hallazgo 2 de la ronda 3). `MatchContained(r, q, opts...)` recibe la identidad del contenedor (`Identity`) y las opciones de `Match` (cadenas, `_has`, `Resources`); cada coincidencia lleva contenedor (tipo, id, versión) y localizador del hijo (id o posición), que sigue hasta ordenar, paginar e incluir: dos contenedores con el mismo `#p` son resultados distintos (hallazgo 3 de la ronda 3). Cada contenido se juzga con su contenedor como contexto: `#` es el contenedor y `#x` un hermano, para cadenas, `_has` y compartimentos; nunca recursivo (los contenidos no contienen). En un compartimento, `{def}` compara la identidad del servidor: el contenido `#p` no es `Patient/p`; un `Result` viejo (sin `ContainedIndexed`) da `ErrIndeterminate`. `_containedType` no cambia qué casa: se entrega al servidor, que decide qué devolver. Los valores salen de la especificación (excepción a la regla 5, ADR-013); otro valor es `ErrInvalidValue`.
- `ErrNotInThisIncrement` desaparece: lo que quede fuera tiene un error estable y documentado.

**D9. Excepciones a la regla 5** (ADR-013 nuevo, y `adr001.go`): las palabras `_include`, `_revinclude`, `_sort`, `iterate`, `*`, `-`, `text`, `_score`, `_contained`, `_containedType` y sus valores; los códigos `url` y `version` de los parámetros de canonical (D6); el canonical de la extensión `structuredefinition-hierarchy` (D7); el formato de `near`, el km por defecto y el radio IUGG; la regla de prefijo de versión. Ningún nombre de recurso ni elemento.

## 3. Alcance

**Entra:** D1 a D8.

**Queda fuera:**
- Ejecutar la búsqueda, paginar, armar el Bundle o contar `total` (son del servidor).
- `_include` de referencias externas (fuera de `Base`).
- La distancia sobre el elipsoide y por camino.
- `near-distance` (ningún package lo trae).

## 4. Criterio de salida y tests

- **Especificación a mano** (`TestSpecInclude*`, `TestSpecSort*`, `TestSpecNear*`, `TestSpecCanonicalVersion*`), en R4, R4B y R5, cada caso con su sección.
- **`TestIncludeOracle`:** las aristas de los ejemplos oficiales y generados, leídas del JSON con los oráculos de fuente (como `TestChainOracle`, sin `Extract`), dan el esperado de `_include`, `_revinclude` y `:iterate` (cierre transitivo calculado aparte); señuelos con ids repetidos entre tipos; topes alcanzados; un ciclo inverso con dos versiones y un recurso alcanzado por dos caminos (hallazgo 4); canonical locales.
- **Jerarquía (D7):** cadenas `partof` generadas con ciclos, contra un cierre calculado aparte.
- **`TestSortOracle`:** el orden esperado de los ejemplos por cada parámetro ordenable, desde los valores de fuente (`source_values`), con mínimo/máximo y faltantes al final. El metamórfico de invertir la dirección vale solo para claves escalares de un valor y distintas (hallazgo 7: con `[1,100]` y `[2,3]`, o `2024` y `2024-06`, el primero gana en las dos direcciones); los intervalos y los multivaluados van con esperados escritos a mano. `_id,-_lastUpdated` con empates.
- **`near`:** puntos generados a distancias conocidas con la fórmula de destino (independiente de haversine), a ±1 m del borde; simetría y rotación en longitud; polos y antimeridiano; unidades UCUM (`km`, `m`, `[mi_us]`, `[mi_i]`, `[ft_i]`) contra el valor calculado a mano.
- **Versiones de canonical:** esperados escritos a mano para versiones completas, parciales, opacas (`2023-Q1`), con mayúsculas y con `-`; el corpus de versiones de los packages solo mide alcance, no da el esperado (hallazgo 7). Un uri común con `|`, y el OR `A|1,B|2` contra el señuelo `A|2`.
- **Fuzzing:** `FuzzParseControl` (`_include`, `_sort`, `near`).
- **Mutaciones:** cada regla y cada oráculo (IN1…, SO1…, NE1…, CV1…), con `make mutations` completo antes de cada ronda.
- **Benchmarks:** `Include` con `:iterate` contando llamadas a `Resources` por nivel (lo que en SQL son viajes), variando la ramificación; el costo de construir las claves de orden, con distintas proporciones de faltantes.
- `make check`, `check-packages` y `check-hl7` en verde.

## 5. Riesgos

- `Include` con `:iterate` puede crecer sin límite: el tope es obligatorio y se mide.
- La clave de orden se lee del `Result`: un cambio en cómo `Extract` guarda un tipo cambia el orden (escritura y lectura juntas; los oráculos lo cubren).
- La regla de prefijo de versión es una interpretación de un ejemplo (R5 no da el algoritmo): el ADR lo dice.

## 6. Registro

### 6.1 Revisión previa (24-12-2026)

`server` (§1.1) y la especificación (§1.2), con dos agentes de lectura; decisiones del usuario arriba.

### 6.2 Ronda adversarial 1 (Codex, 24-12-2026)

No converge: 8 hallazgos (6 altos, 2 medios). Todos aceptados; el plan pasa a v2.

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| 1 | Alta | `:below` con versión: R5 tiene dos reglas incompatibles (§3.2.1.5.5.2.2 contra §3.2.1.6.2); y la regla de prefijo hacía casar `1.2.0` con `1.2.0-draft` | D6: prefijo solo por `.`; se sigue §3.2.1.6.2 y la contradicción va al ADR; esperados a mano |
| 2 | Alta | `url|versión` se extendía a cualquier uri; la especificación lo limita a los uri que actúan como URL canónica y a la versión de negocio | D6: solo el `url` de un recurso con `version` en el modelo; `Extract` indexa esa versión; OR por valor |
| 3 | Alta | D2 descartaba un canonical aunque el recurso esté en el servidor; R5 recomienda el registro local | D2: interfaz opcional `Canonicals`, con `Note` si falta; `*` con `:Target` por arista |
| 4 | Alta | `Referencing` mezcla versiones; R5 pide respetar la versión nombrada; el recorrido no era traducible a SQL | D2: versión en `_include` y `_revinclude`; BFS por niveles, frontera e identidad versionada, tope por nivel |
| 5 | Alta | La clave de orden no llevaba identidad ni el punto de `near`; no era replicable en `ORDER BY`; faltaban extremos abiertos, cantidades sin canónica, rangos, comparadores y `_score` | D3/D4 |
| 6 | Alta | `near` con varios puntos, encadenado, sin radio (unidades irrelevantes); coordenadas fuera de rango guardadas; redondeo de haversine en el antimeridiano | D5 |
| 7 | Media | El metamórfico de inversión es falso para multivaluados e intervalos; los esperados de versión desde el corpus confirmaban la implementación; el benchmark no medía viajes | §4 |
| 8 | Media | D7 y D8 se contradecían; `_contained` cambia qué se busca | D7 y `_contained`/`_containedType` entran (usuario); D8 clasifica el resto |

### 6.3 Ronda adversarial 2 (Codex, 24-12-2026)

No converge: 7 hallazgos (6 altos, 1 medio). Verifiqué en los packages la extensión de jerarquía en `Location.partOf` (R4) y en el código el corte de la versión del canonical (`adr001.go:332`). Todos aceptados; el plan pasa a v3.

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| 1 | Alta | D7 tomaba la jerarquía del parámetro (`base ∈ target`): aceptaba `Patient.link` y rechazaba el ejemplo normativo `Procedure?location:below=42` | D7: la jerarquía es del destino, por la extensión `structuredefinition-hierarchy`; tope indeciso = `ErrIndeterminate` |
| 2 | Alta | `MatchContained` perdía contenidos sin id; los contenidos deben juzgarse con su contenedor; `{def}` podía confundir `#p` con `Patient/p` | D8 |
| 3 | Alta | El prefijo de versión aceptaba `1.2.0.1` para `1.2.0`; indexar la versión junto a `url` dejaba ambiguo un `Result` viejo; D9 no registraba `url` y `version` | D6: forma parcial solo con uno o dos segmentos; `url|v` = `url` AND el parámetro `version`, sin cambio de escritura; D9 |
| 4 | Alta | `ByCanonical` no decía qué incluir con varias versiones; `url|1.0#vs1` se indexa con versión `1.0#vs1` (defecto del 010, también en el oráculo) | D2 (se incluyen todos los que casan) y D6 (se separa el fragmento) |
| 5 | Alta | Un referente con dos versiones referidas pierde una arista (`resources.go:156`); `Get` y `Referencing` unitarios no dan un viaje por nivel | D2: aristas y operaciones por lote; tope aunque una frontera lo exceda |
| 6 | Alta | La clave escalar no decía cómo ordenar tuplas; `CompareSorted` sin dirección; sacar `_score` perdía su prioridad | D3/D4: columnas tipadas con dirección; `_score` como clave delegada en su posición |
| 7 | Media | Con radio cero la tolerancia aceptaba puntos distintos (0,556 mm); el oráculo de extracción de coordenadas acepta cualquier par | D5 |

### 6.4 Ronda adversarial 3, la última (Codex, 24-12-2026)

No converge: 10 hallazgos (6 altos, 4 medios). Por la regla de tres rondas, se detiene y se consulta al usuario. Mi verificación y su resolución, aplicada en la v4 por decisión del usuario (24-12-2026, sin ronda 4; en R4/R4B, la lista de references):

| # | Sev. | Hallazgo | Verificación | Resolución propuesta |
| --- | --- | --- | --- | --- |
| 1 | Alta | D7 rechaza referencias «no circulares» y anula `Procedure?location:below=42` | Confirmado: la última frase de D7 es un resto de la v2 y contradice el resto del párrafo | Quitarla; `Definitions` publica la relación jerárquica del destino |
| 2 | Alta | Un `Result` de la 011a tiene `ContainedIndexed=true` sin los contenidos sin id: `MatchContained` daría un falso negativo | Confirmado por lectura (`extractor.go:192` los descarta) | Marca de cobertura nueva (contenidos por posición); sin ella, `ErrIndeterminate` |
| 3 | Alta | `MatchContained` no recibe la identidad del contenedor ni las opciones de `Match`; dos contenedores pueden dar el mismo `#p` | Confirmado por lectura | Recibe `Identity` y las opciones; el resultado lleva contenedor, versión y localizador del hijo |
| 4 | Alta | El criterio «tipo con `url` y `version`» acepta `Device` en R5 (`Device.url` es una dirección, `Device.version.value` la versión del equipo) | Confirmado en los datos embebidos de R5 | R5: los tipos que implementan `CanonicalResource` (extensión `structuredefinition-implements` de los packages). R4/R4B no tienen esa interfaz: **decisión del usuario** |
| 5 | Alta | El fragmento de un canonical también queda en `URL` (`U#x`) y la consulta conserva `v#x` | Por lectura (`queryvalue.go:369`, `:383`) | Separar el fragmento en escritura, consulta y lectura de un índice viejo; tests `U#x`, `U|v#x`, `#x` |
| 6 | Alta | Al cortar una frontera, dos versiones del mismo tipo/id empatan | Plausible | Orden del nivel con desempate por versión; cupo restante y `IncludeTruncated` |
| 7 | Media | `ByCanonical` unitario; métodos nuevos obligatorios rompen implementaciones de `Resources` | Confirmado | Interfaces de lote opcionales en las dos direcciones, con adaptador |
| 8 | Media | Un `Range` abierto no dice qué extremo ordenar | Confirmado (`index.go:126`) | El extremo abierto es −∞/+∞ con la unidad del otro |
| 9 | Media | `near=A,B` deja ambiguo el punto para ordenar | Confirmado | Distancia mínima a cualquiera de los puntos pedidos |
| 10 | Media | El oráculo de coordenadas clasifica todo como «falta latitud o longitud» (`incomplete`) | Por lectura | Fuera de rango es `no-value`; mismo `Note` con índices nuevos y viejos |


### 6.5 Implementación, fase A (24-12-2026, sin commit)

Alcance: D8 (control), D6 (versión de canonical), D5 (`near`) y la ADR-013 ([ADR-013](../adr/013-version-de-canonical-near-y-control.md)). Las fases B (`_sort`, clave de `near`) y C (`_include`, `_revinclude`, jerarquía `:above`/`:below` de una referencia, efecto de `_contained*`) siguen sin empezar.

**Qué se hizo.**
- **D8.** `Query.Control` (presentación y paginación, en su orden y sin interpretar), `Query.Contained` y `Query.ContainedType` (valor validado). `ErrNotInThisIncrement` ya no se usa en la fase A y queda para `_sort`, `_include`, `_revinclude` y `:above`/`:below` jerárquico de una referencia.
- **D6.** El fragmento se separa al escribir (`Reference.Fragment`, `canonicalReference` en `adr001.go`), en la consulta (`queryvalue.go`) y al leer un `Result` viejo (`Reference.CanonicalParts`). `url=X|v` es `url` Y `version` (`Filter.VersionParam`, `Value.CanonicalVersion`). Tipos canónicos: en R5, de la extensión `structuredefinition-implements` (35 tipos, sin `Device`), embebidos en `definitions` (`Data.CanonicalTypes`); en R4 y R4B, la lista de references (29 y 30) en `queryrules.go`, comparada con `testdata/spec/canonical-types-*.txt`. Versión parcial solo en R5 (`matchRules.partialCanonicalVersion`); `:below` con versión en las tres; `:above` sobre un canonical en R5 es `ErrUnsupportedParameter`.
- **D5.** `query/near.go`: `Parse` (rangos, unidades UCUM de longitud con `ucum`, `WithNearDefault`, distancia cero y negativa, sin modificadores) y `Match` (haversine con radio 6 371 008,8 m, seno cuadrado acotado, 1 mm de tolerancia solo con radio mayor que cero, radio cero como igualdad geográfica con polos y antimeridiano, varios puntos, cadenas, fuera de rango sin casar y con `Note`), `NearDistance(r, q)`. `Extract` agrega una advertencia `no-value` a una posición fuera de rango (`ValidCoordinates`, compartida). Oráculo de composites ajustado: `expectedCoordinates` da el motivo (`incomplete` o `no-value`) y `generated_test.go` comprueba su clase.

**Cambios en lo que se escribe (contrato de `Result`).**
- `Reference.Fragment` (nuevo, `omitempty`): un canonical con fragmento ya no lo lleva dentro de `URL` ni de `Version`; `#q` solo es `URL=""`, `Fragment="q"`. Un `Result` guardado antes se lee igual (`CanonicalParts`), sin reindexar.
- Una posición fuera de rango agrega una advertencia `no-value` (el valor sigue en el índice).
- `definitions.Data` pasa al formato 5 (`CanonicalTypes`); `make gendefs` regeneró los tres `.json.gz`.

**Tests.** `canonical_spec_test.go` (`TestSpecCanonical*`, `TestSpecExtractCoordinatesRange`, `TestSpecIsNearParameter`), `query/canonical_version_spec_test.go` (`TestSpecCanonicalVersion*`), `query/control_spec_test.go` (`TestSpecControl*`, `TestSpecContainedParameters`), `query/near_spec_test.go` y `query/near_internal_test.go` (`TestSpecNear*`); `TestControlParametersAreNotFilters`, `TestControlParametersR5Results`, `TestParseKeyDestinations` y `TestParseBelowCanonical` reescritos; oráculos (`TestMatchOracle`, `TestRoundTrip`, `TestSourceCompleteness`) con el fragmento aparte. Cada caso a mano cita su sección y se corre en las tres versiones.

**Mutaciones** (`scripts/mutations.py`): CV1 a CV13 (versión de canonical) y NE1 a NE15 (`near`), cada una aplicada a mano, con su test que falla y revertida; CV11 solo la ve `TestEmbeddedMatchesLocks` (necesita los packages). NE1 sobrevivía a los pares antípodas porque el redondeo depende del compilador (FMA): la cota pasó a `arcDistance`, con su test directo. NE15 original (`hasNearDefault`) era equivalente y se cambió por «el default cero se acepta». Reancladas las que el cambio rompió: N4, X13, S12, S13, F33, MT33, MT43, MT53, MT76, CH20, CH39 y CH48. No se corrió `make mutations` completo.

**Desviaciones del plan.**
- `Reference.CanonicalParts` y `ValidCoordinates`/`IsNearParameter` son API pública nueva, no prevista en el plan: las comparten `Extract`, `Parse` y `Match`.
- R4 dice que `near` «requires the near-distance parameter»; ningún package lo trae, así que la distancia va dentro de `near`.
- `G2-gen-wrong-location` y `D60-typeof-ignores-content-reference` (`internal/gen`) tienen su ancla repetida en el código de antes de esta fase; no se tocaron.

**Para B y C.** `NearDistance` es la clave de `_sort=near` (B). `Query.Contained`/`ContainedType` están validados pero no cambian qué se busca (C). `ErrNotInThisIncrement`: `_sort`, `_include`, `_revinclude` y `:above`/`:below` jerárquico.

**Verificación de quien orquesta (24-12-2026).** `make check` en verde. `make check-packages` falló solo en `TestOfficialExamples` (R4, R4B y R5): el dorado no se había regenerado. `make golden` cambia 4 digests por versión, todos de parámetros `reference` sobre canonicals (por ejemplo `valueset`, `depends-on`, `composed-of`), con el mismo número de valores y de recursos: es el campo `Fragment` nuevo. Ningún ejemplo oficial tiene una posición fuera de rango. Con el dorado nuevo, `TestOfficialExamples` y `TestGenerated*` pasan con packages; el paquete `definitions` (datos embebidos iguales a los packages, formato 5) ya pasaba en esa corrida.

### 6.6 Implementación, fase B (24-12-2026, sin commit)

Alcance: D3 y D4 (`_sort`, la clave de orden y el comparador), con la clave de `near` de la fase A, y la extensión de la [ADR-013](../adr/013-version-de-canonical-near-y-control.md).

**Qué se hizo.**
- **`Parse` (`query/sort.go`).** `Query.Sort []SortKey` (`Pos`, `Key`, `Code`, `Param`, `Desc`, `Text`, `Delegated`). Un `_sort` repetido concatena sus claves (cambio del 24-12-2026, D3); valor o clave vacíos, `ErrInvalidValue`; un modificador en `_sort`, `ErrInvalidModifier`. Una clave desconocida va a `Unknown` (`Key` `_sort`, con la posición del parámetro) y las demás se conservan; un error en una clave deja el parámetro entero en `Errors` (composite o special que no es `near`: `ErrUnsupportedParameter`). `_score` es una clave delegada que conserva su posición. `_sort=near` sin un `near` en la consulta (en cualquier orden) es `ErrInvalidValue`, y el parámetro sale de `Sort`. `:text` solo sobre token y reference y solo si la versión lo admite: dato por versión `versionRules.sortText` en `queryrules.go` (`SortTextModifier`; solo R5). `_sort` sale de `ErrNotInThisIncrement`; dentro de una cadena o un `_has` es un control que no filtra al destino (`ErrInvalidValue`).
- **Clave y comparador.** `Query.SortKeys(r, opts...)` (solo usa `WithNotes`) y `Query.Sorted(tipo, id, r)`; `Key{Desc, Delegated, Columns}` con columnas `ColumnMissing` (booleana previa, `NULLS LAST` en las dos direcciones), `ColumnText`, `ColumnNumber` y `ColumnInstant` (`Inf` = −1/+1: ±∞ como valores propios); siempre la misma forma para el mismo parámetro. `CompareSorted(a, b Sorted)` recorre las claves con la dirección de cada una y termina en tipo e id (ascendentes). Las reglas son las de D4: mínimo en ascendente y máximo en descendente; fechas por `Start` ascendente y `End` descendente; quantity = (unidad canónica o código, valor), Range por su mínimo o máximo, extremo que falta = ∓∞ con la unidad del otro; string con la normalización; token (system, code) y reference `Tipo/id`; `near` = `NearDistance` en las dos direcciones. Un `incomplete` da `NoteSortIncomplete`.
- **ADR-013** ampliada con `_sort` (decisión, excepciones, verificación, mutaciones).

**Tests.** `query/sort_spec_test.go` (`TestSpecSort*`: el esperado escrito a mano desde R4 §3.1.1.5.1 y R5 §3.2.1.7.1, en las tres versiones; incluye puntos a distancias conocidas con la fórmula del punto de destino, sin haversine), `query/sort_fuzz_test.go` (`FuzzParseSort`, 30 s sin hallazgos) y `sort_oracle_test.go` (`TestSortOracle`): el esperado sale del JSON con los oráculos de fuente (`oracleReader`), sin `Extract`; un parámetro por grupo (tipo de recurso, parámetro, `:text`), las dos direcciones, parejas de claves (con semilla, y siempre `_id,-_lastUpdated`, que tiene empates), el metamórfico de la población permutada y el de invertir las direcciones (solo claves escalares de un valor y distintas; las fechas, del mismo ancho). Los recursos con una advertencia `incomplete` en el parámetro no entran en su grupo. Cifras de la última corrida (23 s, ~900 MB de RSS, igual que `TestMatchOracle`):

| Versión | Recursos | Pares (recurso, parámetro) | Órdenes de una clave | De dos claves | Inversiones | Permutaciones |
| --- | --- | --- | --- | --- | --- | --- |
| R4 | 6 884 | 155 266 | 9 968 | 1 990 | 631 | 9 968 |
| R4B | 4 434 | 98 995 | 10 056 | 1 992 | 653 | 10 056 |
| R5 | 4 989 | 125 324 | 21 930 | 2 296 | 758 | 21 930 |

Grupos con dos o más valores presentes en R4 (R4B, R5): token 1 534 (1 637, 3 111), reference 674 (692, 1 056), date 370 (358, 400), uri 375 (368, 252), string 315 (318, 365), quantity 44 (45, 45), number 11 (11, 5). Sin `near` en el oráculo (Location tiene pocos ejemplos); `near` lo cubren `TestSpecSortNear` y `TestSpecSortNearGeneratedDistances`.

**Mutaciones** (`scripts/mutations.py`): SO1 a SO23 menos SO21, cada una aplicada con `scripts/mutations.py <id>` (no `make mutations` completo) y detectada. La detecta `TestSpecSort*` o `TestSortOracle`; SO19 (la referencia ordena por su URL) y SO23 (el oráculo no separa los anchos de intervalo) solo las ve `TestSortOracle`. SO21 (`ownedSP` sobre el parámetro de una clave) era equivalente: `find` ya devuelve una copia, y se quitó el código redundante. SO7 no compilaba y se corrigió. No hizo falta reanclar mutaciones viejas.

**Desviaciones y puntos para quien orquesta.**
- **`_sort` repetido:** la especificación se contradecía (tabla resumen contra texto); por decisión del usuario (24-12-2026) se concatena, D3 anotada. SO1 pasó a «el repetido reemplaza al primero»; `TestSpecSortRepeatedConcatenates`.
- **`:text` de token** usa el display y, sin él, el texto del `CodeableConcept` (D4 dice «el display»): R5 §3.2.1.7.1 dice «the text or display portions»; sin eso, un concepto con solo texto quedaría ausente.
- **Sin forma canónica,** la unidad de una cantidad es el código o, sin él, la unidad (D4 dice «el código»).
- **Entradas que no son una referencia** (solo display, lógica) no tienen texto sin `:text`: son ausentes; un token sin sistema ni código, también.
- **Escritura:** no cambia nada de lo que `Extract` escribe; el dorado no cambió.

**Para la fase C.** `deferredControl` queda en `_include` y `_revinclude`; `:above`/`:below` jerárquico sobre una referencia sigue en `ErrNotInThisIncrement`. `Query.Contained` y `ContainedType` siguen sin cambiar qué se busca. La identidad de ordenación que lleva `Sorted` (tipo, id) es la del recurso; un contenido (`MatchContained`) necesitará su propio localizador al ordenar.

### 6.7 Implementación, fase C1 (24-12-2026, sin commit)

Alcance: D1, D2 y D7 (`_include`, `_revinclude`, `Include` y la jerarquía `:above`/`:below` de una referencia), con la ampliación de la [ADR-013](../adr/013-version-de-canonical-near-y-control.md). `_contained`, `MatchContained` y los contenidos sin id por posición quedan para la C2.

**Qué se hizo.**
- **`Parse` (`query/include.go`).** `Query.Includes []IncludeSpec` (`Pos`, `Key`, `Rev`, `Iterate`, `Source`, `Code`, `Target`, `Params`). `*`, `:Target` y `:iterate`; `:recurse` es `ErrInvalidModifier`; sin `iterate` el origen (o el destino de un `_revinclude`) debe ser el tipo buscado. El `*` solo es R5 (`matchRules.includeWildcard`). `_include` y `_revinclude` salen de `deferredControl`.
- **`Include(ctx, q, page, opts...)`.** Por niveles (BFS), deduplica por (tipo, id, versión), tope por nivel después de deduplicar y ordenar, `WithIncludeLimit` (16 iteraciones y 1000 recursos por defecto), `NoteIncludeTruncated` y `NoteCanonicalNotResolved`. Interfaces opcionales `BatchResources`, `Canonicals` y `BatchCanonicals`, con adaptadores. `Referrers.Edges` (una por referencia, con la versión que nombra); `MemoryResources` las llena y resuelve canonicals.
- **Jerarquía (`query/hierarchy.go`, `definitions/hierarchy.go`).** La relación sale de la extensión `structuredefinition-hierarchy` de los packages (`searchindex.HierarchyProvider`, `Data` formato 6 con `make gendefs`). `:below` baja con `Referencing` y `:above` sube con `Get`, ambos por niveles y en lote, con ciclos por (tipo, id, versión) y `ErrIndeterminate` si el tope impide decidir. `ErrInvalidModifier` si ningún destino es una jerarquía.
- **`ErrNotInThisIncrement`** se quitó de la API (D8) y `stateDeferred` de las reglas.

**Lo que se escribe y el formato de datos.** `Extract` no cambia: ni el dorado ni las ADR de extracción. Cambia el formato de `Data` embebida (de 5 a 6: `hierarchies`), regenerado con `make gendefs`; `TestEmbeddedMatchesLocks` lo compara con los packages.

**Tests.** `query/include_spec_test.go` (`TestSpecInclude*`) y `query/hierarchy_spec_test.go` (`TestSpecHierarchy*`), con el esperado escrito a mano y la sección de la especificación citada, en las tres versiones; `FuzzParseInclude` (20 s, unas 408 mil ejecuciones, sin hallazgos); `include_oracle_test.go` (`TestIncludeOracle`): el esperado sale de las aristas del JSON de los ejemplos oficiales y de los generados (con los oráculos de fuente de `chain_oracle_test.go`, sin `Extract` ni `MemoryResources` en el esperado), más anillos sintéticos de Observation y de Patient con recursos de otro tipo y el mismo id como señuelos. Cubre `_include` y `_revinclude`, `*`, `:Target`, `:iterate` (cierre por niveles, ciclos, tipos de origen al azar), los topes, los canonicals (recursos sintéticos con versiones que cubren y no, regla parcial solo en R5, escrita aparte) y metamórficos (permutar la página, repetir una coincidencia, partirla en dos, permutar las directivas). Unos 50 casos por clase se descartan por un `ErrInvalidValue` que la especificación exige (el parámetro no puede alcanzar el tipo buscado). Medido con `/usr/bin/time -l`: unos 10,5 s de juicio por la suite de tres versiones y 931 MB de RSS máximo (como los oráculos de cadenas y de orden). Pisos por versión y clase en `includeFloors`.

**Mutaciones** (`scripts/mutations.py`): IN1 a IN15 y HI1 a HI9, cada una aplicada con `scripts/mutations.py <id>` (no `make mutations` completo). Todas detectadas. En la primera pasada IN5 y HI3 no compilaban (mutación mal escrita) y IN12, IN14, IN15, HI5 y HI6 no se detectaban: se agregaron `TestSpecIncludeReverseIterateKeepsDeclaredTargets`, `TestSpecHierarchyIncompleteReferrers` y `TestSpecHierarchyAncestorsStayInTheType`, un caso en `TestSpecIncludeParseErrors` y se reancló IN15 en `canonical()` del oráculo. HI8 y HI9 las detecta `TestEmbeddedMatchesLocks` (necesita packages); HI5 se confirmó a mano. Anclas viejas rotas por C1: QY11 (`stateDeferred`) se quitó, porque el estado ya no existe, y CH20 se reancló a la fila R5 con `includeWildcard`; un chequeo de las 728 anclas contra los archivos no encontró otra rota.

**Desviaciones y puntos para quien orquesta.**
- **`IncludeSpec`, no `Include`:** el plan nombra `Include` al tipo y a la función; la función es la API pedida y el tipo pasó a `IncludeSpec`.
- **Varias jerarquías en un tipo** (CarePlan: `basedOn`, `partOf`, `replaces`): la relación es la unión de las tres (D7 dice «el elemento y su parámetro», en singular).
- **Solo cuentan las jerarquías de un tipo consigo mismo:** un elemento con la extensión que apunta a `Resource` o a otro tipo se descarta; también los que no tienen parámetro de búsqueda (R5 `MedicationAdministration.partOf`).
- **`ErrUnsupportedModifier`** con una `Definitions` que no publica jerarquías (por ejemplo `FromContext`): no las adivina.
- **`Canonicals.ByCanonical` y `ReferencingCanonical` llevan `partial bool`** para la regla de versión de R5.
- **`Referrers.Incomplete` no cambia `Include`** (no hay un `false` que proteger); en la jerarquía sí da `ErrIndeterminate`.
- **Un tipo canónico sin `url` y `version` buscables** (R5 `MedicationKnowledge`) no se puede resolver por canonical: el oráculo lo excluye, `Include` no lo encuentra.

**Para la C2.** `_contained` y `_containedType` siguen sin cambiar qué se busca; `MatchContained` y los contenidos sin id por posición no existen. `Include` no incluye contenidos como recursos propios.


**Verificación de C1 por quien orquesta (24-12-2026).** `make check` y `make check-packages` en verde (datos embebidos en formato 6 iguales a los packages; dorado sin cambios). El comodín se contrastó con el texto: `Source:*` vale en las tres versiones (R4/R4B «Both _include and _revinclude use the wild card "*" for the search parameter name») y el `*` solo es de R5 (§3.2.1.7.x, «[_include|_revinclude]=*»), como quedó en `matchRules.includeWildcard`.

### 6.8 Implementación, fase C2 (24-12-2026, sin commit)

Alcance: D8 (`_contained`, `_containedType` con efecto, `MatchContained`, contenidos sin id por posición) y su integración con `_sort` e `Include`; la [ADR-013](../adr/013-version-de-canonical-near-y-control.md) ampliada.

**Qué se hizo.**
- **`Extract`.** Los contenidos sin id se indexan por su posición en `contained` (`Result.ContainedAt map[int]ContainedResource`, un espacio de claves aparte que ningún `#x` resuelve) con el mismo resolvedor de hermanos y contenedor; `Result.ContainedByPosition` marca la cobertura nueva. Un id vacío no existe (`ReadString` ya lo trata como ausente).
- **`query/contained.go`.** `MatchContained(r, q, opts...)`: exige `Identity` del contenedor (`ErrNoIdentity`), recibe su versión con `IdentityVersion`, no busca con `false`, juzga cada contenido del tipo buscado (ids ordenados, luego posiciones) con el contenedor como contexto y devuelve `ContainedMatch{ContainedRef, Type, Result}`; `ContainedRef` = contenedor (tipo, id, versión) + hijo (`ID` o `Position`). Sobre un `Result` sin `ContainedByPosition`, `ErrIndeterminate`. Un contenido que no se puede juzgar no oculta a los que casan con seguridad (se devuelven con el error de los demás).
- **`Match`** con `_contained=true` devuelve `false` («only contained resources»); el cuerpo común pasó a `matcher.judge`.
- **Integración.** `Identified.Contained` (con `ContainedMatch.Identified()`; el id vacío, así que su clave no choca con un recurso incluido), `Sorted.Contained` y `Query.SortedContained` (`CompareSorted` desempata por tipo, id y, al final, la referencia del contenedor). `Include` toma un contenido como coincidencia (sus referencias externas) y no lo busca con `_revinclude`.
- **Contexto del contenedor.** `{def}` no compara la identidad de un contenido (`#p` no es `Patient/p`); un `_has` sobre un contenido ve también a los hermanos sin id y no toma a un contenido sin id como referido por `#`; sobre un `Result` sin `ContainedByPosition`, un `_has` en un contenido es `ErrIndeterminate` si no halló un true.

**Cambios en lo que se escribe.** `Result.ContainedAt` y `Result.ContainedByPosition` (nuevos). Un `Result` de la 011a se lee igual y `MatchContained` lo trata como indeterminado hasta reextraer. El dorado no cambia (no resume los contenidos): `TestOfficialExamples` y `TestGenerated*` pasan con el dorado de la fase A. `Precision` gana `UnmarshalText`: la ida y vuelta por JSON de un `Result` con fechas fallaba desde antes (solo tenía `MarshalText`).

**Costo de `Extract`.** `BenchmarkExtract/R5` (ejemplos oficiales; 5 rondas alternadas de 2 s, binarios antes y después): mediana 404,1 µs, 209,6 KB y 3 816 asignaciones por operación antes, y 403,1 µs, 209,6 KB y 3 817 después: sin cambio. No se corrió `make bench`.

**Tests.** `query/contained_match_spec_test.go` (`TestSpecContained*`, esperados escritos a mano con R4 §3.1.1.5.5, R5 §3.2.1.7.8.4 y §2.3.0.8 / §2.1.3.0.10; en R4, R4B y R5): `false`, `true` y `both` cruzados con `container` y `contained`, dos contenedores con el mismo `#m1`, el `Provenance` sin id que referencia `#`, un `Result` viejo, cadenas y `_has` dentro de contenidos, compartimentos, no recursivo, `Include` y orden. `contained_test.go`: `TestExtractContainedByPosition` y `TestResultRoundTripContainedByPosition` (gob y JSON, y la lectura de un `Result` de la 011a). **Oráculo:** la clase `contained search` de `TestChainOracle` arma cada recurso de la población como contenido de otro (con id y sin id, junto a un contenido de otro tipo y, con id, en un segundo contenedor con el mismo `#c1`) y compara `MatchContained` (`true`, `both`, `false`) con el veredicto de las consultas del JSON (oráculos de fuente, sin `Extract`):

| Versión | Positivos | Negativos | Duración de la clase |
| --- | --- | --- | --- |
| R4 | 2 191 | 2 587 | 7,6 s |
| R4B | 2 189 | 2 598 | 6,0 s |
| R5 | 2 184 | 2 611 | 7,4 s |

`TestChainOracle` entero: 35 s y 1,14 GB de RSS máximo (`/usr/bin/time -l`), contra 18 s y 0,91 GB sin la clase. La clase usa 600 recursos por versión, genera las consultas del contenido una vez por recurso, no las guarda y baja el GC a 25 % mientras corre (con el GC por defecto el pico era 1,2 a 1,5 GB). Pisos por versión: 1 750 positivos y 2 050 negativos.

**Mutaciones** (`scripts/mutations.py`): CT1 a CT20, sin CT10 ni CT13 (CT10 era equivalente: `ReadString` ya trata el id vacío como ausente, y se quitó el código redundante; CT13, la clave de `Include`, era equivalente porque el id vacío del contenido ya separa las claves). Cada una aplicada a mano y detectada: CT18 solo por `TestChainOracle` y las demás por `TestSpecContained*`, `TestExtractContained*` o `TestResultRoundTrip*`. Dos tests se agregaron por mutaciones que sobrevivían (`TestSpecContainedWithoutIDIsNotReferredByTheContainerReference`, y el contador de `Referencing` en `TestSpecContainedInPageOfInclude`). No se corrió `make mutations` completo y no hizo falta reanclar mutaciones viejas.

**Desviaciones y puntos para quien orquesta.**
- **`Match` con `_contained=true` devuelve `false`.** El plan no lo dice, pero «return only contained resources» lo exige; si no, un servidor que llama a `Match` y a `MatchContained` devolvería los dos.
- **`_has` en un contenido sobre un `Result` de la 011a** pasa a `ErrIndeterminate` (si no hay un true): un contenido sin id sin indexar podría ser el referente. Es un cambio de la 011a, no del plan.
- **`Precision.UnmarshalText`** (defecto previo del JSON, corregido aquí) y su literal agregado a la lista de formato de `fhirnames_test.go`.
- **Mutaciones de la corrida completa reparadas (25-12-2026).** Corridas solas con `scripts/mutations.py` (9,5 min, sin `make mutations` completo), todas detectadas: MT43 (compila con `_ = ev`; `TestMatchOracle`, `TestSpecCanonicalVersionReferences`), MT72 (reanclada a `judge` en `query/contained.go`; `TestSpecChainVersionedReference`), CH17 (ancla con `!m.self.contained`; `TestChainOracle`, `TestSpecCompartmentSelf`), CH48 (`canonicalContainedIs(...)) {`; `TestSpecHasContainedCanonicalFragment`), SO6 (el desempate por id; `TestSortOracle`, `TestSpecSortTotalOrder`). QY23 se quitó por equivalente: `control` ya toma los parámetros de control de la entrada, y a `param` solo llega uno en la cola de una cadena, de un `_has` o de una fila de compartimento; sin esa guarda el código no está en ningún `SearchParameter`, así que `lookup` da `Unknown` y el resultado es el mismo error (`ErrInvalidValue`, o `ErrInvalidCompartment` en la fila).
- **`_containedType` no cambia qué casa:** `MatchContained` no lo mira; el servidor elige contenedor o contenido.
- **Orden de `MatchContained`:** ids, luego posiciones (no el orden del arreglo, que `Result.Contained` no guarda).
- **Un contenido como coincidencia de `Include`:** solo `_include` (sus referencias externas); la especificación no dice nada de los contenidos como origen (§1.2).


**Verificación de C2 por quien orquesta (24-12-2026).** `make check` y `make check-packages` en verde. Los tests nuevos de las fases A a C2 entran en `ORACLES` de `scripts/mutations.py` (todos con prefijo `TestSpec*`, más `TestSortOracle`, `TestIncludeOracle`, `FuzzParseSort` y `FuzzParseInclude`). Las corridas parciales de mutaciones de los subagentes se borraron al cerrar; la evidencia del incremento son las corridas completas.

### 6.9 Code review, ronda 1 (Codex, 25-12-2026)

Sobre el diff contra `f019089`, copia `/Volumes/dev/tmp/si011/cr011b-r1`. No converge: 8 hallazgos. Codex no pudo compilar en su sandbox; quien orquesta verificó cada uno leyendo el código o con una sonda. Los 8 se aceptan:

1. **Alta.** `_revinclude=*` enumera los `Base` declarados (`Resource`, `DomainResource`) y no los tipos concretos que heredan el parámetro (`query/include.go`, `referencingTypes`). Por ejemplo, en R5 `Binary` con `_profile` no se consulta.
2. **Alta.** Un candidato de `ByCanonical` solo se filtra por tipo con `:Target` (`query/include.go`). `Device/d` con `url=U` (en R5 un `uri`, no un tipo canónico) entra en `_include=QuestionnaireResponse:questionnaire`. Hay que restringir a los destinos del parámetro y a los tipos canónicos (`MemoryResources.ByCanonical` tampoco filtra).
3. **Media.** `near` cerca del antípoda. Sonda: con `asin`, el arco de (0,0)–(0,179.999999) da 20015114,442 m; el exacto es 20015114,331 m, y la forma `atan2` también da el exacto (`arcDistance`).
4. **Alta.** `_sort` sobre un canonical lee `e.URL` sin `CanonicalParts` (`query/sort.go`, `referenceText`). `#q` reindexado queda ausente y `U#x` pierde su fragmento: el orden cambia entre un `Result` viejo y uno nuevo.
5. **Media.** `:below`/`:above` con una referencia versionada no comprueba la versión que nombra cada arista (`query/hierarchy.go`, `descendants`/`ancestors`).
6. **Media.** `NearDistance` vuelve dentro del bucle de filtros: con dos `near`, la distancia depende del orden (`query/near.go`).
7. **Media.** `definitions.FromContext` no carga las jerarquías, pero `*Set` implementa `HierarchyProvider`. Con un contexto, `:below` da `ErrInvalidModifier`; con el embebido, funciona. La corrección es cargarlas en `FromContext`, como el camino embebido, con un test de paridad.
8. **Baja.** `p.fam == familyR5` en `query/parse.go` (`:above` sobre un canonical) es una diferencia de versión escrita como código; debe ser un dato de `matchRules`.

### 6.10 Correcciones de la ronda 1 (25-12-2026, sin commit)

Cada hallazgo con su test escrito primero (falló con el código de la ronda), la corrección y su mutación (`R1a` a `R1h` de `scripts/mutations.py`; las 14 detectadas, `TMPDIR=/Volumes/dev/tmp python3 -I scripts/mutations.py R1a R1a2 R1b R1b2 R1b3 R1b4 R1c R1d R1e R1e2 R1f R1g R1g2 R1h`; el reporte parcial se borró). `NE1` (el seno acotado) desaparece con la corrección 3; las demás mutaciones no se reanclaron salvo `CV9`.

1. **`*` sobre tipos concretos.** `TestSpecRevIncludeWildcardEnumeratesConcreteTypes` (R5; Binary hereda `_profile` y no entraba; se consultaba `Resource`). `searchindex.ResourceTypesProvider` (`Set.ResourceTypes()`, `Data.ResourceTypes`, formato 7, datos regenerados con `make gendefs`); `referencingTypes` enumera los tipos concretos y pregunta por sus parámetros efectivos. Sin proveedor, `ErrUnsupportedParameter`. Mutaciones R1a (tipos fijos) y R1a2 (abstractos en la lista; `TestEmbeddedMatchesLocks`).
2. **Candidatos de canonical.** `TestSpecIncludeCanonicalCandidatesAreTargetsOfTheParameter` (Device y ValueSet con la misma `url` entraban), `TestSpecMemoryResourcesByCanonicalHonoursTypes` y `TestSpecRevIncludeCanonicalOnlyForCanonicalTypes`. `Canonicals.ByCanonical` recibe `types` (los `target` del parámetro o `:Target` que son canónicos en la versión; contrato en la interfaz), `MemoryResources` los respeta e `Include` vuelve a filtrar; la inversa solo se pide para un recurso de la página de tipo canónico. R1b, R1b2, R1b3 y R1b4. La interfaz cambia de firma (nueva en este incremento).
3. **`near` cerca del antípoda.** `TestSpecNearAntipodalArcIsExact` (radio a 1 cm del arco exacto de 179,999999° sobre el ecuador, 20 015 114,331 m; con `asin` daba …,442). La forma `2·R·atan2(√a, √(1−a))` **no** lo corrige (medido: `a` ya llega redondeado, la misma desviación de 11 cm); se usa el ángulo central por la fórmula de Vincenty para la esfera con `atan2` desde las coordenadas (`greatCircle`, sin valor que acotar). `TestSpecNearHaversineAntipodesAreNeverNaN` pasa a `…GreatCircleAntipodesAreNeverNaN` y `TestSpecNearArcDistanceIsClamped` se retira. R1c (ley de los cosenos).
4. **Texto de orden de un canonical.** `TestSpecSortCanonicalTextIsTheSameInOldAndNewResults` (`#q`, `U#x`, `U|v#x`, `U|v` y `U`, en la forma vieja y la nueva). `referenceText` reconstruye `url[|versión][#fragmento]` desde `CanonicalParts`. El oráculo de fuente (`sort_oracle_test.go`) esperaba la URL sola: ahora espera la forma escrita. R1d.
5. **Versiones en la jerarquía.** `TestSpecHierarchyVersionedQueryFollowsOnlyMatchingEdges`. Con una consulta versionada, `:below` descarta a quien nombra otra versión del recurso al que apunta (todos los niveles) y `:above` descarta la arista que nombra una versión que el servidor no tiene (no sigue la actual). Sin versión en la consulta, igual que antes. R1e y R1e2.
6. **`NearDistance`.** `TestSpecNearDistanceIsMinimumOverAllFiltersAndPermutations` (las 24 permutaciones de cuatro filtros). Mínimo sobre todos los filtros. R1f.
7. **Jerarquías de `FromContext`: el hallazgo era cierto, la corrección pedida no es posible.** Un `fhirpkg.Context` no lista los `StructureDefinition` ni da el `Set` (el Context solo los resuelve por canonical): `FromContext` no puede leerlas «por el mismo camino que gendefs» sin hardcodear las URL de los tipos. Defecto de `fhirpkg` v0.3.0 (sin API para enumerar los recursos del Set desde el Context); se reporta, no se rodea. Lo que sí se corrige en este repo: `Set.HierarchiesRead()` (`Data.HierarchiesRead`, formato 7) y `HierarchyProvider.HierarchiesRead()`; con `FromContext` es falso y `:above`/`:below` dan `ErrUnsupportedModifier`, como decía la ADR, no `ErrInvalidModifier`. El paridad existente (`TestEmbeddedMatchesLocks`) compara con `FromSet`, no con `FromContext`; `TestEmbeddedHierarchiesAndResourceTypesMatchASpecReader` compara los embebidos con un lector del núcleo independiente y `TestFromContextDoesNotClaimThereAreNoHierarchies` fija el comportamiento de `FromContext`. R1g y R1g2. Igual límite tiene `canonicalTypes` en R5 con `FromContext` (`url|v` e `_include` de un canonical dan `ErrUnsupportedParameter` o `NoteCanonicalNotResolved`).
8. **Versión como dato.** `TestNoVersionFamilyBranchesInProductionCode` (guardián de las comparaciones de familia fuera de `rules.go` y `matchrules.go`; falló en `parse.go:362`). `matchRules.aboveCanonicalNeedsScheme`. R1h; `CV9` reanclada.

También: el envoltorio `memoDefs` de los oráculos reenvía los proveedores opcionales (`CanonicalResourceTypes`, `ResourceTypes`, `Hierarchies`, `HierarchiesRead`); sin ellos no veían los tipos canónicos de R5. ADR-013 y `adr_test.go` actualizados.

**Verificación de la ronda 1 por quien orquesta (25-12-2026).** `make check` y `make check-packages` en verde (datos embebidos en formato 7). Hallazgo 7: confirmado con `go doc` que `fhirpkg.Context` v0.3.0 solo ofrece `ResourceTypes`, `AbstractResourceTypes`, `SearchParameters`, `Resolve` y `Model`, y que `Model` no expone las extensiones de `ElementDefinition.type` ni la URL del `StructureDefinition` de cada tipo. `definitions.FromSet(set, c)` sí lee jerarquías, tipos canónicos y compartimentos (recibe el `Set`); solo `FromContext` queda sin ellos, igual que los compartimentos desde la 011a. Pérdida conocida, con su test (`TestFromContextDoesNotClaimThereAreNoHierarchies`). El usuario decidió redactar el issue y publicarlo solo cuando lo apruebe (25-12-2026).

#### Issue para gofhir/fhirpkg (publicado el 25-12-2026 con aprobación del usuario: https://github.com/gofhir/fhirpkg/issues/10; relacionado con el #5)

**Título:** Context: expose what FromSet needs (StructureDefinition enumeration or element type extensions)

**Body:**

> `gofhir/searchindex` builds its search definitions from a `*fhirpkg.Context`. Three pieces of data come from StructureDefinitions that the Context cannot reach without the `*Set`:
>
> 1. The `structuredefinition-hierarchy` extension on `ElementDefinition.type` (e.g. `Location.partOf`), which defines `:above`/`:below` on references (R4 search.html §3.1.1.4.14, R5 §3.2.1.6.3).
> 2. The `structuredefinition-implements` extension on a StructureDefinition (R5: which resource types are `CanonicalResource`; references.html §2.1.3.0.6).
> 3. The CompartmentDefinition resources (already handled through `FromSet`).
>
> With `fhirpkg` v0.3.0, `Context` exposes `ResourceTypes`, `SearchParameters`, `Resolve(resourceType, canonical)` and `Model`. `Model` does not expose element type extensions, and there is no way to get the canonical URL of a type's StructureDefinition or to list resources by type. So a caller holding only the Context must hardcode URLs, which the platform charter forbids.
>
> **Minimal reproduction:** with a Context built from `hl7.fhir.r5.core#5.0.0`, find from the Context alone which element of `Location` carries `structuredefinition-hierarchy`. There is no API to do it.
>
> **Proposal (either one):**
> - `(*Context).Resources(resourceType string) iter.Seq[Resource]`: the winning resources of a type, e.g. all StructureDefinitions.
> - `(*Context).StructureDefinitionURL(typeName string) (string, bool)` plus `(*Model).TypeExtensions(path string) []Extension`.
>
> Current workaround in searchindex: `FromSet(set, ctx)`. `FromContext(ctx)` documents the loss: `:above`/`:below` return `ErrUnsupportedModifier`.

### 6.11 Code review, ronda 2 (Codex, 25-12-2026)

Codex no pudo compilar (su sandbox no crea el directorio de trabajo de Go en la copia); los hallazgos son lectura de código. Sin observaciones sobre las correcciones 1, 3, 4, 6, 7 y 8 de la ronda 1. Verificación de quien orquesta, leyendo el código y la especificación:

1. **Alta. Aceptado.** `_include` de un canonical con fragmento (`U|v#q`) filtra el contenedor por los destinos del parámetro: el destino es el hijo contenido, no el contenedor (R5 references §2.1.3.0.8: `valueSet = .../Questionnaire/example|1.0#vs1`, un ValueSet dentro de un Questionnaire). Tampoco se comprueba que el contenedor tenga el hijo `q` del tipo del parámetro (`query/include.go:420`).
2. **Alta. Aceptado.** `:below`/`:above` con una consulta versionada: el conjunto se indexa por `tipo/id` sin versión y la raíz entra; una entrada `Location/A/_history/1` casa con `Location/A/_history/2` (`query/hierarchy.go`).
3. **Media. Aceptado.** `:above` versionado: un padre inexistente nombrado con versión entra al conjunto por la rama `!fd.Exists`, sin la regla que la rama `Fallback` sí aplica (ADR-013).
4. **Media. Aceptado en parte.** `:below` con una URL absoluta del propio servidor no pide la jerarquía (`parse.go`, rama de `KindAbsolute`): sin `f.Hierarchy` solo casa la igualdad; con `FromContext` tampoco da `ErrUnsupportedModifier`. **Rechazado** el converso (`:below=%23q`): un fragmento solo no se resuelve fuera de su contenedor (R5 references §2.1.3.0.12: «Fragment-only URL References to contained resources are never resolved outside the container resource»).
5. **Media. Aceptado.** Un valor de solo id con `:below`/`:above` casa por igualdad con un tipo que no es jerarquía (`subject:below=7` con `Patient/7`), contra la validación de `parse` que con tipo exige una jerarquía.
6. **Media. Aceptado.** Una entrada `#room` (Location contenida con `partOf`) no se sigue en la jerarquía; las cadenas sí resuelven contenidos (ADR-012).
7. **Media. Aceptado.** `_include` desde un contenido con `_contained`: la referencia `#` (el contenedor, R5 references §2.1.3.0.12) se descarta junto con los `#id`.

### 6.12 Correcciones de la ronda 2 (25-12-2026, sin commit)

Cada hallazgo con su test escrito primero (falló con el código de la ronda, en las tres versiones), la corrección y su mutación (`R2a` a `R2g` de `scripts/mutations.py`). `R1e2` se reancló: su cadena aparece ahora también en la rama del padre inexistente, y se distingue por el comentario de la línea siguiente.

1. **Canonical con fragmento.** `TestSpecIncludeCanonicalFragmentTargetsTheContainedChild` (un Questionnaire con el hijo, un ValueSet contenedor con el hijo Questionnaire, y los que no lo tienen, lo tienen de otro tipo o con otro id) y el caso nuevo de `TestSpecIncludeCanonical`. Con `url|v#frag` el destino es el hijo contenido: `Include` pide los contenedores de **cualquier** tipo canónico (`Types` son todos) y solo incluye al que tiene un contenido con ese id y de un tipo de `childTargets` (los `target` del parámetro que `:Target` deja; `:Target` filtra al hijo, no al contenedor). Un `Result` sin `ContainedIndexed` no prueba nada: `NoteCanonicalNotResolved`. Contrato de `Canonicals.ByCanonical` actualizado: `types` son los tipos que se devuelven (los destinos sin fragmento; con fragmento, el contenedor). `MemoryResources` no cambia (ya filtraba por `types`). El caso `…|2.0#item1` del test existente esperaba el contenedor `q3` sin que tuviera el hijo: era justo el defecto; ahora `q3` contiene un `Questionnaire` `item1` y se agrega el caso del fragmento que el contenedor no tiene. R2a, R2a2 y R2a3.
2. **Versión de la entrada en la jerarquía.** `TestSpecHierarchyVersionedQueryRespectsTheEntryVersion` (`:below` y `:above`; raíz, descendientes y ancestros; sin versión en la consulta, igual). `hierarchySet` lleva ahora la versión de cada nodo (`pinned`) y `has` la compara solo con una consulta versionada y una entrada que nombra versión. R2b y R2b2.
3. **Padre inexistente con versión.** `TestSpecHierarchyAboveVersionedMissingParentIsExcluded`: la rama `!fd.Exists` aplica la regla de la rama `Fallback`. R2c.
4. **`:below` con una URL absoluta del servidor.** `TestSpecHierarchyBelowAbsoluteLocalURL`. `parse` conoce `Base`: una URL absoluta de una base del servidor sigue la regla de la jerarquía y, si las definiciones no las publican (`FromContext`), da `ErrUnsupportedModifier`; si el parámetro no tiene jerarquía (o el tipo de la URL no es una), es un canonical y `Match` lo resuelve como antes (`hierarchical` cae a `reference`). Las URL externas y los canonicals no cambian. No se implementó el converso (`:below=%23q`), rechazado. R2d.
5. **Valor de solo id.** `TestSpecHierarchyIDOnlyValueMatchesOnlyHierarchyTypes` (`subject:below=7` y `:above=7` contra `Patient/7`, `Group/7`, `Location/7`). `hierarchical` exige que la entrada sea de un tipo de jerarquía antes del atajo de la igualdad. R2e.
6. **Entradas `#room`.** `TestSpecHierarchyFollowsContainedEntries`. `hierarchicalContained` resuelve el contenido como las cadenas (`followContained`) y sigue su arista hacia otros contenidos, el contenedor (`#`) o recursos del servidor; con `:above` un contenido no es ancestro de nadie; ciclos cortados. R2f y R2f2.
7. **`#` desde un contenido en `_include`.** `TestSpecIncludeFromContainedFollowsTheContainerReference`: la referencia `#` incluye al contenedor (identidad de `ContainedRef`, respetando `:Target`); `#id` sigue omitido. R2g.

### 6.13 Code review, ronda 3 (Codex, 25-12-2026): no converge

Codex no pudo compilar (sandbox: `mkdir` denegado en la copia); hallazgos por lectura de código, **sin verificar todavía por quien orquesta**. Por la regla de 3 rondas se detiene el review y se consulta al usuario.

1. **Alta.** `_revinclude` de un canonical con fragmento devuelve a quien nombra `U|v#item` aunque el contenedor no tenga `item` (`query/resources.go:445`; el test de `include_spec_test.go:642` lo espera). Simétrico del hallazgo 1 de la ronda 2.
2. **Alta.** Un intermedio contenido en la jerarquía (`room.partOf=#ward`, `ward.partOf=Location/site`) corta `:above` y `:below` (`query/hierarchy.go:336`, `query/resources.go:359`). La corrección 6 cubre solo el primer salto.
3. **Media.** `:above` versionado con la versión raíz inexistente: el fallback fija la versión 1 en el conjunto y una entrada `_history/1` casa con una consulta `_history/2` (`query/hierarchy.go:324`).
4. **Media.** La versión de negocio de un canonical se lee del índice (`Tokens["version"]`); R5 `TestPlan` tiene `version` pero ningún parámetro `version`, y su contenedor nunca casa con `U|2#q` (`query/resources.go:426`).
5. **Media.** `_revinclude` desde un contenido de la página (`_contained`) se salta siempre: el contenedor que lo referencia por `#p` no se incluye (`query/include.go:434`).
6. **Media.** `:below` versionado pierde un descendiente histórico (`room/_history/1` era hijo de `A/_history/2`): la consulta inversa solo ve referencias actuales (`query/hierarchy.go:236`).
7. **Media.** Un canonical URN con fragmento (`urn:oid:1.2.3#q`) no casa consigo mismo: la consulta lo deja `KindURN` y la extracción separa el fragmento (`queryvalue.go:380`, `query/match.go:642`).
8. **Media.** `_include` descarta la referencia a un contenido de otro contenedor (`Observation/123#pat`), que `reference.go:26` clasifica como desconocida.

**Decisión del usuario (25-12-2026): «Recortar y cerrar».** Sin ronda 4. Cada hallazgo se verifica con un test que falla primero (o se descarta con evidencia). Se corrigen los defectos de los caminos principales (previstos: 1, 3, 5 y 7). Los cruces raros quedan como pérdidas conocidas en la ADR-013, con un test que fija el comportamiento, para un incremento posterior (previstos: 2, intermedio contenido en la jerarquía; 4, versión de negocio sin parámetro `version`; 6, descendientes históricos; 8, contenido de otro contenedor). R1b e IN8 reancladas y detectadas (`docs/evidence/2026-12-25-1859-mutations.md`).

### 6.14 Verificación y correcciones de la ronda 3 (25-12-2026, sin commit)

Cada hallazgo se verificó con un test escrito primero, con el esperado de la especificación (R4, R4B y R5 donde aplica). Los del grupo A que fallaron se corrigieron; los del grupo B se fijaron como pérdidas conocidas en la ADR-013 («Pérdidas conocidas»).

1. **Confirmado; corregido.** `TestSpecRevIncludeCanonicalFragmentNeedsTheContainedChild` falló en las tres versiones (contenedor sin hijo, con hijo de otro tipo y con otro id). `Edge` gana `Fragment` (aditivo; `MemoryResources` lo informa) y `Include` exige, para un referente `U|v#frag`, que el recurso de la página contenga `frag` de un tipo `target` del parámetro (`rcanonReq`). Se corrigió `TestSpecIncludeCanonicalReverse`, que esperaba el falso positivo. Una implementación de `Canonicals` que no informe `Fragment` no se filtra. Mutaciones R3a, R3a2 y R3a3.
2. **Pérdida conocida (confirmada).** `TestKnownLossHierarchyContainedIntermediate`: un `Location` guardado con `partOf=#ward` (contenido con `partOf=Location/site`) no se halla ni con `:below` ni con `:above`. Una entrada que es ella misma contenido sí sigue al intermedio (la parte del hallazgo sobre la entrada contenida es falsa).
3. **Confirmado; corregido.** `TestSpecHierarchyAboveVersionedFallbackDoesNotPinTheRootVersion` falló en las tres versiones: con el respaldo, `ancestors` fija la versión del nodo con la nombrada, no la del respaldo. Mutación R3b.
4. **Pérdida conocida.** `TestKnownLossCanonicalVersionWithoutVersionParameter` (R5): se comprueba en las definiciones embebidas que `TestPlan` tiene `url` y no `version`; `ByCanonical` con versión no lo halla.
5. **No confirmado como defecto: pérdida conocida.** La especificación (R5 search §3.2.1.7.8.4, references §2.1.3.0.12, search §3.2.1.7.8.1) no dice que `_revinclude` desde un contenido incluya al contenedor. `TestKnownLossRevIncludeFromContainedMatchSkipsTheContainer` fija el comportamiento.
6. **Pérdida conocida.** `TestKnownLossHierarchyBelowVersionedMissesHistoricalDescendants`.
7. **Confirmado; corregido.** `TestSpecCanonicalURNWithFragmentMatchesItself` falló en las tres versiones (`urn:oid` y `urn:uuid` con fragmento): la consulta quedaba `KindURN` con el fragmento dentro de la URL. `match.reference` lo separa con `CanonicalParts` como la extracción; contra una entrada que no es canonical sigue la forma literal. Mutación R3c.
8. **Pérdida conocida.** `TestKnownLossIncludeReferenceToAnotherContainersContained` (`Observation/123#pat` no incluye al contenedor).

Pendiente anotado en la ADR (sin test propio): `_revinclude` de un canonical con fragmento desde un contenedor de otro tipo que los `target` del parámetro.

## 7. Cierre (26-12-2026)

**Entregado** (ADR-013; sin commit, rama `feat/query-011b`):

- **Versión y fragmento de canonical (D6):** `url|versión` y `url|versión#fragmento`, parcial solo en R5 (dato por familia) y exacta en R4 y R4B salvo `:below`; vale en references a canonical y en el OR (`query/canonical.go`, `definitions/canonical.go`).
- **`near` (D5):** haversine con el radio medio IUGG, unidades UCUM, validación y tolerancia (`query/near.go`).
- **Parámetros de control (D8):** `Query.Control`, `_contained` y `_containedType` con efecto (`MatchContained`), y los contenidos sin id por posición (`Result.ContainedAt`, `ContainedByPosition`).
- **`_sort` (D4):** `SortKeys`, `CompareSorted` y `Query.Sort`, con la clave de `near` (`query/sort.go`).
- **`_include`, `_revinclude` y `:iterate` (D1 a D3):** `Include` sobre `Resources`, con topes, ciclos y canonicals (`query/include.go`).
- **`:above`/`:below` sobre una referencia (D7):** la jerarquía sale de `structuredefinition-hierarchy` de los packages (`definitions/hierarchy.go`, `Data` en formato 7; `query/hierarchy.go`).
- Documentación: ADR-013 (aceptada), `docs/DESIGN.md` (§4, subpaquetes y §5) y la tabla de `CLAUDE.md`.

**Criterio de salida (§4) y cómo se cumple:**

| Criterio | Cumplido por |
| --- | --- |
| Especificación a mano en R4, R4B y R5 | `TestSpecInclude*`, `TestSpecSort*`, `TestSpecNear*`, `TestSpecCanonicalVersion*`, `TestSpecHierarchy*`, `TestSpecContained*` (lista en la ADR-013, «Verificación») |
| `TestIncludeOracle` (aristas del JSON, ciclos, topes, canonicals) | `include_oracle_test.go`, con `make check-packages` |
| Jerarquía contra un cierre calculado aparte | `TestIncludeOracle` y `TestSpecHierarchy*` |
| `TestSortOracle` | `sort_oracle_test.go`, con `make check-packages` |
| `near` a distancias conocidas, polos y antimeridiano | `TestSpecNear*` |
| Versiones de canonical con esperados a mano | `canonical_spec_test.go`, `query/canonical_version_spec_test.go` |
| Fuzzing | `FuzzParseSort` y `FuzzParseInclude` (los parámetros de control los cubren `FuzzParse` y la matriz de `TestControlParametersAreNotFilters`) |
| Mutaciones | `make mutations` completo, sin sobrevivientes: [`2026-12-25-2022-mutations.md`](../evidence/2026-12-25-2022-mutations.md) |
| Benchmarks | [`2026-12-25-2255-bench.md`](../evidence/2026-12-25-2255-bench.md) (ver abajo) |
| `make check`, `check-packages` y `check-hl7` en verde | corridos al cerrar (26-12-2026) |

**Rondas de code review (Codex, §6.9 a §6.14):**

- Ronda 1: 8 hallazgos, los 8 aceptados y corregidos.
- Ronda 2: 7 hallazgos, 6 aceptados y uno en parte (se rechazó el converso de `:below=%23q`).
- Ronda 3: no convergió (8 hallazgos sin verificar). El usuario decidió **«Recortar y cerrar»** (25-12-2026), sin ronda 4. Verificados con un test que falla primero: 1, 3 y 7 se corrigieron; 2, 4, 5, 6 y 8 quedan como **pérdidas conocidas** en la ADR-013 («Pérdidas conocidas»), cada una con su `TestKnownLoss*`, más un caso anotado sin test propio.

**Issue upstream:** el hallazgo 7 de la ronda 1 (límite de la API de fhirpkg que hace que `FromContext` no pueda dar las jerarquías) está en gofhir/fhirpkg#10; en `FromContext` queda como pérdida conocida y no se rodea en este repo.

**Benchmarks contra la 011a** ([`2026-12-25-2255-bench.md`](../evidence/2026-12-25-2255-bench.md) contra [`2026-12-24-0306-bench.md`](../evidence/2026-12-24-0306-bench.md)): la memoria y las asignaciones de `Extract` no cambian apreciablemente (bytes y asignaciones por operación casi idénticos, en los tamaños y en las tres versiones) ni la construcción en frío. El tiempo de `Extract` secuencial es algo mayor (unos pocos por ciento, en las tres versiones), y el paralelo también; con asignaciones iguales no apunta a un cambio de trabajo en `Extract`, y la corrida es de otro momento de la máquina. No se investigó más: es informativo, sin umbrales (`make bench`). Si una corrida futura lo confirma, se mide aislado.

**Pendiente:** commit, push y PR de la 011b solo cuando el usuario los pida (rebasar `feat/query-011b` sobre `main`, donde ya está la 011a). Las pérdidas conocidas son material de un incremento posterior.

**Nota de quien orquesta sobre el bench (26-12-2026).** El tiempo algo mayor de `Extract` en `2026-12-25-2255-bench.md` no se atribuye al código: con asignaciones y bytes iguales, una corrida alternada de `BenchmarkExtract/R5` entre main (`dcea634`) y la 011b, en la misma máquina y momento, dio resultados cruzados sin orden fijo y dominados por la carga del equipo (otras sesiones corrían baterías). Si se quiere confirmar, repetir `make bench` con la máquina libre.

**CI del PR #6 (26-12-2026).** El primer CI falló: la raíz superó los 10 min por defecto de `go test` en `check-packages` (en el runner, unas 2,2 veces el tiempo local). Se bajó el costo de `TestChainOracle` (contenedores de hasta 3000 bytes, primero los chicos, con los mismos conteos certificados; memoización; caché de `Result` más grande) y de `generated_test.go`, sin tocar producción. Las familias SO, IN y CT y las CH y R1 que esos oráculos detectan se volvieron a correr sin caché y se detectan todas. `check-packages` fija `-timeout 20m` para la raíz.
