# 003 — `number` y `quantity`

**Estado:** cerrado (25-10-2026), en su commit local. El review convergió en la ronda 4, que el usuario autorizó tras el tope de 3 rondas (§7). El usuario aprobó el plan el 24-10-2026, con D1 a D3 (§4), y eligió este incremento ese mismo día; carta §6, tajada 0: «003 number y quantity».

## 1. Revisión previa

### 1.1 Cómo lo resuelve `server` (35459972, `internal/storage/index/extractor.go:1158-1214`)

- **`extractNumber`:** `integer` y `decimal` como `float64` (`Decimal.Value().Float64()`). Otro tipo, como Range, no da nada y no avisa.
- **`extractQuantity`:**
  - Sobre un objeto, lee `value`, `system`, `code` y `unit`. Sin `value` indexa **0** (DESIGN §7: un 0 inventado coincide con `eq0`).
  - No mira el tipo: un Range o un SampledData pasan por la misma rama y dan 0. Money no tiene `system` ni `code`, sino `currency`.
  - Ignora `comparator`: `<5` se indexa como 5.
  - Sobre un `types.Quantity` de FHIRPath, supone UCUM.
- **Canonicalización** (`internal/terminology/ucum/ucum.go`, sobre `gofhir/ucum/v4` v4.2.0): solo para UCUM con código.
  - Rechaza un código cuya conversión no conserva el orden, con una sonda de dos puntos y caché. El ejemplo es `[pH]`, cuya conversión invierte el orden.
  - Es opcional: sin canonicalizador, `value_normalized` es el valor y el código canónico queda vacío.
  - Todo en `float64`; la búsqueda compensa la deriva con una tolerancia relativa de 1e-9 (`search_builder_quantity.go`).
- **Tests:** `TestExtractor_QuantityCanonicalization` (5,4 mg → 0,0054 g), `…NoCanonicalizer` y, en `ucum_test.go`, el orden: Cel y [degF] sí, [pH] no, y dB, B y Np sí.

### 1.2 HAPI (hapifhir/hapi-fhir `2970ec42`, `BaseSearchParamExtractor.java`)

- **number:** Duration, Quantity, `integer`, `positiveInt`, `unsignedInt`, `decimal` y Range. Un Range indexa `low` y `high` como dos filas.
  - Se guarda en `BigDecimal` con `precision 19, scale 2`; la igualdad compara `doubleValue()`.
  - Una Duration en UCUM se pasa a días con JScience, no con UCUM.
- **quantity:** Quantity (y sus perfiles, por el tipo raíz), Money y Range (`low` y `high` como filas).
  - Sin `value`, no hay fila. Ignora `comparator`.
  - Money usa el sistema `urn:iso:std:iso:4217` y la moneda como código, escritos en el código.
  - SampledData nunca se indexa.
  - El valor se guarda como `Double`.
- **UCUM:** opcional y apagado por defecto (`NORMALIZED_QUANTITY_SEARCH_NOT_SUPPORTED`).
  - Usa `UcumEssenceService` con `Decimal` y su precisión.
  - Cel y [degF] están escritos a mano con constantes float.
  - El resultado se guarda como `double`.

### 1.3 `gofhir/ucum` (v4.3.0, `629a874`; UCUM 2.2, 2024-06-17)

- `Service.Canonical(float64, code)`. `ExactService` agrega `CanonicalRat(*big.Rat, code)`, exacto, y `fhir.Comparator.CanonicalKey(Quantity)`.
- Ninguna función canónica conserva las cifras significativas ni la escala; `RatPair` es exacto, pero no las lleva.
- Las escalas no racionales (`[pH]` y los logaritmos) solo tienen la ruta float: `CanonicalRat` da `ErrNotRational`.
- Pasa la suite funcional de Ucum-java (`UcumFunctionalTests.xml`).
- **Defecto confirmado (24-10-2026):** `CanonicalKey` ignora `Exact`, aunque su documentación dice «Exact overrides Value when non-nil, and is used exactly as given». Lo convierte a `float64` antes de canonicalizar (`fhir/quantity.go:281`). Medido: `Exact` = 0,07 en mg/dL da 0,7000000000000001; `CanonicalRat` da 7/10. Publicado como gofhir/ucum#54 (anexo A).

### 1.4 Qué alcanzan las expresiones (medido el 24-10-2026, ejemplos oficiales y generados)

- **Parámetros:** 34 en R4, 34 en R4B y 19 en R5, sin repetir URL. Todos los tipos declarados aparecen en los datos.
- **number:**
  - R4 y R4B: `decimal`, `integer` y **Range**. `RiskAssessment-probability` no filtra el tipo y alcanza un Range.
  - R5: `decimal` y `unsignedInt`; `RiskAssessment-probability` filtra con `ofType(decimal)`.
- **quantity:** Quantity, Age, Duration, **Money**, **Range** y **SampledData** en las tres versiones.
- **Conteo:** solo los valores que alcanzan los parámetros `number` y `quantity`.
- **Expresiones vacías:** `patient-extensions-Patient-age` (R4, R4B) y `MedicationKnowledge-packaging-cost` (R5).
- **Campos:**
  - Solo Range y SampledData llegan sin `value`.
  - `comparator`: 3 o 4 valores en los ejemplos, y entre 60 % y 70 % de las cantidades generadas; R5 genera `ad`.
  - UCUM: 72 a 77 cantidades en los ejemplos, ninguna en los generados (`gen` usa sistemas sintéticos).
- **Costo de la sonda:** 6,6 s y 577 MB de RSS, las tres versiones.

### 1.5 Especificación (descargada el 24-10-2026; R4 y R4B son idénticas byte a byte en estas secciones)

Secciones: R4 y R4B, prefijos §3.1.1.4.5, number §3.1.1.4.6, quantity §3.1.1.4.11 y tabla cruzada §3.1.1.9; R5, §3.2.1.5.6, §3.2.1.5.9, §3.2.1.5.10 y §3.2.1.11.

- **Tabla cruzada (qué tipo admite cada tipo de parámetro):**
  - `number`: `decimal` Y en las tres versiones. `integer` Y en R4 y R4B, pero **N en R5**. `positiveInt` y `unsignedInt`: «Not used in search (but see integer)». **Range es N para `number`.**
  - `quantity`: Y para Quantity, Age, Duration, Money y Range. «Not used in search» para Count, Distance, SampledData y Ratio.
  - **Inconsistencia de R5:** `integer` tiene N y `unsignedInt` remite a `integer`, pero ResearchStudy `recruitment-actual` y `recruitment-target` son `number` sobre `unsignedInt`. Se reporta como observación a HL7 (principio 10.4).
- **Precisión (number y prefijos, las tres):** «the number 2.0 has an implicit range of 1.95 to 2.05». «100 and 1.00e2 both have the same number of significant digits - three». Con un `integer` y sin exponente ni decimales distintos de cero en la búsqueda, «searching is based on exact matches».
  - La prosa solo define el rango implícito del **valor de búsqueda**, no el del recurso.
  - R5 corrige `1e2`: R4 dice «[95 ... 105)» y R5 «[50 ... 150)».
- **decimal (datatypes, las tres):** «0.010 is regarded as different to 0.01, and the original precision should be preserved».
- **Quantity (datatypes, las tres):** «If no comparator is specified, the value is a point value (i.e. '='). The comparator element can never be ignored». «If a UCUM unit is provided in the code, then a canonical value can be generated for purposes of comparison». qty-3: «If a code for the unit is present, the system SHALL also be present».
- **Range:** «If the target value is a Range, a Period, or a Timing, then the target is explicitly a range» (prefijos). «The low and the high values are inclusive and are assumed to have arbitrarily high precision». «If the low or high elements are missing, the meaning is that the low or high boundaries are not known».
- **Unidades (quantity):** con sistema y código, «a precise (and potentially canonical) match is desired». La conversión a unidades canónicas es **opcional**: «may choose to perform a search based on canonical units [...] based on the semantics defined in UCUM». No hay SHALL ni SHOULD de normalizar.
- **Sin regla:** qué indexar de una cantidad sin `value`.

### 1.6 Decisiones de la revisión previa

| Pieza | Decisión | Por qué |
| --- | --- | --- |
| `float64` de `server` y HAPI | **Descartar** | La especificación pide conservar la precisión. `fhirpath` la conserva: medido, `1.00` da exponente −2, `1e2` exponente 2 y `0.010` exponente −3, en las tres versiones. `decimal.Decimal` ya es la decisión 3 del DESIGN |
| 0 para una cantidad sin `value` (`server`) | **Descartar** | DESIGN §7. Sin entrada y con advertencia, como HAPI |
| Range y SampledData leídos como cantidad (`server`) | **Descartar** | Un Range es un intervalo. SampledData se indexa por sus límites (D3, §4) |
| Range como dos filas, `low` y `high` (HAPI) | **Descartar** | La especificación dice que un Range es un rango: con dos puntos, `?x=5` no encuentra el Range [1, 10]. Se indexa como un intervalo |
| `comparator` ignorado (`server` y HAPI) | **Descartar** | «The comparator element can never be ignored». Se indexa |
| Money con sistema escrito en el código (HAPI) | **Mejorar** | El sistema sale del binding requerido de `Money.currency`, que expone `Definitions` (D2, §4) |
| Canonicalización opcional y solo para UCUM con código (`server` y HAPI) | **Tomar** | La especificación la deja opcional; `Config.Quantities` ya la prevé en el DESIGN |
| Sonda de orden de `server` (dos puntos y caché) | **Mejorar** | Con la ruta exacta (`CanonicalRat`), una conversión afín de factor positivo conserva el orden por construcción, y un test lo comprueba sobre `ucum-common`. Las escalas no racionales (`[pH]`, logaritmos) no tienen ruta exacta y quedan sin forma canónica |
| Tolerancia de 1e-9 para la deriva (`server`) | **Descartar** | Con valores exactos no hay deriva que tolerar |
| Tests de `server` (5,4 mg → 0,0054 g; Cel; [pH]) | **Tomar** como casos de la especificación de UCUM, con valores exactos | |

## 2. Plan

### 2.1 Alcance (ajustado tras la ronda adversarial, §3, y las decisiones del usuario, §4)

- **`number`** (search §3.1.1.4.6, R5 §3.2.1.5.9): `Number{Value decimal.Decimal; Integer bool}`.
  - Se acepta un valor cuyo tipo, según el modelo, es `decimal`, o `integer` o un derivado (`positiveInt`, `unsignedInt`). Los derivados salen de `baseDefinition` en el package. El tipo se toma del elemento, porque `fhirpath` tipa `100` como Integer aunque el elemento sea `decimal` (F-B1).
  - `Value` conserva la escala. `Integer` indica que el valor viene de un integer, que la búsqueda compara exacto (C1).
  - Van a `Unsupported` con su `ValueType` (tabla cruzada, C4 y C8): Range, como el de `RiskAssessment-probability` en R4 y R4B, e `integer64` de R5.
- **`quantity`** (§3.1.1.4.11, R5 §3.2.1.5.10): `Quantity{Value; Comparator; System, Code, Unit; Canonical *CanonicalQuantity; Low, High *Quantity; Range bool}`.
  - **Quantity y sus derivados** (Age, Duration, perfiles; por `baseDefinition`):
    - el valor con su escala;
    - el comparador tal como viene: «can never be ignored», y lo interpreta la búsqueda;
    - sistema, código y unidad.
    - Sin `value`: sin entrada y con advertencia. Solo `unit`, sin `code`: sin forma canónica (F-B2).
  - **Exclusiones primero** (C4): Count, Distance y Ratio van a `Unsupported` aunque deriven de Quantity. Las escribe la ADR-001, con su precedencia sobre la herencia.
  - **Money:** `Value` y `Code` = `currency`. `System` = el sistema del binding requerido de `Money.currency`, que da `Definitions`, extendido para eso (D2). Sin `currency`: `Code` y `System` vacíos (F-B3).
  - **Range** (C6): una entrada con `Range` verdadero y `Low` y `High` como cantidades, sin comparador y sin precisión implícita, inclusivos. Un límite ausente queda abierto. Con un límite presente sin `value`, o sin ningún límite, hay advertencia. Si los límites tienen unidades distintas (rng-2), también. Cada límite lleva su forma canónica cuando la tiene.
  - **SampledData** (D3, F-H2): un Range con el mínimo y el máximo de `data` × `factor` + `origin.value`, en la unidad de `origin`, sin los valores E, U y L. Donde el tipo define `codeMap` (R5: «decimal values or codes»), un código tampoco es un valor; R4 y R4B solo admiten decimales (ronda 1 del review). Sin `data` legible, advertencia; sin `origin.value`, otra. Se redacta una observación a HL7 por la contradicción con la tabla cruzada.
- **Forma canónica UCUM** (opcional: `Config.Quantities`, subpaquete `ucum`; D1):
  - Solo con `System` = UCUM y código. La URL de UCUM sale de `%ucum`, que fija FHIRPath (C5).
  - Exacta, con `CanonicalRat`. No se usa `CanonicalKey`, por gofhir/ucum#54.
  - `CanonicalQuantity{Value decimal.Decimal; Code string; Exact bool}`: el centro, redondeado *half-even* a N cifras significativas, con `Exact` si no hubo redondeo.
  - El subpaquete exporta la función que convierte los límites de un rango a la unidad canónica, con el mismo redondeo, para la búsqueda.
  - N se fija con un test de ida y vuelta: sobre cada unidad de `ucum-common` × {1, 7, 0.07, 98.6}, la cantidad indexada tiene que cumplir su propio `eq` con esas funciones.
  - Una unidad sin ruta exacta (`ErrNotRational`: `[pH]`, logaritmos) queda sin forma canónica.
  - Un exponente fuera del tope (C7) también queda sin forma canónica, con advertencia.
- **`Definitions`** (D2): un método nuevo que da el sistema del binding requerido de un elemento, resuelto desde su ValueSet (`compose.include` con un solo sistema, o nada). Se regeneran `definitions/data` (`make gendefs`) y su test de identidad con los packages.
- **Diferencial con `server`:** `compareParam` compara también `number` y `quantity`, con clases con prueba desde raw:
  - el 0 inventado;
  - el comparador ignorado;
  - la escala (`float64` frente al decimal);
  - Range y SampledData como cantidad;
  - Money sin sistema.
  - `serverdump` conecta el canonicalizador de `server` (`SetQuantityCanonicalizer` con `ucum.NewUCUMService(nil)`, sin modificar `server`; C8b) y serializa los campos canónicos. Dos clases más: la deriva de `float64` frente al valor exacto, con una tolerancia relativa escrita en el test, y «`server` canonicaliza y `searchindex` no», como `dB`.
- **Fuera:** `composite` y `special` (004), la capa de búsqueda (prefijos, `:missing`) y la migración de `server`.

### 2.1.1 Contrato (paso 5, 24-10-2026)

```go
// index.go
type Index struct { /* ... */ Numbers map[string][]Number; Quantities map[string][]Quantity }

type Number struct {
    Value   decimal.Decimal // con la escala del texto
    Integer bool            // integer o derivado: la búsqueda compara exacto (§3.1.1.4.6)
}

type Quantity struct {
    Value              decimal.Decimal    // con su escala; cero en un Range
    Comparator         string             // tal como viene; vacío en un Range
    System, Code, Unit string             // en un Range, los de sus límites
    Canonical          *CanonicalQuantity // nil si no hay canonicalizador o no aplica
    Range              bool               // Range o límites de un SampledData
    Low, High          *Quantity          // solo en un Range; nil: límite abierto
}

type CanonicalQuantity struct {
    Value decimal.Decimal // el centro, redondeado half-even a ucum.Digits cifras
    Code  string
    Exact bool            // sin redondeo
}

// extractor.go
type QuantityCanonicalizer interface {
    Canonical(value decimal.Decimal, code string) (CanonicalQuantity, bool)
}
// Config.Quantities QuantityCanonicalizer (opcional)

// definitions.go: Definitions agrega
BindingSystem(path string) (system string, ok bool) // el único sistema completo del ValueSet del binding requerido
```

- **Subpaquete `ucum`:** `New() (*Canonicalizer, error)`, `Digits`, `(*Canonicalizer).Canonical` y `(*Canonicalizer).Bounds(lo, hi decimal.Decimal, code string) (clo, chi decimal.Decimal, ccode string, ok bool)`. `Bounds` redondea hacia afuera, para que la búsqueda convierta los límites del rango implícito.
- **Las advertencias**, en inglés y parte del contrato:
  - «quantity without value»;
  - «Range without low or high value»;
  - «Range bound without value»;
  - «Range bounds with different units»;
  - «SampledData without readable data»;
  - «SampledData origin without value» (ronda 1 del review);
  - «quantity value is not a decimal».
- **El tope de exponente (C7) ya lo pone fhirpath:** `types.DecimalDigits` = 1000 cifras a cada lado del punto. Un decimal fuera de esa cota se lee como ausente: fhirpath no da error ni valor. Medido el 24-10-2026: `1e1000` y `1e-1001` no tienen `value`, y `1e999` sí.
  - **No hay tope propio:** la conversión exacta nunca recibe un valor de más de 1000 cifras.
  - **La especificación no acota el exponente:** R4 y R4B no lo limitan, y R5 admite hasta 9 dígitos.
  - **Queda como pérdida conocida**, con su test (`TestQuantityCanonical`): esa cantidad no tiene entrada y advierte «quantity without value».
  - **Para el usuario:** puede ser un issue de fhirpath (anexo B). La especificación de FHIRPath pide vacío ante el desborde de una *operación*, pero leer un decimal válido de FHIR no es una operación.
- **Las especiales no afines:** son las 18 unidades especiales de `ucum-essence.xml` cuya función no es afín. Afines solo son Cel, degF y degRe. Ninguna tiene forma canónica (`TestNonAffineSpecialUnitsHaveNoCanonical`). Los «13 códigos» de §2.2 son los de `ucum-common` sin forma canónica, que cuenta `TestCanonicalRoundTrip`.

### 2.2 Criterio de salida

1. **Oráculo:** coincide con `Extract` en number y quantity sobre los ejemplos oficiales y los generados, en las tres versiones.
2. **Unidades:** sustitución de valores y unidades. Las unidades salen del ValueSet `ucum-common` del package; con eso los generados ejercitan UCUM, que hoy no aparece en ellos. Coincide con el oráculo.
3. **Diferencial:** `make check-server-diff` no deja diferencias `number` ni `quantity` sin explicar, y el dorado de clases está al día.
4. **Forma canónica:** coincide con tres oráculos (C3).
   - Las unidades atómicas y con prefijo, por la cadena `<value>` de `ucum-essence.xml`.
   - La multiplicatividad en las compuestas.
   - Las conversiones de `UcumFunctionalTests.xml`.
   
   Además, los offsets de temperatura como casos de la prosa de UCUM, los 13 códigos no racionales sin forma canónica y la ida y vuelta de D1 sobre todo `ucum-common`.
5. **Mutaciones:** todas detectadas. `make check` y `make evidence` en verde. La ADR-001 tiene sus filas nuevas con su test.

### 2.3 Tests y fuentes

- **Casos a mano** con la sección citada:
  - los ejemplos de la prosa: 2.0, 100, 1.00e2, 5.40e-3, y 0.010 frente a 0.01;
  - un integer, un unsignedInt de R5, `100` en un `decimal` e `integer64`;
  - Count, Distance y un perfil derivado de ellos;
  - Range abierto por cada lado, con un límite sin `value` y con unidades distintas;
  - SampledData con E, U y L, y sin `data`;
  - Money, con `currency` y sin ella;
  - Age y Duration;
  - el comparador (`<`, y `ad` en R5);
  - una cantidad sin `value`, y otra con solo `unit`;
  - un exponente fuera del tope.
- **UCUM:**
  - los casos de `server` con valores exactos: 5,4 mg; 37 Cel; [degF]; [pH] sin forma canónica; dB;
  - los tres oráculos del criterio 4;
  - la ida y vuelta de D1.
- **Datos:** ejemplos oficiales, generados, Synthea, si trae cantidades, y la sustitución.
- **Metamórficos:**
  - las claves reordenadas y una extensión desconocida no cambian nada;
  - `1000 mg` y `1 g` tienen el mismo canónico;
  - `1.0` y `1.00` tienen el mismo valor y distinta escala;
  - las tres versiones coinciden donde la expresión es la misma.
- **Fuzzing:** valores numéricos del JSON, que no den pánico ni pierdan la escala.
- **Mutaciones:** el comparador perdido, la escala perdida, un 0 por un valor ausente, Range como dos puntos, un derivado de integer que no se acepta, Money sin sistema, la ruta float en la forma canónica, `[pH]` canonicalizado, cada clase del diferencial sin su prueba y el oráculo del XML.

### 2.4 Excepciones a la regla 5 (ADR-001)

Las filas nuevas de la ADR-001, cada una con su sección y su test:
- `number`: `decimal`, e `integer` con sus derivados;
- `quantity`: Quantity con sus derivados, Money (el sistema sale del binding) y Range.

El texto de UCUM (`http://unitsofmeasure.org`) sale del package: el sistema que exigen Age, Duration o el binding de las unidades. Si no hay una fuente, se escribe una ADR.

### 2.5 Dependencias nuevas

- **`github.com/gofhir/ucum/v4` v4.3.0**, solo en el subpaquete `ucum`, que el núcleo de la librería no importa. Es la librería UCUM de la plataforma: pasa la suite de Ucum-java y no tiene dependencias propias. El DESIGN (R5 y §4) ya la prevé.
- `shopspring/decimal` ya está, como dependencia de `fhirpath`.

### 2.6 Riesgos

- **El canónico de 34 cifras (D1):** si la ronda adversarial muestra que no alcanza, se reabre.
- **Las cantidades UCUM:** los generados no traen ninguna; la sustitución depende del ValueSet `ucum-common`.
- **`serverdump`:** tiene que conectar el canonicalizador de `server` para comparar la forma canónica. Si no se puede sin modificar `server`, esa comparación sale del alcance y queda escrito.

## 3. Ronda adversarial del plan (24-10-2026)

Codex (`codex:codex-rescue`, con escritura en una copia) y Fable, en paralelo y sin mi razonamiento. Recibieron el plan, la carta, el DESIGN, la ADR-001 y el texto de la especificación. Las sondas de los revisores están en sus copias; las cifras se vuelven a medir en el paso 7.

| # | Hallazgo | Sev. | Resolución |
| --- | --- | --- | --- |
| C1 | `Number{Value}` no distingue un integer de un decimal, y la búsqueda los trata distinto: con un integer y sin exponente, «searching is based on exact matches» | A | **Aceptado:** `Number` lleva `Integer bool`, verdadero si el tipo del valor es `integer` o deriva de él |
| C2 / F-H1 | D1 no es sólido. Con (a), `1000 mg` y `1 g` dan intervalos distintos, contra el propio test metamórfico, y la igualdad exige redondear igual en la búsqueda. Los canónicos que no terminan son la regla: 342 de 1357 códigos de `ucum-common` en R4 y 283 de 840 en R5 (Fable), entre ellos `/min`, `mL/min` y `[degF]`. Siete que terminan necesitan más de 34 cifras (hasta 69, `[cml_i]`). `NewFromBigRat` toma decimales, no cifras significativas | A | **Aceptado; D1 se reformula** y pasa a decisión del usuario (§4). Propuesta: `Canonical{Value, Code, Exact}`, con el centro redondeado *half-even* a N cifras significativas y `Exact` verdadero si no hubo redondeo. `Value` conserva la escala, para que la búsqueda derive el rango implícito. El subpaquete `ucum` exporta la función de conversión de límites, como `datebounds` en el 002. Un test de ida y vuelta, sobre cada unidad de `ucum-common` × {1, 7, 0.07, 98.6}, exige que la cantidad indexada cumpla su propio `eq` con esas funciones. N se fija con esa medición |
| C3 / F-M5 | El oráculo desde el XML no puede cumplir el criterio. Los offsets de temperatura vienen de la prosa (`internal/special`), el contexto cambia el offset (`Cel/m` da `1 K.m-1`) y las unidades compuestas exigen un segundo parser | A | **Aceptado:** se reemplaza por tres oráculos. (1) Las unidades atómicas y con prefijo, siguiendo la cadena `<value>` del XML. (2) Metamórficos de multiplicatividad: `canon(a/b) = canon(a)/canon(b)`, y un prefijo vale 10^k. (3) Las conversiones de `UcumFunctionalTests.xml`, la suite de la implementación de referencia (carta §10). Además, los offsets como casos de la prosa de UCUM y los 13 códigos no racionales con `ErrNotRational` |
| C4 | Count y Distance derivan de Quantity, y el plan los acepta por `baseDefinition` y a la vez los excluye; la precedencia no está escrita | M | **Aceptado:** la ADR-001 escribe primero las exclusiones de la tabla cruzada (Count, Distance, Ratio y, en `number`, Range), con su precedencia sobre la herencia. Tests con los dos tipos y con un perfil derivado de ellos |
| C5 / F-M1 | No existe en producción la fuente de la regla 5 para el sistema de Money y la URL de UCUM. `Definitions` no expone bindings ni ValueSets; «como ContactPoint en el 001f» se refiere a un test, no a `Extract` | M | **Aceptado.** La URL de UCUM sale de `%ucum`: FHIRPath la fija, `fhirpath` la resuelve (`eval/evaluator.go:269`, verificado) y las constraints de Age y Duration la usan. El sistema de Money pasa a decisión del usuario (D2, §4): extender `Definitions` con el sistema del binding, o una ADR con el literal y un test contra el package |
| C6 / F-M2 | A Range le falta un contrato preciso: rng-2 exige la misma unidad en los dos límites, un límite presente sin `value` no es un límite ausente, y no tiene forma canónica | M | **Aceptado:** una entrada con `System` y `Code` únicos, y una advertencia si los límites no coinciden. Un límite sin `value` da advertencia; un límite ausente queda abierto. Sin precisión implícita. Cada límite lleva su forma canónica cuando la tiene. En los ejemplos hay 21 (R4) y 24 (R5) Ranges con un solo límite, y ninguno con unidades distintas (Fable) |
| C7 / F-B1 | Al fuzzing le falta una política de límites: un exponente compacto puede pedir una asignación desproporcionada al convertirlo a racional | M | **Aceptado:** un tope de exponente antes de la conversión exacta. Fuera del tope, sin forma canónica y con advertencia. Fuzzing de `1E2`, `-0`, `1e400` y un valor como string |
| C8 / F-M3 | `integer64` de R5 deriva de `PrimitiveType`, no de `integer`; va como string y no está en la tabla cruzada | M | **Aceptado:** una fila explícita en la ADR-001. Va a `Unsupported` hasta que la tabla cruzada lo admita, con su test. Ningún parámetro del núcleo lo alcanza |
| F-H2 | SampledData tiene una regla que el plan negaba. Las descripciones de `value-quantity` (y `component-` y `combo-`) dicen «just search on the bounds of the values in sampled data» en las tres versiones (verificado en el package) | A | **Aceptado; pasa a decisión del usuario** (D3, §4): indexar los límites, o `Unsupported` con una ADR que cite los dos textos y una observación a HL7 |
| C8b / F-M4 | El diferencial de la forma canónica es factible sin modificar `server`: `SetQuantityCanonicalizer` es pública y `ucum.NewUCUMService(nil)` funciona. Hacen falta clases: `server` usa v4.2.0 en `float64` y conserva `dB`, que la ruta exacta descarta | B / M | **Aceptado:** `serverdump` conecta el canonicalizador y serializa los campos canónicos. Clases nuevas: la deriva de `float64` frente al valor exacto, con una tolerancia relativa que se escribe en el plan, y «`server` canonicaliza y `searchindex` no» |
| F-B1 | `fhirpath` tipa `100` como Integer aunque el elemento sea `decimal` | B | **Aceptado:** el tipo se toma del modelo (`ObjectValue.Type()` del elemento), no del valor primitivo. Un test con `100` en un `decimal` |
| F-B2 | Los ejemplos traen 1198 cantidades con `unit` y sin `code` (R4). El comparador aparece 37 veces en R4 y 50 en R5, nunca `ad` | B | **Aceptado:** casos de solo `unit`, sin forma canónica. `gen` tiene que emitir `ad` en R5 |
| F-B3 | Money sin `currency` | B | **Aceptado:** `Code` y `System` vacíos, con su test |
| F-B4 | §1.4 cuenta 72 a 77 cantidades UCUM, y los ejemplos tienen 529 a 627 objetos con ese sistema | B | **Aceptado:** se aclara que §1.4 cuenta solo los valores que alcanzan los parámetros quantity |

## 4. Decisiones del usuario (24-10-2026: las tres recomendadas)

- **D1, la forma canónica:** el centro redondeado a N cifras, con `Exact`, y la función de límites exportada (recomendado); o guardar el racional exacto, numerador y denominador.
- **D2, el sistema de Money:** extender `Definitions` con el sistema del binding requerido (recomendado: regla 5; toca `gendefs` y su test de identidad), o una ADR con el literal y un test contra el package.
- **D3, SampledData:** indexar sus límites como un Range, con el mínimo y el máximo de `data` × `factor` + `origin`, saltando E, U y L (recomendado: lo dice el package), o `Unsupported` con una ADR y una observación a HL7.

## 5. Registro de la implementación (paso 6, 24-10-2026)

**Qué quedó:**
- `index.go`: `Number`, `Quantity` y `CanonicalQuantity`.
- `extractor.go`: `Config.Quantities` y `QuantityCanonicalizer`.
- `adr001.go`: las reglas `number` y `quantity`.
- `definitions`: `BindingSystem`, con 358, 373 y 587 sistemas por versión (gendefs). Los datos embebidos son idénticos a los de los packages (`TestEmbeddedMatchesPackages`).
- `ucum/`: el canonicalizador exacto.

**Tests:**
- `number_quantity_test.go`: los casos a mano, los metamórficos y `FuzzQuantityValue`.
- `ucum/ucum_test.go`: los tres oráculos del criterio 4, las 18 especiales no afines y la ida y vuelta de D1.
- `generated_quantity_test.go`: el oráculo sobre los generados, conectado a `TestGeneratedResources` mediante `oracleRun.check`, que se extrajo sin cambiar su lógica.
- `quantity_substitution_test.go`: el criterio 2.
- `diff_server_quantity_test.go` y su `_unit_test.go`: el criterio 3, con una clase por diferencia y prueba por valor. `serverdump` vuelca números y cantidades con el `UCUMService` de `server`.

**Hallazgos de la implementación:**
- **fhirpath acota los decimales a 1000 cifras** (§2.1.1, anexo B): reemplaza el tope propio de C7.
- **`SampledData.data` es texto:** no lo lee fhirpath, así que la regla le aplica la misma cota (`types.InDecimalRange`).
- **rng-2 habla del orden, no de las unidades.** La exigencia de unidades iguales es prosa de datatypes.html (Range), que el validador de HL7 no revisa. `gen` escribe unidades distintas en cada límite, y el oráculo espera la advertencia.
- **La primera versión de `compareNumeric` guardaba punteros** a elementos que `slices.Delete` corre y pone en cero. El canónico se comparaba entonces contra un valor vacío y pasaba. El contador de canónicos comparados lo destapó: 4 en lugar de 72. Se corrigió copiando los valores, y el contador queda en el log del diferencial.
- **El diferencial no tiene ninguna diferencia sin explicar.** Las clases que los datos no ejercitan las cubren los tests unitarios: la deriva, la unidad no racional, la cantidad sin valor, y Count y Distance.

## 6. Mutaciones de los oráculos (paso 7, 24-10-2026)

`scripts/mutations.py` tiene 35 mutaciones nuevas, de K1 a K35:
- **las reglas de la ADR-001:** el comparador, la escala, el 0 sin valor, Range como dos puntos, los derivados de integer, Money sin sistema, Count, las unidades de un Range y los códigos E, L y U de SampledData;
- **el canonicalizador:** el camino por `float64`, la conversión de lo no racional, los empates y los límites de `Bounds`;
- **el comparador del diferencial:** una mutación por clase, más el puntero dentro del slice borrado;
- **los oráculos:** el de los generados, el de `ucum-essence.xml` y `BindingSystem`.

El runner corre ahora también `./definitions` y `./ucum`.

**La primera corrida dejó ocho sin detectar, y se resolvieron así:**
- **K10, K31 y K34 no compilaban.** Las mutaciones se corrigieron.
- **K14 y K19: `Bounds` no tenía test.** Se agregó `TestBounds`, con un oráculo por propiedades:
  - el rango convertido contiene al exacto;
  - cada límite tiene a lo más `Digits` cifras;
  - un límite es el exacto cuando este cabe;
  - un rango invertido, `[pH]` o un código que no es UCUM no tienen límites.
- **K15: no había empates en la cifra 35.** Se agregaron tres casos a `TestCanonical`.
- **K32: `positiveInt` no se alcanza en los generados.** La mutación pasa a `unsignedInt`. `positiveInt` queda cubierto por `TestNumber`, que detecta K5.
- **K35: los datos embebidos no ven `packages.go`.** La detecta `TestEmbeddedMatchesPackages`, que entró en la lista de oráculos. `TestBindingSystem` también tiene ahora `Task.intent`, un binding required con dos sistemas en las tres versiones.

**K3, el 0 sin valor, la detectan solo los tests a mano** (`TestQuantity`, `TestQuantityCanonical`). Que el oráculo de los generados no la vea indica que ninguna cantidad sin `value` llega a un parámetro en los generados. Es una observación para `go-fhir-mutator`: falta la variante «cantidad sin valor».

El reporte sin caché está en `docs/evidence/` (`*-mutations.md`), y lo enlaza el cierre.

## 7. Code review

### Ronda 1 (24-10-2026, Codex y Fable)

Las mutaciones completas sin caché corrieron antes de la ronda, todas detectadas (`docs/evidence/2026-10-24-1653-mutations.md`). Cada hallazgo se verificó con un test que fallaba o con una mutación.

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex 1, Fable 1 | Media | En R5, un código en `SampledData.data` descartaba los valores | **Aceptado.** Donde el tipo define `codeMap` (el modelo, sin nombrar la versión), un código no es un valor. Casos en `TestQuantity` para R5 y R4/R4B. El oráculo de los generados y el diferencial reciben la regla de la versión de forma independiente. La sustitución pone un código en R5. Mutaciones K38, K43, K44 |
| 2 | Codex 3, Fable 2 | Media | `classQtyNoRational` se probaba con el propio canonicalizador, y aceptaba un canónico inventado de `server` | **Aceptado.** `noRationalProof` usa `gofhir/ucum` directamente: `CanonicalRat` da `ErrNotRational`, y el canónico de `server` se recalcula con el servicio `float64` que usa su `UCUMService`. `TestDiffNoRationalProof`. Mutaciones K36, K39, K40 |
| 3 | Codex 4 | Media | Un código canónico corrupto pasaba los oráculos | **Aceptado.** `TestCanonicalOfDefinitionsFollowsEssence` lee las 243 definiciones no especiales de la esencia con un lector propio de expresiones UCUM. El código canónico tiene que ser solo de unidades base, sin factor y con las mismas dimensiones. Mutaciones K37, K45 |
| 4 | Codex 2 | Media | Un `number` fuera de `DecimalDigits` se pierde sin advertencia | **Aceptado como pérdida conocida de fhirpath** (anexo B, gofhir/fhirpath#232). `TestNumber` la documenta. No se rodea |
| 5 | Fable 3 | Baja | Un límite de Range conserva un `comparator` que sqty-1 prohíbe | **Documentado:** el dato es inválido y el límite conserva lo que trae. Caso en `TestQuantity` |
| 6 | Fable 4 | Baja | `TestQuantitySubstitution` tardaba 15,7 s | **Aceptado.** `gen.TypeOf` solo se llama en las hojas `code` y `data`: 8,1 s y 695 MB de RSS. Las instancias generadas no se comparten entre tests, para no mantener la memoria alta. Mutación K46 |
| 7 | Fable 5 | Baja | El canónico exacto llevaba ceros de relleno (`5400…0e-36`) | **Aceptado.** `round` los quita cuando es exacto, y `TestCanonical` lo comprueba. Mutación K41 |
| 8 | Fable 6 | Baja | Un `origin` sin `value` advertía «without readable data» | **Aceptado.** Nuevo motivo «SampledData origin without value». Mutación K42 |
| 9 | Fable (sin verificar) | — | La seguridad concurrente de `ExactService` no está documentada | **Verificado.** `TestCanonicalizerIsConcurrent` corre con `-race` dentro de `make check` |

### Ronda 2 (24-10-2026, Codex y Fable)

Antes de la ronda corrieron las mutaciones completas sin caché (`docs/evidence/2026-10-24-1913-mutations.md`). Solo K21 no se aplicó, porque apuntaba a la línea que reemplazó `noRationalProof`. Se actualizó y quedó detectada en una corrida propia. Los revisores reciben solo el diff desde la ronda 1 y la tabla de arriba.

Los dos revisores confirman resueltos los ocho hallazgos de la ronda 1 y no encuentran regresiones. Dejan dos hallazgos nuevos sobre el oráculo de la esencia:

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex | Media | El lector aceptaba componentes vacíos: el código mal formado `g..m.s-2` pasaba | **Aceptado.** Un componente vacío se rechaza, y solo una anotación vale 1. Mutación K47 |
| 2 | Fable | Baja-media | Dos unidades conmensurables podían tener códigos canónicos distintos (kPa y [psi]), y la búsqueda no las cruzaría | **Aceptado.** El oráculo exige un solo código por dimensión. Mutación K48 |

Fable observa además que `classQtyNoRational` no aparece en el dorado de clases: ningún ejemplo trae unidades logarítmicas. La cubren `TestDiffQuantityClasses` y `TestDiffNoRationalProof`.

### Ronda 3 (24-10-2026, Codex y Fable; tope del proceso)

Antes de la ronda corrieron las mutaciones completas sin caché, todas detectadas (`docs/evidence/2026-10-24-2108-mutations.md`). Los dos revisores confirman resueltos los hallazgos de la ronda 2 (K47 y K48). Fable no deja hallazgos. Probó 25 formas válidas e inválidas del lector y 14 grupos de expresiones conmensurables.

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Codex | Media | El lector quitaba las anotaciones en cualquier posición: `g{a}1.m.s-2` y `g{a}{b}.m.s-2` pasaban | **Aceptado.** Una sola anotación por componente, al final o sola (UCUM §2.6). Mutaciones K49 y K50 detectadas; el oráculo sigue leyendo 243 de 243 |

**La ronda no converge** (un hallazgo medio), así que el proceso se detiene y se consulta al usuario. Las tres rondas encontraron huecos de sintaxis en el lector de expresiones UCUM que escribe el oráculo, no en el código de producción: es una gramática hecha a mano que se va cerrando caso por caso.

**Decisión del usuario (25-10-2026): validar con ucum.** La sintaxis del código canónico la valida `gofhir/ucum` (`Service.Validate`). El lector propio da solo el factor y las dimensiones, que es lo que tiene que ser independiente del canonicalizador. Las mutaciones K37, K45 y K47 a K50 siguen detectadas. Z3 combina K49 con el lector sin su control de anotaciones, y también queda detectada: `g{a}1` tiene la dimensión y el factor correctos, así que la detecta `Validate`. Sigue una ronda 4 corta, solo sobre este cambio.

### Ronda 4 (25-10-2026, Codex y Fable; autorizada por el usuario)

Antes de la ronda corrieron las mutaciones completas sin caché, todas detectadas (`docs/evidence/2026-10-25-1044-mutations.md`). Los dos revisores confirman resuelto el hallazgo de la ronda 3: K49, K50 y Z3 fallan, y Z3 solo por `Validate`. Ninguno encuentra regresiones; el oráculo sigue leyendo 243 de 243 definiciones. Codex probó nueve formas de código canónico erróneo (sintaxis, dimensión, factor del código, factor de conversión, inconsistencia entre conmensurables), y todas fallan.

| # | Revisor | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- | --- |
| 1 | Fable | Baja | Una dimensión con una sola definición en la esencia no tiene con qué cruzarse en `byDims`: `[degR]` → `K1` o `[MET]` reordenado pasaban | **Aceptado.** El código canónico tiene que ser su propio canónico, con valor 1 (idempotencia). Mutación K51 |

**La ronda converge:** no deja hallazgos de severidad media o mayor.

## 8. Cierre (25-10-2026)

- Evidencia de los comandos (`make check`, `check-packages`, `check-hl7`, `hl7-causes` y `check-server-diff`, todos con salida 0): `docs/evidence/2026-10-25-1434.md`.
- Mutaciones completas sin caché, todas detectadas: `docs/evidence/2026-10-25-1250-mutations.md`.
- El anexo B se publicó como gofhir/fhirpath#232. Observaciones sin issue: `go-fhir-mutator` no tiene una variante «quantity sin valor»; para HL7, la inconsistencia de `integer` en R5 (§1.5) y la de SampledData, que la tabla cruzada marca «Not used in search» (§2.1); `gen` debería emitir `ad` en R5.

## Anexo A. Issue para `gofhir/ucum`: publicado como gofhir/ucum#54 (24-10-2026)

**Título:** `fhir.Comparator.CanonicalKey` ignores `Quantity.Exact`

- **Versión:** `github.com/gofhir/ucum/v4` v4.3.0 (`629a874`).
- **Reproducción:**
  ```go
  c, _ := fhir.NewComparator()
  v, _ := new(big.Rat).SetString("0.07")
  code, val, _ := c.CanonicalKey(fhir.Quantity{Exact: v, Code: "mg/dL", System: "http://unitsofmeasure.org"})
  // code = "g.m-3", val = 0.7000000000000001
  ```
- **Esperado:** 0,7, el valor de `CanonicalRat(7/100, "mg/dL")` = 7/10, redondeado a `float64` una sola vez.
- **Causa:** `fhir/quantity.go:281` llama a `c.svc.Canonical(q.float(), q.Code)`, y `q.float()` convierte `Exact` antes de multiplicar. La documentación de `Exact` (`fhir/quantity.go:22`) dice que se usa tal como viene.
- **Propuesta:** si `q.Exact != nil` y el código es racional, usar `CanonicalRat` y redondear una vez. Exponer además una variante que devuelva el `*big.Rat` (p. ej. `CanonicalKeyRat`), para que un índice pueda guardar el valor exacto.

## Anexo B. Issue para `gofhir/fhirpath`: publicado como gofhir/fhirpath#232 (25-10-2026)

Reproducido de nuevo el 25-10-2026 sobre v1.16.6, con `fhirpath.Evaluate`: `1e999` da 1 elemento y `1e1000` da 0, sin error. Se buscaron duplicados y no hay ninguno. El relacionado es gofhir/fhirpath#130 (cerrado), que originó la cota; el issue lo enlaza.

**Título:** un decimal de FHIR fuera de `DecimalDigits` se lee como ausente, sin error.

- **Versión:** `gofhir/fhirpath` v1.16.6.
- **Reproducción:** `{"resourceType":"Observation","valueQuantity":{"value":1e1000,"code":"g"}}`.
  - `Observation.value.value` da una colección vacía.
  - `Get("value")` sobre la cantidad informa que no hay valor.
  - Con `1e999` se lee el valor.
- **Esperado:** el texto es un `decimal` válido. R4 y R4B no acotan el exponente, y R5 admite hasta 9 dígitos (`StructureDefinition-decimal`, regex). La especificación de FHIRPath pide vacío ante el desborde de una *operación*, y leer un elemento del recurso no es una.
- **Propuesta:** leer el valor, o, si la cota es una política del motor, dar un error de evaluación que el llamador pueda advertir. Hoy no se distingue de un elemento ausente.
- **Efecto en searchindex:** una cantidad queda sin entrada y advierte «quantity without value», como una sin `value` (`TestQuantityCanonical`). Un `number` primitivo se pierde **sin advertencia**: el elemento no llega a la regla, igual que uno ausente. El caso es `ChargeItem.factorOverride` = `1e1000` (`TestNumber`, «known loss»; ronda 1 del review, Codex 2). Las dos son pérdidas conocidas, sin rodearlas.
