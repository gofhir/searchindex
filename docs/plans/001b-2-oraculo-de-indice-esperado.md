# Incremento 001b-2 — Oráculo de índice esperado

**Estado:** aprobado por el usuario (18-10-2026) · **Fecha:** 18-10-2026 · **Proceso:** `NUCLEO.md` §10
**Origen:** el review del 001b no convergió en 3 rondas (R3-1 a R3-3). Todos los hallazgos fueron debilidades del oráculo, que se había endurecido con restricciones sueltas. Decisión del usuario: rediseñarlo como un cálculo independiente del índice esperado, comparado por igualdad exacta.

## 1. Revisión previa

**Oráculo actual** (`generated_test.go`, commit `832c68f`):
- Procedencia por campo (`fieldPaths` con rutas ancladas al resultado).
- Completitud por campo+valor sobre todo el parámetro.
- Comprobación de referencias aparte.

**Defecto de diseño:** cada restricción mira un campo a la vez, nunca la entrada completa. Por eso pasan:
- un token con el `system` de un `coding` y el `code` de otro (P1);
- un `display` cruzado (P3);
- tokens duplicados (P5);
- la pérdida de una hoja `string` de un complejo (P2).

| Pieza | Decisión |
| --- | --- |
| Resultados de `fhirpath` como referencia de los filtros; ubicación por `Location()` o por valor único | **Se toma** |
| `fieldPaths` (estructura de los tipos de dato según `search.html`) | **Se mejora:** pasa de validar campos sueltos a *construir* las entradas esperadas |
| Procedencia y completitud por campo, y la comprobación de referencias aparte | **Se descarta:** las reemplaza la igualdad exacta de §2 |
| `expectedRef` (Kind, Type, ID y Version desde el texto escrito por `gen`) | **Se toma** |

**`server` y otras implementaciones:** sin cambios respecto del 001b. La diferencial contra `server` sigue siendo la referencia externa.

## 2. Diseño

Para cada instancia generada, cada `SearchParameter` `token`, `string`, `uri` o `reference`, y cada resultado `r` que da `fhirpath`, el oráculo **calcula las entradas esperadas** desde las hojas de `gen` bajo `r` y la estructura del tipo de `r`. Después exige:

> el multiconjunto de entradas del `Index` para el parámetro **=** la unión de las entradas esperadas de sus resultados.

**Lo no soportado sale de la tabla del oráculo, no del extractor** (hallazgo A1):
- Un resultado de un tipo que **no** está en la tabla no espera entradas, y su tipo **tiene que** figurar en `Unsupported`.
- Un resultado de un tipo que **sí** está en la tabla espera sus entradas, y su tipo **no puede** figurar en `Unsupported`.

La igualdad es exacta, entrada por entrada y campo por campo, `Kind` incluido. Los duplicados cuentan.

**Entradas esperadas por tipo del resultado.** Es la tabla de `search.html` §3.1.1.4.8-12 escrita de nuevo en el test, por separado de `adr001.go`:

| Parámetro | Resultado | Entradas esperadas |
| --- | --- | --- |
| token | `Coding` | Una: `{System: .system, Code: .code, Display: .display}` si alguna existe |
| token | `CodeableConcept` | Una por `coding[i]`: `{System, Code, Display: coding[i].*, Text: .text}`. Sin ningún `coding` y con `text`: `{Text}` |
| token | `CodeableReference` | Las de su `.concept` como `CodeableConcept` |
| token | `Identifier` | Una: `{System: .system, Code: .value, Text: .type.text, Types: type.coding[*].(system, code)}` |
| token | `ContactPoint` | Una: `{Code: .value}` |
| token | primitivo de texto | Una: `{Code: valor}` |
| token | `boolean` | Una: `{Code: "true"\|"false"}` |
| string | primitivo de texto | Una: `{Exact: valor}` |
| string | complejo | Una por hoja hija directa cuyo tipo **declarado** en la `StructureDefinition` es `string` o `markdown` |
| uri | primitivo | Una: el valor |
| reference | `Reference` con `reference` | Una: `{Kind, Type, ID, Version}` desde `expectedRef`, más `URL`, y `identifier` si existe |
| reference | `Reference` solo con `identifier` | Una: `{Kind: logical, Type: .type, IdentifierSystem, IdentifierValue}` |
| reference | `canonical` | Una: `{Kind: canonical, URL, Version}`, separados por `\|` |
| reference | `uri` | Una: `{Kind, URL}`, **sin** `Type` ni `ID`. Un `uri` de `gen` (`http://localhost/fhir/gen/…`) no es `Type/id`, porque `gen` no es un tipo de recurso (references.html §2.3.0.1; hallazgo A2, que es el mismo bug corregido en la ronda 1 del 001b) |
| reference | `CodeableReference` | La de su `.reference` |
| reference | un recurso | Una: `{Kind: resource, Type, ID: .id}` |

`Normalized` se calcula con el oráculo independiente del 001 (`oracleNormalize`, sobre `x/text`).

**Origen de cada fila** (hallazgos M3 y M4): cada fila de la tabla se marca **«spec»**, con la frase de `search.html` que la sostiene, o **«decisión ADR-001»**. Son de decisión:
- el `Coding` con solo `display`, que da un token sin código;
- el `ContactPoint` sin sistema;
- `Text` cuando todos los `coding` están vacíos;
- el filtro de los `type.coding` vacíos;
- la entrada vacía de un `Identifier` sin `system` ni `value`;
- `Kind`.

El texto de cada fila se alinea con la ADR-001 en esos casos.

**Columna `Kind`** (hallazgo M2): es una copia deliberada de la convención de la ADR-001, no de la especificación. Es el tipo FHIR del resultado, con los tipos de sistema canonizados (System.String → `string`, System.Boolean → `boolean`), y el de un `CodeableReference` es `CodeableReference`. Por eso el `_id` da `string` en R4 e `id` en R4B y R5.

**Tipo declarado** (corregido según B1). Para la regla de `string`, `gen` registra en cada nodo el código de tipo crudo de la `StructureDefinition` (`Node.DeclaredType`). **Un código `System.*` no cuenta como `string`, en ninguna versión.** `Element.id` y `HumanName.id` declaran `System.String` en R4, R4B y R5, con la extensión `fhir-type` igual a `string` o a `id` según el caso. La sonda del revisor, con esta regla, dio 0 diferencias en las tres versiones.

**Filas que `gen` no ejercita** (hallazgo M1). Se agrega la variante **`_edges`**, que escribe las formas que faltan:
- `Reference` con `reference` e `identifier` a la vez, y con `Reference.type` en una literal;
- `Coding` con solo `system`, y con `display` pero sin `code`;
- `Identifier` sin `system` ni `value`, y `type.coding` vacíos;
- `CodeableConcept` con `coding` vacíos;
- `ContactPoint` sin `value`.

Lo que sigue sin cobertura generada queda listado con su test unitario:
- los elementos de tipo `Resource`, porque `gen` no genera recursos embebidos;
- los valores `Object` por `gofhir/fhirpath#214`, porque `gen` no genera extensiones;
- `CodeableReference` en R5, porque sus expresiones apuntan a `.concept`.

**Generador (R3-3):** un test exige al menos dos `coding` en los `CodeableConcept` de la variante `_lists`. Sin esa propiedad, perder el segundo `coding` (E2) no tendría cómo fallar.

**`scripts/mutations.py`**, primer paso de la implementación (hallazgos A3 y B4):
- Escribe P1 a P5 con su reemplazo exacto:
  - **P1:** el `Code` del token i sale del `coding` i+1;
  - **P2:** un `string` complejo indexa solo el primer valor de cada hijo;
  - **P3:** el `Display` cruzado;
  - **P4:** `gen` sin `secondCoding`;
  - **P5:** un token duplicado por `coding`.
- Agrega **U1:** el extractor declara `ContactPoint` como `unsupported`.
- El reporte dice que la columna «unit» corre sin packages.
- Una mutación cuenta como detectada solo si el oráculo tiene un `--- FAIL` propio. No cuentan un `SKIP` ni un `t.Fatal` de carga (`gen.Load`).

**Lo que no cambia** (hallazgo B3): el alcance (`checkGeneratedReach`), el metamórfico y la advertencia permitida (`as` sobre listas en R5) quedan igual. Dentro de un token de `Identifier`, `Types` se compara en el orden de `type.coding`.

## 3. Criterio de salida

1. `make check` y `make check-packages` en verde.
2. Con los dorados desactivados, `make mutations` detecta las 25 mutaciones actuales, P1 a P5 y U1, cada una con un oráculo.
3. La igualdad exacta pasa sobre los generados de R4, R4B y R5 sin excepciones nuevas. Si alguna diferencia resulta deliberada, va con su sección de la especificación.
4. El oráculo no consulta el `Extractor` para decidir qué espera (B2). Solo usa los tipos del `Index`, y `ParseReference` en el resolvedor de `resolve()` del test.

## 4. Riesgo declarado

El oráculo es una **segunda implementación** de la ADR-001, del mismo autor, así que un mismo malentendido de la especificación puede estar en las dos. Se mitiga con:
- la diferencial contra `server`, otra implementación;
- los ejemplos oficiales, con sus dorados y tests escritos desde la especificación;
- el revisor independiente.

**La mitigación es débil** (hallazgo M4). La diferencial contra `server` clasifica y excusa diferencias, y los dorados los genera el propio extractor. Se refuerza con dos medidas:
- **El revisor del código recibe la tabla sin ver `adr001.go`,** y verifica cada fila «spec» contra `search.html`.
- **Las filas «decisión ADR-001» se comparan contra una tercera implementación** (HAPI) sobre una muestra de los generados. **Decisión (18-10-2026):** el usuario aprobó el plan («siempre con revisores independientes») sin elegir el momento de HAPI; se toma la recomendación: la tajada 3, donde HAPI ya es la referencia de conformidad (carta §6).

No hay dependencias nuevas.

## 5. Registro

- **Ronda adversarial (18-10-2026):** 3 hallazgos altos, 4 medios y 4 bajos, verificados con sondas. **Todos aceptados:**
  - **A1:** lo no soportado se decide con la tabla del oráculo; mutación U1.
  - **A2:** `uri` suelto sin `Type` ni `ID`.
  - **A3:** P1-P5 escritas en `mutations.py`.
  - **M1:** variante `_edges` y lista de lo que sigue sin cobertura.
  - **M2:** columna `Kind`.
  - **M3:** filas «spec» o «decisión», alineadas con la ADR-001.
  - **M4:** revisor sin `adr001.go` y comparación contra HAPI, con momento a decidir por el usuario.
  - **B1-B4:** `DeclaredType` en las tres versiones; el criterio 4 corregido; lo que no cambia; el conteo de fallos por oráculo.

**Implementación y validación (pasos 5-7, 18-10-2026):**
- **Línea base, antes del rediseño:** `docs/evidence/2026-10-18-1030-mutations.md`. P1-P5 y U1 no las detectaba ningún oráculo, como había dicho el revisor.
- **Oráculo nuevo:** `generated_test.go` (`expected`, `checkExpected`). Calcula las entradas exactas por resultado y exige igualdad de multiconjuntos. Lo no soportado sale de su tabla; los valores vacíos esperan su advertencia.
- **Generador:**
  - variante `_edges`;
  - `Node.DeclaredType`;
  - `TestListsVariantHasSecondCoding` (R3-3).
- **Corrección mía durante la implementación:** la tabla esperaba un token desde cualquier primitivo; `search.html` limita `token` a `code`, `string`, `id`, `uri` (y subtipos) y `boolean`. Un `date` (`MedicinalProductDefinition.characteristic`, R4B) es `Unsupported`, como hacía el extractor.
- **Los bordes se ejercitan:** `TestGeneratedResources` falla si ningún valor vacío produce la advertencia que espera la tabla. Las cifras están en el reporte de `make evidence`.

- **Mutaciones:** `docs/evidence/2026-10-18-1053-mutations.md` (`make mutations`). Las 31 (E1-E14, G1-G5, N1-N5, N9-N10, P1-P5 y U1) las detecta un oráculo sin los dorados.
  - En la primera corrida, G5 aparecía como no aplicada: su texto ya no coincidía tras agregar `_edges`. P4 aparecía como no detectada porque `TestListsVariantHasSecondCoding` no estaba en la lista de oráculos del ejecutor. Eran errores del ejecutor y se corrigieron. Ahora una mutación que no se aplica o no compila sale como tal en la columna de oráculos.
- **Evidencia general:** `docs/evidence/2026-10-18-1053.md` (`make evidence`).

**Code review, ronda 1 (18-10-2026)**, con un revisor nuevo e independiente:

- **Fase 1** (tabla contra `search.html`, sin abrir `adr001.go`): **ningún error de especificación de severidad media.** Se marcan como «decisión ADR-001»:
  - `code` e `id` como `string`;
  - un complejo sin hijos `string` es un valor vacío (advertencia), no `Unsupported`;
  - `Reference.type` no completa una referencia `contained`;
  - un `markdown` no cuenta como hijo de un complejo: la regla es literal, «elements of type string», igual que la ADR-001.

  El borde de un `Identifier` con `type.text` y sin `value` queda para compararlo contra HAPI en la tajada 3. `expectedRef` solo cubre los formatos que escribe `gen`; un `uri` de otra forma hace fallar el oráculo, en vez de adivinar.
- **Fase 2**, 19 mutaciones nuevas (X1-X19), con 7 que no detectaba ningún oráculo:

| # | Sev. | Hallazgo | Resolución |
| --- | --- | --- | --- |
| 1, 5 | Media | No se generaba un `Identifier` con `value` y `type.coding` vacíos, ni uno sin `type.text` (X1, X18) | `_edges` rota entre dos formas de `Identifier` |
| 2 | Media | No se generaba un `CodeableConcept` sin `text` (X6) | Una rotación de `coding` sin `text` |
| 3 | Media | Una literal sin tipo con `Reference.type` no se ejercitaba (X8) | `_edges` rota a una `urn:uuid` con `type` |
| 4 | Media | El contador de bordes era global (X15, X16) | Etiqueta `Node.Edge` y `TestEdgesHaveEveryForm`, que exige las 9 clases por versión |
| 6 | Baja | `TestInstancesHaveAllVariants` sin `_edges` | Agregado |
| 7 | Baja | El orden del `Index` no lo protege ningún oráculo (X5) | **Decisión:** el orden no es parte del contrato del `Index`; se compara como multiconjunto. X5 no entra en `make mutations` |
| 8 | Baja | Si había un valor vacío, se aceptaba cualquier advertencia, en cualquier cantidad | Exactamente una advertencia por valor vacío de la tabla |
| 9 | Baja | La heurística de error de carga era frágil | Eliminada: el repo sin mutar pasa, así que cualquier fallo de un oráculo es una detección |
| 10 | Media | «No hay reporte posterior al cambio» | **Rechazado:** `docs/evidence/2026-10-18-1053-mutations.md` existe, con las 31 detectadas. El revisor trabajó sobre una copia anterior |
| 11 | Baja | `markdown`: el oráculo y el extractor diferían | Alineado con la regla literal (fase 1) |

- **Hallazgo propio, el más importante de la ronda:** el oráculo aceptaba como advertencia esperada **cualquier error de evaluación**, no solo el `as` de R5 en `_lists`. Ahora un error de evaluación distinto de ese hace fallar.
- Las mutaciones X1-X19, salvo X5, entran en `make mutations`. La ronda 2 recibe el reporte nuevo.

**Code review, ronda 2 (18-10-2026)**, con el mismo revisor y solo los hallazgos de la ronda 1, las correcciones, el diff y el reporte de mutaciones:

- **Verificación de la ronda 1:** 12 mutaciones nuevas, Y1-Y13 y dos combinadas (Z1 y Z2). TestGeneratedResources detecta las del extractor (Y4, Y5, Y7, Y10-Y13), así que el 8 y el lado oráculo de 1-3 quedan cerrados.
- **Medio, confirmado** (Z1 = Y1+X6 no la detectaba nadie; Z2 = Y3+X8, solo un test unitario): `TestEdgesHaveEveryForm` verificaba la etiqueta `Node.Edge` y no la forma escrita.
  - Corrección: `Node.EdgeAt` guarda la ubicación del elemento con la forma, y el test verifica en el JSON un predicado por clase (`edgeForm`).
  - Se agregó un test unitario para X6 (`TestTokenCodeableConcept`).
  - Y1-Y13, Z1 y Z2 entran en `make mutations`.
- **Bajo, aceptado:**
  - El SingletonExpected de `_lists` ahora exige exactamente una advertencia y ninguna entrada.
  - Un uri que gen no escribe hace fallar el oráculo; antes era un `panic`.
  - Se quitó el comentario duplicado.
- **Bajo, aceptado:** `scripts/mutations.py` corre primero una línea base sin mutar y aborta si no pasa. También se corrigió el texto del encabezado del reporte.
- **Resultado:** queda un hallazgo medio, ya corregido, así que no converge. Sigue la ronda 3, la última. Reporte de mutaciones después de las correcciones: `docs/evidence/2026-10-18-1221-mutations.md`.


**Code review, ronda 3 (18-10-2026)**, con el mismo revisor. Recibió solo los hallazgos de la ronda 2, las correcciones, el diff y el reporte 1221.

- **Verificación:** agregó 4 mutaciones nuevas, W1-W4, y confirmó que los hallazgos 1 y 2 de la ronda 2 están cerrados.
  - W3, una entrada con error de evaluación, la detecta TestGeneratedResources.
  - W4, un `EdgeAt` mal fijado, la detecta TestEdgesHaveEveryForm.
- **Hallazgo bajo, aceptado** (W1 y W2 sin detectar): los predicados de los bordes de Reference exigían que hubiera un `type`, pero no que fuera un tipo de recurso. Ahora `isResourceType` lo exige. W1-W4 entran en `make mutations`.
- **Resultado: converge.** No quedan hallazgos confirmados de severidad media o mayor.

**Cierre (18-10-2026):** el review convergió en la ronda 3. Evidencia:
- `docs/evidence/2026-10-18-1243.md` (`make evidence`): check, ejemplos oficiales, generados, generador y diferencial con server, todo con código de salida 0.
- `docs/evidence/2026-10-18-1243-mutations.md`: 65 mutaciones, todas detectadas por un oráculo sin dorado.
