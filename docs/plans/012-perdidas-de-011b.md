# Plan 012: cerrar las pérdidas conocidas de la 011b

**Estado:** v4 (26-12-2026), tras la ronda adversarial 3; el usuario decidió aplicarla sin ronda 4.
**Rama:** `feat/query-012`, desde main `7ff9a1b`.
**Decisión del usuario (26-12-2026):** el siguiente incremento cierra las pérdidas conocidas de la ADR-013, antes de `_filter`, `_type`/`_list`/`_query` o `:in`/`:above` de token.

## 1. Revisión previa

### 1.1 `gofhir/server`

`server` resuelve `:above`/`:below` con una clausura precalculada (`ref_closure`, `internal/storage/sql/adapter_search.go`) sobre las versiones actuales. No sigue referencias a contenidos, no mira versiones de las aristas ni conoce la forma `Tipo/id#frag`. **Descartar:** no hay nada que tomar para estos cuatro casos. La clausura precalculada es una decisión de almacenamiento, no de la librería; la librería solo define el resultado esperado.

### 1.2 Especificación

- **Contenidos:** R4 references §2.3.0.8 y R5 §2.1.3.0.12. «References to contained resources are never resolved outside the container resource» (R4 y R4B). R5 agrega: «To reference a contained resource in a different entry within a Parameters or Bundle (or anywhere else), the reference must include the containing resource. E.g. Observation/123#pat». La forma `Tipo/id#frag` **solo existe en R5**.
- **Jerarquías:** R4 search §3.1.1.4.14 y R5 §3.2.1.6.3 (`:above`/`:below` sobre una referencia con `structuredefinition-hierarchy`).
- **Versiones:** R5 search §3.2.1.6.2, «References and Versions»: una consulta sin versión casa con referencias versionadas y sin versión; con versión, R5 §3.2.1.7.8.1 («resolving the version named in the reference»).
- **Canonical con fragmento:** R4 §2.3.0.6, R5 §2.1.3.0.8.

### 1.3 Las seis pérdidas de la ADR-013 y qué se hace con cada una

| # | Pérdida | Decisión |
|---|---|---|
| P1 | Intermedio contenido en la jerarquía (`room.partOf=#ward`, `ward.partOf=Location/site`) | **Corregir** (D1+D2) |
| P2 | `TestPlan` de R5 con `version` pero sin `SearchParameter` `version` | **No se corrige aquí:** es un hueco de la especificación. Se mide qué tipos canónicos de R4, R4B y R5 no tienen `version` y se redacta una observación para HL7 (D5). Sigue siendo pérdida conocida |
| P3 | `:below` versionado y descendientes históricos | **Corregir** subiendo desde la entrada con la versión que nombra cada arista; sin evidencia, indeterminado (D1+D2) |
| P4 | `Observation/123#pat` (R5) | **Corregir** en la gramática (ADR-002), `Extract`, `Match`, cadenas e `_include` (D3) |
| P5 | `_revinclude` desde un contenido de la página | **Reclasificar** como diferencia deliberada: la especificación no lo pide y un contenido no tiene identidad en el servidor. Sale de «Pérdidas conocidas» y pasa a «Consecuencias», con su test |
| P6 | `_revinclude` de un canonical con fragmento desde un contenedor de otro tipo | **Corregir** (D4) |

`FromContext` sin jerarquías ni tipos canónicos depende de gofhir/fhirpkg#10: fuera de alcance.

## 2. Alcance y fuera de alcance

**Entra:** D1 a D5. **Fuera:** `_filter`, `_type`, `_list`, `_query`, `:in`/`:above` de token, `FromContext` (fhirpkg#10), y cualquier cambio en el almacenamiento.

## 3. Diseño (v2, tras la ronda adversarial 1)

### D1 + D2. Jerarquías: se sube desde cada entrada, no se baja desde la raíz

`:below=X` casa con una entrada E si, subiendo desde E por la arista de la jerarquía, se llega a X (R4 §3.1.1.4.14, R5 §3.2.1.6.3: la relación es transitiva y la especificación no prescribe índice inverso). `:above=X` ya sube desde X. Las dos direcciones quedan como un solo recorrido hacia arriba con `Resources.Get`:

- **Contenidos:** una arista `#id` se resuelve dentro del `Result.Contained` del recurso donde está (su contenedor, con la versión de ese contenedor), y se sigue la arista del contenido. Un contenido no es miembro del resultado de `:above` (no tiene identidad en el servidor); cuenta como un salto para los topes y la detección de ciclos.
- **Versiones:** cada arista se sigue con la versión que nombra (`Get` con versión; R5 `Tipo/id/_history/v`). Una arista sin versión se resuelve contra la versión actual: **política de la librería**, escrita en la ADR-014, porque la especificación no dice qué significaba una referencia sin versión en el momento de escribirla (R5 §3.2.1.6.2 y §3.2.1.7.8.1 tratan del destino de una cadena y de `_include`, no de la clausura histórica). Una entrada `room/_history/1` se juzga leyendo esa versión.
- **Completitud:** si un `Get` no encuentra un nodo o devuelve `Fallback` donde se nombró una versión, o si el `Result` del nodo trae advertencias de índice incompleto en el parámetro de la jerarquía, el camino queda indeterminado; un camino probado gana (`true`), y sin camino probado y con uno indeterminado, `ErrIndeterminate`.
- **Costo:** memoización por (tipo, id, versión) dentro de un `Match`/`Include`; los topes (16 niveles y 1000 nodos) se cuentan igual. `descendants` (la consulta inversa por niveles) se retira si las mediciones lo permiten; se decide midiendo contra los oráculos.
- **Contrato de `Resources`:** **no cambia.** `Referencing`, `Edges` y `Referrers` siguen como en la 011b (hallazgo 5: ampliarlos cambiaba `_has` y `_revinclude`). No hay `ContainedReferrers` ni `HistoryReferrers`.

### D3. Referencias a un contenido de otro recurso

Tabla por versión y forma (dato en `versionRules`, ADR-002 enmendada):

| Forma | R4, R4B | R5 |
|---|---|---|
| `#id` dentro del contenedor | sí (local) | sí (local) |
| `Tipo/id#hijo` (Reference) | no: «never resolved outside the container resource» (R4 §2.3.0.8): sigue sin entenderse, como hoy | sí (§2.1.3.0.12, «E.g. Observation/123#pat») |
| `Tipo/id/_history/v#hijo` | no | sí |
| `Tipo/id#hijo/_history/v` | no | **inválida** («this is invalid») |
| URL absoluta del servidor con `#hijo` | no | sí, igual que la relativa (la misma regla de base del servidor) |
| URL absoluta externa con `#hijo` | queda como referencia externa literal (sin resolver) | idem |
| canonical `url[|v]#hijo` | sí (R4 §2.3.0.6) | sí (§2.1.3.0.8): sin cambio |

- **Extracción:** `Reference.Fragment` en las referencias literales. La identidad del contenedor y el tipo del destino son distintos: el tipo del destino sale de `Reference.type` si está; si no, es desconocido y `resolve() is X` no se evalúa contra el tipo del contenedor (hallazgo 4): la entrada queda con una advertencia `incomplete` en los parámetros con filtro de tipo. `ParseReference` y `ParseReferenceValue` reciben la familia por una variante nueva compatible (las firmas públicas actuales no cambian).
- **`Result` serializados viejos:** una entrada que la versión anterior dejó como `KindUnknown` se sigue leyendo igual (no casa); la ADR-014 recomienda reextraer. Test de ida y vuelta de `Result` viejo y nuevo.
- **Consulta:** `subject=Observation/123#pat` casa por igualdad (con fragmento); `subject=Observation/123` **no** casa con `Observation/123#pat` (el destino es el contenido). `subject:Patient=...` usa el tipo del destino: desconocido sin `Reference.type` → con `Resources`, se resuelve el contenedor y se mira el contenido; sin `Resources`, indeterminado.
- **Cadenas:** `subject.name=x` lee el contenedor (`Get`, con la versión si la nombra) y sigue al contenido (ADR-012).
- **`_include`:** incluye al contenedor (política de la ADR-012) si tiene el hijo de un tipo destino. **`_revinclude`** hacia un contenido de la página (hallazgo 7): un recurso que nombra `Contenedor/id#hijo` se incluye por ese hijo (`ContainedRef` da la identidad).
- **Dorados:** medir antes cuántas referencias de los ejemplos oficiales y de los generados de R5 cambian; revisar el diff de `make golden`.

### D4. `_revinclude` de un canonical con fragmento desde un contenedor de otro tipo

Cambian las dos compuertas, `includeParams` y `includeLevel` (hallazgo 6): el contenedor de la página debe ser de un tipo canónico; los `target` del parámetro (o `:Target`) se aplican al hijo solo en las aristas con fragmento. Tests por `Parse` → `Include` con destino explícito, comodín, hijo de otro tipo, arista sin fragmento y `Edges` nil.

### D5. `version` sin parámetro de búsqueda

Se separan dos cosas (hallazgo 7): la semántica de la versión de un canonical sale de `CanonicalResource.version` (R5 references §2.1.3.0.6), y la librería la lee del parámetro de búsqueda `version` porque es lo que la especificación publica como buscable. El informe medido (qué tipos canónicos tienen el elemento `version` y no el `SearchParameter` `version`, por versión) va al plan, y la observación para HL7 se redacta como **falta de un SearchParameter núcleo**, sin publicar sin aprobación. P2 sigue como pérdida conocida.

### P5

Queda como diferencia deliberada solo para el caso local (el contenedor que referencia a su contenido por `#id`). El enlace externo (`Otro/x` → `Contenedor/id#hijo`) entra por D3 y tiene su propio test.

### Ajustes v3 (ronda adversarial 2, §8.2)

- **Igualdad antes del recorrido (D1+D2).** Primero la igualdad exacta de la referencia indexada con el valor (cero saltos, sin `Resources`), como hoy. Después se sube. Un contenido direccionable en R5 (`Contenedor/id#hijo`) es un nodo con identidad (contenedor, versión, fragmento): casa con `:above`/`:below` cuando la entrada lo nombra exactamente; un `#id` local sigue sin ser miembro.
- **Una jerarquía por recorrido.** Cada recorrido sigue un solo parámetro de jerarquía (el elemento con la extensión); con varios (p. ej. `CarePlan`), cada uno por separado, sin mezclar aristas. Tests: ciclos, hermanos con el mismo id en contenedores distintos, el mismo id en tipos distintos, y los límites exactos de profundidad y nodos.
- **Versiones: cambios explícitos de comportamiento.** Con la política nueva cambian dos aserciones de la 011b (`hierarchy_spec_test.go`: una arista sin versión casaba con las dos versiones de la raíz, y `:above` alcanzaba un ancestro por `Fallback`). Se reemplazan a la vista, con la enmienda en la ADR-013 y la ADR-014. Se distingue la igualdad exacta (no necesita la versión) de un salto que necesita una versión que falta (indeterminado).
- **Costo (D1+D2).** Antes de retirar `descendants`, un benchmark con fixtures anchos y poco profundos y otros profundos y compartidos compara el recorrido hacia arriba con el inverso por lotes: llamadas al backend, lotes y tiempo, con un presupuesto escrito. El inverso se conserva donde sus respuestas también pasan los oráculos de historia y contenidos. Si el costo por `Match` repite recorridos, se evalúa una caché compartida opcional (opción de `Match`), con su ADR.
- **D3, extracción.** El resolvedor de FHIRPath solo recibe el texto de la referencia: para `Tipo/id#hijo` no puede saber el tipo del destino. Esos valores no se adivinan: el parámetro con filtro de tipo (`resolve() is X`) recibe una advertencia `incomplete`. `Reference.type` se guarda en el índice para la consulta, no para la evaluación. Tests por `Extract` con y sin `type`.
- **D3, gramática.** El índice guarda la URL tal cual (con fragmento) y la localidad (servidor o externa) se decide en la consulta, con la base, como hoy. Una URL absoluta con fragmento sigue pasando por la comparación de canonicals donde hoy lo hace (`KindUnknown`): tests con la misma escritura contra entradas literales y canonicals, bases locales y externas. Una referencia calificada desde un contenido hacia su propio contenedor o un hermano es inválida en R5 (debe ser `#`/`#id`): no se resuelve al contenedor.
- **D3, `_revinclude` hacia un contenido: pérdida conocida.** `Referencing` recibe tipo e id del destino; un backend conforme puede no devolver a quien nombra `Observation/123#pat` cuando se pregunta por `Observation/123`. Sin una interfaz nueva no se puede descubrir; se deja como pérdida conocida con un test contra un backend que cumple exactamente el contrato actual.
- **D4 con `Edges` nil.** La arista sintetizada no trae fragmento: se verifica contra el índice del recurso devuelto (`Identified.Result`, sus referencias del parámetro); si no se puede, no se admite. Tests con hermanos y con una referencia común bajo las mismas restricciones.

### Ajustes v4 (ronda adversarial 3, §8.3)

- **`:[type]` y contenidos (D3).** Se reemplaza el punto de D3 sobre `subject:Patient`: con `:[type]` el valor es solo un id y equivale a `subject=Patient/id` (R5 search, modificador `[type]`). Un Patient en `Observation/123#pat` es otra identidad: ni `subject:Patient=pat` ni `subject=Patient/pat` casan con él, con o sin `Resources`; solo la búsqueda calificada `subject=Observation/123#pat` casa. Se mantiene la regla del parser (id solo).
- **Elegibilidad de jerarquía sobre el hijo (D1+D2, D3).** `:below`/`:above` con `Contenedor/id#hijo` (relativo o absoluto del servidor) juzga la jerarquía por el tipo del **hijo**: decide `Reference.type` o la restricción de destinos cuando bastan; si no, se resuelve el hijo (`Get` del contenedor). Cambian la validación de `parse` (tipo explícito fuera de la jerarquía) y el ruteo del matcher (URL local con contenedor de otro tipo no va a la comparación de canonicals si trae fragmento). Tests por `Parse` → `Match` en las dos escrituras, y un parámetro con varios destinos donde el hijo no es elegible.
- **Fragmento vacío ambiguo (D4).** Una arista con `Fragment` vacío, venga de `Edges` nil o de un backend que no lo llena, se verifica contra el índice del parámetro en el `Result` devuelto. Tests con `Edges` poblados y sin fragmento: hijo inexistente (no se incluye) e hijo de otro tipo válido (se incluye).
- **Completitud de las jerarquías (D1+D2).** Además de las dos aserciones de §Ajustes v3, cambian dos decisiones de la 011b, que quedan registradas en la ADR-014 con el `(match, error)` esperado por recorrido: una referencia colgante (`Location/Nowhere`) contra raíces no relacionadas ya no es `false` sin error si el recorrido hacia arriba no la puede leer (se fija qué responde), y la incompletitud del índice inverso deja de dar `ErrIndeterminate` cuando las lecturas hacia arriba completas refutan la pertenencia.
- **`_sort` con fragmento (D3).** La clave de orden de una referencia literal con fragmento es la URL completa, como el `KindUnknown` que la precedía: dos hermanos no colapsan al reextraer. Test con `SortKeys` antes y después de reextraer.

## 4. Excepciones a la regla 5

- D3: ninguna palabra FHIR nueva; el dato de versión va en `queryrules.go`.
- D1, D2, D4: ninguna.
- ADR nueva: **ADR-014** («Contenidos, historia y fragmentos entre contenedores»: el recorrido hacia arriba, la política de la arista sin versión, la tabla de D3), y enmienda a la ADR-002 (gramática) y a la ADR-013 (lista de pérdidas).

## 5. Criterio de salida

1. Cada pérdida corregida (P1, P3, P4, P6) tiene un `TestSpec*` que falló antes del cambio, en las versiones donde aplica, y su `TestKnownLoss*` desaparece.
2. P2 y P5 quedan en la ADR con su test y su motivo; la observación de P2 está redactada.
3. Oráculos (hallazgo 8): grafos de fuente escritos a mano además de los ejemplos: ids de contenidos repetidos entre contenedores, padres históricos que cambian, aristas de hermanos que no alcanzan. El oráculo conserva versión, fragmento y alcance del contenedor; hay mutaciones que quitan cada uno y deben fallar. `TestChainOracle` y `TestIncludeOracle` cubren D3 (R5) y D4 sobre fixtures acotados. Pisos por versión.
4. Mutaciones de cada pieza, detectadas; suite completa sin sobrevivientes.
5. `make check`, `make check-packages` y CI en verde. Costo de la raíz en frío medido contra el de main (`7ff9a1b`) con margen explícito bajo el `-timeout 20m` (el runner es unas 2,2 veces más lento).
6. Code review con Codex hasta converger (máximo 3 rondas).

## 6. Tests y datos

- Casos a mano por pieza, citando la sección, en R4, R4B y R5 (D3 solo R5, con un test que fija que R4 y R4B no la entienden).
- Oráculos de fuente sobre los ejemplos oficiales y los generados (ya en el repo).
- Metamórficos: reordenar `contained`, renombrar ids de contenidos de forma consistente → mismo resultado.
- Fuzzing: `FuzzParseReference` (o el existente de la gramática) con fragmentos.

## 7. Dependencias

Ninguna nueva.

## 8. Registro

### 8.1 Ronda adversarial 1 (Codex, 26-12-2026)

Los 8 hallazgos, verificados contra el código y la especificación (references R5 líneas 494-506 de `.cache/spec-011b/ref-R5.txt`), se **aceptan**:

1. **Alta.** D1 miraba los contenidos del recurso juzgado, no los del camino. → D1+D2: recorrido hacia arriba desde cada entrada.
2. **Alta.** D2 citaba la regla de `_include`; la clausura histórica no la define la especificación, y un recurso actual puede apuntar a un padre histórico. → `Get` por la versión de cada arista, política escrita en la ADR-014, indeterminado sin evidencia.
3. **Alta.** D3 debía especificarse por forma y versión (`/_history/v#hijo` válida, `#hijo/_history/v` inválida, `#` obligatoria entre contenidos y su contenedor; canonicals con fragmento también en R4/R4B). → tabla de D3.
4. **Alta.** `Extract` indexaría el tipo del contenedor como tipo del destino. → `Reference.type` o desconocido con advertencia; familias en los parsers por variante compatible; `Result` viejos.
5. **Alta.** Ampliar `Referencing` cambiaba `_has` y `_revinclude`. → el contrato de `Resources` no cambia.
6. **Alta.** D4 fallaba antes en `includeParams`/`includeLevel`. → cambian las dos compuertas.
7. **Media.** P5 y P2 demasiado amplios. → P5 solo el caso local; P2 se reporta como falta de un SearchParameter.
8. **Media.** Oráculos con pisos podían certificar uno con pérdidas. → grafos a mano, mutaciones de versión/fragmento/alcance, costo medido.

### 8.2 Ronda adversarial 2 (Codex, 26-12-2026)

Codex confirma que la v2 resuelve los hallazgos 1, 6, 7 y 8 de la ronda 1 y que la política de la arista sin versión es defendible. Siete hallazgos nuevos, verificados contra el código citado (`query/resources.go:31` y `:87`, `extractor.go:533`, `query/match.go:83`, `query/hierarchy_spec_test.go:352` y `:453`) y la especificación (R5 references líneas 494-506), todos **aceptados** (ajustes v3 en §3):

1. **Alta.** `_revinclude` hacia `Contenedor/id#hijo` no se puede descubrir con `Referencing`. → pérdida conocida, sin interfaz nueva.
2. **Alta.** El resolvedor de FHIRPath no ve `Reference.type`. → `incomplete` en los parámetros con filtro de tipo.
3. **Alta.** Igualdad antes del recorrido; contenidos direccionables en R5; una jerarquía por recorrido. → ajustes v3.
4. **Alta.** Localidad en la consulta, URLs tal cual, comparación de canonicals intacta, referencias calificadas desde un contenido a su contenedor inválidas. → ajustes v3.
5. **Media.** Dos aserciones de la 011b cambian. → se reemplazan explícitamente con enmienda de ADR.
6. **Media.** `Edges` nil en D4. → verificación contra el índice del recurso devuelto.
7. **Media.** Costo del recorrido por entrada. → benchmark comparativo con presupuesto antes de retirar el inverso.

### 8.3 Ronda adversarial 3 (Codex, 26-12-2026): no converge

Cinco hallazgos (3 altos), verificados contra la especificación (R5 search §3.2.1.5.5.1.x, `:[type]`: «the value format is restricted to only [id]» y equivale a `subject=Patient/23`) y el código citado. Todos parecen correctos y corregibles en el plan, sin cambiar su forma:

1. **Alta.** `subject:Patient=pat` no debe casar con `Observation/123#pat` (identidad distinta) ni quedar indeterminado sin `Resources`: el v3 lo contradecía. → mantener la regla del id solo; solo la búsqueda calificada con fragmento casa.
2. **Alta.** `:below=Observation/123#ward` (un Location contenido): la elegibilidad de jerarquía se juzga sobre el hijo, no sobre el tipo del contenedor (`parse.go:375-385`, `hierarchy.go:88-107`).
3. **Alta.** D4 con `Edges` no nil sin `Edge.Fragment`: el vacío es ambiguo; verificar también contra el índice del recurso devuelto.
4. **Media.** Otras dos aserciones de completitud de la 011b cambian (`TestSpecHierarchyBelowAndAbove`, `TestSpecHierarchyIncompleteReferrers`): registrarlas como decisiones y fijar `(match, error)` por recorrido.
5. **Media.** `_sort` de una referencia con fragmento: preservar la URL completa como clave para no colapsar hermanos al reextraer.

Por la regla de 3 rondas no se abre una cuarta; se consulta al usuario.

**Plan v4 aprobado por el usuario (26-12-2026).** Implementación en tres fases: 1, D1+D2; 2, D3; 3, D4 y D5.

**Decisión del usuario (26-12-2026): «Aplicar sin ronda 4».** Los 5 hallazgos de la ronda 3 se aplican en «Ajustes v4» (§3).

### 8.4 Fase 1 (D1+D2): la subida de las jerarquías (26-12-2026)

**Cambios.** `query/hierarchy.go`: `hierarchical` juzga `:below` y `:above` con un solo recorrido hacia arriba (`climb`) con `Resources.Get` en lote; se retiraron `descendants`, `ancestors` y la caché por valor (`hcache`). Igualdad exacta primero (sin `Resources`); una jerarquía por recorrido (cada parámetro de `CarePlan` aparte); `#id` se resuelve en el `Result.Contained` del contenedor del nodo (sin ser miembro del conjunto; la arista `#` de un contenido es su contenedor); cada arista en la versión que nombra y una arista sin versión contra la actual; memoización por (tipo, id, versión pedida) de las lecturas y de cada subida dentro de un `Match` (`hierarchyMemo`, compartido con los destinos de una cadena). El contrato de `Resources` no cambia. `Include` no recorre jerarquías: no cambia. ADR-014 (nueva, con la tabla de qué responde cuando falta evidencia) y enmienda de la ADR-013 (pérdidas P1 y P3 fuera de la lista; sus `TestKnownLoss*` ahora son `TestSpec*`).

**Tests (primero, fallaron antes del cambio).** `query/hierarchy_walk_test.go` (nuevo): contenido intermedio en los dos sentidos, ids de contenidos repetidos entre contenedores y a lo largo de un camino, hermanos que no alcanzan, ciclos de contenidos, el mismo id en tipos distintos, padres históricos que cambian, sala actual → piso histórico → sitio, CarePlan sin mezclar `basedOn`/`partOf`, topes exactos de niveles y nodos, `Result` viejo sin contenidos indexados, arista `#`, memoización con un espía (4 `Get` y 0 `Referencing`), evidencia faltante y completitud del índice. R4, R4B y R5. Los esperados salen de la especificación y de este plan, escritos a mano.

**Aserciones de la 011b reemplazadas a la vista** (`query/hierarchy_spec_test.go`, cada una con comentario que cita este plan y la ADR-014):
1. Una arista sin versión casaba con las dos versiones de la raíz (`TestSpecHierarchyVersionedQueryFollowsOnlyMatchingEdges`): con `:below=root/_history/1` ahora casan solo `other` y `g-of-other` (antes también `unversioned`, `g-plain` y `g-same`), porque la actual de `root` es la 2.
2. `:above` alcanzaba un ancestro por el respaldo de la raíz (`TestSpecHierarchyAboveVersionedFallbackIsIndeterminate`, antes `…DoesNotPinTheRootVersion`): `(match, error)` por entrada con `:above=root/_history/2` y solo la 1 en el servidor: `root/_history/1` → `(false, ErrIndeterminate)`, `root/_history/2` → `(true, nil)` (igualdad), `top` → `(false, ErrIndeterminate)`.
3. La referencia colgante (`TestSpecHierarchyBelowAndAbove`): con `:below` y una entrada `Location/Nowhere` que no es la raíz, `(false, ErrIndeterminate)` (antes `false` sin error); con `:above`, `(false, nil)`.
4. La incompletitud del índice inverso (`TestSpecHierarchyIncompleteReferrers`): con `Referrers.Incomplete` y lecturas hacia arriba completas, `B1` bajo `BuildingA` es `(false, nil)` (antes `ErrIndeterminate`); `A101`, `(true, nil)`. La completitud pasa al parámetro de cada nodo del camino (`TestSpecHierarchyIncompleteIndexIsIndeterminate`).

Las otras tres aserciones de versión (`…VersionedQueryRespectsTheEntryVersion`, `…AboveVersionedMissingParentIsExcluded` y la mitad `:above` de la primera) se conservan sin cambio: una arista que nombra una versión que el servidor no tiene, con una consulta versionada, no se sigue (R5 §3.2.1.7.8.1).

**Benchmark y decisión del inverso** (`query/hierarchy_bench_test.go`; Apple M-series, backend en memoria, `-benchtime 300x`; el recorrido inverso de la 011b está reescrito en el test con la API pública):

| fixture | subida: solicitudes / lotes / ns por op | inverso: solicitudes / lotes / ns por op |
|---|---|---|
| ancho y poco profundo (931 nodos, 2 niveles), acierto | 3 / 3 / 1 800 | 931 / 3 / 146 000 000 |
| ancho y poco profundo, sin acierto | 7 / 7 / 4 600 | 931 / 3 / 150 000 000 |
| profundo y compartido (12 niveles, una entrada por nivel), acierto | 2 / 2 / 1 500 | 13 / 13 / 18 000 |
| profundo y compartido, sin acierto (raíz con un hijo) | 13 / 13 / 40 000 | 2 / 2 / 2 400 |

**Presupuesto** (lo hace cumplir `TestHierarchyUpwardBudget`, salvo el tiempo): solicitudes y lotes de `Get` ≤ entradas × (profundidad + 1); nada de `Referencing`; en el ancho, al menos 20 veces menos solicitudes que el inverso; tiempo de la subida < 100 µs/op en memoria en los cuatro (no se hace cumplir por el ruido del reloj). Cumple los cuatro. **Decisión: el inverso se retira.** Solo gana donde el subárbol de la raíz es más chico que la cadena de la entrada (el último caso: 13 lotes secuenciales contra 2), a costa de leer todo el subárbol en el caso ancho (931 solicitudes, 150 ms) y de no pasar los tests de historia ni de contenidos (no ve versiones históricas ni `#id`). No se conserva en el código; la comparación queda en el benchmark. Una caché compartida entre `Match` (opción) no hizo falta: la memoria por `Match` basta (el peor caso medido, 40 µs).

**Mutaciones** (`scripts/mutations.py`, ids exactos, un worker): HI2, HI4 y HI5 se reanclaron a la subida; HI1 y HI6 se quitaron con el inverso; HI3 sigue igual; HU1 a HU18 nuevas: quitar la versión de la arista (HU1), el alcance del contenedor de `#id` (HU2, HU3), ciclos de contenidos (HU4), mezclar parámetros de jerarquía (HU5), un recurso faltante como false (HU6), el respaldo de la raíz (HU7), la advertencia de índice incompleto (HU8), la versión fijada (HU9), contenidos como miembros (HU10), lecturas sin memoria (HU11), una versión inexistente seguida con una consulta versionada (HU12), un padre colgante con versión como miembro (HU13), contenidos sin indexar (HU14), la arista `#` (HU15), `:above` con contenidos (HU16), la versión del nodo no fijada (HU17) y la memoria de subidas que no distingue si la consulta es versionada (HU18). Las 22 (HI2 a HI5, HU1 a HU18) quedaron detectadas, con `TMPDIR=/Volumes/dev/tmp MUTATION_WORKERS=1 python3 scripts/mutations.py <ids>`. En la primera pasada HI5 y HU3 no se detectaban, HU8 y HU17 no compilaban (variable sin uso) y HU18, como estaba escrita (la bandera de raíz), era equivalente: no hay forma de que la entrada y el valor tengan el mismo punto de partida sin que casen por igualdad antes de subir. Se agregaron `TestSpecHierarchySameIDInDifferentTypes` (un tipo ajeno que apunta de vuelta a un Location) y `TestSpecHierarchySameContainedIDInTheSameLevel`, un caso OR de un valor versionado y otro sin versión en `TestSpecHierarchyMissingEvidence`, y se reescribieron HU8, HU17 y HU18. Se borraron el `__pycache__` y los reportes parciales de `docs/evidence/`; no se corrió `make mutations` completo ni `make check-packages`.

### 8.5 Fase 2 (D3): `Tipo/id#hijo` (26-12-2026)

**Cambios.** Solo R5 entiende la forma (el dato es `qualifiedContained` en `versionRules`, `queryrules.go`, y en `query/matchrules.go`; ningún nombre de recurso nuevo en producción). `reference.go`: `parseReference` lee `[base/]Tipo/id[/_history/v]#hijo` (relativa o absoluta) con `Fragment` = hijo, `Type`/`ID`/`Version` = contenedor y `URL` = texto entero; `Tipo/id#hijo/_history/v`, un hijo que no es id o una consulta siguen `unknown`; `ParseReference` y `ParseReferenceValue` conservan su firma (leen como R4) y sus variantes `…For(…, fhirVersion)` reciben la versión. `index.go`: `Reference.TargetType` (Reference.type del hijo; `adr001.go` lo guarda). `extractor.go`/`warning.go`: el resolvedor de FHIRPath solo ve el texto, así que un parámetro con filtro de tipo (`resolve() is X`) que topa con `Tipo/id#hijo` recibe `incomplete` (`reasonFragmentTarget`, una sonda por evaluación). `query/match.go`: el locator lleva `frag` y `sameResource` lo compara (`Observation/123` y `Observation/123#pat` son identidades distintas); un valor URL absoluta con fragmento sigue siendo un canonical (`ParseReferenceValueFor` no lo toca) y `Parse` lo convierte a la forma local solo si su ruta es `Tipo/id[/_history/v]` bajo una `Base`; contra entradas con fragmento también se compara como canonical. `query/matchchain.go`: `followFragment` lee el contenedor (con la versión que nombra) y sigue al hijo; `invalidQualified` no resuelve la forma calificada de un contenido hacia su contenedor (R5). `query/include.go`: `_include` de `Contenedor/id#hijo` incluye al contenedor (ADR-012) si el hijo es de un tipo del parámetro y de `:Target` (`fragGet`, lotes con `dedupe`); `_revinclude` hacia un contenido sigue siendo pérdida conocida. `query/hierarchy.go`: la elegibilidad y la igualdad se juzgan por el tipo del hijo (`childType`: `Reference.type`, un único destino del parámetro, o leer el contenedor); la subida agrega nodos `frag`. `query/sort.go`: la clave es la URL entera. `query/resources.go`: `MemoryResources.Referencing` salta las entradas con fragmento. Los ajustes v4 mandan: `:[type]` sigue siendo solo id (`subject:Patient=pat` no casa con `Observation/123#pat`).

**Dorado.** Medido antes de tocarlo: 0 de las 4 146 referencias de los 2 822 ejemplos oficiales de R5 (27 890 en R4, 4 002 en R4B) usan `Tipo/id#hijo`; `make golden` (`SEARCHINDEX_UPDATE_GOLDEN=1`, `TestOfficialExamples`, `TestGeneratedResources`, `TestUnresolvedBindingsGolden`) no deja diff en `testdata/`: **0 referencias cambian**. La forma solo aparece en los tests y en las clases de los oráculos.

**Tests (primero; fallaron antes del cambio, salvo los tres que fijan lo que no debía cambiar: `TestSpecFragmentSortKey`, `TestSpecFragmentQualifiedFromContainedIsInvalid` y `TestKnownLossRevIncludeTowardAContainedChild`).** `reference_fragment_test.go` (raíz): formas por versión (`TestSpecReferenceFragmentForms`), valor de consulta, `Extract` con y sin `Reference.type` y su advertencia, y la ida y vuelta de un `Result` viejo. `query/fragment_spec_test.go`: casamiento en las dos escrituras, `:[type]` solo id, cadenas (versión del contenedor, hijo colgante, sin `Resources`, contenedor sin contenidos indexados), `_include`, la pérdida de `_revinclude` contra un backend que cumple solo el contrato (`strictResources`), jerarquías (hijo, varios destinos, el tipo del hijo manda), la forma calificada desde un contenido (jerarquía, cadena e `_include`), la clave de `_sort`, resultados viejos y nuevos, y `MemoryResources`. **Aserciones de la 011b reemplazadas a la vista:** `TestSpecChainReferenceToAnotherResourcesContained` (R5 sigue al hijo con un `Get`; R4 y R4B no leen nada) y `TestKnownLossIncludeReferenceToAnotherContainersContained`, ahora `TestSpecIncludeReferenceToAnotherContainersContained`; `TestSpecContainedInAnotherResourceIsUnknown` (R5 lee la forma, con y sin `Reference.type`). El oráculo de fuente (`readReferenceFor`, `rawNodesFor`) lee la forma de R5 sin `Extract`.

**Oráculos.** `TestChainOracle`, clase `fragment` (400 contenedores por versión, contenidos de otros recursos con y sin versión del contenedor): R5 600 positivos y 600 negativos certificados (396 indeterminados: parámetros con filtro de tipo); R4 0/1 600 y R4B 0/1 604. Pisos `{480,480}` en R5 y `{0,1280}` en R4/R4B. `TestIncludeOracle`, clase `fragment`: R5 127 con inclusión y 54 sin; R4 y R4B 0 con inclusión (166 y 163 casos); pisos `{100,40}` y `{0,130}`. El oráculo de includes juzga el filtro de tipo solo sobre el término de la expresión del tipo de la página.

**Mutaciones** (`scripts/mutations.py`, ids exactos, un worker, `docs/evidence/2026-12-26-1107-mutations.md`). Nueva familia FR1 a FR23 (quitar el fragmento, la versión del contenedor, la regla de R5 en la lectura y en el matcher, `invalidQualified`, el tipo del hijo en cadenas, jerarquías, `_include` y la subida, `Reference.type` guardado, la advertencia, la clave de `_sort`, la exclusión de `Referencing`, `localFragment`, la gramática de id del hijo y el oráculo): las 23 detectadas. Primer pase: FR5, FR7, FR9, FR16, FR17, FR22 y FR23 no se detectaban; se agregaron `TestSpecFragmentQualifiedChainFromContainedToItsContainer`, `TestSpecFragmentHierarchyChildTypeDecides`, `TestSpecFragmentIncludeQualifiedFromContainedToItsContainer`, `TestSpecMemoryResourcesReferencingSkipsFragmentEntries` y la variante con `Reference.type` de `TestSpecContainedInAnotherResourceIsUnknown`; FR7 era un equivalente (el filtro de tipos de `follow` se repite en `chain`) y se cambió por «juzga el contenedor, no el hijo». Existentes que perdieron su ancla y se reanclaron (todas detectadas): C11, S13, A4, CH8, CH20, CH24, CH37, CH43, CV6, R2b2, R2e, R2f, IN11, HI2, HI5, HU7, HU17 y HU18. Se quitaron R1e, R1e2, R2c y R2f2 (la fase 1 las cubrió con HU1, HU13 y HU16: su código ya no existe) y R3b (equivalente desde la fase 1: con una consulta versionada el nodo de respaldo ya no se sigue). Las pistas de un primer reporte (`docs/evidence/`) solo aceleraron la búsqueda.

**Decisiones donde el plan era ambiguo.** (1) Los componentes de un composite no llevan la sonda de `incomplete` (`x.evaluate(..., nil)`). (2) Un valor con URL absoluta y fragmento sigue siendo un canonical en `ParseReferenceValueFor`; la conversión a la forma local está en `Parse`, que conoce las `Base`. (3) La forma calificada de un contenido hacia su contenedor es inválida en R5 y no se resuelve, con y sin fragmento. (4) `childType` toma el único destino de un parámetro sin leer; con varios, `Reference.type` o el contenedor. (5) `MemoryResources.Referencing` salta las entradas con fragmento, igual que cualquier backend que cumple el contrato. (6) `Reference.type` no rellena `Type` (es del contenedor).

**Pendiente de verificar por quien llame.** `make check` (ver el cierre abajo) y, con `make check-packages`, las clases `fragment` de los oráculos con las tres versiones.

### 8.6 Fase 3 (D4, D5) (26-12-2026)

**D4: cambios.** `query/include.go`. `includeParams` (la compuerta de `Parse`) y `includeLevel` (el filtro por recurso de la página) se relajan para una página de tipo canónico cuando el parámetro puede nombrar un hijo canónico (`fragmentChild`): `target` y `:Target` se aplican al **hijo** y solo en las aristas con fragmento (`fragOnly`); la referencia común y `Referencing` siguen exigiendo que la página sea destino. `rcanonReq` lleva `fragOnly` y la lista de tipos del hijo (`childTargets`, la misma de `_include`: `:Target` filtra al hijo). La arista con `Fragment` vacío (de `Edges` nil o de un backend que no lo llena) se verifica con las referencias canonical del parámetro en el `Result` del referente (`canonicalEdgeFragments`, con la misma regla de versión que `MemoryResources`, que ahora la comparte: `canonicalVersionMatches`); sin evidencia se admite solo como referencia común y nunca en `fragOnly`. Sin métodos nuevos en `Resources` ni dependencias. No había `TestKnownLoss*` propio para P6 («sin test propio» en la ADR-013): se agregaron `TestSpec*` y se quitó el ítem de la lista.

**D4: tests (primero; fallaron con las compuertas de antes).** `query/revinclude_fragment_spec_test.go`: destino explícito, comodín, comodín con destino, hijo de otro tipo, hijo inexistente, hermanos (otro contenedor, otra versión, otra URL), referencia común, aristas sin fragmento (`Edges` nil y `Edges` sin su fragmento), un backend que no filtra por URL ni versión, un `Result` sin evidencia, página con contenidos sin indexar (`NoteCanonicalNotResolved`), las compuertas de `Parse` (incluidos errores que se conservan) y una página no canónica. R4, R4B y R5; los esperados salen de R4 §2.3.0.6 / R5 §2.1.3.0.8 y R4 §3.1.1.5.4, escritos a mano. Con las compuertas de antes fallan `...FromAnotherTypeContainer`, `...EdgeWithoutFragment` y `...ParseGates`.

**D4: oráculo.** `TestIncludeOracle`, clase `fragment reverse` (`revFragment`): la referencia canonical de un recurso real se reescribe como `U|v#c1`; la página es un canónico sintético de un tipo que el parámetro no declara, con `U`, una versión que la referencia cubre o no y un hijo `c1` de un tipo declarado o no; tres backends (con fragmento, sin él, `Edges` nil). El esperado sale de la declaración del parámetro y de la regla de versión escrita en el oráculo. Medido: R4 238 con inclusión y 62 sin; R4B 242/58; R5 33/12 (pocos recursos con una sola referencia canonical en R5). Pisos `{190,45}` en R4 y R4B y `{26,9}` en R5.

**D4: mutaciones** (`scripts/mutations.py`, ids exactos, un worker, `docs/evidence/2026-12-26-1236-mutations.md`). Familia nueva **RV1 a RV7 y RV9 a RV16**: compuertas sin relajar (RV1 a RV4), la página solo-fragmento admite referencias comunes (RV5, RV6), `:Target` aplicado al contenedor y no al hijo (RV7), arista vacía sin verificar (RV9), la verificación sin URL ni versión (RV10), sin ver las referencias comunes (RV11), el tipo de la página, el destino canónico y el parámetro canónico en `fragmentChild` (RV12 a RV14), el oráculo sin la regla de versión (RV15) y contenidos sin indexar (RV16). Se reanclaron R1b4, R3a, R3a2 y IN14 (R3a3 también se corrió: toca `resources.go`). Resultado de la corrida final (20 ids): las 20 detectadas, 0 sobrevivientes.
Dos sobrevivientes de la primera corrida llevaron a un test cada uno (RV12: `...NeedsACanonicalPage`; RV16: `...NeedsTheContainedIndex`); RV8 (ignorar el caso «`:Target` que el parámetro no declara») era equivalente, porque `Parse` ya lo rechaza: se quitó el código muerto y la mutación. Tres no compilaban (RV7, RV10, RV15) y se corrigieron.

**D5: medición** (`TestSpecCanonicalVersionParameterGap`, de los packages núcleo oficiales R4 4.0.1, R4B 4.3.0 y R5 5.0.0 y de los tipos canónicos de las definiciones; se salta sin packages, con `make check-packages`). Tipos canónicos con el elemento `<T>.version` y sin `SearchParameter` núcleo `version` con ese tipo en `base`:

| Versión | Tipos canónicos | Con `version` y sin `SearchParameter` | Sin el elemento `version` |
|---|---|---|---|
| R4 4.0.1 | 29 | ninguno | `NamingSystem` |
| R4B 4.3.0 | 30 | ninguno | `EvidenceReport`, `NamingSystem` |
| R5 5.0.0 | 35 | `ObservationDefinition`, `SpecimenDefinition`, `TestPlan` | `EvidenceReport`, `MedicationKnowledge` |

P2 sigue siendo pérdida conocida (sin cambio de código): en R5 una consulta `url|2` o un `_include` por canonical no resuelve la versión de esos tres tipos.

#### Observación para HL7 (borrador, sin publicar)

**Title:** R5 core: `ObservationDefinition`, `SpecimenDefinition` and `TestPlan` have a `version` element but no `version` SearchParameter

**Summary.** In FHIR R5 (5.0.0), `CanonicalResource.version` is the business version of a canonical resource (R5 references, §2.1.3.0.6 and the `CanonicalResource` page). The canonical-reference version rules (R5 references §2.1.3.0.7, `url|version`, including partial versions) and the search rules that resolve them (R5 search §3.2.1.6.2 and §3.2.1.7.8.1) work through the resource's `url` and `version`. For most canonical resource types the core package publishes the shared SearchParameter `CanonicalResource-version` (code `version`, type `token`), whose `base` lists 30 types and whose expression is the union of their `<Type>.version` elements.

**Measurement.** Using `hl7.fhir.r5.core#5.0.0`, taking the resource types that implement `CanonicalResource` (directly or via `MetadataResource`), 35 types in total, 3 have a `version` element in their snapshot and no SearchParameter with `code = version` whose `base` contains them: `ObservationDefinition`, `SpecimenDefinition`, `TestPlan`. Two further canonical types (`EvidenceReport`, `MedicationKnowledge`) have no `version` element at all, which is a related but separate question. In R4 (4.0.1) and R4B (4.3.0) every canonical type that has a `version` element has the SearchParameter. The check is reproducible with a test that reads the three core packages.

**Why it matters.** A server or library that resolves `url|version`, a `version` search or a version-aware `_include` follows the published SearchParameters, as the specification does not define another way to search by version. For these three types the version cannot be searched or resolved, even though the element exists and the resource is canonical. Reading the element directly is not an option for implementations that derive everything from the published definitions.

**Proposal.** Add `ObservationDefinition`, `SpecimenDefinition` and `TestPlan` to the `base` of `CanonicalResource-version`, with `ObservationDefinition.version`, `SpecimenDefinition.version` and `TestPlan.version` in its expression (or publish one SearchParameter per type, as for other shared codes). Separately, say whether `EvidenceReport` and `MedicationKnowledge` are meant to be canonical resources without a business version.

### 8.7 Code review, ronda 1 (Codex) (26-12-2026)

12 hallazgos. **Aceptados con su sonda: 1 a 9, 11 y 12.** El **10 se rechaza**: ninguno de los 26 composites del núcleo de R5 usa `resolve()`, así que el fragmento no llega a un composite.

| # | Hallazgo | Cambio |
|---|---|---|
| 1 | Con `Contenedor/id#hijo`, `:above` tomaba el tipo de la raíz del contenedor | El tipo es el del valor, o el del hijo elegible (`query/hierarchy.go`) |
| 2 | La memoria de subidas confundía `Observation/box#ward` y `Encounter/box#ward` | La clave incluye el tipo del punto de partida |
| 3 | El alcance inicial perdía la versión y la arista `#` releía el contenedor actual | `container.version` (`IdentityVersion` o la leída); `#` se resuelve en el `Result` que ya se tiene, también desde una entrada `#`. Sin versión conocida, no satisface una consulta versionada |
| 4 | La forma calificada desde un contenido casaba como punto de partida de una jerarquía | `invalidQualified` antes de la igualdad y de subir |
| 5 | Un padre colgante satisfacía cualquier versión pedida | Se nombra sin versión; queda indeterminado |
| 6 | El tipo del hijo se leía de una versión de respaldo | `Fallback` → indeterminado, al tipar y al subir por `Tipo/id#hijo` |
| 7 | Una arista sin fragmento y sin evidencia se admitía como común | Solo se admite si el índice tiene una referencia común con esa URL y versión |
| 8 | El tope de nodos se juzgaba después del lote | Se juzga antes: el punto de partida y a lo más `n` nodos |
| 9 | Un literal externo ignoraba el fragmento | Se compara la URL completa en los dos lados (`query/match.go`) |
| 11 | Sin `Canonicals`, la búsqueda D4 se omitía en silencio | `NoteCanonicalNotResolved` (`query/include.go`) |
| 12 | Los fixtures versionados de los oráculos no distinguían la versión actual | La actual (2) es el contenedor sin el hijo |

**Cambios de aserciones a la vista.** `TestSpecHierarchyContainedEdgeToItsContainer` esperaba que la arista `#` de la copia juzgada subiera a los padres del recurso guardado como actual: ahora `#` es la versión juzgada (hallazgo 3), y el test lo dice así (se llega a sí misma, y desde `MatchContained` a los padres del contenedor). La frase de §8.6 «sin evidencia se admite solo como referencia común» queda reemplazada por el hallazgo 7.

**Tests.** Las sondas pasaron a `query/hierarchy_walk_test.go`, `query/fragment_spec_test.go` y `query/revinclude_fragment_spec_test.go` como `TestSpec*` (3, 5, 7, 8 y 11 en R4, R4B y R5; las de `#hijo` solo en R5). El 6 suma el caso con `Reference.type`.

**Mutaciones** (ids exactos, un worker; `docs/evidence/2026-12-26-1646-mutations.md` y `2026-12-26-1701-mutations.md`). Nuevas: R1f1 a R1f9, R1f11 y R1f12. Se reanclaron CH11, CH15, HI4, HU6, HU7, HU12, HU18, FR18 y RV9; HU10 ya no compilaba desde la fase 2 y se corrigió. Con las de `hierarchy` y RV10, RV11 y RV16, las 40 quedan detectadas (HU10 y HU12 en el segundo reporte; en el primero no compilaban).

**Mutaciones completas sobre lo publicado (`7cf1f5b`, 26-12-2026; `docs/evidence/2026-12-26-1620-mutations.md`):** 634 juzgadas y 192 reutilizadas; dos sin detectar. HU10 no compilaba desde la fase 2 (`set.add` cambió de firma); la ronda 1 la reancló y se detecta. R3a3 (las aristas de `MemoryResources` pierden el fragmento) quedó sin detectar porque `Include` recupera el fragmento desde el índice del referente: el resultado no cambia, pero el backend de referencia incumple el contrato de `Canonicals`. Se agregó `TestSpecMemoryResourcesCanonicalEdgesCarryTheFragment`, que la detecta. Correcciones de la ronda 1 copiadas al repo desde la copia de verificación: `make check` y `make check-packages` rc=0.

### 8.8 Code review, ronda 2 (Codex) (26-12-2026)

7 hallazgos, cada uno con su sonda con el esperado fijado antes de correrla. **Las siete fallaron: los siete se confirman y se corrigen.**

| # | Sonda (obtenido → esperado) | Cambio |
|---|---|---|
| 1 | `:above=box/_history/2` sobre el `#` de la versión 1: `true` → `false` (R4, R4B, R5) | Con `:above`, `#` es el contenedor en la versión juzgada; sin versión conocida no satisface una consulta que pide una (`query/hierarchy.go`) |
| 2 | `location:below=Observation/box#ward` desde `#room`: `false` → `true` (R5) | Un contenido alcanzado por una arista en un contenedor con identidad es el nodo `Tipo/id#hijo`; el `#id` del que parte la subida no |
| 3 | Consulta versionada con un contenedor `_history/1` que no existe: `false` → indeterminado (R5) | La regla de «arista versionada que no se resuelve, no se sigue» no vale con fragmento: el hijo es desconocido |
| 4 | Literal externo con `_history` y fragmento, igual a sí mismo: `false` → `true`; `:below`: `false` → `true` (R5) | La versión del `_history` va en la URL; `:below` externo compara la URL completa (`query/match.go`) |
| 5 | `#` en una cadena sin `Identity`: `false` → indeterminado (R4, R4B, R5) | Se sube desde el `Result` que se tiene; sin un camino probado, indeterminado |
| 6 | El test del hallazgo 3 de la ronda 1 no tenía un positivo fijado | `TestSpecHierarchyContainerIsTheJudgedVersion` exige `:below=box/_history/1` → `true`; la mutación R2f6 (sin la versión en el alcance `#`) lo hace fallar |
| 7 | Dos hijos de un contenedor lo leían dos veces: 3 lecturas → 2 (R5; en R4 y R4B la forma no se entiende y el escenario no existe) | `getMemo` pide cada recurso una vez por lote |

**Tests.** Las sondas pasaron a `query/hierarchy_walk_test.go` y `query/fragment_spec_test.go` como `TestSpec*`; ninguna aserción anterior cambió.

**Mutaciones** (ids exactos, un worker; `docs/evidence/2026-12-26-1930-mutations.md`): R2f1 a R2f7 y R1f1 a R1f9, R1f11 y R1f12, las 18 detectadas. R1f9, HU11, HU12, HU13 y FR18 se reanclaron; `docs/evidence/2026-12-26-1924-mutations.md` tiene HU11, HU12, HU13 y FR18 detectadas.

### 8.9 Code review, ronda 3 (Codex) y decisión del usuario (27-12-2026)

La ronda 3, la última, no convergió: 4 hallazgos, ninguno con una respuesta incorrecta. **Decisión del usuario (27-12-2026): «Corregir sin ronda 4».** Sondas con el esperado fijado antes de correrlas:

| # | Hallazgo | Sonda (obtenido → esperado) | Cambio |
|---|---|---|---|
| 1 (medio) | Un `#` con versión fijada exige un backend aunque basta la igualdad | R4, R4B y R5: `ErrNoResources` → un contenido que casa, sin error. Confirmado | La versión juzgada se aplica a `#` antes de la igualdad y de subir (`query/hierarchy.go`) |
| 2 (medio) | Sin `Identity`, un negativo que se puede probar sale `ErrIndeterminate` | R5: indeterminado → `false`; también con una arista del mismo parámetro que vuelve al contenedor. Confirmado | Con `:below`, si el valor nombra un contenido de un recurso de otro tipo, el recorrido completo prueba `false`; volver al contenedor del que parte la subida es un ciclo. `:above` no cambia (ADR-014) |
| 3 (bajo) | Falta el test del contenedor inexistente con versión | La sonda pasa; la mutación que revierte solo la mitad `!fd.Exists` de R2f3 deja verde el test anterior y hace fallar el caso nuevo. Era cobertura | Caso nuevo en `TestSpecFragmentHierarchyPinnedMissingContainerIsIndeterminate` |
| 4 (bajo) | El test de hermanos no cubre dos límites | Las sondas pasan; con la guarda `level > 0` quitada o sin la versión del contenedor del hermano, el test anterior queda verde y los casos nuevos fallan. Era cobertura | Casos nuevos en `TestSpecFragmentHierarchySiblingIsAMember` (el `#room` de partida y la versión 1 contra la 2) |

**Tests.** Las sondas pasaron a `TestSpecHierarchyAboveHashEqualityNeedsNoResources`, `TestSpecHierarchyHashWithoutIdentityProvesAnotherType` y los dos tests de fragmentos; ninguna aserción anterior cambió.

**Mutaciones** (ids exactos, un worker; `docs/evidence/2026-12-27-0908-mutations.md`): R3f1 (deshace el arreglo 1), R3f2 y R3f2b (las dos partes del 2), R3f3, R3f4a, R3f4b, R2f, R2f1 a R2f7 y R1f1 a R1f9, R1f11 y R1f12: 24 detectadas; R2f1 no compilaba en ese reporte tras el reanclaje y, corregida, se detecta en `docs/evidence/2026-12-27-0949-mutations.md`. R2f1 se reancló.

**Fuera de los 4 hallazgos, sin corregir:** sin `Identity`, una subida que parte de un `#id` contenido y llega a su arista `#` sigue siendo indeterminada, aunque el `Result` del contenedor está a mano. Es conservador (nunca un `false` falso).

### 8.10 Cierre (27-12-2026)

**Verificación sobre el código final** (con las correcciones de la ronda 3): `make check` y `make check-packages` terminaron con código 0.

**Mutaciones.** No hay una corrida completa sobre el código final. La evidencia son dos corridas, sin mutaciones sin detectar:

- La completa anterior a la ronda 3: [2026-12-26-2010](../evidence/2026-12-26-2010-mutations.md).
- Las que tocan `query/hierarchy.go`, el único archivo de producción que cambió después: [2026-12-27-1140](../evidence/2026-12-27-1140-mutations.md). Incluye las seis nuevas de la ronda 3.

Se empezó otra completa sobre el código final y se cortó, con el acuerdo del usuario, para no repetir horas de trabajo: llegó a 370, todas fuera de `query/` y todas detectadas; no dejó reporte. Lo que queda sin repetir con el código final son las demás mutaciones de `query/` y las que no alcanzó.

**Code review.** Tres rondas de Codex (§8.7 a §8.9). La tercera no convergió; el usuario decidió corregir sin una cuarta, así que las correcciones de esa ronda no tienen revisión de Codex.

**Benchmark.** [2026-12-27-1356](../evidence/2026-12-27-1356-bench-do.md), con `make bench-do`: `7ff9a1b` (antes del 012) contra `3c4a2e4` (el contenido de `main` tras el PR #9), en un droplet temporal de CPU compartida.

- **Tiempos de `Extract`, `Parse` y `Match`:** ninguna diferencia distinguible. El ruido entre rondas es grande, así que esto descarta un empeoramiento grande, no uno chico.
- **Memoria:** `Match` reserva 16 bytes más por operación, con las mismas asignaciones. El resto, sin cambios relevantes.
- **Jerarquías:** `BenchmarkHierarchy` compara los dos recorridos dentro de la versión nueva. Subir evita el caso caro de muchos descendientes y cuesta más en una jerarquía profunda cuando la respuesta es negativa.

**Queda abierto:** el caso conservador de §8.9 y la observación a HL7 de §8.6, en borrador y sin publicar.
