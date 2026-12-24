# Plan 011 — Búsqueda entre recursos (`searchindex/query`)

**Estado:** v4, después de las tres rondas adversariales (Codex: 10, 9 y 6 hallazgos; §6.2 a §6.4). La tercera no convergió y el usuario decidió aplicar sus resoluciones sin ronda 4 (20-12-2026). Sin código.

**Fuentes:**
- `NUCLEO.md` §2 y §10.
- `nucleo/LINEAMIENTOS.md`:
  - §3: la librería es dueña del modelo de consulta y del matcher en memoria, que es el oráculo de la tajada 3;
  - §4.6: el núcleo traduce a SQL las cadenas y `_has` con `EXISTS` anidados que comparan tipo e id en cada eslabón, y lee los compartimentos de la `CompartmentDefinition` de la versión cargada;
  - D-3.3: cadena con varios destinos.
- `nucleo/revision/06-busqueda.md`: §2.4 (defectos del legacy), §2.5 (casos borde que se conservan), §3 (especificación) y §5 (tomar, mejorar o descartar).
- Plan 010: §1, D4 (cada parámetro termina en `Filters`, `Unknown` o `Errors`), D8 (`Match`) y su cierre (§7).
- La especificación:
  - R4 `search.html`: §3.1.1.2 (compartimentos), §3.1.1.4.12 (reference), §3.1.1.4.15 (cadenas) y §3.1.1.4.16 (`_has`);
  - R5 `search.html`: §3.2.1.2.3, §3.2.1.6.5 y §3.2.1.6.6;
  - `compartmentdefinition.html` de cada versión.

**Decisiones del usuario (19-12-2026):**
- **D-3.3:** una cadena sin tipo, sobre una referencia con varios destinos, busca en todos los destinos que tienen el parámetro. Si ninguno lo tiene, es un error.
- **Dos etapas:**
  - **011a:** cadenas, `_has` anidado y compartimentos;
  - **011b:** `_include` y `_revinclude` con `:iterate`, `_sort`, `near` y la versión parcial de un canonical.
  - Este plan detalla la 011a. La 011b tendrá su propio plan, con su ronda adversarial, cuando cierre la 011a.

## 1. Revisión previa

### 1.1 El legacy (`gofhir/server`, congelado)

La revisión 06 cubre el código. Lo que toca a la 011a:

**Se descarta:**
- La inferencia del destino de una cadena por una lista de preferencia (`parser.go:1199`): nombres de recurso en el código y pérdida de coincidencias.
- Los eslabones intermedios sin comparar el tipo (`search_builder_chained.go:37-52`).
- El compartimento sin `target_type` (`search_builder.go:540`) y las `CompartmentDefinition` de R4 embebidas para todas las versiones (`internal/compartment/compartment.go:19-31`).
- El `_has` sin anidar (`parser.go:1251`) y las tres copias del parseo de valores.

**Se conserva** (06 §2.5): el modificador vale lo mismo dentro de una cadena que fuera (`subject:Patient.gender:not=male`).

### 1.2 La especificación

Texto leído el 18-12-2026.

**Cadenas** (R4 §3.1.1.4.15 y R5 §3.2.1.6.5, mismo texto):
- «This can be done recursively, following a logical path through a graph of related resources, separated by `.`».
- «Note that chained parameters are applied independently to the target resource». El ejemplo `Patient?general-practitioner.name=Joe&general-practitioner.address-state=MN` «may return Patients cared for by Joe from CA and Jane from MN».
- Ante varios destinos, el texto solo propone calificar el tipo: «it's necessary to limit the search to a particular type», con el ejemplo `subject:Patient.name=peter`. No dice si buscar en todos ni si rechazar: lo decidió el usuario (D-3.3).
- R5 agrega: «chained search parameters are not intended to work with search modifiers».

**`_has`** (R4 §3.1.1.4.16, R5 §3.2.1.6.6):
- Admite OR: `_has:Observation:patient:code=123,456`.
- Admite varios `_has`: «each _has parameter is processed independently of other _has parameters».
- Se anida: `_has:Observation:patient:_has:AuditEvent:entity:user=MyUserId`.
- R5 tiene una forma mixta: `patient._has:Group:member:_id=102`.
- R5: «reverse-chained search parameters are not intended to work with search modifiers».

**Recursos contenidos:**
- R4 §3.1.1.5.5: «A chained condition will be evaluated inside contained resources».
- R5 §3.2.1.7.8.4: «chained parameters will be evaluated inside contained resources».
- El ejemplo, en las dos versiones: `MedicationRequest?medication.ingredient-code=abc` devuelve la MedicationRequest cuyo Medication contenido tiene ese ingrediente. El contenido mismo no es resultado.

**Referencias versionadas** (R4 §3.1.1.4.13, R5 §3.2.1.6.2, mismo texto):
- «the criteria should ideally be evaluated against the version referenced, but most systems will not be capable of this»;
- «search is only defined to function against the current version of a resource»;
- «Where a search does not act on the referenced version, search results SHOULD contain a OperationOutcome with a warning».

**Varios tipos con el mismo id** (R4 §3.1.1.4.12 y §3.1.1.4.15, R5 §3.2.1.6.5): «Servers SHOULD reject a search where the logical id refers to more than one matching resource across different types».

**Compartimentos:**
- R4 §3.1.1.2: `GET [base]/Patient/[id]/[type]?parameter(s)`.
- R5 §3.2.1.2.3 admite `*` como `[type]`.
- La regla de pertenencia, en las páginas de cada `CompartmentDefinition` (R4B y R5): «A resource is in this compartment if the nominated search parameter (or chain) refers to the patient resource that defines the compartment».
- `resource.param` (R5 §5.7.4): «Search Parameter Name, or chained parameters».
- `{def}` no aparece en el texto: es el valor de los packages para «el recurso que define el compartimento». Se lee de las instancias (§1.3).
- Los tipos sin `param` no pertenecen.
- **Pacientes enlazados, la diferencia entre versiones:**
  - R4 §5.6.2 y R4B: «When a patient is linked to another patient, all the records associated with the linked patient are in the compartment associated with the target of the link»;
  - R5: «the records associated with the linked patient resource will not be returned as part of the compartment search» y hacen falta otras búsquedas.

### 1.3 Mediciones en los packages (18-12-2026)

Sonda `/Volumes/dev/tmp/si010/probe011.py`; el test del repo lo reproduce en el paso 7.

| | R4 | R4B | R5 |
| --- | --- | --- | --- |
| Parámetros reference | 476 | 483 | 470 |
| … con más de un destino | 265 | 252 | 266 |
| … sin `target` | 3 | 18 | 1 |
| `CompartmentDefinition` en el núcleo | 6 | 6 | 6 |
| Tipos en el compartimento Patient | 145 | 140 | 157 |
| `{def}` en Patient | no | no | sí |
| `{def}` en Encounter, RelatedPerson y Practitioner | sí | sí | sí |
| Recursos en los ejemplos oficiales | 5.308 | 2.840 | 2.822 |
| Referencias `Tipo/id` de los ejemplos que apuntan a otro ejemplo | 12.567 de 27.529 | 2.211 de 3.600 | 2.366 de 3.730 |
| … pares distintos (recurso de origen, destino) | 6.517 | 1.237 | 1.366 |
| … dentro de un Bundle | 661 | 886 | 887 |
| Filas de Patient con `param` | 66 | 66 | 73 |
| `param` de su propia fila en cada compartimento | Patient: `link`; Encounter, RelatedPerson y Practitioner: `{def}`; Device: ninguno | igual que R4 | Patient: `{def}` y `link`; el resto igual |
| `SearchParameter.chain` no vacío | solo `example-reference` (`name`, `identifier`) | ídem | ídem |
| `param` que no resuelve en una `CompartmentDefinition` | ninguno | ninguno | 1, en la de ejemplo (`CommunicationRequest.sender`) |

Las cifras de pares y Bundles son de Codex (ronda 1, §6.2), y las demás, de mis sondas. Todas se reproducen con las sondas del paso 7.

**Dos `CompartmentDefinition` con `code` Device:** `CompartmentDefinition-device` (con 145, 140 o 157 recursos) y `CompartmentDefinition-example` (2). Por eso el código no identifica un compartimento; el canonical sí, y es lo que declara `CapabilityStatement.rest.compartment`.

**Solo Patient tiene una referencia, no `{def}`, en su propia fila** (`link`). La regla de los pacientes enlazados se escribe sobre esa forma de los datos, sin el nombre Patient (D7).

### 1.4 Otras librerías

**fhirpkg v0.3.0 alcanza.**
- `Context.Resolve(resourceType, canonical)` resuelve una `CompartmentDefinition` por el canonical que da quien llama, y distingue lo que no existe de lo que no se pudo resolver.
- `cmd/gendefs` abre el `Set`, así que puede recorrer las `CompartmentDefinition` de los packages para los datos embebidos.
- No hace falta cambiar fhirpkg (la v1 lo creía; Codex, hallazgo 10).

## 2. Decisiones de diseño

**D1. Modelo.** `Filter` gana dos campos opcionales, excluyentes entre sí y con `Values` y `Missing`:

```go
// Chain: el parámetro es una referencia y la condición se aplica a su destino.
type Chain struct {
	Targets []ChainTarget // uno por tipo destino que tiene el parámetro siguiente (D-3.3)
}
type ChainTarget struct {
	ResourceType string
	Next         Filter // a su vez puede ser una cadena o un _has
}

// Has: _has:Type:param:...
type Has struct {
	ResourceType string
	Param        searchindex.SearchParameter // reference sobre ResourceType
	Next         Filter
}
```

- `Filter.Param` de una cadena es la referencia. `Filter.Modifier` es vacío o un tipo (`TypeModifier`).
- `Query` gana `Compartment *Compartment` (D7).
- **El invariante D4 del 010 se mantiene:** cada parámetro de la entrada termina en exactamente uno de `Filters`, `Unknown` o `Errors`. Una cadena o un `_has` es un solo parámetro, con un solo destino, aunque tenga varios tipos y niveles.
- `ErrNotInThisIncrement` queda solo para lo de la 011b.

**D2. Parseo de cadenas.**
- **Gramática:** `ref[:Type].resto`, donde `resto` es un parámetro del destino, otra cadena o un `_has` (la forma mixta de R5, `patient._has:Group:member:_id=102`). Se parte por el primer `.`, y `resto` se parsea con el mismo `parser.param` contra el tipo destino.
- **Forma mixta:** cuando `resto` es un `_has`, los destinos candidatos no se eligen por el código siguiente, porque `_has` no es un código (en R4 no tiene `SearchParameter`). Se eligen por la referencia inversa: los `Targets` de `ref` que están entre los `Targets` del `param` del `_has` (Codex, ronda 2, hallazgo 5). Test en R4.
- **`_has` va antes que la búsqueda del código.** El despacho reconoce `_has:` antes de buscar el código entre los parámetros, en el primer nivel y en el `resto`. En R4 `_has` no tiene `SearchParameter`; en R4B tiene uno `string` sin expresión, y en R5 uno `special` sin expresión (Codex, hallazgo 4). Que esté o no en el package no cambia la gramática.
- **Los destinos:**
  - con `:Type`, solo ese, que tiene que estar en `Targets`;
  - sin tipo, cada tipo de `Targets` que define el código siguiente (D-3.3);
  - **si ninguno lo define, es un error del parámetro** (`ErrInvalidValue`, un `KeyError` en su posición), como decidió el usuario. No va a `Unknown`, porque `Match` ignora lo desconocido y la cadena desaparecería sin aviso (Codex, hallazgo 4).
- **Una referencia sin `target`** (3, 18 y 1 parámetros) no se puede encadenar. Da `ErrUnsupportedParameter`.
- **`SearchParameter.chain` no restringe.** R4: «Systems are not required to list all the chain names they support»; R5: «Not all systems will declare chain values», con la gramática de `*`, el punto final y las rutas. Es una declaración de lo que un sistema soporta, como el CapabilityStatement, no una regla de validez. La librería no lo usa, y el núcleo puede declararlo. Queda en la ADR-012 (Codex, ronda 1, hallazgo 5, y ronda 2, hallazgo 2).
- **Un error en cualquier destino es error del parámetro.** Por ejemplo, un modificador que un destino no admite.
- **Modificadores dentro de la cadena:**
  - el último eslabón acepta los modificadores de su tipo y versión (ADR-010), como fuera de la cadena (06 §2.5);
  - el texto de R5, «not intended to work with search modifiers», no es SHALL NOT; la decisión va en la ADR-012;
  - en un eslabón intermedio solo vale `:Type`, y cualquier otro modificador da `ErrInvalidModifier`.
- **Profundidad:** la librería no la limita; `Filter` expone la profundidad para que el núcleo ponga su tope.

**D3. Parseo de `_has`.**
- **Gramática:** `_has:Type:param:resto`, donde `resto` es un parámetro de `Type`, otro `_has` o una cadena.
- **Validación:** `Type` tiene que tener `SearchParameter`, y `param` tiene que ser una referencia de `Type` cuyos `Targets` incluyan el tipo consultado. Si no, `ErrInvalidValue` con la causa.
- **Ejemplos de los tests:** los de la especificación, con los códigos que existen en cada versión. `AuditEvent.user` no existe en ninguna; el de R5 usa `agent`, que existe en las tres (Codex, hallazgo 4).

**D4. Identidad y otros recursos.**
- **La identidad del recurso juzgado** la da quien llama: `Match(res, q, Identity(tipo, id))`. No se deduce del índice: leer `_id` sería escribir un código en el código, y un error de extracción no puede pasar por una identidad ausente (Codex, hallazgo 7). Sin `Identity`, un `_has`, un compartimento o un `{def}` dan `ErrNoIdentity`.
- **Los otros recursos** entran por una interfaz, como la terminología en el 010:

```go
type Resources interface {
	// Get: el recurso Type/id de este servidor. version vacía es la actual.
	// Si se pidió una versión y no la tiene, devuelve la actual con Fallback.
	Get(ctx context.Context, resourceType, id, version string) (Found, error)
	// Referencing: las versiones actuales de los recursos de resourceType
	// cuyo param referencia a targetType/targetID, en forma relativa o absoluta
	// con alguna de las bases. Incomplete dice si alguno de ese tipo tiene una
	// advertencia incomplete en param: su ausencia en la lista no es segura.
	Referencing(ctx context.Context, resourceType, param, targetType, targetID string, base []string) (Referrers, error)
}

type Identified struct {
	Type, ID, Version string
	Result            searchindex.Result
}
type Found struct {
	Exists   bool
	Resource Identified // con Version, la versión devuelta
	Fallback bool       // se pidió otra versión y no la había: es la actual
}
type Referrers struct {
	Resources  []Identified
	Incomplete bool
}
```

- **Contrato de identidad:** cada recurso que devuelve `Resources` lleva su tipo, id y versión. Un `_has` anidado juzga cada referente con **su** identidad, no con la del recurso de afuera (Codex, ronda 2, hallazgo 9).
- **Localidad en la búsqueda inversa:** `Referencing` recibe `Query.Base`. Una misma URL absoluta puede ser local para una consulta y externa para otra, igual que en la dirección directa del 010 (Codex, ronda 2, hallazgo 6). Test: un mismo repositorio con dos configuraciones de `Base`.

  - Sin `WithResources`, un recorrido que necesita salir del recurso (una cadena hacia otro recurso del servidor, un `_has` sobre un destino del servidor o la regla de los enlazados, D7) da `ErrNoResources`, que nunca se confunde con un `false`. Un recorrido que solo pasa por contenidos no lo necesita (D5b; Codex, ronda 3, hallazgo 5).
  - `query.NewMemoryResources` es la implementación en memoria, con índice inverso y versiones. La usan los tests y los oráculos, **pero no para calcular el esperado** (§4.2).
  - **El núcleo sobre PostgreSQL** no implementa `Resources` para buscar. Traduce la `Query` a `EXISTS` anidados (LINEAMIENTOS §4.6), y `Resources` solo le sirve para juzgar un recurso suelto (condicionales, suscripciones). La interfaz no se diseña para ejecutar búsquedas grandes (Codex, hallazgo 7).

**D5. Semántica de una cadena.**
- **Cuándo casa:** si alguna entrada de la referencia, en el recurso, apunta a un recurso que casa con `Next`, de un tipo que está en los destinos. El recurso apuntado puede ser:
  - de este servidor: una referencia relativa, o absoluta con `Base` (la regla `local` del 010);
  - **contenido** (`#id`): se resuelve dentro del recurso que lo contiene (D5b).
- **Independencia:** cada filtro de la cadena es independiente de los otros (§3.1.1.4.15, el ejemplo de Joe y Jane).
- **Lo que no se puede seguir:** una referencia externa, lógica (`identifier`) o colgante no casa. Tampoco, en el 011a, una referencia a un contenido de otro recurso (`Observation/123#pat`, que R5 §2.1.3.0.10 permite y R4 no menciona): la ADR-002 la clasifica como desconocida, y soportarla cambia esa gramática, así que va en un incremento propio (Codex, ronda 3, hallazgo 4). Test que lo documenta en R5. No es un `false` certificado sino un dato que no está: es **política documentada** en la ADR-012 (Codex, hallazgo 1). Un servidor que resuelva URL externas lo hace en su `Resources`.
- **Referencias versionadas:**
  - se pide esa versión a `Resources.Get`;
  - si la implementación no la tiene, juzga la actual y `Match` lo informa con `WithNotes(func(Note))`, para que el núcleo emita el `OperationOutcome` con el aviso (SHOULD, §3.1.1.4.13; Codex, hallazgo 6);
  - `NewMemoryResources` guarda versiones, así que los tests cubren las dos ramas, con resultados opuestos entre la versión histórica y la actual.
- **Completitud:**
  - si la referencia del recurso es indeterminada (advertencia incomplete), o algún destino da `ErrIndeterminate`, el filtro es indeterminado;
  - un `true` seguro gana: el OR ya es verdadero.
- **`:not` y `:missing` dentro de la cadena** se juzgan en el destino: `subject:Patient.gender:not=male` es «tiene un sujeto cuyo género no es male» (06 §2.5).
- **El mismo id en varios tipos** (SHOULD reject, §1.2) se refiere a una consulta por `[id]`. `Match` juzga un recurso y no ve si el id se repite entre tipos en el servidor, así que rechazarlo es del núcleo, al planificar. Queda en la ADR-012 con un test que documenta que la librería no lo rechaza.

**D5b. Recursos contenidos.** Para seguir `#id`, el índice tiene que tener los valores de los contenidos.
- **`Extract` indexa cada recurso contenido** con los parámetros de su tipo, en `Result.Contained`, por id local y con su tipo y sus advertencias.
- No se agregan al índice del contenedor: no son resultados de búsqueda (§3.1.1.5.5).
- **Desde un contenido, `#` es el contenedor y `#x` un hermano** (R5 §2.1.3.0.10, References). La resolución guarda el recurso que contiene durante todo el recorrido, en la extracción y en el matcher. Un camino que solo pasa por contenidos no necesita `Resources` (Codex, ronda 2, hallazgo 4). Test sin `WithResources`.
- **Índices viejos:** `Result` gana también `ContainedIndexed`. Un `Result` guardado antes de este cambio no tiene ninguno de los dos campos. Con `ContainedIndexed` falso, una referencia `#id` da `ErrIndeterminate`, nunca un `false` (Codex, ronda 2, hallazgo 7). Con `ContainedIndexed` verdadero, un `#id` que no está en `Contained` es una referencia colgante.
- **Es un cambio de la escritura:** `Result` gana dos campos y paitoserver tendrá que guardarlos o reextraer. Va en la ADR-012 y en `README.md` (contrato de `Extract`).
- Se mide RSS y tiempo de `Extract` antes y después con `make bench`.
- `_contained` y `_containedType` (devolver los contenidos como resultados) siguen fuera.

**D6. Semántica de `_has`.**
- **Cuándo casa:** el recurso `T/i` (su `Identity`) casa si algún `X` de `Type`, en `Resources.Referencing(Type, param, T, i)`, casa con `Next`.
- **Sobre un destino contenido** (por ejemplo, `Encounter?patient._has:Group:member:_id=102` con `patient` = `#p`), el `_has` no llama a `Referencing`: un contenido no tiene identidad en el servidor, y `Patient/p` sería otro recurso. Solo cuentan las referencias dentro del mismo contenedor (el contenedor y los hermanos, R5 §2.1.3.0.10), con su resolución de D5b (Codex, ronda 3, hallazgo 3). Test negativo: `Group/102` referencia a un `Patient/p` suelto y no casa.
- **Completitud:**
  - si ninguno da verdadero, y algún candidato da indeterminado o `Referrers.Incomplete` es verdadero, el resultado es indeterminado;
  - si no, es falso.
- **Cada `_has` es independiente** (§3.1.1.4.16), y el OR va dentro de `Next`.

**D7. Compartimentos.**
- **Cómo se pide:** `Parse(..., InCompartment(def, id))`.
  - `def` es una `searchindex.CompartmentDefinition` (`URL`, `Code` y, por tipo, la lista de `param`). Guarda el canonical con que se resolvió, porque la regla de los enlazados depende de él y no de las filas (Codex, ronda 3, hallazgo 2).
  - Quien llama la obtiene por canonical: `definitions.Set.Compartment(url)` para los datos embebidos, o `definitions.CompartmentFromContext(c, url)` con `fhirpkg.Context.Resolve`.
  - **`Definitions` no cambia**, y no se rompe ninguna implementación externa (Codex, hallazgo 10).
- **Validación en `Parse`:** cada `param` del tipo consultado se parsea como un parámetro, cadena incluida (`resource.param` admite «chained parameters»).
  - Uno que no resuelve, o cuya referencia final no puede apuntar al tipo del compartimento (por ejemplo, `Encounter.part-of` en el de Patient), da `ErrInvalidCompartment`. Nunca se salta en silencio (Codex, ronda 1, hallazgo 3, y ronda 2, hallazgo 8).
  - Si el tipo consultado no tiene fila con `param`, da `ErrNotInCompartment`.
- **Solo versiones actuales.** «the assignment of resources to compartments is only based on the current version of any of the resources involved» (R4 §5.6.3.3; R5, «Using Compartments»). Cada salto de un `param` encadenado se resuelve contra el recurso actual: la versión de la referencia se ignora y no hay fallback ni `Note` (Codex, ronda 2, hallazgo 1). Test: un Encounter que cambió de paciente, con esperados opuestos entre su versión histórica y la actual.
  - **El recurso juzgado también es el actual.** Es una precondición del contrato de `Match` con un compartimento, como de toda búsqueda («search is only defined to function against the current version»): quien llama pasa el índice de la versión actual. La librería no puede saberlo desde el índice; va en la ADR-012 y en la documentación de `InCompartment`, con un test que fija que se juzga el `res` recibido (Codex, ronda 3, hallazgo 1).
- **Pertenencia del recurso al compartimento de `C/id`** (con `Identity`):
  - alguno de los `param` de su tipo referencia a `C/id`, comparando tipo e id (06 §2.4.3); con un `param` encadenado, por D5, pero con versiones actuales;
  - o su lista trae `{def}`, el tipo es `C` y su identidad es `C/id`.
- **Los enlazados en R4 y R4B.** El texto es propio del compartimento Patient («When a patient is linked to another patient…»). No se deduce de la forma de los datos: una guía podría nombrar en su propia fila otra referencia al mismo tipo, como `Encounter.part-of`, que no tiene esa semántica (Codex, ronda 2, hallazgo 3).
  - Es una excepción a la regla 5: el canonical del compartimento Patient núcleo y la familia, en `adr001.go`, con la ADR-012 citando R4 §5.6.2 y la página de R5.
  - La regla: un recurso pertenece también al compartimento de `C/id` si está en el de algún `C/x` cuyo recurso actual referencia a `C/id` por el `param` de la propia fila de `C`.
  - **Un solo nivel** es mi lectura del texto («linked to another patient»), registrada como interpretación.
  - Necesita `Resources.Referencing`. En R5, la regla no aplica.
  - Tests:
    - dos pacientes enlazados y una Observation del enlazado, con esperados opuestos en R4 y R5;
    - tres pacientes en cadena, para fijar el nivel único;
    - una `CompartmentDefinition` de guía con `Encounter.part-of` en su propia fila, que no hereda nada;
    - las filas del compartimento Patient núcleo copiadas bajo otra URL, con esperados opuestos (la regla va por el canonical, no por `Code` ni por las filas).
- **`{def}` es un literal de los packages:** va en `adr001.go`, con su fila en la ADR-001.
- La pertenencia se combina con AND con los filtros.

**D8. Datos de compartimentos.**
- `make gendefs` agrega a los datos embebidos las `CompartmentDefinition` de los packages, recorriendo el `Set`, con la huella.
- El literal `CompartmentDefinition` (tipo de recurso) va en `adr001.go`, regla 5 (Codex, hallazgo 10).

**D9. Sin dependencias nuevas.** fhirpkg sigue en v0.3.0.

**D10. Excepciones a la regla 5, en `adr001.go` y en la ADR-012**, con la cita y un test por forma:
- `{def}`, `CompartmentDefinition` y el canonical del compartimento Patient núcleo (regla de los enlazados, D7);
- la gramática de la especificación: `_has`, el separador `.` y el `:Type` de un eslabón.

## 3. Alcance

**Entra en la 011a:**
- `Parse`: cadenas de cualquier profundidad con D-3.3 y `SearchParameter.chain`, `_has` anidado, la forma mixta, e `InCompartment` con validación.
- `Match`: D5, D5b, D6 y D7, con `Identity`, `Resources`, `NewMemoryResources`, `WithNotes`, `ErrNoResources` y `ErrNoIdentity`.
- `Extract`: `Result.Contained` (D5b).
- `CompartmentDefinition` en los datos embebidos y en `FromContext`.
- La ADR-012 (cadenas, `_has`, contenidos y compartimentos), y la ADR-001, la ADR-010 y el `README.md` actualizados.

**Fuera:**
- `_include` y `_revinclude`, `_sort`, `near` y la versión parcial de un canonical: van a la 011b.
- La paginación, el traductor a SQL, los topes de profundidad, el rechazo del mismo id en varios tipos, la búsqueda de sistema con `_type` y la de compartimento con `*`: son del núcleo.
- `_contained`, `_containedType`, `_filter`, `_list`, `_text`, `_content` y `_query`: fuera, con error.

## 4. Criterio de salida y tests

**Criterios:**

1. **Casos a mano** (`TestSpecChain*`, `TestSpecHas*`, `TestSpecContained*`, `TestSpecCompartment*`), en R4, R4B y R5, con la sección citada. Incluyen:
   - el ejemplo de Joe y Jane;
   - D-3.3 con un parámetro de varios destinos, donde solo uno define el código siguiente, y el error cuando ninguno lo define;
   - `SearchParameter.chain`;
   - `:Type` en un eslabón intermedio, y la cadena de tres niveles con ids repetidos entre tipos (06 §2.4.2);
   - `_has` anidado (con `agent`), la forma mixta, `_has` con OR, dos `_has` independientes, y claves repetidas con una sola disposición por parámetro (D4 del 010);
   - el ejemplo de `medication.ingredient-code`, con dos contenedores que repiten `#m1` y solo uno con el ingrediente;
   - el compartimento con un id repetido en otro tipo, `{def}` presente o ausente según la versión, y los enlazados con esperados opuestos en R4 y R5;
   - referencias externas, lógicas, colgantes y versionadas, con el `Note` del fallback y resultados opuestos entre la versión histórica y la actual;
   - la completitud propagada, también por `Referrers.Incomplete`;
   - `:missing=true` en el destino, por separado con un destino sin el campo y con una referencia colgante.

2. **Oráculo independiente sobre los ejemplos oficiales y los generados** (`TestChainOracle`).
   - **Las aristas esperadas** (qué referencia apunta a qué recurso, contenidos incluidos) se leen del JSON con los oráculos de fuente, sin `Extract` ni `NewMemoryResources` (Codex, hallazgo 8).
   - **La relación esperada** reduce cada consulta nueva a consultas de un solo recurso, juzgadas por los oráculos del 010:
     - cadena: `R ∈ ref.p=v` si y solo si existe una arista de `ref` de `R` a un `T` que está en `p=v`;
     - `_has`: `R ∈ _has:X:p:q` si y solo si existe un `X` con una arista de `p` a `R` y `X` en `q`;
     - compartimento: `R` está en `C/id` si y solo si tiene un camino de aristas por algún `param` (directo o encadenado) a `C/id`, o `{def}` con identidad `C/id`, o, en R4 y R4B, la regla de los enlazados. Los compartimentos núcleo solo tienen filas directas, así que las encadenadas se ejercitan con una `CompartmentDefinition` sintética (Codex, ronda 3, hallazgo 6).
   - **Positivos:** las aristas entre ejemplos (§1.3).
   - **Negativos:** certificados, con valores que ningún destino tiene.
   - **Cobertura:** el oráculo informa las aristas usables por tipo de origen y parámetro, y el criterio fija pisos por versión a partir de esa medición, antes de implementar (Codex, hallazgo 9).

3. **Metamórficos:**
   - `?a&b ⊆ ?a`;
   - `ref.p=v` con D-3.3 es igual a la unión de `ref:T.p=v` sobre cada destino `T`;
   - reordenar los parámetros no cambia nada;
   - partir un OR en dos consultas y unir los resultados, **salvo con `:not`**, cuya lectura con OR cambia por versión (D7 del 010; Codex, hallazgo 8).

4. **Ida y vuelta del `Result` serializado:** un `Result` guardado antes del 011 (sin `Contained` ni `ContainedIndexed`) y uno nuevo, cada uno con su esperado explícito para `#id` (`ErrIndeterminate` o el valor). El dorado no basta: resume solo la extracción de primer nivel (Codex, ronda 3, hallazgo 6).

5. **Fuzzing:** `FuzzParse` con la gramática recursiva, y `FuzzMatch` con un `MemoryResources` chico.

6. **Mutaciones**, antes del review y todas detectadas:
   - quitar el tipo en un eslabón;
   - quedarse con el primer destino;
   - mandar a `Unknown` una cadena sin destino;
   - la forma mixta con los destinos elegidos por el código siguiente;
   - `#` resuelto como un contenido y no como el contenedor;
   - `ContainedIndexed` falso leído como «sin contenidos»;
   - `Referencing` sin `Base`;
   - un salto de compartimento con la versión histórica;
   - la regla de los enlazados aplicada a otro compartimento;
   - un `_has` anidado con la identidad de afuera;
   - `:not` aplicado fuera de la cadena;
   - el `_has` que ignora `param`;
   - `Incomplete` ignorado;
   - un contenido resuelto en otro contenedor;
   - el compartimento sin tipo;
   - `{def}` siempre o nunca;
   - los enlazados en R5, o no en R4;
   - un `param` del compartimento que no resuelve, saltado;
   - una referencia externa seguida como local;
   - el fallback de versión sin `Note`;
   - `ErrNoResources` o `ErrNoIdentity` como `false`;
   - un indeterminado como `false`;
   - `ErrNoResources` en un camino solo por contenidos;
   - un `_has` sobre un contenido resuelto con `Referencing`;
   - una referencia `Tipo/id#x` seguida;
   - la regla de los enlazados elegida por `Code` o por las filas en vez de por `URL`.

7. **Verificación final:**
   - `make check`, `make check-packages`, `make check-hl7` y `make mutations` en verde;
   - el dorado de `Extract` cambia solo por `Contained`, revisado en el diff;
   - el comportamiento del 010 sin cambios.

## 5. Riesgos

- **Costo:** el índice inverso deja `_has` lineal, y `Contained` agrega trabajo a `Extract`. Se mide RSS y tiempo (`make bench`) antes de agregar nada a `check-packages`.
- **`Result.Contained` cambia el contrato de escritura:** paitoserver tiene que guardarlo para resolver cadenas en SQL. Se avisa en su backlog al cerrar.
- **La interfaz `Resources`** no es el camino de búsqueda del núcleo (D4). Si el núcleo la necesitara para otra cosa, se revisa entonces.

## 6. Registro

### 6.1 Revisión previa (18-12-2026)

Hecha con la revisión 06 y la lectura de la especificación (§1). Sin código de `server` nuevo que leer: la 06 ya dejó tomar, mejorar o descartar con líneas citadas.

### 6.2 Ronda adversarial 1 (Codex, 19-12-2026)

Diez hallazgos, ocho altos. Cada uno verificado contra la especificación (citas en §1.2) o con una sonda sobre los packages (§1.3).

1. **Alto, aceptado.** Las cadenas se evalúan dentro de los recursos contenidos (R4 §3.1.1.5.5, R5 §3.2.1.7.8.4). → D5 y D5b: `Result.Contained`.
2. **Alto, aceptado.** En R4 y R4B los registros de un paciente enlazado están en el compartimento del destino del enlace; R5 lo cambió. → D7, `linkedCompartments` por familia.
3. **Alto, aceptado en parte.** Los `param` de las `CompartmentDefinition` núcleo resuelven todos y son referencias (sonda); solo la de ejemplo de R5 tiene uno que no resuelve. La validación y las cadenas en `param` sí hacían falta. → D7.
4. **Alto, aceptado.** Una cadena sin destino iba a `Unknown`, contra la decisión del usuario. `_has` tiene que despacharse antes de buscar el código. El ejemplo usaba `user`, que no existe. → D2 y D3.
5. **Alto, aceptado en parte.** Se respeta `SearchParameter.chain` (D2). El SHOULD reject del mismo id en varios tipos no se puede juzgar sobre un recurso suelto: queda para el núcleo, documentado (D5).
6. **Alto → medio, aceptado en parte.** La especificación no obliga a evaluar la versión («should ideally»), pero el aviso es SHOULD. → D5: versión pedida y `Note` del fallback.
7. **Alto, aceptado.** `Referencing` no podía certificar una ausencia, y la identidad no puede salir de `_id`. → D4 (`Identity`, `Referrers.Incomplete`) y D6. El camino de PostgreSQL es el SQL, no `Resources`.
8. **Alto, aceptado.** El esperado no puede usar `NewMemoryResources`, y partir un OR no vale con `:not`. → §4.2 y §4.3.
9. **Medio, aceptado.** La cobertura se informa por origen y parámetro, con pisos medidos. → §1.3 y §4.2.
10. **Medio, aceptado.** `Context.Resolve` alcanza: no hace falta cambiar fhirpkg ni la interfaz `Definitions`. → §1.4, D7 y D8.

### 6.3 Ronda adversarial 2 (Codex, 19-12-2026)

Nueve hallazgos: siete altos y dos medios. Verificados con el código (`query/match.go`, `index.go`) y con el texto de la especificación. Las citas de §5.6.3.3 y de References §2.1.3.0.10 vienen de un resumen de la página y se confirman palabra por palabra en el paso 5.

1. **Alto, aceptado.** La pertenencia a un compartimento solo considera versiones actuales. → D7.
2. **Alto, aceptado en parte.** `SearchParameter.chain` es una declaración, no una restricción (R4: «Systems are not required to list all the chain names they support»). En vez de implementar la gramática de R5, D2 deja de usarlo. → D2.
3. **Alto, aceptado.** La regla de los enlazados no se puede deducir de la forma de los datos. → D7, excepción con ADR sobre el canonical del compartimento Patient.
4. **Alto, aceptado.** Desde un contenido, `#` es el contenedor y `#x` un hermano. → D5b.
5. **Alto, aceptado.** En la forma mixta, los destinos se eligen por la referencia inversa. → D2.
6. **Alto, aceptado.** `Referencing` necesita `Base`. → D4.
7. **Alto, aceptado.** Un índice viejo no certifica la ausencia de contenidos. → D5b, `ContainedIndexed`.
8. **Medio, aceptado.** La referencia final del `param` tiene que poder apuntar al tipo del compartimento. → D7.
9. **Medio, aceptado.** Contrato de identidad en `Found` y `Referrers`. → D4.

### 6.4 Ronda adversarial 3, la última (Codex, 20-12-2026)

No convergió: cuatro hallazgos altos y dos medios. Codex da por resueltos los hallazgos 2, 5, 6, 7, 8 y 9 de la ronda 2; el 1, el 3 y el 4 quedan resueltos solo en parte. Verificados contra el texto del plan (D4 a D7) y, el 4, contra References de R4 y R5. Por el tope de tres rondas no hay ronda 4. **Decisión del usuario (20-12-2026): aplicar las seis propuestas sin ronda 4** (plan v4: D4, D5, D6, D7, §4.2, §4.4 y §4.6).

1. **Alto, confirmado.** D7 resuelve cada salto con la versión actual, pero `Match` no exige que el recurso juzgado sea el actual. Un índice histórico de un Encounter que cambió de paciente lo admitiría en el compartimento viejo. **Propuesta:** precondición de contrato (con un compartimento, `res` es la versión actual, como toda búsqueda, «search is only defined to function against the current version»), documentada en la ADR-012 y con un test del contrato.
2. **Alto, confirmado.** `searchindex.CompartmentDefinition` guarda `Code` y filas, pero no el canonical, y la regla de los enlazados depende del canonical. Una guía que copie las filas del compartimento Patient con otra URL sería indistinguible. **Propuesta:** `CompartmentDefinition` gana `URL`; test con filas idénticas bajo dos URL, con esperados opuestos.
3. **Alto, confirmado.** Un `_has` sobre un destino contenido (`Encounter?patient._has:Group:member:_id=102`, con `patient` = `#p`) no puede usar `Referencing(Patient, p)`: confundiría el contenido con `Patient/p` del servidor. **Propuesta:** sobre un destino contenido, `_has` solo mira las referencias dentro del mismo contenedor (el contenedor y los hermanos, R5 §2.1.3.0.10); test negativo con `Patient/p` suelto referido por `Group/102`.
4. **Alto, confirmado en R5.** R5 §2.1.3.0.10: «To reference a contained resource in a different entry … the reference must include the containing resource. E.g. Observation/123#pat.» R4 no tiene ese texto. La ADR-002 clasifica esa forma como desconocida. **Propuesta:** fuera del 011a, como política documentada: una referencia `Tipo/id#x` no se sigue (como una externa), con test; su soporte cambia la gramática de la ADR-002 y va en un incremento propio.
5. **Medio, confirmado.** Contradicción entre D4 («sin `WithResources`, una cadena … da `ErrNoResources`») y D5b (un camino solo por contenidos no necesita `Resources`). **Propuesta:** `ErrNoResources` solo cuando el recorrido necesita salir del recurso.
6. **Medio, confirmado en parte.** (a) El oráculo de compartimentos solo mira aristas directas; los compartimentos núcleo no tienen filas encadenadas (sonda del 011), pero una guía puede tenerlas. **Propuesta:** el esperado recorre las aristas del JSON también para filas encadenadas, con una `CompartmentDefinition` sintética. (b) El dorado resume solo la extracción de primer nivel, así que no prueba que `ContainedIndexed` se guarde. **Propuesta:** test de ida y vuelta del `Result` serializado, viejo y nuevo, con esperados explícitos.

### 6.5 Implementación de la 011a (subagente Sonnet, 20-12-2026)

Hecha sin commit, siguiendo el plan v4. Resumen del estado al entregar (la verificación y el code review los hace quien orquesta):

- **Código:** `query/chain.go` (D2, D3), `query/compartment.go` (D7, validación), `query/matchchain.go` (D5, D5b, D6, D7), `query/resources.go` (D4), `extractor.go` (`extractContained`, D5b), `definitions/compartments.go` y `cmd/gendefs` (D8, formato 4), constantes en `adr001.go` (D10).
- **Tests:** `TestSpecChain*`, `TestSpecHas*`, `TestSpecContained*`, `TestSpecCompartment*` (`query/`), `TestChainMetamorphic*`, `FuzzParseChains`, `FuzzMatchChains`, `TestExtractContained*`, `TestResultRoundTripOldAndNew`, `TestChainOracle` (raíz) y `TestCompartment*` (`definitions/`).
- **`TestChainOracle`, cobertura medida (R4 / R4B / R5):** cadenas 5052 / 5119 / 5707 positivos y 5594 / 5673 / 6333 negativos; `_has` 1070 / 1080 / 1288 y 748 / 756 / 920; compartimentos (con 400 sintéticos encadenados) 475 / 478 / 561 y 2329 / 2328 / 3345. Los pisos están en `chainFloors` (cerca del 80 %).
- **Desviación:** `MemoryResources.Referencing` recorre por tipo; no tiene el índice inverso del plan (§2 D4). Es la implementación de tests y oráculos; el costo queda lineal y se documenta en la ADR-012.
- **Mutaciones CH1 a CH30** (`scripts/mutations.py`): las 30 detectadas. CH1 a CH11 con el corredor del repo, el resto con un corredor de una copia (la máquina estaba saturada). CH12 no se detectaba (faltaba un caso con dos destinos): `TestSpecChainNotAppliesInsideTheChain`. CH17 era equivalente (con el tipo igual al del compartimento por construcción): se cambió por `{def}` sin comparar el id. MT85 se reancló por el cambio de `familyR4`. **No se corrió `make mutations` completo.**
- **`make check`, `make check-packages`, `make check-hl7` en verde.** `make golden` no cambió ningún archivo de `testdata/`.
- **Costo de `Extract` (D5b):** sin `contained`, el costo es un `bytes.Contains`. Con ellos, medido con la máquina cargada: +0 a +25 % en tiempo y hasta +25 % de memoria en los ejemplos que los traen (R5 `BenchmarkExtract`: 336 a 411 µs, 174 a 218 kB); sin cambio medible en los tamaños sin contenidos.

### 6.6 Verificación antes del code review (21-12-2026)

- `make check` y `make check-packages` en verde, corridos por quien orquesta. `TestChainOracle` solo: 9 s y 840 MB de RSS, del orden de `TestMatchOracle` (33 s, 857 MB).
- Primera corrida completa de mutaciones (`docs/evidence/2026-12-20-2348-mutations.md`): cinco del 010 sin detectar (QY34, MT24, MT25, MT26 y MT58). No era una debilidad de los oráculos: sus anclas habían cambiado con `linkedPatients` en `matchrules.go` y con `lookup` en `parse.go`, y la mutación no se aplicaba. Reancladas, con la misma rotura.
- Segunda corrida: todas detectadas (`docs/evidence/2026-12-21-0153-mutations.md`).
- Pendiente: `make bench` completo para el costo de `Extract` con contenidos (la medición del subagente fue de dos corridas con la máquina cargada).

### 6.7 Code review de la 011a, ronda 1 (Codex, 21-12-2026)

Trece hallazgos. Reproducidos con las sondas de Codex (`TestReview`, sobre la copia `/Volumes/dev/tmp/si011/cr1`) y juzgados contra la especificación; las dos citas dudosas se verificaron palabra por palabra en la página (curl de `compartmentdefinition.html`, R4 y R5).

1. **Alto, confirmado.** Compartimento con filas encadenadas de varios destinos: una rama válida habilita todas, y en R5 una fila con modificador (`subject:text`) se acepta. Solo cuentan las ramas cuya referencia final puede apuntar al tipo del compartimento, y una fila con modificador es `ErrInvalidCompartment` (`resource.param` es «Search Parameter Name, or chained parameters»).
2. **Alto, confirmado (R4 y R4B).** Una referencia versionada `Patient/p/_history/1` saca a la Observation del compartimento de `Patient/p`: el último salto usa la regla de versiones de la búsqueda, y D7 compara tipo e id.
3. **Alto → medio, confirmado como precondición.** «The outcome of a compartment search is the same as the equivalent normal search… Whether the patient doesn't exist, or the user has no access to the patient, both these searches return an empty bundle» (R4 §5.6.3.3, R5 §5.7.4.4). Comprobar que el dueño existe y es accesible es del núcleo, antes de juzgar recursos; se documenta en `InCompartment` y en la ADR-012, con un test que fija lo que hace `Match`.
4. **Alto, confirmado (R5).** «A compartment implicitly always includes the resource that is a 'root' of the compartment» (R5 §5.7.4.3; R4 no tiene el texto). El compartimento Device de R5 no tiene fila para Device. Regla por familia, como `linkedPatients`, con la ADR-012.
5. **Alto, confirmado.** Un contenido extraído pierde a sus hermanos: `#p` desde un Encounter contenido no se resuelve (D5b lo exigía).
6. **Alto, confirmado.** Una referencia canonical a un contenido (`questionnaire = "#q"`, «Canonical references may include a fragment when the reference is to a contained resource», References R4 y R5) no se sigue, y con un índice viejo da `false` en vez de `ErrIndeterminate`. Un canonical por URL hacia un recurso del servidor sigue fuera del 011a (política documentada, como las externas).
7. **Medio, confirmado.** El atajo de bytes no ve la clave escapada `"cont\u0061ined"` y marca `ContainedIndexed`.
8. **Medio, confirmado.** `_has` sobre un contenido excluye al propio contenido como referente (`Patient.link.other = "#p"`).
9. **Medio, confirmado.** `Identity` con id vacío no da `ErrNoIdentity`.
10. **Medio, confirmado.** `TestChainOracle` recibe los referentes preseleccionados: ignorar el id destino en la búsqueda inversa entre tipos lo deja en verde (solo `TestSpecHasMixedForm` lo ve).
11. **Medio, confirmado.** `TestChainOracle` descarta las aristas a contenidos, contra §4.2: desactivar todo salto a un contenido lo deja en verde.
12. **Medio, confirmado.** `Parse` clona las definiciones de cada destino en cada eslabón: 4,33 MB por consulta contra 1,51 MB reutilizando la búsqueda dentro del parseo.
13. **Bajo, confirmado.** `subject:.active` acepta un tipo vacío; debe ser `ErrInvalidModifier`.

### 6.8 Correcciones del code review, ronda 1 (subagente Sonnet, 21-12-2026)

Hechas sin commit. Cada una con test escrito a mano (`query/review1_spec_test.go`, salvo indicación), esperado de la cita de §6.7, en R4, R4B y R5.

| # | Cambio | Test | Mutación |
|---|---|---|---|
| 1 | `reaching` deja solo las ramas cuyo último eslabón puede apuntar al tipo del compartimento; una fila con modificador en el último eslabón es `ErrInvalidCompartment` (el `:Type` intermedio es sintaxis de la cadena) | `TestSpecCompartmentChainedBranches`, `TestSpecCompartmentRowWithModifier` | CH31, CH32 |
| 2 | `sameResource` ignora la versión con `m.current` | `TestSpecCompartmentVersionedReference` | CH33 |
| 3 | Sin cambio de matching; precondición en el doc de `InCompartment` y en la ADR-012 | `TestSpecCompartmentOwnerIsNotChecked` | CH34 (Match que exige al dueño) |
| 4 | `matchRules.implicitRoot` (R5): el parser acepta la raíz sin fila y la marca `Self` | `TestSpecCompartmentImplicitRootR5` | CH35, CH36 |
| 5 | `containedResolver` en `Extract`: `#x` hermano y `#` contenedor al evaluar un contenido (`extractParam`/`evaluate`/`composite` reciben las opciones) | `TestSpecContainedSiblings`, `TestExtractContainedSiblings` (raíz) | CH37, CH38 |
| 6 | `follow` trata un canonical `#q` como contenido (índice viejo: `ErrIndeterminate`); canonical por URL sigue fuera (ADR-012) | `TestSpecContainedCanonicalFragment` | CH39 |
| 7 | El atajo de bytes también exige que no haya un escape `\u` | `TestSpecContainedEscapedKey`, `TestExtractContainedEscapedKey` | CH40 |
| 8 | `hasInContainer` incluye al propio contenido | `TestSpecHasContainedSelfReference` | CH41 |
| 9 | `Identity` con tipo o id vacío no es identidad (`ErrNoIdentity`) | `TestSpecIdentityNeedsTypeAndID` | CH42 |
| 10 | `TestChainOracle`: el `_has` se juzga con recursos señuelo del mismo tipo (`decoys`); el esperado sale solo de las aristas del JSON | `TestChainOracle` | CH43 |
| 11 | `TestChainOracle`: `containedChains` reescribe el destino como contenido (`#c1`) con servidor vacío; esperado del JSON resultante; pisos nuevos | `TestChainOracle` | CH44 |
| 12 | Caché por `Parse` de `SearchParameters` (`parser.params`) | `TestParseReadsEachTypeOnce`, `BenchmarkParseChainWide` | CH45 |
| 13 | `subject:.x` → `ErrInvalidModifier` | `TestSpecChainEmptyTypeModifier` | CH46 |

- **Benchmark** (`BenchmarkParseChainWide`, R4, `entity._has:AuditEvent:entity:_id`): antes 4 330 253 B/op, 16 014 allocs/op, 1,12 ms; después 1 509 368 B/op, 5 842 allocs/op, 0,43 ms.
- **Cobertura nueva de `TestChainOracle`, cadenas por contenido** (R4 / R4B / R5): 3524 / 3578 / 4062 positivos y 3522 / 3580 / 4066 negativos (pisos al 80 %).
- **Anclas:** reancladas C7, C11 (`composite.go`), MT27, CH18 y CH20, con la misma rotura. G2 y D60 (`internal/gen`) ya tenían el ancla repetida antes de este paso; el corredor reemplaza la primera ocurrencia.
- Se movió el literal de error del resolvedor a la lista de `fhirnames_test.go` y se actualizó `wantADRCitations`.

### 6.9 Verificación de las correcciones de la ronda 1 (21-12-2026)

- `make check`, `make check-hl7` y `check-packages` en verde. Las sondas de Codex (`TestReview`) pasan sobre el código corregido salvo `MissingOwner`, que es la precondición del hallazgo 3.
- Corrida completa de mutaciones (`docs/evidence/2026-12-21-0300-mutations.md`): C65 sin detectar porque ya no compilaba (agregaba un `import "strings"` que `extractor.go` ya tiene). Sin esa parte, con la misma rotura: todas detectadas (`docs/evidence/2026-12-21-0433-mutations.md`).
- Los dos reportes de corridas por prefijo del subagente se borraron: no eran la suite completa.

### 6.10 Code review de la 011a, ronda 2 (Codex, 21-12-2026)

Codex reprodujo las sondas de la ronda 1: todas pasan salvo `MissingOwner`, que es la precondición del hallazgo 3. CH31 a CH46 quedan detectadas, `TestChainOracle` detecta CH43 y CH44, y el parseo ancho usa 1,51 MB por consulta, sin carreras con `-race`. Ocho hallazgos nuevos, reproducidos con sus sondas (`/Volumes/dev/tmp/si011/cr2/.cache/r2/`) y todos confirmados:

1. **Alto.** `_has` no ve la referencia inversa canonical a un contenido: `questionnaire._has:QuestionnaireResponse:questionnaire:status=completed` da `false` aunque la cadena directa llega a `#q` (solo mira `KindContained`).
2. **Medio.** La poda de ramas del compartimento ocurre después de parsear el valor: una rama irrelevante con otro tipo (`owner` date en DeviceRequest) rechaza toda la fila.
3. **Medio.** Desde un contenido, `#` resuelve el tipo del contenedor pero pierde su id: `resolve().id` no da nada.
4. **Medio.** El caché por parseo comparte el arreglo de `Param.Targets` entre hojas: cambiar una hoja cambia otra.
5. **Medio.** El oráculo de compartimentos sintéticos omite la raíz implícita de R5.
6. **Bajo.** Un modificador vacío al final (`subject:`) se acepta en una fila.
7. **Bajo.** Los contenedores generados por el oráculo tienen un solo contenido: elegir el primero sin mirar el id sobrevive en el oráculo.
8. **Bajo.** El generador del oráculo anida contenidos dentro de contenidos, contra `dom-2`.

### 6.11 Correcciones del code review, ronda 2 (subagente Sonnet, 21-12-2026)

Hechas sin commit. Cada una con test escrito a mano, esperado de la cita de §6.10, en R4, R4B y R5.

| # | Cambio | Test | Mutación |
|---|---|---|---|
| 1 | `hasInContainer` toma también un canonical `#id` como referencia al contenido (la misma arista que `follow`) | `TestSpecHasContainedCanonicalFragment` | CH48 |
| 2 | Las filas de un compartimento se parsean con `parser.reach` = tipo del compartimento: `leaf` descarta (`errNotReaching`) la rama que no puede referirlo antes de leer el valor; la cadena la salta como un destino sin el código | `TestSpecCompartmentPrunesBeforeValues` | CH49 |
| 3 | `containedResolver` lleva `containerID` (el `id` del contenedor): `#` da tipo e id | `TestExtractContainedContainerID` | CH47 (y CH37, CH38 reancladas) |
| 4 | `parser.find` entrega cada `SearchParameter` con sus listas copiadas (`ownedSP`): las hojas son dueñas de las suyas | `TestSpecParseLeavesOwnTheirSlices` | CH50 |
| 5 | `chainedCompartments` calcula la raíz implícita de R5 desde `w.v.name` y agrega la raíz a los candidatos; `TestChainOracleImplicitRoot` arma a mano una cadena de Patient que el corpus no produce | `TestChainOracleImplicitRoot` | CH52 |
| 6 | Un segmento de la fila con modificador vacío (`subject:`) es `ErrInvalidCompartment` | `TestSpecCompartmentEmptyTrailingModifier` | CH51 |
| 7 | `containIn` agrega señuelos (`c0` antes y `c2` después del destino `c1`, de otros recursos del mismo tipo) | `TestChainOracle` | CH55 (el id del fragmento ignorado: con señuelos falla; con el control sin señuelos pasa) |
| 8 | `containIn` no embebe un origen, destino o señuelo que ya tenga `contained` (dom-2) | `TestContainInDom2` | CH54 |

- La mutación que quitaba los señuelos del oráculo no se agregó: muta el test, no el código. La prueba de que los señuelos sirven es el control de CH55.
- Anclas: reancladas CH37 y CH38 (`extractor.go` cambió); misma rotura. G2 y D60 siguen con el ancla repetida de antes. Ninguna mutación agrega un import que ya existe.
- Cobertura de `contained` en `TestChainOracle` tras saltar los destinos con `contained` propio: R4 3448/3448, R4B 3498/3501, R5 3946/3950 (antes 3524, 3578 y 4062 positivos); los pisos (80 %) se mantienen.


### 6.12 Verificación de las correcciones de la ronda 2 (21-12-2026)

- `make check`, `check-packages` y `check-hl7` en verde. Las sondas de Codex de las rondas 1 y 2 pasan sobre el código corregido, salvo `MissingOwner` (precondición, §6.7 hallazgo 3). En `TestR2Resolver`, la parte `who` (`resolve().name.family`) sigue vacía: el resolvedor de `Extract` devuelve solo tipo e id, desde antes del 011, y en los packages núcleo y de guías cargados `resolve()` aparece solo como `resolve() is Tipo` (sonda sobre `.cache/packages`, 21-12-2026). No es parte del hallazgo 3 de la ronda 2, que era el id del contenedor y quedó corregido.
- Cobertura de `contained` en `TestChainOracle`, medida: 3448/3448, 3498/3501 y 3946/3950; el comentario de los pisos se actualizó.
- Corrida completa de mutaciones (`docs/evidence/2026-12-21-0506-mutations.md`, 4,7 horas: la caché se invalidó entera, las 660 corrieron): dos sin detectar.
  - **CH31, equivalente.** Con la poda en el parseo (§6.11, hallazgo 2), `reaching` en `compartment.go` repetía lo que `parser.reach` ya hizo. Se quitó el código redundante y la mutación; CH49 cubre la poda.
  - **CH54.** La detectaba `TestContainInDom2`, que no estaba entre los oráculos del corredor. Renombrado a `TestChainOracleContainInDom2` (prefijo ya listado), para no invalidar la caché de todas las mutaciones.
- Corrida completa tras quitar CH31 y renombrar el test (`docs/evidence/2026-12-21-0951-mutations.md`): todas detectadas, 101 minutos sin reutilizar nada de la caché (el cambio en `query/compartment.go` y en `contained_test.go` toca los paquetes que ven casi todas las mutaciones). La corrida anterior tardó 4,7 horas por la misma invalidación con la máquina cargada.

### 6.13 Code review, ronda 3 (Codex, la última; 21-12-2026)

No converge: tres hallazgos medios confirmados por mí con sondas (`.cache/r3/r3probe_test.go`, corridas en la copia de revisión; Codex no pudo compilar en su sandbox y los dejó sin verificar), uno medio que reclasifico como bajo y uno bajo.

| # | Sev. | Hallazgo | Verificación |
| --- | --- | --- | --- |
| 1 | Media, confirmado | `chain` (`query/chain.go`) devuelve `ErrInvalidValue` cuando una subcadena de compartimento agota sus destinos, en vez de `errNotReaching`; con tres eslabones una rama que no llega rechaza la fila entera. Variante de §6.10 hallazgo 2 | Fila `based-on.requester.general-practitioner` del compartimento Practitioner: `Parse` falla en R4, R4B y R5 por la rama DeviceRequest, aunque ServiceRequest → Patient → Practitioner llega |
| 2 | Media, confirmado | Como último eslabón de una fila encadenada, `#` desde un contenido (el contenedor, D5b) no se compara con la identidad del contenedor: `reference` pasa por `local`, que descarta `KindContained` | Fila `performer:RelatedPerson.patient.link` del compartimento RelatedPerson/r, con el Patient contenido en r y `link.other = #`: `false` en las tres versiones; el control con recursos separados da `true` |
| 3 | Media, confirmado | `Match` relee `c.Def.Params[c.Def.Code]` (los enlazados, R4/R4B) del mapa del llamador: cambiarlo después de `Parse` cambia una consulta ya validada. Variante de §6.10 hallazgo 4 | Vaciar `def.Params["Patient"]` después de `Parse`: el registro del enlazado deja de pertenecer (R4 y R4B) |
| 4 | Baja | Los señuelos `c0` y `c2` de `containIn` no se referencian desde el contenedor (dom-3): datos de prueba que la especificación invalida | Estático (Codex); no cambia lo que mide el oráculo |
| 5 | Baja | La guarda dom-2 de `containIn` busca los bytes `"contained"`; una clave escapada (`cont\u0061ined`) la atraviesa | Estático (Codex); el corpus no trae claves escapadas |

Según la regla de las tres rondas, se detiene aquí y se consulta al usuario.

### 6.14 Correcciones de la ronda 3 (subagente Sonnet, 23-12-2026)

Hechas sin commit, sin ronda 4 (decisión del usuario). Cada test, escrito a mano con el esperado de la cita de la especificación, en R4, R4B y R5 (el 3, en R4 y R4B), en `query/review3_spec_test.go`.

| # | Cambio | Test | Mutación |
|---|---|---|---|
| 1 | `chain`: en la fila de un compartimento (`parser.reach`), una subcadena sin destinos devuelve `errNotReaching` (envuelto) y el eslabón padre la poda; la fila sin ninguna rama que llegue sigue siendo `ErrInvalidCompartment`. Fuera de compartimentos el error no cambia | `TestSpecCompartmentThreeLinkRowPrunesBranches` | CH56 |
| 2 | `reference` compara un `#` sin id (el contenedor, D5b) con el tipo y el id del contenedor (`entryLocator`); un `#x` hermano nunca es el dueño. Es el único punto por el que pasan filas directas, encadenadas y `_has` | `TestSpecCompartmentContainerRefIsContainerIdentity` | CH57 |
| 3 | `compartment` copia `Def.Params` (mapa y filas): `Query.Compartment.Def` es esa copia, y cambiar el mapa de quien llama después de `Parse` no cambia el resultado | `TestSpecCompartmentDefinitionIsCopiedByParse` | CH58 |
| 4 | `containIn` refiere los señuelos desde una extensión del contenedor (`valueReference` a `#c0`, `#c2`), contra dom-3; lo que mide el oráculo no cambia | `TestChainOracleContainInDom2` (comprueba dom-3) | — (muta el test) |
| 5 | `hasContainedKey` lee la clave `contained` del JSON decodificado (también para los señuelos) | `TestChainOracleContainInDom2` (clave escapada) | — |

- Hallazgo 1: la rama que se agotaba no siempre era por `errNotReaching`: en `DeviceRequest.requester` ningún destino define `general-practitioner`; dentro de un compartimento ese agotamiento también es una rama podada.
- Cada mutación se aplicó a mano: el test nuevo falla con ella y pasa sin ella. No se corrió `make mutations`.

### 6.15 Verificación de las correcciones de la ronda 3 y cierre de la 011a (24-12-2026)

- Las sondas de §6.13 pasan sobre el código corregido (`.cache/r3/r3probe_test.go`, copiadas a `query/` solo para correrlas). `make check`, `check-packages` y `check-hl7` en verde.
- Corrida completa de mutaciones, todas detectadas: `docs/evidence/2026-12-23-2247-mutations.md`.
- Un efecto que va más allá de los compartimentos: `#` desde un contenido se compara con el contenedor en toda referencia (cadenas y `_has` incluidos). Es la regla D5b; queda escrita en ADR-012.
- ADR-012 al día con las tres reglas de la ronda 3 y sus tests (y la lista de citas de `adr_test.go`).
- Sin ronda 4, por decisión del usuario del 23-12-2026: la 011a cierra con las correcciones de la ronda 3 verificadas por mí y por las mutaciones, sin una revisión adversarial posterior.


### 6.16 Regresión de memoria de `extractContained` (24-12-2026)

**Causa.** `make bench` (`docs/evidence/2026-12-24-0047-bench.md` contra `2026-12-07-1824-bench.md`) mostró que `BenchmarkExtractBySize/{R4B,R5}/largest` (Bundle de 42 MB, sin `contained` en el nivel superior, pero con la palabra dentro de sus entradas) pasó de ~88 KB/op a ~42 MB/op, y +14 % de tiempo. Cuando los bytes contienen `"contained"` (en cualquier nivel) o un escape `\u`, el atajo de bytes no descarta el recurso y `extractContained` hacía `json.Unmarshal` a `map[string]json.RawMessage`, que copia todo el recurso solo para leer `contained` y `id`.

**Cambio.** `extractContained` lee ambas claves de nivel superior sobre los bytes originales con la API de fhirpath que el archivo ya usa: `types.NewObjectValue(resource)`, `GetCollection("contained")` (cada elemento es un `*types.ObjectValue`; su `Data()` es la porción del JSON de ese contenido, sin copia) y `ReadString("id")`. Se mantienen el atajo de bytes y la clave escapada `cont\u0061ined` (la API de fhirpath la encuentra: el test de la clave escapada en `contained_test.go` sigue verde), los contenidos sin id o sin `resourceType` se ignoran, con id repetido queda el primero y `#` resuelve al tipo e id del contenedor. Las mutaciones CH37 y CH40 anclan en líneas que no cambian (ancla única en `extractor.go`).

**Medición** (mismo estado de la máquina, `-count=3`, mediana; B/op):

```
TMPDIR=/Volumes/dev/tmp SEARCHINDEX_PACKAGES=$PWD/.cache/packages go test -run '^$' -bench 'BenchmarkExtractBySize/(R4B|R5)/(largest|q4)$|BenchmarkExtract/R5$' -benchmem -count=3 .
```

| Benchmark | Antes | Después |
| --- | --- | --- |
| `BySize/R4B/largest` | 42 789 936 B/op, 199 ms | 91 025 B/op, 179 ms |
| `BySize/R5/largest` | 42 265 360 B/op, 195 ms | 107 185 B/op, 167 ms |
| `BySize/R4B/q4` | 409 749 B/op | 217 404 B/op |
| `BySize/R5/q4` | 579 094 B/op | 380 625 B/op |
| `Extract/R5` | 265 741 B/op | 209 614 B/op |

Lo que queda por encima de la corrida del 07-12 (`R5` 169 KB, `R5/q4` 256 KB, `R4B/q4` 203 KB) es el trabajo propio de indexar los recursos contenidos (un `Document` y la evaluación de sus parámetros por contenido), que esos recursos con `contained` real hacen y antes no se hacía.

**Ajuste: consulta al modelo antes del atajo de bytes.** Con lo anterior, el Bundle de R5 seguía en 165 ms contra 129 ms con `extractContained` desactivado: `GetCollection` recorre el nivel superior de 42 MB aunque un Bundle no tenga el elemento. Ahora `extractContained` pregunta primero `x.model.TypeOf(resourceType+"."+containedElement)` y, si es `""`, sale sin leer el recurso (`ContainedIndexed` queda en true). Comprobado con una sonda: `TypeOf` da `""` para Bundle y Parameters y `"Resource"` para Patient y Observation en R4, R4B y R5. Test: `TestExtractContainedAbsentFromType` (tres versiones). No hay mutación CH59: quitar la consulta no cambia el resultado (un Bundle sin `contained` de nivel superior queda sin contenidos igual), así que solo la mide el benchmark:

| Benchmark (`-count=3`) | Antes del ajuste | Con la consulta |
| --- | --- | --- |
| `BySize/R4B/largest` | 179 ms, 91 025 B/op | 133 ms, 90 691 B/op |
| `BySize/R5/largest` | 167 ms, 107 185 B/op | 128 ms, 106 851 B/op |

### 6.17 Cierre de la 011a (24-12-2026)

- `make check`, `check-packages` y `check-hl7` en verde después de §6.16. Mutaciones completas, todas detectadas: `docs/evidence/2026-12-24-0121-mutations.md`.
- `make bench`: `docs/evidence/2026-12-24-0306-bench.md`, contra `docs/evidence/2026-12-07-1824-bench.md` (010). El recurso más grande vuelve a su memoria de antes (90 a 107 KB/op) y a su tiempo. Lo que queda por encima es el costo de indexar los contenidos reales (D5b), medido aislado en §6.16: en R5, `BenchmarkExtract` de 169 a 210 KB/op y el cuartil más grande de 256 a 383 KB/op; los datos embebidos crecen alrededor de 1 MB por versión (las `CompartmentDefinition`).
- Pendiente fuera de este repo: avisar a paitoserver del cambio de contrato de escritura (`Result.Contained`, `Result.ContainedIndexed`; un `Result` viejo da `ErrIndeterminate` en `#id`, ADR-012).
- Siguiente: 011b (`_include`/`_revinclude` con `:iterate`, `_sort`, `near`, versión parcial de canonical), con su propio plan.

