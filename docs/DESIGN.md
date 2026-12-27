# gofhir/searchindex — Diseño

**Estado:** diseño aprobado (18 de octubre de 2026). Fase 2 en curso.
**Módulo:** `github.com/gofhir/searchindex` · **Carpeta:** `go-searchindex`
**Origen:** mediciones R0 de PaitoDB (`innovation/paito_db_diseno.md` §3.10-3.11) y estudio del `Extractor` de `server` (`internal/storage/index/`).

## 1. Propósito

Calcular, a partir de un recurso FHIR en JSON, los **valores de búsqueda** de cada `SearchParameter`, con la semántica FHIR resuelta: tokens, textos normalizados, fechas como intervalos según su precisión, referencias normalizadas, cantidades con su forma canónica UCUM y composites correlacionados.

La librería **no sabe nada de almacenamiento**: no calcula hashes, no conoce tablas, combos ni tenants. Cada motor decide cómo guardar los valores (filas EAV, documento embebido en MongoDB, columnas tipadas en PostgreSQL).

**Por qué existe:** las mediciones mostraron que el esquema que evalúa la semántica al escribir y la guarda en columnas tipadas (rival D, Medplum) supera por un orden de magnitud a EAV y a la evaluación al consultar. Para que `server` tenga un adaptador PostgreSQL nativo sin duplicar la extracción, esa extracción tiene que ser una pieza común, independiente del motor y de `server`.

**Plan:** la librería se escribe desde cero tomando lo que sirva del `Extractor` de `server`; luego `server` la adopta en todos sus adaptadores y se elimina `internal/storage/index/extractor.go`.

## 2. Requisitos

| # | Requisito | Origen |
| --- | --- | --- |
| R1 | **Cualquier versión de FHIR** (R4, R4B, R5) y los `SearchParameter` de las IG cargadas | `server` se lanza en cualquier versión vía `fhircontext` |
| R2 | No importar `server` | `fhircontext` es `internal`; además `server` importará la librería |
| R3 | Tipos FHIR resueltos con el **modelo de la versión** (`gofhir/models`), no por la forma del JSON | Sin modelo, `fhirpath` adivina el tipo por la forma: en Synthea R4, el 9,3 % de 4,57 M evaluaciones de `SearchParameter` da un tipo distinto que con modelo (0 diferencias de valores, porque el `Extractor` actual decide por claves del JSON). La librería decide por tipo, así que el modelo es obligatorio |
| R4 | Fechas con zona horaria **por llamada** (zona del tenant) | `server` interpreta fechas sin hora en la zona del tenant |
| R5 | Cantidades con forma canónica UCUM | `gofhir/ucum` |
| R6 | Composites correlacionados por elemento, según `SearchParameter.component` | Hoy se correlacionan con el texto `expression_root`, con un caso inconsistente (§7) |
| R7 | Números y cantidades en **decimal exacto** | Hoy `float64`, y `REAL` (float4) en PostgreSQL |
| R8 | Ningún parámetro se descarta en silencio | Hoy `Extract` nunca falla y salta parámetros |
| R10 | **Todo sale de la especificación FHIR** (regla 5 de `health-platform/workspace/NUCLEO.md`): parámetros, herencia (`baseDefinition`), cardinalidades y tipos se leen de los packages; ningún nombre de recurso, elemento o parámetro escrito en el código. Las excepciones (semántica de prefijos, modificadores y funciones FHIRPath) se documentan como ADR con su sección de la especificación y su test | Carta del núcleo |
| R11 | Definiciones **cargables en tiempo de ejecución** desde packages FHIR (núcleo + IG); las embebidas son un caché derivado, regenerable, con un test que verifica que son idénticas a la carga directa | Carta del núcleo |
| R9 | Rendimiento: parsear el JSON una vez por recurso y reutilizar las expresiones compiladas, con caché acotada | Hoy un `sync.Map` sin límite |

## 3. Entradas

```go
package searchindex

// Definiciones dependientes de la versión FHIR y de las IG cargadas.
// server las implementa con un adaptador fino sobre fhircontext; la
// librería trae además un cargador desde packages FHIR (subpaquete definitions).
type Definitions interface {
    // SearchParameters del tipo, incluidos los heredados de Resource y
    // DomainResource, con un solo SearchParameter por Code (ADR-003 de fhirpkg; ADR-009 reemplazada).
    SearchParameters(resourceType string) []SearchParameter
    // Conflicts: cada (tipo, código) con varias definiciones, su ganador y la
    // regla que lo decidió. New manda los no resueltos a Unsupported (plan 006).
    Conflicts() []Conflict
    // SearchParameterByURL resuelve los componentes de un composite.
    SearchParameterByURL(url string) (SearchParameter, bool)
    // IsArrayElement: ElementDefinition.max > 1 para el path.
    IsArrayElement(resourceType, path string) bool
}

type SearchParameter struct {
    URL, Code, Type, Expression string
    Base, Targets               []string
    Components                  []Component // composites
}

type Component struct {
    Definition string // URL del SearchParameter del componente
    Expression string // relativa a la expresión del composite
}

type Config struct {
    Definitions       Definitions
    Model             fhirpath.Model        // r4|r4b|r5.FHIRPathModel() de gofhir/models; obligatorio, con ElementOrder
    Quantities        QuantityCanonicalizer // opcional; implementación en el subpaquete ucum (incremento 003)
    CacheSize         int                   // expresiones compiladas (LRU de fhirpath)
    MaxCollectionSize int                   // límite de colección de fhirpath; 0 = el de fhirpath
}

func New(cfg Config) (*Extractor, error)

// Por llamada: zona para fechas sin hora (la del tenant).
func (e *Extractor) Extract(resourceType string, resource []byte, loc *time.Location) (Result, error)
```

- El modelo es obligatorio (R3). También activa las reglas de R5 en `fhirpath`: `as` sobre colecciones da error de singleton.
- El `resolve()` de las expresiones (`where(resolve() is Patient)`) usa un resolvedor sintético que arma `{"resourceType", "id"}` desde la referencia, con JSON bien escapado (hoy se concatena sin escapar).

**Definiciones desde `fhirpkg` (plan 009; reemplaza el contrato de `LoadPackages` del plan 005 pieza D y la ADR-009).** `definitions.FromContext(c)` lee un `fhirpkg.Context` (v0.3.0): el primer package del lock es el núcleo y fija la versión; la selección se da al construir el `Context` (`fhirpkg.WithSelection`, con los pares de `CapabilityStatement.rest.resource.searchParam.definition`) y sus diagnósticos están en `Context.Selections()`. La precedencia por `(tipo concreto, code)` es la de `fhirpkg` (ADR-003): selección, no experimental (en todos los niveles), nivel más cercano en la cadena `baseDefinition`, el del núcleo (`core-first`, paso nuevo frente a la ADR-009: a igual nivel ya no queda sin resolver) y, si ninguna decide, el código queda sin resolver: sale de `SearchParameters(tipo)`, va a `Unsupported` («conflicting SearchParameter definitions», con `ResourceTypes` y `URLs`) y la carga no falla. Un canónico sin resolver (varias definiciones que ningún paso separa) bloquea su código, también con una sola candidata. `Set.Conflicts()` registra cada caso con su regla; un paso desconocido de `fhirpkg` es un error. Los perdedores solo salen de `SearchParameters(tipo)`: siguen en `AllSearchParameters` y `SearchParameterByURL`, porque los composites resuelven sus componentes por URL. Los datos embebidos son el resultado ya decidido (`Data`: parámetros por tipo, conflictos, catálogo, rutas repetibles, bindings y `Fingerprint`) y `Load` solo los lee y verifica la huella. Límite: dos versiones o dos definiciones de una URL en el catálogo efectivo hacen fallar `FromContext`. Diferencia deliberada: `internal/gen` (solo tests, terminología) conserva «gana el último» para ValueSet y CodeSystem (plan 001d §2.1).

## 4. Salida

**La API vigente es la del código** (`index.go`, `extractor.go`). Este bloque es el boceto del diseño; el incremento 001 lo ajustó así:
- `Token.Kind` es el tipo FHIR del valor, con los tipos de sistema canonizados (System.String → string).
- `Token.Types []TokenType` reemplaza a `TypeSystem`/`TypeCode`.
- `Reference.Kind` es un `ReferenceKind` con la clase `resource` y la clase `unknown`.
- `Warning.Value` lleva el JSON del valor.
- `Extractor.Unsupported()` reporta los problemas de definición una vez por extractor. Las entradas de un conflicto sin resolver (planes 006 y 009) llevan `ResourceTypes` y `URLs` (omitidos en el JSON si están vacíos) y `URL` vacío, una por código y conjunto de URL.
- `NormalizeString` está exportada, para el query builder.
- **Plan 011a (ADR-012):** `Result.Contained` (por id local, con `Type`, `Index` y `Warnings` de cada recurso contenido, indexado con los parámetros de su propio tipo) y `Result.ContainedIndexed` (verdadero si `Extract` los indexó, falso en un `Result` guardado antes). Los contenidos no están en `Result.Index`. Cambia el contrato de escritura: quien guarda el `Result` tiene que guardar los dos campos. `Definitions` no cambia, pero el `Set` embebido (formato 4) y `FromSet` traen las `CompartmentDefinition` (`CompartmentDefinition` en `definitions.go`).
- **Plan 011b, fase C2 (ADR-013):** `_contained` y `_containedType` cambian qué se busca: `query.MatchContained(r, q, Identity(...))` juzga los contenidos de un `Result` (con `#` el contenedor y `#x` un hermano, sin recursión) y devuelve `ContainedMatch` con el contenedor (tipo, id, versión) y el hijo (id o posición); `Match` con `_contained=true` no devuelve recursos que no son contenidos. `Result.ContainedAt` y `ContainedByPosition`: los contenidos sin id, por posición (el ejemplo oficial de `Provenance` con `#`); un `Result` sin la marca da `ErrIndeterminate`. Cambia el contrato de escritura: guardar también esos dos campos. `Precision` se lee de vuelta desde JSON. Diferencia deliberada con `server` (congelado, que no busca contenidos).

```go
type Result struct {
    Index    Index
    Warnings []Warning // parámetro, expresión y motivo; nunca se descarta en silencio
}

type Index struct {
    Tokens      map[string][]Token
    Strings     map[string][]String
    Dates       map[string][]DateRange
    References  map[string][]Reference
    Quantities  map[string][]Quantity
    Numbers     map[string][]Number
    URIs        map[string][]string
    Coordinates map[string][]Coordinates
    Composites  map[string][]Composite
}

type Token struct {
    System, Code, Display string
    Text                  string // para :text
    TypeSystem, TypeCode  string // Identifier.type, para :of-type
    Kind                  string // CodeableConcept|Coding|Identifier|ContactPoint|code|boolean
}

type String struct{ Exact, Normalized string } // Normalized: minúsculas y sin diacríticos

type DateRange struct {
    Start, End         time.Time // semiabierto [Start, End)
    OpenStart, OpenEnd bool      // Period sin start o sin end; sin centinelas
    Precision          Precision // Year, Month, Day, Hour, Minute, Second, Millisecond; None en Period y Timing (ADR-008)
}

type Reference struct {
    Type, ID, Version   string // Patient/1/_history/2 → (Patient, 1, 2)
    URL                 string // texto original
    Kind                string // relative|absolute|contained|urn|canonical|logical
    IdentifierSystem    string // referencia lógica
    IdentifierValue     string
}

type Quantity struct {
    Value              decimal.Decimal    // exacto, con su escala
    Comparator         string             // tal como viene (plan 003)
    System, Code, Unit string
    Canonical          *CanonicalQuantity // valor y código UCUM canónicos, si aplica
    Range              bool               // Range o límites de un SampledData (plan 003)
    Low, High          *Quantity          // límites inclusivos de un Range; nil: abierto
}

type Number struct {
    Value   decimal.Decimal // conserva la escala (rango implícito en búsqueda)
    Integer bool            // integer o derivado: comparación exacta (plan 003)
}

type Composite struct {
    Components [][]Value // por componente, en el orden de SearchParameter.component; del MISMO elemento
}

type Value struct { // exactamente un campo no es nil: el del tipo del SearchParameter del componente
    Token *Token; String *String; URI *string; Reference *Reference
    Date *DateRange; Number *Number; Quantity *Quantity
}

type Coordinates struct{ Latitude, Longitude decimal.Decimal } // near, con la escala del texto
```

`Decimal` es `shopspring/decimal` (decisión 3, §9).

**Composite y special (plan 004).**
- **Composite:** una entrada por elemento de la expresión del composite. Cada componente guarda la lista de sus valores en ese elemento (un CodeableConcept con dos codings da dos tokens), sin producto cartesiano: la búsqueda pide un valor que coincida en cada componente del mismo elemento (R4 §3.1.1.4.17; R5 §3.2.1.5.16). El valor se lee con la regla de ADR-001 del tipo de su `component.definition`; un composite no tiene reglas propias. Un componente vacío deja ese elemento sin entrada, sin advertencia.
- **Composite que no se puede extraer:** va a `Unsupported` desde `New`, con el motivo y la URL del componente, si un componente no resuelve (en R5, 18 componentes de 10 composites apuntan a SearchParameters que no existen en el package núcleo), no tiene tipo con regla (`special` o `composite`) o el composite no tiene componentes. No se infiere el tipo desde el elemento.
- **Special:** solo `near` se indexa, como `Coordinates` desde `latitude` y `longitude` de `Location.position` (ADR-001, por la ruta del elemento y no por el código). Sin alguno de los dos, sin entrada y con advertencia. `contains` y `section-text` (R5) van a `Unsupported`, y los special sin expresión (`_text`, `_content`…) siguen en `Unsupported` con «SearchParameter without expression». `_filter` en R4B y R5 trae dos definiciones sin expresión en el mismo nivel: queda en `Unsupported` como conflicto sin resolver (ADR-009), una entrada con sus dos URL y todos los tipos.

**Subpaquetes:**

| Subpaquete | Contenido |
| --- | --- |
| `definitions` | Implementación de `Definitions` que carga `search-parameters.json` y `StructureDefinition` desde un package FHIR (R4, R4B, R5). La usan los tests, `paitodb` y quien no tenga `fhircontext` |
| `ucum` | `QuantityCanonicalizer` sobre `gofhir/ucum` v4.3.0, con la conversión exacta (`CanonicalRat`): el centro redondeado half-even a `Digits` = 34 cifras y `Exact`, y `Bounds` para que la búsqueda convierta los límites hacia afuera (plan 003, D1). Una unidad sin conversión racional (`[pH]`, logaritmos) no tiene forma canónica |
| `query` | Plan 010: `query.Parse` (modificadores por tipo y versión, prefijos desde `comparator`; ADR-010 y ADR-011) y `query.Match`, que juzga un recurso ya extraído contra una `Query` con la misma aritmética que `Extract` (intervalos, rango implícito, cantidades canónicas) y una `Terminology` inyectada para `:in`, `:not-in`, `:above` y `:below` de token. `query/escape` son los escapes de valores, tomados de `server`. Las reglas que cambian entre R4, R4B y R5 son datos por familia (`matchrules.go`, `queryrules.go`) |
| `query` (011a) | Plan 011a (ADR-012): cadenas (`ref[:Type].param`), `_has` anidado, recursos contenidos y compartimentos (`InCompartment`). `Match` recibe `Identity`, `WithResources` (la interfaz `Resources`, con `MemoryResources` para tests) y `WithNotes`. `chain.go` y `compartment.go` parsean; `matchchain.go` juzga; `resources.go` es la interfaz |
| `query` (011b) | Plan 011b (ADR-013): `near` con haversine, la versión y el fragmento de un canonical (`near.go`, `canonical.go`), `_sort` (`SortKeys`, `CompareSorted`), `_include`/`_revinclude`/`:iterate` (`Include`, sobre `Resources`, con topes), la jerarquía `:above`/`:below` de una referencia (`hierarchy.go`, desde `structuredefinition-hierarchy`, `Data` en formato 7) y `_contained`/`_containedType` (`MatchContained`). Los parámetros de control quedan en `Query.Control`. Ordenar, paginar y armar el Bundle son del servidor. Las pérdidas conocidas están en la ADR-013 («Pérdidas conocidas») |
| `query` (012) | Plan 012 (ADR-014), cierra pérdidas de la 011b: las jerarquías suben desde cada entrada con `Resources.Get` por lotes (`climb`, en `hierarchy.go`), con la versión que nombra cada arista, los contenidos del contenedor y `ErrIndeterminate` cuando falta evidencia; `Tipo/id#hijo` como referencia a un contenido, solo en R5 (`Reference.Fragment` y `TargetType`; la diferencia de versión es dato en `queryrules.go`); y `_revinclude` de un canonical con fragmento desde un contenedor de otro tipo (`include.go`). Lo que sigue sin resolver está en la ADR-014 y en el plan 012 §8.9 |
| `datebounds` | Límites de fecha que usan los *query builders* (`LocalDayBounds`, `LocalDaysBounds`, `MinuteBounds`, `ApproximateDateMargin`). Deben coincidir con la extracción, por eso viven junto a ella. El 002 trae los límites del día: la envolvente de los instantes con esa fecha local, que cubre las fechas que retroceden (ADR-008). `StartOfLocalDay` de `server` no se toma: con una fecha local que retrocede, el inicio de un día no es el fin del anterior. `MinuteBounds` y `ApproximateDateMargin` llegan con la migración de `server` |

## 5. Qué se toma del Extractor de server

- El despacho por tipo de parámetro y, por tipo de elemento, las reglas de token (CodeableConcept por coding, Identifier con `type` para `:of-type`, boolean), string (partes de `HumanName` y `Address`), referencia lógica en su propia fila y `near` desde `latitude`/`longitude`.
- La lectura de los campos de calendario desde el texto y no desde el instante normalizado (DST a medianoche en Chile), y Period como **un solo intervalo** (requisito de Inferno US Core).
- La caché de expresiones compiladas compartida entre zonas horarias, sin copiar nada cuando la zona no cambia.
- **Composite y special (plan 004 §1.1 y §1.2).** Revisados `server` y HAPI.
  - **Se mejoró:** `server` no escribe filas de composite; resuelve el parámetro en la consulta con un JOIN por `expression_root`. Se descarta esa correlación y se toma de HAPI la lista de valores por componente y por elemento, sin producto cartesiano, y el componente vacío que deja sin entrada al elemento.
  - **Se mejoró:** un componente que no resuelve (HAPI salta el composite entero con un log `info`, `server` lo salta en silencio) va a `Unsupported` con el motivo. Los componentes con `%resource` (HAPI los salta) se evalúan, porque fhirpath conserva la raíz del documento.
  - **Se mejoró:** `near` por la forma del valor (`server`: todo objeto con `latitude` y `longitude`) o por una ruta escrita a mano (HAPI) pasa a una fila de la ADR-001 con su sección de la especificación, con decimales exactos.
  - **Se descartó:** `ExpressionRoot` y la cirugía de textos (ya en la lista de abajo); `contains` y `section-text` no los trata nadie, y quedan en `Unsupported`.
- **Consulta y matcher (plan 010 §1.1).** Revisados `internal/search` y `internal/subscription/criteria.go` de `server`.
  - **Se tomó:** los escapes de `internal/search/escape`, con sus tests y su fuzzing, y los casos borde del legacy: `|code`, `sys|` y `code`; `:not` con OR como «ninguno de» en R4 y R4B.
  - **Se mejoró:** el parser, independiente del motor, con los modificadores por tipo y por versión y los prefijos leídos de `comparator` (ADR-010 y ADR-011), sin las tres copias del parseo de valores.
  - **Se descartó:** el matcher de suscripciones (vuelve a evaluar FHIRPath, compara fechas y números como texto, `:exact` en minúsculas, solo `coding[0]`, referencias por sufijo) y la tabla de modificadores de R4 aplicada a R5. `query.Match` trabaja sobre el índice de la escritura.
- **Cadenas, `_has` y compartimentos (plan 011a §1.1).** Revisado `internal/storage/search` de `server`.
  - **Se mejoró:** `server` resuelve las cadenas con `JOIN`s del motor SQL; aquí `Match` las juzga sobre índices ya extraídos con una interfaz `Resources` inyectada, sin motor. Las cadenas valen también dentro de los recursos contenidos, que `Extract` indexa (`Result.Contained`).
  - **Se mejoró:** los compartimentos salen de las `CompartmentDefinition` de los packages (datos embebidos), con la regla de los pacientes enlazados por versión (R4 y R4B sí, R5 no), `{def}` y las filas encadenadas, y se validan al parsear.
  - **Se descartó:** el tope de profundidad y la elección de destinos por `SearchParameter.chain` (no restringe: ADR-012).
- **`_include`, `_revinclude`, `_sort`, `near` y versión de canonical (plan 011b §1.1).** Revisados `parser.go`, `adapter_include.go`, `search_builder*.go` y `canonical_version.go` de `server`.
  - **Se mejoró:** `_include`/`_revinclude` se calculan aquí con `Resources` y sin SQL; `:iterate` parte de las coincidencias (los dos backends de `server` divergen), la identidad es tipo e id, `:Target` se aplica también en `_revinclude`, y los topes avisan en vez de cortar en silencio. Se tomó el parseo y la detección de ciclos.
  - **Se mejoró:** `_sort` da una clave tipada por tipo de parámetro (intervalo de la ADR-008, cantidad canónica) con faltantes al final y un orden total que termina en tipo e id; reference, composite y special ya no caen en texto, y lo ignorado se avisa. Se tomaron los faltantes al final y el desempate.
  - **Se mejoró:** `near` con unidades UCUM, validación y el cálculo acotado; la distancia sale del valor, como en `server`, porque ningún package trae `near-distance`.
  - **Se mejoró:** la versión de canonical sigue la regla de la especificación (parcial solo en R5, exacta en R4 y R4B salvo `:below`), vale también en las references a canonical y en el OR.
  - **Se descartó:** el tope fijo de iteraciones, el filtro por id sin tipo y el `*:*` que falla.
**Qué NO se toma:**
- Los hashes, los combos y `ExpressionRoot`: son esquema de almacenamiento y se quedan en `server` (§8).
- `ComboExtractor` y los hashes de combos viejos: código muerto.
- **El workaround `(X as T)` → `X.ofType(T)`** (revisión del 18-10-2026, `fhirpath` v1.16.3, `models` v2.10.0). Con el modelo de la versión, `as` sobre una colección filtra por tipo en R4 y R4B, y da `SingletonExpectedError` en R5, como exige FHIRPath N1. Las expresiones de R5 ya usan `ofType`. El workaround solo existía porque el `Extractor` evaluaba sin modelo. Un test del repo lo verifica: todas las expresiones `SearchParameter` de R4, R4B y R5 se evalúan sin error sobre los fixtures.
- **La cirugía de textos de expresiones** (`extractBasePath`, `findArrayPathInExpression`, `buildSubExpression`, `hasTypeFiltering`, la regex de `as`). Para correlacionar composites, la librería evalúa la expresión del composite y luego cada `component.expression` sobre cada elemento resultante, con la API pública de `fhirpath` (`eval.NewContextForRoot` + `Expression.EvaluateWithContext`). El elemento conserva su tipo y su ruta (`Observation.component`), así que el modelo sigue resolviendo `value.ofType(Quantity)`. Verificado en R4 y R5.
- **`GetCollection` para los elementos `string` de un tipo complejo.** Infiere el tipo por la forma del texto: un string como «3999» se leía como una fecha y se perdía de HumanName o Address. `str()` en `adr001.go` usa `GetCollectionWithType` con el tipo del modelo (plan 004, ronda 7). Ver §7.
- **La detección del error de singleton por texto** (`strings.Contains(err, "singleton")`): un error de evaluación es una advertencia en `Result.Warnings` (R8).
- **La lista fija de partes de `HumanName` y `Address`** (`family`, `given`, `text`, `city`, `state`, `postalCode`, `country`, `line`). Spec R4 §3.1.1.4.8: «When a string search parameter refers to the types HumanName and Address, the search covers the elements of type string, and does not cover elements such as use and period». La librería toma del modelo los hijos de tipo `string` de cualquier tipo complejo (regla 5). La lista vieja omitía `HumanName.text`, `prefix`, `suffix` y `Address.district`.
- **Number y quantity en `float64`** (`extractNumber`, `extractQuantity`): se toma el despacho de `Decimal` e `Integer`, pero el valor queda exacto y con su escala (plan 003 §1.6). Tampoco se toma la canonicalización por `float64` de `UCUMService`: la conversión es exacta (`CanonicalRat`), y `CanonicalKey` se descarta por gofhir/ucum#54.
- **La decisión por claves del JSON** (`coding` presente → `CodeableConcept`; sin `code` → `Identifier`). Se decide por el tipo FHIR que da el modelo (`ObjectValue.Type()`), verificado en R4, R4B y R5: `CodeableConcept` solo con `text`, referencia lógica y `Quantity` dentro de `component`.

**Excepción a la regla 5 (ADR-001 de la librería):** qué tipos de dato acepta cada tipo de parámetro y qué campos aportan. La especificación lo define en prosa: R4 §3.1.1.4.10 para `token`, §3.1.1.4.8 para `string`, §3.1.1.4.9 para `uri`, §3.1.1.4.12 para `reference`, §3.1.1.4.11 para `quantity`, §3.1.1.4.6 para `number` y §3.1.1.4.7 para `date`, con la tabla cruzada de §3.1.1.9. `number` acepta `decimal`, e `integer` con sus derivados; `quantity`, `Quantity` con sus derivados salvo Count y Distance, `Money` (con el sistema del binding de `currency`), `Range` y `SampledData` (plan 003). Así, `token` sobre `Coding` toma `system` y `code`; sobre `CodeableConcept`, cada `coding`; sobre `Identifier`, `system` y `value`; sobre `ContactPoint`, `value`; y sobre `code`, `boolean`, `uri`, `string` e `id`, el valor. Esa tabla va en un solo archivo y lleva un test por fila.

## 6. Versiones FHIR

- Las tres versiones con tests desde el primer día. Hoy el `Extractor` solo tiene tests de R4.
- Diferencias conocidas a cubrir: R4 y R4B usan `(X as T) | (X as T2)` y R5 usa `X.ofType(T) | X.ofType(T2)`; R5 agrega `ofType(Timing)` e `ofType(instant)` a `clinical-date`, `Encounter.actualPeriod` y ramas sin prefijo de tipo; R4B cambia `Immunization.occurrence`.
- **Timing:** hoy no se indexa en ninguna versión. El plan 002 propone indexar sus límites externos (la envolvente de `event` y `repeat.boundsPeriod`, §3.1.1.4.7) y advertir cuando no tiene ninguno.

## 7. Diferencias deliberadas con el Extractor actual

Comportamientos de hoy que la librería **corrige**. Cada uno se documenta aquí como diferencia deliberada, citando la especificación y con un test propio. Como `server` no tiene instalaciones, el cambio solo exige reindexar en desarrollo.

**Estado de la comparación con `server` (plan 005, pieza G).** Ya no hay prueba diferencial: `server` está congelado y el destino de la librería es el núcleo, así que todo se compara con la especificación. La referencia de corrección son los oráculos del repo (`TestSourceCompleteness` para token, string, uri y reference; `TestSourceValues` para date, number, quantity y special; los de composites y de la forma canónica) y los ejemplos oficiales. La lectura de `server` (§5) queda como revisión previa: tomar, mejorar o descartar. El diferencial (plan 001f, reformulado en el plan 004 §8, retirado en el 005) llegó a contar las diferencias por versión, fuente y tipo; su clasificador no convergió (rondas 3 a 9 del plan 004) y en todo el proyecto encontró un solo bug propio. Lo que sabía de `server` queda en esta sección como prosa y en el historial de `docs/plans` y `docs/evidence`.

| Hoy | Librería | Motivo |
| --- | --- | --- |
| `Patient/1/_history/2` → tipo `_history`, id `2` | → (Patient, 1, versión 2) | Bug |
| Composite con un solo componente: `expression_root` = `component` en una ruta y `component[0]` en otra; el JOIN no encuentra nada (confirmado, plan 004 §1.1) | Una entrada por elemento de la expresión, con los valores de cada componente en ese elemento (plan 004) | Bug. R5 §3.2.1.5.16: la búsqueda es por tuplas de un mismo elemento |
| Composite: no escribe filas; el JOIN al consultar junta cualquier valor de un componente con cualquiera del otro que comparta raíz, e ignora `component.expression` | Las tuplas por elemento se escriben al indexar | R5 §3.2.1.5.16 (ver las «Otras diferencias») |
| String de HumanName o Address con forma de fecha («3999»): `GetCollection` lo tipa como fecha y se pierde | Se indexa: se lee con el tipo del modelo (`GetCollectionWithType`) | R4 §3.1.1.4.8: la búsqueda cubre los elementos `string` del tipo. Corregido en `str()` de `adr001.go` (plan 004, ronda 7) |
| `CodeableConcept` solo con `text`: no produce nada (`:text` lo pierde) | Token sin código con `Text` | Spec: `:text` busca en `CodeableConcept.text` |
| Cantidad sin `value` → 0; SampledData → fila con 0 | Sin fila para la cantidad, con advertencia; SampledData, los límites de sus datos como un Range (plan 003, D3) | Un 0 inventado coincide con `eq0`; las descripciones de `Observation-value-quantity` piden «the bounds of the values in sampled data» |
| Comparador de `Quantity`: se descarta | Se indexa tal como viene (plan 003) | datatypes.html, Quantity: «The comparator element can never be ignored» |
| `Range` → fila con valor 0 | Una entrada con `Low` y `High` inclusivos; un límite ausente queda abierto (plan 003) | Spec R4 §3.1.1.4.11: el valor del recurso es «explicitly a range» |
| `Money`: sin `currency`, con código y sistema vacíos | `Code` = `currency` y `System` = el sistema del binding required (plan 003, D2) | datatypes.html, Money: `currency` es su unidad, ligada a ISO 4217 |
| Count, Distance y Ratio: se indexan como cantidad | En `Unsupported`, con su `ValueType` (plan 003) | La tabla cruzada (§3.1.1.9) dice «Not used in search» |
| Forma canónica por `float64` (`UCUMService`, también para `dB`) | Exacta (`CanonicalRat`), y sin forma canónica para una unidad sin conversión racional (plan 003, D1) | El orden y el redondeo no dependen de los últimos bits; `dB` no conserva las diferencias |
| String: solo minúsculas | Minúsculas y sin diacríticos | Spec: comparación insensible a acentos |
| Números en `float64` | Decimal exacto con precisión | Spec: rango implícito según precisión |
| `dateTime` con segundos = un punto | Intervalo de su precisión (1 s, o 1 ms con fracción) | Spec: los valores tienen precisión implícita (decisión 2, §9) |
| `hh:mm` sin segundos en el recurso: no se indexa | Se indexa con precisión de minuto | FHIR permite `hh:mm` en `instant`/`time` solo con segundos; queda como advertencia si es inválido |
| Fecha inválida: solo `slog.Warn` | Advertencia en `Result.Warnings` | R8 |
| ContactPoint indexa `system="phone"` como sistema de token | Solo `value`, sin sistema (decisión del 18-10-2026, plan 001) | Spec R4 §3.1.1.4.10: el token de ContactPoint es `ContactPoint.value`, con la columna de sistema vacía. La fila anterior de este documento afirmaba lo contrario y estaba equivocada |
| `Coding` solo con `display` (sin `system` ni `code`): no produce nada | Token sin clave con `Display` (plan 001f, clase A) | Spec R4 §3.1.1.4.10: `:text` busca en `Coding.display` |
| `Identifier` solo con `type.text` (sin `system` ni `value`): no produce nada | Token sin clave con `Text` (plan 001f) | Spec R4 §3.1.1.4.10: `:text` busca en `Identifier.type.text` |
| `Coding` sin `system` ni `code` (p. ej. solo `version`): token vacío `\|` | Nada: no hay valor que buscar (plan 001f, clase C) | Un token vacío no coincide con ninguna búsqueda de la §3.1.1.4.10 y ocupa una fila |
| `urn:uuid:` con `Reference.type`: tipo e id vacíos | Clase `urn`, con `Type` desde `Reference.type` (plan 001f, clase B) | references.html §2.3.0.1: `Reference.type` da el tipo cuando el texto no lo trae |
| `CodeableReference.reference` (R4B, un objeto `Reference`): se descarta, porque `extractReference` espera un texto | Referencia del objeto (plan 001f, clase D) | Bug: la expresión lo devuelve (evaluación directa de `fhirpath`) |
| Token sobre `Quantity` (`MedicinalProductDefinition-characteristic`, R4B y R5): `system\|code` de la cantidad | En `Unsupported`, con su `ValueType` (plan 001f, clase E) | La §3.1.1.4.10 no define token sobre `Quantity`; se reporta a HL7 en lugar de inventar la semántica |
| Period sin un límite: centinelas (año 1000 y 9999-12-31) | `OpenStart` u `OpenEnd`, sin centinelas (plan 002, ADR-008) | Spec R4 §3.1.1.4.7: el límite que falta es menor (o mayor) que cualquier fecha; los centinelas son esquema de almacenamiento |
| Intervalo cerrado, con `end = siguiente - 1 ns` | Semiabierto `[Start, End)` (plan 002, ADR-008) | §4: una sola representación, sin el nanosegundo restado |
| Timing: no produce nada, sin aviso | Sus límites externos, o una advertencia si no los tiene (plan 002, ADR-008) | Spec R4 §3.1.1.4.7: «only the outer limits matter» |
| `string` que se puede leer como fecha (`Immunization.occurrenceString`, R4 y R4B): se indexa | En `Unsupported`, con su `ValueType` (plan 002, ADR-008) | La §3.1.1.4.7 no define `date` sobre `string` («daily» es texto libre) |
| Period invertido por menos del ancho (`10:30:00.500` a `10:30:00`): no produce nada | El intervalo `[10:30:00.500, 10:30:01)` (plan 002b, clase C5) | Spec R4 §3.1.1.4.7: cada límite vale el intervalo de su precisión; expandidos, el Period no está invertido |
| Period con un límite sin zona y el otro con offset: el límite sin zona se lee en UTC | En el offset del otro límite (plan 002b, clase C6; ADR-008) | El offset escrito es la mejor evidencia de la zona del dato |

**Otras diferencias conocidas con `server`** (las clases del diferencial retirado que no son una fila de la tabla).

- **`server` pierde valores que su `fhirpath` devuelve.** Cuando la expresión es una unión (`a | b`), el `Extractor` no escribe filas de algunos resultados (fechas, number, quantity y los elementos string de un HumanName o Address), y escribe otros más veces de las que `fhirpath` los devuelve. Es un defecto del `Extractor`, no de la expresión: searchindex indexa cada resultado una vez (plan 004 §7.12).
- **`fhirpath` de `server` evalúa sin modelo.** Sin modelo, un valor de fecha llega tipado como `Date` y el `Extractor` lo descarta. Con el modelo de la versión (§5), el tipo es el correcto.
- **`resolve()`.** `server` toma `_history` como el tipo de `Patient/1/_history/2`, y `where(resolve() is X)` deja fuera la referencia con versión. Es la fila del `_history` de la tabla.
- **Otra definición del parámetro.** `server` carga también `hl7.fhir.uv.extensions`, que trae otra expresión para algunos parámetros (por ejemplo `patient-extensions-Patient-mothersMaidenName`). La diferencia viene de la definición, no del `Extractor`. En R4, el package núcleo trae para `mothersMaidenName` una URL de extensión equivocada (plan 001).
- **El id de un parámetro `_in` de R5.** `server` lo indexa como una referencia vacía; searchindex lo reporta en `Unsupported` (plan 001 §2.2).
- **Range con límites en unidades distintas.** No hay unidad común, así que searchindex no forma una entrada (datatypes.html, Range); `server` indexa un valor 0.
- **Quantity: la forma canónica.** Se compara aparte de la clave: `server` la calcula por `float64` y searchindex es exacto (plan 003, D1). Una unidad sin conversión racional, como `dB`, no tiene forma canónica en searchindex.
- **Un token con `Quantity`**, y Count, Distance y Ratio como quantity: están en la tabla.
- **Composites.** `server` no guarda filas de un composite: resuelve el parámetro en la consulta con un JOIN de las filas de los parámetros de sus componentes, así que el diferencial retirado no los comparaba. Ese JOIN lee las filas de la definición del componente e ignora `component.expression`; junta valores que ningún elemento tiene a la vez, y a veces no encuentra el grupo de una tupla que sí existe (plan 004 §1.1). Un componente sin resolver lo salta, y uno `special` lo junta contra `sp_token`, donde no hay filas. searchindex forma las tuplas por elemento y reporta en `Unsupported` lo que no resuelve.
- **ContactPoint, display y type.text.** `server` guardaba en `Text` el `CodeableConcept.text` y el `Coding.display` juntos; searchindex los separa (`Text` y `Display`).

## 8. Migración en server

1. Adaptador `fhircontext` → `searchindex.Definitions` (incluido `SearchParameterByURL` sobre `ResolveCompositeComponents`), con el modelo de la versión cargada.
2. Hashes en un paquete compartido de `server` (`internal/storage/indexhash`), usado por los escritores y los lectores de SQL, SQLite y MongoDB. **Escritura y lectura tienen que calcular los hashes igual**: si no, las búsquedas devuelven vacío sin error.
3. Combos en `internal/storage/combo`, calculados desde el `Index`.
4. Cada adaptador traduce el `Index` a su formato: filas `sp_*` (SQL, SQLite), `_idx` embebido (MongoDB) y columnas tipadas (adaptador PostgreSQL nativo).
5. **Verificación** en una rama: la librería sobre Synthea más casos borde, en R4, R4B y R5, con los oráculos del repo. Todo cambio de comportamiento respecto del `Extractor` viejo debe estar en §7.
6. Eliminar `internal/storage/index/extractor.go` cuando la suite e2e (`E2E_BACKEND`) esté verde en los 5 motores y los tests de acuerdo de combos (`sql/combo_hash_agreement_test.go`, `mongodb/combo_agreement_test.go`) pasen.

**Asimetrías actuales que no hay que «arreglar» por accidente:** MongoDB no canonicaliza UCUM, no guarda `Precision` ni `Unit` y usa solo la primera coordenada. Si se igualan, que sea una decisión explícita.

## 9. Decisiones (aprobadas el 18 de octubre de 2026)

| # | Decisión | Detalle |
| --- | --- | --- |
| 1 | **Corregir** los comportamientos de §7 | Al migrar `server`, primero los bugs puros (solo cambia la escritura), después cada cambio de semántica en su propio paso, cambiando escritura y búsqueda juntas (SQL y MongoDB) con la suite e2e verde. La prueba diferencial lista cada diferencia esperada; cualquier otra es un bug |
| 2 | **`dateTime` como intervalo** de su precisión | Una sola representación `[Start, End)` + precisión para todas las fechas; los *query builders* de fechas se ajustan al migrar |
| 3 | **`github.com/shopspring/decimal`** | El mismo que usa `fhirpath`; conserva la escala que exige la búsqueda numérica. En PostgreSQL, `numeric` |
| 4 | **Hashes en `server`** (`internal/storage/indexhash`) | Compartidos por escritura y lectura de SQL, SQLite y MongoDB; la librería no calcula hashes |

## 10. Plan

| Fase | Contenido | Criterio de salida |
| --- | --- | --- |
| 1 | Este diseño | Aprobado |
| 2 | Librería: `Definitions`, extracción por tipo, subpaquetes; tests portados del `Extractor` (los 67 se clasificaron como portables, portables con definiciones o propios de `server`) más tests nuevos en R4, R4B y R5 | `go test` verde en las tres versiones; cobertura por tipo de parámetro y de elemento |
| 3 | `paitodb`: esquema PostgreSQL nativo sobre la librería; competencia con workload independiente (searchConfig del benchmark más un generador aleatorio) contra B, Aidbox y Medplum, por HTTP de punta a punta | Resultados con oráculo genérico |
| 4 | `server`: migración del §8 en una rama | e2e verde en los 5 motores; cambios de comportamiento en §7 |

## 11. Riesgos

- **Perder comportamientos sutiles** del `Extractor` (DST, Period, referencia lógica, `:of-type`). Se mitiga portando sus tests y con los oráculos de la especificación.
- **Cambios de semántica que rompen la búsqueda en silencio** si escritura y lectura no cambian juntas (normalización de strings, hashes, fechas). Se mitiga cambiando escritor y *query builder* en el mismo paso, con la suite e2e como red.
- **Dependencia del modelo:** `gofhir/models` aporta tipos pero no cardinalidad ni `SearchParameter`; ambos vienen de `Definitions`. Una definición sin cardinalidad correcta rompe la correlación de composites.
- **Rendimiento:** extraer todos los parámetros de todos los tipos con el modelo puede ser más lento que la heurística actual. Hay que medirlo con benchmarks desde la fase 2.
