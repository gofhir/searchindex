# Incremento 001b — Generador de recursos de prueba desde `StructureDefinition`

**Estado:** aprobado por el usuario (19-10-2026), dividido en 001b y 001c; ajuste del paso 2 por el riesgo de `Location()` · **Fecha:** 19-10-2026 · **Proceso:** `NUCLEO.md` §10
**Origen:**
- Al cerrar el incremento 001, los ejemplos oficiales ejercitan solo el ~80 % de los `SearchParameter` `token`, `string`, `uri` y `reference`: quedan 244, 240 y 201 sin datos en R4, R4B y R5.
- Estrategia aprobada por el usuario el 19-10-2026: el generador vive aquí y se migra a `go-fhir-mutator`.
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
4. **Filtros** (`where`, `ofType`, `resolve()`):
   - La evaluación es de `fhirpath`, que tiene como referencia su suite oficial (carta §10).
   - Aquí se comprueba con los datos de `gen`: en `relatedArtifact` con N códigos, solo el ítem cuyo código es el literal del `where` aporta valores. En `where(resolve() is X)`, solo las referencias cuyo destino es X. En `[x]`, solo el tipo elegido.
   - El literal y el tipo se leen del nodo que generó `gen`.
   - La ruta de la expresión no se analiza con texto propio. Se evalúa la expresión con `fhirpath` sobre la instancia y se lee la ubicación de cada resultado (`ObjectValue.Location()`, v1.16.5). `fhirpath` no está bajo prueba aquí, así que usarlo como fuente de la ubicación no contamina el oráculo del extractor.
   - **Riesgo verificado el 19-10-2026: se confirmó.** Con `fhirpath` v1.16.5, `Patient.name` da `Patient.name[0]`, pero `Patient.name.given`, `Patient.active` y `Patient.id` (`types.String`, `types.Boolean`) no dan ubicación, ni directamente ni con `ElementOf`. No es un defecto: FHIRPath no define una API de ubicaciones. **Ajuste del paso 2:**
     - **Resultado complejo:** se usa `Location()`.
     - **Resultado primitivo:** se busca su valor en la tabla de nodos de `gen`. Como cada valor generado es único por ruta (H2), el valor da la ruta.
     - **Excepciones:**
       - Los `boolean` no son únicos (`true`/`false`): no entran en la procedencia y los cubren los tests de la ADR-001.
       - Los códigos de un *binding* se repiten entre rutas (por ejemplo `status = active`), así que el valor da un conjunto de rutas candidatas. Se mide qué fracción de las entradas queda así.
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

**Ronda adversarial (19-10-2026)**, con un revisor independiente y sondas sobre los packages:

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
