# Plan 009 — searchindex adopta `gofhir/fhirpkg` (D-1.1b)

**Estado:** v5, sobre `fhirpkg` **v0.3.0**. **Aprobado por el usuario el 03-12-2026** (§6.7), con dos decisiones que se resolvieron en `fhirpkg` v0.3.0 (su plan 007): la cardinalidad de la raíz sale del snapshot y US Core 6.1.0 construye con su lock. Tres rondas adversariales sobre la v2: 8, 3 y 2 hallazgos, todos aceptados (§6.4 a §6.6).

**Fuentes:**
- `NUCLEO.md`: §6, tajada 3, y §10.
- `nucleo/LINEAMIENTOS.md`:
  - §4.4: el esquema del índice sale de un catálogo resuelto por `fhirpkg`;
  - §5, fila 3: `searchindex` consume la librería de la 1a y se retira `definitions.LoadPackages`;
  - §6: D-1.1b y D-3.1.
- ADR-009 de este repo, que este plan reemplaza.
- `fhirpkg` v0.3.0: ADR-003 (precedencia y `merged-class`) y ADR-004 (`Model.Binding` y la cardinalidad de la raíz), y sus planes 006 y 007.

**Decisiones previas del usuario (02-12-2026):**
- La tajada 3 empieza por este incremento.
- El matcher va en `searchindex/query` (D-3.1). Es el incremento 010.
- Hay una sola precedencia, la de `fhirpkg` (§6.2).

## 1. Revisión previa

### 1.1 Qué hay hoy

- **El cargador de este repo.** `definitions.ReadPackages`, `LoadPackages` y `LoadPackagesWith(Options{Select})` (`definitions/packages.go`) hacen todo por su cuenta:
  - leen los `.tgz`;
  - resuelven las URL repetidas con su propia cascada;
  - resuelven `(tipo, código)` con la ADR-009 (selección, R1 y R0);
  - sacan `ArrayPaths`, `BaseTypes`, `Abstract`, `Experimental` y `BindingSystems`.
- **`cmd/gendefs`** usa ese cargador para los embebidos (`definitions/data/`).
- **`Load` → `fromData` vuelve a aplicar la ADR-009** al leer (`definitions.go:97–137`), así que hay dos precedencias aunque el dato ya venga decidido.
- **Lo que `fhirpkg` v0.3.0 ofrece ahora** (v0.2.0 más el plan 007: equivalencia por narrativa generada y cardinalidad de la raíz):
  - `NewContext(set, WithSelection(...))` y `Context.Selections()`;
  - `SearchParameters(tipo)`, ya con la precedencia única. Cada parámetro lleva `URL`, `Version`, `Code`, `Experimental`, `Base`, `Package` y `Raw`;
  - `Conflicts()`, con un conflicto por tipo concreto y código (`Kind == KindSearchParameter`, `ResourceType` y `Key`), sus candidatas, el ganador y el paso que decidió (`selected`, `not-experimental`, `closest-base`, `core-first` o `unresolved`);
  - `Resolve(tipo, canónico)`. Da **un** recurso: el ganador de la cascada de la URL o, con `|versión`, esa versión si es única. Las candidatas que perdieron un conflicto de código se obtienen por su propia URL;
  - `ResourceTypes()` y `AbstractResourceTypes()`;
  - `Model()`, con `ParentType`, `Paths`, `Cardinality` y `Binding(path)`. `Binding` sigue `contentReference` a cualquier profundidad.
- **`paitoserver`** carga con `fhirpkg` y sus locks. Hoy no importa `searchindex/definitions`.
- **`gofhir/server` (congelado)**, en `internal/fhircontext/registry.go`, deja que el orden de carga decida en silencio. **Se descarta.**

### 1.2 Sonda de paridad (02-12-2026, scratchpad, sobre `fhirpkg` v0.1.0)

Con los mismos packages, las definiciones, expresiones, tipos, targets y componentes coinciden entre los dos cargadores. Las diferencias venían de la precedencia y del lock de R4B. En `fhirpkg` v0.2.0 la precedencia ya es la que decidió el usuario. En el manifiesto efectivo de `fhirpkg`, el cambio no movió ningún ganador en los 7 escenarios sin selección (plan 006 de `fhirpkg`, §6.5).

## 2. Decisiones de diseño (las aprueba el usuario)

**D1. La precedencia es de `fhirpkg`; `definitions` solo traduce.**
- `searchindex.Conflict` sale de cada `fhirpkg.Conflict` con `Kind == KindSearchParameter`:
  - `ResourceType` y `Code` salen de `ResourceType` y `Key`;
  - `URLs` son las URL de las candidatas, ordenadas;
  - `Winner` es la URL ganadora, vacía si queda sin resolver.
- `Rule` traduce el `Step`, uno a uno:

  | `fhirpkg` | `searchindex` |
  | --- | --- |
  | `selected` | `ConflictSelection` |
  | `not-experimental` | `ConflictExperimental` |
  | `closest-base` | `ConflictClosestBase` |
  | `core-first` | **`ConflictCore`** (nueva) |
  | `unresolved` | `ConflictUnresolved` |

  Si aparece un `Step` que la tabla no conoce, es un error de `FromContext`, no un valor por defecto.
- **Pares con una sola candidata bloqueada.** `fhirpkg` registra un conflicto aunque un par bloqueado tenga una sola candidata. `searchindex.Conflict` los conserva, con `Rule = ConflictUnresolved`, porque `Unsupported` tiene que verlos.
- **Varias versiones de una URL (v3, hallazgo 2).** La identidad en `searchindex` es la URL (`byURL` y la caché de composites del extractor). Si el catálogo efectivo trae dos versiones distintas de una misma URL, `FromContext` **falla cerrado**: un error que nombra la URL y las dos versiones. Eso pasa, por ejemplo, con una selección `|versión` distinta por tipo. Es un límite documentado en el README, con un test; no es un caso que se resuelva en silencio. Se admitirán varias versiones cuando un caso real lo pida, con identidad `URL|versión` en `Data`, en `Set` y en el extractor.
- **La ADR-009 pasa a «Reemplazada»** por la ADR-003 de `fhirpkg`. Lleva la tabla de lo que cambia frente a la ADR-009:
  - R1 se aplica en todos los niveles, antes que R0, como ya lo hacía la ADR-009;
  - se agrega el paso del núcleo;
  - un canónico sin resolver bloquea su código.

**D2. Selección.** `definitions.Selection`, `SelectionResult`, `Options` y `Set.Selections()` se retiran.
- Quien llama arma el `Context` con `fhirpkg.WithSelection` y lee los diagnósticos con `Context.Selections()`.
- `searchindex` no reinterpreta la selección.

**D3. Packages de otra versión en un lock.** Se rige por la ADR-001 de `fhirpkg`: una excepción declarada en el lock, con su motivo.
- Los locks de los embebidos llevan solo el núcleo, así que no tienen excepciones.
- Los locks de test con IG (§4) declaran sus excepciones. Cada una se justifica en el plan, con qué recursos de ese package se usan.

**D4. Embebidos sin una segunda precedencia.**
- `Data` pasa a llevar el resultado ya decidido:
  - `Params`: por tipo, concreto **o abstracto** (v3, hallazgo 5: hoy `SearchParameters` también responde por los abstractos), las URL ganadoras en el orden de `Context.SearchParameters`. Los tipos salen de `ResourceTypes()` y `AbstractResourceTypes()`, sin listas de nombres. El test cubre `MetadataResource` en R5, que es lógico en R4 y no existe en R4B, y `Resource` sobre `Base` en R5;
  - `Conflicts`: los `searchindex.Conflict` ya traducidos;
  - `SearchParameters`: las definiciones del catálogo (D6), perdedoras incluidas, para poder buscarlas por URL;
  - `Fingerprint` (v3, hallazgo 8; v4, ronda 2, hallazgo 3): el SHA-256 de una serialización determinista de **todo** lo que afecta a la extracción. Eso incluye la versión del formato, la versión FHIR, `Params`, `Conflicts`, las definiciones completas del catálogo (con el cierre de componentes), `ArrayPaths` y `BindingSystems`. Es decir, el `Data` entero en JSON canónico, sin el campo `Fingerprint`. **Normalización (v4, ronda 3, hallazgo 1):** antes de calcular o verificar la huella, se ordenan las colecciones sin orden semántico: las rutas de `ArrayPaths`, las definiciones del catálogo por URL y los conflictos por tipo y código. Se conservan los órdenes que tienen significado: `Params` en el orden de `Context.SearchParameters` y los componentes en su orden. Los tests permutan cada colección sin orden y la huella no cambia. `Set.Fingerprint()` lo expone y `Load` lo verifica: si no coincide, es un error. Los tests cambian por separado la selección, la expresión con la misma URL y versión, un componente, una cardinalidad y un binding, y en cada caso la huella cambia. Bloquear la lectura de un índice escrito con otra huella es de `paitoserver` (§3, «Queda fuera»); aquí se entrega la huella verificable.
- `fromData` solo lee: no decide ni ordena.
- Se retiran de `Data` `Experimental`, `Abstract` y `Overrides`, que solo alimentaban la precedencia local. `BaseTypes` se queda solo si un consumidor lo necesita, y el plan lo verifica con `grep`; si nada lo usa, también se retira.
- `cmd/gendefs` arma `Data` desde un `fhirpkg.Context`, con un lock por versión versionado aquí (`definitions/locks/r4.lock`, `r4b.lock` y `r5.lock`), solo con el núcleo.
- **Criterio:**
  - los `Data` decodificados se comparan con los actuales, guardados como oro antes del cambio;
  - `SearchParameters(t)`, `Conflicts()`, `IsArrayElement` y `BindingSystem` deben ser iguales en las tres versiones;
  - toda diferencia se lista con su causa: el nombre de la regla `core-first` o los pares bloqueados con una candidata.
- **Ida y vuelta:** `FromContext(c)` y `Load(Encode(DataFromContext(c)))` tienen que dar `Set.Equal`, también con IG y selección.

**D5. API.**
- **Se agrega** `definitions.FromContext(*fhirpkg.Context) (*Set, error)`.
- **Se retiran:**
  - `LoadPackages`, `LoadPackagesWith`, `ReadPackages`, `Options`, `Selection`, `SelectionResult`, `Override` y `Set.Overrides()`;
  - `Set.Selections()`;
  - la cascada propia (`resolveURL`, `statusRank` y `compareSemver`) y la ADR-009 de `fromData`.
- **Se mantienen** `R4()`, `R4B()`, `R5()`, `Load(io.Reader)` y la interfaz `searchindex.Definitions`, sin cambios.
- Es un cambio incompatible en v0 y se registra en el CHANGELOG y en el README. Hoy ningún consumidor externo usa lo que se retira.

**D6. Datos derivados, desde `fhirpkg`.**
- **Enumeración de rutas (v3, hallazgo 3).** `Model.Paths()` no sirve para enumerar, porque mezcla tablas y no lista los bindings. Las rutas se recorren desde cada tipo con `Model.ChildElements`, que da los nombres del snapshot, con `[x]` en los choices:
  - el recorrido **no entra** en un elemento con `contentReference` (`ResolvePath(p) != p`), igual que los embebidos de hoy, que solo tienen rutas del snapshot;
  - `Binding` se consulta con la ruta tal cual, con `[x]`;
  - `Cardinality`, con el nombre sin `[x]`, que es como responde `fhirpkg`. La clave de `ArrayPaths` se queda con la forma de hoy, sin `[x]`, y el test lo fija.
- **`IsArrayElement(tipo, ruta)`:** `Cardinality` con `max` distinto de 0 y de 1, sobre ese recorrido.
  - **La raíz (v5, decisión del usuario del 03-12-2026: todo dinámico desde los `StructureDefinition`):** `fhirpkg` v0.3.0 da la cardinalidad de la raíz del snapshot (`Cardinality("Patient")` da `0..*`). El recorrido incluye la raíz de cada tipo, así que `IsArrayElement("Patient", "Patient")` sigue siendo `true` como hoy y las claves de `ArrayPaths` deben coincidir exactamente con los embebidos actuales, raíces incluidas (147, 142 y 160 en R4, R4B y R5). La v4 proponía sacar las raíces; esa propuesta queda descartada.
- **`BindingSystem(ruta)`:**
  - los bindings `required` salen de `Model.Binding` sobre ese recorrido;
  - el `ValueSet` se lee con `Context.Resolve("ValueSet", vs)`, que respeta `|versión`;
  - el «sistema único» (`singleSystem`, plan 003 D2) se queda en `definitions`;
  - un `ValueSet` sin resolver da `ok = false` y queda en un test.
- **`SearchParameterByURL` y `AllSearchParameters` (v3, hallazgo 1).** El catálogo es un cierre, no una lista:
  - los ganadores de todos los tipos;
  - las candidatas de cada conflicto de código, cada una por su URL;
  - **el cierre transitivo de los componentes de los composites**: cada `component.definition` se resuelve con `Context.Resolve("SearchParameter", definition)` tal como está escrito, con `|versión` si la trae, y entra al catálogo.

  Así, un composite cuyo componente perdió un conflicto de código, o que nombra una versión que perdió la cascada de la URL, sigue resolviendo su componente.

  **Un componente que no se resuelve no es un error (v4, ronda 2, hallazgo 1).** El núcleo R5 oficial trae 18 referencias a 11 componentes que no existen; por ejemplo, `Observation-code-value-string` apunta a `Observation-value-string`. El composite entra al catálogo y el extractor lo informa en `Unsupported` («definition not found»), como hace hoy (`composite.go:52`). Un test fija esos casos de R5.
- **La lectura de `Raw`** (de `SearchParameter` JSON a `searchindex.SearchParameter`) se queda en `definitions`, la misma de hoy, movida de `packages.go`.

## 3. Alcance

**Entra:**
- D1 a D6;
- la dependencia `github.com/gofhir/fhirpkg v0.3.0`;
- el retiro de `scripts/oracle_conflicts.py` de este repo (v3, hallazgo 6). La precedencia ya no es de este repo. Lo reemplaza el **oráculo independiente de `fhirpkg`**, que se ejecuta aquí desde el módulo de la versión fijada en `go.mod`, con `go list -m -f '{{.Dir}}' github.com/gofhir/fhirpkg`. El criterio 1b compara su manifiesto contra `FromContext` y contra `Load`. No se mantiene una segunda implementación de la precedencia.

**Queda fuera:**
- los componentes de composite que apuntan a un recurso contenido (`URL#id` o `URL|version#id`, [references.html#contained](https://hl7.org/fhir/R4/references.html#contained)): `FromContext` no los agrega al catálogo, que identifica por URL, y el extractor informa el composite en `Unsupported` como componente no encontrado (ronda 2 del code review, §6.9);
- `internal/gen`, que se migra al mutator (plan 001b §6);
- el matcher (010);
- la integración en `paitoserver`: el mismo lock y catálogo para escribir y leer, la detección de cambios y el reindexado. Es la condición que bloquea el incremento del índice (§6.1, hallazgo 8; LINEAMIENTOS §4.4).

## 4. Criterio de salida y tests

1. **Traducción (`TestFromContextTranslates`)**, en R4, R4B y R5, más los escenarios con IG:
   - escenarios: los tres núcleos; CARIN BB con su lock íntegro (copiado de `testdata/r4-carin-bb.lock` de `fhirpkg`; trae US Core 3.1.1), sin y con las selecciones de los `CapabilityStatement` de servidor de CARIN BB y US Core 3.1.1; y **US Core 6.1.0** con su lock íntegro (copiado de `testdata/r4-us-core-6.1.0.lock` de `fhirpkg` v0.3.0), sin y con la selección de su `CapabilityStatement` de servidor (103 `searchParam.definition`). Todo por la API pública: `Open`, `NewContext` y `WithSelection`.
   - **US Core 6.1.0 (v5).** Ya no queda fuera: `fhirpkg` v0.3.0 reduce los duplicados de `hl7.fhir.r4.examples`, que solo difieren en la narrativa generada (su plan 007). Quedan 58 canónicos de terminología e `ImplementationGuide` sin resolver; ninguno es `SearchParameter` ni `StructureDefinition`. Si alguno de esos `ValueSet` es el de un binding `required`, `BindingSystem` da `ok = false` en esa ruta, y el test lo lista como esperado.
   - en cada tipo concreto, `SearchParameters(t)` de `FromContext` es igual, en orden y contenido, a una lectura mínima de `Context.SearchParameters(t)`: `json.Unmarshal` del `Raw`, sin código de `definitions`;
   - `Conflicts()` es igual a la traducción de la tabla de D1, hecha en el test con un `switch` propio;
   - `Unsupported` del extractor es igual con `FromContext` y con la lectura mínima.
1b. **Oráculo de `fhirpkg` (hallazgo 6):** en los escenarios del criterio 1, el manifiesto efectivo del oráculo independiente de `fhirpkg` (tipo, código y URL ganadora o sin resolver), que lee los `.tgz` sin código Go, es igual al de `FromContext` y al de `Load(Encode(...))`. Incluye la selección, el bloqueo con una sola candidata y el caso de dos versiones, que falla cerrado. Si el oráculo de `fhirpkg` no admite la selección, se extiende allá, no aquí.
2. **Casos de precedencia traducidos.** Los casos de `conflicts_synth_test.go` se reescriben como packages sintéticos `.tgz` con su lock, abiertos con `fhirpkg`. Cada caso conserva su resultado o explica el cambio con la tabla de D1. Los casos de `Options{Select}` pasan a `WithSelection`, con el mismo resultado esperado.
3. **Embebidos (D4):**
   - `make gendefs` regenera, y un test decodifica y compara contra el oro guardado antes del cambio, con la lista de diferencias de D4;
   - el test de ida y vuelta `Context → Data → Load` da `Set.Equal` con IG y selección;
   - `Load` de un `Data` cuyos `Params` contradicen la precedencia **se respeta tal cual**, sin decidir de nuevo. Un test lo fija.
4. **Sin regresión en el índice:** `make check`, `make check-packages` (dorado de los ejemplos oficiales, cobertura, metamórficos y oráculos de fechas) y `make check-hl7`.
5. **`BindingSystem` e `IsArrayElement`:** iguales a los embebidos actuales en las tres versiones, y comparados contra un lector mínimo del snapshot y del `ValueSet` en el test, en Python o en Go sin `definitions`.
6. **Composites con un componente perdedor (v3, hallazgo 1):** casos sintéticos en los que `SearchParameterByURL` sigue resolviendo el componente:
   - el componente pierde su conflicto de código;
   - el componente nombra `URL|versión` de una versión que perdió la cascada de la URL;
   - el componente no existe: el composite entra al catálogo y queda en `Unsupported` («definition not found»), como en D6 (v4, ronda 3, hallazgo 2).

   También un caso real si alguna IG lo tiene. Si no lo tiene, se registra. Además, ida y vuelta por `Load`.
7. **`make mutations` completo, sin ninguna sin detectar.** Se agregan:
   - `FromContext` pierde los parámetros de una IG;
   - la tabla de D1 intercambia dos reglas;
   - un `Step` desconocido cae en un valor por defecto;
   - se pierde el par bloqueado con una sola candidata;
   - `fromData` reordena o vuelve a decidir;
   - se pierde una candidata perdedora de `byURL`;
   - se pierde un binding o una ruta repetible;
   - `gendefs` omite un tipo.
8. `TestADRsHaveVerification` en verde, con la ADR-009 reemplazada y su verificación apuntando a los tests nuevos.
9. **Costo (v3, hallazgo 7):** antes contra después, en procesos separados, con `/usr/bin/time -l` y 5 rondas (mediana y rango). Se miden:
   - `R4()`, `R4B()` y `R5()`, cargando los embebidos;
   - la carga completa: antes `LoadPackages` y después `Open + NewContext + FromContext`, con el núcleo, con CARIN BB y con CARIN BB y selección;
   - `FromContext` solo, sobre un `Context` ya construido;
   - el heap retenido, el del `Context` vivo y el del `Set` solo, después de soltar el `Context`;
   - la extracción (`make bench`, por versión), antes contra después.

## 5. Riesgos

- **Cambio silencioso del índice.** Cubierto por los criterios 1 y 3, con su lista explícita de diferencias, y por el dorado del criterio 4.
- **Costo del `Context` completo.** Lo mide el criterio 9. `FromContext` no copia los `Raw` que no usa.
- **Dependencia nueva.** `fhirpkg` es del mismo ecosistema, público y MIT, y la carta la designa como la librería de packages. Es la única dependencia nueva, más sus dependencias indirectas, que se listan en el plan al implementar.

## 6. Registro

### 6.1 Ronda adversarial 1 (Codex, `task-mx67fv9v-ik3xp6`, 02-12-2026)

Respuesta completa en `/Volumes/dev/tmp/codex-si009-adv1.md`. El coordinador comprobó en el código cada hallazgo marcado como «Confirmado».

1. **Alta, aceptado, confirmado.** `fhirpkg` decide por el nivel más cercano antes que por `experimental`, y la ADR-009 aplica R1 (no experimental) entre todos los niveles antes que R0. Ejemplo: `Patient-x` experimental contra `Resource-x` no experimental. La prueba de Codex, corrida en `go-fhirpkg`, da `Patient-x`, y `conflicts_synth_test.go` («R1 before R0») exige `Resource-x`. **D1 no es una traducción: cambia el comportamiento. Las dos ADR fueron aprobadas por el usuario, así que la precedencia la decide él.**
2. **Alta, aceptado.** `fhirpkg.Conflict` es por `base:code`, y `searchindex.Conflict` es por tipo concreto, contando los heredados. Hay que expandir por herencia y verificar exactamente `Unsupported`.
3. **Alta, aceptado.** La selección representa `CapabilityStatement.rest.resource.searchParam.definition` (ADR-009). Un lock elige packages, no una URL por tipo y código. D2 cambia: la selección se traslada a `fhirpkg`, no se retira.
4. **Alta, aceptado, confirmado.** `Load` → `fromData` vuelve a aplicar la ADR-009 (`definitions.go:95`). Los embebidos tienen que llevar las decisiones ya tomadas, sin una segunda precedencia al leer, y probarse con `Context → Encode → Load`, incluidas las definiciones perdedoras, que siguen accesibles por URL para los composites.
5. **Alta, aceptado, confirmado.** `fhirpkg.Context` no permite listar las definiciones ni da la URL del `StructureDefinition` de cada tipo. Armar esa URL con un prefijo violaría la regla 5. Es un faltante de `fhirpkg`: va allá, con casos de especializaciones con URL fuera del patrón de HL7, bindings `canonical|version`, choices repetibles, `contentReference` y `Resource → Base` en R5.
6. **Media, aceptado, confirmado.** D3 estaba mal planteado. `extensions.r4` entra en el lock de R4B por una excepción declarada (`r4b.lock`, `exceptions`, con su motivo), no por transitividad. Sin la excepción, `Open` lo rechaza. El plan tiene que justificar cada excepción y verificar qué recursos de ese package se usan.
7. **Alta, aceptado.** El oráculo propuesto lee los parámetros que `fhirpkg` ya eligió: confirma la traducción, no la precedencia. El oráculo tiene que partir de los `.tgz` e incluir IG reales y mutaciones de selección, componentes y propagación de conflictos.
8. **Alta, aceptado.** Escritura y lectura del núcleo: la integración en `paitoserver`, con el mismo lock y catálogo, la detección de cambios y el reindexado, queda como condición que bloquea el incremento del índice (LINEAMIENTOS §4.4).
9. **Media, aceptado.** Medir en procesos separados la carga completa, la adaptación sobre un `Context` ya construido y el heap retenido, con repeticiones.

**Conclusión:** los hallazgos 1, 2, 3 y 5 son faltantes o diferencias de política de `fhirpkg`. Por la regla 10 no se rodean en `searchindex`, así que el 009 no puede empezar por este repo. Antes hace falta un incremento en `fhirpkg`: precedencia unificada, selección, conflictos por tipo concreto y acceso a los `StructureDefinition` y bindings por tipo. Le corresponde decidir al usuario.

### 6.2 Decisiones del usuario (02-12-2026)

- **Precedencia única, fusionada en `fhirpkg`:** primero la selección del llamador, después el no experimental en todos los niveles, después el nivel más cercano y después el del núcleo. Si ninguno decide, queda sin resolver. Reemplaza a la ADR-009 de este repo y a la ADR-003 §2 de `fhirpkg`.
- **Antes, un incremento en `fhirpkg`:** la precedencia, la selección, los conflictos por tipo concreto y el acceso a los `StructureDefinition` y bindings por tipo, con una versión publicada. Después se reescribe este plan (v2) sobre esa versión.

### 6.3 Reescritura v2 (03-12-2026)

`fhirpkg` v0.2.0 resuelve los hallazgos 1, 2, 3 y 5 de §6.1: la precedencia única, los conflictos por tipo concreto, `WithSelection` y `Model.Binding`. El hallazgo 4 está en D4: los embebidos ya llevan lo decidido. El 6 está en D3, el 7 en §3 y en el criterio 1, el 8 en §3 «Queda fuera» y el 9 en el criterio 9. Falta la ronda adversarial de la v2.

### 6.4 Ronda adversarial 1 de la v2 (Codex, 03-12-2026)

Ocho hallazgos, todos aceptados. Los cambios están marcados «v3». Comprobé en el código los hallazgos 1, 3, 4 y 5: `Resolve` da un solo recurso; `ChildElements` da los nombres con `[x]` y `Cardinality` responde sin `[x]`; los embebidos de hoy solo tienen rutas del snapshot; `fhirpkg` responde `SearchParameters` por los abstractos (R4: `DomainResource` y `Resource`; R5: además `CanonicalResource` y `MetadataResource`); y US Core 6.1.0 se prueba en `fhirpkg` con un `Set` parcial.

1. **Alta.** `Resolve` no da los perdedores de la cascada de la URL. Resuelto con el catálogo como cierre transitivo de los componentes, resueltos tal como están escritos (D6), y con los casos del criterio 6.
2. **Alta.** La identidad por URL pierde versiones. Resuelto con un fallo cerrado ante dos versiones de una URL en el catálogo efectivo (D1), como límite documentado con su test.
3. **Media.** `Paths()` no sirve para enumerar. Resuelto con el recorrido por `ChildElements`, sin entrar en los `contentReference`, y con `[x]` según el método (D6).
4. **Alta.** US Core 6.1.0 no se construye por la API pública. Queda fuera hasta clasificarlo con evidencia; se usa CARIN BB con su lock íntegro (criterio 1).
5. **Media.** Faltaban los abstractos. `Params` incluye los tipos abstractos de `AbstractResourceTypes()` (D4).
6. **Media.** Sin oráculo independiente aquí. Resuelto ejecutando el oráculo de `fhirpkg` desde el módulo fijado (§3 y criterio 1b).
7. **Media.** La medición no cubría la carga completa. Corregida en el criterio 9.
8. **Media.** No había una identidad del catálogo. Resuelto con `Data.Fingerprint` y `Set.Fingerprint()` (D4). Bloquear una lectura incompatible queda para `paitoserver`.

### 6.5 Ronda adversarial 2 de la v2 (Codex, 03-12-2026)

Los cambios v3 resuelven los hallazgos 2, 4, 5, 6 y 7 de §6.4. Del 6 hay evidencia: el zip del módulo v0.2.0 incluye el oráculo, admite selecciones y coincide con la API en 7 escenarios. En los 10 escenarios sondeados no aparecen dos versiones de una misma URL. Las claves de `BindingSystems` coinciden exactamente: 358, 373 y 587. Tres hallazgos nuevos, aceptados; comprobé los dos primeros en la salida de la sonda y en el código:

1. **Alta.** El cierre obligatorio de componentes rechazaría el núcleo R5 oficial, que tiene 18 referencias a 11 componentes inexistentes. Resuelto en D6: el composite queda en `Unsupported`, como hoy.
2. **Media.** El recorrido no reproduce las raíces de `ArrayPaths` (147, 142 y 160). Resuelto en D6 como cambio de contrato, que aprueba el usuario. Ningún código de producción de este repo llama a `IsArrayElement`.
3. **Alta.** La huella no cubría la expresión ni los datos derivados: dos IG con distinta `expression` daban la misma huella. Resuelto en D4: se calcula sobre el `Data` completo y `Load` la verifica.

### 6.6 Ronda adversarial 3 de la v2 (Codex, 03-12-2026)

Codex confirmó los cambios v4. Con su sonda:
- los 11 componentes ausentes de R5 corresponden a 10 composites que **ya figuran en el dorado como `Unsupported`**;
- al retirar las raíces cambian solo 147, 142 y 160 rutas, sin otras diferencias;
- la huella completa detecta, por separado, un cambio de expresión, de componente, de cardinalidad y de binding.

Hallazgos nuevos, los dos aceptados e incorporados:
1. **Media.** El JSON canónico conserva el orden de los arrays: invertir `ArrayPaths.Patient` en R5 cambia la huella sin cambiar el contenido. Se resuelve en D4 normalizando las colecciones sin orden semántico y probando con permutaciones.
2. **Baja o media.** El criterio 6 todavía decía «el componente no existe: error», contra D6. Corregido.

**No converge en sentido estricto:** la ronda 3 dejó un hallazgo medio. Por el tope de 3 rondas no se abre una cuarta. Los dos ajustes son de especificación y quedan en el plan para que el usuario decida. Codex no pudo correr Go en esta ronda porque el sandbox bloqueó el directorio temporal.

### 6.7 Aprobación y v5 (03-12-2026 y 07-12-2026)

El usuario **aprobó el plan v4** para implementarlo, con los dos ajustes de la ronda 3, y decidió dos cosas:
- **Raíces:** «debemos ser dinámicos en la carga, es decir todo a partir de los sd y seguir la implementación fhir». No se sacan: `fhirpkg` expone la cardinalidad de la raíz desde el snapshot.
- **US Core 6.1.0:** arreglar primero `fhirpkg`.

Las dos cosas se hicieron en el plan 007 de `fhirpkg`, publicado como **v0.3.0** el 07-12-2026 (PR #8 y release #9). La v5 cambia solo esas dos partes (D6 y criterio 1) y la versión de la dependencia; no cambia el diseño aprobado.


### 6.8 Implementación (07-12-2026, rama local `feat/adopt-fhirpkg`, sin commit)

Salidas en `/Volumes/dev/tmp/si009/`. Evidencia: `docs/evidence/2026-12-07-1452-mutations.md` (corrida completa, 478 mutaciones) y `docs/evidence/2026-12-07-1237-bench.md` (bench de antes).

- **Verdes:** `make check`, `make check-packages`, `make check-hl7` (exit 0) y `make golden` (diff de `testdata/` vacío).
- **Mutaciones, corrida completa:** 5 sin detectar de las 20 nuevas (`AF1` a `AF20`). Causas y correcciones, aún sin volver a correr:
  - AF11 y AF12: los detecta `TestLoadRejects`, que faltaba en `ORACLES` (agregado).
  - AF4: era equivalente, porque `fhirpkg` da siempre 2 o más candidatas, incluso con una sola URL; se reescribió para perder el par con una sola URL.
  - AF14 y AF18: tests nuevos (`definitions/composites_synth_test.go`: clausura transitiva y versionada, componente perdedor, componente ausente, `Equal` con bindings) y `TestMissingCompositeComponentIsUnsupported` (raíz).
  - **Pendiente:** repetir `python3 -I scripts/mutations.py AF4 AF11 AF12 AF14 AF18` (con `MUTATION_FRESH=1`). El sistema la detuvo por poca memoria; no se relanzó.
- **Costo (criterio 9, 5 rondas, `cost-summary.txt`):** embebidos R4/R4B/R5: 5.4/5.2/5.9 ms y 15 MB de RSS antes; 6.5/6.8/7.5 ms y 22 a 23 MB después. Carga en tiempo de ejecución: núcleo 233 ms y 18 MB antes, 256 ms y 95 MB después; CARIN BB 285 ms y 18 MB antes, 1041 ms y 368 MB después (con o sin selección). `FromContext` solo: 16 ms. Heap retenido del `Set`: 2.1 a 2.3 MB; con el `Context` vivo, 39 MB. `make bench` posterior: pendiente.
- **D4:** los conjuntos y los conflictos de los embebidos son iguales al oro; diferencias en `definitions/embedded_test.go`: orden de `SearchParameters`; raíz `Resource` como ruta repetible en R4 y R4B; 10 SearchParameter sin base ya no entran al catálogo en R4 y R4B; package `name#version`.

### 6.9 Code review, ronda 1 (Codex, 07-12-2026)

Dos hallazgos, ambos reproducidos por el coordinador (`/Volumes/dev/tmp/si009-cr1/.tmp/review_round1_test.go`).

1. **Alta, `closeComponents` (D6).** Un composite que referencia `part|draft-a` y `part`, con dos versiones de `part` sin ganadora: el Context da `ErrUnresolved` para `part`, el cierre lo saltaba, y el Set resolvía `part` a `draft-a` (que entró por la otra referencia). Corrección: las referencias que el Context no resuelve se anotan y, al terminar el cierre, si el catálogo las resolvería igual, `FromContext` falla cerrado. Test: `TestAmbiguousComponentAfterPinnedComponentFailsClosed` (los dos órdenes). Mutación `AF21`.
2. **Media, accesores (D4).** `SearchParameters`, `AllSearchParameters` y `SearchParameterByURL` compartían las slices `Base`, `Targets` y `Components` con el catálogo. Corrección: copia profunda (`cloneSP`). Test: `TestAccessorsReturnIndependentCopies`. Mutaciones `AF22` y `AF23`. Costo: `SearchParameters` corre en cada `Extract` (`extractor.go`), no una vez por `New`. Medido con `BenchmarkExtract`, 5 rondas, copia superficial contra profunda: en R4, de 102.9 a 106.3 KB/op y de 1821 a 1855 allocs/op; en R5, de 158.6 a 169.1 KB/op y de 3067 a 3116 allocs/op. El tiempo queda dentro del ruido. El usuario aceptó el costo (07-12-2026) frente a cachear en el `Extractor` (cambio de arquitectura) o documentar el contrato sin proteger la huella.

Verificación: `go test ./definitions` y los tests afectados de la raíz en verde; AF21 a AF23 detectadas (`docs/evidence/2026-12-07-1637-mutations.md`). Sin `make check` ni `make mutations` completo, a cargo del coordinador.

**Ronda 2 (Codex, 07-12-2026).** Hallazgo medio, confirmado por el coordinador: un componente `URL#id` o `URL|version#id` lo resuelve `Context.Resolve`, pero el cierre lo agregaba al catálogo con `URL` vacía; con dos composites así, `FromContext` fallaba en falso («two different definitions of version ""»). Corrección: un componente contenido (`Resolved.Fragment` no vacío, o `#` en la referencia) no entra al catálogo ni dispara el chequeo de la ronda 1; el composite queda y el extractor lo informa como «definition not found». Soportarlo queda fuera (§3). Test: `TestContainedComponentIsNotInTheCatalog` (R4, R4B y R5, ambas formas, con uno y con dos composites). Mutación `AF24`.

**Verificación de la ronda 2 (coordinador):** `make check` en verde y `make mutations` completo, las 482 detectadas (`docs/evidence/2026-12-07-1736-mutations.md`). Antes, la corrida `docs/evidence/2026-12-07-1647-mutations.md` dio `AF17` como «sin detectar» porque su ancla (`slices.Clone`) cambió con la copia profunda; se actualizó a `cloneAll` y quedó detectada (`docs/evidence/2026-12-07-1720-mutations.md`).

**Ronda 3 (Codex, 07-12-2026): converge.** Sin hallazgos de severidad media o mayor en todo el diff. Confirmó que la corrección de la ronda 2 es completa y que no reabre la de la ronda 1 (el chequeo de fallar cerrado sigue activo), con 8 sondas extra (fragmento presente o ausente, componente fijado o ambiguo).

### 6.10 Cierre (07-12-2026)

- `make check`, `make check-packages` y `make check-hl7` en verde después de la ronda 3; `testdata/` sin cambios (el dorado es igual).
- Mutaciones: las 482 detectadas (`docs/evidence/2026-12-07-1736-mutations.md`).
- `make bench` posterior: `docs/evidence/2026-12-07-1824-bench.md`, contra `docs/evidence/2026-12-07-1237-bench.md`. B/op y allocs/op de `BenchmarkExtract` coinciden con la medición de la ronda 1 (R4: 106 KB y 1854 allocs). Los ns/op de esa corrida no sirven para comparar: corrió con la máquina cargada justo después de `check-hl7` (rango de R4 de 258 a 301 µs, y `BenchmarkExtractParallel` también más lento, cosa que una copia no explica). La comparación controlada de la ronda 1, en el mismo proceso y estado de máquina, da el tiempo dentro del ruido. Queda pendiente repetir `make bench` con la máquina quieta.
- Pendientes fuera de este plan:
  - **fhirpkg:** el pico de RSS de `NewContext` con CARIN BB (368 MB contra 18 MB del cargador anterior; criterio 9). `FromContext` solo cuesta 16 ms.
  - **fhirpkg:** el `Context` no expone sus packages; `Data.Packages` sale de los ganadores.
  - Con el lock de US Core 6.1.0, cuatro bindings required a `|4.0.1` quedan sin sistema (`ok=false`). Revisar si es un defecto de fhirpkg o de la guía antes de reportarlo.
  - Soportar componentes contenidos (§3).
- Sin commit: la rama local `feat/adopt-fhirpkg` espera el pedido del usuario.
