# Incremento 001b — Generador de recursos de prueba desde `StructureDefinition`

**Estado:** cerrado con hallazgos abiertos (R3-1 a R3-3) que pasan al 001b-2, por decisión del usuario (18-10-2026) · **Fecha:** 18-10-2026 · **Proceso:** `NUCLEO.md` §10
**Origen:**
- Al cerrar el incremento 001, los ejemplos oficiales ejercitan solo el ~80 % de los `SearchParameter` `token`, `string`, `uri` y `reference`: quedan 244, 240 y 201 sin datos en R4, R4B y R5.
- Estrategia aprobada por el usuario el 18-10-2026: el generador vive aquí y se migra a `go-fhir-mutator`.
- **El trabajo se divide en dos incrementos** para que cada uno sea pequeño:
  - **001b:** generador, oráculos y cobertura de alcance.
  - **001c:** validez contra HL7 versionada, cobertura validada y diferencial contra `server` sobre lo generado.

## 1. Revisión previa (paso 1)

**`go-fhir-mutator` `internal/seed`**, copiado desde el commit `f39eafa`, **no desde el árbol de trabajo**, que tiene cambios del usuario sin commit:

| Pieza | Decisión | Por qué |
| --- | --- | --- |
| Recorrido del snapshot (`Children(path)`), con límite de profundidad e inclusión de los obligatorios | **Se toma** | Es el algoritmo probado contra HL7 |
| Variantes: tipo k de cada `[x]`, dos ítems por lista, raíz | **Se toma** | Cubren lo que la búsqueda recorre |
| `PlaceholderSystem` (OID de documentación de IANA) y `placeholderURL` (`http://localhost/fhir/example`) | **Se toma** | HL7 rechaza `example.org` en `Coding.system`, `Identifier.system` y las `url` (hallazgo H5) |
| `profile.FirstCode`, `selectable()` y `grammars` | **Se toma y se mejora** | Además del primero, **un código distinto por ítem** de una lista, hasta N = 20 (hallazgo H6) |
| Valores de relleno (`display`, `text`) | **Se descarta para búsqueda** | Se reemplazan por el catálogo de §3.2 |
| Listas fijas (`skippedOnResource`, `needsUnvalidatable`, `unitsOf`) | **Se mejora** | Se reducen y se documentan en la ADR-003 |
| Reparación contra HL7 | **Se decide en 001c** | Se mide primero la tasa de instancias inválidas en R4 (hallazgo H5) |

Los paquetes del mutator son `internal`: se copia el algoritmo, citando el archivo, la función y el commit.

## 2. Alcance del 001b

**Dentro:**
1. **`internal/gen`**, solo para tests y sin dependencias de `searchindex`. Expone:
   - `gen.Load(packages...)`;
   - `g.Instances(resourceType, hints)`: las instancias y sus **nodos**. Cada nodo trae su ruta, el tipo elegido, el valor de cada hoja, el código de cada elemento codificado y el tipo de destino de cada referencia.
   - `hints` es opcional y lo da el consumidor; `searchindex` pasa los `SearchParameter.target` para las `Reference(Resource)`. Así `gen` no depende de búsqueda (hallazgo H3).
2. **Variantes** de cada tipo de recurso:
   - la base;
   - el tipo k de cada `[x]`;
   - las listas con hasta N ítems, cada uno con un código distinto del *binding* si este se puede expandir;
   - la raíz;
   - una variante de **formas**: las referencias absolutas, `urn:uuid`, `#contained`, solo con `identifier`, con `_history`; `canonical` sin versión; `Identifier` sin `system`; `CodeableConcept` solo con `text`; `Coding` solo con `display` (hallazgo H10).
3. **Profundidad de los opcionales: 4**, porque hay rutas pendientes de R5 a esa profundidad (hallazgo H7). Se mide el tamaño de las instancias, y la profundidad queda configurable.
4. **Catálogo de valores** (§3.2, ADR-003).
5. **Tests** sobre lo generado, en R4, R4B y R5 (§4).

**Fuera** (en `testdata/expected-gaps.json`, con clave por fuente: `examples` o `generated`; hallazgo H11):
- **Parámetros sobre extensiones:** 9, 10 y 2.
- **`Observation-value-canonical` y `-component-value-canonical` de R5:** son un defecto de la definición, porque `value[x]` no admite `canonical`.
- **Validez contra HL7, cobertura validada y diferencial sobre los generados:** quedan para el 001c.
- **Fechas, cantidades y composites:** se agregan al catálogo en sus incrementos.

## 3. Diseño

### 3.1 Contrato pensado para migrar

Ver §2.1. Nada de `searchindex` entra en `gen`.

### 3.2 Catálogo de valores (ADR-003)

**Todo valor es único por ruta** (hallazgo H2). El id es `gen-<hash de 8 caracteres de la ruta>`, que cumple `[A-Za-z0-9\-\.]{1,64}`. El `system` y el `value` también dependen de la ruta.

| Tipo | Valor |
| --- | --- |
| `Reference` | `<Tipo>/gen-<hash>`, una variante por tipo de `targetProfile`. Para `Reference(Resource)`, los tipos que dé el *hint* o, sin él, el primero del modelo |
| `CodeableReference` (R4B, R5) | `concept` como `CodeableConcept` y `reference` como `Reference`. El destino sale del `targetProfile` **del elemento padre**, porque `CodeableReference.reference` no lo trae (hallazgo H4) |
| `canonical` | `http://example.org/fhir/<Tipo>/gen-<hash>\|1.0`. Los `canonical` quedan en `example.org` porque HL7 no los descarga desde ahí (mutator) |
| `Identifier` | `{system: PlaceholderSystem + "." + <hash>, value: "gen-<hash>"}` |
| `Coding`, `CodeableConcept` | El código del *binding* si se puede expandir. Si no: `{system: PlaceholderSystem, code: "gen-<hash>", display}`, más `text` en el `CodeableConcept` |
| `ContactPoint` | `system` desde su *binding* `required`, y `value` `"+56 2 2<hash numérico>"` |
| `HumanName`, `Address` | Todos sus hijos de tipo `string`, con un texto único y un acento |
| Primitivos | **Una tabla de valores por primitivo** (la de `primitives` del mutator, con el hash de la ruta en los de texto), no un generador desde regex (hallazgo H8). Un test comprueba que cada valor cumple la regex de la `StructureDefinition` del tipo |
| Tipos nuevos de R5 (`integer64`, `Availability`, `ExtendedContactDetail`, `VirtualServiceDetail`, `MonetaryComponent`, `RatioRange`) | Los complejos se llenan recorriendo su `StructureDefinition`, sin una fila propia. `integer64` va en la tabla de primitivos (hallazgo H4) |

### 3.3 Determinismo

El mismo package da las mismas instancias, byte a byte.

## 4. Criterio de salida y tests

1. **Cobertura de alcance:**
   - `TestGeneratedReach`: cada `SearchParameter` `token`, `string`, `uri` o `reference` con expresión produce al menos un valor sobre ejemplos y generados juntos, o figura en `expected-gaps.json` (fuente `generated`) con un motivo escrito a mano.
   - Se llama «de alcance» porque las instancias **todavía no están validadas**. El 001c la convierte en cobertura validada.
   - El resultado sale de un reporte generado, no se copia a mano.
2. **Procedencia por hojas** (hallazgo H1): cada componente de texto de cada entrada del `Index` (System, Code, Text, Display, Exact, URI, URL e ID) es el valor de una hoja que generó `gen` **bajo el elemento de la ruta del parámetro**. Esto no reimplementa la composición de la ADR-001; solo exige que nada se invente.
3. **Alcance por elemento:** cada elemento generado bajo una ruta simple y con un tipo que admite la ADR-001 produce al menos una entrada. Se cuentan elementos, no hojas: así no hay falsos rojos por `use`, `period` o `version`.
4. **Filtros** (`where`, `ofType`, `resolve()`), ajuste del 18-10-2026 al diseñar los tests:
   - La semántica de los filtros es de `fhirpath`, y su referencia es la suite oficial (carta §10).
   - El oráculo de `searchindex` usa como conjunto de referencia **los resultados que `fhirpath` devuelve para la expresión** sobre la instancia generada. La ubicación de cada resultado sale de `Location()` si es complejo, o del valor único si es primitivo (ver el riesgo de abajo).
   - **Procedencia:** cada componente de cada entrada del `Index` es una hoja generada **bajo alguno de esos resultados**.
   - **Completitud:** cada resultado con contenido buscable (el mismo oráculo por tipo de parámetro del incremento 001) produce al menos una entrada cuyas hojas están bajo él.
   - Así no se analiza la expresión como texto ni hace falta conocer el literal del `where`, y ninguna dirección depende de la ADR-001.
   - **Riesgo verificado el 18-10-2026: se confirmó.** Con `fhirpath` v1.16.5, `Patient.name` da `Patient.name[0]`, pero `Patient.name.given`, `Patient.active` y `Patient.id` (`types.String`, `types.Boolean`) no dan ubicación, ni directamente ni con `ElementOf`. No es un defecto: FHIRPath no define una API de ubicaciones. **Ajuste del paso 2:**
     - **Resultado complejo:** se usa `Location()`.
     - **Resultado primitivo:** se busca su valor en la tabla de nodos de `gen`. Como cada valor generado es único por ruta (H2), el valor da la ruta.
     - **Excepciones:**
       - Los `boolean` no son únicos: no entran en la procedencia y los cubren los tests de la ADR-001.
       - Los códigos de un *binding* se repiten entre rutas, así que el valor da un conjunto de rutas candidatas. Se mide qué fracción de las entradas queda así.
5. **Mutaciones**, antes del review (carta §10). En una copia, cada una tiene que hacer fallar un test:
   - **en el extractor:** ignorar un filtro, perder el segundo `coding`, asignar los valores a otro parámetro, devolver un ID corrupto;
   - **en `gen`:** no generar un nodo, poner la ruta equivocada, quitar una variante de código.
6. **Metamórficos y determinismo:** dos corridas dan el mismo digest.
7. **ADR-003 con su test** (`TestCatalogMatchesPrimitiveRegex` y la procedencia).

## 5. Excepciones a la regla 5

- **ADR-003:** catálogo de valores, tabla de primitivos, N = 20, profundidad 4, la regla de `Reference(Resource)` con *hints*, los valores de relleno y las listas de elementos que no se generan. Cita `datatypes.html` y la ADR-001 **de `searchindex`**. Todo vive en un solo archivo de `internal/gen`.

## 6. Plan de migración a `go-fhir-mutator`

- **Destino:** un paquete público del mutator con su generador, en modo relleno (validador) y modo realista (este).
- **Cuándo:** al cerrar la tajada 0 o al llegar un segundo consumidor, lo que ocurra primero.
- **Criterio** (hallazgo H9): **equivalencia estructural** en R4, que es la versión que hoy soporta el mutator: las mismas rutas y tipos por nombre de semilla compartida, con las diferencias listadas. Los valores difieren a propósito entre los dos modos. R4B y R5 entran en el mutator con la migración.
- **Ahora:** se anotan las necesidades en el backlog del mutator, sin tocar su código.

## 7. Dependencias

Ninguna nueva. `ObjectValue.Location()` es de `fhirpath`, que ya se usa.

**Corrección mía antes de presentar el plan:** escribí que `Expression.Analyze` daba la ruta de la expresión, pero su firma solo devuelve un error.

## 8. Registro

**Revisión previa:** §1.

**Ronda adversarial (18-10-2026)**, con un revisor independiente y sondas sobre los packages:

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| H1 | Alta | La trazabilidad no detecta filtros rotos, y la dirección inversa da falsos rojos o reimplementa la ADR-001 | **Aceptado:** procedencia por hojas, alcance por elemento, filtros comprobados con los datos de `gen` y mutaciones en el extractor (§4.2-4.5) |
| H2 | Alta | Los valores no eran únicos por ruta (`gen-1`, systems y teléfonos constantes) | **Aceptado:** hash de la ruta en todo valor de texto |
| H3 | Alta | `Reference(Resource)` → el primer tipo deja fuera a `Provenance-patient` (80, 87 y 92 elementos) | **Aceptado:** *hints* del consumidor (los `SearchParameter.target`) |
| H4 | Alta | Falta `CodeableReference` (0, 20 y 132 elementos), su `targetProfile` está en el padre, y faltan los tipos de R5 | **Aceptado** |
| H5 | Alta | La validez era opcional pero condicionaba la cobertura; `example.org` es un retroceso | **Aceptado:** cobertura «de alcance» en el 001b y validada en el 001c, con veredictos de HL7 versionados por hash. Se mide la tasa de inválidas antes de decidir la reparación. Se usan los valores de relleno del mutator |
| H6 | Media | La variante por código daba ~3.800 instancias; todos los `where(type=…)` son de `relatedArtifact.type` (8 códigos) | **Aceptado:** códigos distribuidos en los ítems de una lista |
| H7 | Media | Profundidad 2 insuficiente (5 rutas de R5 a profundidad 4) | **Aceptado:** 4, configurable y medida |
| H8 | Media | La regex de los primitivos necesita un generador; la ADR-003 está incompleta | **Aceptado:** tabla de valores con un test contra la regex; ADR-003 completa |
| H9 | Media | El mutator es solo R4; la equivalencia de valores no es posible entre modos | **Aceptado:** equivalencia estructural en R4; copiar desde el commit `f39eafa` |
| H10 | Media | Una sola forma por tipo | **Aceptado:** variante de formas |
| H11 | Baja | `serverdump` solo acepta un `.tgz`; `expected-gaps` cambiaba de semántica; los `value-canonical` de R5 son un defecto; `as` sobre `_l2` | **Aceptado:** `serverdump` con directorio (en el 001c), clave por fuente, los defectos como hueco con evidencia y la advertencia esperada |

Ningún hallazgo se rechaza.

**Implementación y validación (pasos 5-7, 18-10-2026).** La evidencia está en `docs/evidence/2026-10-18.md`, generada por `make evidence`; no se copian cifras aquí.

- **Cambio de diseño durante la implementación:** el oráculo de filtros usa los resultados de `fhirpath` como referencia, sin leer el literal del `where` (§4.4).
- **Generador:** se agregó una variante por destino de las referencias que no se repiten, y el índice del ítem de una lista se propaga a sus hijos (`relatedArtifact[k].type`). Ambos cambios salieron del primer reporte de alcance.
- **Bugs encontrados en mi propio código:**
  - El conteo de alcance excluía los `boolean` (mismo filtro que la procedencia).
  - La variante de formas registraba una hoja `coding[0].display` inexistente; lo detectó `TestNodesResolve`.
  - El verificador de ADRs no veía los tests de `internal/gen`, que está a dos niveles.
- **Mutaciones de los oráculos**, corridas en una copia con `run.py` en el scratchpad de la sesión:

| Mutación | Qué inyecta | La detecta |
| --- | --- | --- |
| E1 | El extractor quita los `.where(...)` de las expresiones | unitarios, ejemplos, generados |
| E2 | El extractor pierde el segundo `coding` | unitarios, ejemplos (`gen` genera un solo `coding` por `CodeableConcept`) |
| E3 | El extractor guarda los tokens en otro parámetro | unitarios, ejemplos, generados |
| E4 | `ParseReference` corrompe el ID | unitarios, ejemplos (la procedencia de las referencias compara la URL) |
| G1 | `gen` no registra las hojas `string` | generados |
| G2 | `gen` registra la ubicación con un sufijo | **no se detectaba**. Se agregó `TestNodesResolve`, que ya la detecta |
| G3 | `gen` expande solo el primer código | alcance de los generados |

- **Necesidades para la migración al mutator,** anotadas en el backlog de `innovation` (§4b):
  - variantes por destino y por código distribuidas en las listas;
  - variante de formas;
  - *hints* para `Reference(Resource)`;
  - `CodeableReference` con el destino del padre;
  - R4B y R5.

**Code review, ronda 1 (paso 8, 18-10-2026)**, con un revisor independiente y 13 mutaciones nuevas en una copia:

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| A1 | Alta | La procedencia comprobaba la ubicación pero no el campo. E5, E8, E9 y E13 pasaban; E9 no lo detectaba ninguna suite | Procedencia **por campo**, con un sufijo de hoja para cada campo. `gen` escribe `Coding.version` para que E9 tenga dónde fallar |
| A2 | Alta | La completitud perdonaba un parámetro entero si había una advertencia cualquiera (E14 pasaba) | Ninguna advertencia en los generados, salvo `as` sobre listas en R5. Solo un `Unsupported` del mismo tipo de valor excusa un resultado |
| A3 | Alta | En las referencias solo se comparaba la URL (E7 y E12 pasaban) | `Type`, `ID` y `Version` se reconstruyen desde la hoja con una regla independiente de `ParseReference` |
| A4 | Alta | Valores no únicos: el `system` de relleno era constante; G4 no lo detectaba nadie | `system` único por ruta; `TestTextValuesUniquePerPath`; falla si hay resultados no rastreables |
| M1 | Media | El alcance, unido con los ejemplos, escondía las regresiones de `gen` (G5) | Dorado de los generados con un digest por parámetro |
| M2 | Media | `childrenOf` no veía los hijos de un *backbone* | Corregido. **Efecto secundario encontrado:** las listas anidadas explotaron (`Questionnaire_lists` llegó a 5,16 M de nodos); ahora solo se multiplica la lista más externa, como en el mutator |
| M3 | Media | La ADR-003 decía que `catalog.go` era el único archivo con nombres FHIR, y no lo era | Los nombres pasaron a `catalog.go`; `isPrimitive` usa `kind` del package; `TestFHIRNamesOnlyInCatalog` lo verifica |
| M4 | Media | `evidence.sh` no veía los archivos sin seguimiento y escondía los fallos | `git status --porcelain`, `make check` real, código de salida por comando y error final; dice cuando omite la diferencial |
| B1-B4 | Baja | Regex de los números; envoltorios y parámetros sin usar; determinismo solo en R5; motivos generales | Corregidos. Los motivos de `gene-identifier` y `mothersMaidenName` citan `gofhir/fhirpath#214` y el defecto de la URL en R4 |

**Errores míos encontrados al corregir:**
- El oráculo de referencias reconstruía `Type/id` desde cualquier `uri` (`ConceptMap.source-uri`).
- `gen` generaba `Resource/gen-…` para las referencias sin `targetProfile` en R5.
- Las fechas de los documentos de hoy decían 19-10-2026, pero el reloj del sistema dice 18-10-2026. Se corrigieron en la carta, los planes, los ADR, el backlog y la memoria.

**Mutaciones después de la ronda 1**, corridas de nuevo sobre el código final:
- Las 18 del ciclo (E1-E9, E11-E14 y G1-G5) fallan en al menos una suite que comprueba valores. E10 ya la detectaban todas, según el revisor.
- En G1 y G2 falla además `TestFHIRNamesOnlyInCatalog`, solo porque la mutación agrega un literal; los oráculos que importan son `TestGeneratedResources` y `TestNodesResolve`.
- Reporte reemplazado por los del cierre de la ronda 2 (más abajo).

**Toolchain:** el usuario actualizó Go a 1.27.2 durante el incremento. `searchindex` compila, pasa `vet` y todos los tests sin cambios.

**Code review, ronda 2 (18-10-2026)**, con el mismo revisor y mutaciones nuevas (N1-N11). No convergió:

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| R2-1 | Media | Casi todas las mutaciones las detectaba el dorado, no los oráculos. Los sufijos eran laxos (`\.system$` también aceptaba `.type.coding[k].system`), la completitud aceptaba un solo campo por resultado, y no se comparaban `Kind` ni la versión de un `canonical` por separado (N1-N5, E6, E11) | Oráculos por estructura del tipo de dato (`fieldPaths` en `generated_test.go`, la tabla de `search.html` escrita de nuevo): rutas ancladas al resultado. La completitud exige cada hoja buscable en su campo; `Kind` sale de `expectedRef`; URL y versión del canonical se comparan contra la hoja. La variante de listas lleva dos `coding`. El ejecutor de mutaciones tiene un modo **solo oráculos** (`SEARCHINDEX_SKIP_GOLDEN`) |
| R2-2 | Media | La unicidad dependía de `FromBinding`, que nadie verificaba (N9 pasaba toda la suite; N10 solo lo veía el dorado) | `Node.Binding` y `TestBindingNodesComeFromTheirValueSet`; `ambiguous` entra en el dorado de los generados |
| Bajos | Baja | `TestFHIRNamesOnlyInCatalog` solo miraba dos archivos y tenía código muerto; `TestGeneratedDeterministic` duplicado; `&&` en `evidence.sh` | Recorre todos los archivos de `gen`; duplicado eliminado; dos secciones separadas en `evidence.sh` |

**Además:**
- `TestInstancesHaveAllVariants`: que falte una variante (G5) no lo ve ningún oráculo del extractor, así que lo comprueba `gen`.
- El verificador de ADRs detectó que la ADR-003 seguía nombrando el test eliminado.

**Evidencia al cierre de la ronda 2**, generada por comando:
- `docs/evidence/2026-10-18-1011.md` (`make evidence`).
- `docs/evidence/2026-10-18-1010-mutations.md` (`make mutations`): las 25 mutaciones las detecta un oráculo sin los dorados. El ejecutor pasó del scratchpad al repo (`scripts/mutations.py`), para que la evidencia cuente (carta §10).

**Code review, ronda 3 (18-10-2026): no convergió.** El revisor encontró cinco mutaciones nuevas (P1-P5) que ningún oráculo detecta sin los dorados; sí las detectan los dorados y los tests unitarios:
- **R3-1:** los campos de un mismo token no se exigen del mismo `coding` (`system` de uno y `code` de otro, `display` cruzado, tokens duplicados).
- **R3-2:** la completitud de un `string` complejo sigue siendo «al menos un valor» (perder `given[1]` pasa).
- **R3-3:** la detección de E2 depende de que `gen` genere el segundo `coding`, y nada lo verifica.

**Lectura del patrón:** en las tres rondas no apareció ningún bug del extractor; todos los hallazgos fueron debilidades del oráculo. Este se endureció con restricciones sueltas, y cada ronda encontró un hueco más fino. Es la señal de diseño que pide el tope de la carta (§10, paso 8).

**Decisión del usuario (18-10-2026): opción A.** Rediseñar el oráculo como un cálculo independiente del índice esperado: entradas exactas por resultado, desde las hojas de `gen` y la estructura de los tipos de dato de la especificación, comparadas por igualdad exacta. Va como incremento propio, el **001b-2**, con su plan, su ronda adversarial y aprobación. El 001b queda cerrado en este estado: código y evidencia en verde, y R3-1 a R3-3 abiertos para el 001b-2. Es la última que permite la carta: si no converge, se consulta al usuario.

